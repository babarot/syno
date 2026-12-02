package dsm

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"strconv"
)

// allItems asks a list method for every item at once. Without it DSM may
// answer only the first page.
var allItems = url.Values{"offset": {"0"}, "limit": {"-1"}}

// listOf decodes a list answer whose items are under key, and fails when
// the key is missing or the items fall short of "total". A list whose key
// was renamed would otherwise decode to an empty list without an error,
// which reads as "there are none".
func listOf[T any](api, method string, data json.RawMessage, key string) ([]T, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, fmt.Errorf("%s.%s: decode data: %w", api, method, err)
	}
	raw, ok := fields[key]
	if !ok {
		return nil, fmt.Errorf("%s.%s: the answer has no %q", api, method, key)
	}
	var items []T
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("%s.%s: decode %s: %w", api, method, key, err)
	}
	if t, ok := fields["total"]; ok {
		var total int
		if err := json.Unmarshal(t, &total); err == nil && total != len(items) {
			return nil, fmt.Errorf("%s.%s: got %d of %d %s", api, method, len(items), total, key)
		}
	}
	return items, nil
}

// User is one entry of SYNO.Core.User list: a local user. The list holds no
// accounts of a directory such as LDAP.
type User struct {
	Name        string `json:"name"`
	Email       string `json:"email"`
	Description string `json:"description"`
	// Expired is "now" for a disabled account and "normal" otherwise.
	Expired string `json:"expired"`
	// TwoFactor is whether the user has turned on 2FA with codes from an
	// authenticator app. Whether it covers Secure SignIn is not known.
	TwoFactor bool `json:"2fa_status"`
}

// Disabled reports whether the account cannot sign in.
func (u User) Disabled() bool { return u.Expired == "now" }

// Users lists the local users. The email address is asked for and returned;
// passwords are not part of the answer.
func (c *Client) Users(ctx context.Context) ([]User, error) {
	params := url.Values{"additional": {`["email","description","expired","2fa_status"]`}}
	maps.Copy(params, allItems)
	var raw json.RawMessage
	if err := c.Call(ctx, "SYNO.Core.User", 1, "list", params, &raw); err != nil {
		return nil, err
	}
	return listOf[User]("SYNO.Core.User", "list", raw, "users")
}

// GroupMember is one entry of SYNO.Core.Group.Member list.
type GroupMember struct {
	Name        string `json:"name"`
	UID         int    `json:"uid"`
	Description string `json:"description"`
}

// GroupMembers lists the members of a group, such as "administrators".
func (c *Client) GroupMembers(ctx context.Context, group string) ([]GroupMember, error) {
	params := url.Values{"group": {group}}
	maps.Copy(params, allItems)
	var raw json.RawMessage
	if err := c.Call(ctx, "SYNO.Core.Group.Member", 1, "list", params, &raw); err != nil {
		return nil, err
	}
	return listOf[GroupMember]("SYNO.Core.Group.Member", "list", raw, "users")
}

// TwoFactorEnforcement returns who DSM requires to use 2FA, such as "none".
func (c *Client) TwoFactorEnforcement(ctx context.Context) (string, error) {
	var out struct {
		Option *string `json:"otp_enforce_option"`
	}
	if err := c.Call(ctx, "SYNO.Core.OTP.EnforcePolicy", 1, "get", nil, &out); err != nil {
		return "", err
	}
	if out.Option == nil {
		return "", fmt.Errorf("SYNO.Core.OTP.EnforcePolicy.get: the answer has no %q", "otp_enforce_option")
	}
	return *out.Option, nil
}

// ScheduledTask is one entry of SYNO.Core.TaskScheduler list, which holds both the
// scheduled tasks and the ones triggered by an event. The command a task
// runs ("action") is left out on purpose: it is free text that can hold
// secrets.
type ScheduledTask struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	// Type is like "script" for a scheduled user-defined script and
	// "event_script" for one triggered by an event.
	Type    string `json:"type"`
	Enabled bool   `json:"enable"`
	// Owner is the user the task runs as, which DSM shows as its owner.
	Owner string `json:"owner"`
	// NextTrigger is like "2026-12-02 00:00", or the event, such as
	// "shutdown", for a task triggered by one.
	NextTrigger string `json:"next_trigger_time"`
}

// Tasks lists the tasks of Task Scheduler.
func (c *Client) Tasks(ctx context.Context) ([]ScheduledTask, error) {
	var raw json.RawMessage
	if err := c.Call(ctx, "SYNO.Core.TaskScheduler", 3, "list", allItems, &raw); err != nil {
		return nil, err
	}
	return listOf[ScheduledTask]("SYNO.Core.TaskScheduler", "list", raw, "tasks")
}

