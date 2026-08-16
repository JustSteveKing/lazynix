package ui

import "github.com/charmbracelet/bubbles/key"

// KeyMap is the whole keyboard surface. Declared in one place so the help line
// cannot drift from what the update loop actually handles — the usual failure
// being a binding that works but is undocumented, or documented and removed.
type KeyMap struct {
	Up     key.Binding
	Down   key.Binding
	Top    key.Binding
	Bottom key.Binding

	Diff        key.Binding
	DiffCurrent key.Binding
	Mark        key.Binding

	// Navigation between sections. Tab is the discoverable one; the digits are
	// for when you know where you are going.
	NextSection key.Binding
	PrevSection key.Binding

	Back key.Binding

	// Updating an input. Lower-case for the selected one, upper-case for all
	// of them — the same shape as the generation actions, where the wider
	// blast radius gets the shift.
	Scan key.Binding

	UpdateOne key.Binding
	UpdateAll key.Binding

	// Mutating actions. Each one only ever opens a confirmation showing the
	// exact command; none of them runs anything on the keypress alone.
	Rollback key.Binding
	SwitchTo key.Binding
	Delete   key.Binding
	GC       key.Binding

	// Rebuild pane. RebuildSwitch shares the `S` key with SwitchTo — they are
	// in different panes and both mean "activate this" — but it needs its own
	// binding rather than reusing that one, because the help text differs and
	// a footer reading "switch to selected" in a pane with no selection is
	// exactly the drift this file exists to prevent.
	Build         key.Binding
	RebuildSwitch key.Binding
	RebuildTest   key.Binding
	BootDefault   key.Binding
	Cancel        key.Binding
	OpenEditor    key.Binding

	// Search. `enter` rather than a letter, because in the search section every
	// letter is text you are typing — a letter binding there would be
	// unreachable by construction.
	Try key.Binding

	Confirm key.Binding
	Deny    key.Binding

	Help key.Binding
	Quit key.Binding
}

func DefaultKeyMap() KeyMap {
	return KeyMap{
		Up: key.NewBinding(
			key.WithKeys("up", "k"),
			key.WithHelp("↑/k", "up"),
		),
		Down: key.NewBinding(
			key.WithKeys("down", "j"),
			key.WithHelp("↓/j", "down"),
		),
		Top: key.NewBinding(
			key.WithKeys("home", "g"),
			key.WithHelp("g", "top"),
		),
		Bottom: key.NewBinding(
			key.WithKeys("end", "G"),
			key.WithHelp("G", "bottom"),
		),

		// enter diffs against the previous generation, which is "what did that
		// rebuild change" — the question actually being asked most of the time.
		Diff: key.NewBinding(
			key.WithKeys("enter"),
			key.WithHelp("enter", "diff vs previous"),
		),
		DiffCurrent: key.NewBinding(
			key.WithKeys("d"),
			key.WithHelp("d", "diff vs current"),
		),
		Mark: key.NewBinding(
			key.WithKeys(" "),
			key.WithHelp("space", "mark for diff"),
		),

		NextSection: key.NewBinding(
			key.WithKeys("tab"),
			key.WithHelp("tab", "section"),
		),
		PrevSection: key.NewBinding(
			key.WithKeys("shift+tab"),
			key.WithHelp("S-tab", "back a section"),
		),
		Back: key.NewBinding(
			key.WithKeys("esc"),
			key.WithHelp("esc", "back"),
		),

		// `s` again inside the store pane, where it is the only thing `s`
		// could sensibly mean.
		Scan: key.NewBinding(
			key.WithKeys("s"),
			key.WithHelp("s", "scan reclaimable"),
		),

		UpdateOne: key.NewBinding(
			key.WithKeys("u"),
			key.WithHelp("u", "update this input"),
		),
		UpdateAll: key.NewBinding(
			key.WithKeys("U"),
			key.WithHelp("U", "update all inputs"),
		),

		// Lower-case r rolls back one; upper-case S switches to the selected
		// generation. Deliberately different letters rather than r and Shift+r:
		// two activations that differ only by a modifier is how you activate
		// the wrong one.
		Rollback: key.NewBinding(
			key.WithKeys("r"),
			key.WithHelp("r", "roll back one"),
		),
		SwitchTo: key.NewBinding(
			key.WithKeys("S"),
			key.WithHelp("S", "switch to selected"),
		),
		Delete: key.NewBinding(
			key.WithKeys("x"),
			key.WithHelp("x", "delete selected"),
		),
		GC: key.NewBinding(
			key.WithKeys("X"),
			key.WithHelp("X", "collect garbage"),
		),

		Build: key.NewBinding(
			key.WithKeys("b"),
			key.WithHelp("b", "build"),
		),
		RebuildSwitch: key.NewBinding(
			key.WithKeys("S"),
			key.WithHelp("S", "switch (activate now)"),
		),
		// Uppercase like switch, because it is the same class of thing —
		// activation, needing sudo. The difference is that it leaves no boot
		// entry, so a configuration that breaks the desktop is undone by
		// rebooting rather than by finding a tty. That makes it the one to
		// reach for on a change that could take the session down.
		RebuildTest: key.NewBinding(
			key.WithKeys("T"),
			key.WithHelp("T", "test (no boot entry)"),
		),
		// `o` for boot, because `b` is build and the two are the pair most
		// worth not confusing: one changes nothing about the running system,
		// the other changes what the machine starts as.
		BootDefault: key.NewBinding(
			key.WithKeys("o"),
			key.WithHelp("o", "boot (next start)"),
		),
		Cancel: key.NewBinding(
			key.WithKeys("c"),
			key.WithHelp("c", "cancel build"),
		),
		OpenEditor: key.NewBinding(
			key.WithKeys("e"),
			key.WithHelp("e", "open the error"),
		),

		Try: key.NewBinding(
			key.WithKeys("enter"),
			key.WithHelp("enter", "try in a shell"),
		),

		// Confirmation is y only. Enter is deliberately NOT bound HERE: it is
		// the key most likely to be pressed by reflex, and a dialog that
		// activates a different system generation on a reflex keypress is a bad
		// dialog. That `enter` opens the confirmation elsewhere is the point —
		// it gets you to the question, never past it.
		Confirm: key.NewBinding(
			key.WithKeys("y"),
			key.WithHelp("y", "confirm"),
		),
		Deny: key.NewBinding(
			key.WithKeys("n", "esc"),
			key.WithHelp("n/esc", "cancel"),
		),

		Help: key.NewBinding(
			key.WithKeys("?"),
			key.WithHelp("?", "help"),
		),
		Quit: key.NewBinding(
			key.WithKeys("q", "ctrl+c"),
			key.WithHelp("q", "quit"),
		),
	}
}

