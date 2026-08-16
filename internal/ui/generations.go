package ui

import (
	"strings"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/juststeveking/lazynix/internal/nix"
)

// viewHeader is the part that answers the question a machine like this actually
// has: not "am I on the newest generation" — after a day of rebuilding you never
// are — but "does the difference matter".
//
// See internal/nix/boot.go for why that comes down to the kernel and initrd
// rather than to the system closure.
func (m Model) viewHeader() string {
	title := m.styles.Title.Render("lazynix")

	scheme := m.styles.Palette.Scheme
	if scheme == "" {
		scheme = "unthemed"
	}

	line := title + m.styles.Subtle.Render(
		"  "+m.profile.Name()+"  ·  "+itoa(len(m.gens))+" generations  ·  "+scheme)

	var status string
	switch {
	// Only a system profile has a booted configuration to compare against, so
	// for any other the question is not asked rather than answered with
	// "unknown" — which would imply it could have been known.
	case !m.profile.System:
		status = m.styles.Subtle.Render(m.profile.Path)
	case m.boot.Current == "":
		status = m.styles.Subtle.Render("boot state unknown")
	case m.boot.RebootRequired():
		status = m.styles.Warn.Render("⚠ " + m.boot.Summary())
	default:
		status = m.styles.Good.Render("✓ " + m.boot.Summary())
	}

	rows := []string{line, status}

	// The generation the machine booted from can be garbage collected while
	// still being the thing that is running — `nix-collect-garbage
	// --delete-older-than` keeps /run/booted-system alive as a GC root but
	// removes the profile entry. The result is a configuration you are using
	// and cannot return to, and nothing anywhere says so. Worth a line,
	// because it is the difference between having a rollback target and not.
	if m.boot.SystemChanged && len(m.gens) > 0 && !m.anyBooted() {
		rows = append(rows, m.styles.Subtle.Render(
			"  the booted generation has been collected — there is no rollback target for it"))
	}

	return lipgloss.JoinVertical(lipgloss.Left, append(rows, "")...)
}

func (m Model) anyBooted() bool {
	for _, g := range m.gens {
		if g.Booted {
			return true
		}
	}
	return false
}

func (m Model) handleGenerationsKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, m.keys.Up):
		if m.cursor > 0 {
			m.cursor--
		}
		return m, m.sizeForCursor()

	case key.Matches(msg, m.keys.Down):
		if m.cursor < len(m.gens)-1 {
			m.cursor++
		}
		return m, m.sizeForCursor()

	case key.Matches(msg, m.keys.Top):
		m.cursor, m.offset = 0, 0
		return m, m.sizeForCursor()

	case key.Matches(msg, m.keys.Bottom):
		m.cursor = max(0, len(m.gens)-1)
		return m, m.sizeForCursor()

	case key.Matches(msg, m.keys.Mark):
		if g, ok := m.selected(); ok {
			if m.marked == g.Number {
				m.marked = 0 // pressing space again unmarks
			} else {
				m.marked = g.Number
			}
		}
		return m, nil

	case key.Matches(msg, m.keys.Diff):
		return m.startDiff(false)

	case key.Matches(msg, m.keys.DiffCurrent):
		return m.startDiff(true)

	case key.Matches(msg, m.keys.SwitchTo):
		g, ok := m.selected()
		if !ok || g.Current {
			return m, nil // switching to the one already active does nothing
		}
		if g.StorePath == "" {
			m.err = errGenerationCollected
			return m, nil
		}
		a := switchToAction(m.profile, g)
		m.pending = &a
		return m, nil

	case key.Matches(msg, m.keys.Delete):
		g, ok := m.selected()
		if !ok {
			return m, nil
		}
		// nix-env refuses to delete the current generation, but catching it
		// here means saying why instead of showing a confirmation for a command
		// that was always going to fail.
		if g.Current {
			m.err = errCannotDeleteCurrent
			return m, nil
		}
		a := deleteAction(m.profile, g)
		m.pending = &a
		return m, nil
	}

	return m, nil
}

// startDiff compares the selected generation against either the current system
// or its own predecessor.
//
// The predecessor is the default because it answers "what did that rebuild
// change", which is the question a generation list mostly gets asked. A
// generation marked with space overrides both — that is the two-arbitrary-ends
// case.
func (m Model) startDiff(againstCurrent bool) (tea.Model, tea.Cmd) {
	sel, ok := m.selected()
	if !ok {
		return m, nil
	}

	var other struct {
		found bool
		idx   int
	}

	switch {
	case m.marked != 0 && m.marked != sel.Number:
		for i, g := range m.gens {
			if g.Number == m.marked {
				other.found, other.idx = true, i
			}
		}
	case againstCurrent:
		for i, g := range m.gens {
			if g.Current {
				other.found, other.idx = true, i
			}
		}
	default:
		// The list is newest-first, so the predecessor is the next index down.
		if m.cursor+1 < len(m.gens) {
			other.found, other.idx = true, m.cursor+1
		}
	}

	if !other.found {
		return m, nil
	}

	older, newer := m.gens[other.idx], sel
	if older.Number > newer.Number {
		older, newer = newer, older
	}

	if older.StorePath == "" || newer.StorePath == "" {
		m.err = errGenerationCollected
		return m, nil
	}

	m.loading = "diffing closures…"
	return m, loadDiff(older, newer)
}

