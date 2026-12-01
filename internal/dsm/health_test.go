package dsm

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestSecurityRules(t *testing.T) {
	srv := serveData(t, `{"isUpdating":false,"items":{
		"ruleDB.User.Availability.disable_admin":{"action":{},"category":"userInfo","id":"ruleDB.User.Availability.disable_admin","method":{},"severity":"risk","status":"pass","strId":"rule_disable_admin","update":"x"},
		"ruleDB.User.Password.top50000StrengthCheck":{"category":"userInfo","severity":"risk","status":"fail"}}}`,
		func(f map[string][]string) {
			if f["version"][0] != "1" || f["items"][0] != `"ALL"` {
				t.Errorf("version %v, items %v; DSM answers only version 1 with items \"ALL\"", f["version"], f["items"])
			}
		})
	rs, err := NewInsecure(srv.URL).SecurityRules(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]SecurityRule{}
	for _, r := range rs {
		byID[r.ID] = r
	}
	if len(rs) != 2 || byID["ruleDB.User.Availability.disable_admin"].Status != "pass" || byID["ruleDB.User.Password.top50000StrengthCheck"].Status != "fail" {
		t.Errorf("got %+v", rs)
	}
}

func TestSecurityRulesRequireItems(t *testing.T) {
	srv := serveData(t, `{"isUpdating":true}`, nil)
	if _, err := NewInsecure(srv.URL).SecurityRules(context.Background()); err == nil {
		t.Error("no error without items, which would read as no findings")
	}
}

func TestSecurityChecklistRules(t *testing.T) {
	srv := serveData(t, `{"items":[{"action":"","category":"systemCheck","enabled":false,"id":"a","severity":"risk","status":"nonChecked"},
		{"enabled":true,"id":"b","severity":"warning"}],"success":true}`, func(f map[string][]string) {
		if f["argGroup"][0] != `"home"` && f["argGroup"][0] != "home" {
			t.Errorf("argGroup = %v", f["argGroup"])
		}
	})
	rs, err := NewInsecure(srv.URL).SecurityChecklistRules(context.Background(), "home")
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 2 || rs[0].Enabled || !rs[1].Enabled {
		t.Errorf("got %+v", rs)
	}
}

func TestNotificationChannelsLeaveOutSecrets(t *testing.T) {
	srv := serveData(t, `{"api_id":"SECRET","enable_sms":true,"msg_interval":0,"phone_info":[{"code":"81","num":"SECRET","prefix":"+"}],
		"provider_name":"clickatell","sender":"nas","user":"SECRET","password":"SECRET"}`, nil)
	on, n, err := NewInsecure(srv.URL).SMSNotification(context.Background())
	if err != nil || !on || n != 1 {
		t.Errorf("got %v %d %v", on, n, err)
	}
}

func TestUPSLeavesOutSNMP(t *testing.T) {
	srv := serveData(t, `{"ACL_enable":false,"charge":100,"enable":true,"mode":"SLAVE","runtime":1200,"snmp_community":"SECRET",
		"snmp_auth_key":true,"status":"usb_ups_status_online","usb_ups_connect":true}`, nil)
	u, err := NewInsecure(srv.URL).UPS(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(u)
	if !u.Enabled || u.Charge != 100 || !u.USBConnected || strings.Contains(string(b), "SECRET") {
		t.Errorf("got %s", b)
	}
}

func TestPushNotificationRequiresList(t *testing.T) {
	srv := serveData(t, `{"mobile_enable":true}`, nil)
	if _, _, err := NewInsecure(srv.URL).PushNotification(context.Background()); err == nil {
		t.Error("no error without the device list, which would read as no devices")
	}
}
