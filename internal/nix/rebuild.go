package nix

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// Target is what a rebuild will build: either a flake output, or the system's
// configured channels.
//
// NOT EVERY NixOS IS A FLAKE. A channel-based system has no flake.nix and no
// nixosConfigurations to discover, and `nixos-rebuild build --flake …` against
// one fails at the flake reference rather than at anything real. It is still a
// perfectly ordinary NixOS with a system profile full of generations, so the
// browsing and diffing parts have nothing to do with this — only the rebuild
// pane does.
type Target struct {
	// Dir is where flake.lock is read from and where the rebuild runs. Set
	// even for a channel-based system, because that is still the directory the
	// user pointed at.
	Dir string

	// Flake is true when Dir contains a flake.nix. Host is meaningful only
	// then.
	Flake bool
	Host  string
}

// Describe is the one-line label for the pane.
func (t Target) Describe() string {
	if t.Flake {
		return t.Dir + "#" + t.Host
	}
	return "channels (no flake in " + t.Dir + ")"
}

// Ready reports whether a rebuild can be attempted. A flake target needs its
// host resolved first; a channel target needs nothing.
func (t Target) Ready() bool { return !t.Flake || t.Host != "" }

// IsFlake reports whether a directory contains a flake.
func IsFlake(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "flake.nix"))
	return err == nil
}

// DiscoverTarget works out what a rebuild in this directory would build.
//
// A directory with no flake.nix is not an error — it is a channel-based system,
// which is a supported thing to be. Only a directory that HAS a flake and whose
// configurations cannot be resolved is a problem worth reporting.
func DiscoverTarget(ctx context.Context, dir string) (Target, error) {
	t := Target{Dir: dir, Flake: IsFlake(dir)}
	if !t.Flake {
		return t, nil
	}

	host, err := DiscoverHost(ctx, dir)
	if err != nil {
		return t, err
	}
	t.Host = host
	return t, nil
}

// DiscoverHost works out which nixosConfiguration in a flake belongs to this
// machine.
//
// THE HOSTNAME IS NOT THE ANSWER, and assuming it is fails in a way that reads
// as a missing flake output rather than as a wrong guess. On the machine this
// was written for, `hostname` is framework-desktop and the attribute is
// framework; `nixos-rebuild --flake .#framework-desktop` reports that the flake
// does not provide that attribute, naming everything except the mistake.
//
// So: if the flake defines exactly one configuration, that is it, no guessing
// required. Only when there are several is the hostname used as a tiebreak, and
// a failure to match then is reported with the real list.
func DiscoverHost(ctx context.Context, flakeDir string) (string, error) {
	out, err := run(ctx, "nix", "eval", "--json",
		flakeDir+"#nixosConfigurations", "--apply", "builtins.attrNames")
	if err != nil {
		return "", fmt.Errorf("listing nixosConfigurations: %w", err)
	}

	var names []string
	if err := json.Unmarshal(out, &names); err != nil {
		return "", fmt.Errorf("parsing nixosConfigurations: %w", err)
	}

	switch len(names) {
	case 0:
		return "", fmt.Errorf("%s defines no nixosConfigurations", flakeDir)
	case 1:
		return names[0], nil
	}

	host, _ := os.Hostname()
	for _, n := range names {
		if n == host {
			return n, nil
		}
	}

	return "", fmt.Errorf(
		"%s defines %d configurations (%s) and none is named %q — pass one explicitly",
		flakeDir, len(names), strings.Join(names, ", "), host)
}

// RebuildKind is the nixos-rebuild subcommand.
//
// Only `build` is offered without privileges. The others activate, and go
// through the confirm-and-suspend path in the UI so that sudo gets a real
// terminal to prompt on.
type RebuildKind string

const (
	RebuildBuild  RebuildKind = "build"
	RebuildSwitch RebuildKind = "switch"
	RebuildBoot   RebuildKind = "boot"
	RebuildTest   RebuildKind = "test"
)

// NeedsRoot reports whether this kind activates and therefore needs privileges.
func (k RebuildKind) NeedsRoot() bool { return k != RebuildBuild }

// RebuildResult is what a finished run leaves behind.
type RebuildResult struct {
	Kind RebuildKind
	Err  error

	// Output is the run's text, decoded out of the JSON protocol and with the
	// escape sequences stripped. Kept whole so the error extraction in paths.go
	// has the trace to work on — nix puts the position lines several lines away
	// from the `error:` itself.
	Output string

	// Positions are file locations nix reported as STRUCTURED FIELDS on its
	// error messages, which is strictly better than scraping them back out of
	// the prose: no regex, no ambiguity about which colon is the line number.
	// Empty when the failure carried none, in which case the caller should fall
	// back to FindPositions over Output.
	Positions []Position

	Progress Progress
}

// FailurePositions returns the best file locations available for a failure,
// preferring the structured ones and falling back to parsing the text.
func (r RebuildResult) FailurePositions(flakeRoot string) []Position {
	if len(r.Positions) > 0 {
		out := make([]Position, 0, len(r.Positions))
		for _, p := range r.Positions {
			p.File = RewriteStorePaths(p.File, flakeRoot)
			out = append(out, p)
		}
		return out
	}
	return FindPositions(RewriteStorePaths(r.Output, flakeRoot))
}

// Failed is true when the command exited non-zero.
func (r RebuildResult) Failed() bool { return r.Err != nil }

