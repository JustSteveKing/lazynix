package nix

import (
	"path/filepath"
)

// BootState answers the question a machine that switches often actually has:
// not "is the running system the newest one" — it almost never is — but "does
// the difference between them require a reboot".
//
// Those are different questions and conflating them is why "you have unapplied
// changes, please reboot" prompts get ignored. `nixos-rebuild switch` activates
// nearly everything in place: systemd units restart, packages on PATH change,
// the desktop reloads. What it cannot replace under a running kernel is the
// kernel and the initrd. So a differing system closure means almost nothing,
// and a differing kernel means everything.
type BootState struct {
	Booted  string // /run/booted-system
	Current string // /run/current-system

	BootedKernel  string
	CurrentKernel string
	BootedInitrd  string
	CurrentInitrd string

	// SystemChanged is true whenever a switch has happened since boot. On its
	// own it is not a reason to reboot.
	SystemChanged bool

	KernelChanged bool
	InitrdChanged bool
}

// RebootRequired reports whether anything has changed that activation cannot
// apply to the running system.
func (b BootState) RebootRequired() bool { return b.KernelChanged || b.InitrdChanged }

// Summary is a one-line answer for the header.
func (b BootState) Summary() string {
	switch {
	case b.KernelChanged && b.InitrdChanged:
		return "reboot required — kernel and initrd both changed since boot"
	case b.KernelChanged:
		return "reboot required — kernel changed since boot"
	case b.InitrdChanged:
		return "reboot required — initrd changed since boot"
	case b.SystemChanged:
		return "no reboot needed — system changed since boot, but kernel and initrd have not"
	default:
		return "running the booted configuration"
	}
}

// ReadBootState compares the booted and current systems.
//
// The kernel and initrd are read as symlinks inside each system closure
// (<system>/kernel, <system>/initrd), which are world-readable, so none of this
// needs privileges. Missing links are treated as "unchanged" rather than as an
// error: a system closure without them is unusual but not a reason to refuse to
// render, and claiming a reboot is required on the strength of a failed readlink
// would be the worse failure.
func ReadBootState() (BootState, error) {
	var s BootState

	booted, err := BootedSystem()
	if err != nil {
		return s, err
	}
	current, err := CurrentSystem()
	if err != nil {
		return s, err
	}

	s.Booted = booted
	s.Current = current
	s.SystemChanged = booted != current

	s.BootedKernel = resolveIn(booted, "kernel")
	s.CurrentKernel = resolveIn(current, "kernel")
	s.BootedInitrd = resolveIn(booted, "initrd")
	s.CurrentInitrd = resolveIn(current, "initrd")

	s.KernelChanged = bothKnownAndDiffer(s.BootedKernel, s.CurrentKernel)
	s.InitrdChanged = bothKnownAndDiffer(s.BootedInitrd, s.CurrentInitrd)

	return s, nil
}

// resolveIn returns the fully resolved target of <system>/<name>, or "" if it
// cannot be read.
func resolveIn(system, name string) string {
	p, err := filepath.EvalSymlinks(filepath.Join(system, name))
	if err != nil {
		return ""
	}
	return p
}

// bothKnownAndDiffer is the conservative comparison: if either side could not
// be resolved we do not know that anything changed, so we do not claim it did.
func bothKnownAndDiffer(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return a != b
}
