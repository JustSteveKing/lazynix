package nix

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// NOT EVERY NixOS IS A FLAKE, and a channel-based one must get a command that
// works rather than a --flake reference to a flake that is not there.
func TestRebuildArgsChannelTarget(t *testing.T) {
	channels := Target{Dir: "/etc/nixos", Flake: false}

	argv := RebuildArgs(channels, RebuildBuild)
	joined := strings.Join(argv, " ")

	if strings.Contains(joined, "--flake") {
		t.Errorf("a channel target got a flake reference: %v", argv)
	}
	if !strings.Contains(joined, "nixos-rebuild build") {
		t.Errorf("not a rebuild: %v", argv)
	}

	// A channel target is always ready — there is no host to resolve.
	if !channels.Ready() {
		t.Error("a channel target reports itself unready")
	}
	if !strings.Contains(channels.Describe(), "channels") {
		t.Errorf("Describe() = %q, want it to say channels", channels.Describe())
	}
}

func TestRebuildArgsFlakeTarget(t *testing.T) {
	flake := Target{Dir: "/home/x/cfg", Flake: true, Host: "box"}

	joined := strings.Join(RebuildArgs(flake, RebuildBuild), " ")
	if !strings.Contains(joined, "--flake /home/x/cfg#box") {
		t.Errorf("flake reference missing or wrong: %s", joined)
	}
	if flake.Describe() != "/home/x/cfg#box" {
		t.Errorf("Describe() = %q", flake.Describe())
	}
}

// A flake whose host has not been resolved yet is not ready — building it would
// produce `--flake dir#` and fail on the empty attribute.
func TestFlakeTargetNotReadyWithoutHost(t *testing.T) {
	if (Target{Dir: "/x", Flake: true}).Ready() {
		t.Error("a flake target with no host reports itself ready")
	}
}

func TestIsFlake(t *testing.T) {
	dir := t.TempDir()

	if IsFlake(dir) {
		t.Error("an empty directory was taken for a flake")
	}

	if err := os.WriteFile(filepath.Join(dir, "flake.nix"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !IsFlake(dir) {
		t.Error("a directory with a flake.nix was not taken for a flake")
	}
}

// DiscoverTarget must not treat a missing flake as a failure — a channel system
// is a supported thing to be, not a broken flake.
func TestDiscoverTargetOnAChannelSystem(t *testing.T) {
	dir := t.TempDir()

	target, err := DiscoverTarget(context.Background(), dir)
	if err != nil {
		t.Fatalf("a directory with no flake produced an error: %v", err)
	}
	if target.Flake {
		t.Error("a directory with no flake.nix was reported as a flake")
	}
	if !target.Ready() {
		t.Error("a channel target is not ready")
	}
}

// The error for an old nixos-rebuild has to name the cause. The raw failure is
// an argparse complaint that reads as a bug in this tool.
func TestListGenerationsErrorNamesTheVersionFloor(t *testing.T) {
	err := listGenerationsError(errString(
		"nixos-rebuild: exit status 2: usage: nixos-rebuild ... " +
			"nixos-rebuild: error: unrecognized arguments: --json"))

	if !strings.Contains(err.Error(), "does not support") {
		t.Errorf("error does not explain the cause: %v", err)
	}
	if !strings.Contains(err.Error(), "24.11") {
		t.Errorf("error does not name a version floor: %v", err)
	}
}

func TestListGenerationsErrorNamesAMissingBinary(t *testing.T) {
	err := listGenerationsError(errString(
		`nixos-rebuild: exec: "nixos-rebuild": executable file not found in $PATH`))

	if !strings.Contains(err.Error(), "not on PATH") {
		t.Errorf("error does not explain the cause: %v", err)
	}
	// And should point at the way out, since the rest of the tool still works.
	if !strings.Contains(err.Error(), "--profile") {
		t.Errorf("error does not suggest --profile: %v", err)
	}
}

// An unrecognised failure is passed through rather than mislabelled as a
// version problem.
func TestListGenerationsErrorPassesOthersThrough(t *testing.T) {
	err := listGenerationsError(errString("something else entirely"))
	if strings.Contains(err.Error(), "does not support") {
		t.Errorf("an unrelated failure was blamed on the version: %v", err)
	}
}

type errString string

func (e errString) Error() string { return string(e) }
