package dsm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"
)

// QuickConnect is what SYNO.Core.QuickConnect get answers: whether the NAS
// is reachable through Synology's relay and under which ID. Synology's
// internal server ID is left out.
type QuickConnect struct {
	Enabled bool `json:"enabled"`
	// ID is the QuickConnect ID, as in https://quickconnect.to/<ID>.
	ID     string `json:"server_alias"`
	Domain string `json:"domain"`
	Region string `json:"region"`
	// Account is the Synology account the ID is registered to, an email
	// address.
	Account string `json:"myds_account"`
}

// QuickConnect returns the QuickConnect settings.
func (c *Client) QuickConnect(ctx context.Context) (*QuickConnect, error) {
	var out struct {
		QuickConnect
		Enabled *bool `json:"enabled"`
	}
	if err := c.Call(ctx, "SYNO.Core.QuickConnect", 2, "get", nil, &out); err != nil {
		return nil, err
	}
	if out.Enabled == nil {
		return nil, fmt.Errorf("SYNO.Core.QuickConnect.get: the answer has no %q", "enabled")
	}
	q := out.QuickConnect
	q.Enabled = *out.Enabled
	return &q, nil
}

// QuickConnectRelay reports whether QuickConnect may relay connections
// through Synology's servers when the NAS cannot be reached directly.
func (c *Client) QuickConnectRelay(ctx context.Context) (bool, error) {
	var out struct {
		Relay *bool `json:"relay_enabled"`
	}
	if err := c.Call(ctx, "SYNO.Core.QuickConnect", 3, "get_misc_config", nil, &out); err != nil {
		return false, err
	}
	if out.Relay == nil {
		return false, fmt.Errorf("SYNO.Core.QuickConnect.get_misc_config: the answer has no %q", "relay_enabled")
	}
	return *out.Relay, nil
}

// QuickConnectService is a service that QuickConnect may expose, like
// "dsm_portal", "file_sharing" or "mobile_apps".
type QuickConnectService struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
}

// QuickConnectServices lists the services and whether each is reachable
// through QuickConnect.
func (c *Client) QuickConnectServices(ctx context.Context) ([]QuickConnectService, error) {
	var raw json.RawMessage
	if err := c.Call(ctx, "SYNO.Core.QuickConnect.Permission", 1, "get", nil, &raw); err != nil {
		return nil, err
	}
	return listOf[QuickConnectService]("SYNO.Core.QuickConnect.Permission", "get", raw, "services")
}

// QuickConnectUPnP is whether QuickConnect asks the router to forward
// ports through UPnP, and for which services.
type QuickConnectUPnP struct {
	Enabled  bool     `json:"enabled"`
	Services []string `json:"whitelist"`
}

// QuickConnectUPnP returns the UPnP setting of QuickConnect.
func (c *Client) QuickConnectUPnP(ctx context.Context) (*QuickConnectUPnP, error) {
	var out struct {
		QuickConnectUPnP
		Enabled *bool `json:"enabled"`
	}
	if err := c.Call(ctx, "SYNO.Core.QuickConnect.Upnp", 1, "get", nil, &out); err != nil {
		return nil, err
	}
	if out.Enabled == nil {
		return nil, fmt.Errorf("SYNO.Core.QuickConnect.Upnp.get: the answer has no %q", "enabled")
	}
	u := out.QuickConnectUPnP
	u.Enabled = *out.Enabled
	return &u, nil
}

// Router is the router set up in DSM (Control Panel > External Access >
// Router Configuration), through which DSM forwards ports. Brand and Model
// are empty when none is set up.
type Router struct {
	Brand         string `json:"router_brand"`
	Model         string `json:"router_model"`
	Version       string `json:"router_version"`
	SupportUPnP   string `json:"support_upnp"`
	SupportNATPMP string `json:"support_natpmp"`
}

