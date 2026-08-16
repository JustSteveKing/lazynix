package ui

import (
	"testing"
	"unicode/utf8"
)

// Columns are counted in runes because the characters these panes are full of
// are not one byte each — `…` and `—` are three apiece, `·` is two. Padding to
// a byte width leaves such a field two columns short, which is what the store
// pane's size column looked like before this.
func TestPadCountsRunesNotBytes(t *testing.T) {
	for _, s := range []string{"…", "—", "·", "4.2 GiB", "", "ab"} {
		got := pad(s, 12)
		if n := utf8.RuneCountInString(got); n != 12 {
			t.Errorf("pad(%q, 12) is %d columns wide, want 12", s, n)
		}
	}

	// Already at or over width: left alone rather than truncated.
	if got := pad("exactly12chr", 12); got != "exactly12chr" {
		t.Errorf("pad widened a full field: %q", got)
	}
	if got := pad("longer than the width", 5); got != "longer than the width" {
		t.Errorf("pad truncated: %q", got)
	}
}

func TestTruncateCountsRunes(t *testing.T) {
	// A string of multi-byte runes must be cut by runes, not bytes — cutting
	// mid-rune would produce mojibake.
	const dots = "…………………………"
	got := truncate(dots, 5)
	if n := utf8.RuneCountInString(got); n != 5 {
		t.Errorf("truncate to 5 gave %d runes: %q", n, got)
	}
	if !utf8.ValidString(got) {
		t.Errorf("truncate produced invalid UTF-8: %q", got)
	}

	if got := truncate("short", 20); got != "short" {
		t.Errorf("truncate shortened a string that fits: %q", got)
	}
	if got := truncate("abcdef", 3); got != "ab…" {
		t.Errorf("truncate(abcdef, 3) = %q, want ab…", got)
	}
	if got := truncate("abc", 1); got != "…" {
		t.Errorf("truncate to 1 = %q", got)
	}
	if got := truncate("abc", 0); got != "" {
		t.Errorf("truncate to 0 = %q", got)
	}
}
