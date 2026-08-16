package nix

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode"
)

// PathInfo is one entry from `nix path-info -r --json`, keyed in the output by
// its store path. Only the fields we use are declared; the rest (ca, deriver,
// narHash, signatures) are ignored.
type PathInfo struct {
	Path    string
	NarSize int64 `json:"narSize"`
}

// Package is a store path split into a name, a version and an output. Raw is
// kept because the split is a heuristic and the caller sometimes wants the
// truth instead of the guess — see SplitNameVersion.
type Package struct {
	Raw     string // basename with the hash stripped
	Name    string
	Version string
	Output  string // "man", "dev", … — empty for the default output
	NarSize int64
	Path    string
}

// nixOutputs are the suffixes nix appends for a derivation's non-default
// outputs. They sit exactly where a version component would, which is how
// `fzf-0.74.2-man` came to be read as a different version of fzf from
// `fzf-0.74.2` — inventing a version change out of a package that had merely
// gained its man pages.
//
// Only ever consulted for the LAST field of an already-parsed version, so a
// package genuinely called something-dev is not mangled.
// The list cannot be exhaustive — a derivation may name its outputs anything,
// and pipewire's `jack` is a reminder that they do. An unknown output name is
// not silently wrong: it shows up as an extra entry in the version SET, so
// pipewire reads as "1.6.8, 1.6.8-jack" rather than as an upgrade to jack.
// Truthful and slightly noisy, which is the right way round.
var nixOutputs = map[string]bool{
	"man": true, "dev": true, "doc": true, "devdoc": true, "devman": true,
	"lib": true, "bin": true, "info": true, "out": true, "debug": true,
	"static": true, "dist": true, "jack": true, "systemd": true,
}

// Closure is the set of store paths a system depends on, indexed by package
// name for diffing.
type Closure struct {
	Root  string
	Paths map[string]Package // keyed by store path
	Total int64
}

// ReadClosure enumerates everything the given store path depends on.
//
// `nix path-info -r --json` returns the whole closure in one shot with a
// narSize per path; on this machine that is ~2500 paths in about a quarter of a
// second, which is fast enough to do on demand rather than caching.
func ReadClosure(ctx context.Context, root string) (Closure, error) {
	c := Closure{Root: root, Paths: map[string]Package{}}

	out, err := run(ctx, "nix", "path-info", "-r", "--json", root)
	if err != nil {
		return c, fmt.Errorf("reading closure of %s: %w", root, err)
	}

	// Newer nix returns an object keyed by store path; older versions returned
	// an array of objects each carrying a "path". Both are accepted so the tool
	// does not break on a nix upgrade.
	var asObject map[string]PathInfo
	if err := json.Unmarshal(out, &asObject); err == nil {
		for path, info := range asObject {
			c.add(path, info.NarSize)
		}
		return c, nil
	}

	var asArray []struct {
		Path    string `json:"path"`
		NarSize int64  `json:"narSize"`
	}
	if err := json.Unmarshal(out, &asArray); err != nil {
		return c, fmt.Errorf("parsing closure of %s: %w", root, err)
	}
	for _, e := range asArray {
		c.add(e.Path, e.NarSize)
	}
	return c, nil
}

func (c *Closure) add(path string, size int64) {
	p := ParsePath(path)
	p.NarSize = size
	p.Path = path
	c.Paths[path] = p
	c.Total += size
}

// ChangeKind says what happened, explicitly.
//
// This used to be inferred from whether Before and After were empty, which
// worked right up until it met the large number of store paths that have no
// version at all — `etc`, `pam.d`, `hm_..zshrc`, every generated unit. For
// those, "added" and "changed" and "removed" all look identical as a pair of
// empty strings, and the diff rendered nonsense like `· → ·`. The kind is
// known at the point the Change is built, so it is recorded there.
type ChangeKind int

const (
	ChangeAdded ChangeKind = iota
	ChangeRemoved
	ChangeVersion // the version set moved
	ChangeSize    // same versions, different bytes: a rebuild or a new output
)

// Change is one line of a diff.
type Change struct {
	Kind ChangeKind
	Name string

	// Before and After are version strings, which may legitimately be empty
	// for a store path that carries no version. Read Kind, not these, to know
	// what happened.
	Before string
	After  string

	// SizeDelta is bytes added minus bytes removed for this package. It can be
	// negative on an upgrade that shrinks.
	SizeDelta int64
}

func (c Change) Added() bool    { return c.Kind == ChangeAdded }
func (c Change) Removed() bool  { return c.Kind == ChangeRemoved }
func (c Change) SizeOnly() bool { return c.Kind == ChangeSize }

// Diff is the result of comparing two closures.
type Diff struct {
	Added      []Change
	Removed    []Change
	Changed    []Change
	SizeBefore int64
	SizeAfter  int64
}

// SizeDelta is the change in total closure size. Note this is the difference
// between the two closures' totals, NOT the sum of the per-package deltas:
// paths shared between the two are counted once in each total and so cancel,
// which is the number a human means by "how much bigger did it get".
func (d Diff) SizeDelta() int64 { return d.SizeAfter - d.SizeBefore }