// Router returns the router set up in DSM.
func (c *Client) Router(ctx context.Context) (*Router, error) {
	var r Router
	if err := c.Call(ctx, "SYNO.Core.PortForwarding.RouterConf", 1, "get", nil, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// PortForwardingRule is a port the router forwards to the NAS, as DSM set
// it up. The field names are not confirmed against a NAS with a rule.
type PortForwardingRule struct {
	Enabled    bool   `json:"enable"`
	Service    string `json:"service_name"`
	RouterPort Text   `json:"router_port"`
	NASPort    Text   `json:"ds_port"`
	Protocol   string `json:"router_protocol"`
}

// PortForwardingRules lists the ports DSM has the router forward to it.
func (c *Client) PortForwardingRules(ctx context.Context) ([]PortForwardingRule, error) {
	var raw json.RawMessage
	if err := c.Call(ctx, "SYNO.Core.PortForwarding.Rules", 1, "load", nil, &raw); err != nil {
		return nil, err
	}
	var rules []PortForwardingRule
	if err := json.Unmarshal(raw, &rules); err != nil {
		return nil, fmt.Errorf("SYNO.Core.PortForwarding.Rules.load: decode data: %w", err)
	}
	return rules, nil
}

// DDNSRecord is a host name DSM keeps pointing at the NAS. The provider's
// user name and password are left out. The field names other than the
// list itself are not confirmed against a NAS with a record.
type DDNSRecord struct {
	Provider    string `json:"provider"`
	Hostname    string `json:"hostname"`
	Enabled     bool   `json:"enable"`
	Status      string `json:"status"`
	IPv4        string `json:"ip"`
	IPv6        string `json:"ipv6"`
	LastUpdated string `json:"lastupdated"`
}

// DDNSRecords lists the DDNS host names.
func (c *Client) DDNSRecords(ctx context.Context) ([]DDNSRecord, error) {
	var raw json.RawMessage
	if err := c.Call(ctx, "SYNO.Core.DDNS.Record", 1, "list", nil, &raw); err != nil {
		return nil, err
	}
	return listOf[DDNSRecord]("SYNO.Core.DDNS.Record", "list", raw, "records")
}

// ProxyEnd is one side of a reverse proxy rule.
type ProxyEnd struct {
	Host string `json:"fqdn"`
	Port int    `json:"port"`
	// Protocol is 0 for HTTP and 1 for HTTPS.
	Protocol int `json:"protocol"`
}

// Scheme returns "http" or "https".
func (e ProxyEnd) Scheme() string {
	if e.Protocol == 1 {
		return "https"
	}
	return "http"
}

// ReverseProxyRule is a rule of DSM's reverse proxy (Control Panel > Login
// Portal > Advanced > Reverse Proxy). Custom headers, which can hold
// tokens, are left out.
type ReverseProxyRule struct {
	Description string `json:"description"`
	Frontend    struct {
		ProxyEnd
		// ACL is the access control profile, or null for none.
		ACL   json.RawMessage `json:"acl"`
		HTTPS struct {
			HSTS bool `json:"hsts"`
		} `json:"https"`
	} `json:"frontend"`
	Backend ProxyEnd `json:"backend"`
}

// HasACL reports whether the rule limits who can reach it.
func (r ReverseProxyRule) HasACL() bool {
	s := strings.TrimSpace(string(r.Frontend.ACL))
	return s != "" && s != "null"
}

// ReverseProxyRules lists the reverse proxy rules.
func (c *Client) ReverseProxyRules(ctx context.Context) ([]ReverseProxyRule, error) {
	var raw json.RawMessage
	if err := c.Call(ctx, "SYNO.Core.AppPortal.ReverseProxy", 1, "list", nil, &raw); err != nil {
		return nil, err
	}
	return listOf[ReverseProxyRule]("SYNO.Core.AppPortal.ReverseProxy", "list", raw, "entries")
}

// Terminal is whether SSH and Telnet are on.
type Terminal struct {
	SSH     bool `json:"enable_ssh"`
	SSHPort int  `json:"ssh_port"`
	Telnet  bool `json:"enable_telnet"`
}

// Terminal returns the SSH and Telnet settings.
func (c *Client) Terminal(ctx context.Context) (*Terminal, error) {
	var out struct {
		Terminal
		SSH *bool `json:"enable_ssh"`
	}
	if err := c.Call(ctx, "SYNO.Core.Terminal", 3, "get", nil, &out); err != nil {
		return nil, err
	}
	if out.SSH == nil {
		return nil, fmt.Errorf("SYNO.Core.Terminal.get: the answer has no %q", "enable_ssh")
	}
	t := out.Terminal
	t.SSH = *out.SSH
	return &t, nil
}

// Firewall is whether DSM's firewall is on, and its profile.
type Firewall struct {
	Enabled bool   `json:"enable_firewall"`
	Profile string `json:"profile_name"`
}

// Firewall returns the firewall setting.
func (c *Client) Firewall(ctx context.Context) (*Firewall, error) {
	var out struct {
		Firewall
		Enabled *bool `json:"enable_firewall"`
	}
	if err := c.Call(ctx, "SYNO.Core.Security.Firewall", 1, "get", nil, &out); err != nil {
		return nil, err
	}
	if out.Enabled == nil {
		return nil, fmt.Errorf("SYNO.Core.Security.Firewall.get: the answer has no %q", "enable_firewall")
	}
	f := out.Firewall
	f.Enabled = *out.Enabled
	return &f, nil
}

// AutoBlock is DSM's blocking of IP addresses after failed sign-ins: after
// Attempts failures within WithinMinutes, an address is blocked, and
// unblocked after ExpireDays when that is above 0.
type AutoBlock struct {
	Enabled       bool `json:"enable"`
	Attempts      int  `json:"attempts"`
	WithinMinutes int  `json:"within_mins"`
	ExpireDays    int  `json:"expire_day"`
}

// AutoBlock returns the auto block setting.
func (c *Client) AutoBlock(ctx context.Context) (*AutoBlock, error) {
	var out struct {
		AutoBlock
		Enabled *bool `json:"enable"`
	}
	if err := c.Call(ctx, "SYNO.Core.Security.AutoBlock", 1, "get", nil, &out); err != nil {
		return nil, err
	}
	if out.Enabled == nil {
		return nil, fmt.Errorf("SYNO.Core.Security.AutoBlock.get: the answer has no %q", "enable")
	}
	a := out.AutoBlock
	a.Enabled = *out.Enabled
	return &a, nil
}

// Ethernet is a wired interface of the NAS with its addresses.
type Ethernet struct {
	Name   string `json:"ifname"`
	Status string `json:"status"`
	IPv4   string `json:"ip"`
	Mask   string `json:"mask"`
	// IPv6 holds addresses with their prefix length, like
	// "2001:db8::1/64".
	IPv6 []string `json:"ipv6"`
}

// IPv6Prefixes parses IPv6, skipping what does not parse.
func (e Ethernet) IPv6Prefixes() []netip.Prefix {
	var ps []netip.Prefix
	for _, s := range e.IPv6 {
		if p, err := netip.ParsePrefix(s); err == nil {
			ps = append(ps, p)
		}
	}
	return ps
}

// Ethernets lists the wired interfaces with their IPv4 and IPv6 addresses.
func (c *Client) Ethernets(ctx context.Context) ([]Ethernet, error) {
	var raw json.RawMessage
	if err := c.Call(ctx, "SYNO.Core.Network.Ethernet", 1, "list", nil, &raw); err != nil {
		return nil, err
	}
	var es []Ethernet
	if err := json.Unmarshal(raw, &es); err != nil {
		return nil, fmt.Errorf("SYNO.Core.Network.Ethernet.list: decode data: %w", err)
	}
	return es, nil
}

// Text is a value that DSM may encode as a string or as a number, kept as
// text, like a port that may also be a range such as "5000-5001".
type Text string

func (t *Text) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		*t = Text(s)
		return nil
	}
	if string(b) == "null" {
		*t = ""
		return nil
	}
	*t = Text(strings.TrimSpace(string(b)))
	return nil
}

