package ui

import (
	"context"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/JustSteveKing/lazynix/internal/nix"
)

// THE UPDATE PREVIEW.
//
// "What will updating nixpkgs do to my machine" is the question you actually
// have before running an update, and the only way to answer it today is to run
// it, rebuild, and read a closure diff afterwards — by which point the lock has
// already moved. This does the same thing in the other order: update, build,
// diff, and only then ask whether to keep it.
//
// The escape hatch is total, which is what makes it safe to offer. flake.lock
// IS the state; putting the old bytes back is a complete undo, and nothing has
// been activated in the meantime — the build produces a store path and stops.

type updateState int

const (
	updateIdle updateState = iota
	updateRunningUpdate
	updateBuilding
	updateReady
	updateNoChange
)

// updatePreview is the whole flow's state.
type updatePreview struct {
	state updateState

	// inputs being updated; empty means all of them.
	inputs []string

	snapshot nix.LockSnapshot
	before   []nix.Input
	changes  []nix.InputChange

	builtPath string
	diff      *nix.Diff
	diffLines []diffLine
	cursor    int

	log      []string
	progress nix.Progress

	events chan nix.StreamEvent
	cancel context.CancelFunc

	err error
}

// label names what is being updated, for the header.
func (u updatePreview) label() string {
	if len(u.inputs) == 0 {
		return "all inputs"
	}
	return strings.Join(u.inputs, ", ")
}

// ── messages ────────────────────────────────────────────────────────────────

type updateEventMsg nix.StreamEvent

type updateDoneMsg struct {
	result nix.StreamResult
}

type buildDoneMsg struct {
	path   string
	result nix.StreamResult
}

type previewDiffMsg struct {
	diff nix.Diff
	err  error
}

type revertedMsg struct{ err error }

// startUpdate snapshots the lock and kicks off `nix flake update`.
//
// Unprivileged, deliberately and importantly: flake.lock belongs to the user
// who checked the repo out, and running the update as root leaves root owning
// it — after which every later unprivileged update fails with a permission
// error naming the file but not the cause. So this streams into the pane rather
// than going through the suspend-and-hand-over-the-terminal path the sudo
// actions use.
func (m Model) startUpdate(inputs []string) (tea.Model, tea.Cmd) {
	snapshot, err := nix.SnapshotLock(m.target.Dir)
	if err != nil {
		m.err = err
		return m, nil
	}

	before, _ := nix.ReadLock(m.target.Dir)

	events := make(chan nix.StreamEvent, 256)
	ctx, cancel := context.WithCancel(context.Background())

	m.update = updatePreview{
		state:    updateRunningUpdate,
		inputs:   inputs,
		snapshot: snapshot,
		before:   before,
		events:   events,
		cancel:   cancel,
	}
	m.overlay = overlayUpdate

	dir := m.target.Dir
	run := func() tea.Msg {
		defer close(events)
		return updateDoneMsg{result: nix.Update(ctx, dir, inputs, events)}
	}

	return m, tea.Batch(run, waitForUpdateEvent(events))
}

func waitForUpdateEvent(events <-chan nix.StreamEvent) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-events
		if !ok {
			return nil
		}
		return updateEventMsg(ev)
	}
}

// startPreviewBuild builds the updated configuration without activating it or
// leaving a `result` symlink behind.
func (m *Model) startPreviewBuild() tea.Cmd {
	events := make(chan nix.StreamEvent, 256)
	ctx, cancel := context.WithCancel(context.Background())

	m.update.state = updateBuilding
	m.update.events = events
	m.update.cancel = cancel

	target := m.target
	run := func() tea.Msg {
		defer close(events)
		path, res := nix.BuildToplevel(ctx, target, events)
		return buildDoneMsg{path: path, result: res}
	}

	return tea.Batch(run, waitForUpdateEvent(events))
}

// diffAgainstCurrent compares what was built against what is running.
//
// Against the RUNNING system rather than against the previous build: the
// question is what this update would do to the machine as it is now, and the
// machine as it is now is /run/current-system.
func diffAgainstCurrent(built string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 2*commandTimeout)
		defer cancel()

		current, err := nix.CurrentSystem()
		if err != nil {
			return previewDiffMsg{err: err}
		}

		before, err := nix.ReadClosure(ctx, current)
		if err != nil {
			return previewDiffMsg{err: err}
		}
		after, err := nix.ReadClosure(ctx, built)
		if err != nil {
			return previewDiffMsg{err: err}
		}

		return previewDiffMsg{diff: nix.DiffClosures(before, after)}
	}
}

func revertLock(s nix.LockSnapshot) tea.Cmd {
	return func() tea.Msg { return revertedMsg{err: s.Restore()} }
}

// ── update ──────────────────────────────────────────────────────────────────

