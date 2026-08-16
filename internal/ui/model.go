package ui

import (
	"context"
	"os"
	"time"

	"github.com/charmbracelet/bubbles/help"
	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/juststeveking/lazynix/internal/nix"
	"github.com/juststeveking/lazynix/internal/theme"
)

type pane int

const (
	paneGenerations pane = iota
	paneDiff
	paneInputs
	paneRebuild
	paneUpdate
	paneStore
)

// Model is the root Bubble Tea model. Panes are fields on it rather than
// separate models, because they share the generation list and the boot state
// and passing those around would be more machinery than the panes are worth.
type Model struct {
	styles theme.Styles
	keys   KeyMap
	help   help.Model

	flakeDir string
	profile  nix.Profile

	width, height int

	pane pane

	gens   []nix.Generation
	boot   nix.BootState
	inputs []nix.Input

	cursor int
	offset int

	// marked is a generation number selected with space, for diffing two
	// arbitrary generations. Zero means nothing is marked.
	marked int

	// diff holds the result of the last comparison, with the two ends labelled
	// for the header.
	diff      *nix.Diff
	diffFrom  string
	diffTo    string
	diffCur   int
	diffOff   int
	diffLines []diffLine

	// closureSize for the selected generation, filled in asynchronously. -1
	// means "not measured yet" so that a genuinely empty closure and an
	// unmeasured one are distinguishable.
	sizes map[int]int64

	// pending is the action awaiting confirmation. While it is non-nil the
	// confirmation owns the keyboard — see handleKey.
	pending *action

	// target is what a rebuild would build — a flake output, or the system's
	// channels when the directory has no flake.nix. Resolved rather than
	// assumed: see nix.DiscoverTarget, and nix.DiscoverHost for why the
	// hostname is not the configuration name.
	target    nix.Target
	targetErr error
	editor    string

	rebuildState    rebuildState
	rebuildLog      []string
	rebuildEvents   chan nix.RebuildEvent
	rebuildProgress nix.Progress
	rebuildCancel   context.CancelFunc
	rebuildResult   *nix.RebuildResult
	rebuildOffset   int
	rebuildFollow   bool

	// The store pane: GC roots, what they pin, and what a collection would
	// free. Sizes are per-root and measured on selection.
	roots       []nix.Root
	rootsLoaded bool
	rootSizes   map[string]int64
	reclaimable *nix.Reclaimable
	scanning    bool

	// update is the flake-update preview: update the lock, build without
	// activating, diff against the running system, then keep or revert.
	update updatePreview

	loading string
	err     error
	showAll bool
}

// New builds the initial model. Nothing is loaded here; the first commands run
// from Init so that the UI paints immediately rather than after nix has been
// shelled out to.
func New(flakeDir string, profile nix.Profile) Model {
	h := help.New()
	styles := theme.Load()
	h.Styles.ShortKey = styles.Title
	h.Styles.ShortDesc = styles.Help
	h.Styles.FullKey = styles.Title
	h.Styles.FullDesc = styles.Help

	// zeditor by default, matching the Mod+Z bind in the niri config this was
	// written alongside. A terminal editor would be wrong here: it would want
	// the terminal that the TUI is currently drawing on.
	editor := os.Getenv("LAZYNIX_EDITOR")
	if editor == "" {
		editor = "zeditor"
	}

	return Model{
		styles:        styles,
		keys:          DefaultKeyMap(),
		help:          h,
		flakeDir:      flakeDir,
		profile:       profile,
		sizes:         map[int]int64{},
		editor:        editor,
		rebuildFollow: true,
		loading:       "reading generations…",
	}
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(
		loadGenerations(m.profile),
		loadBootState(m.profile),
		loadInputs(m.flakeDir),
		discoverTarget(m.flakeDir),
	)
}

// ── messages ────────────────────────────────────────────────────────────────

type generationsMsg []nix.Generation
type bootMsg nix.BootState
type inputsMsg []nix.Input
type sizeMsg struct {
	generation int
	size       int64
}
type diffMsg struct {
	diff     nix.Diff
	from, to string
}
type errMsg struct{ err error }

// commandTimeout bounds every nix invocation. A hung nix — waiting on the
// store lock behind a running rebuild is the realistic case — must not wedge
// the UI with no way out.
const commandTimeout = 30 * time.Second

func loadGenerations(p nix.Profile) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
		defer cancel()

		gens, err := nix.Generations(ctx, p)
		if err != nil {
			return errMsg{err}
		}
		return generationsMsg(gens)
	}
}