// Service is one entry of SYNO.Core.Service get: a system service and
// whether it runs.
type Service struct {
	// ID is like "pkg-synosamba-smbd", "nfs-server", "rsyncd" or
	// "ssh-shell".
	ID string `json:"service_id"`
	// Status is "enabled", "disabled" or "static" (always on, not set by
	// the user), as far as seen.
	Status string `json:"enable_status"`
}

// Services lists the system services with whether each runs.
func (c *Client) Services(ctx context.Context) ([]Service, error) {
	var raw json.RawMessage
	if err := c.Call(ctx, "SYNO.Core.Service", 3, "get", nil, &raw); err != nil {
		return nil, err
	}
	return listOf[Service]("SYNO.Core.Service", "get", raw, "service")
}

// SMB is the SMB file service setting. MinProtocol and MaxProtocol are
// DSM's numbers for the SMB versions; how they map to SMB1, SMB2 and SMB3
// has not been checked.
type SMB struct {
	Enabled     bool `json:"enable_samba"`
	MinProtocol int  `json:"smb_min_protocol"`
	MaxProtocol int  `json:"smb_max_protocol"`
}

// SMB returns the SMB setting.
func (c *Client) SMB(ctx context.Context) (*SMB, error) {
	var out struct {
		Enabled *bool `json:"enable_samba"`
		Min     *int  `json:"smb_min_protocol"`
		Max     *int  `json:"smb_max_protocol"`
	}
	if err := c.Call(ctx, "SYNO.Core.FileServ.SMB", 3, "get", nil, &out); err != nil {
		return nil, err
	}
	if out.Enabled == nil || out.Min == nil || out.Max == nil {
		return nil, fmt.Errorf("SYNO.Core.FileServ.SMB.get: the answer lacks enable_samba or the protocols")
	}
	return &SMB{Enabled: *out.Enabled, MinProtocol: *out.Min, MaxProtocol: *out.Max}, nil
}