func (m Model) selected() (nix.Generation, bool) {
	if m.cursor < 0 || m.cursor >= len(m.gens) {
		return nix.Generation{}, false
	}
	return m.gens[m.cursor], true
}

// sizeForCursor measures the selected generation's closure if it has not been
// measured yet.
func (m Model) sizeForCursor() tea.Cmd {
	g, ok := m.selected()
	if !ok || g.StorePath == "" {
		return nil
	}
	if _, done := m.sizes[g.Number]; done {
		return nil
	}
	return loadSize(g.Number, g.StorePath)
}

func (m Model) viewGenerations() string {
	if m.loading != "" && len(m.gens) == 0 {
		return m.styles.Subtle.Render(m.loading)
	}
	if len(m.gens) == 0 {
		return m.styles.Subtle.Render("no generations found")
	}

	visible := m.listHeight()
	offset := m.offset
	if m.cursor < offset {
		offset = m.cursor
	}
	if m.cursor >= offset+visible {
		offset = m.cursor - visible + 1
	}

	var b strings.Builder
	b.WriteString(m.styles.Subtle.Render(
		pad("  gen", 8) + pad("when", 16) + pad("age", 8) + pad("kernel", 12) +
			pad("commit", 12) + "size"))
	b.WriteString("\n")

	end := min(offset+visible, len(m.gens))
	for i := offset; i < end; i++ {
		b.WriteString(m.renderGeneration(i, i == m.cursor))
		b.WriteString("\n")
	}

	// Name the selected generation's specialisations, which the +N in the
	// kernel column only counts.
	if g, ok := m.selected(); ok && len(g.Specialisations) > 0 {
		b.WriteString(m.styles.Subtle.Render(
			"  specialisations: " + strings.Join(g.Specialisations, ", ")))
		b.WriteString("\n")
	}

	if end < len(m.gens) || offset > 0 {
		b.WriteString(m.styles.Subtle.Render(
			"  " + itoa(offset+1) + "–" + itoa(end) + " of " + itoa(len(m.gens))))
	}

	return b.String()
}

func (m Model) renderGeneration(i int, cursor bool) string {
	g := m.gens[i]

	marker := "  "
	switch {
	case g.Current && g.Booted:
		marker = m.styles.Current.Render("●●")
	case g.Current:
		marker = m.styles.Current.Render("● ")
	case g.Booted:
		marker = m.styles.Booted.Render("○ ")
	}
	if m.marked == g.Number {
		marker = m.styles.Changed.Render("▸ ")
	}

	// A generation whose closure has been garbage collected still has a profile
	// symlink, so it lists — but nothing can be done with it and saying so is
	// better than failing when it is selected.
	commit := "—"
	if g.HasRev() {
		commit = g.Rev
		if len(commit) > 10 {
			commit = commit[:10]
		}
	}

	size := m.styles.Subtle.Render("…")
	if s, ok := m.sizes[g.Number]; ok {
		if s < 0 {
			size = m.styles.Subtle.Render("—")
		} else {
			size = humanBytes(s)
		}
	}
	if g.StorePath == "" {
		size = m.styles.Removed.Render("collected")
	}

	// Specialisations are alternative activations built alongside a generation
	// — a different kernel, a different desktop — and they are reachable from
	// the boot menu, so a generation that has them is materially different from
	// one that does not. list-generations reports them and nothing showed them.
	// Appended to the kernel column rather than given one of their own: almost
	// every generation has none, and a column that is empty on every row is
	// worse than a suffix on the few rows that need it.
	kernel := g.Kernel
	if n := len(g.Specialisations); n > 0 {
		kernel += " +" + itoa(n)
	}

	row := pad(itoa(g.Number), 6) +
		pad(shortDate(g.Date), 16) +
		pad(humanAge(timeSince(g.Date)), 8) +
		pad(truncate(kernel, 11), 12) +
		pad(truncate(commit, 11), 12) +
		size

	style := m.styles.Normal
	if cursor {
		style = m.styles.Selected
	}

	return marker + style.Render(row)
}

// listHeight is the rows available to the list after the header, help line and
// error line have taken theirs.
// listHeight is how many rows a list may draw.
//
// Derived from the frame's bodyHeight rather than counting the terminal down
// itself. It used to do the latter, with its own tally of what the header and
// footer took — and once the frame existed the two tallies disagreed, so lists
// drew taller than the space the frame had allotted them and pushed the header
// off the top of the terminal. One budget, one place.
//
// The two rows are the section's own title and column headings, which every
// list draws above itself.
func (m Model) listHeight() int {
	return max(3, m.bodyHeight()-2)
}
