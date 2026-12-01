// Package connlog reads the lines of DSM's connection log: which kind of
// event a line is, who it is about, and where the connection came from.
//
// The lines hold what was typed at a sign-in, so a user name can contain
// brackets and text that looks like another field. A line is therefore
// matched as a whole against the templates DSM is known to write, and one
// that does not match exactly is left unparsed rather than guessed at.
package connlog

import (
	"net/netip"
	"regexp"
	"strings"
)

// Kind is the kind of event a line records.
type Kind string

const (
	SignIn       Kind = "sign-in"
	SignInFailed Kind = "sign-in-failed"
	ShareAccess  Kind = "share-access"
	// ConnectFailed is a host that DSM refused before any sign-in, such as
	// an SMB1 client.
	ConnectFailed Kind = "connect-failed"
	// Other is a line that matched none of the templates.
	Other Kind = "other"
)

// Kinds lists the kinds a line can have.
var Kinds = []Kind{SignIn, SignInFailed, ShareAccess, ConnectFailed, Other}

// Event is what a line says. Fields a template does not have are empty.
type Event struct {
	Kind Kind
	// User is the user name in the line, as typed for a failed sign-in.
	User string
	// Source is the address the connection came from, as DSM wrote it,
	// which can be "host(192.168.1.5)".
	Source string
	// Service is like "DSM", "SMB" or "CIFS(SMB3)".
	Service string
	// Method is how the user signed in, like "password", or why a host was
	// refused.
	Method string
	// Share is the shared folder a user accessed.
	Share string
}

// field matches a value in brackets. It may not contain brackets, so a
// value that does, which only typed input can, makes the line not match.
const field = `\[([^\[\]]*)\]`

var templates = []struct {
	kind Kind
	re   *regexp.Regexp
	// set fills the event from the submatches.
	set func(e *Event, m []string)
}{
	{SignIn, regexp.MustCompile(`^User ` + field + ` from ` + field + ` signed in to ` + field + ` successfully via ` + field + `\.$`),
		func(e *Event, m []string) { e.User, e.Source, e.Service, e.Method = m[1], m[2], m[3], m[4] }},
	{SignIn, regexp.MustCompile(`^User ` + field + ` from ` + field + ` logged in successfully via ` + field + `\.$`),
		func(e *Event, m []string) { e.User, e.Source, e.Service = m[1], m[2], m[3] }},
	{SignInFailed, regexp.MustCompile(`^User ` + field + ` from ` + field + ` failed to sign in to ` + field + ` via ` + field + ` due to authorization failure\.$`),
		func(e *Event, m []string) { e.User, e.Source, e.Service, e.Method = m[1], m[2], m[3], m[4] }},
	{ShareAccess, regexp.MustCompile(`^User ` + field + ` from ` + field + ` via ` + field + ` accessed shared folder ` + field + `\.$`),
		func(e *Event, m []string) { e.User, e.Source, e.Service, e.Share = m[1], m[2], m[3], m[4] }},
	{ConnectFailed, regexp.MustCompile(`^Host ` + field + ` failed to connect via ` + field + ` due to ` + field + `\.$`),
		func(e *Event, m []string) { e.Source, e.Service, e.Method = m[1], m[2], m[3] }},
}

// Parse reads a line. A line that matches no template has Kind Other and
// no other field.
func Parse(line string) Event {
	for _, t := range templates {
		if m := t.re.FindStringSubmatch(line); m != nil {
			e := Event{Kind: t.kind}
			t.set(&e, m)
			return e
		}
	}
	return Event{Kind: Other}
}

var bracketed = regexp.MustCompile(`\[[^\]]*\]`)

// Pattern replaces the values in brackets with [X], which groups lines of
// the same template and hides what was typed.
func Pattern(line string) string {
	return bracketed.ReplaceAllString(line, "[X]")
}

// Class is where an address is, as far as the address tells.
type Class string

const (
	// LAN is a private address. It does not mean the connection came from
	// inside: a VPN, a tunnel or a reverse proxy makes outside clients
	// look like this too.
	LAN       Class = "lan"
	LinkLocal Class = "link-local"
	Loopback  Class = "loopback"
	// NASPrefix is a global IPv6 address in the same prefix as the NAS,
	// which is most likely the same network, unless the provider has
	// since handed the prefix to someone else.
	NASPrefix Class = "nas-prefix"
	// CGNAT is 100.64.0.0/10, which VPNs such as Tailscale use.
	CGNAT Class = "cgnat"
	// Public is any other address.
	Public Class = "public"
	// Unknown is a source that is not an address.
	Unknown Class = "unknown"
)

// Classes lists the classes in a fixed order.
var Classes = []Class{LAN, LinkLocal, Loopback, NASPrefix, CGNAT, Public, Unknown}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// Address returns the address in a source, which DSM writes either as an
// address or as "host(address)", and whether there was one.
func Address(source string) (netip.Addr, bool) {
	s := strings.TrimSpace(source)
	if i := strings.LastIndexByte(s, '('); i >= 0 && strings.HasSuffix(s, ")") {
		s = s[i+1 : len(s)-1]
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Addr{}, false
	}
	return a.Unmap(), true
}

// Classify tells where a source is. nas holds the IPv6 prefixes of the
// NAS's own global addresses.
func Classify(source string, nas []netip.Prefix) Class {
	a, ok := Address(source)
	if !ok {
		return Unknown
	}
	switch {
	case a.IsLoopback():
		return Loopback
	case a.IsLinkLocalUnicast():
		return LinkLocal
	case a.IsPrivate():
		return LAN
	case a.Is4() && cgnat.Contains(a):
		return CGNAT
	}
	for _, p := range nas {
		if p.Contains(a) {
			return NASPrefix
		}
	}
	return Public
}
