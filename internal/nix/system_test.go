package nix

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"
)

// These exercise the real system profile rather than fixtures. They are the
// tests that would have caught a JSON shape change in nix or nixos-rebuild,
// which is the failure mode this package is most exposed to — every fixture
// here was captured from a machine that could have moved on since.
//
// They skip cleanly anywhere there is no NixOS to look at.
// requireNixOS skips when there is no system to inspect.
//
// It checks for the BINARY as well as the profile, because those come apart in
// the one place it matters: inside nix's own build sandbox, where buildGoModule
// runs the test suite. `nixos-rebuild` is not on PATH there, and a guard that
// only looked at /run/current-system let these tests run and fail the package
// build — the tool could not be packaged at all until this was fixed.
func requireNixOS(t *testing.T) {
	t.Helper()
	if _, err := os.Stat("/run/current-system"); err != nil {
		t.Skip("not a running NixOS system")
	}
	if _, err := exec.LookPath("nixos-rebuild"); err != nil {
		t.Skip("nixos-rebuild is not on PATH (build sandbox?)")
	}
}

func TestGenerationsAgainstRealProfile(t *testing.T) {
	requireNixOS(t)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	gens, err := Generations(ctx, SystemProfile())
	if err != nil {
		t.Fatalf("Generations: %v", err)
	}
	if len(gens) == 0 {
		t.Fatal("no generations returned")
	}

	// Newest first.
	for i := 1; i < len(gens); i++ {
		if gens[i-1].Number <= gens[i].Number {
			t.Fatalf("generations out of order at %d: %d then %d",
				i, gens[i-1].Number, gens[i].Number)
		}
	}

	var current, booted int
	for _, g := range gens {
		if g.Current {
			current++
		}
		if g.Booted {
			booted++
		}
		if g.Date.IsZero() {
			t.Errorf("generation %d has no parseable date", g.Number)
		}
	}

	if current != 1 {
		t.Errorf("expected exactly one current generation, got %d", current)
	}
	// Booted can legitimately be zero — if the booted closure has been
	// replaced by a newer generation at the same store path, or collected —
	// but never more than one.
	if booted > 1 {
		t.Errorf("expected at most one booted generation, got %d", booted)
	}
}

func TestBootStateAgainstRealSystem(t *testing.T) {
	requireNixOS(t)

	s, err := ReadBootState()
	if err != nil {
		t.Fatalf("ReadBootState: %v", err)
	}

	if s.Booted == "" || s.Current == "" {
		t.Fatal("boot state has no paths")
	}
	if s.BootedKernel == "" || s.CurrentKernel == "" {
		t.Error("kernel could not be resolved from a system closure")
	}

	// The invariant that matters: a reboot is only ever demanded on the
	// strength of the kernel or initrd, never on the system closure alone.
	// Getting this backwards is the bug the whole type exists to prevent.
	if s.RebootRequired() && !s.KernelChanged && !s.InitrdChanged {
		t.Error("RebootRequired with neither kernel nor initrd changed")
	}
	if !s.SystemChanged && s.RebootRequired() {
		t.Error("reboot demanded while running the booted configuration")
	}

	t.Logf("boot state: %s", s.Summary())
}

func TestClosureDiffAgainstRealSystem(t *testing.T) {
	requireNixOS(t)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	booted, err := BootedSystem()
	if err != nil {
		t.Fatalf("BootedSystem: %v", err)
	}
	current, err := CurrentSystem()
	if err != nil {
		t.Fatalf("CurrentSystem: %v", err)
	}

	before, err := ReadClosure(ctx, booted)
	if err != nil {
		t.Fatalf("ReadClosure(booted): %v", err)
	}
	after, err := ReadClosure(ctx, current)
	if err != nil {
		t.Fatalf("ReadClosure(current): %v", err)
	}

	if len(before.Paths) == 0 || len(after.Paths) == 0 {
		t.Fatal("a system closure came back empty")
	}
	if before.Total <= 0 || after.Total <= 0 {
		t.Fatal("a system closure has no size")
	}

	d := DiffClosures(before, after)

	// Diffing a closure against itself must produce nothing at all. This is
	// the cheap check that catches an accidental asymmetry in the grouping.
	self := DiffClosures(after, after)
	if len(self.Added)+len(self.Removed)+len(self.Changed) != 0 {
		t.Errorf("a closure diffed against itself is not empty: %d/%d/%d",
			len(self.Added), len(self.Removed), len(self.Changed))
	}
	if self.SizeDelta() != 0 {
		t.Errorf("self-diff has a size delta of %d", self.SizeDelta())
	}

	if booted == current {
		t.Skip("booted and current are the same closure; nothing to compare")
	}

	t.Logf("booted → current: %d changed, %d added, %d removed, %d bytes",
		len(d.Changed), len(d.Added), len(d.Removed), d.SizeDelta())

	// Every reported change must name a package. An empty name means the
	// splitter produced something unusable and the UI would render a blank row.
	for _, set := range [][]Change{d.Added, d.Removed, d.Changed} {
		for _, c := range set {
			if c.Name == "" {
				t.Error("a change has an empty package name")
			}
		}
	}
}

func TestReadLockAgainstRealFlake(t *testing.T) {
	const dir = "/home/steve/nixconfig"
	if _, err := os.Stat(dir + "/flake.lock"); err != nil {
		t.Skip("no flake.lock to read")
	}

	inputs, err := ReadLock(dir)
	if err != nil {
		t.Fatalf("ReadLock: %v", err)
	}
	if len(inputs) == 0 {
		t.Fatal("no inputs parsed")
	}

	// Oldest first.
	for i := 1; i < len(inputs); i++ {
		if inputs[i-1].LastModified.After(inputs[i].LastModified) {
			t.Fatalf("inputs out of order at %d", i)
		}
	}

	// The root node has no `locked` section and must not appear as an input.
	for _, in := range inputs {
		if in.Type == "" {
			t.Errorf("input %q has no type — the root node leaked in", in.Name)
		}
	}

	t.Logf("%d inputs, oldest %s (%s)", len(inputs), inputs[0].Name, inputs[0].Age().Round(time.Hour))
}
