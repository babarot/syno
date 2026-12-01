package dsm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// serveData answers every call with data, checking the form with check.
func serveData(t *testing.T, data string, check func(form map[string][]string)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if check != nil {
			check(r.PostForm)
		}
		_, _ = w.Write([]byte(`{"success":true,"data":` + data + `}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestUsers(t *testing.T) {
	srv := serveData(t, `{"offset":0,"total":2,"users":[
		{"name":"admin","email":"","description":"System default user","expired":"now","2fa_status":false},
		{"name":"alice","email":"alice@example.com","description":"","expired":"normal","2fa_status":true}
	]}`, func(f map[string][]string) {
		if got := f["additional"][0]; got != `["email","description","expired","2fa_status"]` {
			t.Errorf("additional = %q", got)
		}
		if f["offset"][0] != "0" || f["limit"][0] != "-1" {
			t.Errorf("offset, limit = %v, %v; want every user", f["offset"], f["limit"])
		}
	})
	us, err := NewInsecure(srv.URL).Users(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(us) != 2 {
		t.Fatalf("got %d users", len(us))
	}
	if !us[0].Disabled() || us[0].TwoFactor {
		t.Errorf("admin = %+v", us[0])
	}
	if us[1].Disabled() || !us[1].TwoFactor || us[1].Email != "alice@example.com" {
		t.Errorf("alice = %+v", us[1])
	}
}

// A list whose key is missing, or that has fewer items than its total,
// must fail rather than read as an empty list.
func TestListOfRejectsShortAnswers(t *testing.T) {
	tests := map[string]string{
		"renamed key": `{"total":0,"accounts":[]}`,
		"short page":  `{"total":3,"users":[{"name":"a"}]}`,
		"no data":     `{}`,
	}
	for name, data := range tests {
		t.Run(name, func(t *testing.T) {
			srv := serveData(t, data, nil)
			if _, err := NewInsecure(srv.URL).Users(context.Background()); err == nil {
				t.Error("no error")
			}
		})
	}
}

func TestTasks(t *testing.T) {
	srv := serveData(t, `{"total":2,"tasks":[
		{"action":"Run: curl -H 'Authorization: SECRET'","can_delete":true,"enable":true,"id":3,"name":"Task 3","next_trigger_time":"2026-12-02 00:00","owner":"root","real_owner":"root","type":"script"},
		{"action":"User-defined script","enable":false,"id":1000,"name":"test","next_trigger_time":"shutdown","owner":"alice","type":"event_script"}
	]}`, func(f map[string][]string) {
		if f["version"][0] != "3" || f["method"][0] != "list" {
			t.Errorf("version, method = %v, %v", f["version"], f["method"])
		}
	})
	ts, err := NewInsecure(srv.URL).Tasks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []ScheduledTask{
		{ID: 3, Name: "Task 3", Type: "script", Enabled: true, Owner: "root", NextTrigger: "2026-12-02 00:00"},
		{ID: 1000, Name: "test", Type: "event_script", Owner: "alice", NextTrigger: "shutdown"},
	}
	if len(ts) != len(want) {
		t.Fatalf("got %+v", ts)
	}
	for i := range want {
		if ts[i] != want[i] {
			t.Errorf("task %d = %+v, want %+v", i, ts[i], want[i])
		}
	}
}

func TestTaskDetail(t *testing.T) {
	srv := serveData(t, `{"action":"Run: echo hello","enable":true,"id":3,"name":"Task 3","owner":"root","type":"script",
		"extra":{"notify_enable":true,"notify_if_error":true,"notify_mail":"ops@example.com","script":"echo SECRET"},
		"schedule":{"date":"2026/12/1","date_type":0,"hour":3,"minute":30,"repeat_hour":0,"repeat_min":0,"last_work_hour":0,"week_day":"1,3,5"}}`,
		func(f map[string][]string) {
			if f["id"][0] != "3" {
				t.Errorf("id = %v", f["id"])
			}
		})
	d, err := NewInsecure(srv.URL).TaskDetail(context.Background(), 3)
	if err != nil {
		t.Fatal(err)
	}
	if d.Schedule.Hour != 3 || d.Schedule.Minute != 30 || d.Schedule.WeekDays != "1,3,5" || d.Schedule.Date != "2026/12/1" {
		t.Errorf("schedule = %+v", d.Schedule)
	}
	if !d.Notify.Enabled || !d.Notify.OnError || d.Notify.Mail != "ops@example.com" {
		t.Errorf("notify = %+v", d.Notify)
	}
}

func TestEventTasks(t *testing.T) {
	srv := serveData(t, `[{"depend_on_task":"","description":"warm up","enable":true,"event":"bootup","extra":{},
		"notify_enable":false,"notify_if_error":false,"notify_mail":"","operation":"echo SECRET\n","operation_type":"script",
		"owner":{"0":"root"},"run_the_same_time":false,"status":{},"task_name":"boot"}]`, nil)
	es, err := NewInsecure(srv.URL).EventTasks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 1 {
		t.Fatalf("got %+v", es)
	}
	e := es[0]
	if e.Name != "boot" || e.Event != "bootup" || !e.Enabled || e.Description != "warm up" || e.Owner["0"] != "root" {
		t.Errorf("event task = %+v", e)
	}
	if strings.Contains(e.Description+e.Name+e.Event, "SECRET") {
		t.Errorf("the script leaked: %+v", e)
	}
}
