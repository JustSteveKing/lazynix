package ui

import (
	"errors"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/JustSteveKing/lazynix/internal/nix"
	"github.com/JustSteveKing/lazynix/internal/theme"
)

var errCannotDeleteCurrent = errors.New(
	"that is the running generation — nix-env will not delete it, and neither will this")

var errNoFlakeToUpdate = errors.New(
	"there is no flake here to update — a channel-based system has no inputs to move")

var errGenerationCollected = errors.New(
	"that generation's closure has been garbage collected — nothing left to diff")

type diffKind int

const (
	diffAdded diffKind = iota
	diffRemoved
	diffChanged
	diffHeading
)

type diffLine struct {
	kind diffKind
	text string
}

// buildDiffLines flattens a diff into renderable rows, changed first.
//
// The ordering is the useful one rather than the alphabetical one: a version
// bump is nearly always what you are looking for after a rebuild, additions are
// the next most interesting, and removals are mostly the tail of something you
// already know you took out.
func buildDiffLines(d nix.Diff) []diffLine {
	var lines []diffLine

	section := func(title string, changes []nix.Change, kind diffKind) {
		if len(changes) == 0 {
			return
		}
		lines = append(lines, diffLine{diffHeading, title + " (" + itoa(len(changes)) + ")"})
		for _, c := range changes {
			lines = append(lines, diffLine{kind, formatChange(c)})
		}
		lines = append(lines, diffLine{diffHeading, ""})
	}

	section("changed", d.Changed, diffChanged)
	section("added", d.Added, diffAdded)
	section("removed", d.Removed, diffRemoved)

	if len(lines) == 0 {
		lines = append(lines, diffLine{diffHeading, "the two closures are identical"})
	}

	return lines
}

func formatChange(c nix.Change) string {
	name := pad(truncate(c.Name, 38), 40)

	// A large share of a system closure is generated files with no version at
	// all — etc, pam.d, every systemd unit — so "no version" is the common
	// case here rather than an edge one, and each branch has to read sensibly
	// when both sides are empty.
	var versions string
	switch {
	case c.Added():
		if c.After == "" {
			versions = "new"
		} else {
			versions = "→ " + c.After
		}
	case c.Removed():
		if c.Before == "" {
			versions = "gone"
		} else {
			versions = c.Before + " →"
		}
	case c.SizeOnly():
		// No version moved — a rebuild at the same version, or an output
		// joining the closure. Showing "1.2.3 → 1.2.3" would read as a change
		// that did not happen, so the version is stated once and the size
		// column carries the actual news.
		if c.Before == "" {
			versions = "rebuilt"
		} else {
			versions = c.Before + "  (rebuilt)"
		}
	default:
		versions = orDash(c.Before) + " → " + orDash(c.After)
	}

	return name + pad(truncate(versions, 34), 36) + signedBytes(c.SizeDelta)
}

// renderDiffLine styles one row of a diff. Shared by the diff pane and the
// update preview, which show the same thing about different pairs of closures
// and must not drift into looking different.
func renderDiffLine(s theme.Styles, line diffLine) string {
	if line.text == "" {
		return ""
	}

	style, prefix := s.Normal, "  "
	switch line.kind {
	case diffHeading:
		style, prefix = s.Subtle, ""
	case diffAdded:
		style, prefix = s.Added, "+ "
	case diffRemoved:
		style, prefix = s.Removed, "- "
	case diffChanged:
		style, prefix = s.Changed, "~ "
	}

	return style.Render(prefix + line.text)
}

// orDash renders a package with no parseable version. The splitter is a
// heuristic (see nix.SplitNameVersion) and this is what it looks like when it
// declines to guess — better than showing an empty column as if the version
// were genuinely absent.
func orDash(v string) string {
	if v == "" {
		return "·"
	}
	return v
}

func (m Model) handleDiffKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, m.keys.Up):
		if m.diffCur > 0 {
			m.diffCur--
		}
	case key.Matches(msg, m.keys.Down):
		if m.diffCur < len(m.diffLines)-1 {
			m.diffCur++
		}
	case key.Matches(msg, m.keys.Top):
		m.diffCur, m.diffOff = 0, 0
	case key.Matches(msg, m.keys.Bottom):
		m.diffCur = max(0, len(m.diffLines)-1)
	}
	return m, nil
}

func (m Model) viewDiff() string {
	if m.diff == nil {
		return m.styles.Subtle.Render(m.loading)
	}

	var b strings.Builder

	b.WriteString(m.styles.Title.Render(m.diffFrom + "  →  " + m.diffTo))
	b.WriteString("\n")
	b.WriteString(m.styles.Subtle.Render(
		itoa(len(m.diff.Changed)) + " changed · " +
			itoa(len(m.diff.Added)) + " added · " +
			itoa(len(m.diff.Removed)) + " removed · closure " +
			signedBytes(m.diff.SizeDelta())))
	b.WriteString("\n\n")

	visible := m.listHeight() - 3
	if visible < 3 {
		visible = 3
	}

	offset := m.diffOff
	if m.diffCur < offset {
		offset = m.diffCur
	}
	if m.diffCur >= offset+visible {
		offset = m.diffCur - visible + 1
	}

	end := min(offset+visible, len(m.diffLines))
	for i := offset; i < end; i++ {
		line := m.diffLines[i]

		b.WriteString(renderDiffLine(m.styles, line))
		b.WriteString("\n")
	}

	if end < len(m.diffLines) || offset > 0 {
		b.WriteString(m.styles.Subtle.Render(
			"  " + itoa(offset+1) + "–" + itoa(end) + " of " + itoa(len(m.diffLines))))
	}

	return b.String()
}
