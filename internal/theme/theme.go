// Package theme colours lazynix from the same palette as the rest of the
// desktop.
//
// The point is that this tool should not look like a tool that happens to run
// on the machine. nixconfig/palette.nix selects one scheme and stylix paints
// ~130 apps from it; a Go binary cannot import a .nix file, so the packaging
// step writes the palette out as JSON and this reads it back. Switching theme
// in nixconfig re-themes lazynix along with everything else.
//
// Resolution order, first hit wins:
//
//	$LAZYNIX_PALETTE                        — for development, and for trying a
//	                                          scheme without rebuilding
//	<dir of binary>/../share/lazynix/palette.json
//	                                        — where the derivation installs it
//	the built-in fallback below
//
// There is always a palette, so the UI is never unstyled.
package theme

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/charmbracelet/lipgloss"
)

// Palette is the base16 scheme. Field names match nixconfig/palette.nix, whose
// values are hex WITHOUT a leading '#'.
type Palette struct {
	Scheme string `json:"scheme"`

	Base00 string `json:"base00"` // background
	Base01 string `json:"base01"`
	Base02 string `json:"base02"` // selection background
	Base03 string `json:"base03"` // comments, muted text
	Base04 string `json:"base04"`
	Base05 string `json:"base05"` // default foreground
	Base06 string `json:"base06"`
	Base07 string `json:"base07"`

	Base08 string `json:"base08"` // red
	Base09 string `json:"base09"` // orange
	Base0A string `json:"base0A"` // yellow
	Base0B string `json:"base0B"` // green
	Base0C string `json:"base0C"` // teal
	Base0D string `json:"base0D"` // blue
	Base0E string `json:"base0E"` // magenta
	Base0F string `json:"base0F"` // brown
}

// fallback is Catppuccin Mocha, the scheme nixconfig ships with. Kept in the
// binary so that `go run` during development is styled with no setup at all.
//
// Note this is the CANONICAL base16 Catppuccin Mocha, matching what
// nixconfig/palettes/catppuccin-mocha.nix generates from base16-schemes — not
// the hand-tuned ramp that file used to carry.
var fallback = Palette{
	Scheme: "Catppuccin Mocha (built-in fallback)",
	Base00: "1e1e2e", Base01: "313244", Base02: "45475a", Base03: "6c7086",
	Base04: "a6adc8", Base05: "cdd6f4", Base06: "f5e0dc", Base07: "b4befe",
	Base08: "f38ba8", Base09: "fab387", Base0A: "f9e2af", Base0B: "a6e3a1",
	Base0C: "94e2d5", Base0D: "89b4fa", Base0E: "cba6f7", Base0F: "f2cdcd",
}

// Styles is everything the UI draws with, built once at startup.
type Styles struct {
	Palette Palette

	Title    lipgloss.Style
	Subtle   lipgloss.Style
	Normal   lipgloss.Style
	Selected lipgloss.Style

	Current lipgloss.Style // the active generation
	Booted  lipgloss.Style // the generation this boot came from

	Added   lipgloss.Style
	Removed lipgloss.Style
	Changed lipgloss.Style

	Good  lipgloss.Style
	Warn  lipgloss.Style
	Error lipgloss.Style

	Help lipgloss.Style
}

// Load resolves a palette and builds the styles from it, honouring NO_COLOR.
func Load() Styles {
	if NoColor() {
		return NewPlain(LoadPalette())
	}
	return New(LoadPalette())
}

// NoColor reports whether NO_COLOR is set to anything non-empty, per
// https://no-color.org — the presence of the variable is the signal, and any
// value other than the empty string counts.
//
// Handled here rather than left to the terminal library. Lip Gloss does degrade
// on its own, but it does so by detecting the terminal, which means the
// behaviour cannot be tested anywhere a terminal is absent — which is
// everywhere the tests run. An explicit check is one line and can be asserted.
func NoColor() bool { return os.Getenv("NO_COLOR") != "" }

// NewPlain builds a style set with no colour at all.
//
// Bold is kept. NO_COLOR is about colour specifically, and a list where the
// current generation is indistinguishable from the rest would be a worse
// answer to "do not use colour" than one that leans on weight instead. The
// markers in the generation list (●, ○) and the diff prefixes (+, -, ~) carry
// the same information without either.
func NewPlain(p Palette) Styles {
	plain := lipgloss.NewStyle()
	bold := lipgloss.NewStyle().Bold(true)

	return Styles{
		Palette: p,

		Title:    bold,
		Subtle:   plain,
		Normal:   plain,
		Selected: lipgloss.NewStyle().Reverse(true),

		Current: bold,
		Booted:  plain,

		Added:   plain,
		Removed: plain,
		Changed: plain,

		Good:  plain,
		Warn:  bold,
		Error: bold,

		Help: plain,
	}
}

// LoadPalette finds a palette by the resolution order documented above.
func LoadPalette() Palette {
	if p, ok := readPalette(os.Getenv("LAZYNIX_PALETTE")); ok {
		return p
	}
	if exe, err := os.Executable(); err == nil {
		beside := filepath.Join(filepath.Dir(exe), "..", "share", "lazynix", "palette.json")
		if p, ok := readPalette(beside); ok {
			return p
		}
	}
	return fallback
}

// readPalette is deliberately forgiving: a missing, unreadable or malformed
// palette falls through to the next candidate rather than failing. A colour
// scheme is not worth refusing to start over.
func readPalette(path string) (Palette, bool) {
	if path == "" {
		return Palette{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Palette{}, false
	}
	var p Palette
	if err := json.Unmarshal(data, &p); err != nil {
		return Palette{}, false
	}
	// A file that parsed but carries no background is not a palette — most
	// likely some other JSON that happened to be pointed at.
	if p.Base00 == "" {
		return Palette{}, false
	}
	return p, true
}

// New builds the style set. Any empty entry falls back to the built-in value
// for that slot, so a partial palette still produces a usable UI.
func New(p Palette) Styles {
	c := func(hex, alt string) lipgloss.Color {
		if hex == "" {
			hex = alt
		}
		return lipgloss.Color("#" + hex)
	}

	fg := c(p.Base05, fallback.Base05)
	muted := c(p.Base03, fallback.Base03)
	accent := c(p.Base0D, fallback.Base0D)
	green := c(p.Base0B, fallback.Base0B)
	red := c(p.Base08, fallback.Base08)
	yellow := c(p.Base0A, fallback.Base0A)
	mauve := c(p.Base0E, fallback.Base0E)
	selBg := c(p.Base02, fallback.Base02)

	return Styles{
		Palette: p,

		Title:    lipgloss.NewStyle().Foreground(accent).Bold(true),
		Subtle:   lipgloss.NewStyle().Foreground(muted),
		Normal:   lipgloss.NewStyle().Foreground(fg),
		Selected: lipgloss.NewStyle().Foreground(fg).Background(selBg).Bold(true),

		Current: lipgloss.NewStyle().Foreground(green).Bold(true),
		Booted:  lipgloss.NewStyle().Foreground(mauve),

		Added:   lipgloss.NewStyle().Foreground(green),
		Removed: lipgloss.NewStyle().Foreground(red),
		Changed: lipgloss.NewStyle().Foreground(yellow),

		Good:  lipgloss.NewStyle().Foreground(green),
		Warn:  lipgloss.NewStyle().Foreground(yellow),
		Error: lipgloss.NewStyle().Foreground(red).Bold(true),

		Help: lipgloss.NewStyle().Foreground(muted),
	}
}
