package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"strings"
	"testing"
)

// accessAnswers are DSM answers taken from a DS923+ with DSM 7.2.2, with the
// values replaced. Fields that hold secrets carry "SECRET". DDNS records and
// port forwarding rules use the field names syno expects, since that NAS
// had none.
var accessAnswers = map[string]string{
	"SYNO.Core.QuickConnect get": `{"ddns_domain":"direct.quickconnect.to","domain":"quickconnect.to","enabled":false,
		"myds_account":"me@example.com","region":"tw","server_alias":"mynas","server_id":"SECRET"}`,
	"SYNO.Core.QuickConnect get_misc_config":  `{"relay_enabled":true}`,
	"SYNO.Core.QuickConnect.Permission get":   `{"services":[{"enabled":true,"id":"mobile_apps"},{"enabled":false,"id":"file_sharing"},{"enabled":true,"id":"dsm_portal"}]}`,
	"SYNO.Core.QuickConnect.Upnp get":         `{"enabled":true,"force_enabled":false,"whitelist":["cloudstation"]}`,
	"SYNO.Core.PortForwarding.RouterConf get": `{"limit_upnp_portmap_number":false,"router_brand":"","router_max_rule":"","router_model":"","router_port":"","router_protocol":"","router_version":"","support_change_port":false,"support_natpmp":"","support_upnp":""}`,
	"SYNO.Core.PortForwarding.Rules load":     `[{"enable":true,"service_name":"DSM","router_port":"5001","ds_port":5001,"router_protocol":"tcp"}]`,
	"SYNO.Core.DDNS.Record list": `{"next_update_time":"","records":[{"enable":true,"heartbeat":true,"hostname":"mynas.example.net","id":"Synology",
		"ip":"203.0.113.1","ipv6":"","lastupdated":"2026-12-01 10:00","net":"DEFAULT","provider":"Synology","status":"service_ddns_normal",
		"username":"SECRET","passwd":"SECRET"}]}`,
	"SYNO.Core.AppPortal.ReverseProxy list": `{"entries":[{"UUID":"x","description":"app","backend":{"fqdn":"localhost","port":3001,"protocol":0},
		"frontend":{"acl":null,"fqdn":"app.example.com","https":{"hsts":false},"port":30001,"protocol":1},
		"customize_headers":[{"name":"X-Token","value":"SECRET"}],"proxy_connect_timeout":60}]}`,
	"SYNO.Core.Terminal get":           `{"enable_ssh":true,"enable_telnet":false,"forbid_console":false,"ssh_port":22,"ssh_cipher":[]}`,
	"SYNO.Core.Security.Firewall get":  `{"enable_firewall":false,"profile_name":"default"}`,
	"SYNO.Core.Security.AutoBlock get": `{"attempts":10,"enable":true,"expire_day":0,"within_mins":5}`,
	"SYNO.Core.Network.Ethernet list": `[{"ifname":"eth0","ip":"192.168.1.13","mask":"255.255.255.0","status":"connected","type":"lan",
		"ipv6":["2001:db8:1:2::13/64","fe80::13/64"]},{"ifname":"eth1","ip":"192.168.10.2","status":"disconnected","ipv6":[]}]`,
}

