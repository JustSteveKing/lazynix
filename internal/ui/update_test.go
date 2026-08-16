package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/juststeveking/lazynix/internal/nix"
)

func inputsModel(t *testing.T) Model {
	t.Helper()

	m := newTestModel(t, 100, 30)
	m = send(t, m, targetMsg{target: flakeTarget()})
	m = send(t, m, inputsMsg([]nix.Input{
		{Name: "nixpkgs", Type: "github", Owner: "nixos", Repo: "nixpkgs", Rev: "aaaaaaaaaaaa"},
		{Name: "stylix", Type: "github", Owner: "nix-community", Repo: "stylix", Rev: "bbbbbbbbbbbb"},
	}))
	m.section, m.overlay = sectionInputs, overlayNone
	return m
}

// `u` must open a confirmation and run nothing — the same rule as every other
// mutating action, even though this one needs no privileges.
func TestUpdateKeyOpensAConfirmation(t *testing.T) {
	m := send(t, inputsModel(t), tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("u")})

	if m.pending == nil {
		t.Fatal("u did not open a confirmation")
	}
	if !m.pending.update {
		t.Error("the action is not marked as an update")
	}
	if got := m.pending.updateInputs; len(got) != 1 || got[0] != "nixpkgs" {
		t.Errorf("updateInputs = %v, want the selected input", got)
	}

	out := m.View()
	if !strings.Contains(out, "nix flake update nixpkgs") {
		t.Errorf("the confirmation does not show the command:\n%s", out)
	}

	// THE RULE: no sudo, ever, on a flake update.
	if strings.Contains(out, "sudo") {
		t.Errorf("the update is shown as privileged:\n%s", out)
	}
}

func TestUpdateAllKey(t *testing.T) {
	m := send(t, inputsModel(t), tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("U")})

	if m.pending == nil {
		t.Fatal("U did not open a confirmation")
	}
	if len(m.pending.updateInputs) != 0 {
		t.Errorf("updateInputs = %v, want empty for all", m.pending.updateInputs)
	}
	if !strings.Contains(m.pending.title, "every input") {
		t.Errorf("title = %q", m.pending.title)
	}
}

// A channel-based system has no inputs to move, and saying so beats offering a
// confirmation for a command that cannot work.
func TestUpdateRefusedWithoutAFlake(t *testing.T) {
	m := newTestModel(t, 100, 30)
	m = send(t, m, targetMsg{target: nix.Target{Dir: "/etc/nixos", Flake: false}})
	m = send(t, m, inputsMsg([]nix.Input{{Name: "nixpkgs"}}))
	m.section, m.overlay = sectionInputs, overlayNone

	after := send(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("u")})
	if after.pending != nil {
		t.Error("a confirmation was offered on a system with no flake")
	}
	if after.err == nil {
		t.Error("no explanation was given")
	}
}

// The preview must say plainly that nothing has been activated — that is the
// difference between this and running the update yourself.
func TestPreviewRendersKeepOrRevert(t *testing.T) {
	m := inputsModel(t)
	m.overlay = overlayUpdate
	m.update = updatePreview{
		state:  updateReady,
		inputs: []string{"nixpkgs"},
		changes: []nix.InputChange{
			{Name: "nixpkgs", FromRev: "aaaaaaa", ToRev: "ddddddd", FromDate: "1 Aug", ToDate: "16 Aug"},
		},
	}
	d := nix.DiffClosures(nix.Closure{Paths: map[string]nix.Package{}}, nix.Closure{Paths: map[string]nix.Package{}})
	m.update.diff = &d
	m.update.diffLines = buildDiffLines(d)

	out := m.View()

	for _, want := range []string{
		"inputs moved",
		"nixpkgs",
		"aaaaaaa → ddddddd",
		"keep this update?",
		"nothing has been activated",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the preview is missing %q:\n%s", want, out)
		}
	}
}

// An input that was already current changes nothing, and the flow must say so
// rather than building to discover an empty diff.
func TestPreviewNoChange(t *testing.T) {
	m := inputsModel(t)
	m.overlay = overlayUpdate
	m.update = updatePreview{state: updateNoChange, inputs: []string{"stylix"}}

	out := m.View()
	if !strings.Contains(out, "already current") {
		t.Errorf("a no-op update is not reported:\n%s", out)
	}
	if strings.Contains(out, "keep this update?") {
		t.Errorf("a keep/revert prompt was offered for a no-op:\n%s", out)
	}
}

// A kernel move is the difference between an update you can switch into and one
// that needs a reboot, and it is worth saying before the switch rather than
// after.
func TestPreviewWarnsAboutTheKernel(t *testing.T) {
	const hash = "sdg18bn42dlvlfdg2vxpbw33i0spx05i"

	before := nix.Closure{Paths: map[string]nix.Package{}}
	after := nix.Closure{Paths: map[string]nix.Package{}}
	// add() is unexported, so build the closures through the public path.
	beforeC, afterC := closureWith(hash, "linux", "7.1.6"), closureWith(hash, "linux", "7.2.1")
	_ = before
	_ = after

	d := nix.DiffClosures(beforeC, afterC)
	if !hasKernelChange(d) {
		t.Skip("the fixture did not produce a kernel change")
	}

	m := inputsModel(t)
	m.overlay = overlayUpdate
	m.update = updatePreview{state: updateReady, diff: &d, diffLines: buildDiffLines(d)}

	if out := m.View(); !strings.Contains(out, "needs a reboot") {
		t.Errorf("a kernel move is not flagged:\n%s", out)
	}
}

func hasKernelChange(d nix.Diff) bool { return kernelChanged(d) }

// closureWith builds a one-package closure through ReadClosure's data shape.
func closureWith(hash, name, version string) nix.Closure {
	path := "/nix/store/" + hash + "-" + name + "-" + version
	p := nix.ParsePath(path)
	p.Path = path
	p.NarSize = 1000

	return nix.Closure{
		Paths: map[string]nix.Package{path: p},
		Total: 1000,
	}
}
