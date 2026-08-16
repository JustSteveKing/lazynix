package nix

import "testing"

func TestSplitNameVersion(t *testing.T) {
	const hash = "sdg18bn42dlvlfdg2vxpbw33i0spx05i" // 32 chars, a real store hash

	cases := []struct {
		in      string
		name    string
		version string
	}{
		// The ordinary shape.
		{hash + "-btop-1.4.7", "btop", "1.4.7"},
		{hash + "-niri-26.04", "niri", "26.04"},

		// A hyphenated name. The first digit-leading field is the version, so
		// the hyphen inside the name is not mistaken for the separator.
		{hash + "-gnome-shell-50.1", "gnome-shell", "50.1"},
		{hash + "-xwayland-satellite-0.8.2", "xwayland-satellite", "0.8.2"},
		{hash + "-noctalia-shell-4.7.7", "noctalia-shell", "4.7.7"},

		// The case that breaks naive "split on the last hyphen" rules: the
		// version itself contains hyphens and a date.
		{hash + "-base16-schemes-0-unstable-2026-01-15", "base16-schemes", "0-unstable-2026-01-15"},
		{hash + "-nixos-system-framework-desktop-26.11.20260805.b7c2ada",
			"nixos-system-framework-desktop", "26.11.20260805.b7c2ada"},

		// No version at all — generated files and units, which make up a good
		// share of a system closure.
		{hash + "-etc", "etc", ""},
		{hash + "-btop-theme.theme", "btop-theme.theme", ""},
		{hash + "-users-groups.json", "users-groups.json", ""},

		// Full path rather than a basename.
		{"/nix/store/" + hash + "-ghostty-1.3.1", "ghostty", "1.3.1"},

		// Not a store path: no 32-char hash prefix, so nothing is stripped.
		{"plain-name-1.0", "plain-name", "1.0"},

		// Outputs are NOT versions. This is the case that made a closure which
		// had merely gained fzf's man pages report a version change.
		{hash + "-fzf-0.74.2-man", "fzf", "0.74.2"},
		{hash + "-pipewire-1.6.1-dev", "pipewire", "1.6.1"},
		{hash + "-linux-7.1.6-debug", "linux", "7.1.6"},

		// …but a version whose last field merely looks wordy is left whole.
		{hash + "-base16-schemes-0-unstable-2026-01-15", "base16-schemes", "0-unstable-2026-01-15"},
	}

	for _, c := range cases {
		gotName, gotVersion, raw := SplitNameVersion(c.in)
		if gotName != c.name || gotVersion != c.version {
			t.Errorf("SplitNameVersion(%q)\n  got  name=%q version=%q\n  want name=%q version=%q",
				c.in, gotName, gotVersion, c.name, c.version)
		}
		if raw == "" {
			t.Errorf("SplitNameVersion(%q) returned an empty raw basename", c.in)
		}
	}
}

// A version bump must read as one changed package, not as an unrelated
// addition and removal. This is the whole reason the diff groups by name.
func TestDiffClosuresGroupsByName(t *testing.T) {
	const hash = "sdg18bn42dlvlfdg2vxpbw33i0spx05i"

	before := Closure{Paths: map[string]Package{}}
	before.add("/nix/store/"+hash+"-btop-1.4.6", 100)
	before.add("/nix/store/"+hash+"-ardour-9.7", 200)

	after := Closure{Paths: map[string]Package{}}
	after.add("/nix/store/"+hash+"-btop-1.4.7", 150)
	after.add("/nix/store/"+hash+"-wtype-0.4", 50)

	d := DiffClosures(before, after)

	if len(d.Changed) != 1 || d.Changed[0].Name != "btop" {
		t.Fatalf("expected btop as the only change, got %+v", d.Changed)
	}
	if got := d.Changed[0]; got.Before != "1.4.6" || got.After != "1.4.7" || got.SizeDelta != 50 {
		t.Errorf("btop change wrong: %+v", got)
	}
	if len(d.Added) != 1 || d.Added[0].Name != "wtype" || !d.Added[0].Added() {
		t.Errorf("expected wtype added, got %+v", d.Added)
	}
	if len(d.Removed) != 1 || d.Removed[0].Name != "ardour" || !d.Removed[0].Removed() {
		t.Errorf("expected ardour removed, got %+v", d.Removed)
	}
	if d.Removed[0].SizeDelta != -200 {
		t.Errorf("a removal should report a negative delta, got %d", d.Removed[0].SizeDelta)
	}

	// Totals come from the closures, not from summing the per-package deltas.
	if d.SizeDelta() != 200-300 {
		t.Errorf("SizeDelta = %d, want %d", d.SizeDelta(), -100)
	}
}

