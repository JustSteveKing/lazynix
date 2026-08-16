package ui

import (
	"context"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/juststeveking/lazynix/internal/nix"
)

// THE STORE PANE.
//
// The store only grows until something lets go, so "why is this 23 gigabytes"
// is really "what are the roots and what do they pin". `nix-store --gc
// --print-roots` answers that with six hundred lines, no sizes, and no
// indication of which ones you could do anything about — on this machine 648 of
// 666 are in-memory roots held by running processes, which are neither
// removable nor interesting.
//
// So this leads with the ones that mean something and summarises the rest.

// ── messages ────────────────────────────────────────────────────────────────

type rootsMsg []nix.Root
type rootSizeMsg struct {
	target string
	size   int64
}
type reclaimableMsg struct {
	value nix.Reclaimable
	err   error
}

func loadRoots() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
		defer cancel()

		roots, err := nix.Roots(ctx)
		if err != nil {
			return errMsg{err}
		}
		return rootsMsg(roots)
	}
}

// loadRootSize measures one root's closure, on selection.
//
// Per-root and on demand for the same reason generation sizes are: measuring
// six hundred closures up front would cost minutes to fill a column most of
// which is never read.
func loadRootSize(target string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
		defer cancel()

		size, err := nix.ClosureSize(ctx, target)
		if err != nil {
			return rootSizeMsg{target: target, size: -1}
		}
		return rootSizeMsg{target: target, size: size}
	}
}

// scanReclaimable measures what a garbage collection would free.
//
// An explicit action rather than something the pane does on open: it takes the
// better part of ten seconds, and it is a question asked occasionally rather
// than every time.
func scanReclaimable() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*commandTimeout)
		defer cancel()

		value, err := nix.ScanReclaimable(ctx)
		return reclaimableMsg{value: value, err: err}
	}
}

// ── update ──────────────────────────────────────────────────────────────────

func (m Model) handleStoreMsg(msg tea.Msg) (Model, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case rootsMsg:
		m.roots = msg
		m.rootsLoaded = true
		return m, m.sizeForRoot(), true

	case rootSizeMsg:
		if m.rootSizes == nil {
			m.rootSizes = map[string]int64{}
		}
		m.rootSizes[msg.target] = msg.size
		return m, nil, true

	case reclaimableMsg:
		m.scanning = false
		if msg.err != nil {
			m.err = msg.err
			return m, nil, true
		}
		m.reclaimable = &msg.value
		return m, nil, true
	}
	return m, nil, false
}

func (m Model) handleStoreKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, m.keys.Up):
		if m.cursor > 0 {
			m.cursor--
		}
		return m, m.sizeForRoot()

	case key.Matches(msg, m.keys.Down):
		if m.cursor < len(m.roots)-1 {
			m.cursor++
		}
		return m, m.sizeForRoot()

	case key.Matches(msg, m.keys.Top):
		m.cursor = 0
		return m, m.sizeForRoot()

	case key.Matches(msg, m.keys.Bottom):
		m.cursor = max(0, len(m.roots)-1)
		return m, m.sizeForRoot()

	case key.Matches(msg, m.keys.Scan):
		if m.scanning {
			return m, nil
		}
		m.scanning = true
		return m, scanReclaimable()

	}
	// esc leaves, handled globally. `s` deliberately does NOT leave here — it
	// scans, which is why the global handler stands aside for this pane.
	return m, nil
}

func (m Model) selectedRoot() (nix.Root, bool) {
	if m.cursor < 0 || m.cursor >= len(m.roots) {
		return nix.Root{}, false
	}
	return m.roots[m.cursor], true
}

func (m Model) sizeForRoot() tea.Cmd {
	r, ok := m.selectedRoot()
	if !ok || r.Target == "" {
		return nil
	}
	if _, done := m.rootSizes[r.Target]; done {
		return nil
	}
	return loadRootSize(r.Target)
}

// ── view ────────────────────────────────────────────────────────────────────

func (m Model) viewStore() string {
	if !m.rootsLoaded {
		return m.styles.Subtle.Render("reading GC roots…")
	}
	if len(m.roots) == 0 {
		return m.styles.Subtle.Render("no GC roots found")
	}

	summary := nix.SummariseRoots(m.roots)

	var b strings.Builder
	b.WriteString(m.styles.Title.Render("store"))
	b.WriteString(m.styles.Subtle.Render(
		"  " + itoa(summary.Total) + " roots  ·  " +
			itoa(summary.Processes) + " held by running processes  ·  " +
			itoa(summary.Actionable) + " you could remove"))
	b.WriteString("\n")

	switch {
	case m.scanning:
		b.WriteString(m.styles.Warn.Render("  scanning for reclaimable space…"))
	case m.reclaimable != nil:
		r := *m.reclaimable
		if r.Paths == 0 {
			b.WriteString(m.styles.Good.Render("  ✓ nothing to reclaim"))
		} else {
			b.WriteString(m.styles.Changed.Render(
				"  " + humanBytes(r.Bytes) + " in " + itoa(r.Paths) +
					" dead paths — X collects it"))
		}
	default:
		b.WriteString(m.styles.Subtle.Render("  s to scan for reclaimable space"))
	}
	b.WriteString("\n\n")

	b.WriteString(m.styles.Subtle.Render(
		pad("  kind", 16) + pad("closure", 12) + "root"))
	b.WriteString("\n")

	visible := max(3, m.listHeight()-3)
	offset := 0
	if m.cursor >= visible {
		offset = m.cursor - visible + 1
	}

	end := min(offset+visible, len(m.roots))
	for i := offset; i < end; i++ {
		b.WriteString(m.renderRoot(i, i == m.cursor))
		b.WriteString("\n")
	}

	if end < len(m.roots) || offset > 0 {
		b.WriteString(m.styles.Subtle.Render(
			"  "+itoa(offset+1)+"–"+itoa(end)+" of "+itoa(len(m.roots))) + "\n")
	}

	b.WriteString(m.viewStoreNote())
	return b.String()
}

func (m Model) renderRoot(i int, cursor bool) string {
	r := m.roots[i]

	// PAD BEFORE STYLING, always. A styled string carries ANSI escapes, and
	// pad() measures with len() — so padding a styled value counts the escape
	// bytes as columns and every row lands somewhere different. The generation
	// list gets away with it because its size is the last field; here it is in
	// the middle, and the misalignment is obvious.
	size := "…"
	if s, ok := m.rootSizes[r.Target]; ok {
		if s < 0 {
			size = "—"
		} else {
			size = humanBytes(s)
		}
	}
	if r.Kind == nix.RootProcess {
		// Not measured: six hundred of these, none of them removable, and the
		// closure walk would cost more than the number is worth.
		size = ""
	}

	kindStyle := m.styles.Subtle
	if r.Kind.Removable() {
		kindStyle = m.styles.Changed
	}

	style := m.styles.Normal
	if cursor {
		style = m.styles.Selected
	}

	name := truncate(r.Name(), max(20, m.width-32))

	return "  " + kindStyle.Render(pad(r.Kind.String(), 14)) +
		style.Render(pad(size, 12)+name)
}

// storeFooter is a note under the list, because the per-root closure sizes are
// the one number in this tool that a reasonable person would add up and should
// not.
func (m Model) viewStoreNote() string {
	return m.styles.Subtle.Render(
		"  closure sizes overlap heavily — six generations share nearly everything, " +
			"so they do not sum to the store")
}
