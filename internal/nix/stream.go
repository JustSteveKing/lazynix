package nix

import (
	"bufio"
	"context"
	"io"
	"os/exec"
	"strings"
	"sync"
)

// StreamEvent is one update from a running command.
type StreamEvent struct {
	// Text is a line for the log, or empty when this event is progress only.
	Text string

	// Progress is the counters as of this event. Only meaningful when
	// ProgressChanged is set.
	Progress        Progress
	ProgressChanged bool
}

// StreamResult is what a finished command leaves behind.
type StreamResult struct {
	Err error

	// Output is the run's text, decoded out of the JSON protocol and with the
	// escape sequences stripped. Kept whole so the error extraction in paths.go
	// has the trace to work on — nix puts the position lines several lines away
	// from the `error:` itself.
	Output string

	// Positions are file locations nix reported as STRUCTURED FIELDS on its
	// error messages, which is strictly better than scraping them back out of
	// the prose.
	Positions []Position

	Progress Progress

	// Stdout is stdout only, undecoded. `nix build --print-out-paths` writes
	// the store path there while the protocol goes to stderr, so a caller that
	// wants the result rather than the log reads this.
	Stdout string
}

// stream runs a command, sending events as they arrive and closing the channel
// when the process exits.
//
// Shared by the rebuild runner and the update preview because they want exactly
// the same thing from a nix invocation: live progress, a decoded log, and the
// structured error positions. Only the argv differs.
//
// The caller owns the channel and must not close it.
func stream(ctx context.Context, argv []string, dir string, events chan<- StreamEvent) StreamResult {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = dir

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return StreamResult{Err: err}
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return StreamResult{Err: err}
	}

	if err := cmd.Start(); err != nil {
		return StreamResult{Err: err}
	}

	var (
		mu         sync.Mutex
		collected  strings.Builder
		stdoutOnly strings.Builder
		positions  []Position
		wg         sync.WaitGroup
	)

	// One parser across both streams. nix writes the protocol to stderr and
	// leaves stdout for results, but sharing the parser means interleaving is
	// handled the same way either way, and progress state has exactly one home.
	parser := NewLogParser()

	consume := func(r io.Reader, isStdout bool) {
		defer wg.Done()
		sc := bufio.NewScanner(r)

		// nix can emit very long single lines — a store path list, or a
		// derivation's whole environment on a build failure. The default 64 KiB
		// limit would truncate exactly the diagnostic worth reading.
		sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

		for sc.Scan() {
			line := sc.Text()

			mu.Lock()
			if isStdout {
				stdoutOnly.WriteString(line)
				stdoutOnly.WriteByte('\n')
			}
			ev := parser.Parse(line)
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
			events <- StreamEvent{
				Text:            ev.Text,
				Progress:        progress,
				ProgressChanged: ev.ProgressChanged,
			}
		}
	}

	wg.Add(2)
	go consume(stdout, true)
	go consume(stderr, false)
	wg.Wait()

	runErr := cmd.Wait()

	mu.Lock()
	defer mu.Unlock()

	return StreamResult{
		Err:       runErr,
		Output:    collected.String(),
		Positions: positions,
		Progress:  parser.Progress(),
		Stdout:    stdoutOnly.String(),
	}
}
