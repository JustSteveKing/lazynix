package nix

import (
	"context"
	"os"
	"testing"
	"time"
)

// Roots are classified so the list can lead with the ones a person could do
// something about. On the machine this was written for, 648 of 666 roots are
// held by running processes — listing those first would bury the eighteen that
// matter.
func TestClassifyRoot(t *testing.T) {
	cases := map[string]RootKind{
		"": RootProcess,

		"/run/current-system": RootRunning,
		"/run/booted-system":  RootRunning,

		"/nix/var/nix/profiles/system-84-link": RootGeneration,

		"/home/steve/brain/.repos/forum/.direnv/flake-inputs/abc-source": RootDevShell,
		"/nix/var/nix/gcroots/auto/xyz":                                  RootDevShell,

		"/nix/var/nix/profiles/per-user/root/channels-1-link": RootChannel,

		"/home/steve/.local/state/home-manager/gcroots/current-home": RootProfile,

		// What `nix build` leaves behind, and the most commonly forgotten thing
		// pinning a store.
		"/home/steve/nixconfig/result":   RootBuildResult,
		"/home/steve/nixconfig/result-1": RootBuildResult,
		"/home/steve/x/result-doc":       RootBuildResult,

		"/home/steve/.cache/nix/flake-registry.json": RootOther,
	}

	for path, want := range cases {
		if got := classifyRoot(path); got != want {
			t.Errorf("classifyRoot(%q) = %v, want %v", path, got, want)
		}
	}
}

// Only the kinds a person can reasonably delete are marked removable. Offering
// to remove /run/current-system would be a bad suggestion.
func TestRemovableKinds(t *testing.T) {
	removable := map[RootKind]bool{RootBuildResult: true, RootDevShell: true}

	for _, k := range []RootKind{
		RootProcess, RootGeneration, RootRunning, RootProfile,
		RootChannel, RootBuildResult, RootDevShell, RootOther,
	} {
		if got := k.Removable(); got != removable[k] {
			t.Errorf("%v.Removable() = %v, want %v", k, got, removable[k])
		}
		if k.String() == "" {
			t.Errorf("%d has no name", k)
		}
	}
}

func TestSummariseRoots(t *testing.T) {
	roots := []Root{
		{Kind: RootProcess}, {Kind: RootProcess}, {Kind: RootProcess},
		{Kind: RootBuildResult}, {Kind: RootDevShell},
		{Kind: RootGeneration}, {Kind: RootRunning},
	}

	s := SummariseRoots(roots)
	if s.Total != 7 {
		t.Errorf("Total = %d, want 7", s.Total)
	}
	if s.Processes != 3 {
		t.Errorf("Processes = %d, want 3", s.Processes)
	}
	if s.Actionable != 2 {
		t.Errorf("Actionable = %d, want 2", s.Actionable)
	}
}

func TestSumNarSizes(t *testing.T) {
	// The object shape, which is what current nix emits.
	object := []byte(`{"/nix/store/a":{"narSize":100},"/nix/store/b":{"narSize":250}}`)
	if got, err := sumNarSizes(object); err != nil || got != 350 {
		t.Errorf("object form: got %d (%v), want 350", got, err)
	}

	// The array shape, which older versions emitted. Accepted so a nix upgrade
	// in either direction does not break the store pane.
	array := []byte(`[{"narSize":100},{"narSize":250}]`)
	if got, err := sumNarSizes(array); err != nil || got != 350 {
		t.Errorf("array form: got %d (%v), want 350", got, err)
	}

	if _, err := sumNarSizes([]byte(`not json`)); err == nil {
		t.Error("malformed JSON was accepted")
	}
}

// Against the real store. This is the one that would catch nix changing the
// format of `--print-roots`, which is the failure this package is most exposed
// to.
func TestRootsAgainstTheRealStore(t *testing.T) {
	requireNixOS(t)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	roots, err := Roots(ctx)
	if err != nil {
		t.Fatalf("Roots: %v", err)
	}
	if len(roots) == 0 {
		t.Fatal("no roots found on a running NixOS")
	}

	var named int
	for _, r := range roots {
		// Every root pins something; a root with no target means the line was
		// misparsed.
		if r.Target == "" {
			t.Errorf("a root has no target: %+v", r)
		}
		if r.Path != "" {
			named++
		}
	}

	// The actionable kinds must sort ahead of the process roots, or they are
	// buried under hundreds of entries nobody can act on.
	summary := SummariseRoots(roots)
	if summary.Processes > 0 && roots[0].Kind == RootProcess {
		t.Error("process roots sort first, burying the ones that matter")
	}

	t.Logf("%d roots (%d named, %d process, %d actionable)",
		summary.Total, named, summary.Processes, summary.Actionable)
}

// The running system must always be a root — if it were not, the machine could
// garbage-collect itself.
func TestRunningSystemIsARoot(t *testing.T) {
	requireNixOS(t)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	roots, err := Roots(ctx)
	if err != nil {
		t.Fatal(err)
	}

	current, err := CurrentSystem()
	if err != nil {
		t.Skip("cannot resolve the current system")
	}

	for _, r := range roots {
		if r.Target == current {
			return
		}
	}
	t.Errorf("the running system %s is not among the GC roots", current)
}

func TestWhyDependsArgs(t *testing.T) {
	argv := WhyDependsArgs("/nix/store/a", "/nix/store/b")
	if len(argv) != 4 || argv[1] != "why-depends" {
		t.Errorf("argv = %v", argv)
	}
	if argv[0] == "sudo" {
		t.Error("why-depends does not need root")
	}
}

func requireNixOSStore(t *testing.T) {
	t.Helper()
	if _, err := os.Stat("/nix/var/nix/profiles"); err != nil {
		t.Skip("no nix store to inspect")
	}
}

var _ = requireNixOSStore
