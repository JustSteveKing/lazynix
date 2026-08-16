package nix

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// THE STORE, AND WHAT IS HOLDING IT.
//
// A nix store only grows until something lets go. Every path that survives a
// garbage collection does so because some ROOT reaches it, so "why is this 23
// gigabytes" is really "what are the roots, and what do they pin". That is the
// question this file answers, and it is the one the built-in tools answer
// least well: `nix-store --gc --print-roots` prints six hundred lines with no
// sizes and no indication of which of them you could actually do something
// about.

// RootKind categorises a GC root by what it is, which is what decides whether
// you can do anything about it.
type RootKind int

const (
	// RootProcess is an in-memory root held by a running process. nix censors
	// the path, and it disappears when the process does — nothing to act on.
	RootProcess RootKind = iota

	RootGeneration // a system profile generation
	RootRunning    // /run/current-system or /run/booted-system
	RootProfile    // a user or home-manager profile
	RootChannel    // a nix channel
	RootBuildResult
	RootDevShell // direnv / nix develop, which pin whole flake inputs
	RootOther
)

func (k RootKind) String() string {
	switch k {
	case RootProcess:
		return "process"
	case RootGeneration:
		return "generation"
	case RootRunning:
		return "running"
	case RootProfile:
		return "profile"
	case RootChannel:
		return "channel"
	case RootBuildResult:
		return "build result"
	case RootDevShell:
		return "dev shell"
	default:
		return "other"
	}
}

// Removable reports whether deleting this root is something a person could
// reasonably do. A build result left in a repo is; the running system is not.
func (k RootKind) Removable() bool {
	return k == RootBuildResult || k == RootDevShell
}

// Root is one garbage collection root.
type Root struct {
	Kind RootKind

	// Path is the root itself — a symlink, usually. Empty for a process root,
	// which nix will not name.
	Path string

	// Target is the store path it pins.
	Target string

	// ClosureSize is filled in on demand; -1 until measured. Measuring every
	// root up front would mean six hundred closure walks for a number most of
	// them never show.
	ClosureSize int64
}

// Name is the label for the list.
func (r Root) Name() string {
	if r.Path == "" {
		return "(held by a running process)"
	}
	return r.Path
}

// Roots lists the garbage collection roots.
//
// Fast — about a tenth of a second for six hundred roots — because it reads
// nix's own root registry rather than walking anything.
func Roots(ctx context.Context) ([]Root, error) {
	out, err := run(ctx, "nix-store", "--gc", "--print-roots")
	if err != nil {
		return nil, fmt.Errorf("listing GC roots: %w", err)
	}

	var roots []Root
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		// `"<root>" -> <store path>`
		parts := strings.SplitN(line, " -> ", 2)
		if len(parts) != 2 {
			continue
		}

		path := strings.Trim(strings.TrimSpace(parts[0]), `"`)
		target := strings.TrimSpace(parts[1])

		// nix prints {censored} for roots held in a process's memory rather
		// than on disk. There is no path to show and nothing to remove.
		if path == "{censored}" {
			path = ""
		}

		roots = append(roots, Root{
			Kind:        classifyRoot(path),
			Path:        path,
			Target:      target,
			ClosureSize: -1,
		})
	}

	// Actionable kinds first, then by path, so the six hundred process roots do
	// not bury the eighteen that mean something.
	sort.SliceStable(roots, func(i, j int) bool {
		if roots[i].Kind != roots[j].Kind {
			return roots[i].Kind > roots[j].Kind
		}
		return roots[i].Path < roots[j].Path
	})

	return roots, nil
}

func classifyRoot(path string) RootKind {
	switch {
	case path == "":
		return RootProcess
	case path == "/run/current-system" || path == "/run/booted-system":
		return RootRunning
	case strings.HasPrefix(path, ProfilesDir+"/system-"):
		return RootGeneration
	case strings.Contains(path, "/.direnv/"), strings.Contains(path, "/nix/var/nix/gcroots/auto/"):
		return RootDevShell
	case strings.Contains(path, "channels"):
		return RootChannel
	case strings.Contains(path, "/profiles/"), strings.Contains(path, "home-manager/gcroots"):
		return RootProfile
	}

	// `result`, `result-1`, `result-foo` — what `nix build` leaves behind, and
	// the most commonly forgotten thing pinning a store.
	base := filepath.Base(path)
	if base == "result" || strings.HasPrefix(base, "result-") {
		return RootBuildResult
	}

	return RootOther
}

