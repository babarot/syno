package doctor

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/babarot/syno/internal/baseline"
	"github.com/babarot/syno/internal/dsm"
	"github.com/babarot/syno/internal/notify"
)

func checkReboot(ctx context.Context, env *Env) (Result, error) {
	need, err := env.Source.NeedReboot(ctx)
	if err != nil {
		return Result{}, err
	}
	var f findings
	if need {
		f.add(Warn, "a reboot is pending to finish an update")
	}
	return f.result("no reboot pending"), nil
}

func checkDSMUpdate(ctx context.Context, env *Env) (Result, error) {
	up, err := env.Source.CheckUpgrade(ctx)
	if err != nil {
		return Result{}, err
	}
	var f findings
	if u := up.Update; u.Available {
		if u.VersionDetails.IsSecurityVersion {
			f.add(Warn, "%s is available (security update)", u.Version)
		} else {
			f.add(Warn, "%s is available", u.Version)
		}
	}
	return f.result("DSM is up to date"), nil
}

// securityLevels maps the Security Advisor's severities to a Level.
// "safe" and "info" are OK.
var securityLevels = map[string]Level{
	"warning":   Warn,
	"outOfDate": Warn,
	"risk":      Fail,
	"danger":    Fail,
}

func checkSecurityAdvisor(ctx context.Context, env *Env) (Result, error) {
	scan, err := env.Source.SecurityScan(ctx)
	if err != nil {
		return Result{}, err
	}
	var f findings

	// The result of each check names what failed. When it cannot be read,
	// or names nothing, the counts per category still count, so that the
	// two disagreeing never hides a finding.
	var unread []string
	rules, rulesErr := env.Source.SecurityRules(ctx)
	if rulesErr != nil {
		unread = append(unread, fmt.Sprintf("the result of each check could not be read: %v", rulesErr))
	}
	sort.Slice(rules, func(i, j int) bool { return rules[i].ID < rules[j].ID })
	for _, r := range rules {
		switch {
		case r.Status == "pass":
		case containsAny(strings.ToLower(r.Status), securityFailed):
			level, ok := securityLevels[r.Severity]
			if !ok {
				level = Warn
			}
			f.add(level, "%s: %s (%s)", r.ID, r.Status, r.Severity)
		default:
			unread = append(unread, fmt.Sprintf("%s: status %q is not one syno knows", r.ID, r.Status))
		}
	}
	// The counts per category always count too, so that a check named with
	// a light severity, or the two disagreeing, never hides a finding.
	categories := make([]string, 0, len(scan.Items))
	for name := range scan.Items {
		categories = append(categories, name)
	}
	sort.Strings(categories)
	for _, name := range categories {
		item := scan.Items[name]
		var counts []string
		level := OK
		for _, sev := range []string{"danger", "risk", "warning", "outOfDate"} {
			if n := item.Fail[sev]; n > 0 {
				counts = append(counts, fmt.Sprintf("%d %s", n, sev))
				level = max(level, securityLevels[sev])
			}
		}
		level = max(level, securityLevels[item.FailSeverity])
		if level != OK {
			f.add(level, "%s: %s", name, strings.Join(counts, ", "))
		}
	}

	scope, scopeUnread := securityScope(ctx, env, &f)
	for _, u := range append(unread, scopeUnread...) {
		f.add(Unknown, "%s", u)
	}

	last := int64(scan.LastScanTime)
	if last == 0 {
		f.add(Warn, "Security Advisor has never run")
		return f.result(""), nil
	}
	age := env.Now.Sub(time.Unix(last, 0))
	if age > env.Thresholds.SecurityScanAgeWarn {
		f.add(Warn, "last scan was %s ago", days(age))
	}
	return f.result(fmt.Sprintf("no findings in %s, last scan %s ago", scope, days(age))), nil
}

// securityFailed are the words of a check's status that mean it found
// something. Only "pass" has been seen; a status with none of these words
// is reported as unknown rather than guessed at.
var securityFailed = []string{"fail", "risk", "warn", "danger", "outofdate"}

