package nix

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Profile is a nix profile — a directory of numbered generation symlinks plus
// one unnumbered link naming the current one.
//
// The system profile is a special case rather than the general one. Only it has
// a nixos-rebuild that can report the NixOS version, kernel and configuration
// revision of each generation; for any other profile those fields do not exist,
// and the listing has to be built from the symlinks themselves. Both are
// supported because the interesting profiles are not all system profiles — a
// standalone home-manager keeps its generations in exactly this shape, and
// "what did that home-manager switch change" is the same question.
type Profile struct {
	// Path is the unnumbered symlink, e.g. /nix/var/nix/profiles/system.
	Path string

	// System marks the NixOS system profile, which supports the richer
	// listing and the boot-state comparison. Nothing else does.
	System bool
}

// SystemProfile is the NixOS system profile, and the default.
func SystemProfile() Profile {
	return Profile{Path: "/nix/var/nix/profiles/system", System: true}
}

// ProfileAt names an arbitrary profile. It is treated as a system profile only
// when it IS the system profile — the extra fields come from nixos-rebuild,
// which knows about exactly one.
func ProfileAt(path string) (Profile, error) {
	abs, err := filepath.Abs(expandHome(path))
	if err != nil {
		return Profile{}, err
	}

	// The directory has to exist; the symlink itself may not, if the profile
	// has never been built.
	if _, err := os.Stat(filepath.Dir(abs)); err != nil {
		return Profile{}, fmt.Errorf("no profile directory at %s: %w", filepath.Dir(abs), err)
	}

	abs = resolveProfileLink(abs)
	return Profile{Path: abs, System: abs == SystemProfile().Path}, nil
}

// resolveProfileLink follows a symlink that points at ANOTHER PROFILE rather
// than at a store path.
//
// This is the ~/.nix-profile case, and it is the path a person is most likely
// to type. Nix does not keep generations there — it is a convenience link to
// ~/.local/state/nix/profiles/profile, which is where the numbered generations
// actually live. Looking for `.nix-profile-1-link` beside the convenience link
// finds nothing, and the tool reports an empty profile for one that is fine.
//
// A link is followed only when its target is ITSELF a profile — that is, when
// the target has numbered generation siblings. A profile's own link points at a
// package, and following that lands in a directory with no generations near it.
//
// Deliberately not "stop when the target is under /nix/store": that hardcodes
// where the store lives, which $NIX_STORE_DIR can move and a test has no copy
// of at all. Asking whether the target looks like a profile is the question
// actually being asked, and it needs no knowledge of the store.
func resolveProfileLink(path string) string {
	for range 8 { // bounded: a symlink loop must not hang the tool
		target, err := os.Readlink(path)
		if err != nil {
			return path // not a symlink, or unreadable — either way, done
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path), target)
		}
		if !looksLikeProfile(target) {
			return path
		}
		path = target
	}
	return path
}

// looksLikeProfile reports whether a path has numbered generation siblings,
// which is what makes something a profile rather than a link to one.
func looksLikeProfile(path string) bool {
	matches, err := filepath.Glob(path + "-*-link")
	return err == nil && len(matches) > 0
}

// Name is a short label for the header.
func (p Profile) Name() string {
	if p.System {
		return "system"
	}
	return filepath.Base(p.Path)
}

// expandHome resolves a leading ~, which matters because a profile path is the
// one argument most likely to be typed with one.
func expandHome(path string) string {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return filepath.Join(home, path[1:])
}

// KnownProfiles lists the profiles worth offering, skipping any that do not
// exist. Used for the error message when a named one cannot be read — a list
// of what IS there beats "no such profile".
func KnownProfiles() []Profile {
	home, _ := os.UserHomeDir()

	candidates := []string{
		SystemProfile().Path,
		filepath.Join(home, ".local/state/nix/profiles/home-manager"),
		filepath.Join(home, ".local/state/nix/profiles/profile"),
		filepath.Join(home, ".nix-profile"),
	}

	seen := map[string]bool{}

	var out []Profile
	for _, path := range candidates {
		// Stat, NOT Lstat. A dangling symlink is exactly what ~/.nix-profile is
		// on a machine where home-manager runs as a NixOS module and the
		// standalone user profile was never created — Lstat succeeds on it and
		// the tool ends up offering a profile that does not exist.
		if _, err := os.Stat(path); err != nil {
			continue
		}

		// After resolution two candidates can be the same profile;
		// ~/.nix-profile is usually a link to the one below it.
		resolved := resolveProfileLink(path)
		if seen[resolved] {
			continue
		}
		seen[resolved] = true

		out = append(out, Profile{Path: resolved, System: resolved == SystemProfile().Path})
	}
	return out
}

// generationsFromLinks builds a listing by reading the profile directory.
//
// This is the fallback for every profile that is not the system one, and it is
// poorer by necessity: the NixOS version, kernel version and configuration
// revision live in files inside a *system* closure and simply are not there for
// a home-manager or user profile. What it can report — the number, the date and
// the closure — is enough for the list and for the diff, which is most of what
// the tool does.
//
// Reading symlinks rather than shelling out to `nix-env -p … --list-generations`
// is deliberate: that command takes a lock on the profile and fails with
// "Permission denied" for any profile the current user does not own, which
// includes every per-user profile but their own. Lstat needs no such right.
func generationsFromLinks(p Profile) ([]Generation, error) {
	dir := filepath.Dir(p.Path)
	prefix := filepath.Base(p.Path) + "-"

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", dir, err)
	}

	current, _ := filepath.EvalSymlinks(p.Path)

	var gens []Generation
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, "-link") {
			continue
		}

		number, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, prefix), "-link"))
		if err != nil {
			continue
		}

		link := filepath.Join(dir, name)
		g := Generation{Number: number, Link: link}

		// The symlink's own mtime is when the generation was created. Lstat,
		// not Stat: the latter follows the link and reports the store path's
		// timestamp, which is always the epoch.
		if info, err := os.Lstat(link); err == nil {
			g.Date = info.ModTime()
		}

		if resolved, err := filepath.EvalSymlinks(link); err == nil {
			g.StorePath = resolved
			g.Current = resolved == current
		}

		gens = append(gens, g)
	}

	if len(gens) == 0 {
		return nil, fmt.Errorf("no generations found for the profile at %s", p.Path)
	}

	sort.Slice(gens, func(i, j int) bool { return gens[i].Number > gens[j].Number })
	return gens, nil
}
