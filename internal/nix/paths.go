package nix

import (
	"regexp"
	"strconv"
	"strings"
)

// A flake with a git source is COPIED INTO THE STORE before evaluation, so
// every position in an error message names a path that does not exist in the
// working tree:
//
//	error: attribute 'wtype' missing
//	  at /nix/store/ywgivi5s23snzrzlqdkjvgygdj94f5n7-source/users/features/desktop.nix:12:5
//
// Opening that in an editor gets you a read-only copy in the store, edits to
// which are either impossible or silently thrown away on the next build. It is
// the single most annoying thing about reading nix errors, and it is entirely
// mechanical to undo: strip the store prefix and join the remainder onto the
// real flake root.
var storeSourceRe = regexp.MustCompile(`/nix/store/[a-z0-9]{32}-source/`)

// RewriteStorePaths replaces every `/nix/store/<hash>-source/` prefix with the
// given flake root, so positions in the text point at editable files.
//
// Only `-source` paths are rewritten. A path into an actual package —
// /nix/store/<hash>-niri-26.04/… — is genuinely a store path and must be left
// alone; rewriting it would invent a file in the config that does not exist.
func RewriteStorePaths(text, flakeRoot string) string {
	root := strings.TrimSuffix(flakeRoot, "/") + "/"
	return storeSourceRe.ReplaceAllString(text, root)
}

// Position is a file location parsed out of an error message.
type Position struct {
	File string
	Line int
	Col  int
}

// EditorArg renders the position the way editors take it on the command line:
// file:line:col. zeditor, code and vim -g all accept this form.
func (p Position) EditorArg() string {
	s := p.File
	if p.Line > 0 {
		s += ":" + strconv.Itoa(p.Line)
		if p.Col > 0 {
			s += ":" + strconv.Itoa(p.Col)
		}
	}
	return s
}

// positionRe matches the `at <file>:<line>:<col>` that nix appends to an error.
// The column is optional because not every diagnostic carries one.
var positionRe = regexp.MustCompile(`(?m)at (/[^\s:]+\.nix):(\d+)(?::(\d+))?`)

// FindPositions extracts every file position in some error output, in the order
// they appear. Callers should run the text through RewriteStorePaths first, so
// the positions land on real files.
//
// The order matters: nix prints the innermost failure first and then unwinds
// through the trace, so the first position is the one to open.
func FindPositions(text string) []Position {
	matches := positionRe.FindAllStringSubmatch(text, -1)
	out := make([]Position, 0, len(matches))

	for _, m := range matches {
		p := Position{File: m[1]}
		if n, err := strconv.Atoi(m[2]); err == nil {
			p.Line = n
		}
		if len(m) > 3 && m[3] != "" {
			if n, err := strconv.Atoi(m[3]); err == nil {
				p.Col = n
			}
		}
		out = append(out, p)
	}

	return out
}

// FirstError returns the first `error:` line and everything after it, which is
// nix's actual complaint. Everything before is progress output that is noise
// once the build has failed.
func FirstError(text string) string {
	i := strings.Index(text, "error:")
	if i < 0 {
		return ""
	}
	return strings.TrimSpace(text[i:])
}
