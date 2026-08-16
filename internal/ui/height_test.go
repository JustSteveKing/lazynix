package ui

import (
	"strings"
	"testing"
)

// The frame must fit the terminal vertically, or the header scrolls off.
func TestFrameFitsTheTerminalHeight(t *testing.T) {
	for _, size := range []struct{ w, h int }{{1160 / 9, 24}, {110, 20}, {110, 40}, {90, 12}} {
		m := framed(t, size.w, size.h)
		for _, s := range []section{sectionGenerations, sectionStore, sectionInputs} {
			m.section = s
			if n := strings.Count(m.View(), "\n") + 1; n > size.h {
				t.Errorf("%dx%d %v: %d lines, over %d", size.w, size.h, s, n, size.h)
			}
		}
	}
}