func TestReadAccess(t *testing.T) {
	r, err := readAccess(context.Background(), testHost, fakeNAS(t, accessAnswers))
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte("SECRET")) {
		t.Errorf("a secret reached the output: %s", b)
	}

	qc := r.QuickConnect
	if qc.Enabled == nil || *qc.Enabled || qc.ID != "mynas" || qc.Account != "me@example.com" || qc.Relay == nil || !*qc.Relay ||
		len(qc.Services) != 3 || qc.UPnP == nil || !qc.UPnP.Enabled || len(qc.Errors) != 0 {
		t.Errorf("quickconnect = %+v", qc)
	}
	if rt := r.Router; rt.Configured == nil || *rt.Configured || len(rt.PortForwarding) != 1 || rt.PortForwarding[0].NASPort != "5001" || !rt.Unverified {
		t.Errorf("router = %+v", rt)
	}
	if d := r.DDNS; len(d.Records) != 1 || d.Records[0].Hostname != "mynas.example.net" || !d.Unverified {
		t.Errorf("ddns = %+v", d)
	}
	if p := r.ReverseProxy.Rules; len(p) != 1 || p[0].Source != "https://app.example.com:30001" || p[0].Destination != "http://localhost:3001" {
		t.Errorf("reverse proxy = %+v", p)
	}
	if tm := r.Terminal; tm.SSH == nil || !*tm.SSH || tm.SSHPort != 22 || tm.Telnet == nil || *tm.Telnet {
		t.Errorf("terminal = %+v", tm)
	}
	if f := r.Firewall; f.Enabled == nil || *f.Enabled || f.Profile != "default" {
		t.Errorf("firewall = %+v", f)
	}
	if a := r.AutoBlock; a.Enabled == nil || !*a.Enabled || a.Attempts != 10 || a.WithinMinutes != 5 {
		t.Errorf("auto block = %+v", a)
	}
	if is := r.Addresses.Interfaces; len(is) != 2 || len(is[0].IPv6) != 2 || is[0].IPv6[0].Scope != "global" || is[0].IPv6[1].Scope != "link-local" {
		t.Errorf("addresses = %+v", is)
	}
	if r.Note == "" {
		t.Error("no note about what the NAS cannot see")
	}
}

func TestReadAccessPartial(t *testing.T) {
	answers := maps.Clone(accessAnswers)
	delete(answers, "SYNO.Core.QuickConnect.Upnp get")
	delete(answers, "SYNO.Core.Security.Firewall get")
	delete(answers, "SYNO.Core.PortForwarding.Rules load")
	delete(answers, "SYNO.Core.DDNS.Record list")
	r, err := readAccess(context.Background(), testHost, fakeNAS(t, answers))
	if err != nil {
		t.Fatal(err)
	}
	// A list that could not be read must not read as none.
	if r.Router.PortForwarding != nil || r.DDNS.Records != nil {
		t.Errorf("unread lists are not null: forwarding %v, ddns %v", r.Router.PortForwarding, r.DDNS.Records)
	}
	var buf bytes.Buffer
	if err := printAccess(&buf, r); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"  forwarding    ?\n", "DDNS            ?\n"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, buf.String())
		}
	}
	if strings.Contains(buf.String(), "none") {
		t.Errorf("output says none for a part it could not read:\n%s", buf.String())
	}
	if len(r.QuickConnect.Errors) != 1 || r.QuickConnect.UPnP != nil || r.QuickConnect.Enabled == nil {
		t.Errorf("quickconnect = %+v", r.QuickConnect)
	}
	if r.Firewall.Error == "" || r.Firewall.Enabled != nil {
		t.Errorf("firewall = %+v", r.Firewall)
	}
	if r.Terminal.Error != "" {
		t.Errorf("terminal = %+v", r.Terminal)
	}
}

func TestReadAccessAllFail(t *testing.T) {
	if _, err := readAccess(context.Background(), testHost, fakeNAS(t, nil)); err == nil {
		t.Error("no error although no part could be read")
	}
}

func TestPrintAccess(t *testing.T) {
	r, err := readAccess(context.Background(), testHost, fakeNAS(t, accessAnswers))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := printAccess(&buf, r); err != nil {
		t.Fatal(err)
	}
	want := `QuickConnect    off
  ID            mynas
  relay         on
  services      mobile_apps, dsm_portal
  UPnP          on (cloudstation)
Router          not set up in DSM
  forwarding    tcp 5001 -> 5001 DSM
DDNS            1 (unverified)
  Synology      mynas.example.net service_ddns_normal
Reverse proxy   1
  app           https://app.example.com:30001 -> http://localhost:3001
SSH             on, port 22
Telnet          off
Firewall        off (profile default)
Auto block      on, after 10 failed sign-ins within 5 minutes
Addresses
  eth0          192.168.1.13, 2001:db8:1:2::13 (global), fe80::13

` + accessNote + "\n"
	if got := buf.String(); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if strings.Contains(buf.String(), "SECRET") {
		t.Error("a secret reached the output")
	}
}