func (m Model) handleUpdateMsg(msg tea.Msg) (Model, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case updateEventMsg:
		if msg.Text != "" {
			m.update.log = append(m.update.log, msg.Text)
			if len(m.update.log) > maxLogLines {
				m.update.log = m.update.log[len(m.update.log)-maxLogLines:]
			}
		}
		if msg.ProgressChanged {
			m.update.progress = msg.Progress
		}
		return m, waitForUpdateEvent(m.update.events), true

	case updateDoneMsg:
		m.update.cancel = nil
		if msg.result.Err != nil {
			m.update.state = updateReady
			m.update.err = msg.result.Err
			return m, nil, true
		}

		// An input that is already current updates successfully and changes
		// nothing. Building to discover an empty diff wastes a minute for an
		// answer the lock already gave.
		changed, err := m.update.snapshot.Changed()
		if err != nil {
			m.update.err = err
			m.update.state = updateReady
			return m, nil, true
		}
		if !changed {
			m.update.state = updateNoChange
			return m, nil, true
		}

		after, _ := nix.ReadLock(m.target.Dir)
		m.update.changes = nix.DiffLocks(m.update.before, after)

		return m, m.startPreviewBuild(), true

	case buildDoneMsg:
		m.update.cancel = nil
		if msg.result.Err != nil {
			m.update.state = updateReady
			m.update.err = msg.result.Err
			return m, nil, true
		}
		m.update.builtPath = msg.path
		return m, diffAgainstCurrent(msg.path), true

	case previewDiffMsg:
		m.update.state = updateReady
		if msg.err != nil {
			m.update.err = msg.err
			return m, nil, true
		}
		d := msg.diff
		m.update.diff = &d
		m.update.diffLines = buildDiffLines(d)
		m.update.cursor = 0
		return m, nil, true

	case revertedMsg:
		m.update = updatePreview{}
		m.section, m.overlay = sectionInputs, overlayNone
		if msg.err != nil {
			m.err = msg.err
		}
		return m, loadInputs(m.target.Dir), true
	}

	return m, nil, false
}

func (m Model) handleUpdateKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch m.update.state {
	case updateRunningUpdate, updateBuilding:
		if key.Matches(msg, m.keys.Cancel) && m.update.cancel != nil {
			m.update.cancel()
		}
		return m, nil

	case updateNoChange:
		if key.Matches(msg, m.keys.Back) || key.Matches(msg, m.keys.Deny) {
			m.update = updatePreview{}
			m.section, m.overlay = sectionInputs, overlayNone
		}
		return m, nil
	}

	switch {
	// Keep: the lock stays as the update left it. Nothing has been activated,
	// so "keep" means only that the next rebuild will use it.
	case key.Matches(msg, m.keys.Confirm):
		m.update = updatePreview{}
		m.section, m.overlay = sectionInputs, overlayNone
		return m, loadInputs(m.target.Dir)

	// Revert: put the old lock bytes back. A complete undo.
	case key.Matches(msg, m.keys.Deny):
		return m, revertLock(m.update.snapshot)

	case key.Matches(msg, m.keys.Up):
		if m.update.cursor > 0 {
			m.update.cursor--
		}
	case key.Matches(msg, m.keys.Down):
		if m.update.cursor < len(m.update.diffLines)-1 {
			m.update.cursor++
		}
	case key.Matches(msg, m.keys.Top):
		m.update.cursor = 0
	case key.Matches(msg, m.keys.Bottom):
		m.update.cursor = max(0, len(m.update.diffLines)-1)
	}

	return m, nil
}

// ── view ────────────────────────────────────────────────────────────────────

func (m Model) viewUpdate() string {
	u := m.update
	rows := []string{m.styles.Title.Render("update  ") + m.styles.Subtle.Render(u.label())}

	switch u.state {
	case updateRunningUpdate:
		rows = append(rows,
			m.styles.Subtle.Render("  $ "+quoteArgv(nix.UpdateArgs(m.target.Dir, u.inputs))),
			m.styles.Warn.Render("updating the lock…"))

	case updateBuilding:
		rows = append(rows, m.styles.Good.Render("✓ lock updated"))
		rows = append(rows, m.viewInputChanges()...)
		rows = append(rows, "", m.styles.Warn.Render("building, without activating anything…"))
		if line := m.viewUpdateProgress(); line != "" {
			rows = append(rows, line)
		}

	case updateNoChange:
		rows = append(rows,
			m.styles.Good.Render("✓ already current"),
			m.styles.Subtle.Render("  nothing moved, so there is nothing to build or revert"),
			"",
			m.styles.Subtle.Render("  esc to go back"))

	case updateReady:
		if u.err != nil {
			rows = append(rows,
				m.styles.Error.Render("failed"),
				m.styles.Subtle.Render(wrap(nix.FirstError(u.err.Error()), min(m.contentWidth()-2, 90))))
			if nix.FirstError(u.err.Error()) == "" {
				rows[len(rows)-1] = m.styles.Subtle.Render(wrap(u.err.Error(), min(m.contentWidth()-2, 90)))
			}
			rows = append(rows, "",
				m.styles.Normal.Render("  the lock was changed. ")+
					m.styles.Warn.Render("n")+m.styles.Subtle.Render(" revert it   ")+
					m.styles.Good.Render("y")+m.styles.Subtle.Render(" keep it anyway"))
			break
		}

		rows = append(rows, m.viewInputChanges()...)
		rows = append(rows, "")
		rows = append(rows, m.viewPreviewDiff()...)
	}

	return lipgloss.JoinVertical(lipgloss.Left, rows...)
}

