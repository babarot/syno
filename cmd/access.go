package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/spf13/cobra"

	"github.com/babarot/syno/internal/dsm"
)

// accessNote is in every answer of syno access, since the router decides
// most of what reaches the NAS and the NAS cannot see it.
const accessNote = "The NAS cannot see the router: ports forwarded on it by hand, its firewall for IPv6, and whether the NAS can actually be reached from the internet. Check those on the router, or by connecting from outside. A service on the LAN can be reached from outside too, when the router forwards its port or does not block connections to a global IPv6 address of the NAS."

func newAccessCmd() *cobra.Command {
	var asJSON bool

	c := &cobra.Command{
		Use:   "access",
		Short: "Show how the NAS can be reached, on the LAN and from outside",
		Long: `Show the settings that decide how the NAS can be reached, on the LAN and
from outside: QuickConnect and the services it exposes, UPnP and the port
forwarding DSM set up on the router, DDNS host names, reverse proxy rules,
SSH and Telnet, the system services that run (SMB, NFS, AFP and FTP with
their main settings), the firewall, auto block, account protection, and the
addresses of the NAS, marking IPv6 addresses that are reachable from the
internet unless the router blocks them.

The NAS cannot see the router: ports forwarded on it by hand, its firewall
for IPv6, and whether the NAS can actually be reached. Check those on the
router, or by connecting from outside.

A part that DSM does not answer shows "?" and the error, and the rest is
still shown. In JSON its list is null, which is not the same as empty.
Parts marked unverified have not been checked against a NAS that has
entries in them. DSM's numbers for the SMB versions are shown as they are,
since how they map to SMB1, SMB2 and SMB3 has not been checked.`,
		Example: `  syno access
  syno access --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := listAccess(cmd.Context())
			if err != nil {
				return err
			}
			if asJSON {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(r)
			}
			return printAccess(os.Stdout, r)
		},
	}

	c.Flags().BoolVar(&asJSON, "json", false, "Output as JSON")

	return c
}

// accessReport is the JSON of syno access --json and the syno_access MCP
// tool. Each part has its own error.
type accessReport struct {
	Host              string                `json:"host"`
	QuickConnect      quickConnectPart      `json:"quickconnect"`
	Router            routerPart            `json:"router"`
	DDNS              ddnsPart              `json:"ddns"`
	ReverseProxy      reverseProxyPart      `json:"reverse_proxy"`
	Terminal          terminalPart          `json:"terminal"`
	Firewall          firewallPart          `json:"firewall"`
	AutoBlock         autoBlockPart         `json:"auto_block"`
	Services          servicesPart          `json:"services"`
	AccountProtection accountProtectionPart `json:"account_protection"`
	Addresses         addressesPart         `json:"addresses"`
	Note              string                `json:"note"`
}

type quickConnectPart struct {
	Enabled *bool  `json:"enabled,omitempty"`
	ID      string `json:"id,omitempty"`
	Domain  string `json:"domain,omitempty"`
	Region  string `json:"region,omitempty"`
	Account string `json:"account,omitempty"`
	// Relay is whether connections may go through Synology's servers.
	Relay    *bool                     `json:"relay,omitempty"`
	Services []dsm.QuickConnectService `json:"services,omitempty"`
	// UPnP is whether QuickConnect asks the router to forward ports.
	UPnP *upnpSetting `json:"upnp,omitempty"`
	// Errors lists the settings that could not be read.
	Errors []string `json:"errors,omitempty"`
}

type upnpSetting struct {
	Enabled  bool     `json:"enabled"`
	Services []string `json:"services"`
}

type routerPart struct {
	// Configured is whether a router is set up in DSM's Router
	// Configuration, through which DSM forwards ports.
	Configured *bool  `json:"configured,omitempty"`
	Brand      string `json:"brand,omitempty"`
	Model      string `json:"model,omitempty"`
	// PortForwarding is null when the rules could not be read, which is
	// not the same as none.
	PortForwarding []portRule `json:"port_forwarding"`
	Unverified     bool       `json:"unverified"`
	Errors         []string   `json:"errors,omitempty"`
}

type portRule struct {
	Enabled    bool   `json:"enabled"`
	Service    string `json:"service,omitempty"`
	RouterPort string `json:"router_port"`
	NASPort    string `json:"nas_port"`
	Protocol   string `json:"protocol,omitempty"`
}

// The lists in the parts below are null when they could not be read, and
// empty when there are none.
type ddnsPart struct {
	Records    []ddnsRecord `json:"records"`
	Unverified bool         `json:"unverified"`
	Error      string       `json:"error,omitempty"`
}

type ddnsRecord struct {
	Provider    string `json:"provider"`
	Hostname    string `json:"hostname"`
	Enabled     bool   `json:"enabled"`
	Status      string `json:"status,omitempty"`
	IPv4        string `json:"ipv4,omitempty"`
	IPv6        string `json:"ipv6,omitempty"`
	LastUpdated string `json:"last_updated,omitempty"`
}

type reverseProxyPart struct {
	Rules []proxyRule `json:"rules"`
	Error string      `json:"error,omitempty"`
}

type proxyRule struct {
	Description string `json:"description,omitempty"`
	// Source is what clients connect to, like "https://nas.example.com:443".
	Source string `json:"source"`
	// Destination is where the NAS sends them, like "http://localhost:3001".
	Destination string `json:"destination"`
	HSTS        bool   `json:"hsts"`
	// AccessControl is whether an access control profile limits who can
	// reach the rule.
	AccessControl bool `json:"access_control"`
}

type terminalPart struct {
	SSH     *bool  `json:"ssh,omitempty"`
	SSHPort int    `json:"ssh_port,omitempty"`
	Telnet  *bool  `json:"telnet,omitempty"`
	Error   string `json:"error,omitempty"`
}

type firewallPart struct {
	Enabled *bool  `json:"enabled,omitempty"`
	Profile string `json:"profile,omitempty"`
	Error   string `json:"error,omitempty"`
}

type autoBlockPart struct {
	Enabled       *bool  `json:"enabled,omitempty"`
	Attempts      int    `json:"attempts,omitempty"`
	WithinMinutes int    `json:"within_minutes,omitempty"`
	ExpireDays    int    `json:"expire_days,omitempty"`
	Error         string `json:"error,omitempty"`
}

// servicesPart lists the system services and the main settings of the
// file services. SSH is in the terminal part, not here.
type servicesPart struct {
	// Items is null when SYNO.Core.Service could not be read.
	Items []serviceRow `json:"items"`
	SMB   *smbSetting  `json:"smb,omitempty"`
	NFS   *nfsSetting  `json:"nfs,omitempty"`
	AFP   *bool        `json:"afp,omitempty"`
	FTP   *ftpSetting  `json:"ftp,omitempty"`
	// Errors lists the settings that could not be read.
	Errors []string `json:"errors,omitempty"`
}

type serviceRow struct {
	ID string `json:"id"`
	// Status is "enabled", "disabled" or "static" (always on), or another
	// value DSM uses, as it is.
	Status string `json:"status"`
}

type smbSetting struct {
	Enabled bool `json:"enabled"`
	// MinProtocol and MaxProtocol are DSM's numbers for the SMB versions.
	MinProtocol int `json:"min_protocol"`
	MaxProtocol int `json:"max_protocol"`
}

type nfsSetting struct {
	Enabled bool `json:"enabled"`
	V4      bool `json:"v4"`
}

type ftpSetting struct {
	Enabled      bool   `json:"enabled"`
	FTPS         bool   `json:"ftps"`
	PassivePorts string `json:"passive_ports,omitempty"`
}

type accountProtectionPart struct {
	Enabled *bool `json:"enabled,omitempty"`
	// Untrusted and Trusted are the limits for clients DSM does not and
	// does trust: after Tries failed sign-ins within Minutes, the account
	// is locked for that client for LockMinutes.
	Untrusted *protectionLimit `json:"untrusted,omitempty"`
	Trusted   *protectionLimit `json:"trusted,omitempty"`
	Error     string           `json:"error,omitempty"`
}

type protectionLimit struct {
	Tries       int `json:"tries"`
	Minutes     int `json:"minutes"`
	LockMinutes int `json:"lock_minutes"`
}

type addressesPart struct {
	Interfaces []interfaceAddrs `json:"interfaces"`
	Error      string           `json:"error,omitempty"`
}

type interfaceAddrs struct {
	Name   string     `json:"name"`
	Status string     `json:"status"`
	IPv4   string     `json:"ipv4,omitempty"`
	IPv6   []ipv6Addr `json:"ipv6"`
}

type ipv6Addr struct {
	Address string `json:"address"`
	// Scope is "global" for an address the internet can reach unless the
	// router blocks it, "unique-local" or "link-local" for ones it cannot.
	Scope string `json:"scope"`
}

// accessSource is the part of dsm.Client that readAccess uses.
type accessSource interface {
	QuickConnect(ctx context.Context) (*dsm.QuickConnect, error)
	QuickConnectRelay(ctx context.Context) (bool, error)
	QuickConnectServices(ctx context.Context) ([]dsm.QuickConnectService, error)
	QuickConnectUPnP(ctx context.Context) (*dsm.QuickConnectUPnP, error)
	Router(ctx context.Context) (*dsm.Router, error)
	PortForwardingRules(ctx context.Context) ([]dsm.PortForwardingRule, error)
	DDNSRecords(ctx context.Context) ([]dsm.DDNSRecord, error)
	ReverseProxyRules(ctx context.Context) ([]dsm.ReverseProxyRule, error)
	Terminal(ctx context.Context) (*dsm.Terminal, error)
	Firewall(ctx context.Context) (*dsm.Firewall, error)
	AutoBlock(ctx context.Context) (*dsm.AutoBlock, error)
	Ethernets(ctx context.Context) ([]dsm.Ethernet, error)
	Services(ctx context.Context) ([]dsm.Service, error)
	SMB(ctx context.Context) (*dsm.SMB, error)
	NFS(ctx context.Context) (*dsm.NFS, error)
	AFPEnabled(ctx context.Context) (bool, error)
	FTP(ctx context.Context) (*dsm.FTP, error)
	AccountProtection(ctx context.Context) (*dsm.AccountProtection, error)
}

// listAccess reads the settings as syno access shows them.
func listAccess(ctx context.Context) (*accessReport, error) {
	client, release, err := connect(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	return readAccess(ctx, client.Base, client)
}

// readAccess is listAccess with a client that is already logged in. It
// fails only when no part could be read.
func readAccess(ctx context.Context, host string, src accessSource) (*accessReport, error) {
	r := &accessReport{Host: host, Note: accessNote}
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
	)
	// call runs fn in its own goroutine and keeps its error, which the
	// part also records.
	calls := 0
	call := func(fn func() error) {
		calls++
		wg.Go(func() {
			if err := fn(); err != nil {
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
			}
		})
	}

	qc := &r.QuickConnect
	var qcMu sync.Mutex
	qcErr := func(err error) error {
		qcMu.Lock()
		qc.Errors = append(qc.Errors, err.Error())
		qcMu.Unlock()
		return err
	}
	call(func() error {
		q, err := src.QuickConnect(ctx)
		if err != nil {
			return qcErr(err)
		}
		qcMu.Lock()
		qc.Enabled, qc.ID, qc.Domain, qc.Region, qc.Account = &q.Enabled, q.ID, q.Domain, q.Region, q.Account
		qcMu.Unlock()
		return nil
	})
	call(func() error {
		relay, err := src.QuickConnectRelay(ctx)
		if err != nil {
			return qcErr(err)
		}
		qcMu.Lock()
		qc.Relay = &relay
		qcMu.Unlock()
		return nil
	})
	call(func() error {
		ss, err := src.QuickConnectServices(ctx)
		if err != nil {
			return qcErr(err)
		}
		qcMu.Lock()
		qc.Services = ss
		qcMu.Unlock()
		return nil
	})
	call(func() error {
		u, err := src.QuickConnectUPnP(ctx)
		if err != nil {
			return qcErr(err)
		}
		services := u.Services
		if services == nil {
			services = []string{}
		}
		qcMu.Lock()
		qc.UPnP = &upnpSetting{Enabled: u.Enabled, Services: services}
		qcMu.Unlock()
		return nil
	})

	rt := &r.Router
	rt.Unverified = true
	var rtMu sync.Mutex
	call(func() error {
		conf, err := src.Router(ctx)
		rtMu.Lock()
		defer rtMu.Unlock()
		if err != nil {
			rt.Errors = append(rt.Errors, err.Error())
			return err
		}
		configured := conf.Brand != "" || conf.Model != ""
		rt.Configured, rt.Brand, rt.Model = &configured, conf.Brand, conf.Model
		return nil
	})
	call(func() error {
		rules, err := src.PortForwardingRules(ctx)
		rtMu.Lock()
		defer rtMu.Unlock()
		if err != nil {
			rt.Errors = append(rt.Errors, err.Error())
			return err
		}
		rt.PortForwarding = []portRule{}
		for _, p := range rules {
			rt.PortForwarding = append(rt.PortForwarding, portRule{
				Enabled: p.Enabled, Service: p.Service, RouterPort: string(p.RouterPort), NASPort: string(p.NASPort), Protocol: p.Protocol,
			})
		}
		return nil
	})

	r.DDNS.Unverified = true
	call(func() error {
		recs, err := src.DDNSRecords(ctx)
		if err != nil {
			r.DDNS.Error = err.Error()
			return err
		}
		r.DDNS.Records = []ddnsRecord{}
		for _, d := range recs {
			r.DDNS.Records = append(r.DDNS.Records, ddnsRecord{
				Provider: d.Provider, Hostname: d.Hostname, Enabled: d.Enabled, Status: d.Status,
				IPv4: d.IPv4, IPv6: d.IPv6, LastUpdated: d.LastUpdated,
			})
		}
		return nil
	})

	call(func() error {
		rules, err := src.ReverseProxyRules(ctx)
		if err != nil {
			r.ReverseProxy.Error = err.Error()
			return err
		}
		r.ReverseProxy.Rules = []proxyRule{}
		for _, p := range rules {
			r.ReverseProxy.Rules = append(r.ReverseProxy.Rules, proxyRule{
				Description:   p.Description,
				Source:        endURL(p.Frontend.ProxyEnd),
				Destination:   endURL(p.Backend),
				HSTS:          p.Frontend.HTTPS.HSTS,
				AccessControl: p.HasACL(),
			})
		}
		return nil
	})

	call(func() error {
		t, err := src.Terminal(ctx)
		if err != nil {
			r.Terminal.Error = err.Error()
			return err
		}
		r.Terminal = terminalPart{SSH: &t.SSH, SSHPort: t.SSHPort, Telnet: &t.Telnet}
		return nil
	})

	call(func() error {
		f, err := src.Firewall(ctx)
		if err != nil {
			r.Firewall.Error = err.Error()
			return err
		}
		r.Firewall = firewallPart{Enabled: &f.Enabled, Profile: f.Profile}
		return nil
	})

	call(func() error {
		a, err := src.AutoBlock(ctx)
		if err != nil {
			r.AutoBlock.Error = err.Error()
			return err
		}
		r.AutoBlock = autoBlockPart{Enabled: &a.Enabled, Attempts: a.Attempts, WithinMinutes: a.WithinMinutes, ExpireDays: a.ExpireDays}
		return nil
	})

	call(func() error {
		es, err := src.Ethernets(ctx)
		if err != nil {
			r.Addresses.Error = err.Error()
			return err
		}
		r.Addresses.Interfaces = interfaceRows(es)
		return nil
	})

	sv := &r.Services
	var svMu sync.Mutex
	svErr := func(err error) error {
		svMu.Lock()
		sv.Errors = append(sv.Errors, err.Error())
		svMu.Unlock()
		return err
	}
	call(func() error {
		ss, err := src.Services(ctx)
		if err != nil {
			return svErr(err)
		}
		items := []serviceRow{}
		for _, s := range ss {
			if s.ID == "ssh-shell" {
				continue
			}
			items = append(items, serviceRow{ID: s.ID, Status: s.Status})
		}
		svMu.Lock()
		sv.Items = items
		svMu.Unlock()
		return nil
	})
	call(func() error {
		s, err := src.SMB(ctx)
		if err != nil {
			return svErr(err)
		}
		svMu.Lock()
		sv.SMB = &smbSetting{Enabled: s.Enabled, MinProtocol: s.MinProtocol, MaxProtocol: s.MaxProtocol}
		svMu.Unlock()
		return nil
	})
	call(func() error {
		n, err := src.NFS(ctx)
		if err != nil {
			return svErr(err)
		}
		svMu.Lock()
		sv.NFS = &nfsSetting{Enabled: n.Enabled, V4: n.V4}
		svMu.Unlock()
		return nil
	})
	call(func() error {
		on, err := src.AFPEnabled(ctx)
		if err != nil {
			return svErr(err)
		}
		svMu.Lock()
		sv.AFP = &on
		svMu.Unlock()
		return nil
	})
	call(func() error {
		f, err := src.FTP(ctx)
		if err != nil {
			return svErr(err)
		}
		svMu.Lock()
		sv.FTP = &ftpSetting{Enabled: f.Enabled, FTPS: f.FTPS, PassivePorts: f.PassivePorts}
		svMu.Unlock()
		return nil
	})

	call(func() error {
		a, err := src.AccountProtection(ctx)
		if err != nil {
			r.AccountProtection.Error = err.Error()
			return err
		}
		r.AccountProtection = accountProtectionPart{
			Enabled:   &a.Enabled,
			Untrusted: &protectionLimit{Tries: a.UntrustedTries, Minutes: a.UntrustedMins, LockMinutes: a.UntrustedLock},
			Trusted:   &protectionLimit{Tries: a.TrustedTries, Minutes: a.TrustedMins, LockMinutes: a.TrustedLock},
		}
		return nil
	})

	wg.Wait()
	slices.Sort(sv.Errors)
	if len(errs) == calls {
		return nil, errs[0]
	}
	slices.Sort(qc.Errors)
	slices.Sort(rt.Errors)
	return r, nil
}

func endURL(e dsm.ProxyEnd) string {
	return e.Scheme() + "://" + hostPort(e.Host, e.Port)
}

// hostPort joins a host and port, bracketing an IPv6 address.
func hostPort(host string, port int) string {
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return fmt.Sprintf("%s:%d", host, port)
}

func interfaceRows(es []dsm.Ethernet) []interfaceAddrs {
	rows := make([]interfaceAddrs, 0, len(es))
	for _, e := range es {
		row := interfaceAddrs{Name: e.Name, Status: e.Status, IPv4: e.IPv4, IPv6: []ipv6Addr{}}
		for _, p := range e.IPv6Prefixes() {
			row.IPv6 = append(row.IPv6, ipv6Addr{Address: p.Addr().String(), Scope: ipv6Scope(p.Addr())})
		}
		rows = append(rows, row)
	}
	return rows
}

// ipv6Scope tells whether an IPv6 address can be reached from the internet.
func ipv6Scope(a netip.Addr) string {
	switch {
	case a.IsLinkLocalUnicast():
		return "link-local"
	case a.IsPrivate():
		return "unique-local"
	case a.IsGlobalUnicast():
		return "global"
	default:
		return "other"
	}
}

func onOff(b *bool) string {
	switch {
	case b == nil:
		return "?"
	case *b:
		return "on"
	default:
		return "off"
	}
}

func printAccess(out io.Writer, r *accessReport) error {
	var b strings.Builder
	line := func(label, format string, args ...any) {
		fmt.Fprintf(&b, "%-18s %s\n", label, fmt.Sprintf(format, args...))
	}
	sub := func(label, format string, args ...any) {
		fmt.Fprintf(&b, "  %-16s %s\n", label, fmt.Sprintf(format, args...))
	}
	errorsOf := func(errs ...string) {
		for _, e := range errs {
			if e != "" {
				sub("error", "%s", e)
			}
		}
	}

	qc := r.QuickConnect
	line("QuickConnect", "%s", onOff(qc.Enabled))
	if qc.ID != "" {
		sub("ID", "%s", qc.ID)
	}
	if qc.Relay != nil {
		sub("relay", "%s", onOff(qc.Relay))
	}
	if qc.Services != nil {
		var on []string
		for _, s := range qc.Services {
			if s.Enabled {
				on = append(on, s.ID)
			}
		}
		sub("services", "%s", orDash(strings.Join(on, ", ")))
	}
	if qc.UPnP != nil {
		if qc.UPnP.Enabled {
			sub("UPnP", "on (%s)", orDash(strings.Join(qc.UPnP.Services, ", ")))
		} else {
			sub("UPnP", "off")
		}
	}
	errorsOf(qc.Errors...)

	rt := r.Router
	switch {
	case rt.Configured == nil:
		line("Router", "?")
	case *rt.Configured:
		line("Router", "%s", strings.TrimSpace(rt.Brand+" "+rt.Model))
	default:
		line("Router", "not set up in DSM")
	}
	switch {
	case rt.PortForwarding == nil:
		sub("forwarding", "?")
	case len(rt.PortForwarding) == 0:
		sub("forwarding", "none (unverified)")
	}
	for _, p := range rt.PortForwarding {
		state := ""
		if !p.Enabled {
			state = " (disabled)"
		}
		sub("forwarding", "%s %s -> %s %s%s", p.Protocol, p.RouterPort, p.NASPort, p.Service, state)
	}
	errorsOf(rt.Errors...)

	switch {
	case r.DDNS.Records == nil:
		line("DDNS", "?")
	case len(r.DDNS.Records) == 0:
		line("DDNS", "none")
	default:
		line("DDNS", "%d (unverified)", len(r.DDNS.Records))
	}
	for _, d := range r.DDNS.Records {
		state := d.Status
		if !d.Enabled {
			state = "disabled"
		}
		sub(d.Provider, "%s %s", d.Hostname, state)
	}
	errorsOf(r.DDNS.Error)

	switch {
	case r.ReverseProxy.Rules == nil:
		line("Reverse proxy", "?")
	case len(r.ReverseProxy.Rules) == 0:
		line("Reverse proxy", "none")
	default:
		line("Reverse proxy", "%d", len(r.ReverseProxy.Rules))
	}
	for _, p := range r.ReverseProxy.Rules {
		name := p.Description
		if name == "" {
			name = "-"
		}
		acl := ""
		if p.AccessControl {
			acl = " (access control)"
		}
		sub(name, "%s -> %s%s", p.Source, p.Destination, acl)
	}
	errorsOf(r.ReverseProxy.Error)

	t := r.Terminal
	if t.Error != "" {
		line("SSH", "?")
		errorsOf(t.Error)
	} else {
		if t.SSH != nil && *t.SSH {
			line("SSH", "on, port %d", t.SSHPort)
		} else {
			line("SSH", "off")
		}
		line("Telnet", "%s", onOff(t.Telnet))
	}

	f := r.Firewall
	if f.Enabled != nil {
		line("Firewall", "%s (profile %s)", onOff(f.Enabled), orDash(f.Profile))
	} else {
		line("Firewall", "?")
	}
	errorsOf(f.Error)

	a := r.AutoBlock
	switch {
	case a.Enabled == nil:
		line("Auto block", "?")
	case *a.Enabled:
		s := fmt.Sprintf("on, after %d failed sign-ins within %d minutes", a.Attempts, a.WithinMinutes)
		if a.ExpireDays > 0 {
			s += fmt.Sprintf(", for %d days", a.ExpireDays)
		}
		line("Auto block", "%s", s)
	default:
		line("Auto block", "off")
	}
	errorsOf(a.Error)

	printServices(line, sub, r.Services)
	errorsOf(r.Services.Errors...)

	ap := r.AccountProtection
	switch {
	case ap.Enabled == nil:
		line("Account protection", "?")
	case *ap.Enabled && ap.Untrusted != nil:
		line("Account protection", "on, lock for %d minutes after %d failed sign-ins within %d minutes (untrusted clients)",
			ap.Untrusted.LockMinutes, ap.Untrusted.Tries, ap.Untrusted.Minutes)
	default:
		line("Account protection", "off")
	}
	errorsOf(ap.Error)

	if r.Addresses.Interfaces == nil {
		line("Addresses", "?")
	} else {
		b.WriteString("Addresses\n")
	}
	for _, i := range r.Addresses.Interfaces {
		if i.Status != "connected" {
			continue
		}
		addrs := []string{}
		if i.IPv4 != "" {
			addrs = append(addrs, i.IPv4)
		}
		for _, v6 := range i.IPv6 {
			s := v6.Address
			if v6.Scope == "global" {
				s += " (global)"
			}
			addrs = append(addrs, s)
		}
		sub(i.Name, "%s", strings.Join(addrs, ", "))
	}
	errorsOf(r.Addresses.Error)

	fmt.Fprintf(&b, "\n%s\n", r.Note)
	_, err := io.WriteString(out, b.String())
	return err
}

// printServices writes the services part: the running services, and the
// main settings of the file services syno knows.
func printServices(line, sub func(label, format string, args ...any), s servicesPart) {
	if s.Items == nil {
		line("Services", "?")
	} else {
		var running []string
		for _, it := range s.Items {
			switch it.Status {
			case "disabled":
			case "enabled":
				running = append(running, it.ID)
			default:
				running = append(running, it.ID+" ("+it.Status+")")
			}
		}
		line("Services", "%s", orDash(strings.Join(running, ", ")))
	}
	switch {
	case s.SMB == nil:
		sub("SMB", "?")
	case s.SMB.Enabled:
		sub("SMB", "on, protocol %d to %d (DSM's numbers)", s.SMB.MinProtocol, s.SMB.MaxProtocol)
	default:
		sub("SMB", "off")
	}
	switch {
	case s.NFS == nil:
		sub("NFS", "?")
	case s.NFS.Enabled && s.NFS.V4:
		sub("NFS", "on, v4 too")
	case s.NFS.Enabled:
		sub("NFS", "on")
	default:
		sub("NFS", "off")
	}
	sub("AFP", "%s", onOff(s.AFP))
	switch {
	case s.FTP == nil:
		sub("FTP", "?")
	case s.FTP.Enabled || s.FTP.FTPS:
		sub("FTP", "FTP %s, FTPS %s, passive ports %s", onOff(&s.FTP.Enabled), onOff(&s.FTP.FTPS), orDash(s.FTP.PassivePorts))
	default:
		sub("FTP", "off")
	}
}
