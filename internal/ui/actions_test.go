package ui

import (
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/JustSteveKing/lazynix/internal/nix"
)

// The invariant the whole confirmation exists for: pressing an action key must
// open a confirmation and run NOTHING. If this ever regresses, a keypress
// activates a different system generation.
func TestActionKeysOnlyOpenAConfirmation(t *testing.T) {
	requireNixOS(t)

	base := loadReal(t, newTestModel(t, 100, 30))

	for _, tc := range []struct {
		key  string
		want string
	}{
		{"r", "Roll back"},
		{"X", "Collect garbage"},
	} {
		m := send(t, base, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(tc.key)})
		if m.pending == nil {
			t.Fatalf("%q did not open a confirmation", tc.key)
		}
		if !strings.Contains(m.pending.title, tc.want) {
			t.Errorf("%q opened %q, want something containing %q", tc.key, m.pending.title, tc.want)
		}

		// The command must be visible before anything can be confirmed.
		out := m.View()
		if !strings.Contains(out, "$ sudo") {
			t.Errorf("%q confirmation does not show the command:\n%s", tc.key, out)
		}
		if !strings.Contains(out, "run this?") {
			t.Errorf("%q confirmation does not ask:\n%s", tc.key, out)
		}
	}
}

// While a confirmation is open it must own the keyboard. A stray 'q' landing on
// quit, or 'i' switching pane behind the dialog, means the next keypress goes
// somewhere other than where the screen says.
func TestConfirmationCapturesTheKeyboard(t *testing.T) {
	requireNixOS(t)

	m := send(t, loadReal(t, newTestModel(t, 100, 30)),
		tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
	if m.pending == nil {
		t.Fatal("no confirmation to test")
	}

	for _, k := range []string{"i", "d", "j", "q"} {
		next := send(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)})
		if next.pending == nil {
			t.Errorf("%q dismissed the confirmation", k)
		}
		if next.section != m.section {
			t.Errorf("%q changed pane from behind the confirmation", k)
		}
	}

	// n cancels without running.
	cancelled := send(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("n")})
	if cancelled.pending != nil {
		t.Error("n did not cancel")
	}
}

