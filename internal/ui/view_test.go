package ui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/juststeveking/lazynix/internal/nix"
)

// Rendering tests drive the model through Update the way Bubble Tea would and
// assert on the string View produces. That is cheaper and far more reliable
// than driving a pty, and it catches the failures that actually happen here —
// a column that overflows, a marker that never renders, a pane that paints
// nothing because its data arrived in an order the view did not expect.
//
// Run with -v to eyeball the real output:
//
//	go test ./internal/ui/ -run TestRender -v

// configDir is the flake the tests point at.
//
// Overridable so the suite is not tied to one person's machine: $LAZYNIX_TEST_FLAKE
// names a flake to use, and tests that genuinely need one skip when there is
// none rather than failing. The default is the config this was written
// alongside, which keeps the local loop a plain `go test`.
func configDir(t *testing.T) string {
	t.Helper()
	if dir := os.Getenv("LAZYNIX_TEST_FLAKE"); dir != "" {
		return dir
	}
	return "/home/steve/nixconfig"
}

// requireFlake skips when the configured flake is not present, which is the
// case on any machine other than the one this was written on unless
// $LAZYNIX_TEST_FLAKE is set.
func requireFlake(t *testing.T) string {
	t.Helper()
	dir := configDir(t)
	if _, err := os.Stat(filepath.Join(dir, "flake.nix")); err != nil {
		t.Skipf("no flake at %s (set $LAZYNIX_TEST_FLAKE)", dir)
	}
	return dir
}

func newTestModel(t *testing.T, width, height int) Model {
	t.Helper()

	m := New(configDir(t), nix.SystemProfile())
	next, _ := m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	return next.(Model)
}

func send(t *testing.T, m Model, msg tea.Msg) Model {
	t.Helper()
	next, _ := m.Update(msg)
	return next.(Model)
}

// requireNixOS skips when there is no system to inspect. It checks for the
// BINARY as well as the profile — see the copy in internal/nix/system_test.go
// for why: inside nix's own build sandbox, buildGoModule runs this suite with
// no nixos-rebuild on PATH, and a guard that only looked at the profile made
// the package unbuildable.
func requireNixOS(t *testing.T) {
	t.Helper()
	if _, err := os.Stat("/run/current-system"); err != nil {
		t.Skip("not a running NixOS system")
	}
	if _, err := exec.LookPath("nixos-rebuild"); err != nil {
		t.Skip("nixos-rebuild is not on PATH (build sandbox?)")
	}
}

func loadReal(t *testing.T, m Model) Model {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	gens, err := nix.Generations(ctx, nix.SystemProfile())
	if err != nil {
		t.Fatalf("Generations: %v", err)
	}
	boot, err := nix.ReadBootState()
	if err != nil {
		t.Fatalf("ReadBootState: %v", err)
	}
	inputs, _ := nix.ReadLock(configDir(t))

	m = send(t, m, generationsMsg(gens))
	m = send(t, m, bootMsg(boot))
	m = send(t, m, inputsMsg(inputs))
	return m
}

// A model that has been sized but has no data yet must still render something.
// Painting nothing at startup looks identical to a crash.
func TestRenderBeforeDataArrives(t *testing.T) {
	m := newTestModel(t, 100, 30)
	out := m.View()

	if strings.TrimSpace(out) == "" {
		t.Fatal("View is empty before data arrives")
	}
	if !strings.Contains(out, "lazynix") {
		t.Error("the header is missing")
	}
}

// Before the first WindowSizeMsg the width is zero, and painting then would
// render every column at zero width.
func TestRenderBeforeResizeIsEmpty(t *testing.T) {
	if got := New("/tmp", nix.SystemProfile()).View(); got != "" {
		t.Errorf("expected no output before the first resize, got %q", got)
	}
}

