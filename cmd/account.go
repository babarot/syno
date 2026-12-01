package cmd

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/babarot/syno/internal/dsm"
)

func newAccountCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "account",
		Short: "Inspect who can sign in and what runs on the NAS",
	}
	c.AddCommand(newAccountListCmd())
	return c
}

func newAccountListCmd() *cobra.Command {
	var asJSON bool

	c := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List the users, the administrators and the scheduled tasks",
		Long: `List the local users with whether each is disabled, an administrator and
using 2FA, who DSM requires to use 2FA, and the tasks of Task Scheduler with
the user each runs as and when it runs next.

A task that runs a user-defined script as root is marked. The script itself
is not shown, since it can hold secrets; open the task in DSM to read it.

A part that DSM does not answer shows the error in its place, and the
rest is still shown. In JSON its list is null, which is not the same as
empty.`,
		Example: `  syno account list
  syno account list --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			list, err := listAccounts(cmd.Context())
			if err != nil {
				return err
			}
			if asJSON {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(list)
			}
			return printAccounts(os.Stdout, list)
		},
	}

	c.Flags().BoolVar(&asJSON, "json", false, "Output as JSON")

	return c
}

// accountList is the JSON of syno account list --json and the
// syno_accounts MCP tool. Each part has its own error, so that one API DSM
// does not answer leaves the others. The list of a part that could not be
// read is null, not empty, so that it does not read as "there are none".
type accountList struct {
	Host           string           `json:"host"`
	Users          userSection      `json:"users"`
	Administrators adminSection     `json:"administrators"`
	TwoFactor      twoFactorSection `json:"two_factor"`
	Tasks          taskSection      `json:"tasks"`
}

type userSection struct {
	Items []userRow `json:"items"`
	Error string    `json:"error,omitempty"`
}

type userRow struct {
	Name        string `json:"name"`
	Email       string `json:"email,omitempty"`
	Description string `json:"description,omitempty"`
	Disabled    bool   `json:"disabled"`
	// Admin is nil when the administrators could not be read.
	Admin     *bool `json:"admin,omitempty"`
	TwoFactor bool  `json:"two_factor"`
}

type adminSection struct {
	Members []string `json:"members"`
	Error   string   `json:"error,omitempty"`
}

type twoFactorSection struct {
	// Enforce is who DSM requires to use 2FA, such as "none".
	Enforce string `json:"enforce,omitempty"`
	Error   string `json:"error,omitempty"`
}

type taskSection struct {
	Items []taskRow `json:"items"`
	Error string    `json:"error,omitempty"`
}

type taskRow struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Enabled bool   `json:"enabled"`
	RunAs   string `json:"run_as"`
	// RootScript is true for a user-defined script that runs as root.
	RootScript bool `json:"root_script"`
	// NextRun is a time like "2026-12-02 00:00", or the event for a task
	// triggered by one.
	NextRun string `json:"next_run"`
	// Event is set for a task triggered by an event, like "bootup".
	Event       string            `json:"event,omitempty"`
	Description string            `json:"description,omitempty"`
	DependsOn   string            `json:"depends_on,omitempty"`
	Schedule    *dsm.TaskSchedule `json:"schedule,omitempty"`
	Notify      *taskNotify       `json:"notify,omitempty"`
	// Error is why the details of the task could not be read.
	Error string `json:"error,omitempty"`
}

type taskNotify struct {
	Enabled bool   `json:"enabled"`
	OnError bool   `json:"on_error_only"`
	Mail    string `json:"mail,omitempty"`
}

func newTaskNotify(n dsm.TaskNotify) *taskNotify {
	return &taskNotify{Enabled: n.Enabled, OnError: n.OnError, Mail: n.Mail}
}

// accountSource is the part of dsm.Client that readAccounts uses.
type accountSource interface {
	Users(ctx context.Context) ([]dsm.User, error)
	GroupMembers(ctx context.Context, group string) ([]dsm.GroupMember, error)
	TwoFactorEnforcement(ctx context.Context) (string, error)
	Tasks(ctx context.Context) ([]dsm.ScheduledTask, error)
	TaskDetail(ctx context.Context, id int) (*dsm.TaskDetail, error)
	EventTasks(ctx context.Context) ([]dsm.EventTask, error)
}

// listAccounts reads the accounts as syno account list shows them.
func listAccounts(ctx context.Context) (*accountList, error) {
	client, release, err := connect(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	return readAccounts(ctx, client.Base, client)
}

// readAccounts is listAccounts with a client that is already logged in. It
// fails only when no part could be read, which is most likely a session or
// permission problem rather than a missing API.
func readAccounts(ctx context.Context, host string, src accountSource) (*accountList, error) {
	var (
		wg                                        sync.WaitGroup
		users                                     []dsm.User
		admins                                    []dsm.GroupMember
		enforce                                   string
		tasks                                     []taskRow
		errUsers, errAdmins, errEnforce, errTasks error
	)
	wg.Go(func() { users, errUsers = src.Users(ctx) })
	wg.Go(func() { admins, errAdmins = src.GroupMembers(ctx, "administrators") })
	wg.Go(func() { enforce, errEnforce = src.TwoFactorEnforcement(ctx) })
	wg.Go(func() { tasks, errTasks = readTasks(ctx, src) })
	wg.Wait()

	if errUsers != nil && errAdmins != nil && errEnforce != nil && errTasks != nil {
		return nil, errUsers
	}

	l := &accountList{Host: host}

	isAdmin := map[string]bool{}
	if errAdmins != nil {
		l.Administrators.Error = errAdmins.Error()
	} else {
		l.Administrators.Members = []string{}
		for _, m := range admins {
			l.Administrators.Members = append(l.Administrators.Members, m.Name)
			isAdmin[m.Name] = true
		}
		slices.Sort(l.Administrators.Members)
	}

	if errUsers != nil {
		l.Users.Error = errUsers.Error()
	} else {
		l.Users.Items = []userRow{}
		for _, u := range users {
			r := userRow{Name: u.Name, Email: u.Email, Description: u.Description, Disabled: u.Disabled(), TwoFactor: u.TwoFactor}
			if errAdmins == nil {
				admin := isAdmin[u.Name]
				r.Admin = &admin
			}
			l.Users.Items = append(l.Users.Items, r)
		}
		slices.SortFunc(l.Users.Items, func(a, b userRow) int { return cmp.Compare(a.Name, b.Name) })
	}

	if errEnforce != nil {
		l.TwoFactor.Error = errEnforce.Error()
	} else {
		l.TwoFactor.Enforce = enforce
	}

	if errTasks != nil {
		l.Tasks.Error = errTasks.Error()
	} else {
		l.Tasks.Items = tasks
	}
	return l, nil
}

// readTasks lists the tasks with the details of each: the schedule of a
// scheduled task, and the event of one triggered by an event. A task whose
// details cannot be read is still listed, with the error.
func readTasks(ctx context.Context, src accountSource) ([]taskRow, error) {
	tasks, err := src.Tasks(ctx)
	if err != nil {
		return nil, err
	}

	var (
		events    map[string]dsm.EventTask
		errEvents error
	)
	if slices.ContainsFunc(tasks, func(t dsm.ScheduledTask) bool { return isEventTask(t.Type) }) {
		var list []dsm.EventTask
		list, errEvents = src.EventTasks(ctx)
		events = map[string]dsm.EventTask{}
		for _, e := range list {
			events[e.Name] = e
		}
	}

	rows := make([]taskRow, len(tasks))
	var wg sync.WaitGroup
	for i, t := range tasks {
		r := &rows[i]
		*r = taskRow{Name: t.Name, Type: t.Type, Enabled: t.Enabled, RunAs: t.Owner, NextRun: t.NextTrigger}
		r.RootScript = isScriptTask(t.Type) && t.Owner == "root"
		if isEventTask(t.Type) {
			switch e, ok := events[t.Name]; {
			case errEvents != nil:
				r.Error = errEvents.Error()
			case !ok:
				r.Error = "not found in SYNO.Core.EventScheduler list"
			default:
				r.Event = e.Event
				r.Description = e.Description
				r.DependsOn = e.DependOn
				r.Notify = newTaskNotify(e.TaskNotify)
			}
			continue
		}
		wg.Go(func() {
			d, err := src.TaskDetail(ctx, t.ID)
			if err != nil {
				r.Error = err.Error()
				return
			}
			r.Schedule = &d.Schedule
			r.Notify = newTaskNotify(d.Notify)
		})
	}
	wg.Wait()

	slices.SortStableFunc(rows, func(a, b taskRow) int { return cmp.Compare(a.Name, b.Name) })
	return rows, nil
}

// isEventTask reports whether a task of this type is triggered by an
// event, whose details are in SYNO.Core.EventScheduler.
func isEventTask(typ string) bool { return strings.HasPrefix(typ, "event_") }

// isScriptTask reports whether a task of this type runs a user-defined
// script.
func isScriptTask(typ string) bool { return typ == "script" || typ == "event_script" }

func printAccounts(out io.Writer, l *accountList) error {
	var errs []error

	fmt.Fprintln(out, "USERS")
	if l.Users.Error != "" {
		fmt.Fprintf(out, "  error: %s\n", l.Users.Error)
	} else {
		w := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
		fmt.Fprintln(w, "NAME\tSTATUS\tADMIN\t2FA\tEMAIL")
		for _, u := range l.Users.Items {
			status := "active"
			if u.Disabled {
				status = "disabled"
			}
			admin := "?"
			if u.Admin != nil {
				admin = yesNo(*u.Admin)
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", u.Name, status, admin, yesNo(u.TwoFactor), orDash(u.Email))
		}
		errs = append(errs, w.Flush())
	}

	fmt.Fprintln(out)
	fmt.Fprint(out, "ADMINISTRATORS  ")
	if l.Administrators.Error != "" {
		fmt.Fprintf(out, "error: %s\n", l.Administrators.Error)
	} else {
		fmt.Fprintln(out, orDash(strings.Join(l.Administrators.Members, ", ")))
	}
	fmt.Fprint(out, "2FA REQUIRED    ")
	if l.TwoFactor.Error != "" {
		fmt.Fprintf(out, "error: %s\n", l.TwoFactor.Error)
	} else {
		fmt.Fprintln(out, l.TwoFactor.Enforce)
	}

	fmt.Fprintln(out)
	fmt.Fprintln(out, "TASKS")
	switch {
	case l.Tasks.Error != "":
		fmt.Fprintf(out, "  error: %s\n", l.Tasks.Error)
	case len(l.Tasks.Items) == 0:
		fmt.Fprintln(out, "  none")
	default:
		w := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
		fmt.Fprintln(w, "NAME\tTYPE\tRUN AS\tENABLED\tNEXT RUN")
		for _, t := range l.Tasks.Items {
			runAs := t.RunAs
			if t.RootScript {
				runAs += " (script)"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", t.Name, t.Type, orDash(runAs), yesNo(t.Enabled), orDash(t.NextRun))
		}
		errs = append(errs, w.Flush())
	}
	return errors.Join(errs...)
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}
