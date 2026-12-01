package dsm

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestReverseProxyRules(t *testing.T) {
	srv := serveData(t, `{"entries":[{"UUID":"x","description":"app",
		"backend":{"fqdn":"localhost","port":3001,"protocol":0},
		"frontend":{"acl":null,"fqdn":"app.example.com","https":{"hsts":true},"port":443,"protocol":1},
		"customize_headers":[{"name":"Authorization","value":"Bearer SECRET"}],
		"proxy_connect_timeout":60}]}`, nil)
	rs, err := NewInsecure(srv.URL).ReverseProxyRules(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 1 {
		t.Fatalf("got %+v", rs)
	}
	r := rs[0]
	if r.Frontend.Scheme() != "https" || r.Frontend.Host != "app.example.com" || r.Frontend.Port != 443 || !r.Frontend.HTTPS.HSTS || r.HasACL() {
		t.Errorf("frontend = %+v", r.Frontend)
	}
	if r.Backend.Scheme() != "http" || r.Backend.Host != "localhost" || r.Backend.Port != 3001 {
		t.Errorf("backend = %+v", r.Backend)
	}
}

func TestQuickConnectRequiresEnabled(t *testing.T) {
	srv := serveData(t, `{"server_alias":"mynas"}`, nil)
	if _, err := NewInsecure(srv.URL).QuickConnect(context.Background()); err == nil {
		t.Error("no error without enabled, which would read as off")
	}
}

func TestQuickConnect(t *testing.T) {
	srv := serveData(t, `{"ddns_domain":"direct.quickconnect.to","domain":"quickconnect.to","enabled":false,
		"myds_account":"me@example.com","region":"tw","server_alias":"mynas","server_id":"SECRET"}`, func(f map[string][]string) {
		if f["version"][0] != "2" {
			t.Errorf("version = %v", f["version"])
		}
	})
	q, err := NewInsecure(srv.URL).QuickConnect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := QuickConnect{Enabled: false, ID: "mynas", Domain: "quickconnect.to", Region: "tw", Account: "me@example.com"}
	if *q != want {
		t.Errorf("got %+v, want %+v", *q, want)
	}
}

func TestPortForwardingRulesAcceptNumbers(t *testing.T) {
	srv := serveData(t, `[{"enable":true,"service_name":"DSM","router_port":5001,"ds_port":"5001","router_protocol":"tcp"}]`, nil)
	rs, err := NewInsecure(srv.URL).PortForwardingRules(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 1 || rs[0].RouterPort != "5001" || rs[0].NASPort != "5001" {
		t.Errorf("got %+v", rs)
	}
}

func TestText(t *testing.T) {
	for in, want := range map[string]Text{`"5000-5001"`: "5000-5001", `443`: "443", `null`: ""} {
		var got Text
		if err := json.Unmarshal([]byte(in), &got); err != nil || got != want {
			t.Errorf("%s: got %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestEthernets(t *testing.T) {
	srv := serveData(t, `[{"ifname":"eth0","ip":"192.168.1.13","mask":"255.255.255.0","status":"connected",
		"ipv6":["2001:db8:1:2::13/64","fe80::1/64","bogus"]}]`, nil)
	es, err := NewInsecure(srv.URL).Ethernets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 1 || es[0].IPv4 != "192.168.1.13" {
		t.Fatalf("got %+v", es)
	}
	ps := es[0].IPv6Prefixes()
	if len(ps) != 2 || ps[0].String() != "2001:db8:1:2::13/64" || ps[1].Bits() != 64 {
		t.Errorf("prefixes = %v", ps)
	}
}

func TestServices(t *testing.T) {
	srv := serveData(t, `{"service":[{"display_name_section_key":"x","enable_status":"enabled","service_id":"rsyncd"},
		{"enable_status":"static","service_id":"snmpd"}]}`, func(f map[string][]string) {
		if f["version"][0] != "3" {
			t.Errorf("version = %v", f["version"])
		}
	})
	ss, err := NewInsecure(srv.URL).Services(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 2 || ss[0] != (Service{ID: "rsyncd", Status: "enabled"}) || ss[1].Status != "static" {
		t.Errorf("got %+v", ss)
	}
}

// A setting that decides whether a service is shown on must be in the
// answer: one that is missing would read as off.
func TestFileServicesRequireEachSwitch(t *testing.T) {
	for _, tt := range []struct {
		name, data string
		call       func(*Client) error
	}{
		{"FTPS", `{"enable_ftp":false}`, func(c *Client) error { _, err := c.FTP(context.Background()); return err }},
		{"NFS v4", `{"enable_nfs":true}`, func(c *Client) error { _, err := c.NFS(context.Background()); return err }},
		{"SMB protocols", `{"enable_samba":true}`, func(c *Client) error { _, err := c.SMB(context.Background()); return err }},
	} {
		srv := serveData(t, tt.data, nil)
		if err := tt.call(NewInsecure(srv.URL)); err == nil {
			t.Errorf("%s: no error", tt.name)
		}
	}
}

func TestFileServicesRequireEnabled(t *testing.T) {
	srv := serveData(t, `{"workgroup":"WORKGROUP"}`, nil)
	c := NewInsecure(srv.URL)
	if _, err := c.SMB(context.Background()); err == nil {
		t.Error("SMB: no error without enable_samba, which would read as off")
	}
	if _, err := c.NFS(context.Background()); err == nil {
		t.Error("NFS: no error")
	}
	if _, err := c.AFPEnabled(context.Background()); err == nil {
		t.Error("AFP: no error")
	}
	if _, err := c.FTP(context.Background()); err == nil {
		t.Error("FTP: no error")
	}
	if _, err := c.AccountProtection(context.Background()); err == nil {
		t.Error("account protection: no error")
	}
}

func TestConnectionsDropDeviceID(t *testing.T) {
	srv := serveData(t, `{"systime":"x","total":1,"items":[{"can_be_kicked":true,"descr":"DiskStation Manager","did":"SECRET-DEVICE",
		"first_login_time":"2026/11/29 01:57:12","from":"192.168.1.37","is_current_connected":true,"location":"","pid":123,
		"protocol":"HTTP/HTTPS","time":"2026/11/29 01:57:12","type":"HTTP/HTTPS","user_agent":"curl","who":"alice"}]}`, nil)
	cs, err := NewInsecure(srv.URL).Connections(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(cs)
	if len(cs) != 1 || !cs[0].Connected || cs[0].Who != "alice" || strings.Contains(string(b), "SECRET-DEVICE") {
		t.Errorf("got %s", b)
	}
}
