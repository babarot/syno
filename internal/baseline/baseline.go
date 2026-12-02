// Package baseline saves who can sign in to a NAS, what runs on it and how
// it can be reached, and tells what changed since.
//
// Each part of the state is a multiset of records, each record a tuple of
// the values compared, written as JSON. Parts are compared as multisets,
// not by name or ID, so that a record added under an existing name, or one
// whose state changed (a task enabled, a relay turned on), always shows as
// one record removed and one added. What a change weighs comes from the
// records added.
package baseline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/babarot/syno/internal/dsm"
)

// Format is the version of the file. A baseline written by a newer syno is
// not compared.
const Format = 1

// Parts lists the parts in report order, with the version of each part's
// record shape. A part whose record changes gets a new version, and a
// baseline with another version of it is not compared for that part.
var Parts = []struct {
	Name    string
	Version int
	// Unverified marks parts whose record fields have not been checked
	// against a NAS that has entries in them.
	Unverified bool
}{
	{"users", 1, false},
	{"administrators", 1, false},
	{"two_factor", 1, false},
	{"tasks", 1, false},
	{"quickconnect", 1, false},
	{"port_forwarding", 1, true},
	{"ddns", 1, true},
	{"reverse_proxy", 1, false},
	{"terminal", 1, false},
	{"firewall", 1, false},
	{"auto_block", 1, false},
	{"account_protection", 1, false},
	{"file_services", 1, false},
}

// Part is one part of a baseline. Records is nil when the part could not
// be read, and empty when there is nothing in it.
type Part struct {
	Version int      `json:"version"`
	Records []string `json:"records"`
}

// State is a baseline, or the state read now.
type State struct {
	Format  int              `json:"format"`
	Created time.Time        `json:"created"`
	Syno    string           `json:"syno"`
	URL     string           `json:"url"`
	Serial  string           `json:"serial"`
	Parts   map[string]*Part `json:"parts"`
}

// Source is the part of dsm.Client that Read uses.
type Source interface {
	SystemInfo(ctx context.Context) (*dsm.SystemInfo, error)
	Users(ctx context.Context) ([]dsm.User, error)
	GroupMembers(ctx context.Context, group string) ([]dsm.GroupMember, error)
	TwoFactorEnforcement(ctx context.Context) (string, error)
	Tasks(ctx context.Context) ([]dsm.ScheduledTask, error)
	TaskDetail(ctx context.Context, id int) (*dsm.TaskDetail, error)
	TaskScript(ctx context.Context, id int) (string, error)
	EventTasks(ctx context.Context) ([]dsm.EventTask, error)
	EventTaskScripts(ctx context.Context) (map[string]string, error)
	QuickConnect(ctx context.Context) (*dsm.QuickConnect, error)
	QuickConnectRelay(ctx context.Context) (bool, error)
	QuickConnectServices(ctx context.Context) ([]dsm.QuickConnectService, error)
	QuickConnectUPnP(ctx context.Context) (*dsm.QuickConnectUPnP, error)
	PortForwardingRules(ctx context.Context) ([]dsm.PortForwardingRule, error)
	DDNSRecords(ctx context.Context) ([]dsm.DDNSRecord, error)
	ReverseProxyRules(ctx context.Context) ([]dsm.ReverseProxyRule, error)
	Terminal(ctx context.Context) (*dsm.Terminal, error)
	Firewall(ctx context.Context) (*dsm.Firewall, error)
	AutoBlock(ctx context.Context) (*dsm.AutoBlock, error)
	AccountProtection(ctx context.Context) (*dsm.AccountProtection, error)
	SMB(ctx context.Context) (*dsm.SMB, error)
	NFS(ctx context.Context) (*dsm.NFS, error)
	AFPEnabled(ctx context.Context) (bool, error)
	FTP(ctx context.Context) (*dsm.FTP, error)
}