// RootSummary counts roots by kind, for a header that says what the list is
// mostly made of before you scroll it.
type RootSummary struct {
	Total      int
	Processes  int
	Actionable int
}

func SummariseRoots(roots []Root) RootSummary {
	var s RootSummary
	s.Total = len(roots)
	for _, r := range roots {
		switch {
		case r.Kind == RootProcess:
			s.Processes++
		case r.Kind.Removable():
			s.Actionable++
		}
	}
	return s
}

// Reclaimable is what a garbage collection would actually free.
type Reclaimable struct {
	Paths int
	Bytes int64
}

// ScanReclaimable measures what `nix-collect-garbage` would delete.
//
// Deliberately NOT run at startup: it takes the better part of ten seconds here
// — two to enumerate the dead paths and the rest to size them — and it is a
// question you ask occasionally rather than every time the tool opens.
//
// `nix-store --gc --print-dead` rather than `nix store gc --dry-run`, because
// the latter reports a count in prose and this needs the paths themselves in
// order to add their sizes up.
func ScanReclaimable(ctx context.Context) (Reclaimable, error) {
	out, err := run(ctx, "nix-store", "--gc", "--print-dead")
	if err != nil {
		return Reclaimable{}, fmt.Errorf("finding dead paths: %w", err)
	}

	var paths []string
	for _, line := range strings.Split(string(out), "\n") {
		if line = strings.TrimSpace(line); strings.HasPrefix(line, "/nix/store/") {
			paths = append(paths, line)
		}
	}

	if len(paths) == 0 {
		return Reclaimable{}, nil
	}

	size, err := totalNarSize(ctx, paths)
	if err != nil {
		// The count is still worth reporting even if sizing failed.
		return Reclaimable{Paths: len(paths)}, nil
	}

	return Reclaimable{Paths: len(paths), Bytes: size}, nil
}

// totalNarSize sums the sizes of the given store paths.
//
// Batched, because a store with a lot of garbage in it can list tens of
// thousands of paths and every one of them goes on a command line. The limit is
// well under any plausible ARG_MAX while still being few enough round trips to
// stay quick.
func totalNarSize(ctx context.Context, paths []string) (int64, error) {
	const batch = 500

	var total int64
	for start := 0; start < len(paths); start += batch {
		end := min(start+batch, len(paths))

		args := append([]string{"path-info", "-S", "--json"}, paths[start:end]...)
		out, err := run(ctx, "nix", args...)
		if err != nil {
			return total, err
		}

		size, err := sumNarSizes(out)
		if err != nil {
			return total, err
		}
		total += size
	}

	return total, nil
}

// sumNarSizes handles both shapes `nix path-info --json` has had: an object
// keyed by store path, and an array of objects each carrying one.
func sumNarSizes(data []byte) (int64, error) {
	var asObject map[string]struct {
		NarSize int64 `json:"narSize"`
	}
	if err := json.Unmarshal(data, &asObject); err == nil {
		var total int64
		for _, v := range asObject {
			total += v.NarSize
		}
		return total, nil
	}

	var asArray []struct {
		NarSize int64 `json:"narSize"`
	}
	if err := json.Unmarshal(data, &asArray); err != nil {
		return 0, fmt.Errorf("parsing path sizes: %w", err)
	}

	var total int64
	for _, v := range asArray {
		total += v.NarSize
	}
	return total, nil
}

// ClosureSize measures what one path pins.
//
// Note these DO NOT ADD UP across roots, and the UI must not present them as
// though they do: six system generations share nearly everything, so summing
// their closures gives a number several times the size of the store. Each one
// answers "how much would exist if only this root did", which is the useful
// per-root question and a useless total.
func ClosureSize(ctx context.Context, path string) (int64, error) {
	c, err := ReadClosure(ctx, path)
	if err != nil {
		return 0, err
	}
	return c.Total, nil
}

// WhyDependsArgs asks how one path reaches another. Exposed as argv because the
// answer is a tree that is better shown as nix prints it than re-rendered.
func WhyDependsArgs(from, to string) []string {
	return []string{"nix", "why-depends", from, to}
}
