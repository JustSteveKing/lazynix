package nix

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// THE RULE THIS TEST EXISTS FOR: `nix flake update` must never run as root.
//
// flake.lock belongs to whoever checked the repo out. Updating it under sudo
// leaves root owning the file, and every later unprivileged update then fails
// with a permission error that names the file but not the cause — a failure
// already experienced once in the config this was written alongside.
func TestUpdateNeverUsesSudo(t *testing.T) {
	for _, inputs := range [][]string{nil, {"nixpkgs"}, {"nixpkgs", "stylix"}} {
		argv := UpdateArgs("/home/x/cfg", inputs)

		if argv[0] == "sudo" {
			t.Fatalf("update is privileged: %v", argv)
		}
		if strings.Contains(strings.Join(argv, " "), "sudo") {
			t.Fatalf("sudo appears somewhere in the command: %v", argv)
		}
	}
}

func TestUpdateArgs(t *testing.T) {
	all := strings.Join(UpdateArgs("/home/x/cfg", nil), " ")
	if !strings.Contains(all, "nix flake update") {
		t.Errorf("not an update: %s", all)
	}
	// --flake is a flag since nix 2.34; the old positional form would read the
	// path as an input name.
	if !strings.Contains(all, "--flake /home/x/cfg") {
		t.Errorf("the directory is not passed as --flake: %s", all)
	}

	one := UpdateArgs("/home/x/cfg", []string{"nixpkgs"})
	if !strings.Contains(strings.Join(one, " "), "update nixpkgs") {
		t.Errorf("the named input is missing: %v", one)
	}
}

// The preview build must not activate anything, and must not drop a `result`
// symlink into the config repo — it may be about to be thrown away.
func TestToplevelArgsDoesNotActivateOrLink(t *testing.T) {
	argv := ToplevelArgs(Target{Dir: "/home/x/cfg", Flake: true, Host: "box"})
	joined := strings.Join(argv, " ")

	if argv[0] == "sudo" {
		t.Errorf("a preview build is privileged: %v", argv)
	}
	if !strings.Contains(joined, "--no-link") {
		t.Errorf("would leave a result symlink behind: %s", joined)
	}
	if !strings.Contains(joined, "--print-out-paths") {
		t.Errorf("would not report the path to diff: %s", joined)
	}
	if strings.Contains(joined, "switch") || strings.Contains(joined, "boot") {
		t.Errorf("a preview build looks like an activation: %s", joined)
	}
	if !strings.Contains(joined, "config.system.build.toplevel") {
		t.Errorf("not building a system: %s", joined)
	}
}

// Reverting is the whole reason previewing is safe to offer. It must put the
// exact bytes back.
func TestLockSnapshotRestore(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "flake.lock")

	original := []byte(`{"nodes":{},"version":7}`)
	if err := os.WriteFile(path, original, 0o644); err != nil {
		t.Fatal(err)
	}

	snap, err := SnapshotLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !snap.Existed {
		t.Fatal("an existing lock was recorded as absent")
	}

	// Something moved.
	if err := os.WriteFile(path, []byte(`{"nodes":{"a":1},"version":7}`), 0o644); err != nil {
		t.Fatal(err)
	}

	changed, err := snap.Changed()
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Error("Changed() did not notice the update")
	}

	if err := snap.Restore(); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(original) {
		t.Errorf("restore wrote %q, want the original %q", got, original)
	}

	// And after restoring, nothing has changed any more.
	changed, err = snap.Changed()
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Error("Changed() still reports a difference after a restore")
	}
}

// A flake that has never been evaluated has no lock. The complete undo there is
// removing the one the update wrote, not writing an empty file.
func TestLockSnapshotRestoreWhenThereWasNoLock(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "flake.lock")

	snap, err := SnapshotLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Existed {
		t.Fatal("a missing lock was recorded as existing")
	}

	if err := os.WriteFile(path, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if changed, _ := snap.Changed(); !changed {
		t.Error("Changed() did not notice a lock appearing")
	}

	if err := snap.Restore(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("the lock created by the update was left behind")
	}

	// Restoring twice must not fail on the already-absent file.
	if err := snap.Restore(); err != nil {
		t.Errorf("a second restore failed: %v", err)
	}
}

// An input that is already current updates successfully and changes nothing.
// Building to discover an empty diff wastes a minute for an answer the lock
// already gave.
func TestLockSnapshotUnchanged(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "flake.lock"), []byte("same"), 0o644); err != nil {
		t.Fatal(err)
	}

	snap, err := SnapshotLock(dir)
	if err != nil {
		t.Fatal(err)
	}

	changed, err := snap.Changed()
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Error("Changed() reported a difference where there is none")
	}
}

func TestDiffLocks(t *testing.T) {
	when := func(d int) time.Time { return time.Date(2026, 8, d, 0, 0, 0, 0, time.UTC) }

	before := []Input{
		{Name: "nixpkgs", Rev: "aaaaaaaaaaaa", LastModified: when(1)},
		{Name: "stylix", Rev: "bbbbbbbbbbbb", LastModified: when(2)},
		{Name: "gone", Rev: "cccccccccccc", LastModified: when(3)},
	}
	after := []Input{
		{Name: "nixpkgs", Rev: "dddddddddddd", LastModified: when(9)},
		{Name: "stylix", Rev: "bbbbbbbbbbbb", LastModified: when(2)},
		{Name: "brandnew", Rev: "eeeeeeeeeeee", LastModified: when(9)},
	}

	changes := DiffLocks(before, after)

	byName := map[string]InputChange{}
	for _, c := range changes {
		byName[c.Name] = c
	}

	if len(changes) != 3 {
		t.Fatalf("got %d changes, want 3: %+v", len(changes), changes)
	}

	// An input that did not move must not be reported.
	if _, ok := byName["stylix"]; ok {
		t.Error("an unmoved input was reported as changed")
	}

	if c := byName["nixpkgs"]; c.FromRev != "aaaaaaa" || c.ToRev != "ddddddd" {
		t.Errorf("nixpkgs change wrong: %+v", c)
	}
	if c := byName["gone"]; !c.IsRemoved {
		t.Errorf("a removed input was not marked removed: %+v", c)
	}
	if c := byName["brandnew"]; !c.IsNew {
		t.Errorf("a new input was not marked new: %+v", c)
	}
}