func loadBootState(p nix.Profile) tea.Cmd {
	return func() tea.Msg {
		if !p.System {
			// Only a system profile has a booted configuration to compare
			// against. For any other, the header simply omits the question.
			return bootMsg(nix.BootState{})
		}
		state, err := nix.ReadBootState()
		if err != nil {
			return errMsg{err}
		}
		return bootMsg(state)
	}
}

func loadInputs(dir string) tea.Cmd {
	return func() tea.Msg {
		inputs, err := nix.ReadLock(dir)
		if err != nil {
			// A missing flake.lock is not fatal — lazynix is still useful
			// against the generation list alone, so the inputs pane just stays
			// empty rather than the whole tool refusing to start.
			return inputsMsg(nil)
		}
		return inputsMsg(inputs)
	}
}

// loadSize measures one generation's closure. Done per-generation on demand
// rather than for all 84 up front: each call walks the closure, and doing that
// eagerly would cost twenty seconds of startup to fill a column most of which
// is never looked at.
func loadSize(gen int, storePath string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
		defer cancel()

		c, err := nix.ReadClosure(ctx, storePath)
		if err != nil {
			return sizeMsg{generation: gen, size: -1}
		}
		return sizeMsg{generation: gen, size: c.Total}
	}
}

func loadDiff(from, to nix.Generation) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 2*commandTimeout)
		defer cancel()

		before, err := nix.ReadClosure(ctx, from.StorePath)
		if err != nil {
			return errMsg{err}
		}
		after, err := nix.ReadClosure(ctx, to.StorePath)
		if err != nil {
			return errMsg{err}
		}

		return diffMsg{
			diff: nix.DiffClosures(before, after),
			from: labelFor(from),
			to:   labelFor(to),
		}
	}
}

func labelFor(g nix.Generation) string {
	s := "generation " + itoa(g.Number)
	switch {
	case g.Current:
		s += " (current)"
	case g.Booted:
		s += " (booted)"
	}
	return s
}

// ── update ──────────────────────────────────────────────────────────────────

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.help.Width = msg.Width
		return m, nil

	case generationsMsg:
		m.gens = msg
		m.loading = ""
		return m, m.sizeForCursor()

	case bootMsg:
		m.boot = nix.BootState(msg)
		return m, nil

	case inputsMsg:
		m.inputs = msg
		return m, nil

	case sizeMsg:
		m.sizes[msg.generation] = msg.size
		return m, nil

	case diffMsg:
		d := msg.diff
		m.diff = &d
		m.diffFrom, m.diffTo = msg.from, msg.to
		m.diffLines = buildDiffLines(d)
		m.diffCur, m.diffOff = 0, 0
		m.pane = paneDiff
		m.loading = ""
		return m, nil

	case targetMsg:
		m.target, m.targetErr = msg.target, msg.err
		return m, nil

	case rebuildEventMsg:
		if msg.Text != "" {
			m.rebuildLog = append(m.rebuildLog, msg.Text)
			// Trim from the front rather than growing without bound. The full
			// text is kept in the result for error extraction, so nothing
			// diagnostic is lost by capping what is scrollable.
			if len(m.rebuildLog) > maxLogLines {
				m.rebuildLog = m.rebuildLog[len(m.rebuildLog)-maxLogLines:]
			}
		}
		if msg.ProgressChanged {
			m.rebuildProgress = msg.Progress
		}
		return m, waitForEvent(m.rebuildEvents)

	case rebuildDoneMsg:
		r := nix.RebuildResult(msg)
		m.rebuildResult = &r
		m.rebuildState = rebuildDone
		m.rebuildCancel = nil
		return m, nil

	case continueActionMsg:
		return m, runAction(msg.action)

	case actionDoneMsg:
		m.pending = nil
		if msg.err != nil {
			m.err = msg.err
			return m, nil
		}
		// The profile has moved, so everything derived from it is stale.
		m.sizes = map[int]int64{}
		return m, tea.Batch(loadGenerations(m.profile), loadBootState(m.profile))

	case errMsg:
		m.err = msg.err
		m.loading = ""
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)
	}

	// The update preview's messages live with its logic in update.go rather
	// than swelling the switch above; handleUpdateMsg reports whether it
	// recognised one.
	if next, cmd, handled := m.handleUpdateMsg(msg); handled {
		return next, cmd
	}
	if next, cmd, handled := m.handleStoreMsg(msg); handled {
		return next, cmd
	}

	return m, nil
}

