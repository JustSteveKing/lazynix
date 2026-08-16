package ui

import (
	"strings"
	"testing"

	"github.com/juststeveking/lazynix/internal/nix"
)

// framed builds a model with enough in it that every section has something to
// draw, without needing a real system.
func framed(t *testing.T, w, h int) Model {
	t.Helper()

	m := newTestModel(t, w, h)
	m = send(t, m, targetMsg{target: flakeTarget()})
	m = send(t, m, generationsMsg([]nix.Generation{
		{Number: 85, Current: true, NixOS: "26.11", Kernel: "7.1.6", Rev: "fc4c05665cee"},
		{Number: 84, NixOS: "26.11", Kernel: "7.1.6", Rev: "Unknown"},
	}))
	m = send(t, m, inputsMsg([]nix.Input{
		{Name: "nixpkgs", Type: "github", Owner: "nixos", Repo: "nixpkgs", Rev: "aaaaaaaaaaaa"},
	}))
	m = send(t, m, rootsMsg([]nix.Root{
		{Kind: nix.RootBuildResult, Path: "/home/steve/some/very/long/path/that/keeps/going/result", Target: "/nix/store/x"},
		{Kind: nix.RootProcess, Target: "/nix/store/y"},
	}))
	return m
}

// NOTHING MAY OVERFLOW THE TERMINAL WIDTH. A row wider than the terminal wraps,
// and a wrapped row destroys the column alignment of everything below it —
// which is exactly what the store paths did when the views were still using
// the full terminal width inside a framed layout.
func TestFrameNeverOverflows(t *testing.T) {
	for _, size := range []struct{ w, h int }{
		{200, 40}, {110, 24}, {100, 30}, {90, 20},
		{84, 16}, // exactly at the sidebar threshold
		{83, 16}, // one under it — the sidebar should be gone
		{60, 12}, {40, 10},
	} {
		m := framed(t, size.w, size.h)

		for _, s := range []section{sectionGenerations, sectionInputs, sectionStore, sectionRebuild} {
			m.section = s

			for i, line := range strings.Split(m.View(), "\n") {
				if got := lipglossWidth(line); got > size.w {
					t.Errorf("%dx%d %v: line %d is %d columns, over %d:\n%s",
						size.w, size.h, s, i, got, size.w, line)
				}
			}
		}
	}
}

// The sidebar is what makes this a control panel rather than a set of screens,
// so it must be there whenever there is room — and gone when there is not,
// rather than squeezing the detail into something unreadable.
func TestSidebarAppearsAndDisappears(t *testing.T) {
	wide := framed(t, 120, 24).View()
	for _, s := range []string{"Generations", "Inputs", "Store", "Rebuild"} {
		if !strings.Contains(wide, s) {
			t.Errorf("the wide layout is missing the %q section", s)
		}
	}
	if !strings.Contains(wide, "│") {
		t.Error("the wide layout has no divider")
	}

	narrow := framed(t, 70, 20)
	if narrow.wide() {
		t.Fatal("70 columns is treated as wide")
	}
	if strings.Contains(narrow.View(), "│") {
		t.Error("the narrow layout still draws a divider")
	}
}

// The sidebar's numbers are the point: seeing the state of every section
// without opening any of them.
func TestSidebarShowsLiveStatus(t *testing.T) {
	m := framed(t, 120, 24)

	out := m.View()
	if !strings.Contains(out, "Generations 2") && !strings.Contains(out, "Generations  2") {
		t.Errorf("the generation count is not in the sidebar:\n%s", out)
	}

	// Once scanned, the store shows reclaimable space rather than a root count,
	// because that is the number worth seeing at a glance.
	m = send(t, m, reclaimableMsg{value: nix.Reclaimable{Paths: 1532, Bytes: 4497875304}})
	if got := m.sectionStatus(sectionStore); got != "4.1G" {
		t.Errorf("store status = %q, want 4.1G", got)
	}

	// A section with nothing to say says nothing, rather than a zero that looks
	// like an answer.
	empty := newTestModel(t, 120, 24)
	if got := empty.sectionStatus(sectionGenerations); got != "" {
		t.Errorf("an unloaded section reports %q", got)
	}
}

// Tab must cycle every section and come back round, and it must clear whatever
// overlay was open — a diff belonging to a generation makes no sense once you
// have moved to the store.
func TestTabCyclesSections(t *testing.T) {
	m := framed(t, 120, 24)
	m.overlay = overlayDiff

	seen := map[section]bool{}
	for range int(sectionCount) {
		next, _ := m.gotoSection((m.section + 1) % sectionCount)
		m = next.(Model)
		seen[m.section] = true

		if m.overlay != overlayNone {
			t.Error("moving section left an overlay open")
		}
		if m.cursor != 0 {
			t.Error("moving section left the cursor where it was")
		}
	}

	if len(seen) != int(sectionCount) {
		t.Errorf("tab visited %d of %d sections", len(seen), sectionCount)
	}
}

func TestShortBytes(t *testing.T) {
	cases := map[int64]string{
		0:          "0B",
		512:        "512B",
		4497875304: "4.1G",
		1073741824: "1.0G",
		52428800:   "50M",
	}
	for in, want := range cases {
		if got := shortBytes(in); got != want {
			t.Errorf("shortBytes(%d) = %q, want %q", in, got, want)
		}
	}
}