// NFS is the NFS file service setting.
type NFS struct {
	Enabled bool `json:"enable_nfs"`
	V4      bool `json:"enable_nfs_v4"`
}

// NFS returns the NFS setting.
func (c *Client) NFS(ctx context.Context) (*NFS, error) {
	var out struct {
		Enabled *bool `json:"enable_nfs"`
		V4      *bool `json:"enable_nfs_v4"`
	}
	if err := c.Call(ctx, "SYNO.Core.FileServ.NFS", 3, "get", nil, &out); err != nil {
		return nil, err
	}
	if out.Enabled == nil || out.V4 == nil {
		return nil, fmt.Errorf("SYNO.Core.FileServ.NFS.get: the answer lacks enable_nfs or enable_nfs_v4")
	}
	return &NFS{Enabled: *out.Enabled, V4: *out.V4}, nil
}

// AFPEnabled reports whether the AFP file service runs.
func (c *Client) AFPEnabled(ctx context.Context) (bool, error) {
	var out struct {
		Enabled *bool `json:"enable_afp"`
	}
	if err := c.Call(ctx, "SYNO.Core.FileServ.AFP", 2, "get", nil, &out); err != nil {
		return false, err
	}
	if out.Enabled == nil {
		return false, fmt.Errorf("SYNO.Core.FileServ.AFP.get: the answer has no %q", "enable_afp")
	}
	return *out.Enabled, nil
}

// FTP is the FTP file service setting.
type FTP struct {
	Enabled bool `json:"enable_ftp"`
	FTPS    bool `json:"enable_ftps"`
	// PassivePorts is like "55536:55899".
	PassivePorts string `json:"custom_port"`
}

// FTP returns the FTP setting.
func (c *Client) FTP(ctx context.Context) (*FTP, error) {
	var out struct {
		Enabled *bool  `json:"enable_ftp"`
		FTPS    *bool  `json:"enable_ftps"`
		Ports   string `json:"custom_port"`
	}
	if err := c.Call(ctx, "SYNO.Core.FileServ.FTP", 3, "get", nil, &out); err != nil {
		return nil, err
	}
	if out.Enabled == nil || out.FTPS == nil {
		return nil, fmt.Errorf("SYNO.Core.FileServ.FTP.get: the answer lacks enable_ftp or enable_ftps")
	}
	return &FTP{Enabled: *out.Enabled, FTPS: *out.FTPS, PassivePorts: out.Ports}, nil
}

// AccountProtection is DSM's account protection (Security > Account >
// Account Protection, SYNO.Core.SmartBlock): after a number of failed
// sign-ins within some minutes from one client, the account is locked for
// that client for some minutes. Trusted clients have their own limits. It
// is not Secure SignIn.
type AccountProtection struct {
	Enabled        bool `json:"enabled"`
	UntrustedTries int  `json:"untrust_try"`
	UntrustedMins  int  `json:"untrust_minute"`
	UntrustedLock  int  `json:"untrust_lock"`
	TrustedTries   int  `json:"trust_try"`
	TrustedMins    int  `json:"trust_minute"`
	TrustedLock    int  `json:"trust_lock"`
}

// AccountProtection returns the account protection setting.
func (c *Client) AccountProtection(ctx context.Context) (*AccountProtection, error) {
	var out struct {
		AccountProtection
		Enabled *bool `json:"enabled"`
	}
	if err := c.Call(ctx, "SYNO.Core.SmartBlock", 1, "get", nil, &out); err != nil {
		return nil, err
	}
	if out.Enabled == nil {
		return nil, fmt.Errorf("SYNO.Core.SmartBlock.get: the answer has no %q", "enabled")
	}
	a := out.AccountProtection
	a.Enabled = *out.Enabled
	return &a, nil
}