// TaskSchedule is when a scheduled task runs, as DSM stores it.
type TaskSchedule struct {
	// DateType is DSM's kind of schedule. Its values are not documented.
	DateType int `json:"date_type"`
	// Date is the first day, like "2026/12/1".
	Date string `json:"date"`
	// WeekDays lists the days it runs, 0 for Sunday, like "0,1,2,3,4,5,6".
	WeekDays string `json:"week_day"`
	Hour     int    `json:"hour"`
	Minute   int    `json:"minute"`
	// RepeatHour and RepeatMin are DSM's settings for running again during
	// the day, and LastWorkHour the last hour to run. 0 means no repeat
	// as far as seen.
	RepeatHour   int `json:"repeat_hour"`
	RepeatMin    int `json:"repeat_min"`
	LastWorkHour int `json:"last_work_hour"`
}

// TaskNotify is whether DSM mails the result of a task.
type TaskNotify struct {
	Enabled bool   `json:"notify_enable"`
	OnError bool   `json:"notify_if_error"`
	Mail    string `json:"notify_mail"`
}

// TaskDetail is what SYNO.Core.TaskScheduler get adds for a scheduled
// task. The script ("extra.script") is left out.
type TaskDetail struct {
	Schedule TaskSchedule
	Notify   TaskNotify
}

// TaskDetail returns the schedule and notification of a scheduled task.
// Tasks triggered by an event answer an error; see EventTasks.
func (c *Client) TaskDetail(ctx context.Context, id int) (*TaskDetail, error) {
	var out struct {
		Schedule *TaskSchedule `json:"schedule"`
		Extra    TaskNotify    `json:"extra"`
	}
	params := url.Values{"id": {strconv.Itoa(id)}}
	if err := c.Call(ctx, "SYNO.Core.TaskScheduler", 3, "get", params, &out); err != nil {
		return nil, err
	}
	if out.Schedule == nil {
		return nil, fmt.Errorf("SYNO.Core.TaskScheduler.get: the answer has no %q", "schedule")
	}
	return &TaskDetail{Schedule: *out.Schedule, Notify: out.Extra}, nil
}

// EventTask is one entry of SYNO.Core.EventScheduler list: a task triggered
// by an event. The script ("operation") is left out.
type EventTask struct {
	Name string `json:"task_name"`
	// Event is like "bootup" or "shutdown".
	Event       string `json:"event"`
	Enabled     bool   `json:"enable"`
	Description string `json:"description"`
	// DependOn is the task that has to finish first, or "".
	DependOn string `json:"depend_on_task"`
	// Owner maps the uid of the user the task runs as to its name, like
	// {"0": "root"}.
	Owner map[string]string `json:"owner"`
	TaskNotify
}

// EventTasks lists the tasks triggered by an event, such as boot-up.
func (c *Client) EventTasks(ctx context.Context) ([]EventTask, error) {
	var raw json.RawMessage
	if err := c.Call(ctx, "SYNO.Core.EventScheduler", 1, "list", nil, &raw); err != nil {
		return nil, err
	}
	var tasks []EventTask
	if err := json.Unmarshal(raw, &tasks); err != nil {
		return nil, fmt.Errorf("SYNO.Core.EventScheduler.list: decode data: %w", err)
	}
	return tasks, nil
}

// TaskScript returns the script a scheduled task runs. It can hold
// secrets: callers must not show or store it, only fingerprint it.
func (c *Client) TaskScript(ctx context.Context, id int) (string, error) {
	var out struct {
		Extra struct {
			Script *string `json:"script"`
		} `json:"extra"`
	}
	params := url.Values{"id": {strconv.Itoa(id)}}
	if err := c.Call(ctx, "SYNO.Core.TaskScheduler", 3, "get", params, &out); err != nil {
		return "", err
	}
	if out.Extra.Script == nil {
		return "", fmt.Errorf("SYNO.Core.TaskScheduler.get: the answer has no %q", "extra.script")
	}
	return *out.Extra.Script, nil
}

// EventTaskScripts returns the script of each task triggered by an event,
// by task name. Like TaskScript, the scripts must only be fingerprinted.
func (c *Client) EventTaskScripts(ctx context.Context) (map[string]string, error) {
	var raw json.RawMessage
	if err := c.Call(ctx, "SYNO.Core.EventScheduler", 1, "list", nil, &raw); err != nil {
		return nil, err
	}
	var tasks []struct {
		Name      string  `json:"task_name"`
		Operation *string `json:"operation"`
	}
	if err := json.Unmarshal(raw, &tasks); err != nil {
		return nil, fmt.Errorf("SYNO.Core.EventScheduler.list: decode data: %w", err)
	}
	// A task without an operation is left out; the caller fails when it
	// needs the script of one.
	scripts := make(map[string]string, len(tasks))
	for _, t := range tasks {
		if t.Operation != nil {
			scripts[t.Name] = *t.Operation
		}
	}
	return scripts, nil
}
