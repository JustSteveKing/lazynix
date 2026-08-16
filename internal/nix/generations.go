// Package nix wraps the handful of nix and nixos-rebuild invocations lazynix
// needs. Everything in here shells out; nothing links against Nix itself.
//
// The division of labour is deliberate: commands that emit JSON are parsed as
// JSON, and commands that do not are avoided in favour of computing the same
// thing from ones that do. `nix store diff-closures` is the notable case —
// it does exactly what the diff pane needs but has no --json, emits ANSI
// colour and is an experimental interface, so closure.go rebuilds the diff
// from `nix path-info` instead.
package nix

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ProfilesDir holds every profile's generation symlinks. A profile is a link
// in here plus its numbered generations. Each
// generation is `system-<N>-link` pointing into the store, plus a `system`
// symlink naming the current one.
const ProfilesDir = "/nix/var/nix/profiles"

// Generation is one entry in the system profile.
type Generation struct {
	Number  int
	Date    time.Time
	NixOS   string
	Kernel  string
	Rev     string
	Current bool
	Booted  bool

	// Link is the profile symlink (system-N-link); StorePath is what it
	// resolves to. Both are kept because commands want different ones — the
	// link is stable to name, the store path is what closures are keyed on.
	Link      string
	StorePath string

	Specialisations []string
}

// HasRev reports whether this generation recorded the commit it was built
// from. Generations built before system.configurationRevision was set report
// the literal string "Unknown", which is not a revision and must not be shown
// as one.
func (g Generation) HasRev() bool {
	return g.Rev != "" && g.Rev != "Unknown"
}

// rawGeneration mirrors `nixos-rebuild list-generations --json`. The field
// names are its, not ours.
type rawGeneration struct {
	Generation            int      `json:"generation"`
	Date                  string   `json:"date"`
	NixosVersion          string   `json:"nixosVersion"`
	KernelVersion         string   `json:"kernelVersion"`
	ConfigurationRevision string   `json:"configurationRevision"`
	Specialisations       []string `json:"specialisations"`
	Current               bool     `json:"current"`
}

// generationDateLayout is what list-generations prints: a local-time timestamp
// with no zone and no T separator.
const generationDateLayout = "2006-01-02 15:04:05"

// Generations lists a profile's generations, newest first.
//
// For the system profile it shells out to nixos-rebuild, because that command
// is the only place the NixOS version, kernel version and configuration
// revision of a generation are available without evaluating it — they come from
// files inside the closure that it already knows how to find. It needs no
// privileges and takes well under a tenth of a second.
//
// Every other profile is read from its symlinks; see generationsFromLinks for
// what that can and cannot report.
func Generations(ctx context.Context, p Profile) ([]Generation, error) {
	if !p.System {
		return generationsFromLinks(p)
	}

	out, err := run(ctx, "nixos-rebuild", "list-generations", "--json")
	if err != nil {
		return nil, listGenerationsError(err)
	}

	var raw []rawGeneration
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, fmt.Errorf("parsing generation list: %w", err)
	}

	booted, bootedErr := BootedSystem()

	gens := make([]Generation, 0, len(raw))
	for _, r := range raw {
		g := Generation{
			Number:          r.Generation,
			NixOS:           r.NixosVersion,
			Kernel:          r.KernelVersion,
			Rev:             r.ConfigurationRevision,
			Current:         r.Current,
			Specialisations: r.Specialisations,
			Link:            filepath.Join(ProfilesDir, fmt.Sprintf("system-%d-link", r.Generation)),
		}

		// A malformed date is not worth failing the whole listing over; a
		// generation with a zero time still renders, just without a date.
		if t, err := time.ParseInLocation(generationDateLayout, r.Date, time.Local); err == nil {
			g.Date = t
		}

		// Resolving is best-effort: a generation whose store path has been
		// garbage collected out from under the symlink is still worth listing.
		if p, err := filepath.EvalSymlinks(g.Link); err == nil {
			g.StorePath = p
			if bootedErr == nil && p == booted {
				g.Booted = true
			}
		}

		gens = append(gens, g)
	}

	sort.Slice(gens, func(i, j int) bool { return gens[i].Number > gens[j].Number })
	return gens, nil
}

// listGenerationsError turns the exec failure into something that names the
// cause.
//
// `list-generations --json` is a relatively recent addition to nixos-rebuild,
// and on a NixOS old enough to lack it the raw failure is an argparse complaint
// about an unrecognised argument — which reads as a bug in this tool rather
// than as a version floor. Nothing else here depends on a modern nixos-rebuild,
// so it is worth saying so precisely instead of bumping a documented minimum
// nobody would read.
func listGenerationsError(err error) error {
	msg := err.Error()

	switch {
	case strings.Contains(msg, "executable file not found"):
		return fmt.Errorf(
			"nixos-rebuild is not on PATH — the system profile needs it; " +
				"use --profile to inspect a profile that does not")

	case strings.Contains(msg, "unrecognized arguments"),
		strings.Contains(msg, "unrecognised arguments"),
		strings.Contains(msg, "invalid choice"),
		strings.Contains(msg, "--json"):
		return fmt.Errorf(
			"this nixos-rebuild does not support `list-generations --json`, "+
				"which lazynix needs for the system profile (NixOS 24.11 or newer): %w", err)
	}

	return fmt.Errorf("listing generations: %w", err)
}

// CurrentSystem resolves /run/current-system — the configuration that is
// active right now.
func CurrentSystem() (string, error) { return filepath.EvalSymlinks("/run/current-system") }

// BootedSystem resolves /run/booted-system — the configuration this boot
// started from. It differs from CurrentSystem after any switch, which is the
// normal state on a machine that rebuilds often.
func BootedSystem() (string, error) { return filepath.EvalSymlinks("/run/booted-system") }

// ParseGenerationNumber extracts N from a `system-N-link` path. Used when
// working back from a store path or a profile entry to a generation.
func ParseGenerationNumber(link string) (int, bool) {
	base := filepath.Base(link)
	base = strings.TrimPrefix(base, "system-")
	base = strings.TrimSuffix(base, "-link")
	n, err := strconv.Atoi(base)
	if err != nil {
		return 0, false
	}
	return n, true
}

// Exists reports whether a path is present, used to tell a live generation
// from one whose closure has been collected.
func Exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
