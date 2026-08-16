package ui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// THE FRAME.
//
// Panes used to be modal: you were in one, with no indication the others
// existed, and each had its own letter to reach it. That is a set of screens
// rather than a control panel — the thing a control panel does is show you the
// state of everything at once and let you move between parts of it without
// remembering how.
//
// So: a permanent sidebar listing every section with its live status, a detail
// area beside it, and Tab to move. The sidebar's numbers are the point. Seeing
// "Store 4.2G" without opening the store is most of the value.

// section is a top-level part of the tool. Deliberately few: four things you
// can look at, rather than a pane per feature.
type section int

const (
	sectionGenerations section = iota
	sectionInputs
	sectionStore
	sectionRebuild
	sectionSearch
	sectionCount
)

func (s section) String() string {
	switch s {
	case sectionGenerations:
		return "Generations"
	case sectionInputs:
		return "Inputs"
	case sectionStore:
		return "Store"
	case sectionRebuild:
		return "Rebuild"
	case sectionSearch:
		return "Search"
	}
	return ""
}

// overlay is a thing shown INSIDE a section rather than beside it — a diff
// belongs to the generation you opened it from, an update preview to the input
// it came from. Modelling them as sections of their own was what made the old
// navigation confusing: `esc` from a diff went "back" to a generations pane
// that had never really been left.
type overlay int

const (
	overlayNone overlay = iota
	overlayDiff
	overlayUpdate
)

// sidebarWidth is fixed rather than proportional. The labels and their counts
// are a known size, and a sidebar that grew with the terminal would waste the
// space the detail wants.
const sidebarWidth = 20

// narrowTerminal is where the sidebar stops earning its width. Below this the
// detail would be squeezed into something unreadable, so the sidebar is dropped
// and the section name moves into the header instead.
const narrowTerminal = 84

// wide reports whether there is room for the sidebar.
func (m Model) wide() bool { return m.width >= narrowTerminal }

// contentWidth is how much room a detail view has to draw in.
//
// Every view must use this rather than m.width. Using the terminal width inside
// a framed layout is how a table ends up drawing through the divider.
func (m Model) contentWidth() int {
	if !m.wide() {
		return m.width
	}
	// sidebar, plus the border column and the padding column the content block
	// carries. Both are drawn by lipgloss OUTSIDE the width set on the style,
	// so they have to come out of the budget here or every row overflows by
	// two and wraps.
	return max(20, m.width-sidebarWidth-2)
}

// viewSidebar renders the section list with its live status.
//
// The status strings are what make this a control panel rather than a menu:
// the generation count, the input count and the reclaimable space are all
// visible without opening anything.
func (m Model) viewSidebar() string {
	var b strings.Builder

	for s := section(0); s < sectionCount; s++ {
		marker := "  "
		style := m.styles.Subtle
		if s == m.section {
			marker = "▸ "
			style = m.styles.Title
		}

		name := pad(s.String(), 12)
		status := pad(m.sectionStatus(s), 5)

		b.WriteString(marker + style.Render(name) + m.styles.Subtle.Render(status))
		b.WriteString("\n")
	}

	return b.String()
}

// sectionStatus is the short live figure beside a section name.
//
// Short by necessity — five columns — so these are counts and rounded sizes
// rather than sentences. Empty when there is nothing yet to say, which is
// better than a zero that looks like an answer.
func (m Model) sectionStatus(s section) string {
	switch s {
	case sectionGenerations:
		if len(m.gens) == 0 {
			return ""
		}
		return itoa(len(m.gens))

	case sectionInputs:
		if len(m.inputs) == 0 {
			return ""
		}
		return itoa(len(m.inputs))

	case sectionStore:
		// Reclaimable once scanned, because that is the number worth seeing at
		// a glance; the root count until then.
		if m.reclaimable != nil && m.reclaimable.Bytes > 0 {
			return shortBytes(m.reclaimable.Bytes)
		}
		if len(m.roots) > 0 {
			return itoa(len(m.roots))
		}
		return ""

	case sectionRebuild:
		switch m.rebuildState {
		case rebuildRunning:
			return "…"
		case rebuildDone:
			if m.rebuildResult != nil && m.rebuildResult.Failed() {
				return "fail"
			}
			return "ok"
		}
		return ""

	case sectionSearch:
		if m.searching {
			return "…"
		}
		if len(m.results) == 0 {
			return ""
		}
		return itoa(len(m.results))
	}
	return ""
}

