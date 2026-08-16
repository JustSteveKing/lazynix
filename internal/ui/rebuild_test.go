package ui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/JustSteveKing/lazynix/internal/nix"
)

// A real nixos-rebuild failure, captured shape and all: the position lines sit
// several lines away from the `error:` itself and name a store path, because
// the flake source is copied into the store before evaluation.
const failedBuild = `warning: Git tree '/home/steve/nixconfig' is dirty
evaluating derivation 'git+file:///home/steve/nixconfig#nixosConfigurations.framework'
error:
       … while evaluating the attribute 'home.packages'

       at /nix/store/ywgivi5s23snzrzlqdkjvgygdj94f5n7-source/users/features/desktop.nix:12:5:

       error: undefined variable 'wtype'
`

func failedModel(t *testing.T) Model {
	t.Helper()

	m := newTestModel(t, 100, 30)
	m = send(t, m, targetMsg{target: flakeTarget()})
	m.section, m.overlay = sectionRebuild, overlayNone
	m = send(t, m, rebuildDoneMsg(nix.RebuildResult{
		Kind:   nix.RebuildBuild,
		Err:    context.DeadlineExceeded, // any non-nil error marks it failed
		Output: failedBuild,
	}))
	return m
}

func TestRebuildPaneShowsCommandBeforeRunning(t *testing.T) {
	m := newTestModel(t, 100, 30)
	m = send(t, m, targetMsg{target: flakeTarget()})
	m.section, m.overlay = sectionRebuild, overlayNone

	out := m.View()
	if !strings.Contains(out, "nixos-rebuild build") {
		t.Errorf("the pane does not show what it will run:\n%s", out)
	}
	if strings.Contains(out, "sudo") {
		t.Errorf("build should not be shown as privileged:\n%s", out)
	}
}

// A failure must surface the error itself, not the several thousand lines of
// progress output that preceded it.
func TestRebuildPaneExtractsTheError(t *testing.T) {
	out := failedModel(t).View()

	if !strings.Contains(out, "failed") {
		t.Errorf("failure not reported:\n%s", out)
	}
	if !strings.Contains(out, "undefined variable 'wtype'") {
		t.Errorf("the actual error is missing:\n%s", out)
	}

	// The whole point of the rewriting: the position must name the worktree,
	// not the read-only copy in the store.
	if strings.Contains(out, "/nix/store/") {
		t.Errorf("a store path survived into the rendered error:\n%s", out)
	}
	if !strings.Contains(out, "/home/steve/nixconfig/users/features/desktop.nix") {
		t.Errorf("the rewritten position is missing:\n%s", out)
	}

	// The preamble is noise once it has failed.
	if strings.Contains(out, "Git tree") {
		t.Errorf("the pre-error preamble was kept:\n%s", out)
	}
}

// `e` opens the innermost position. Verified through the same rewriting the
// view uses, since an editor argument pointing into the store would open a
// read-only copy whose edits go nowhere.
func TestOpenEditorTargetsTheWorktree(t *testing.T) {
	m := failedModel(t)

	positions := nix.FindPositions(nix.RewriteStorePaths(m.rebuildResult.Output, m.flakeDir))
	if len(positions) == 0 {
		t.Fatal("no positions found in the failure")
	}

	got := positions[0].EditorArg()
	want := "/home/steve/nixconfig/users/features/desktop.nix:12:5"
	if got != want {
		t.Errorf("editor target = %q, want %q", got, want)
	}

	// The command itself must be constructible without panicking on a model
	// that has a failure but no editor configured oddly.
	if cmd := m.openFirstError(); cmd == nil {
		t.Error("openFirstError returned no command for a failed build")
	}
}

// A successful build must not offer an error to open.
func TestOpenEditorDoesNothingOnSuccess(t *testing.T) {
	m := newTestModel(t, 100, 30)
	m = send(t, m, rebuildDoneMsg(nix.RebuildResult{Kind: nix.RebuildBuild}))

	if m.openFirstError() != nil {
		t.Error("an editor was offered for a build that succeeded")
	}
	if !strings.Contains(func() string { m.section, m.overlay = sectionRebuild, overlayNone; return m.View() }(), "built") {
		t.Error("success not reported")
	}
}

// The log is capped so a full rebuild cannot grow the model without bound,
// while the complete text stays in the result for error extraction.
func TestRebuildLogIsCapped(t *testing.T) {
	m := newTestModel(t, 100, 30)
	m.rebuildEvents = make(chan nix.RebuildEvent, 1)
	close(m.rebuildEvents)

	for i := 0; i < maxLogLines+500; i++ {
		m = send(t, m, rebuildEventMsg(nix.RebuildEvent{Text: "line"}))
	}

	if len(m.rebuildLog) > maxLogLines {
		t.Errorf("log grew to %d lines, cap is %d", len(m.rebuildLog), maxLogLines)
	}
}

