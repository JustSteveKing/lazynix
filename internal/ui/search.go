package ui

import (
	"context"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/juststeveking/lazynix/internal/nix"
)

// THE SEARCH SECTION.
//
// `nix search nixpkgs foo` already exists, so a wrapper around it would not be
// worth a section. What makes this one worth having is the column on the right:
// every result says whether the running system already has that package and at
// what version. On a config-managed NixOS the useful question about a package
// is rarely "does it exist" and almost always "do I already have it, and is
// mine older".
//
// lazynix reads the system closure for its diffs anyway, so that answer is
// free.

// searchDebounce is how long typing has to stop before a query runs.
//
// A search is about a second warm, so per-keystroke searching would queue five
// of them for a five-letter word and show the answer to the third. Long enough
// to type through, short enough not to feel stuck.
const searchDebounce = 350 * time.Millisecond

// ── messages ────────────────────────────────────────────────────────────────

// searchTickMsg fires after the debounce. It carries the query it was scheduled
// for, so a stale tick — one whose text has since been typed over — can be
// recognised and dropped rather than running an outdated search.
type searchTickMsg struct{ query string }

type searchResultsMsg struct {
	query   string
	results []nix.SearchResult
	err     error
}

// currentClosureMsg is the running system's closure, read once and kept for
// annotating results.
type currentClosureMsg nix.Closure

func scheduleSearch(query string) tea.Cmd {
	return tea.Tick(searchDebounce, func(time.Time) tea.Msg {
		return searchTickMsg{query: query}
	})
}

func runSearch(query string) tea.Cmd {
	return func() tea.Msg {
		// Generous, because the FIRST search on a machine builds nix's
		// evaluation cache and takes ten seconds or more. Everything after is
		// about a second.
		ctx, cancel := context.WithTimeout(context.Background(), 3*commandTimeout)
		defer cancel()

		results, err := nix.Search(ctx, query)
		return searchResultsMsg{query: query, results: results, err: err}
	}
}

// loadCurrentClosure reads the running system once, for the installed column.
func loadCurrentClosure() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
		defer cancel()

		current, err := nix.CurrentSystem()
		if err != nil {
			return currentClosureMsg{}
		}
		c, err := nix.ReadClosure(ctx, current)
		if err != nil {
			return currentClosureMsg{}
		}
		return currentClosureMsg(c)
	}
}

// newSearchInput builds the query field.
func newSearchInput() textinput.Model {
	ti := textinput.New()
	ti.Placeholder = "package name or description"
	ti.Prompt = "› "
	ti.CharLimit = 128
	return ti
}

// ── update ──────────────────────────────────────────────────────────────────

func (m Model) handleSearchMsg(msg tea.Msg) (Model, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case searchTickMsg:
		// Only run if the text has not moved on since this tick was scheduled.
		// Without the check, typing "ripgrep" fires seven searches and the
		// answer to "rip" can land after the answer to "ripgrep".
		if msg.query != m.search.Value() || strings.TrimSpace(msg.query) == "" {
			return m, nil, true
		}
		m.searching = true
		return m, runSearch(msg.query), true

	case searchResultsMsg:
		if msg.query != m.search.Value() {
			return m, nil, true // a result for text that has since changed
		}
		m.searching = false
		m.searchRan = true
		if msg.err != nil {
			m.searchErr = msg.err
			m.results = nil
			return m, nil, true
		}
		m.searchErr = nil
		m.results = nix.AnnotateInstalled(msg.results, m.closure)
		m.cursor = 0
		return m, nil, true

	case currentClosureMsg:
		m.closure = nix.Closure(msg)
		// Results already on screen were annotated against an empty closure.
		if len(m.results) > 0 {
			m.results = nix.AnnotateInstalled(m.results, m.closure)
		}
		return m, nil, true
	}
	return m, nil, false
}

func (m Model) handleSearchKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	// Up and down move the result list rather than the cursor within the text,
	// which is what a search box in a list is for.
	case key.Matches(msg, m.keys.Up):
		if m.cursor > 0 {
			m.cursor--
		}
		return m, nil

	case key.Matches(msg, m.keys.Down):
		if m.cursor < len(m.results)-1 {
			m.cursor++
		}
		return m, nil

	case key.Matches(msg, m.keys.Try):
		r, ok := m.selectedResult()
		if !ok {
			return m, nil
		}
		a := tryAction(r)
		m.pending = &a
		return m, nil
	}

	// Everything else is typing.
	var cmd tea.Cmd
	m.search, cmd = m.search.Update(msg)

	return m, tea.Batch(cmd, scheduleSearch(m.search.Value()))
}

