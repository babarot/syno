package cmd

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/babarot/syno/internal/dsm"
)

type fakeBackups struct {
	tasks     []dsm.BackupTask
	tasksErr  error
	statusErr error
	sourceErr error
}

func (f *fakeBackups) BackupTasks(context.Context) ([]dsm.BackupTask, error) {
	return f.tasks, f.tasksErr
}
func (f *fakeBackups) BackupStatus(context.Context, int) (*dsm.BackupStatus, error) {
	if f.statusErr != nil {
		return nil, f.statusErr
	}
	return &dsm.BackupStatus{LastSuccess: "2026/12/02 03:02:55"}, nil
}
func (f *fakeBackups) BackupSources(context.Context, int) (*dsm.BackupSources, error) {
	if f.sourceErr != nil {
		return nil, f.sourceErr
	}
	return &dsm.BackupSources{Shares: []string{"homes"}, Apps: []string{"DNS Server"}}, nil
}

func backupFixture() dsm.BackupTask {
	var t dsm.BackupTask
	t.ID, t.Name, t.Type, t.TransferType, t.TargetType, t.TargetID = 1, "Local Copy 1", "share:local", "local", "share", "nas_1"
	t.State, t.Status, t.LastResult, t.NextRun = new("backupable"), new("none"), new("done"), new("2026/12/03 03:00")
	t.LastStart, t.LastEnd = "2026/12/02 03:00:01", "2026/12/02 03:02:55"
	t.Modified, t.Schedule.Enabled = new(false), new(true)
	t.Schedule.Schedule.WeekDays, t.Schedule.Schedule.Hour = "0,1,2,3,4,5,6", 3
	return t
}

func TestReadBackups(t *testing.T) {
	r, err := readBackups(context.Background(), testHost, &fakeBackups{tasks: []dsm.BackupTask{backupFixture()}})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Tasks) != 1 || r.Note == "" {
		t.Fatalf("got %+v", r)
	}
	b := r.Tasks[0]
	if b.LastSuccess == nil || *b.LastSuccess != "2026/12/02 03:02:55" || b.Schedule != "daily at 03:00" || len(b.Shares) != 1 || b.Target != "share:nas_1" {
		t.Errorf("got %+v", b)
	}
	var buf bytes.Buffer
	if err := printBackups(&buf, r); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Local Copy 1", "2026/12/02 03:02:55", "homes, DNS Server", "Only Hyper Backup tasks are listed"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, buf.String())
		}
	}
}

// A task whose details cannot be read is listed with the error, and the
// unread parts are null rather than empty.
func TestReadBackupsPartial(t *testing.T) {
	r, err := readBackups(context.Background(), testHost, &fakeBackups{tasks: []dsm.BackupTask{backupFixture()},
		statusErr: errors.New("timeout"), sourceErr: errors.New("code 103")})
	if err != nil {
		t.Fatal(err)
	}
	b := r.Tasks[0]
	if b.LastSuccess != nil || b.Shares != nil || len(b.Errors) != 2 {
		t.Errorf("got %+v", b)
	}
}

func TestReadBackupsWithoutHyperBackup(t *testing.T) {
	noAPI := &dsm.APIError{API: "SYNO.Backup.Task", Method: "list", Code: 102}
	r, err := readBackups(context.Background(), testHost, &fakeBackups{tasksErr: noAPI})
	if err != nil || len(r.Tasks) != 0 || !strings.Contains(r.Note, "not installed") {
		t.Errorf("got %+v, %v", r, err)
	}
}

func TestScheduleText(t *testing.T) {
	b := backupFixture()
	b.Schedule.Schedule.WeekDays, b.Schedule.Schedule.Hour, b.Schedule.Schedule.Minute = "1,3,5", 2, 30
	if got := scheduleText(b); got != "on Mon,Wed,Fri at 02:30" {
		t.Errorf("got %q", got)
	}
	b.Schedule.Enabled = new(false)
	if got := scheduleText(b); got != "" {
		t.Errorf("schedule off: got %q", got)
	}
}
