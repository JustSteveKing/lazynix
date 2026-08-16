package nix

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A profile is a link plus its numbered generations, and building one on disk
// is the only way to test the symlink reader without a NixOS to point at.
func fakeProfile(t *testing.T, name string, generations []int, current int) Profile {
	t.Helper()

	dir := t.TempDir()
	profile := filepath.Join(dir, name)

	for _, n := range generations {
		// The store path is stood in for by a plain directory; nothing in the
		// listing reads its contents.
		target := filepath.Join(dir, "store", itoa(n))
		if err := os.MkdirAll(target, 0o755); err != nil {
			t.Fatal(err)
		}

		link := filepath.Join(dir, name+"-"+itoa(n)+"-link")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}

		// Distinct mtimes, oldest generation first, so ordering is testable.
		stamp := time.Date(2026, 1, n, 12, 0, 0, 0, time.UTC)
		if err := os.Chtimes(link, stamp, stamp); err != nil {
			// Lchtimes would be better but is not in the standard library;
			// on the platforms this runs on Chtimes follows the link, which
			// still leaves the link's own mtime as "now" and only costs the
			// date assertion.
			t.Logf("could not set mtime: %v", err)
		}
	}

	if err := os.Symlink(filepath.Join(dir, "store", itoa(current)), profile); err != nil {
		t.Fatal(err)
	}

	return Profile{Path: profile}
}

func TestGenerationsFromLinks(t *testing.T) {
	p := fakeProfile(t, "home-manager", []int{1, 2, 3}, 3)

	gens, err := generationsFromLinks(p)
	if err != nil {
		t.Fatalf("generationsFromLinks: %v", err)
	}

	if len(gens) != 3 {
		t.Fatalf("got %d generations, want 3", len(gens))
	}

	// Newest first, matching the system listing.
	if gens[0].Number != 3 || gens[2].Number != 1 {
		t.Errorf("wrong order: %d, %d, %d", gens[0].Number, gens[1].Number, gens[2].Number)
	}

	var current int
	for _, g := range gens {
		if g.Current {
			current++
			if g.Number != 3 {
				t.Errorf("generation %d marked current, want 3", g.Number)
			}
		}
		if g.StorePath == "" {
			t.Errorf("generation %d has no store path", g.Number)
		}
		// The fields that only exist for a system profile must be empty rather
		// than filled with something invented.
		if g.NixOS != "" || g.Kernel != "" || g.HasRev() {
			t.Errorf("generation %d has system-only fields set: %+v", g.Number, g)
		}
	}
	if current != 1 {
		t.Errorf("got %d current generations, want exactly 1", current)
	}
}

// A directory with no generations is an error rather than an empty list — an
// empty list renders as "no generations found" and looks like a working profile
// with nothing in it.
func TestGenerationsFromLinksEmpty(t *testing.T) {
	dir := t.TempDir()
	if _, err := generationsFromLinks(Profile{Path: filepath.Join(dir, "nothing")}); err == nil {
		t.Error("expected an error for a profile with no generations")
	}
}

// Generations belonging to a DIFFERENT profile in the same directory must not
// be picked up. /nix/var/nix/profiles holds every system profile side by side,
// so prefix matching that is too loose would mix them.
func TestGenerationsFromLinksIgnoresOtherProfiles(t *testing.T) {
	p := fakeProfile(t, "system", []int{1, 2}, 2)
	dir := filepath.Dir(p.Path)

	// A neighbouring profile whose name starts the same way.
	target := filepath.Join(dir, "store", "99")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "system-profile-9-link")); err != nil {
		t.Fatal(err)
	}

	gens, err := generationsFromLinks(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range gens {
		if g.Number == 9 {
			t.Error("a neighbouring profile's generation leaked into the listing")
		}
	}
	if len(gens) != 2 {
		t.Errorf("got %d generations, want 2", len(gens))
	}
}

func TestSystemProfileIsMarkedSystem(t *testing.T) {
	if !SystemProfile().System {
		t.Error("the system profile is not marked as one")
	}
	if SystemProfile().Name() != "system" {
		t.Errorf("Name() = %q", SystemProfile().Name())
	}

	// Only the real system profile gets the richer listing; a look-alike
	// elsewhere must not, or it would be handed to nixos-rebuild.
	p, err := ProfileAt(filepath.Join(t.TempDir(), "system"))
	if err != nil {
		t.Fatal(err)
	}
	if p.System {
		t.Error("a profile named 'system' outside /nix/var/nix/profiles was treated as the system one")
	}
}

// ~/.nix-profile is a convenience link to the profile that actually holds the
// generations. Looking for generations beside the convenience link finds
// nothing and reports an empty profile for a perfectly good one.
func TestProfileAtFollowsAConvenienceLink(t *testing.T) {
	dir := t.TempDir()

	real := fakeProfile(t, "profile", []int{1, 2}, 2)
	convenience := filepath.Join(dir, ".nix-profile")
	if err := os.Symlink(real.Path, convenience); err != nil {
		t.Fatal(err)
	}

	p, err := ProfileAt(convenience)
	if err != nil {
		t.Fatal(err)
	}
	if p.Path != real.Path {
		t.Errorf("Path = %q, want the profile it points at (%q)", p.Path, real.Path)
	}

	gens, err := generationsFromLinks(p)
	if err != nil {
		t.Fatalf("no generations found through the convenience link: %v", err)
	}
	if len(gens) != 2 {
		t.Errorf("got %d generations, want 2", len(gens))
	}
}

// A profile's own link points into the store. Following THAT would land in a
// package directory with no generations anywhere near it.
func TestProfileAtDoesNotFollowIntoTheStore(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "system")

	if err := os.Symlink("/nix/store/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-thing", link); err != nil {
		t.Fatal(err)
	}

	p, err := ProfileAt(link)
	if err != nil {
		t.Fatal(err)
	}
	if p.Path != link {
		t.Errorf("Path = %q, want the profile link itself (%q)", p.Path, link)
	}
}

// A symlink loop must not hang the tool.
func TestResolveProfileLinkTerminatesOnALoop(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a")
	b := filepath.Join(dir, "b")

	if err := os.Symlink(b, a); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(a, b); err != nil {
		t.Fatal(err)
	}

	done := make(chan string, 1)
	go func() { done <- resolveProfileLink(a) }()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("resolveProfileLink did not terminate on a symlink loop")
	}
}

func TestProfileAtExpandsHome(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home directory")
	}

	p, err := ProfileAt("~/")
	if err != nil {
		t.Skipf("home is not usable as a profile path: %v", err)
	}
	if p.Path != filepath.Clean(home) {
		t.Errorf("Path = %q, want %q", p.Path, home)
	}
}