func (m Model) selectedResult() (nix.SearchResult, bool) {
	if m.cursor < 0 || m.cursor >= len(m.results) {
		return nix.SearchResult{}, false
	}
	return m.results[m.cursor], true
}

// tryAction opens a shell with the package available.
//
// There is no "install" to offer that would not fight the configuration: on a
// config-managed NixOS a package belongs in a file, not in an imperative
// profile. Trying it in a subshell is what you actually want before deciding to
// add it, and it leaves nothing behind.
func tryAction(r nix.SearchResult) action {
	return action{
		title: "Try " + r.Attr,
		detail: "Opens a shell with " + r.Attr + " on PATH. Nothing is installed and " +
			"nothing is written to your configuration — leave the shell and it is gone. " +
			"To keep it, add " + r.Attr + " to your config.",
		commands: [][]string{nix.ShellArgs(r.Attr)},
	}
}

// ── view ────────────────────────────────────────────────────────────────────

func (m Model) viewSearch() string {
	var b strings.Builder

	b.WriteString(m.styles.Title.Render("search nixpkgs"))
	b.WriteString("\n")
	b.WriteString(m.search.View())
	b.WriteString("\n")

	switch {
	case m.searchErr != nil:
		b.WriteString(m.styles.Error.Render("  " + m.searchErr.Error()))
		return b.String()

	case m.searching:
		note := "  searching…"
		if !m.searchRan {
			// The first search on a machine builds nix's evaluation cache and
			// takes far longer than the rest. Saying so beats looking hung.
			note = "  searching… (the first one builds nix's cache and is slow)"
		}
		b.WriteString(m.styles.Warn.Render(note))
		return b.String()

	case strings.TrimSpace(m.search.Value()) == "":
		b.WriteString(m.styles.Subtle.Render("  type to search · enter opens a shell with the selection"))
		return b.String()

	case len(m.results) == 0 && m.searchRan:
		b.WriteString(m.styles.Subtle.Render("  nothing in nixpkgs matches that"))
		return b.String()

	case len(m.results) == 0:
		return b.String()
	}

	b.WriteString(m.styles.Subtle.Render(
		itoa(len(m.results)) + " results  ·  installed shows what this system already has"))
	b.WriteString("\n\n")

	b.WriteString(m.styles.Subtle.Render(
		pad("  attribute", 30) + pad("version", 16) + pad("installed", 14) + "description"))
	b.WriteString("\n")

	visible := max(3, m.listHeight()-4)
	offset := 0
	if m.cursor >= visible {
		offset = m.cursor - visible + 1
	}

	end := min(offset+visible, len(m.results))
	for i := offset; i < end; i++ {
		b.WriteString(m.renderResult(i, i == m.cursor))
		b.WriteString("\n")
	}

	if end < len(m.results) {
		b.WriteString(m.styles.Subtle.Render(
			"  " + itoa(offset+1) + "–" + itoa(end) + " of " + itoa(len(m.results))))
	}

	return b.String()
}

func (m Model) renderResult(i int, cursor bool) string {
	r := m.results[i]

	installed := "—"
	installedStyle := m.styles.Subtle
	switch {
	case r.InstalledIsOlder():
		installed = r.Installed
		installedStyle = m.styles.Changed
	case r.Installed != "":
		installed = r.Installed
		installedStyle = m.styles.Good
	}

	style := m.styles.Normal
	if cursor {
		style = m.styles.Selected
	}

	// The description takes whatever is left, which on a narrow terminal is
	// nothing — the attribute is the part you came for.
	rest := max(0, m.contentWidth()-62)

	return "  " + style.Render(pad(truncate(r.Attr, 28), 30)+pad(truncate(r.Version, 14), 16)) +
		installedStyle.Render(pad(truncate(installed, 12), 14)) +
		m.styles.Subtle.Render(truncate(r.Description, rest))
}
