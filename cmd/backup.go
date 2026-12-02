package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/babarot/syno/internal/dsm"
)

// backupNote is in every answer of syno backup.
const backupNote = "Only Hyper Backup tasks are listed: Active Backup, USB Copy, Cloud Sync and snapshots are not, so no task here does not mean nothing is backed up. Integrity checks are not looked at."

func newBackupCmd() *cobra.Command {
	var asJSON bool

	c := &cobra.Command{
		Use:     "backup",
		Aliases: []string{"backups"},
		Short:   "Show the Hyper Backup tasks, when each last succeeded and runs next",
		Long: `Show the tasks of Hyper Backup: what each backs up and where, the result
of its last run, when it last succeeded, when it runs next, and whether its
settings changed since the last backup. syno doctor's backup check warns
about the same tasks.

Only Hyper Backup is looked at: Active Backup, USB Copy, Cloud Sync and
snapshots are not, and neither are the results of integrity checks. The
credentials of the destinations are not read.`,
		Example: `  syno backup
  syno backup --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := listBackups(cmd.Context())
			if err != nil {
				return err
			}
			if asJSON {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(r)
			}
			return printBackups(os.Stdout, r)
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "Output as JSON")
	return c
}

// backupReport is the JSON of syno backup --json and the syno_backups MCP
// tool.
type backupReport struct {
	Host  string      `json:"host"`
	Tasks []backupRow `json:"tasks"`
	Note  string      `json:"note"`
}

type backupRow struct {
	Name         string `json:"name"`
	Type         string `json:"type"`
	TransferType string `json:"transfer_type"`
	Target       string `json:"target"`
	Encrypted    bool   `json:"encrypted"`
	State        string `json:"state,omitempty"`
	Status       string `json:"status,omitempty"`
	LastResult   string `json:"last_result,omitempty"`
	LastStart    string `json:"last_start,omitempty"`
	LastEnd      string `json:"last_end,omitempty"`
	// LastSuccess is null when it could not be read, and empty when
	// Hyper Backup does not say.
	LastSuccess     *string `json:"last_success"`
	NextRun         string  `json:"next_run,omitempty"`
	ScheduleEnabled *bool   `json:"schedule_enabled"`
	// Schedule is like "daily at 03:00" or "on 1,3,5 at 03:00".
	Schedule string `json:"schedule,omitempty"`
	// Modified is whether the settings changed after the last backup.
	Modified *bool `json:"modified"`
	// Shares and Apps are null when the task's sources could not be read.
	Shares []string `json:"shares"`
	Apps   []string `json:"apps"`
	Errors []string `json:"errors,omitempty"`
}

// backupSource is the part of dsm.Client that readBackups uses.
type backupSource interface {
	BackupTasks(ctx context.Context) ([]dsm.BackupTask, error)
	BackupStatus(ctx context.Context, id int) (*dsm.BackupStatus, error)
	BackupSources(ctx context.Context, id int) (*dsm.BackupSources, error)
}

func listBackups(ctx context.Context) (*backupReport, error) {
	client, release, err := connect(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	return readBackups(ctx, client.Base, client)
}

// readBackups lists the tasks, then reads each one's last success and
// sources. A task whose details cannot be read is still listed, with the
// error.
func readBackups(ctx context.Context, host string, src backupSource) (*backupReport, error) {
	tasks, err := src.BackupTasks(ctx)
	if dsm.IsNoAPI(err, "SYNO.Backup.Task") {
		return &backupReport{Host: host, Tasks: []backupRow{}, Note: "Hyper Backup is not installed. " + backupNote}, nil
	}
	if err != nil {
		return nil, err
	}
	rows := make([]backupRow, len(tasks))
	var wg sync.WaitGroup
	for i, t := range tasks {
		r := &rows[i]
		*r = backupRow{
			Name: t.Name, Type: t.Type, TransferType: t.TransferType, Target: t.TargetType + ":" + t.TargetID,
			Encrypted: t.Encrypted, State: deref(t.State), Status: deref(t.Status), LastResult: deref(t.LastResult),
			LastStart: t.LastStart, LastEnd: t.LastEnd, NextRun: deref(t.NextRun),
			ScheduleEnabled: t.Schedule.Enabled, Schedule: scheduleText(t), Modified: t.Modified,
		}
		wg.Go(func() {
			var mu sync.Mutex
			fail := func(err error) {
				mu.Lock()
				r.Errors = append(r.Errors, err.Error())
				mu.Unlock()
			}
			var inner sync.WaitGroup
			inner.Go(func() {
				st, err := src.BackupStatus(ctx, t.ID)
				if err != nil {
					fail(err)
					return
				}
				r.LastSuccess = &st.LastSuccess
			})
			inner.Go(func() {
				s, err := src.BackupSources(ctx, t.ID)
				if err != nil {
					fail(err)
					return
				}
				r.Shares, r.Apps = s.Shares, s.Apps
			})
			inner.Wait()
		})
	}
	wg.Wait()
	return &backupReport{Host: host, Tasks: rows, Note: backupNote}, nil
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

var weekNames = map[string]string{"0": "Sun", "1": "Mon", "2": "Tue", "3": "Wed", "4": "Thu", "5": "Fri", "6": "Sat"}

// scheduleText describes when a task runs, like "daily at 03:00".
func scheduleText(t dsm.BackupTask) string {
	s := t.Schedule.Schedule
	if t.Schedule.Enabled == nil || !*t.Schedule.Enabled {
		return ""
	}
	days := "daily"
	if s.WeekDays != "0,1,2,3,4,5,6" {
		var names []string
		for d := range strings.SplitSeq(s.WeekDays, ",") {
			if n, ok := weekNames[strings.TrimSpace(d)]; ok {
				names = append(names, n)
			}
		}
		days = "on " + strings.Join(names, ",")
	}
	text := fmt.Sprintf("%s at %02d:%02d", days, s.Hour, s.Minute)
	if s.RepeatHour > 0 || s.RepeatMin > 0 {
		text += " (repeats during the day)"
	}
	return text
}

func printBackups(out io.Writer, r *backupReport) error {
	if len(r.Tasks) == 0 {
		_, err := fmt.Fprintf(out, "No Hyper Backup task.\n\n%s\n", r.Note)
		return err
	}
	w := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
	fmt.Fprintln(w, "NAME\tLAST RESULT\tLAST SUCCESS\tNEXT RUN\tSOURCES\tTARGET")
	for _, t := range r.Tasks {
		success := "?"
		if t.LastSuccess != nil {
			success = orDash(*t.LastSuccess)
		}
		next := orDash(t.NextRun)
		if t.ScheduleEnabled != nil && !*t.ScheduleEnabled {
			next = "schedule off"
		}
		result := orDash(t.LastResult)
		if t.Modified != nil && *t.Modified {
			result += " (settings changed since)"
		}
		sources := "?"
		if t.Shares != nil {
			sources = orDash(strings.Join(append(append([]string{}, t.Shares...), t.Apps...), ", "))
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", t.Name, result, success, next, sources, t.Target)
		for _, e := range t.Errors {
			fmt.Fprintf(w, "  error: %s\t\t\t\t\t\n", e)
		}
	}
	if err := w.Flush(); err != nil {
		return err
	}
	_, err := fmt.Fprintf(out, "\n%s\n", r.Note)
	return err
}