// The progress line, which a cached build never exercises — everything on this
// machine is already built, so a real run reports no builds at all and
// correctly renders nothing.
func TestRebuildProgressRendering(t *testing.T) {
	m := newTestModel(t, 100, 30)
	m = send(t, m, targetMsg{target: flakeTarget()})
	m.section, m.overlay = sectionRebuild, overlayNone
	m.rebuildState = rebuildRunning

	// Nothing to report yet: a cached rebuild must not render "0 of 0".
	if got := m.viewProgress(); got != "" {
		t.Errorf("progress rendered with nothing to report: %q", got)
	}

	m = send(t, m, rebuildEventMsg(nix.RebuildEvent{
		ProgressChanged: true,
		Progress: nix.Progress{
			BuildsDone: 3, BuildsExpected: 47, BuildsRunning: 2,
			DownloadsDone: 10, DownloadsExpected: 120,
			Current: "building '/nix/store/abc-hello-1.0.drv'",
		},
	}))

	got := m.viewProgress()
	for _, want := range []string{"built 3/47", "2 running", "fetched 10/120", "hello-1.0.drv"} {
		if !strings.Contains(got, want) {
			t.Errorf("progress line is missing %q:\n%s", want, got)
		}
	}

	// And it must reach the pane, not just the helper.
	if !strings.Contains(m.View(), "built 3/47") {
		t.Errorf("progress did not reach the rendered pane:\n%s", m.View())
	}

	// A failed build must say so rather than being lost among the counts.
	m = send(t, m, rebuildEventMsg(nix.RebuildEvent{
		ProgressChanged: true,
		Progress:        nix.Progress{BuildsDone: 3, BuildsExpected: 47, BuildsFailed: 1},
	}))
	if !strings.Contains(m.viewProgress(), "1 failed") {
		t.Errorf("a failed build is not reported:\n%s", m.viewProgress())
	}
}

// Switch and boot must open a confirmation showing a privileged command, never
// run on the keypress. Build, next to them, must never acquire sudo.
func TestRebuildPaneActivationsConfirm(t *testing.T) {
	base := newTestModel(t, 100, 30)
	base = send(t, base, targetMsg{target: flakeTarget()})
	base.section, base.overlay = sectionRebuild, overlayNone

	for _, tc := range []struct{ key, want string }{
		{"S", "nixos-rebuild switch"},
		{"o", "nixos-rebuild boot"},
	} {
		m := send(t, base, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(tc.key)})
		if m.pending == nil {
			t.Fatalf("%q did not open a confirmation", tc.key)
		}
		if !strings.Contains(m.pending.title, tc.want) {
			t.Errorf("%q opened %q, want %q", tc.key, m.pending.title, tc.want)
		}
		if !strings.Contains(m.pending.String(), "sudo nixos-rebuild") {
			t.Errorf("%q command is not privileged: %s", tc.key, m.pending.String())
		}
	}

	// b starts a build directly, because it needs no privileges.
	built := send(t, base, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("b")})
	if built.pending != nil {
		t.Error("build opened a confirmation; it needs no privileges")
	}
}

// Streaming, against the real thing. The build is already cached, so this is
// mostly evaluation; it is here to prove the pipe plumbing and the exit
// handling work, which no synthetic test can.
func TestRebuildStreamsFromRealNixosRebuild(t *testing.T) {
	requireNixOS(t)
	if testing.Short() {
		t.Skip("skipping the real rebuild in -short mode")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	target, err := nix.DiscoverTarget(ctx, configDir(t))
	if err != nil {
		t.Skipf("cannot resolve a target: %v", err)
	}
	t.Logf("target: %s", target.Describe())

	events := make(chan nix.RebuildEvent, 256)
	var count int
	done := make(chan nix.RebuildResult, 1)

	go func() {
		done <- nix.Rebuild(ctx, target, nix.RebuildBuild, events)
	}()

	for range events {
		count++
	}
	result := <-done

	if result.Failed() {
		t.Fatalf("build failed: %v\n%s", result.Err, tail(result.Output, 20))
	}
	t.Logf("streamed %d lines, captured %d bytes", count, len(result.Output))
}

// A cancelled build must stop rather than run to completion in the background.
func TestRebuildRespectsCancellation(t *testing.T) {
	requireNixOS(t)

	ctx, cancel := context.WithCancel(context.Background())
	events := make(chan nix.RebuildEvent, 256)

	go func() {
		<-time.After(200 * time.Millisecond)
		cancel()
	}()

	go func() {
		for range events {
		}
	}()

	start := time.Now()
	target, err := nix.DiscoverTarget(context.Background(), configDir(t))
	if err != nil {
		t.Skipf("cannot resolve a target: %v", err)
	}

	result := nix.Rebuild(ctx, target, nix.RebuildBuild, events)

	if elapsed := time.Since(start); elapsed > 30*time.Second {
		t.Errorf("cancellation took %s to take effect", elapsed)
	}
	if !result.Failed() {
		t.Log("the build completed before cancellation landed; not a failure of the mechanism")
	}
}

func tail(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

var _ tea.Msg = rebuildEventMsg(nix.RebuildEvent{})