// viewInputChanges says what moved and why — the cause, where the closure diff
// below is the effect.
func (m Model) viewInputChanges() []string {
	if len(m.update.changes) == 0 {
		return nil
	}

	rows := []string{m.styles.Subtle.Render("  inputs moved:")}
	for i, c := range m.update.changes {
		if i >= 6 {
			rows = append(rows, m.styles.Subtle.Render(
				"  … and "+itoa(len(m.update.changes)-6)+" more"))
			break
		}

		switch {
		case c.IsNew:
			rows = append(rows, m.styles.Added.Render("  + "+c.Name+"  "+c.ToRev))
		case c.IsRemoved:
			rows = append(rows, m.styles.Removed.Render("  - "+c.Name+"  "+c.FromRev))
		default:
			rows = append(rows, m.styles.Changed.Render(
				"  ~ "+pad(truncate(c.Name, 22), 24)+c.FromRev+" → "+c.ToRev+
					m.styles.Subtle.Render("  ("+c.FromDate+" → "+c.ToDate+")")))
		}
	}
	return rows
}

func (m Model) viewUpdateProgress() string {
	p := m.update.progress
	if !p.Active() {
		return ""
	}

	var parts []string
	if p.BuildsExpected > 0 {
		s := "built " + itoa(p.BuildsDone) + "/" + itoa(p.BuildsExpected)
		if p.BuildsRunning > 0 {
			s += " (" + itoa(p.BuildsRunning) + " running)"
		}
		parts = append(parts, s)
	}
	if p.DownloadsExpected > 0 {
		parts = append(parts, "fetched "+itoa(p.DownloadsDone)+"/"+itoa(p.DownloadsExpected))
	}
	if len(parts) == 0 {
		return ""
	}

	line := m.styles.Normal.Render("  " + strings.Join(parts, "  ·  "))
	if p.Current != "" {
		line += m.styles.Subtle.Render("\n  " + truncate(p.Current, max(20, m.contentWidth()-2)))
	}
	return line
}

func (m Model) viewPreviewDiff() []string {
	u := m.update
	if u.diff == nil {
		return []string{m.styles.Subtle.Render("  diffing…")}
	}

	reboot := ""
	if kernelChanged(*u.diff) {
		reboot = m.styles.Warn.Render("  ⚠ the kernel moves — this one needs a reboot after switching")
	}

	rows := []string{
		m.styles.Title.Render("what this would change on the running system"),
		m.styles.Subtle.Render(
			itoa(len(u.diff.Changed)) + " changed · " +
				itoa(len(u.diff.Added)) + " added · " +
				itoa(len(u.diff.Removed)) + " removed · closure " +
				signedBytes(u.diff.SizeDelta())),
	}
	if reboot != "" {
		rows = append(rows, reboot)
	}
	rows = append(rows, "")

	visible := max(3, m.height-len(rows)-len(m.update.changes)-8)
	offset := 0
	if u.cursor >= visible {
		offset = u.cursor - visible + 1
	}

	end := min(offset+visible, len(u.diffLines))
	for i := offset; i < end; i++ {
		rows = append(rows, renderDiffLine(m.styles, u.diffLines[i]))
	}

	if end < len(u.diffLines) {
		rows = append(rows, m.styles.Subtle.Render(
			"  "+itoa(offset+1)+"–"+itoa(end)+" of "+itoa(len(u.diffLines))))
	}

	rows = append(rows, "",
		m.styles.Normal.Render("  keep this update?  ")+
			m.styles.Good.Render("y")+m.styles.Subtle.Render(" keep the lock   ")+
			m.styles.Warn.Render("n")+m.styles.Subtle.Render(" revert it"),
		m.styles.Subtle.Render("  nothing has been activated — keeping only means the next rebuild uses it"))

	return rows
}

// kernelChanged reports whether the kernel moved, which is the difference
// between an update you can switch into and one that needs a reboot. Same
// question the header answers for the booted system, asked ahead of time.
func kernelChanged(d nix.Diff) bool {
	for _, c := range d.Changed {
		if c.Name == "linux" && !c.SizeOnly() {
			return true
		}
	}
	for _, c := range d.Added {
		if c.Name == "linux" {
			return true
		}
	}
	return false
}