// securityScope tells how much the checklist Security Advisor scans with
// covers, and warns when it enables fewer than half the checks of DSM's
// home checklist: "no findings" means little when almost nothing is
// checked. It returns a phrase like "31 checks (home checklist)", and what
// could not be read.
func securityScope(ctx context.Context, env *Env, f *findings) (string, []string) {
	group, err := env.Source.SecurityChecklist(ctx)
	if err != nil {
		return "the checks run", []string{fmt.Sprintf("the checklist could not be read: %v", err)}
	}
	enabled := func(g string) (int, error) {
		rules, err := env.Source.SecurityChecklistRules(ctx, g)
		if err != nil {
			return 0, err
		}
		n := 0
		for _, r := range rules {
			if r.Enabled {
				n++
			}
		}
		return n, nil
	}
	n, err := enabled(group)
	if err != nil {
		return "the checks run", []string{fmt.Sprintf("the %s checklist could not be read: %v", group, err)}
	}
	scope := fmt.Sprintf("%s (%s checklist)", plural(n, "check"), group)
	if group == "home" || group == "company" {
		return scope, nil
	}
	home, err := enabled("home")
	if err != nil {
		return scope, []string{fmt.Sprintf("the home checklist could not be read to compare: %v", err)}
	}
	if 2*n < home {
		f.add(Warn, "the %s checklist enables %s, the home checklist %d: choose a fuller checklist in Security Advisor", group, plural(n, "check"), home)
	}
	return scope, nil
}

// upsOnline and upsOnBattery are the parts of the UPS status that tell
// line power from battery. Only "usb_ups_status_unknown", with no UPS
// connected, has been seen; these are the words DSM is expected to use.
var (
	upsOnline    = []string{"online", "_ol"}
	upsOnBattery = []string{"battery", "_ob", "_lb"}
)

func checkUPS(ctx context.Context, env *Env) (Result, error) {
	u, err := env.Source.UPS(ctx)
	if err != nil {
		return Result{}, err
	}
	if !u.Enabled {
		return Result{Level: OK, Summary: "no UPS is used"}, nil
	}
	var f findings
	status := strings.ToLower(u.Status)
	switch {
	case u.Mode == "SLAVE" && !u.USBConnected && strings.HasPrefix(status, "usb_"):
		f.add(Warn, "UPS support is on but no USB UPS is connected")
	case containsAny(status, upsOnBattery):
		f.add(Warn, "the NAS runs on the UPS battery (%s charge, %d s left; status %q, unverified)", charge(u.Charge), u.Runtime, u.Status)
	case containsAny(status, upsOnline):
		switch {
		case u.Charge == nil:
			f.add(Unknown, "the UPS does not report its charge (status %q)", u.Status)
		case *u.Charge < 50:
			f.add(Warn, "the UPS battery is at %d%% (status %q, unverified)", *u.Charge, u.Status)
		}
	default:
		f.add(Unknown, "UPS status %q is not one syno knows (unverified)", u.Status)
	}
	return f.result(fmt.Sprintf("on line power, battery %s (status %q, unverified)", charge(u.Charge), u.Status)), nil
}

func charge(c *int) string {
	if c == nil {
		return "?"
	}
	return fmt.Sprintf("%d%%", *c)
}

func containsAny(s string, parts []string) bool {
	for _, p := range parts {
		if strings.Contains(s, p) {
			return true
		}
	}
	return false
}

// channel is one way DSM can deliver a notification.
type channel struct {
	name string
	// ready is whether it is on and has somewhere to deliver to.
	ready bool
	err   error
}

func checkNotifications(ctx context.Context, env *Env) (Result, error) {
	var chs []channel
	mail, recipients, err := env.Source.MailNotification(ctx)
	chs = append(chs, channel{"mail", mail && recipients > 0, err})
	push, devices, err := env.Source.PushNotification(ctx)
	chs = append(chs, channel{"push", push && devices > 0, err})
	hooks, err := env.Source.WebhookNotification(ctx)
	chs = append(chs, channel{"webhook", hooks > 0, err})
	sms, numbers, err := env.Source.SMSNotification(ctx)
	chs = append(chs, channel{"SMS", sms && numbers > 0, err})

	var ready, unread []string
	for _, c := range chs {
		switch {
		case c.err != nil:
			unread = append(unread, c.name)
		case c.ready:
			ready = append(ready, c.name)
		}
	}
	if len(ready) > 0 {
		return Result{Level: OK, Summary: "a destination is set for " + strings.Join(ready, ", ")}, nil
	}
	if len(unread) > 0 {
		return Result{Level: Unknown, Summary: "no destination found, and " + strings.Join(unread, ", ") + " could not be read"}, nil
	}
	return Result{Level: Warn, Summary: "DSM has nowhere to send notifications: set up mail, push, a webhook or SMS in Control Panel > Notification"}, nil
}

