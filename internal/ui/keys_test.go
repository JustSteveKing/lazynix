package ui

import (
	"testing"

	"github.com/charmbracelet/bubbles/key"
)

// The footer must only advertise keys that do something where they are shown.
// A pane listing an inert binding trains people to stop reading the footer,
// which is the only discovery surface a TUI has.
func TestShortHelpMatchesThePane(t *testing.T) {
	k := DefaultKeyMap()

	for _, tc := range []struct {
		pane    pane
		want    []key.Binding
		notWant []key.Binding
	}{
		{
			pane:    paneRebuild,
			want:    []key.Binding{k.Build, k.OpenEditor},
			notWant: []key.Binding{k.Diff, k.DiffCurrent, k.Mark},
		},
		{
			pane:    paneDiff,
			want:    []key.Binding{k.Up, k.Down, k.Back},
			notWant: []key.Binding{k.Build, k.Diff},
		},
		{
			// The inputs pane advertises what you came here to do — update —
			// rather than `i`, which merely toggles back and which `esc`
			// already covers.
			pane:    paneInputs,
			want:    []key.Binding{k.UpdateOne, k.UpdateAll, k.Back},
			notWant: []key.Binding{k.Build, k.DiffCurrent},
		},
		{
			pane:    paneUpdate,
			want:    []key.Binding{k.Confirm, k.Deny},
			notWant: []key.Binding{k.Diff, k.Build, k.UpdateAll},
		},
		{
			pane:    paneGenerations,
			want:    []key.Binding{k.Diff, k.Rollback},
			notWant: []key.Binding{k.Build, k.OpenEditor},
		},
	} {
		got := k.shortHelpFor(tc.pane)

		for _, w := range tc.want {
			if !containsBinding(got, w) {
				t.Errorf("pane %d footer is missing %q", tc.pane, w.Help().Key)
			}
		}
		for _, n := range tc.notWant {
			if containsBinding(got, n) {
				t.Errorf("pane %d footer advertises %q, which does nothing there",
					tc.pane, n.Help().Key)
			}
		}

		// Quit must be reachable from everywhere, and documented everywhere.
		if !containsBinding(got, k.Quit) {
			t.Errorf("pane %d footer does not mention quit", tc.pane)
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
