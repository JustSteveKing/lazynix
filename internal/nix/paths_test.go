package nix

import "testing"

// The real shape of a nix eval failure against a dirty git flake.
const sampleError = `warning: Git tree '/home/steve/nixconfig' is dirty
error:
       … while calling the 'head' builtin

       at /nix/store/ywgivi5s23snzrzlqdkjvgygdj94f5n7-source/users/features/desktop.nix:12:5:

       error: attribute 'wtype' missing
       at /nix/store/ywgivi5s23snzrzlqdkjvgygdj94f5n7-source/users/features/menu.nix:44:9
`

func TestRewriteStorePaths(t *testing.T) {
	got := RewriteStorePaths(sampleError, "/home/steve/nixconfig")

	if want := "/home/steve/nixconfig/users/features/desktop.nix:12:5"; !contains(got, want) {
		t.Errorf("expected rewritten path %q in:\n%s", want, got)
	}
	if contains(got, "/nix/store/") {
		t.Errorf("store path survived the rewrite:\n%s", got)
	}

	// A trailing slash on the root must not produce a doubled separator.
	if withSlash := RewriteStorePaths(sampleError, "/home/steve/nixconfig/"); contains(withSlash, "nixconfig//") {
		t.Errorf("doubled separator:\n%s", withSlash)
	}
}

// A path into a real package is not a source path and must survive untouched —
// rewriting it would invent a file in the config that does not exist.
func TestRewriteLeavesPackagePathsAlone(t *testing.T) {
	in := "at /nix/store/w1wbw3s7f74kqh7jjn7k9j88n1qfzrhw-niri-26.04/share/foo.nix:3:1"
	if got := RewriteStorePaths(in, "/home/steve/nixconfig"); got != in {
		t.Errorf("package path was rewritten:\n got  %s\n want %s", got, in)
	}
}

func TestFindPositions(t *testing.T) {
	positions := FindPositions(RewriteStorePaths(sampleError, "/home/steve/nixconfig"))

	if len(positions) != 2 {
		t.Fatalf("expected 2 positions, got %d: %+v", len(positions), positions)
	}

	// Innermost first: that is the one worth opening.
	first := positions[0]
	if first.File != "/home/steve/nixconfig/users/features/desktop.nix" || first.Line != 12 || first.Col != 5 {
		t.Errorf("first position wrong: %+v", first)
	}
	if got, want := first.EditorArg(), "/home/steve/nixconfig/users/features/desktop.nix:12:5"; got != want {
		t.Errorf("EditorArg() = %q, want %q", got, want)
	}

	// The second has no trailing colon-column in the source text.
	if second := positions[1]; second.Line != 44 || second.Col != 9 {
		t.Errorf("second position wrong: %+v", second)
	}
}

func TestFirstError(t *testing.T) {
	got := FirstError(sampleError)
	if got == "" {
		t.Fatal("FirstError found nothing")
	}
	if contains(got, "Git tree") {
		t.Errorf("FirstError kept the preamble:\n%s", got)
	}
	if FirstError("no problem here") != "" {
		t.Error("FirstError invented an error where there was none")
	}
}

func contains(haystack, needle string) bool {
	return len(needle) > 0 && len(haystack) >= len(needle) && indexOf(haystack, needle) >= 0
}

func indexOf(h, n string) int {
	for i := 0; i+len(n) <= len(h); i++ {
		if h[i:i+len(n)] == n {
			return i
		}
	}
	return -1
}