// DiffClosures compares two closures at package granularity.
//
// Grouping is by NAME rather than by store path, because a version bump changes
// the path and would otherwise read as one removal plus one unrelated addition.
//
// Within a name, every path is aggregated: a package routinely appears several
// times in one closure — different outputs, or two versions pulled in by
// different dependents — and each of those is a store path of its own. The
// aggregate keeps the SET of versions and the TOTAL size, which is what makes
// the two interesting cases distinguishable:
//
//   - the version set changed        → a real upgrade or downgrade
//   - the versions are the same but  → a rebuild, or an output appearing;
//     the total size changed           no version moved but bytes did
//
// That second case is the one an earlier version of this dropped on the floor,
// and it is not noise: `nix store diff-closures` reports it too, as a bare size
// line. pipewire gaining 571 KiB at the same version is worth seeing.
func DiffClosures(before, after Closure) Diff {
	b := aggregate(before)
	a := aggregate(after)

	var d Diff
	d.SizeBefore = before.Total
	d.SizeAfter = after.Total

	for name, bp := range b {
		ap, ok := a[name]
		if !ok {
			d.Removed = append(d.Removed, Change{
				Kind:      ChangeRemoved,
				Name:      name,
				Before:    bp.versionString(),
				SizeDelta: -bp.total,
			})
			continue
		}

		bv, av := bp.versionString(), ap.versionString()
		switch {
		case bv != av:
			d.Changed = append(d.Changed, Change{
				Kind: ChangeVersion,
				Name: name, Before: bv, After: av, SizeDelta: ap.total - bp.total,
			})
		case ap.total != bp.total:
			d.Changed = append(d.Changed, Change{
				Kind: ChangeSize,
				Name: name, Before: bv, After: av, SizeDelta: ap.total - bp.total,
			})
		}
	}

	for name, ap := range a {
		if _, ok := b[name]; ok {
			continue
		}
		d.Added = append(d.Added, Change{
			Kind:      ChangeAdded,
			Name:      name,
			After:     ap.versionString(),
			SizeDelta: ap.total,
		})
	}

	sortChanges(d.Added)
	sortChanges(d.Removed)
	sortChanges(d.Changed)
	return d
}

func sortChanges(cs []Change) {
	sort.Slice(cs, func(i, j int) bool { return cs[i].Name < cs[j].Name })
}

// packageSet is every path in a closure sharing one package name.
type packageSet struct {
	versions map[string]bool
	total    int64
}

// versionString renders the set deterministically. More than one version of the
// same package in a single closure is normal — two dependents wanting different
// ones — and collapsing that to a single "winner" would misreport which
// versions are actually present.
func (p packageSet) versionString() string {
	if len(p.versions) == 0 {
		return ""
	}
	vs := make([]string, 0, len(p.versions))
	for v := range p.versions {
		if v != "" {
			vs = append(vs, v)
		}
	}
	if len(vs) == 0 {
		return ""
	}
	sort.Strings(vs)
	return strings.Join(vs, ", ")
}

func aggregate(c Closure) map[string]packageSet {
	out := make(map[string]packageSet, len(c.Paths))
	for _, p := range c.Paths {
		set, ok := out[p.Name]
		if !ok {
			set = packageSet{versions: map[string]bool{}}
		}
		set.versions[p.Version] = true
		set.total += p.NarSize
		out[p.Name] = set
	}
	return out
}

// SplitNameVersion splits a store path into a package name and version.
//
// THIS IS A HEURISTIC AND CANNOT BE ANYTHING ELSE. A store basename is
// `<32-char hash>-<name>-<version>`, and nothing distinguishes the hyphens
// inside a name from the one before the version — `base16-schemes-0-unstable-2026-01-15`
// and `gnome-shell-50.1` have the same shape. The rule used here is nix's own
// convention: the version begins at the first hyphen-separated field that
// starts with a digit. That gets both of those right and still fails on names
// with a digit-leading component, which is why Raw is returned too and the UI
// falls back to it when Version is empty.
//
// Returns (name, version, raw) where raw is the basename with the hash removed.
// Use ParsePath when the output matters too.
func SplitNameVersion(storePath string) (name, version, raw string) {
	p := ParsePath(storePath)
	return p.Name, p.Version, p.Raw
}

// ParsePath splits a store path into name, version and output.
//
// The output is separated because nix appends it exactly where a version
// component would go: `fzf-0.74.2` and `fzf-0.74.2-man` are one package with
// two outputs, not two versions. Reading the second as version "0.74.2-man"
// makes a closure that gained a man page look like a version change, which is
// the sort of wrong that survives a long time because it is plausible.
func ParsePath(storePath string) Package {
	base := storePath
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}

	// Strip the hash: everything up to and including the first hyphen. Store
	// hashes are a fixed 32 characters, so anything shorter is not a store path
	// and is passed through untouched.
	if i := strings.Index(base, "-"); i == 32 {
		base = base[i+1:]
	}

	p := Package{Raw: base, Name: base}

	fields := strings.Split(base, "-")
	for i := 1; i < len(fields); i++ {
		if fields[i] == "" {
			continue
		}
		if !unicode.IsDigit(rune(fields[i][0])) {
			continue
		}

		p.Name = strings.Join(fields[:i], "-")
		versionFields := fields[i:]

		// A trailing known output name is an output, not part of the version.
		// Checked only on the LAST field, and only when something remains, so
		// a version that genuinely ends in a word — `0-unstable-2026-01-15`
		// ends in a number, but others do not — is not eaten wholesale.
		if len(versionFields) > 1 {
			last := versionFields[len(versionFields)-1]
			if nixOutputs[last] {
				p.Output = last
				versionFields = versionFields[:len(versionFields)-1]
			}
		}

		p.Version = strings.Join(versionFields, "-")
		return p
	}

	// No version-looking field: the whole thing is the name. Common for
	// generated units and config files (`etc`, `btop-theme.theme`).
	//
	// An output can still be present — `something-man` with no version — but
	// stripping it here would corrupt names that simply end in one of those
	// words, and with no version to anchor against there is no way to tell.
	// Left alone deliberately.
	return p
}