// Read reads the state of the NAS now. A part that cannot be read has nil
// records, and its error is returned by part name. The serial is empty
// when it cannot be read.
func Read(ctx context.Context, src Source, url, synoVersion string, now time.Time) (*State, map[string]error) {
	s := &State{Format: Format, Created: now, Syno: synoVersion, URL: url, Parts: map[string]*Part{}}
	errs := map[string]error{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	set := func(name string, records []string, err error) {
		mu.Lock()
		defer mu.Unlock()
		v := version(name)
		if err != nil {
			errs[name] = err
			s.Parts[name] = &Part{Version: v}
			return
		}
		if records == nil {
			records = []string{}
		}
		sort.Strings(records)
		s.Parts[name] = &Part{Version: v, Records: records}
	}
	readers := map[string]func() ([]string, error){
		"users":              func() ([]string, error) { return readUsers(ctx, src) },
		"administrators":     func() ([]string, error) { return readAdmins(ctx, src) },
		"two_factor":         func() ([]string, error) { return readTwoFactor(ctx, src) },
		"tasks":              func() ([]string, error) { return readTasks(ctx, src) },
		"quickconnect":       func() ([]string, error) { return readQuickConnect(ctx, src) },
		"port_forwarding":    func() ([]string, error) { return readPortForwarding(ctx, src) },
		"ddns":               func() ([]string, error) { return readDDNS(ctx, src) },
		"reverse_proxy":      func() ([]string, error) { return readReverseProxy(ctx, src) },
		"terminal":           func() ([]string, error) { return readTerminal(ctx, src) },
		"firewall":           func() ([]string, error) { return readFirewall(ctx, src) },
		"auto_block":         func() ([]string, error) { return readAutoBlock(ctx, src) },
		"account_protection": func() ([]string, error) { return readAccountProtection(ctx, src) },
		"file_services":      func() ([]string, error) { return readFileServices(ctx, src) },
	}
	for name, read := range readers {
		wg.Go(func() {
			records, err := read()
			set(name, records, err)
		})
	}
	wg.Go(func() {
		si, err := src.SystemInfo(ctx)
		if err == nil && si != nil {
			mu.Lock()
			s.Serial = si.Serial
			mu.Unlock()
		}
	})
	wg.Wait()
	return s, errs
}

func version(name string) int {
	for _, p := range Parts {
		if p.Name == name {
			return p.Version
		}
	}
	return 0
}

// record writes a tuple as one record.
func record(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		// The tuples are plain structs of strings, numbers and booleans.
		panic(err)
	}
	return string(b)
}

func readUsers(ctx context.Context, src Source) ([]string, error) {
	us, err := src.Users(ctx)
	if err != nil {
		return nil, err
	}
	var rs []string
	for _, u := range us {
		rs = append(rs, record(struct {
			Name      string `json:"name"`
			Disabled  bool   `json:"disabled"`
			TwoFactor bool   `json:"two_factor"`
		}{u.Name, u.Disabled(), u.TwoFactor}))
	}
	return rs, nil
}

func readAdmins(ctx context.Context, src Source) ([]string, error) {
	ms, err := src.GroupMembers(ctx, "administrators")
	if err != nil {
		return nil, err
	}
	var rs []string
	for _, m := range ms {
		rs = append(rs, record(struct {
			Name string `json:"name"`
		}{m.Name}))
	}
	return rs, nil
}

func readTwoFactor(ctx context.Context, src Source) ([]string, error) {
	e, err := src.TwoFactorEnforcement(ctx)
	if err != nil {
		return nil, err
	}
	return []string{record(struct {
		Enforce string `json:"enforce"`
	}{e})}, nil
}

// taskRecord is a task as compared. Script is the SHA-256 of the script it
// runs; the script itself is never kept.
type taskRecord struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	RunAs   string `json:"run_as"`
	Enabled bool   `json:"enabled"`
	// When is the schedule of a scheduled task, or the event of a
	// triggered one.
	When   string `json:"when"`
	Script string `json:"script_sha256,omitempty"`
}

func fingerprint(script string) string {
	sum := sha256.Sum256([]byte(script))
	return hex.EncodeToString(sum[:])
}