func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// A pending confirmation owns the keyboard entirely. Nothing else may be
	// reached while it is open — not quit, not a pane switch — because every
	// one of those would be a keypress landing somewhere other than where the
	// screen says it will.
	if m.pending != nil {
		switch {
		case key.Matches(msg, m.keys.Confirm):
			a := *m.pending

			// The update needs no privileges, so it streams into its own pane
			// rather than suspending the UI to hand sudo a terminal. It also
			// has to mutate the model — snapshotting the lock, switching pane —
			// which a plain tea.Cmd cannot do.
			if a.update {
				m.pending = nil
				return m.startUpdate(a.updateInputs)
			}
			return m, runAction(a)

		case key.Matches(msg, m.keys.Deny):
			m.pending = nil
		}
		return m, nil
	}

	switch {
	case key.Matches(msg, m.keys.Quit):
		return m, tea.Quit

	case key.Matches(msg, m.keys.Help):
		m.showAll = !m.showAll
		return m, nil

	case key.Matches(msg, m.keys.Back):
		// Esc clears the error first, then leaves whichever pane is open. An
		// error that could only be dismissed by quitting would be worse than
		// the error.
		if m.err != nil {
			m.err = nil
			return m, nil
		}
		m.pane = paneGenerations
		return m, nil

	case key.Matches(msg, m.keys.Rebuild):
		m.pane = paneRebuild
		return m, nil

	// `s` opens the store pane from anywhere — EXCEPT from the store pane
	// itself, where it means "scan for reclaimable space". Two meanings for one
	// key is fine when they cannot both apply, but only if this global handler
	// stands aside; otherwise `s` in the store pane would re-enter the pane it
	// is already in and the scan would be unreachable.
	case key.Matches(msg, m.keys.Store) && m.pane != paneStore:
		m.pane = paneStore
		m.cursor = 0
		if !m.rootsLoaded {
			return m, loadRoots()
		}
		return m, m.sizeForRoot()

	// The mutating actions are reachable from any pane, because the thing you
	// want to roll back is rarely the thing you are currently looking at.
	case key.Matches(msg, m.keys.Rollback):
		a := rollbackAction()
		m.pending = &a
		return m, nil

	case key.Matches(msg, m.keys.GC):
		a := collectGarbageAction()
		m.pending = &a
		return m, nil
	}

	switch m.pane {
	case paneGenerations:
		return m.handleGenerationsKey(msg)
	case paneDiff:
		return m.handleDiffKey(msg)
	case paneInputs:
		return m.handleInputsKey(msg)
	case paneRebuild:
		return m.handleRebuildKey(msg)
	case paneUpdate:
		return m.handleUpdateKey(msg)
	case paneStore:
		return m.handleStoreKey(msg)
	}
	return m, nil
}

// ── view ────────────────────────────────────────────────────────────────────

func (m Model) View() string {
	if m.width == 0 {
		return "" // pre-first-resize; painting now would render at zero width
	}

	// A confirmation replaces the pane rather than overlaying it. There is
	// nothing to be gained from reading the generation list while deciding
	// whether to delete one, and an overlay that obscures half a table is
	// worse than a screen that says one thing.
	if m.pending != nil {
		return lipgloss.JoinVertical(lipgloss.Left,
			m.viewHeader(),
			m.viewConfirm(),
			"",
			m.help.ShortHelpView(m.keys.confirmHelp()),
		)
	}

	var body string
	switch m.pane {
	case paneDiff:
		body = m.viewDiff()
	case paneInputs:
		body = m.viewInputs()
	case paneRebuild:
		body = m.viewRebuild()
	case paneUpdate:
		body = m.viewUpdate()
	case paneStore:
		body = m.viewStore()
	default:
		body = m.viewGenerations()
	}

	parts := []string{m.viewHeader(), body}

	if m.err != nil {
		parts = append(parts, m.styles.Error.Render("error: "+m.err.Error())+
			m.styles.Help.Render("  (esc to dismiss)"))
	}

	parts = append(parts, m.viewHelp())
	return lipgloss.JoinVertical(lipgloss.Left, parts...)
}

func (m Model) viewHelp() string {
	if m.showAll {
		return m.help.FullHelpView(m.keys.FullHelp())
	}
	return m.help.ShortHelpView(m.keys.shortHelpFor(m.pane))
}

// itoa avoids pulling strconv into every file for one call.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
