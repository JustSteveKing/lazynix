package nix

import "testing"

// Lines captured verbatim from `nixos-rebuild build --log-format internal-json`
// and `nix eval --log-format internal-json` on a real failure. Hand-written
// fixtures would have missed two things these carry: the ANSI escapes nix
// embeds inside the JSON payload, and the null file/line/column fields on an
// error that has no position.
const (
	lineWrapperOutput = `building the system configuration...`
	lineStartEval     = `@nix {"action":"start","id":4402865464410112,"level":4,"parent":0,"text":"evaluating derivation 'git+file:///home/steve/nixconfig#nixosConfigurations.\"framework\"'","type":0}`
	lineWarnDirty     = `@nix {"action":"msg","level":1,"msg":"\u001b[35;1mwarning:\u001b[0m Git tree '/home/steve/nixconfig' is dirty"}`
	lineStop          = `@nix {"action":"stop","id":4402865464410112}`
	lineStartBuilds   = `@nix {"action":"start","id":900,"level":0,"parent":0,"text":"","type":104}`
	lineStartCopy     = `@nix {"action":"start","id":901,"level":0,"parent":0,"text":"","type":103}`
	lineBuildProgress = `@nix {"action":"result","fields":[3,47,2,0],"id":900,"type":105}`
	lineCopyProgress  = `@nix {"action":"result","fields":[10,120,0,0],"id":901,"type":105}`
	lineSetExpected   = `@nix {"action":"result","fields":[104,47],"id":900,"type":106}`
	lineStartOneBuild = `@nix {"action":"start","id":902,"level":0,"parent":900,"text":"building '/nix/store/abc-hello-1.0.drv'","type":105}`
	lineErrorNoPos    = `@nix {"action":"msg","column":null,"file":null,"level":0,"line":null,"msg":"\u001b[31;1merror:\u001b[0m flake does not provide attribute \u001b[35;1m'nope'\u001b[0m"}`
	lineErrorWithPos  = `@nix {"action":"msg","column":5,"file":"/nix/store/ywgivi5s23snzrzlqdkjvgygdj94f5n7-source/users/features/desktop.nix","level":0,"line":12,"msg":"\u001b[31;1merror:\u001b[0m undefined variable \u001b[35;1m'wtype'\u001b[0m"}`
	lineGarbage       = `@nix {this is not json`
)

// Anything nix did not write stays as it is. nixos-rebuild prints its own
// progress outside the protocol and dropping it would lose the only clue about
// which phase a run is in.
func TestParsePassesThroughNonProtocolLines(t *testing.T) {
	ev := NewLogParser().Parse(lineWrapperOutput)
	if ev.Text != lineWrapperOutput {
		t.Errorf("Text = %q, want the line unchanged", ev.Text)
	}
}

// A line that claims to be protocol but is not parseable must still be shown.
// A parser that silently drops what it cannot read is how output goes missing
// with nothing to explain it.
func TestParseKeepsUnparseableProtocolLines(t *testing.T) {
	ev := NewLogParser().Parse(lineGarbage)
	if ev.Text != lineGarbage {
		t.Errorf("Text = %q, want the raw line", ev.Text)
	}
}

// nix colours its messages even under internal-json, so anything taken from a
// msg payload has to be cleaned before something else applies its own styling.
func TestParseStripsANSIFromMessages(t *testing.T) {
	ev := NewLogParser().Parse(lineWarnDirty)

	want := "warning: Git tree '/home/steve/nixconfig' is dirty"
	if ev.Text != want {
		t.Errorf("Text = %q, want %q", ev.Text, want)
	}
	if ev.Position != nil {
		t.Errorf("a warning with no position produced one: %+v", ev.Position)
	}
}

// The reason for parsing JSON at all: positions arrive as fields, so there is
// no regex and no ambiguity about which colon is the line number.
func TestParseExtractsStructuredPositions(t *testing.T) {
	ev := NewLogParser().Parse(lineErrorWithPos)

	if ev.Position == nil {
		t.Fatal("no position extracted from an error that carried one")
	}
	if ev.Position.Line != 12 || ev.Position.Col != 5 {
		t.Errorf("position = %+v, want line 12 col 5", ev.Position)
	}
	if got := RewriteStorePaths(ev.Position.File, "/home/steve/nixconfig"); got !=
		"/home/steve/nixconfig/users/features/desktop.nix" {
		t.Errorf("rewritten file = %q", got)
	}
	if ev.Text != "error: undefined variable 'wtype'" {
		t.Errorf("Text = %q", ev.Text)
	}
}

