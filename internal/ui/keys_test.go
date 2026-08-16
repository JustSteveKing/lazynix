package ui

import (
	"testing"

	"github.com/charmbracelet/bubbles/key"
)

// The footer must only advertise keys that do something where they are shown.
// A section listing an inert binding trains people to stop reading the footer,
// which is the only discovery surface a TUI has.
func TestShortHelpMatchesTheSection(t *testing.T) {
	k := DefaultKeyMap()

	for _, tc := range []struct {
		name    string
		section section
		overlay overlay
		want    []key.Binding
		notWant []key.Binding
	}{
		{
			name:    "generations",
			section: sectionGenerations,
			want:    []key.Binding{k.Diff, k.Rollback},
			notWant: []key.Binding{k.Build, k.OpenEditor, k.Scan},
		},
		{
			name:    "inputs",
			section: sectionInputs,
			want:    []key.Binding{k.UpdateOne, k.UpdateAll},
			notWant: []key.Binding{k.Build, k.DiffCurrent, k.Scan},
		},
		{
			name:    "store",
			section: sectionStore,
			want:    []key.Binding{k.Scan, k.GC},
			notWant: []key.Binding{k.Build, k.Diff, k.UpdateAll},
		},
		{
			name:    "rebuild",
			section: sectionRebuild,
			want:    []key.Binding{k.Build, k.OpenEditor},
			notWant: []key.Binding{k.Diff, k.DiffCurrent, k.Scan},
		},
		{
			name:    "diff overlay",
			section: sectionGenerations,
			overlay: overlayDiff,
			want:    []key.Binding{k.Up, k.Down, k.Back},
			notWant: []key.Binding{k.Build, k.Diff, k.Rollback},
		},
		{
			name:    "update overlay",
			section: sectionInputs,
			overlay: overlayUpdate,
			want:    []key.Binding{k.Confirm, k.Deny},
			notWant: []key.Binding{k.Build, k.UpdateAll, k.Diff},
		},
	} {
		got := k.shortHelpFor(tc.section, tc.overlay)

		for _, w := range tc.want {
			if !containsBinding(got, w) {
				t.Errorf("%s footer is missing %q", tc.name, w.Help().Key)
			}
		}
		for _, n := range tc.notWant {
			if containsBinding(got, n) {
				t.Errorf("%s footer advertises %q, which does nothing there",
					tc.name, n.Help().Key)
			}
		}

		// Quit must be reachable and documented from everywhere.
		if !containsBinding(got, k.Quit) {
			t.Errorf("%s footer does not mention quit", tc.name)
		}
	}
}

// Tab is the one key that works identically no matter what is on screen, so
// every section footer leads with it. The overlays are the exception: while a
// diff or an update preview is open, esc and keep-or-revert are what to press.
func TestTabIsAdvertisedInEverySection(t *testing.T) {
	k := DefaultKeyMap()

	for s := section(0); s < sectionCount; s++ {
		if !containsBinding(k.shortHelpFor(s, overlayNone), k.NextSection) {
			t.Errorf("%v footer does not mention tab", s)
		}
	}
}

// Every section must have a name, since the sidebar renders one for each.
func TestEverySectionIsNamed(t *testing.T) {
	for s := section(0); s < sectionCount; s++ {
		if s.String() == "" {
			t.Errorf("section %d has no name", s)
		}
	}
}

// Every binding in the full help must have a description, or the '?' view
// renders blank rows.
func TestAllBindingsAreDocumented(t *testing.T) {
	for _, group := range DefaultKeyMap().FullHelp() {
		for _, b := range group {
			if b.Help().Key == "" || b.Help().Desc == "" {
				t.Errorf("binding %v has no help text", b.Keys())
			}
		}
	}
}

// Enter must not be bound to anything that mutates the system. It is the
// reflex key, and the confirmation deliberately does not accept it.
func TestEnterIsNotBoundToAMutatingAction(t *testing.T) {
	k := DefaultKeyMap()

	for _, b := range []key.Binding{k.Confirm, k.Rollback, k.SwitchTo, k.Delete, k.GC} {
		for _, s := range b.Keys() {
			if s == "enter" {
				t.Errorf("%q is bound to enter", b.Help().Desc)
			}
		}
	}
}

func containsBinding(set []key.Binding, want key.Binding) bool {
	for _, b := range set {
		if b.Help().Key == want.Help().Key && b.Help().Desc == want.Help().Desc {
			return true
		}
	}
	return false
}
