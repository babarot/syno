package dsm

import (
	"context"
	"testing"
)

func TestBackupTasks(t *testing.T) {
	srv := serveData(t, `{"is_restoring":false,"task_list":[{"data_enc":false,"data_type":"data","ext3ShareList":[],"is_modified":false,
		"last_bkp_end_time":"2026/12/02 03:02:55","last_bkp_result":"done","last_bkp_time":"2026/12/02 03:00:01","name":"Local Copy 1",
		"next_bkp_time":"2026/12/03 03:00","repo_id":1,"schedule":{"schedule":{"date":"2026/12/2","date_type":0,"hour":3,"min":0,
		"repeat_hour":0,"repeat_min":0,"week_name":"0,1,2,3,4,5,6"},"schedule_enable":true},"state":"backupable","status":"none",
		"target_id":"nas_1","target_type":"share","task_id":1,"transfer_type":"local","type":"share:local"}],"total":1}`,
		func(f map[string][]string) {
			if f["version"][0] != "1" || f["additional"][0] != backupFields {
				t.Errorf("form = %v", f)
			}
		})
	ts, err := NewInsecure(srv.URL).BackupTasks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ts) != 1 {
		t.Fatalf("got %+v", ts)
	}
	b := ts[0]
	if b.ID != 1 || *b.State != "backupable" || *b.LastResult != "done" || *b.NextRun != "2026/12/03 03:00" || *b.Modified ||
		!*b.Schedule.Enabled || b.Schedule.Schedule.Hour != 3 || b.Schedule.Schedule.WeekDays != "0,1,2,3,4,5,6" || b.TargetID != "nas_1" {
		t.Errorf("got %+v", b)
	}
}

func TestBackupTasksLeaveMissingFieldsNil(t *testing.T) {
	srv := serveData(t, `{"task_list":[{"name":"x","task_id":2}],"total":1}`, nil)
	ts, err := NewInsecure(srv.URL).BackupTasks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if ts[0].State != nil || ts[0].LastResult != nil || ts[0].Modified != nil || ts[0].Schedule.Enabled != nil || ts[0].NextRun != nil {
		t.Errorf("missing fields read as values: %+v", ts[0])
	}
}

func TestBackupStatus(t *testing.T) {
	srv := serveData(t, `{"is_modified":false,"last_bkp_end_time":"2026/12/02 03:02:55","last_bkp_result":"done",
		"last_bkp_success_time":"2026/12/02 03:02:55","state":"backupable","status":"none","task_id":1}`,
		func(f map[string][]string) {
			if f["task_id"][0] != "1" || f["blOnline"][0] != "true" || f["method"][0] != "status" {
				t.Errorf("form = %v", f)
			}
		})
	st, err := NewInsecure(srv.URL).BackupStatus(context.Background(), 1)
	if err != nil || st.LastSuccess != "2026/12/02 03:02:55" {
		t.Errorf("got %+v, %v", st, err)
	}

	srv = serveData(t, `{"last_bkp_result":"none","task_id":1}`, nil)
	if _, err := NewInsecure(srv.URL).BackupStatus(context.Background(), 1); err == nil {
		t.Error("no error without last_bkp_success_time")
	}
}

func TestBackupSources(t *testing.T) {
	srv := serveData(t, `{"name":"Local Copy 1","source":{"app_list":["DNSServer"],"app_name_list":["DNS Server"],
		"share_list":{"photo":{"encryptedShare":false},"homes":{"encryptedShare":false}},"folder_list":[],"file_list":[]}}`, nil)
	s, err := NewInsecure(srv.URL).BackupSources(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Shares) != 2 || s.Shares[0] != "homes" || len(s.Apps) != 1 || s.Apps[0] != "DNS Server" {
		t.Errorf("got %+v", s)
	}
}