func checkCertificates(ctx context.Context, env *Env) (Result, error) {
	certs, err := env.Source.Certificates(ctx)
	if err != nil {
		return Result{}, err
	}
	th := env.Thresholds
	var f findings
	var soonest time.Duration = -1
	for _, c := range certs {
		name := certName(c)
		if c.IsBroken {
			f.add(Fail, "%s is broken", name)
			continue
		}
		expiry, err := c.Expiry()
		if err != nil {
			f.add(Warn, "%s has an unreadable expiry %q", name, c.ValidTill)
			continue
		}
		left := expiry.Sub(env.Now)
		used := len(c.Services) > 0
		switch {
		case left <= 0 && used:
			f.add(Fail, "%s expired %s ago and is used by %s", name, days(-left), plural(len(c.Services), "service"))
		case left <= 0:
			f.add(Warn, "%s expired %s ago (not used by any service)", name, days(-left))
		case c.Renewable && left < th.RenewableCertExpiryWarn:
			f.add(Warn, "%s expires in %s, automatic renewal may be failing", name, days(left))
		case !c.Renewable && left < th.CertExpiryWarn:
			f.add(Warn, "%s expires in %s", name, days(left))
		}
		if left > 0 && (soonest < 0 || left < soonest) {
			soonest = left
		}
	}
	if len(certs) == 0 {
		return f.result("no certificates"), nil
	}
	return f.result(fmt.Sprintf("%s valid, next expiry in %s", plural(len(certs), "certificate"), days(soonest))), nil
}

// certName names a certificate the way DSM lists it: its description, or its
// common name when there is none.
func certName(c dsm.Certificate) string {
	name := c.Desc
	if name == "" {
		name = c.Subject.CommonName
	}
	if name == "" {
		name = c.ID
	}
	if c.IsDefault {
		name += " (default)"
	}
	return fmt.Sprintf("certificate %q", name)
}

// notificationsKept is how many notifications DSM keeps (DSM 7.2.2). When
// it holds that many, older ones may be gone.
const notificationsKept = 30

// recentWindow is how far back recent-errors looks.
const recentWindow = 7 * 24 * time.Hour

// checkRecentErrors reports the error notifications of the last 7 days by
// their template key, category and time only. Their text is not shown:
// doctor's results go to MCP as they are, with no masking of text that
// someone other than DSM chose; syno notification shows it masked.
func checkRecentErrors(ctx context.Context, env *Env) (Result, error) {
	items, err := env.Source.Notifications(ctx)
	if err != nil {
		return Result{}, err
	}
	since := env.Now.Add(-recentWindow)
	keys := make([]string, len(items))
	oldest := env.Now
	for i, n := range items {
		keys[i] = n.Title
		if t := time.Unix(n.Time, 0); t.Before(oldest) {
			oldest = t
		}
	}
	// Whether a notification is an error comes from its own level, so a
	// table that cannot be read only leaves keys and categories unknown;
	// it is still reported in the details.
	tables, names, tableErrs := notify.LoadTables(keys,
		func(pkg string) (notify.Table, error) { return env.Source.NotificationTemplates(ctx, pkg) },
		func() ([]string, error) {
			pkgs, err := env.Source.Packages(ctx)
			ids := make([]string, len(pkgs))
			for i, p := range pkgs {
				ids[i] = p.ID
			}
			return ids, err
		})

	var errs []string
	var other int
	for _, n := range items {
		t := time.Unix(n.Time, 0)
		if t.Before(since) {
			continue
		}
		r := notify.Render(notify.Notification{Key: n.Title, Level: n.Level, Msg: n.Msg}, names, tables, notify.Options{Mask: true})
		switch r.Level {
		case "error":
			errs = append(errs, fmt.Sprintf("%s %s: %s", t.Format("2006-01-02 15:04"), r.Category, r.Key))
		case "warn", "info":
		default:
			// A level DSM uses beyond the three is counted, not dropped.
			other++
		}
	}
	if other > 0 {
		errs = append(errs, fmt.Sprintf("%s of a level syno does not know", plural(other, "notification")))
	}
	var notes []string
	for _, e := range tableErrs {
		notes = append(notes, "template table not read, so keys show as (unknown): "+e)
	}
	if len(errs) > 0 {
		return Result{
			Level:   Warn,
			Summary: fmt.Sprintf("%s in the last 7 days (syno notification --level error shows them)", plural(len(errs), "error notification")),
			Details: append(errs, notes...),
		}, nil
	}
	if len(items) >= notificationsKept && oldest.After(since) {
		return Result{Level: Unknown, Summary: fmt.Sprintf("no error among the %d notifications kept, but the oldest is from %s, so the last 7 days are not all kept", len(items), oldest.Format("2006-01-02")), Details: notes}, nil
	}
	return Result{Level: OK, Summary: fmt.Sprintf("no error in the last 7 days (%d notifications kept, the oldest %s ago)", len(items), days(env.Now.Sub(oldest))), Details: notes}, nil
}

