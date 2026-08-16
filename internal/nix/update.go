package nix

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// UPDATING ON NIXOS IS NOT UPDATING A PACKAGE.
//
// There is no `update ffmpeg`. A package's version is a consequence of which
// nixpkgs the flake is pinned to, so the unit of update is an INPUT, and moving
// one moves everything that came from it. That is the whole reason a preview is
// worth building: "update nixpkgs" can mean four hundred packages and a kernel,
// and the only way to find out today is to do it and read the diff afterwards.

// UpdateArgs is the command that moves one or more inputs, or every input when
// none are named.
//
// NEVER PREFIXED WITH SUDO, and that is not a style preference. flake.lock is
// owned by the user who checked the repo out; running the update as root leaves
// root owning the lock file, and every later unprivileged update then fails
// with a permission error that names the file but not the cause. It is a
// documented, already-experienced failure in the config this was written
// alongside.
func UpdateArgs(dir string, inputs []string) []string {
	args := []string{"nix", "flake", "update"}
	args = append(args, inputs...)

	// --flake is a flag rather than a positional since nix 2.34; the older
	// `nix flake update <path>` form is gone and passing a path there would be
	// read as an input name.
	return append(args, "--flake", dir)
}

// Update moves the named inputs, or all of them when inputs is empty.
func Update(ctx context.Context, dir string, inputs []string, events chan<- StreamEvent) StreamResult {
	return stream(ctx, UpdateArgs(dir, inputs), dir, events)
}

// ToplevelArgs builds a configuration WITHOUT activating it or leaving a
// `result` symlink behind.
//
// `nixos-rebuild build` would work too and is what the rebuild pane runs, but
// it drops a `result` link in the working directory — which for a preview means
// littering the config repo with a symlink to something that may be about to be
// thrown away. `--no-link --print-out-paths` gives the store path on stdout
// instead, which is exactly what the diff needs and nothing more.
func ToplevelArgs(t Target) []string {
	return []string{
		"nix", "build", "--no-link", "--print-out-paths",
		t.Dir + "#nixosConfigurations." + t.Host + ".config.system.build.toplevel",
		"--log-format", "internal-json",
	}
}

// BuildToplevel builds the configuration and returns the store path it
// produced.
//
// Flake-only. A channel-based system has no flake to update and so never
// reaches here; see Target.
func BuildToplevel(ctx context.Context, t Target, events chan<- StreamEvent) (string, StreamResult) {
	res := stream(ctx, ToplevelArgs(t), t.Dir, events)
	if res.Err != nil {
		return "", res
	}

	// The path is the last non-empty line of stdout. Last rather than first
	// because a multi-output build prints one per line, and the toplevel is
	// what we asked for.
	var path string
	for _, line := range strings.Split(res.Stdout, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			path = line
		}
	}

	if path == "" {
		return "", StreamResult{
			Err:    fmt.Errorf("the build printed no store path"),
			Output: res.Output,
		}
	}
	return path, res
}

// LockSnapshot is a copy of flake.lock taken before an update, so the update
// can be undone.
//
// Reverting is a file write rather than anything clever: the lock IS the state,
// and putting the old bytes back is a complete undo. That is what makes
// previewing an update safe enough to offer — the escape hatch is total.
type LockSnapshot struct {
	Path    string
	Content []byte

	// Existed distinguishes "there was a lock and here it is" from "there was
	// no lock at all", which happens on a flake that has never been evaluated.
	// Restoring the second means deleting the file the update created, not
	// writing an empty one.
	Existed bool
}

// SnapshotLock reads flake.lock so it can be put back.
func SnapshotLock(dir string) (LockSnapshot, error) {
	path := filepath.Join(dir, "flake.lock")

	content, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return LockSnapshot{Path: path, Existed: false}, nil
	}
	if err != nil {
		return LockSnapshot{}, fmt.Errorf("reading %s: %w", path, err)
	}

	return LockSnapshot{Path: path, Content: content, Existed: true}, nil
}

// Restore puts the lock back as it was.
func (s LockSnapshot) Restore() error {
	if s.Path == "" {
		return fmt.Errorf("nothing was snapshotted")
	}

	if !s.Existed {
		// There was no lock before, so the complete undo is removing the one
		// the update wrote.
		if err := os.Remove(s.Path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("removing %s: %w", s.Path, err)
		}
		return nil
	}

	// 0644 rather than preserving the original mode: a lock file is not
	// sensitive, and reading the mode back would be one more thing to get
	// wrong for no benefit.
	if err := os.WriteFile(s.Path, s.Content, 0o644); err != nil {
		return fmt.Errorf("restoring %s: %w", s.Path, err)
	}
	return nil
}

// Changed reports whether the lock on disk now differs from the snapshot —
// i.e. whether the update actually moved anything.
//
// Worth asking before building: `nix flake update` on an input that is already
// current succeeds and changes nothing, and building to discover an empty diff
// wastes a minute for an answer the lock already gave.
func (s LockSnapshot) Changed() (bool, error) {
	if s.Path == "" {
		return false, fmt.Errorf("nothing was snapshotted")
	}

	current, err := os.ReadFile(s.Path)
	if os.IsNotExist(err) {
		return s.Existed, nil
	}
	if err != nil {
		return false, err
	}

	return string(current) != string(s.Content), nil
}

// InputChange is one input that moved, for the summary above the diff.
type InputChange struct {
	Name      string
	FromRev   string
	ToRev     string
	FromDate  string
	ToDate    string
	IsNew     bool
	IsRemoved bool
}

// DiffLocks reports which inputs moved between two lock files.
//
// The closure diff says what changed on the machine; this says what caused it.
// Both are worth showing — "ffmpeg 7 to 8" is the effect, "nixpkgs moved 12
// days" is the reason.
func DiffLocks(before, after []Input) []InputChange {
	byName := func(in []Input) map[string]Input {
		m := make(map[string]Input, len(in))
		for _, i := range in {
			m[i.Name] = i
		}
		return m
	}

	b, a := byName(before), byName(after)

	var changes []InputChange
	for name, bi := range b {
		ai, ok := a[name]
		if !ok {
			changes = append(changes, InputChange{Name: name, FromRev: bi.ShortRev(), IsRemoved: true})
			continue
		}
		if ai.Rev != bi.Rev {
			changes = append(changes, InputChange{
				Name:     name,
				FromRev:  bi.ShortRev(),
				ToRev:    ai.ShortRev(),
				FromDate: bi.LastModified.Format("2 Jan"),
				ToDate:   ai.LastModified.Format("2 Jan"),
			})
		}
	}
	for name, ai := range a {
		if _, ok := b[name]; !ok {
			changes = append(changes, InputChange{Name: name, ToRev: ai.ShortRev(), IsNew: true})
		}
	}

	return changes
}
