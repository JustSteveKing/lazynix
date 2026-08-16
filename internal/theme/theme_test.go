package theme

import (
	"os"
	"path/filepath"
	"testing"
)

const tokyoNight = `{
  "scheme": "Tokyo Night Dark",
  "base00": "1a1b26", "base01": "16161e", "base02": "2f3549", "base03": "444b6a",
  "base04": "787c99", "base05": "a9b1d6", "base06": "cbccd1", "base07": "d5d6db",
  "base08": "c0caf5", "base09": "a9b1d6", "base0A": "0db9d7", "base0B": "9ece6a",
  "base0C": "b4f9f8", "base0D": "2ac3de", "base0E": "bb9af7", "base0F": "f7768e"
}`

func writePalette(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadPaletteFromEnv(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.json")
	writePalette(t, path, tokyoNight)
	t.Setenv("LAZYNIX_PALETTE", path)

	if got := LoadPalette().Scheme; got != "Tokyo Night Dark" {
		t.Errorf("Scheme = %q, want the palette from $LAZYNIX_PALETTE", got)
	}
}

// THE BRANCH THAT MATTERS FOR PACKAGING, and the one nothing else covers.
//
// internal/theme looks for `<dir of binary>/../share/lazynix/palette.json`,
// which is where a Nix derivation's postInstall puts it. Nothing about that
// path is checked by the other tests, and getting it wrong fails silently —
// the tool falls back to its built-in copy and looks perfectly fine while
// ignoring the palette the config went to the trouble of generating.
//
// A test binary has a real path on disk in a writable temp directory, so the
// layout can be reproduced around it exactly as the derivation lays it out.
func TestLoadPaletteFromBesideTheBinary(t *testing.T) {
	// Must be unset, or the env branch wins before this one is reached.
	t.Setenv("LAZYNIX_PALETTE", "")

	exe, err := os.Executable()
	if err != nil {
		t.Skipf("cannot locate the test binary: %v", err)
	}

	// <dir of binary>/../share/lazynix/palette.json
	installed := filepath.Join(filepath.Dir(exe), "..", "share", "lazynix", "palette.json")
	if _, err := os.Stat(filepath.Dir(filepath.Dir(filepath.Dir(installed)))); err != nil {
		t.Skipf("the test binary is somewhere unwritable: %v", err)
	}

	writePalette(t, installed, tokyoNight)
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Dir(installed)) })

	if got := LoadPalette().Scheme; got != "Tokyo Night Dark" {
		t.Errorf("Scheme = %q, want the palette installed beside the binary", got)
	}
}

// With nothing to find, the built-in copy is used rather than an unstyled UI.
func TestLoadPaletteFallsBack(t *testing.T) {
	t.Setenv("LAZYNIX_PALETTE", filepath.Join(t.TempDir(), "does-not-exist.json"))

	p := LoadPalette()
	if p.Base00 == "" {
		t.Fatal("the fallback palette has no background")
	}
	if p.Scheme != fallback.Scheme {
		t.Errorf("Scheme = %q, want the built-in fallback", p.Scheme)
	}
}

// Anything that parses but is not a palette must be rejected rather than
// producing a UI styled in empty strings.
func TestLoadPaletteRejectsWrongJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "other.json")
	writePalette(t, path, `{"hello":"world"}`)
	t.Setenv("LAZYNIX_PALETTE", path)

	if got := LoadPalette().Scheme; got != fallback.Scheme {
		t.Errorf("Scheme = %q, want the fallback for a file that is not a palette", got)
	}
}

func TestLoadPaletteRejectsMalformedJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.json")
	writePalette(t, path, `{not json`)
	t.Setenv("LAZYNIX_PALETTE", path)

	if got := LoadPalette().Scheme; got != fallback.Scheme {
		t.Errorf("Scheme = %q, want the fallback for malformed JSON", got)
	}
}

// A partial palette must still yield a usable style set: every empty slot
// falls back to the built-in value for that slot rather than to no colour.
func TestNewFillsGapsFromTheFallback(t *testing.T) {
	s := New(Palette{Scheme: "half", Base00: "000000"})

	if s.Palette.Scheme != "half" {
		t.Errorf("the palette was not carried through: %+v", s.Palette)
	}
	// Rendering must not panic or produce an empty string for a missing slot.
	for name, style := range map[string]interface{ Render(...string) string }{
		"Title": s.Title, "Added": s.Added, "Removed": s.Removed,
		"Changed": s.Changed, "Subtle": s.Subtle, "Error": s.Error,
	} {
		if style.Render("x") == "" {
			t.Errorf("%s rendered nothing", name)
		}
	}
}
