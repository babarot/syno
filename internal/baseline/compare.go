package baseline

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
)

// Weight is how much a change matters.
type Weight string

const (
	// Info is a change that only removed records.
	Info Weight = "info"
	Warn Weight = "warn"
	Fail Weight = "fail"
)

// PartChange is what changed in one part.
type PartChange struct {
	Part    string   `json:"part"`
	Added   []string `json:"added"`
	Removed []string `json:"removed"`
	Weight  Weight   `json:"weight"`
	// Unverified marks parts whose fields have not been checked against a
	// NAS that has entries in them.
	Unverified bool `json:"unverified,omitempty"`
}

// Comparison is the result of comparing a baseline with the state now.
type Comparison struct {
	// Comparable is false when the baseline must not be compared with this
	// NAS at all, for the reason in Reason.
	Comparable bool   `json:"comparable"`
	Reason     string `json:"reason,omitempty"`
	// BaselineCreated is when the baseline was saved.
	BaselineCreated string       `json:"baseline_created"`
	Changes         []PartChange `json:"changes"`
	// Uncompared lists the parts that were not compared, with why.
	Uncompared []string `json:"uncompared,omitempty"`
}

// Unshown returns, for the parts of now that the comparison did not
// compare, their records: what saving would accept without a diff having
// shown it. All parts are unshown when the comparison was refused.
func (c *Comparison) Unshown(now *State) map[string][]string {
	out := map[string][]string{}
	for _, p := range Parts {
		part := now.Parts[p.Name]
		if part == nil || part.Records == nil {
			continue
		}
		if !c.Comparable || slices.ContainsFunc(c.Uncompared, func(u string) bool { return strings.HasPrefix(u, p.Name+":") }) {
			out[p.Name] = part.Records
		}
	}
	return out
}

// Weight returns the heaviest weight of the changes, or "" for none.
func (c *Comparison) Weight() Weight {
	var w Weight
	for _, ch := range c.Changes {
		switch {
		case ch.Weight == Fail:
			return Fail
		case ch.Weight == Warn:
			w = Warn
		case ch.Weight == Info && w == "":
			w = Info
		}
	}
	return w
}

// Compare compares a baseline with the state now. A part is compared only
// when both have it readable in the same version; the others are listed
// in Uncompared. Nothing is compared when the baseline is from a newer
// syno, or when the serial numbers differ or either is missing, since the
// baseline may be of another NAS.
func Compare(base, now *State) *Comparison {
	c := &Comparison{BaselineCreated: base.Created.Local().Format("2006-01-02 15:04"), Changes: []PartChange{}}
	switch {
	case base.Format > Format:
		c.Reason = fmt.Sprintf("the baseline is from a newer syno (format %d)", base.Format)
		return c
	case base.Serial == "" || now.Serial == "":
		c.Reason = "a serial number is missing, so the baseline cannot be matched to this NAS"
		return c
	case base.Serial != now.Serial:
		c.Reason = "the baseline is of another NAS (its serial number differs)"
		return c
	}
	c.Comparable = true
	for _, p := range Parts {
		b, n := base.Parts[p.Name], now.Parts[p.Name]
		switch {
		case b == nil || b.Version != p.Version:
			c.Uncompared = append(c.Uncompared, p.Name+": not in the baseline, save it again")
			continue
		case b.Records == nil:
			c.Uncompared = append(c.Uncompared, p.Name+": could not be read when the baseline was saved")
			continue
		case n == nil || n.Records == nil:
			c.Uncompared = append(c.Uncompared, p.Name+": could not be read now")
			continue
		}
		added, removed := diff(b.Records, n.Records)
		if len(added) == 0 && len(removed) == 0 {
			continue
		}
		c.Changes = append(c.Changes, PartChange{
			Part: p.Name, Added: added, Removed: removed, Weight: weigh(p.Name, added), Unverified: p.Unverified,
		})
	}
	return c
}

// diff compares two multisets of records.
func diff(base, now []string) (added, removed []string) {
	count := map[string]int{}
	for _, r := range base {
		count[r]++
	}
	for _, r := range now {
		count[r]--
	}
	for r, n := range count {
		for ; n > 0; n-- {
			removed = append(removed, r)
		}
		for ; n < 0; n++ {
			added = append(added, r)
		}
	}
	sort.Strings(added)
	sort.Strings(removed)
	return added, removed
}

// weigh decides what a change weighs from the records added: a new
// administrator, or an enabled user-defined script that runs as root
// (added, enabled, changed to root, or with a changed script), fails; any
// other record added warns; only removals are info.
func weigh(part string, added []string) Weight {
	if len(added) == 0 {
		return Info
	}
	switch part {
	case "administrators":
		return Fail
	case "tasks":
		for _, r := range added {
			var t taskRecord
			if err := json.Unmarshal([]byte(r), &t); err != nil {
				return Fail
			}
			if t.Enabled && t.RunAs == "root" && slices.Contains([]string{"script", "event_script"}, t.Type) {
				return Fail
			}
		}
	}
	return Warn
}
