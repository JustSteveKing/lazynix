package ui

import (
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/JustSteveKing/lazynix/internal/nix"
)

// action is something that changes the system, held pending until confirmed.
//
// THE RULE THIS TYPE EXISTS TO ENFORCE: nothing that mutates the machine runs
// without the exact command having been shown first. Not a summary of it, not a
// description — the argv, rendered as it will be executed. A TUI that quietly
// runs sudo on a keypress is not a tool anyone should trust with a rollback.
type action struct {
	title  string
	detail string

	// commands run in order, stopping at the first failure. Several are needed
	// because switching to a generation is genuinely two steps.
	commands [][]string

	// danger marks the ones that are hard to undo. Deleting generations is;
	// switching between them is not.
	danger bool

	// update marks the flake-update action, which is handled differently once
	// confirmed: it needs no privileges, so it streams into a pane rather than
	// suspending the UI and handing the terminal to sudo. The inputs it names
	// are carried here; empty means every input.
	update       bool
	updateInputs []string
}

// String renders the commands the way a shell would show them.
func (a action) String() string {
	var b strings.Builder
	for i, cmd := range a.commands {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(quoteArgv(cmd))
	}
	return b.String()
}

// quoteArgv is display-only. It quotes arguments containing spaces so the
// rendering is unambiguous; it is never parsed back, because the commands are
// executed as argv and never go near a shell.
func quoteArgv(argv []string) string {
	parts := make([]string, len(argv))
	for i, a := range argv {
		if strings.ContainsAny(a, " \t\"'") {
			parts[i] = `"` + strings.ReplaceAll(a, `"`, `\"`) + `"`
		} else {
			parts[i] = a
		}
	}
	return strings.Join(parts, " ")
}

// actionDoneMsg reports the outcome of a suspended run.
type actionDoneMsg struct {
	action action
	err    error
}

// runAction hands the terminal to the commands in turn.
//
// tea.ExecProcess is what makes sudo work at all. Bubble Tea owns the terminal
// — raw mode, alternate screen, its own render loop — and a sudo prompt written
// into that gets painted over on the next frame, leaving a UI that appears to
// have hung while a password prompt nobody can see waits forever. ExecProcess
// restores the terminal, runs the command against the real stdin and stdout,
// and resumes afterwards. The cost is that the output is not captured or
// styled, which for an activation is the right trade: seeing exactly what
// switch-to-configuration printed matters more than seeing it in the palette.
func runAction(a action) tea.Cmd {
	if len(a.commands) == 0 {
		return nil
	}

	cmd := exec.Command(a.commands[0][0], a.commands[0][1:]...)

	return tea.ExecProcess(cmd, func(err error) tea.Msg {
		if err != nil || len(a.commands) == 1 {
			return actionDoneMsg{action: a, err: err}
		}
		// More to run. Peel the first command off and continue, so a failure
		// part-way stops the rest — the second half of a generation switch must
		// not run if the first half did not.
		rest := a
		rest.commands = a.commands[1:]
		return continueActionMsg{rest}
	})
}

type continueActionMsg struct{ action action }

// ── the actions themselves ──────────────────────────────────────────────────

func rollbackAction() action {
	return action{
		title:    "Roll back one generation",
		detail:   "Activates the previous generation and repoints the profile at it.",
		commands: [][]string{nix.RollbackArgs()},
	}
}

func switchToAction(p nix.Profile, g nix.Generation) action {
	return action{
		title: "Switch to generation " + itoa(g.Number),
		detail: "Repoints the system profile and activates it. Two commands: the " +
			"first moves the profile, the second applies it.",
		commands: nix.SwitchToGenerationArgs(p, g.Number),
	}
}

func deleteAction(p nix.Profile, g nix.Generation) action {
	return action{
		title: "Delete generation " + itoa(g.Number),
		detail: "Removes it from the profile. This frees no disk space on its own — " +
			"the closure stays until a garbage collection runs.",
		commands: [][]string{nix.DeleteGenerationArgs(p, []int{g.Number})},
		danger:   true,
	}
}

