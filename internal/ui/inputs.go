package ui

import (
	"strings"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
)

func (m Model) handleInputsKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, m.keys.Up):
		if m.cursor > 0 {
			m.cursor--
		}
	case key.Matches(msg, m.keys.Down):
		if m.cursor < len(m.inputs)-1 {
			m.cursor++
		}
	case key.Matches(msg, m.keys.Top):
		m.cursor = 0
	case key.Matches(msg, m.keys.Bottom):
		m.cursor = max(0, len(m.inputs)-1)
	case key.Matches(msg, m.keys.Inputs):
		m.pane = paneGenerations
		m.cursor = 0

	case key.Matches(msg, m.keys.UpdateOne):
		if m.cursor < len(m.inputs) {
			return m.confirmUpdate([]string{m.inputs[m.cursor].Name})
		}

	case key.Matches(msg, m.keys.UpdateAll):
		return m.confirmUpdate(nil)
	}
	return m, nil
}

// confirmUpdate opens the confirmation for a flake update.
//
// Confirmed like every other mutating action even though it needs no
// privileges, because it rewrites flake.lock — a file under version control
// that the rest of the config is pinned by. The command shown is the exact one
// that runs, and notably has no sudo in front of it: see nix.UpdateArgs.
func (m Model) confirmUpdate(inputs []string) (tea.Model, tea.Cmd) {
	if !m.target.Flake {
		m.err = errNoFlakeToUpdate
		return m, nil
	}

	a := updateAction(m.target.Dir, inputs)
	m.pending = &a
	return m, nil
}

// viewInputs lists flake inputs, oldest lock first.
//
// The age column is time since the revision was LOCKED, not distance behind
// upstream — those differ and only the first is answerable without a network
// round trip per input and a token to survive GitHub's rate limit. The header
// says so, because a column labelled only "age" would be read as the second.
func (m Model) viewInputs() string {
	if len(m.inputs) == 0 {
		return m.styles.Subtle.Render("no flake.lock found at " + m.flakeDir)
	}

	var b strings.Builder

	b.WriteString(m.styles.Title.Render("flake inputs"))
	b.WriteString(m.styles.Subtle.Render("  " + itoa(len(m.inputs)) + " locked · oldest first"))
	b.WriteString("\n")
	b.WriteString(m.styles.Subtle.Render("age is time since the revision was locked, not distance behind upstream"))
	b.WriteString("\n\n")

	b.WriteString(m.styles.Subtle.Render(
		pad("  input", 24) + pad("age", 8) + pad("locked", 16) + pad("rev", 10) + "source"))
	b.WriteString("\n")

	visible := m.listHeight() - 4
	if visible < 3 {
		visible = 3
	}

	offset := 0
	if m.cursor >= visible {
		offset = m.cursor - visible + 1
	}

	end := min(offset+visible, len(m.inputs))
	for i := offset; i < end; i++ {
		in := m.inputs[i]

		row := pad(truncate(in.Name, 21), 22) +
			pad(humanAge(in.Age()), 8) +
			pad(shortDate(in.LastModified), 16) +
			pad(orDash(in.ShortRev()), 10) +
			truncate(in.Source(), 32)

		style := m.styles.Normal
		if i == m.cursor {
			style = m.styles.Selected
		}
		b.WriteString("  " + style.Render(row) + "\n")
	}

	if end < len(m.inputs) || offset > 0 {
		b.WriteString(m.styles.Subtle.Render(
			"  " + itoa(offset+1) + "–" + itoa(end) + " of " + itoa(len(m.inputs))))
	}

	return b.String()
}
