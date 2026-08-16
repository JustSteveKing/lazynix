package ui

import (
	"context"
	"os/exec"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/JustSteveKing/lazynix/internal/nix"
)

// maxLogLines bounds what is kept from a run. A full rebuild prints tens of
// thousands of lines and only the tail is ever read on screen; the whole output
// is kept separately for the error extraction, which needs the trace.
const maxLogLines = 2000

type rebuildState int

const (
	rebuildIdle rebuildState = iota
	rebuildRunning
	rebuildDone
)

// ── messages ────────────────────────────────────────────────────────────────

type targetMsg struct {
	target nix.Target
	err    error
}
type rebuildEventMsg nix.RebuildEvent
type rebuildDoneMsg nix.RebuildResult

// discoverTarget works out what a rebuild here would build — a flake output,
// or the channels when there is no flake.nix.
func discoverTarget(dir string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
		defer cancel()

		target, err := nix.DiscoverTarget(ctx, dir)
		return targetMsg{target: target, err: err}
	}
}

// startBuild kicks off `nixos-rebuild build` and returns two commands: one that
// runs the process, and one that begins draining its output.
//
// The channel is on the model rather than closed over here, because Bubble Tea
// commands run once and return a single message — reading a stream means
// re-issuing a "wait for the next line" command after each one, and that needs
// somewhere stable to read from.
func (m *Model) startBuild() tea.Cmd {
	events := make(chan nix.RebuildEvent, 256)
	m.rebuildEvents = events
	m.rebuildState = rebuildRunning
	m.rebuildLog = m.rebuildLog[:0]
	m.rebuildResult = nil
	m.rebuildProgress = nix.Progress{}

	ctx, cancel := context.WithCancel(context.Background())
	m.rebuildCancel = cancel

	target := m.target

	run := func() tea.Msg {
		return rebuildDoneMsg(nix.Rebuild(ctx, target, nix.RebuildBuild, events))
	}

	return tea.Batch(run, waitForEvent(events))
}

// waitForEvent blocks on the next event. Returning nil when the channel closes
// ends the chain — the done message arrives separately from the run command.
func waitForEvent(events <-chan nix.RebuildEvent) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-events
		if !ok {
			return nil
		}
		return rebuildEventMsg(ev)
	}
}

// ── update ──────────────────────────────────────────────────────────────────

func (m Model) handleRebuildKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, m.keys.Build):
		if m.rebuildState == rebuildRunning || !m.target.Ready() {
			return m, nil
		}
		return m, m.startBuild()

	case key.Matches(msg, m.keys.Cancel):
		if m.rebuildState == rebuildRunning && m.rebuildCancel != nil {
			m.rebuildCancel()
		}
		return m, nil

	case key.Matches(msg, m.keys.RebuildSwitch):
		if !m.target.Ready() {
			return m, nil
		}
		a := rebuildAction(m.target, nix.RebuildSwitch)
		m.pending = &a
		return m, nil

	case key.Matches(msg, m.keys.RebuildTest):
		if !m.target.Ready() {
			return m, nil
		}
		a := rebuildAction(m.target, nix.RebuildTest)
		m.pending = &a
		return m, nil

	case key.Matches(msg, m.keys.BootDefault):
		if !m.target.Ready() {
			return m, nil
		}
		a := rebuildAction(m.target, nix.RebuildBoot)
		m.pending = &a
		return m, nil

	case key.Matches(msg, m.keys.OpenEditor):
		return m, m.openFirstError()

	case key.Matches(msg, m.keys.Up):
		if m.rebuildOffset > 0 {
			m.rebuildOffset--
		}
		m.rebuildFollow = false
		return m, nil

	case key.Matches(msg, m.keys.Down):
		m.rebuildOffset++
		return m, nil

	case key.Matches(msg, m.keys.Bottom):
		m.rebuildFollow = true
		return m, nil
	}
	return m, nil
}

