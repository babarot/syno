package dsm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
)

// BackupTask is one task of Hyper Backup, as SYNO.Backup.Task list answers
// with the fields its own page asks for. Fields a verdict depends on are
// pointers, nil when DSM did not answer them. The destination's
// credentials are in other APIs, which syno does not call.
type BackupTask struct {
	ID   int    `json:"task_id"`
	Name string `json:"name"`
	// Type is like "share:local", TransferType like "local".
	Type         string `json:"type"`
	TransferType string `json:"transfer_type"`
	TargetType   string `json:"target_type"`
	TargetID     string `json:"target_id"`
	Encrypted    bool   `json:"data_enc"`
	// State is "backupable" for a task that can run. Other values seen in
	// DSM's page are "unauth", "endofservice", "broken" and "error_detect".
	State *string `json:"state"`
	// Status is what the task is doing now, like "none" or "backup".
	Status *string `json:"status"`
	// LastResult is the result of the last run, like "done", "failed" or
	// "partial", or "backingup" while one runs.
	LastResult *string `json:"last_bkp_result"`
	// LastStart and LastEnd are the last run's times, like
	// "2026/12/02 03:00:01".
	LastStart string `json:"last_bkp_time"`
	LastEnd   string `json:"last_bkp_end_time"`
	// NextRun is like "2026/12/03 03:00".
	NextRun *string `json:"next_bkp_time"`
	// Modified is whether the settings changed after the last run, so the
	// last result is not about the current settings.
	Modified *bool `json:"is_modified"`
	Schedule struct {
		Enabled  *bool `json:"schedule_enable"`
		Schedule struct {
			WeekDays string `json:"week_name"`
			Hour     int    `json:"hour"`
			Minute   int    `json:"min"`
			// RepeatHour and RepeatMin are DSM's settings for running again
			// during the day; 0 means no repeat as far as seen.
			RepeatHour int `json:"repeat_hour"`
			RepeatMin  int `json:"repeat_min"`
		} `json:"schedule"`
	} `json:"schedule"`
}

// backupFields are the fields Hyper Backup's own page asks for.
const backupFields = `["schedule","next_bkp_time","last_bkp_time","last_bkp_result:Backupable","is_modified","last_bkp_end_time"]`

// BackupTasks lists the Hyper Backup tasks. Only version 1 is known to
// answer with these fields.
func (c *Client) BackupTasks(ctx context.Context) ([]BackupTask, error) {
	var raw json.RawMessage
	params := url.Values{"additional": {backupFields}}
	if err := c.Call(ctx, "SYNO.Backup.Task", 1, "list", params, &raw); err != nil {
		return nil, err
	}
	return listOf[BackupTask]("SYNO.Backup.Task", "list", raw, "task_list")
}

// BackupStatus is what SYNO.Backup.Task status adds for one task: when it
// last succeeded.
type BackupStatus struct {
	// LastSuccess is like "2026/12/02 03:02:55". Whether a task that never
	// succeeded answers it empty or without it has not been seen; either
	// is reported as not known.
	LastSuccess string
}

// BackupStatus returns when a task last succeeded, the way Hyper Backup's
// page asks for it.
func (c *Client) BackupStatus(ctx context.Context, id int) (*BackupStatus, error) {
	var out struct {
		LastSuccess *string `json:"last_bkp_success_time"`
	}
	params := url.Values{
		"task_id":    {strconv.Itoa(id)},
		"blOnline":   {"true"},
		"additional": {`["last_bkp_time","next_bkp_time","last_bkp_result","is_modified","last_bkp_success_time"]`},
	}
	if err := c.Call(ctx, "SYNO.Backup.Task", 1, "status", params, &out); err != nil {
		return nil, err
	}
	if out.LastSuccess == nil {
		return nil, fmt.Errorf("SYNO.Backup.Task.status: the answer has no %q", "last_bkp_success_time")
	}
	return &BackupStatus{LastSuccess: *out.LastSuccess}, nil
}

// BackupSources are what a task backs up.
type BackupSources struct {
	Shares []string
	// Apps are the display names, like "DNS Server".
	Apps []string
}

// BackupSources returns the shared folders and apps a task backs up.
func (c *Client) BackupSources(ctx context.Context, id int) (*BackupSources, error) {
	var out struct {
		Source *struct {
			Shares map[string]json.RawMessage `json:"share_list"`
			Apps   []string                   `json:"app_name_list"`
		} `json:"source"`
	}
	if err := c.Call(ctx, "SYNO.Backup.Task", 1, "get", url.Values{"task_id": {strconv.Itoa(id)}}, &out); err != nil {
		return nil, err
	}
	if out.Source == nil {
		return nil, fmt.Errorf("SYNO.Backup.Task.get: the answer has no %q", "source")
	}
	s := &BackupSources{Shares: []string{}, Apps: []string{}}
	for name := range out.Source.Shares {
		s.Shares = append(s.Shares, name)
	}
	sort.Strings(s.Shares)
	s.Apps = append(s.Apps, out.Source.Apps...)
	return s, nil
}