// clamp cuts every line of a block to width.
//
// Applied in the frame rather than trusting each view to behave, because the
// failure is not local: lipgloss.JoinVertical pads every row out to the widest
// one, so a SINGLE long line — the rebuild command, say — widens the entire
// frame past the terminal and wraps everything. One clamp here is worth twenty
// truncate calls scattered through the views, none of which can be relied on.
func clamp(block string, width int) string {
	lines := strings.Split(block, "\n")
	for i, line := range lines {
		lines[i] = truncateStyled(line, width)
	}
	return strings.Join(lines, "\n")
}

// truncateStyled cuts to a display width while stepping over ANSI escapes, so
// a styled line is measured by what it shows rather than by what it carries.
// Cutting mid-escape would leave the terminal wearing a colour forever.
func truncateStyled(s string, width int) string {
	if width <= 0 {
		return ""
	}

	var (
		out      strings.Builder
		visible  int
		inEscape bool
	)

	for _, r := range s {
		switch {
		case r == 0x1b:
			inEscape = true
			out.WriteRune(r)
		case inEscape:
			out.WriteRune(r)
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
				inEscape = false
			}
		default:
			if visible >= width {
				continue // keep consuming so trailing escapes still land
			}
			out.WriteRune(r)
			visible++
		}
	}

	return out.String()
}

// frame composes the header, the sidebar, the detail and the footer.
func (m Model) frame(detail string) string {
	detail = clamp(detail, m.contentWidth())
	rows := []string{clamp(m.viewHeader(), m.width)}

	if m.wide() {
		sidebar := lipgloss.NewStyle().
			Width(sidebarWidth).
			Height(m.bodyHeight()).
			Render(m.viewSidebar())

		// The divider is a left border on the content rather than a column of
		// │ characters joined beside it. Drawing it by hand meant repeating the
		// glyph bodyHeight times and hoping that matched what the detail
		// actually rendered — it did not, and the rule stopped halfway down.
		// A border is exactly as tall as the block it is on, by construction.
		// Width+1 because lipgloss counts PaddingLeft INSIDE the width it is
		// given, so a block set to contentWidth only has contentWidth-1 columns
		// to draw in — and a row of exactly contentWidth wrapped by one
		// character, which is how the store paths ended up folded across two
		// lines each.
		content := lipgloss.NewStyle().
			Width(m.contentWidth() + 1).
			Height(m.bodyHeight()).
			BorderStyle(lipgloss.NormalBorder()).
			BorderLeft(true).
			BorderForeground(m.styles.Subtle.GetForeground()).
			PaddingLeft(1).
			Render(detail)

		rows = append(rows, lipgloss.JoinHorizontal(lipgloss.Top, sidebar, content))
	} else {
		rows = append(rows, detail)
	}

	if m.err != nil {
		rows = append(rows, clamp(m.styles.Error.Render("error: "+m.err.Error())+
			m.styles.Help.Render("  (esc to dismiss)"), m.width))
	}

	rows = append(rows, clamp(m.viewHelp(), m.width))
	return lipgloss.JoinVertical(lipgloss.Left, rows...)
}

// bodyHeight is the room between the header and the footer.
func (m Model) bodyHeight() int {
	reserved := 5 // header (3) + footer (1) + slack
	if m.err != nil {
		reserved++
	}
	if m.showAll {
		reserved += 4
	}
	return max(3, m.height-reserved)
}

// shortBytes is the sidebar's five-column budget: 4.2G rather than 4.2 GiB.
// Precision is not the point there; noticing the number is.
func shortBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return itoa(int(n)) + "B"
	}

	div, exp := int64(unit), 0
	for v := n / unit; v >= unit && exp < 4; v /= unit {
		div *= unit
		exp++
	}

	value := float64(n) / float64(div)
	suffix := [...]string{"K", "M", "G", "T", "P"}[exp]

	if value < 10 {
		// One decimal below ten, so 4.2G rather than 4G.
		whole := int(value)
		tenth := int((value - float64(whole)) * 10)
		return itoa(whole) + "." + itoa(tenth) + suffix
	}
	return itoa(int(value)) + suffix
}