// openFirstError launches the editor on the innermost position in the failure.
//
// The rewriting is the point. A flake with a git source is copied into the
// store before evaluation, so nix reports positions inside
// /nix/store/<hash>-source/… — opening that gets a read-only copy whose edits
// go nowhere. nix.RewriteStorePaths maps it back to the worktree first.
func (m Model) openFirstError() tea.Cmd {
	if m.rebuildResult == nil || !m.rebuildResult.Failed() {
		return nil
	}

	// Structured positions when nix gave them, falling back to scraping the
	// text when it did not. See RebuildResult.FailurePositions.
	positions := m.rebuildResult.FailurePositions(m.flakeDir)
	if len(positions) == 0 {
		return nil
	}

	// zeditor rather than $EDITOR: a terminal editor would need the terminal,
	// which this pane is currently drawing on. A GUI editor just opens.
	editor := m.editor
	target := positions[0].EditorArg()

	return func() tea.Msg {
		_ = exec.Command(editor, target).Start()
		return nil
	}
}

// viewProgress renders the counters nix reports over internal-json.
//
// Returns empty when there is nothing to say, which is the common case here:
// a rebuild whose derivations are all cached never starts a build activity at
// all, and "0 of 0" would be a worse answer than silence.
func (m Model) viewProgress() string {
	p := m.rebuildProgress
	if !p.Active() {
		return ""
	}

	var parts []string

	if p.BuildsExpected > 0 {
		s := "built " + itoa(p.BuildsDone) + "/" + itoa(p.BuildsExpected)
		if p.BuildsRunning > 0 {
			s += " (" + itoa(p.BuildsRunning) + " running)"
		}
		if p.BuildsFailed > 0 {
			s += " " + m.styles.Removed.Render(itoa(p.BuildsFailed)+" failed")
		}
		parts = append(parts, s)
	}

	if p.DownloadsExpected > 0 {
		parts = append(parts, "fetched "+itoa(p.DownloadsDone)+"/"+itoa(p.DownloadsExpected))
	}

	line := m.styles.Normal.Render("  " + strings.Join(parts, "  ·  "))

	// The current derivation, truncated hard. These are store paths and would
	// otherwise wrap and break the layout below.
	if p.Current != "" {
		line += m.styles.Subtle.Render("\n  " + truncate(p.Current, max(20, m.contentWidth()-2)))
	}

	return line
}

// ── view ────────────────────────────────────────────────────────────────────

func (m Model) viewRebuild() string {
	var rows []string

	switch {
	case m.targetErr != nil:
		rows = append(rows,
			m.styles.Error.Render("cannot work out which configuration to build"),
			m.styles.Subtle.Render(wrap(m.targetErr.Error(), min(m.contentWidth()-2, 90))))
	case !m.target.Ready():
		rows = append(rows, m.styles.Subtle.Render("resolving the flake…"))
	default:
		rows = append(rows, m.styles.Title.Render("rebuild")+
			m.styles.Subtle.Render("  "+m.target.Describe()))
		rows = append(rows, m.styles.Subtle.Render(
			"  $ "+quoteArgv(nix.RebuildArgs(m.target, nix.RebuildBuild))))
	}

	switch m.rebuildState {
	case rebuildRunning:
		rows = append(rows, m.styles.Warn.Render("running…"))
		if line := m.viewProgress(); line != "" {
			rows = append(rows, line)
		}
	case rebuildDone:
		if m.rebuildResult != nil && m.rebuildResult.Failed() {
			rows = append(rows, m.styles.Error.Render("failed"))
			if summary := nix.FirstError(
				nix.RewriteStorePaths(m.rebuildResult.Output, m.flakeDir)); summary != "" {
				for _, line := range strings.Split(summary, "\n") {
					if strings.TrimSpace(line) == "" {
						continue
					}
					rows = append(rows, m.styles.Removed.Render("  "+line))
					if len(rows) > 14 {
						break
					}
				}
			}
		} else {
			rows = append(rows, m.styles.Good.Render("✓ built"))
		}
	}

	rows = append(rows, "")

	// The log tail.
	visible := m.height - len(rows) - 4
	if visible < 3 {
		visible = 3
	}

	start := 0
	if len(m.rebuildLog) > visible {
		start = len(m.rebuildLog) - visible
		if !m.rebuildFollow {
			start = min(m.rebuildOffset, start)
		}
	}

	for _, line := range m.rebuildLog[start:] {
		rows = append(rows, m.styles.Subtle.Render(truncate(line, max(10, m.contentWidth()-2))))
	}

	return lipgloss.JoinVertical(lipgloss.Left, rows...)
}