// readTasks reads every task with its schedule or event and the
// fingerprint of its script. If the details of any task cannot be read,
// the whole part is unreadable, so that a record missing values is never
// kept or compared.
func readTasks(ctx context.Context, src Source) ([]string, error) {
	tasks, err := src.Tasks(ctx)
	if err != nil {
		return nil, err
	}
	var events map[string]dsm.EventTask
	var eventScripts map[string]string
	if slices.ContainsFunc(tasks, func(t dsm.ScheduledTask) bool { return strings.HasPrefix(t.Type, "event_") }) {
		list, err := src.EventTasks(ctx)
		if err != nil {
			return nil, err
		}
		events = map[string]dsm.EventTask{}
		for _, e := range list {
			events[e.Name] = e
		}
		if eventScripts, err = src.EventTaskScripts(ctx); err != nil {
			return nil, err
		}
	}
	var rs []string
	for _, t := range tasks {
		r := taskRecord{Name: t.Name, Type: t.Type, RunAs: t.Owner, Enabled: t.Enabled}
		script := t.Type == "script" || t.Type == "event_script"
		if strings.HasPrefix(t.Type, "event_") {
			e, ok := events[t.Name]
			if !ok {
				return nil, fmt.Errorf("task %q is not in SYNO.Core.EventScheduler list", t.Name)
			}
			r.When = "event " + e.Event
			if script {
				body, ok := eventScripts[t.Name]
				if !ok {
					return nil, fmt.Errorf("the script of task %q could not be read", t.Name)
				}
				r.Script = fingerprint(body)
			}
		} else {
			d, err := src.TaskDetail(ctx, t.ID)
			if err != nil {
				return nil, fmt.Errorf("task %q: %w", t.Name, err)
			}
			s := d.Schedule
			// The first date is left out: if DSM moves it on with each run, it
			// would read as a change every day.
			r.When = fmt.Sprintf("type %d, days %s at %02d:%02d, repeat %dh %dm until %d", s.DateType, s.WeekDays, s.Hour, s.Minute, s.RepeatHour, s.RepeatMin, s.LastWorkHour)
			if script {
				body, err := src.TaskScript(ctx, t.ID)
				if err != nil {
					return nil, fmt.Errorf("task %q: %w", t.Name, err)
				}
				r.Script = fingerprint(body)
			}
		}
		rs = append(rs, record(r))
	}
	return rs, nil
}

func readQuickConnect(ctx context.Context, src Source) ([]string, error) {
	q, err := src.QuickConnect(ctx)
	if err != nil {
		return nil, err
	}
	relay, err := src.QuickConnectRelay(ctx)
	if err != nil {
		return nil, err
	}
	services, err := src.QuickConnectServices(ctx)
	if err != nil {
		return nil, err
	}
	upnp, err := src.QuickConnectUPnP(ctx)
	if err != nil {
		return nil, err
	}
	var on []string
	for _, s := range services {
		if s.Enabled {
			on = append(on, s.ID)
		}
	}
	sort.Strings(on)
	upnpServices := slices.Clone(upnp.Services)
	sort.Strings(upnpServices)
	return []string{record(struct {
		Enabled      bool     `json:"enabled"`
		Relay        bool     `json:"relay"`
		Services     []string `json:"services"`
		UPnP         bool     `json:"upnp"`
		UPnPServices []string `json:"upnp_services"`
	}{q.Enabled, relay, on, upnp.Enabled, upnpServices})}, nil
}

func readPortForwarding(ctx context.Context, src Source) ([]string, error) {
	rules, err := src.PortForwardingRules(ctx)
	if err != nil {
		return nil, err
	}
	var rs []string
	for _, p := range rules {
		rs = append(rs, record(struct {
			Enabled    bool   `json:"enabled"`
			Service    string `json:"service"`
			RouterPort string `json:"router_port"`
			NASPort    string `json:"nas_port"`
			Protocol   string `json:"protocol"`
		}{p.Enabled, p.Service, string(p.RouterPort), string(p.NASPort), p.Protocol}))
	}
	return rs, nil
}

func readDDNS(ctx context.Context, src Source) ([]string, error) {
	recs, err := src.DDNSRecords(ctx)
	if err != nil {
		return nil, err
	}
	var rs []string
	for _, d := range recs {
		rs = append(rs, record(struct {
			Provider string `json:"provider"`
			Hostname string `json:"hostname"`
			Enabled  bool   `json:"enabled"`
		}{d.Provider, d.Hostname, d.Enabled}))
	}
	return rs, nil
}