// Enter must NOT confirm. It is the key most likely to be hit by reflex, and
// the actions behind this dialog activate or delete system generations.
func TestEnterDoesNotConfirm(t *testing.T) {
	requireNixOS(t)

	m := send(t, loadReal(t, newTestModel(t, 100, 30)),
		tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
	if m.pending == nil {
		t.Fatal("no confirmation to test")
	}

	after := send(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if after.pending == nil {
		t.Fatal("enter confirmed the action — it must not")
	}
}

// Deleting the generation you are running cannot work, and saying so beats
// showing a confirmation for a command destined to fail.
func TestDeleteRefusesTheCurrentGeneration(t *testing.T) {
	requireNixOS(t)

	m := loadReal(t, newTestModel(t, 100, 30))

	// The list is newest-first and the current generation is the newest here,
	// so the cursor already sits on it.
	if len(m.gens) == 0 || !m.gens[0].Current {
		t.Skip("the newest generation is not the current one on this machine")
	}

	after := send(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	if after.pending != nil {
		t.Error("a confirmation was offered for deleting the running generation")
	}
	if after.err == nil {
		t.Error("no explanation was given")
	}
}

// Switching generations is genuinely two commands, and the second must not run
// if the first fails — a profile that moved without being activated leaves the
// machine's profile and running state disagreeing.
func TestSwitchToGenerationIsTwoCommands(t *testing.T) {
	cmds := nix.SwitchToGenerationArgs(nix.SystemProfile(), 42)
	if len(cmds) != 2 {
		t.Fatalf("expected 2 commands, got %d: %v", len(cmds), cmds)
	}
	if !strings.Contains(strings.Join(cmds[0], " "), "--switch-generation 42") {
		t.Errorf("first command does not move the profile: %v", cmds[0])
	}
	if !strings.Contains(strings.Join(cmds[1], " "), "switch-to-configuration") {
		t.Errorf("second command does not activate: %v", cmds[1])
	}
	for i, c := range cmds {
		if c[0] != "sudo" {
			t.Errorf("command %d is not privileged: %v", i, c)
		}
	}
}

// The build command must never acquire sudo, and the activating ones must
// always have it.
// A flake target for the argv tests. Constructed rather than discovered — the
// point is what RebuildArgs does with it, not whether this machine has one.
func flakeTarget() nix.Target {
	return nix.Target{Dir: "/home/steve/nixconfig", Flake: true, Host: "framework"}
}

func TestRebuildArgsPrivilege(t *testing.T) {
	build := nix.RebuildArgs(flakeTarget(), nix.RebuildBuild)
	if build[0] == "sudo" {
		t.Errorf("build should not need root: %v", build)
	}
	if !strings.Contains(strings.Join(build, " "), "--flake /home/steve/nixconfig#framework") {
		t.Errorf("build does not name the flake: %v", build)
	}
	// internal-json, not raw: the counters and the structured error positions
	// both come out of the protocol, and neither exists in the human format.
	if !strings.Contains(strings.Join(build, " "), "--log-format internal-json") {
		t.Errorf("build does not request the JSON protocol: %v", build)
	}

	for _, kind := range []nix.RebuildKind{nix.RebuildSwitch, nix.RebuildBoot, nix.RebuildTest} {
		argv := nix.RebuildArgs(flakeTarget(), kind)
		if argv[0] != "sudo" {
			t.Errorf("%s should need root: %v", kind, argv)
		}
		if !kind.NeedsRoot() {
			t.Errorf("%s.NeedsRoot() is false", kind)
		}

		// These run in a terminal handed to the user so sudo can prompt, and
		// nothing parses their output. Asking for internal-json there would
		// fill that terminal with raw JSON for a human to read.
		if strings.Contains(strings.Join(argv, " "), "internal-json") {
			t.Errorf("%s asks for machine-readable logs it will show to a human: %v", kind, argv)
		}
	}
	if nix.RebuildBuild.NeedsRoot() {
		t.Error("build claims to need root")
	}
}

// Every activation key in the rebuild pane must reach a confirmation for the
// kind it advertises.
//
// This exists because `test` was declared in internal/nix, covered by the argv
// test above, listed in nobody's keymap and reachable by no keypress — a whole
// rebuild mode that was tested and unusable. An argv test cannot catch that;
// only pressing the key can.
func TestEveryRebuildKeyReachesItsKind(t *testing.T) {
	base := newTestModel(t, 100, 30)
	base = send(t, base, targetMsg{target: flakeTarget()})
	base.section = sectionRebuild

	for _, tc := range []struct {
		key  string
		kind nix.RebuildKind
	}{
		{"S", nix.RebuildSwitch},
		{"T", nix.RebuildTest},
		{"o", nix.RebuildBoot},
	} {
		m := send(t, base, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(tc.key)})
		if m.pending == nil {
			t.Fatalf("%q opened no confirmation", tc.key)
		}
		if !strings.Contains(m.pending.title, "nixos-rebuild "+string(tc.kind)) {
			t.Errorf("%q opened %q, want nixos-rebuild %s", tc.key, m.pending.title, tc.kind)
		}
		// Each one says something different about what it does to the running
		// system, which is the only reason to offer three of them.
		if m.pending.detail == "" {
			t.Errorf("%q has no explanation", tc.key)
		}
	}

	// And the pane's own footer must name them, or they are undiscoverable.
	help := base.keys.shortHelpFor(sectionRebuild, overlayNone)
	var keys []string
	for _, b := range help {
		keys = append(keys, b.Help().Key)
	}
	for _, want := range []string{"b", "S", "T", "o"} {
		if !slices.Contains(keys, want) {
			t.Errorf("the rebuild footer does not offer %q: %v", want, keys)
		}
	}
}

func TestActionRendersItsCommands(t *testing.T) {
	a := switchToAction(nix.SystemProfile(), nix.Generation{Number: 42})

	got := a.String()
	if strings.Count(got, "\n") != 1 {
		t.Errorf("expected two command lines, got:\n%s", got)
	}
	if !strings.Contains(got, "sudo nix-env") || !strings.Contains(got, "switch-to-configuration") {
		t.Errorf("commands not rendered:\n%s", got)
	}
}
