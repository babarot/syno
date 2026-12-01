package connlog

import (
	"net/netip"
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		line string
		want Event
	}{
		{"User [alice] from [192.168.1.5] signed in to [DSM] successfully via [password].",
			Event{Kind: SignIn, User: "alice", Source: "192.168.1.5", Service: "DSM", Method: "password"}},
		{"User [alice] from [PRO23(192.168.1.37)] logged in successfully via [SSH].",
			Event{Kind: SignIn, User: "alice", Source: "PRO23(192.168.1.37)", Service: "SSH"}},
		{"User [bob] from [203.0.113.7] failed to sign in to [DSM] via [password] due to authorization failure.",
			Event{Kind: SignInFailed, User: "bob", Source: "203.0.113.7", Service: "DSM", Method: "password"}},
		{"User [alice] from [orbstack(192.168.1.37)] via [CIFS(SMB3)] accessed shared folder [media].",
			Event{Kind: ShareAccess, User: "alice", Source: "orbstack(192.168.1.37)", Service: "CIFS(SMB3)", Share: "media"}},
		{"Host [192.168.1.37] failed to connect via [SMB] due to [SMB1 not permitted].",
			Event{Kind: ConnectFailed, Source: "192.168.1.37", Service: "SMB", Method: "SMB1 not permitted"}},
		{"User [alice] signed out.", Event{Kind: Other}},
	}
	for _, tt := range tests {
		if got := Parse(tt.line); got != tt.want {
			t.Errorf("%s\n got %+v\nwant %+v", tt.line, got, tt.want)
		}
	}
}

// A user name typed to look like another field must not move the source.
func TestParseRefusesForgedFields(t *testing.T) {
	for _, line := range []string{
		"User [x] from [192.168.1.5] from [203.0.113.7] failed to sign in to [DSM] via [password] due to authorization failure.",
		"User [x] from [192.168.1.5] signed in to [DSM] successfully via [password]. User [y] from [203.0.113.7] signed in to [DSM] successfully via [password].",
		"User [a[b] from [203.0.113.7] failed to sign in to [DSM] via [password] due to authorization failure.",
	} {
		if e := Parse(line); e.Kind != Other || e.Source != "" {
			t.Errorf("%s: got %+v, want an unparsed line", line, e)
		}
	}
}

func TestPattern(t *testing.T) {
	got := Pattern("User [alice] from [192.168.1.5] signed in to [DSM] successfully via [password].")
	if want := "User [X] from [X] signed in to [X] successfully via [X]."; got != want {
		t.Errorf("got %q", got)
	}
}

func TestClassify(t *testing.T) {
	nas := []netip.Prefix{netip.MustParsePrefix("2001:db8:1:2::/64")}
	tests := map[string]Class{
		"192.168.1.5":         LAN,
		"10.8.0.2":            LAN,
		"fd12:3456::1":        LAN,
		"PRO23(192.168.1.37)": LAN,
		"::ffff:192.168.1.5":  LAN,
		"169.254.10.1":        LinkLocal,
		"fe80::1":             LinkLocal,
		"127.0.0.1":           Loopback,
		"::1":                 Loopback,
		"2001:db8:1:2::99":    NASPrefix,
		"2001:db8:9::1":       Public,
		"100.101.102.103":     CGNAT,
		"203.0.113.7":         Public,
		"host(203.0.113.7)":   Public,
		"":                    Unknown,
		"somewhere":           Unknown,
	}
	for source, want := range tests {
		if got := Classify(source, nas); got != want {
			t.Errorf("%q: got %s, want %s", source, got, want)
		}
	}
	if got := Classify("2001:db8:1:2::99", nil); got != Public {
		t.Errorf("without the NAS prefixes: got %s, want public", got)
	}
}
