package dsm

import (
	"context"
	"encoding/json"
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