func TestRenderGenerations(t *testing.T) {
	requireNixOS(t)

	m := loadReal(t, newTestModel(t, 100, 30))
	out := m.View()

	if len(m.gens) == 0 {
		t.Fatal("no generations loaded")
	}
	for _, want := range []string{"lazynix", "gen", "kernel", "commit", "size"} {
		if !strings.Contains(out, want) {
			t.Errorf("output is missing %q", want)
		}
	}

	// The boot status line is the reason the header exists; it must say one
	// thing or the other, never nothing.
	if !strings.Contains(out, "reboot") && !strings.Contains(out, "booted configuration") {
		t.Error("no boot status in the header")
	}

	// The current generation is always the newest, so it must be on the first
	// page regardless of scroll.
	if !strings.Contains(out, itoa(m.gens[0].Number)) {
		t.Error("the newest generation is not rendered")
	}

	// Nothing may overflow the terminal width — a row that wraps destroys the
	// column alignment for everything below it.
	for i, line := range strings.Split(out, "\n") {
		if w := lipglossWidth(line); w > 100 {
			t.Errorf("line %d is %d cells wide, over the 100 available:\n%s", i, w, line)
		}
	}

	t.Logf("\n%s", out)
}

// A short terminal must still produce a usable list rather than a negative
// height or a panic.
func TestRenderTinyTerminal(t *testing.T) {
	requireNixOS(t)

	m := loadReal(t, newTestModel(t, 60, 8))
	out := m.View()

	if strings.TrimSpace(out) == "" {
		t.Fatal("nothing rendered at 60x8")
	}
	if m.listHeight() < 3 {
		t.Errorf("listHeight collapsed to %d", m.listHeight())
	}
}

func TestRenderInputs(t *testing.T) {
	// Two guards, for two different dependencies: loadReal shells out to
	// nixos-rebuild for the generation list, and the pane under test needs a
	// flake to read a lock from.
	requireNixOS(t)
	requireFlake(t)

	m := loadReal(t, newTestModel(t, 100, 30))
	if len(m.inputs) == 0 {
		t.Skip("no flake.lock to render")
	}

	m.section, m.overlay = sectionInputs, overlayNone
	out := m.View()

	if !strings.Contains(out, "flake inputs") {
		t.Error("the inputs pane did not render its title")
	}
	// The age column means time since locking, and saying so is the difference
	// between a useful column and a misleading one.
	if !strings.Contains(out, "not distance behind upstream") {
		t.Error("the age caveat is missing from the inputs pane")
	}

	t.Logf("\n%s", out)
}

func TestRenderDiff(t *testing.T) {
	requireNixOS(t)

	m := loadReal(t, newTestModel(t, 100, 30))

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	booted, _ := nix.BootedSystem()
	current, _ := nix.CurrentSystem()
	before, err := nix.ReadClosure(ctx, booted)
	if err != nil {
		t.Fatalf("ReadClosure: %v", err)
	}
	after, err := nix.ReadClosure(ctx, current)
	if err != nil {
		t.Fatalf("ReadClosure: %v", err)
	}

	m = send(t, m, diffMsg{
		diff: nix.DiffClosures(before, after),
		from: "booted",
		to:   "current",
	})

	if m.overlay != overlayDiff {
		t.Fatal("a diff message did not switch to the diff pane")
	}

	out := m.View()
	if !strings.Contains(out, "booted") || !strings.Contains(out, "current") {
		t.Error("the diff header does not name both ends")
	}

	// The bug this pane shipped with: a versionless store path rendering as
	// "· → ·" because added/removed were inferred from empty strings.
	if strings.Contains(out, "· → ·") {
		t.Error("a versionless change rendered as an empty version transition")
	}

	t.Logf("\n%s", out)
}

// lipglossWidth counts display cells, ignoring ANSI escapes. The styles emit
// colour codes, so len() would massively overcount and the width assertion
// would never fire.
func lipglossWidth(s string) int {
	width, inEscape := 0, false
	for _, r := range s {
		switch {
		case r == 0x1b:
			inEscape = true
		case inEscape:
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
				inEscape = false
			}
		default:
			width++
		}
	}
	return width
}