// backupFailed and backupWarn are the last results that decide a task
// alone. Other results seen in Hyper Backup's page (done, success, a run
// in progress, none) are judged by when the task last succeeded. Only
// "done" has been seen on a NAS; the others come from that page.
var (
	backupFailed = []string{"failed", "discard_failed"}
	backupWarn   = []string{"partial", "cancel", "suspended"}
	backupOther  = []string{"done", "success", "backingup", "resuming", "waiting", "version_deleting", "none"}
)

// backupBroken are the states that keep a task from running.
var backupBroken = []string{"unauth", "endofservice", "broken"}

// backupBusy are the statuses of a task doing something, read from Hyper
// Backup's page; "none" is a task at rest. While busy, the next run may
// still show the one in progress.
var backupBusy = []string{"backup", "waiting", "canceling", "suspending", "discarding", "detect", "deleting",
	"version_deleting", "relink", "relink_waiting"}

const (
	backupTimeLayout = "2006/01/02 15:04:05"
	backupNextLayout = "2006/01/02 15:04"
)

func checkBackup(ctx context.Context, env *Env) (Result, error) {
	tasks, err := env.Source.BackupTasks(ctx)
	if dsm.IsNoAPI(err, "SYNO.Backup.Task") || (err == nil && len(tasks) == 0) {
		return Result{Level: Skip, Summary: "no Hyper Backup task; Active Backup, USB Copy, Cloud Sync and snapshots are not checked"}, nil
	}
	if err != nil {
		return Result{}, err
	}
	var f findings
	var oks []string
	// The times DSM gives are in the NAS's time zone, which can differ
	// from this machine's.
	loc, locErr := nasZone(ctx, env)
	if locErr != nil {
		f.add(Unknown, "the NAS's time could not be read, so times are not judged: %v", locErr)
	}
	for _, t := range tasks {
		ok := checkBackupTask(ctx, env, t, loc, &f)
		if ok != "" {
			oks = append(oks, ok)
		}
	}
	return f.result(strings.Join(oks, "; ") + " (integrity checks are not looked at)"), nil
}

// checkBackupTask adds what is wrong with one task to f, and returns a
// phrase for the ok summary when nothing is.
func checkBackupTask(ctx context.Context, env *Env, t dsm.BackupTask, loc *time.Location, f *findings) string {
	before := len(f.issues)
	add := func(l Level, format string, args ...any) {
		f.add(l, "%s: %s", t.Name, fmt.Sprintf(format, args...))
	}
	str := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}

	// A missing field is unknown, but the fields that are there are still
	// judged, so that a known failure is not hidden.
	var missing []string
	for name, absent := range map[string]bool{
		"state": t.State == nil, "last result": t.LastResult == nil, "status": t.Status == nil,
		"pending changes": t.Modified == nil, "schedule": t.Schedule.Enabled == nil, "next run": t.NextRun == nil,
	} {
		if absent {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		add(Unknown, "Hyper Backup did not answer %s", strings.Join(missing, ", "))
	}
	state, result := str(t.State), str(t.LastResult)
	switch {
	case t.State == nil:
	case state == "backupable":
	case state == "error_detect":
		// Shown in DSM's page as checking integrity; it does not decide.
		f.issues = append(f.issues, fmt.Sprintf("%s: state %s (unverified, does not change the result)", t.Name, state))
	case slices.Contains(backupBroken, state):
		add(Fail, "state %s (unverified)", state)
	default:
		add(Unknown, "state %q is not one syno knows", state)
	}

	switch {
	case t.LastResult == nil:
	case slices.Contains(backupFailed, result):
		add(Fail, "last run %s at %s (unverified)", result, orUnknown(t.LastEnd))
	case slices.Contains(backupWarn, result):
		add(Warn, "last run %s at %s (unverified)", result, orUnknown(t.LastEnd))
	case slices.Contains(backupOther, result):
	default:
		add(Unknown, "last result %q is not one syno knows", result)
	}

	var lastSuccess time.Time
	st, err := env.Source.BackupStatus(ctx, t.ID)
	switch {
	case err != nil:
		add(Unknown, "when it last succeeded could not be read: %v", err)
	case st.LastSuccess == "":
		add(Unknown, "Hyper Backup does not say when it last succeeded (it may never have)")
	case loc == nil:
	default:
		lastSuccess, err = time.ParseInLocation(backupTimeLayout, st.LastSuccess, loc)
		if err != nil {
			add(Unknown, "the last success time %q cannot be read", st.LastSuccess)
		} else if age := env.Now.Sub(lastSuccess); age > env.Thresholds.BackupAgeWarn {
			add(Warn, "last succeeded %s ago", days(age))
		}
	}

	status := str(t.Status)
	busy := slices.Contains(backupBusy, status)
	if t.Status != nil && status != "none" && !busy {
		add(Unknown, "status %q is not one syno knows", status)
	}
	switch {
	case t.Schedule.Enabled == nil || t.NextRun == nil || t.Status == nil:
	case !*t.Schedule.Enabled:
		add(Warn, "its schedule is off")
	case loc == nil || busy:
		// Without the NAS's time zone the next run cannot be compared, and
		// while a backup runs the next run may still show the one it is
		// doing.
	default:
		if next, err := time.ParseInLocation(backupNextLayout, str(t.NextRun), loc); err != nil {
			add(Unknown, "the next run %q cannot be read", str(t.NextRun))
		} else if next.Before(env.Now) {
			add(Warn, "the next run at %s has passed without running", str(t.NextRun))
		}
	}

	if t.Modified != nil && *t.Modified {
		add(Warn, "its settings changed after the last backup, which has not run since")
	}

	if len(f.issues) > before || lastSuccess.IsZero() {
		return ""
	}
	return fmt.Sprintf("%s last succeeded %s ago, next %s", t.Name, since(env.Now.Sub(lastSuccess)), str(t.NextRun))
}