// rebuildAction is `switch`, `test` or `boot` — the kinds that activate and
// therefore need root. `build` never comes through here: it runs unprivileged
// and streams into the pane, which is the whole reason it is separate.
func rebuildAction(t nix.Target, kind nix.RebuildKind) action {
	var detail string
	switch kind {
	case nix.RebuildSwitch:
		detail = "Builds the configuration and activates it now. Services restart, " +
			"the new generation becomes current, and it is added to the boot menu."
	case nix.RebuildTest:
		// The reason to offer this at all: it is the only activation that a
		// reboot undoes. Worth saying so plainly, because "test" on its own
		// reads like a dry run, which it is not — services really do restart.
		detail = "Builds the configuration and activates it now, but adds no boot " +
			"entry — so rebooting returns to the current generation. Services still " +
			"restart. This is the one to use when the change could break the session."
	case nix.RebuildBoot:
		detail = "Builds the configuration and makes it the default at next boot, " +
			"without activating anything now. Nothing about the running system changes."
	default:
		detail = "Builds and applies the configuration."
	}

	return action{
		title:    "nixos-rebuild " + string(kind) + "  (" + t.Describe() + ")",
		detail:   detail,
		commands: [][]string{nix.RebuildArgs(t, kind)},
	}
}

// updateAction moves one or more flake inputs, then previews the result.
//
// Note the absence of sudo in the command it shows. flake.lock belongs to
// whoever checked the repo out, and updating it as root leaves root owning the
// file — after which every later unprivileged update fails with a permission
// error that names the file but not the cause.
func updateAction(dir string, inputs []string) action {
	what := "every input"
	if len(inputs) > 0 {
		what = strings.Join(inputs, ", ")
	}

	return action{
		title: "Update " + what,
		detail: "Moves the lock, builds the result WITHOUT activating it, and shows " +
			"what it would change on the running system. Nothing is switched to, " +
			"and the lock can be put back afterwards.",
		commands:     [][]string{nix.UpdateArgs(dir, inputs)},
		update:       true,
		updateInputs: inputs,
	}
}

func collectGarbageAction() action {
	return action{
		title: "Collect garbage older than 7 days",
		detail: "Deletes generations older than 7 days AND the store paths only they " +
			"referenced. This is the one that actually reclaims space, and it is " +
			"not reversible.",
		commands: [][]string{nix.CollectGarbageArgs("7d")},
		danger:   true,
	}
}

// ── the confirmation ────────────────────────────────────────────────────────

func (m Model) viewConfirm() string {
	a := *m.pending

	title := m.styles.Title.Render(a.title)
	if a.danger {
		title = m.styles.Error.Render(a.title)
	}

	rows := []string{
		"",
		title,
		m.styles.Subtle.Render(wrap(a.detail, min(m.contentWidth()-2, 76))),
		"",
	}

	for _, line := range strings.Split(a.String(), "\n") {
		rows = append(rows, m.styles.Changed.Render("  $ "+line))
	}

	// What happens next differs, and saying the wrong one is worse than saying
	// nothing: an update neither hands the terminal over nor uses sudo, and
	// telling someone it does is a claim they cannot check until it is too
	// late to matter.
	note := "  the terminal is handed over while it runs, so sudo can prompt"
	if a.update {
		note = "  runs unprivileged and streams here; nothing is activated, and the lock can be reverted"
	}

	rows = append(rows,
		"",
		m.styles.Normal.Render("  run this?  ")+
			m.styles.Good.Render("y")+m.styles.Subtle.Render(" yes   ")+
			m.styles.Warn.Render("n/esc")+m.styles.Subtle.Render(" no"),
		"",
		m.styles.Subtle.Render(note),
	)

	return lipgloss.JoinVertical(lipgloss.Left, rows...)
}

// wrap breaks text at word boundaries. Lip Gloss can do this via width, but
// applying a width to a style also pads every line out to it, which leaves
// trailing background colour across the pane.
func wrap(s string, width int) string {
	if width <= 0 {
		return s
	}

	var out strings.Builder
	line := 0

	for i, word := range strings.Fields(s) {
		switch {
		case i == 0:
			out.WriteString(word)
			line = len(word)
		case line+1+len(word) > width:
			out.WriteString("\n")
			out.WriteString(word)
			line = len(word)
		default:
			out.WriteString(" ")
			out.WriteString(word)
			line += 1 + len(word)
		}
	}

	return out.String()
}
