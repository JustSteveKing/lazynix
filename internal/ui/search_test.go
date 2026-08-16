package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/juststeveking/lazynix/internal/nix"
)

func searchModel(t *testing.T) Model {
	t.Helper()
	m := newTestModel(t, 120, 24)
	next, _ := m.gotoSection(sectionSearch)
	return next.(Model)
}

// Typing goes into the query rather than triggering the section's other keys.
// Every letter is text here, which is why `enter` carries the action.
func TestTypingGoesIntoTheQuery(t *testing.T) {
	m := searchModel(t)

	for _, r := range "rip" {
		m = send(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}

	if got := m.search.Value(); got != "rip" {
		t.Errorf("query = %q, want rip", got)
	}
	// `r` is roll-back everywhere else; here it must not have opened one.
	if m.pending != nil {
		t.Error("typing opened a confirmation")
	}
}

// A debounce tick for text that has since been typed over must be dropped.
// Without the check, typing "ripgrep" fires seven searches and the answer to
// "rip" can land after the answer to "ripgrep".
func TestStaleTickIsDropped(t *testing.T) {
	m := searchModel(t)
	m.search.SetValue("ripgrep")

	m, cmd, handled := m.handleSearchMsg(searchTickMsg{query: "rip"})
	if !handled {
		t.Fatal("the tick was not handled")
	}
	if cmd != nil {
		t.Error("a stale tick started a search")
	}
	if m.searching {
		t.Error("a stale tick set the searching flag")
	}
}

// And a result for a query that has moved on must not replace what is shown.
func TestStaleResultsAreDropped(t *testing.T) {
	m := searchModel(t)
	m.search.SetValue("ripgrep")
	m.results = []nix.SearchResult{{Attr: "current"}}

	m, _, _ = m.handleSearchMsg(searchResultsMsg{
		query:   "rip",
		results: []nix.SearchResult{{Attr: "stale"}},
	})

	if len(m.results) != 1 || m.results[0].Attr != "current" {
		t.Errorf("stale results replaced the current ones: %+v", m.results)
	}
}

// The installed column is the reason this section exists rather than being a
// `nix search` wrapper.
func TestResultsShowWhatIsInstalled(t *testing.T) {
	const hash = "sdg18bn42dlvlfdg2vxpbw33i0spx05i"

	closure := nix.Closure{Paths: map[string]nix.Package{}}
	p := nix.ParsePath("/nix/store/" + hash + "-ripgrep-14.1.0")
	closure.Paths[p.Path] = p

	m := searchModel(t)
	m.search.SetValue("ripgrep")
	m, _, _ = m.handleSearchMsg(currentClosureMsg(closure))
	m, _, _ = m.handleSearchMsg(searchResultsMsg{
		query: "ripgrep",
		results: []nix.SearchResult{
			{Attr: "ripgrep", Name: "ripgrep", Version: "15.2.0", Description: "fast grep"},
			{Attr: "ripgrep-all", Name: "ripgrep-all", Version: "0.10.10"},
		},
	})

	out := m.View()
	if !strings.Contains(out, "installed") {
		t.Errorf("no installed column:\n%s", out)
	}
	if !strings.Contains(out, "14.1.0") {
		t.Errorf("the installed version is not shown:\n%s", out)
	}
	if m.results[0].Installed != "14.1.0" {
		t.Errorf("ripgrep not annotated: %+v", m.results[0])
	}
	if m.results[1].Installed != "" {
		t.Errorf("a package that is not installed was annotated: %+v", m.results[1])
	}
}

// enter offers a shell, and like every other action it confirms first and
// installs nothing.
func TestTryConfirmsAndInstallsNothing(t *testing.T) {
	m := searchModel(t)
	m.results = []nix.SearchResult{{Attr: "ripgrep", Name: "ripgrep", Version: "15.2.0"}}

	m = send(t, m, tea.KeyMsg{Type: tea.KeyEnter})

	if m.pending == nil {
		t.Fatal("enter did not open a confirmation")
	}
	cmd := m.pending.String()
	if !strings.Contains(cmd, "nix shell nixpkgs#ripgrep") {
		t.Errorf("command = %q", cmd)
	}
	if strings.Contains(cmd, "sudo") || strings.Contains(cmd, "install") {
		t.Errorf("trying a package is privileged or installs: %q", cmd)
	}
	if !strings.Contains(m.pending.detail, "Nothing is installed") {
		t.Errorf("the confirmation does not say it installs nothing: %q", m.pending.detail)
	}
}

// The query field must only take keystrokes while its section is showing, or a
// hidden box swallows every letter.
func TestQueryIsBlurredOutsideTheSection(t *testing.T) {
	m := searchModel(t)
	if !m.search.Focused() {
		t.Fatal("the query is not focused in the search section")
	}

	next, _ := m.gotoSection(sectionGenerations)
	if next.(Model).search.Focused() {
		t.Error("the query stayed focused after leaving the section")
	}
}