// since is days, or hours under a day.
func since(d time.Duration) string {
	d = max(d, 0)
	if d < 24*time.Hour {
		return plural(int(d.Hours()), "hour")
	}
	return days(d)
}

func orUnknown(s string) string {
	if s == "" {
		return "?"
	}
	return s
}

// nasZone returns the NAS's time zone, worked out from the time the NAS
// says it is now against the time here, rounded to 15 minutes. This
// follows daylight saving time, which a zone name alone would not.
func nasZone(ctx context.Context, env *Env) (*time.Location, error) {
	si, err := env.Source.SystemInfo(ctx)
	if err != nil {
		return nil, err
	}
	if si == nil || si.Time == "" {
		return nil, fmt.Errorf("SYNO.Core.System.info has no time")
	}
	wall, err := time.Parse("2006-01-02 15:04:05", si.Time)
	if err != nil {
		return nil, fmt.Errorf("the NAS's time %q cannot be read", si.Time)
	}
	off := wall.Sub(env.Now.UTC()).Round(15 * time.Minute)
	if off < -14*time.Hour || off > 14*time.Hour {
		return nil, fmt.Errorf("the NAS's clock is %v off from this machine's", off)
	}
	return time.FixedZone("NAS", int(off.Seconds())), nil
}

// checkBaseline reports what changed since the saved baseline.
func checkBaseline(ctx context.Context, env *Env) (Result, error) {
	if env.Baseline == nil {
		return Result{Level: Skip, Summary: "no baseline saved (syno baseline save makes one)"}, nil
	}
	c, err := env.Baseline(ctx)
	if err != nil {
		return Result{}, err
	}
	if c == nil {
		return Result{Level: Skip, Summary: "no baseline saved (syno baseline save makes one)"}, nil
	}
	if !c.Comparable {
		return Result{Level: Unknown, Summary: "not compared: " + c.Reason}, nil
	}
	var f findings
	n := 0
	for _, ch := range c.Changes {
		n += len(ch.Added) + len(ch.Removed)
		label := ch.Part
		if ch.Unverified {
			label += " (unverified)"
		}
		switch ch.Weight {
		case baseline.Fail:
			f.add(Fail, "%s: %d added, %d removed", label, len(ch.Added), len(ch.Removed))
		case baseline.Warn:
			f.add(Warn, "%s: %d added, %d removed", label, len(ch.Added), len(ch.Removed))
		default:
			f.issues = append(f.issues, fmt.Sprintf("%s: %d removed", label, len(ch.Removed)))
		}
	}
	for _, u := range c.Uncompared {
		f.add(Unknown, "%s", u)
	}
	if f.level == OK {
		summary := "no changes since the baseline saved " + c.BaselineCreated
		if n > 0 {
			summary = fmt.Sprintf("only removals since the baseline saved %s (syno baseline diff)", c.BaselineCreated)
		}
		return Result{Level: OK, Summary: summary, Details: f.issues}, nil
	}
	return Result{
		Level:   f.level,
		Summary: fmt.Sprintf("%s since the baseline saved %s (syno baseline diff)", plural(n, "change"), c.BaselineCreated),
		Details: f.issues,
	}, nil
}