func readReverseProxy(ctx context.Context, src Source) ([]string, error) {
	rules, err := src.ReverseProxyRules(ctx)
	if err != nil {
		return nil, err
	}
	end := func(e dsm.ProxyEnd) string { return fmt.Sprintf("%s://%s:%d", e.Scheme(), e.Host, e.Port) }
	var rs []string
	for _, p := range rules {
		rs = append(rs, record(struct {
			Source        string `json:"source"`
			Destination   string `json:"destination"`
			AccessControl bool   `json:"access_control"`
		}{end(p.Frontend.ProxyEnd), end(p.Backend), p.HasACL()}))
	}
	return rs, nil
}

func readTerminal(ctx context.Context, src Source) ([]string, error) {
	t, err := src.Terminal(ctx)
	if err != nil {
		return nil, err
	}
	return []string{record(struct {
		SSH     bool `json:"ssh"`
		SSHPort int  `json:"ssh_port"`
		Telnet  bool `json:"telnet"`
	}{t.SSH, t.SSHPort, t.Telnet})}, nil
}

func readFirewall(ctx context.Context, src Source) ([]string, error) {
	f, err := src.Firewall(ctx)
	if err != nil {
		return nil, err
	}
	return []string{record(struct {
		Enabled bool   `json:"enabled"`
		Profile string `json:"profile"`
	}{f.Enabled, f.Profile})}, nil
}

func readAutoBlock(ctx context.Context, src Source) ([]string, error) {
	a, err := src.AutoBlock(ctx)
	if err != nil {
		return nil, err
	}
	return []string{record(struct {
		Enabled       bool `json:"enabled"`
		Attempts      int  `json:"attempts"`
		WithinMinutes int  `json:"within_minutes"`
		ExpireDays    int  `json:"expire_days"`
	}{a.Enabled, a.Attempts, a.WithinMinutes, a.ExpireDays})}, nil
}

func readAccountProtection(ctx context.Context, src Source) ([]string, error) {
	a, err := src.AccountProtection(ctx)
	if err != nil {
		return nil, err
	}
	return []string{record(struct {
		Enabled        bool `json:"enabled"`
		UntrustedTries int  `json:"untrusted_tries"`
		UntrustedMins  int  `json:"untrusted_minutes"`
		UntrustedLock  int  `json:"untrusted_lock_minutes"`
		TrustedTries   int  `json:"trusted_tries"`
		TrustedMins    int  `json:"trusted_minutes"`
		TrustedLock    int  `json:"trusted_lock_minutes"`
	}{a.Enabled, a.UntrustedTries, a.UntrustedMins, a.UntrustedLock, a.TrustedTries, a.TrustedMins, a.TrustedLock})}, nil
}

func readFileServices(ctx context.Context, src Source) ([]string, error) {
	smb, err := src.SMB(ctx)
	if err != nil {
		return nil, err
	}
	nfs, err := src.NFS(ctx)
	if err != nil {
		return nil, err
	}
	afp, err := src.AFPEnabled(ctx)
	if err != nil {
		return nil, err
	}
	ftp, err := src.FTP(ctx)
	if err != nil {
		return nil, err
	}
	return []string{record(struct {
		SMB  bool `json:"smb"`
		NFS  bool `json:"nfs"`
		AFP  bool `json:"afp"`
		FTP  bool `json:"ftp"`
		FTPS bool `json:"ftps"`
	}{smb.Enabled, nfs.Enabled, afp, ftp.Enabled, ftp.FTPS})}, nil
}

// Load reads a baseline. It returns os.ErrNotExist (wrapped) when there is
// none.
func Load(path string) (*State, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var s State
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &s, nil
}

// Save writes a baseline, readable by the user only, replacing the file at
// once so that a reader never sees half of it.
func Save(path string, s *State) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".baseline-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// ErrNoBaseline means no baseline has been saved for the profile.
var ErrNoBaseline = errors.New("no baseline saved")
