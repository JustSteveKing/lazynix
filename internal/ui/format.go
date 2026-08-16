package ui

import (
	"fmt"
	"math"
	"time"
	"unicode/utf8"
)

// humanBytes renders a size the way a person reads it. Binary units, because
// nix reports narSize in bytes and every other nix tool (including
// `nix store diff-closures`) uses MiB/GiB.
func humanBytes(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}

	const unit = 1024
	if n < unit {
		return sign(neg) + fmt.Sprintf("%d B", n)
	}

	div, exp := int64(unit), 0
	for v := n / unit; v >= unit && exp < 4; v /= unit {
		div *= unit
		exp++
	}

	value := float64(n) / float64(div)
	// One decimal below 10, none above — "9.4 MiB" and "412 MiB" both read
	// better than the alternative.
	format := "%.0f %s"
	if value < 10 {
		format = "%.1f %s"
	}
	return sign(neg) + fmt.Sprintf(format, value, [...]string{"KiB", "MiB", "GiB", "TiB", "PiB"}[exp])
}

// signedBytes always carries an explicit sign, for deltas where "no change"
// and "smaller" have to be distinguishable at a glance.
func signedBytes(n int64) string {
	if n > 0 {
		return "+" + humanBytes(n)
	}
	return humanBytes(n)
}

func sign(neg bool) string {
	if neg {
		return "-"
	}
	return ""
}

// humanAge renders a duration as an approximate age: "3m", "5h", "12d".
//
// Deliberately coarse. The exact timestamp is shown alongside where it matters;
// this column exists to make "which of these is stale" answerable by scanning,
// and a precise figure would be harder to scan, not easier.
func humanAge(d time.Duration) string {
	if d <= 0 {
		return "—"
	}
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	case d < 365*24*time.Hour:
		return fmt.Sprintf("%dd", int(math.Round(d.Hours()/24)))
	default:
		return fmt.Sprintf("%.1fy", d.Hours()/24/365)
	}
}

// timeSince is time.Since with a zero-time guard. A generation whose date
// failed to parse must not be reported as fifty-six years old.
func timeSince(t time.Time) time.Duration {
	if t.IsZero() {
		return 0
	}
	return time.Since(t)
}

// shortDate is the absolute stamp shown beside the age.
func shortDate(t time.Time) string {
	if t.IsZero() {
		return "unknown"
	}
	return t.Format("2 Jan 15:04")
}

// COLUMNS ARE COUNTED IN RUNES, NOT BYTES.
//
// len() counts bytes, and the characters these columns are full of are not one
// byte each: `…` and `—` are three apiece, `·` is two. Padding a field
// containing one to a byte width leaves it two columns short, which is exactly
// what the store pane's size column looked like — every unmeasured row sitting
// two characters left of every measured one.
//
// Rune counting is right for the characters actually used here. It is not a
// general display-width function: a CJK character or an emoji occupies two
// columns and counts as one rune, so a column that could contain either would
// need something like go-runewidth. None does.

// truncate cuts a string to width, marking the cut so a clipped value is never
// mistaken for a complete one.
func truncate(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= width {
		return s
	}
	if width == 1 {
		return "…"
	}

	runes := []rune(s)
	return string(runes[:width-1]) + "…"
}

// pad right-fills to width for column alignment.
func pad(s string, width int) string {
	for n := utf8.RuneCountInString(s); n < width; n++ {
		s += " "
	}
	return s
}