// ShortHelp is what bubbles' help.Model expects when given the KeyMap
// directly. shortHelpFor is what the footer actually uses.
func (k KeyMap) ShortHelp() []key.Binding {
	return []key.Binding{k.NextSection, k.Up, k.Down, k.Help, k.Quit}
}

// shortHelpFor narrows the footer to the keys that do something where you are.
//
// A static footer is worse than it sounds: the rebuild section was advertising
// "enter diff vs previous", which does nothing there, while not mentioning `b`
// or `e`, which are the only two keys that do. Listing keys that are inert
// where they are shown trains people to ignore the footer.
//
// Tab leads everywhere, because moving between sections is the one thing that
// works identically no matter what is on screen.
func (k KeyMap) shortHelpFor(s section, o overlay) []key.Binding {
	switch o {
	case overlayDiff:
		return []key.Binding{k.Up, k.Down, k.Top, k.Bottom, k.Back, k.Help, k.Quit}
	case overlayUpdate:
		return []key.Binding{k.Up, k.Down, k.Confirm, k.Deny, k.Cancel, k.Quit}
	}

	switch s {
	case sectionInputs:
		return []key.Binding{k.NextSection, k.Up, k.Down, k.UpdateOne, k.UpdateAll, k.Help, k.Quit}
	case sectionStore:
		return []key.Binding{k.NextSection, k.Up, k.Down, k.Scan, k.GC, k.Help, k.Quit}
	case sectionRebuild:
		return []key.Binding{k.NextSection, k.Build, k.RebuildSwitch, k.RebuildTest, k.BootDefault, k.OpenEditor, k.Help, k.Quit}
	case sectionSearch:
		return []key.Binding{k.NextSection, k.Up, k.Down, k.Try, k.Help, k.Quit}
	default:
		return []key.Binding{k.NextSection, k.Up, k.Down, k.Diff, k.Rollback, k.Help, k.Quit}
	}
}

// FullHelp is the expanded view behind '?'.
func (k KeyMap) FullHelp() [][]key.Binding {
	return [][]key.Binding{
		{k.NextSection, k.PrevSection, k.Back},
		{k.Up, k.Down, k.Top, k.Bottom},
		{k.Diff, k.DiffCurrent, k.Mark},
		{k.Rollback, k.SwitchTo, k.Delete, k.GC},
		{k.Build, k.RebuildSwitch, k.RebuildTest, k.BootDefault, k.Cancel, k.OpenEditor},
		{k.UpdateOne, k.UpdateAll, k.Scan},
		{k.Try},
		{k.Help, k.Quit},
	}
}

// confirmHelp is the footer while a confirmation is open. The ordinary help
// would list keys that do nothing there, which is worse than no help.
func (k KeyMap) confirmHelp() []key.Binding {
	return []key.Binding{k.Confirm, k.Deny}
}