// Null position fields must not become a position at 0:0, which would send the
// editor to the top of a file it has no reason to open.
func TestParseIgnoresNullPositions(t *testing.T) {
	ev := NewLogParser().Parse(lineErrorNoPos)

	if ev.Position != nil {
		t.Errorf("a null position became %+v", ev.Position)
	}
	if ev.Text == "" {
		t.Error("the error text was dropped")
	}
}

// Progress is reported against an activity id whose type was only stated when
// it started. A parser that does not remember cannot tell builds from
// downloads.
func TestProgressNeedsTheActivityType(t *testing.T) {
	p := NewLogParser()

	// A progress result for an id we never saw start must be ignored rather
	// than guessed at.
	p.Parse(lineBuildProgress)
	if got := p.Progress(); got.BuildsExpected != 0 {
		t.Errorf("progress accepted for an unknown activity: %+v", got)
	}

	p.Parse(lineStartBuilds)
	p.Parse(lineStartCopy)

	if ev := p.Parse(lineBuildProgress); !ev.ProgressChanged {
		t.Error("a build progress result did not report a change")
	}
	if ev := p.Parse(lineCopyProgress); !ev.ProgressChanged {
		t.Error("a copy progress result did not report a change")
	}

	got := p.Progress()
	if got.BuildsDone != 3 || got.BuildsExpected != 47 || got.BuildsRunning != 2 {
		t.Errorf("builds = %d/%d running %d, want 3/47 running 2",
			got.BuildsDone, got.BuildsExpected, got.BuildsRunning)
	}
	if got.DownloadsDone != 10 || got.DownloadsExpected != 120 {
		t.Errorf("downloads = %d/%d, want 10/120", got.DownloadsDone, got.DownloadsExpected)
	}
	if !got.Active() {
		t.Error("Active() is false with work outstanding")
	}
}

func TestSetExpected(t *testing.T) {
	p := NewLogParser()
	p.Parse(lineStartBuilds)
	p.Parse(lineSetExpected)

	if got := p.Progress().BuildsExpected; got != 47 {
		t.Errorf("BuildsExpected = %d, want 47", got)
	}
}

// The current derivation comes from an individual build activity starting.
func TestCurrentDerivation(t *testing.T) {
	p := NewLogParser()
	p.Parse(lineStartBuilds)
	p.Parse(lineStartOneBuild)

	if got := p.Progress().Current; got != "building '/nix/store/abc-hello-1.0.drv'" {
		t.Errorf("Current = %q", got)
	}
}

// A fully cached rebuild starts no build activity, and rendering "0 of 0" for
// it would be worse than rendering nothing.
func TestProgressInactiveWhenNothingHappened(t *testing.T) {
	p := NewLogParser()
	p.Parse(lineStartEval)
	p.Parse(lineStop)

	if p.Progress().Active() {
		t.Errorf("Active() is true with nothing to report: %+v", p.Progress())
	}
}

// Stopping a build activity must decrement the running count rather than let it
// climb for the whole run.
func TestRunningCountIsBalanced(t *testing.T) {
	p := NewLogParser()
	p.Parse(lineStartBuilds)
	p.Parse(lineStartOneBuild)

	if got := p.Progress().BuildsRunning; got != 1 {
		t.Fatalf("BuildsRunning = %d after one start, want 1", got)
	}

	p.Parse(`@nix {"action":"stop","id":902}`)
	if got := p.Progress().BuildsRunning; got != 0 {
		t.Errorf("BuildsRunning = %d after the matching stop, want 0", got)
	}

	// An unmatched stop must not drive it negative.
	p.Parse(`@nix {"action":"stop","id":902}`)
	if got := p.Progress().BuildsRunning; got < 0 {
		t.Errorf("BuildsRunning went negative: %d", got)
	}
}

func TestStripANSI(t *testing.T) {
	cases := map[string]string{
		"\u001b[31;1merror:\u001b[0m boom": "error: boom",
		"plain":                            "plain",
		"":                                 "",
	}
	for in, want := range cases {
		if got := StripANSI(in); got != want {
			t.Errorf("StripANSI(%q) = %q, want %q", in, got, want)
		}
	}
}
