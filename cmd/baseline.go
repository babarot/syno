package cmd

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/babarot/syno/internal/baseline"
	"github.com/babarot/syno/internal/config"
	"github.com/babarot/syno/internal/dsm"
	"github.com/babarot/syno/internal/version"
)

func newBaselineCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "baseline",
		Short: "Tell what changed since the baseline you saved: accounts, tasks and access",
		Long: `Tell what changed since the baseline you saved: who can sign in, the
administrators, the tasks and the scripts they run, and how the NAS can be
reached (QuickConnect, port forwarding, DDNS, reverse proxy, SSH, the
firewall, auto block, account protection, the file services).

The baseline is what you checked and accepted, not a recommended
configuration. Save it once with syno baseline save, then syno baseline diff
or syno doctor's baseline check tells what changed. To accept the changes,
check them and save again. A new administrator, or an enabled script that
runs as root (added, enabled, changed to root or with its script changed),
fails; other additions warn; removals are only listed.

The baseline is kept per profile in the configuration directory, readable
by you only. It holds user names and a fingerprint (SHA-256) of each
task's script, not the script, and no email address.`,
	}
	c.AddCommand(newBaselineSaveCmd(), newBaselineDiffCmd(), newBaselineShowCmd())
	return c
}

func newBaselineSaveCmd() *cobra.Command {
	var yes, partial bool
	c := &cobra.Command{
		Use:   "save",
		Short: "Save the state now as the baseline, accepting the changes since the last one",
		Long: `Read the state of the NAS now and save it as the baseline. When a baseline
exists, the changes since it are shown first and saving accepts them; you
are asked unless --yes is given. What is saved is exactly what was shown.

A part that cannot be read is not saved unless --partial is given, since a
baseline without it cannot tell whether it changed.

This changes what syno doctor reports: run it yourself after checking the
changes, and do not let an AI agent run it.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return saveBaseline(cmd.Context(), os.Stdin, os.Stdout, yes, partial)
		},
	}
	c.Flags().BoolVar(&yes, "yes", false, "Save without asking")
	c.Flags().BoolVar(&partial, "partial", false, "Save even when some parts cannot be read, leaving them out")
	return c
}

func newBaselineDiffCmd() *cobra.Command {
	var asJSON bool
	c := &cobra.Command{
		Use:   "diff",
		Short: "Show what changed since the baseline you saved",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			path, base, err := loadBaseline()
			if err != nil {
				return err
			}
			client, release, err := connect(cmd.Context())
			if err != nil {
				return err
			}
			defer release()
			now, _ := baseline.Read(cmd.Context(), client, client.Base, version.Version, time.Now())
			c := baseline.Compare(base, now)
			if asJSON {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(struct {
					Host     string `json:"host"`
					Baseline string `json:"baseline"`
					*baseline.Comparison
				}{client.Base, path, c})
			}
			return printComparison(os.Stdout, c)
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "Output as JSON")
	return c
}

func newBaselineShowCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "show",
		Short: "Show when the baseline was saved, of which NAS, and how many records each part has",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			path, base, err := loadBaseline()
			if err != nil {
				return err
			}
			return printBaseline(os.Stdout, path, base)
		},
	}
	return c
}

// baselinePath returns the baseline file of the profile in use.
func baselinePath() (string, error) {
	name, _, err := selectProfile()
	if err != nil {
		return "", err
	}
	return config.BaselinePath(name)
}

func loadBaseline() (string, *baseline.State, error) {
	path, err := baselinePath()
	if err != nil {
		return "", nil, err
	}
	base, err := baseline.Load(path)
	if errors.Is(err, fs.ErrNotExist) {
		return path, nil, fmt.Errorf("%w for this profile; save one with syno baseline save", baseline.ErrNoBaseline)
	}
	return path, base, err
}

func saveBaseline(ctx context.Context, in io.Reader, out io.Writer, yes, partial bool) error {
	path, err := baselinePath()
	if err != nil {
		return err
	}
	client, release, err := connect(ctx)
	if err != nil {
		return err
	}
	defer release()
	now, errs := baseline.Read(ctx, client, client.Base, version.Version, time.Now())
	if len(errs) > 0 && !partial {
		return fmt.Errorf("not saved, since some parts could not be read (--partial saves the rest):\n%s", partErrors(errs))
	}
	if now.Serial == "" {
		return errors.New("not saved, since the NAS's serial number could not be read to tie the baseline to it")
	}

	base, err := baseline.Load(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		fmt.Fprintf(out, "No baseline yet; saving the state now as the first one:\n")
		for _, p := range baseline.Parts {
			part := now.Parts[p.Name]
			if part == nil || part.Records == nil {
				fmt.Fprintf(out, "  %-20s not read\n", p.Name)
				continue
			}
			fmt.Fprintf(out, "  %-20s %d\n", p.Name, len(part.Records))
		}
	case err != nil:
		return err
	default:
		c := baseline.Compare(base, now)
		if err := printComparison(out, c); err != nil {
			return err
		}
		n := 0
		for _, ch := range c.Changes {
			n += len(ch.Added) + len(ch.Removed)
		}
		// Parts not compared are accepted as they are now, so they are
		// shown in full too: an administrator or a root script there would
		// otherwise be accepted unseen.
		unshown := c.Unshown(now)
		u := 0
		if len(unshown) > 0 {
			fmt.Fprintln(out, "\nThese parts were not compared and would be saved as they are now:")
			for _, p := range baseline.Parts {
				records, ok := unshown[p.Name]
				if !ok {
					continue
				}
				fmt.Fprintf(out, "\n  %s\n", p.Name)
				for _, r := range records {
					fmt.Fprintf(out, "    = %s\n", r)
				}
				u += len(records)
			}
		}
		if !yes {
			question := fmt.Sprintf("Accept %s", plural(n, "changed record"))
			if u > 0 {
				question += fmt.Sprintf(" and %s not compared", plural(u, "record"))
			}
			fmt.Fprintf(out, "\n%s, and replace the baseline? [y/N] ", question)
			line, _ := bufio.NewReader(in).ReadString('\n')
			if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
				return errors.New("not saved")
			}
		}
	}
	if err := baseline.Save(path, now); err != nil {
		return err
	}
	fmt.Fprintf(out, "Saved the baseline to %s\n", path)
	if len(errs) > 0 {
		fmt.Fprintf(out, "These parts were left out:\n%s", partErrors(errs))
	}
	return nil
}

func partErrors(errs map[string]error) string {
	names := make([]string, 0, len(errs))
	for n := range errs {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		fmt.Fprintf(&b, "  %s: %v\n", n, errs[n])
	}
	return b.String()
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func printComparison(out io.Writer, c *baseline.Comparison) error {
	if !c.Comparable {
		_, err := fmt.Fprintf(out, "Not compared: %s.\n", c.Reason)
		return err
	}
	if len(c.Changes) == 0 {
		fmt.Fprintf(out, "No changes since the baseline saved %s.\n", c.BaselineCreated)
	} else {
		fmt.Fprintf(out, "Changes since the baseline saved %s:\n", c.BaselineCreated)
	}
	for _, ch := range c.Changes {
		mark := map[baseline.Weight]string{baseline.Fail: "✗", baseline.Warn: "!", baseline.Info: "-"}[ch.Weight]
		label := ch.Part
		if ch.Unverified {
			label += " (unverified)"
		}
		fmt.Fprintf(out, "\n%s %s\n", mark, label)
		for _, r := range ch.Removed {
			fmt.Fprintf(out, "    - %s\n", r)
		}
		for _, r := range ch.Added {
			fmt.Fprintf(out, "    + %s\n", r)
		}
	}
	if len(c.Uncompared) > 0 {
		fmt.Fprintln(out, "\nNot compared:")
		for _, u := range c.Uncompared {
			fmt.Fprintf(out, "  %s\n", u)
		}
	}
	return nil
}

func printBaseline(out io.Writer, path string, s *baseline.State) error {
	fmt.Fprintf(out, "Baseline   %s\nSaved      %s by syno %s\nNAS        %s (serial %s)\n\n", path,
		s.Created.Local().Format("2006-01-02 15:04"), orDash(s.Syno), s.URL, orDash(s.Serial))
	w := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
	fmt.Fprintln(w, "PART\tRECORDS")
	for _, p := range baseline.Parts {
		part, ok := s.Parts[p.Name]
		switch {
		case !ok:
			fmt.Fprintf(w, "%s\tnot in this baseline\n", p.Name)
		case part.Records == nil:
			fmt.Fprintf(w, "%s\tnot read when saved\n", p.Name)
		default:
			fmt.Fprintf(w, "%s\t%d\n", p.Name, len(part.Records))
		}
	}
	return w.Flush()
}

// baselineCompare returns, for syno doctor, the comparison of the saved
// baseline of the profile in use with the state now, or nil when none is
// saved.
func baselineCompare(ctx context.Context, client *dsm.Client) (*baseline.Comparison, error) {
	path, err := baselinePath()
	if err != nil {
		return nil, err
	}
	base, err := baseline.Load(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	now, _ := baseline.Read(ctx, client, client.Base, version.Version, time.Now())
	return baseline.Compare(base, now), nil
}
