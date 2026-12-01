package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/babarot/syno/internal/dsm"
)

// nasAnswers are DSM answers taken from a DS923+ with DSM 7.2.2, with the
// values replaced. Every field that holds a secret carries "SECRET", which
// must never reach the output.
var nasAnswers = map[string]string{
	"SYNO.Core.User list": `{"offset":0,"total":3,"users":[
		{"name":"admin","email":"","description":"System default user","expired":"now","2fa_status":false},
		{"name":"alice","email":"alice@example.com","description":"","expired":"normal","2fa_status":true},
		{"name":"bob","email":"","description":"","expired":"normal","2fa_status":false}]}`,
	"SYNO.Core.Group.Member list": `{"offset":0,"total":2,"users":[
		{"name":"admin","uid":1024,"description":"System default user"},
		{"name":"alice","uid":1026,"description":""}]}`,
	"SYNO.Core.OTP.EnforcePolicy get": `{"otp_enforce_option":"none"}`,
	"SYNO.Core.TaskScheduler list": `{"total":3,"tasks":[
		{"action":"Run: curl -H 'Authorization: Bearer SECRET'","can_delete":true,"can_edit":true,"can_run":true,"enable":true,"id":3,"name":"backup","next_trigger_time":"2026-12-02 00:00","owner":"root","real_owner":"root","type":"script"},
		{"action":"User-defined script","can_delete":true,"enable":true,"id":1000,"name":"boot","next_trigger_time":"bootup","owner":"root","type":"event_script"},
		{"action":"Beep","enable":false,"id":4,"name":"beep","next_trigger_time":"2026-12-03 08:00","owner":"alice","type":"beep"}]}`,
	"SYNO.Core.TaskScheduler get": `{"action":"Run: SECRET","enable":true,"id":3,"name":"backup","owner":"root","type":"script",
		"extra":{"notify_enable":true,"notify_if_error":true,"notify_mail":"ops@example.com","script":"curl -H 'Authorization: Bearer SECRET'"},
		"schedule":{"date":"2026/12/1","date_type":0,"hour":0,"minute":0,"repeat_hour":0,"repeat_min":0,"last_work_hour":0,"week_day":"0,1,2,3,4,5,6"}}`,
	"SYNO.Core.EventScheduler list": `[{"depend_on_task":"","description":"","enable":true,"event":"bootup","extra":{},"last_exit_info":{},
		"notify_enable":false,"notify_if_error":false,"notify_mail":"","operation":"echo SECRET\n","operation_type":"script",
		"owner":{"0":"root"},"run_the_same_time":false,"status":{},"task_name":"boot"}]`,
}

// fakeNAS answers the DSM calls in answers, keyed by "API method", and
// fails the others with code 103.
func fakeNAS(t *testing.T, answers map[string]string) *dsm.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		key := r.PostForm.Get("api") + " " + r.PostForm.Get("method")
		data, ok := answers[key]
		if !ok {
			_, _ = w.Write([]byte(`{"success":false,"error":{"code":103}}`))
			return
		}
		_, _ = w.Write([]byte(`{"success":true,"data":` + data + `}`))
	}))
	t.Cleanup(srv.Close)
	return dsm.NewInsecure(srv.URL)
}

func TestReadAccounts(t *testing.T) {
	c := fakeNAS(t, nasAnswers)
	l, err := readAccounts(context.Background(), testHost, c)
	if err != nil {
		t.Fatal(err)
	}

	b, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte("SECRET")) {
		t.Errorf("a secret reached the output: %s", b)
	}

	if got := strings.Join(l.Administrators.Members, ","); got != "admin,alice" {
		t.Errorf("administrators = %s", got)
	}
	if l.TwoFactor.Enforce != "none" {
		t.Errorf("two_factor = %+v", l.TwoFactor)
	}
	users := map[string]userRow{}
	for _, u := range l.Users.Items {
		users[u.Name] = u
	}
	if u := users["admin"]; !u.Disabled || u.Admin == nil || !*u.Admin {
		t.Errorf("admin = %+v", u)
	}
	if u := users["alice"]; u.Disabled || !u.TwoFactor || u.Email != "alice@example.com" || !*u.Admin {
		t.Errorf("alice = %+v", u)
	}
	if u := users["bob"]; *u.Admin {
		t.Errorf("bob = %+v", u)
	}

	tasks := map[string]taskRow{}
	for _, tk := range l.Tasks.Items {
		tasks[tk.Name] = tk
	}
	if tk := tasks["backup"]; !tk.RootScript || tk.RunAs != "root" || tk.Schedule == nil || tk.Notify == nil || tk.Notify.Mail != "ops@example.com" {
		t.Errorf("backup = %+v", tk)
	}
	if tk := tasks["boot"]; !tk.RootScript || tk.Event != "bootup" || tk.Schedule != nil || tk.Error != "" {
		t.Errorf("boot = %+v", tk)
	}
	if tk := tasks["beep"]; tk.RootScript || tk.Enabled || tk.RunAs != "alice" {
		t.Errorf("beep = %+v", tk)
	}
}

// One API that DSM does not answer leaves the other parts.
func TestReadAccountsPartial(t *testing.T) {
	answers := maps.Clone(nasAnswers)
	delete(answers, "SYNO.Core.Group.Member list")
	delete(answers, "SYNO.Core.EventScheduler list")

	l, err := readAccounts(context.Background(), testHost, fakeNAS(t, answers))
	if err != nil {
		t.Fatal(err)
	}
	if l.Administrators.Error == "" || len(l.Administrators.Members) != 0 {
		t.Errorf("administrators = %+v", l.Administrators)
	}
	for _, u := range l.Users.Items {
		if u.Admin != nil {
			t.Errorf("%s: admin = %v, want unknown", u.Name, *u.Admin)
		}
	}
	for _, tk := range l.Tasks.Items {
		if tk.Name == "boot" && tk.Error == "" {
			t.Errorf("boot: no error although its details could not be read")
		}
		if tk.Name == "backup" && tk.Error != "" {
			t.Errorf("backup: %s", tk.Error)
		}
	}
}

func TestReadAccountsAllFail(t *testing.T) {
	if _, err := readAccounts(context.Background(), testHost, fakeNAS(t, nil)); err == nil {
		t.Error("no error although no part could be read")
	}
}

func TestPrintAccounts(t *testing.T) {
	yes := true
	l := &accountList{
		Host:           testHost,
		Users:          userSection{Items: []userRow{{Name: "admin", Disabled: true, Admin: &yes}}},
		Administrators: adminSection{Members: []string{"admin"}},
		TwoFactor:      twoFactorSection{Error: "SYNO.Core.OTP.EnforcePolicy.get: method does not exist (code 103)"},
		Tasks:          taskSection{Items: []taskRow{{Name: "backup", Type: "script", RunAs: "root", RootScript: true, Enabled: true, NextRun: "2026-12-02 00:00"}}},
	}
	var buf bytes.Buffer
	if err := printAccounts(&buf, l); err != nil {
		t.Fatal(err)
	}
	want := `USERS
NAME    STATUS     ADMIN   2FA   EMAIL
admin   disabled   yes     no    -

ADMINISTRATORS  admin
2FA REQUIRED    error: SYNO.Core.OTP.EnforcePolicy.get: method does not exist (code 103)

TASKS
NAME     TYPE     RUN AS          ENABLED   NEXT RUN
backup   script   root (script)   yes       2026-12-02 00:00
`
	if got := buf.String(); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