// Gaining an output at the same version is a size change, not a version change.
// Both halves of that matter: it must not be reported as an upgrade, and it
// must not vanish — `nix store diff-closures` reports it and so should this.
func TestDiffReportsOutputGainAsSizeOnly(t *testing.T) {
	const hash = "sdg18bn42dlvlfdg2vxpbw33i0spx05i"

	before := Closure{Paths: map[string]Package{}}
	before.add("/nix/store/"+hash+"-fzf-0.74.2", 5064272)

	after := Closure{Paths: map[string]Package{}}
	after.add("/nix/store/"+hash+"-fzf-0.74.2", 5064272)
	after.add("/nix/store/"+hash+"-fzf-0.74.2-man", 28112)

	d := DiffClosures(before, after)

	if len(d.Added) != 0 || len(d.Removed) != 0 {
		t.Errorf("an output gain should not add or remove a package: +%d -%d",
			len(d.Added), len(d.Removed))
	}
	if len(d.Changed) != 1 {
		t.Fatalf("expected one change, got %+v", d.Changed)
	}

	c := d.Changed[0]
	if !c.SizeOnly() {
		t.Errorf("expected a size-only change, got %q → %q", c.Before, c.After)
	}
	if c.Before != "0.74.2" || c.After != "0.74.2" {
		t.Errorf("the version moved when it should not have: %q → %q", c.Before, c.After)
	}
	if c.SizeDelta != 28112 {
		t.Errorf("SizeDelta = %d, want 28112", c.SizeDelta)
	}
}

// Two versions of one package in a single closure is normal — different
// dependents wanting different ones. Both must be reported rather than one
// silently winning.
func TestDiffKeepsMultipleVersions(t *testing.T) {
	const hash = "sdg18bn42dlvlfdg2vxpbw33i0spx05i"

	before := Closure{Paths: map[string]Package{}}
	before.add("/nix/store/"+hash+"-openssl-3.0.1", 100)

	after := Closure{Paths: map[string]Package{}}
	after.add("/nix/store/"+hash+"-openssl-3.0.1", 100)
	after.add("/nix/store/"+hash+"-openssl-3.5.0", 120)

	d := DiffClosures(before, after)

	if len(d.Changed) != 1 {
		t.Fatalf("expected one change, got %+v", d.Changed)
	}
	if got, want := d.Changed[0].After, "3.0.1, 3.5.0"; got != want {
		t.Errorf("After = %q, want %q — both versions should be listed", got, want)
	}
	if d.Changed[0].SizeOnly() {
		t.Error("a new version appearing is not a size-only change")
	}
}

func TestParsePathOutput(t *testing.T) {
	const hash = "sdg18bn42dlvlfdg2vxpbw33i0spx05i"

	p := ParsePath("/nix/store/" + hash + "-fzf-0.74.2-man")
	if p.Name != "fzf" || p.Version != "0.74.2" || p.Output != "man" {
		t.Errorf("got name=%q version=%q output=%q", p.Name, p.Version, p.Output)
	}

	// The default output has no suffix and must not acquire one.
	p = ParsePath("/nix/store/" + hash + "-fzf-0.74.2")
	if p.Output != "" {
		t.Errorf("default output should be empty, got %q", p.Output)
	}
}