// RebuildArgs is the command a run will execute, exposed so the UI can show it
// before running anything. Nothing here should ever run a command the user has
// not seen.
func RebuildArgs(t Target, kind RebuildKind) []string {
	args := []string{"nixos-rebuild", string(kind)}

	// A channel-based system takes no --flake at all; nixos-rebuild reads
	// <nixos-config> and the channels the way it always has.
	if t.Flake {
		args = append(args, "--flake", t.Dir+"#"+t.Host)
	}

	// THE LOG FORMAT DEPENDS ON WHO IS GOING TO READ IT, and getting this
	// backwards is user-visible in the worst way.
	//
	// `build` is streamed into the pane, so it asks for internal-json: the bar
	// nix draws by default uses carriage returns and cursor movement, which is
	// fine on a real terminal and garbage inside a viewport something else is
	// redrawing. The JSON is also not merely a tidier version of the same
	// thing — it carries build counts as numbers and puts the file and line of
	// an eval error in their own fields rather than in prose (see logjson.go).
	//
	// The privileged kinds are handed a REAL TERMINAL by the UI so sudo can
	// prompt, and nothing parses their output. Asking for internal-json there
	// would fill that terminal with raw JSON objects for a human to read, which
	// is strictly worse than the progress bar nix draws by default. So they get
	// no --log-format at all.
	if kind.NeedsRoot() {
		return append([]string{"sudo"}, args...)
	}
	return append(args, "--log-format", "internal-json")
}

// RebuildEvent is one update from a running rebuild.
type RebuildEvent struct {
	// Text is a line for the log, or empty when this event is progress only.
	Text string

	// Progress is the counters as of this event. Only meaningful when
	// ProgressChanged is set.
	Progress        Progress
	ProgressChanged bool
}

// Rebuild runs nixos-rebuild, sending events to the channel as they arrive and
// closing it when the process exits.
//
// Only ever used for `build`, which needs no privileges. A privileged kind
// would block forever here waiting for a password prompt nothing is displaying
// — those go through the UI's suspend-and-exec path instead.
func Rebuild(ctx context.Context, t Target, kind RebuildKind, events chan<- RebuildEvent) RebuildResult {
	defer close(events)

	argv := RebuildArgs(t, kind)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = t.Dir

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return RebuildResult{Kind: kind, Err: err}
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return RebuildResult{Kind: kind, Err: err}
	}

	if err := cmd.Start(); err != nil {
		return RebuildResult{Kind: kind, Err: err}
	}

	var (
		mu        sync.Mutex
		collected strings.Builder
		positions []Position
		wg        sync.WaitGroup
	)

	// One parser across both streams. nix writes the protocol to stderr and
	// leaves stdout for the wrapper's own output, but sharing the parser means
	// interleaving is handled the same way either way, and progress state has
	// exactly one home.
	parser := NewLogParser()

	consume := func(r io.Reader) {
		defer wg.Done()
		sc := bufio.NewScanner(r)

		// nix can emit very long single lines — a store path list, or a
		// derivation's whole environment on a build failure. The default 64 KiB
		// limit would truncate exactly the diagnostic worth reading.
		sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

		for sc.Scan() {
			mu.Lock()
			ev := parser.Parse(sc.Text())
			if ev.Text != "" {
				collected.WriteString(ev.Text)
				collected.WriteByte('\n')
			}
			if ev.Position != nil {
				positions = append(positions, *ev.Position)
			}
			progress := parser.Progress()
			mu.Unlock()

			if ev.Text == "" && !ev.ProgressChanged {
				continue
			}
			events <- RebuildEvent{
				Text:            ev.Text,
				Progress:        progress,
				ProgressChanged: ev.ProgressChanged,
			}
		}
	}

	wg.Add(2)
	go consume(stdout)
	go consume(stderr)
	wg.Wait()

	runErr := cmd.Wait()

	mu.Lock()
	text := collected.String()
	pos := positions
	final := parser.Progress()
	mu.Unlock()

	return RebuildResult{
		Kind:      kind,
		Err:       runErr,
		Output:    text,
		Positions: pos,
		Progress:  final,
	}
}

// ── generation actions ──────────────────────────────────────────────────────
//
// Every one of these returns argv rather than running anything. The UI shows
// the command, waits for confirmation, and only then hands it to a suspended
// terminal so sudo can prompt. Nothing in this package executes a privileged
// command on its own.

// SwitchToGenerationArgs activates a specific generation.
//
// Two commands, because one would not be enough: --switch-generation repoints
// the profile symlink but changes nothing about the running system, and
// switch-to-configuration activates whatever the profile currently points at.
// Running only the first leaves a machine whose profile and running state
// disagree, which is a genuinely confusing place to be.
func SwitchToGenerationArgs(p Profile, generation int) [][]string {
	return [][]string{
		{"sudo", "nix-env", "-p", p.Path, "--switch-generation", itoa(generation)},
		{"sudo", filepath.Join(p.Path, "bin", "switch-to-configuration"), "switch"},
	}
}

// RollbackArgs steps back exactly one generation. nixos-rebuild does the
// profile move and the activation itself, so unlike the above this is one
// command.
func RollbackArgs() []string {
	return []string{"sudo", "nixos-rebuild", "switch", "--rollback"}
}

// DeleteGenerationArgs removes generations from the profile. The closures stay
// on disk until a garbage collection actually runs — deleting a generation
// frees no space by itself, which is a common surprise.
func DeleteGenerationArgs(p Profile, generations []int) []string {
	args := []string{"sudo", "nix-env", "-p", p.Path, "--delete-generations"}
	for _, g := range generations {
		args = append(args, itoa(g))
	}
	return args
}

// CollectGarbageArgs frees the store. `--delete-older-than` also removes the
// generations older than the cutoff, so this is the command that actually
// reclaims space.
func CollectGarbageArgs(olderThan string) []string {
	return []string{"sudo", "nix-collect-garbage", "--delete-older-than", olderThan}
}

func itoa(n int) string { return fmt.Sprintf("%d", n) }
