// Command lazynix is a TUI for NixOS generations, closures and rebuilds.
//
//	lazynix              # against the flake in the current directory
//	lazynix ~/nixconfig  # or an explicit one
//
// The flake directory is only used for reading flake.lock and for running
// rebuilds; the generation list and closure diffs come from the system profile
// and work from anywhere.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/juststeveking/lazynix/internal/nix"
	"github.com/juststeveking/lazynix/internal/ui"
)

// version is set at build time with -ldflags "-X main.version=…". The default
// covers `go run` and `go install` from a checkout, where nothing sets it.
var version = "dev"

func main() {
	flags := flag.NewFlagSet("lazynix", flag.ContinueOnError)
	flags.Usage = func() { usage(flags.Output()) }

	showVersion := flags.Bool("version", false, "print the version and exit")
	palette := flags.String("palette", "",
		"path to a base16 palette JSON file (overrides $LAZYNIX_PALETTE)")
	profilePath := flags.String("profile", "",
		"nix profile to inspect (default: the NixOS system profile)")

	if err := flags.Parse(os.Args[1:]); err != nil {
		// ContinueOnError has already printed the problem and the usage. A bad
		// flag is a usage error, not a crash.
		if err == flag.ErrHelp {
			os.Exit(0)
		}
		os.Exit(2)
	}

	if *showVersion {
		fmt.Println("lazynix", buildVersion())
		return
	}

	// --palette wins over the environment, which in turn wins over the copy
	// installed beside the binary. Setting the variable rather than threading a
	// parameter keeps one resolution order in internal/theme instead of two.
	if *palette != "" {
		if err := os.Setenv("LAZYNIX_PALETTE", *palette); err != nil {
			fmt.Fprintln(os.Stderr, "lazynix:", err)
			os.Exit(1)
		}
	}

	flakeDir, err := resolveFlakeDir(flags.Args())
	if err != nil {
		fmt.Fprintln(os.Stderr, "lazynix:", err)
		os.Exit(1)
	}

	profile, err := resolveProfile(*profilePath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "lazynix:", err)
		os.Exit(1)
	}

	// AltScreen so the terminal is left as it was found on exit — this is a
	// browser, not something whose output you want scrolled back to.
	p := tea.NewProgram(ui.New(flakeDir, profile), tea.WithAltScreen())

	if _, err := p.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "lazynix:", err)
		os.Exit(1)
	}
}

func usage(w io.Writer) {
	// Explicitly discarded: a failed write here means stdout is gone, and
	// there is nowhere left to report that to.
	_, _ = fmt.Fprint(w, `lazynix — a TUI for NixOS generations, closures and rebuilds

usage:
  lazynix [flags] [flake-directory]

The flake directory defaults to the working directory. It is used for reading
flake.lock and for running rebuilds; generations and closure diffs come from
the system profile and need no flake at all.

flags:
  --profile PATH   nix profile to inspect (default: the NixOS system profile)
  --palette PATH   base16 palette JSON to theme with (overrides $LAZYNIX_PALETTE)
  --version        print the version and exit
  -h, --help       show this message

keys:
  enter  diff the selected generation against the previous one
  d      diff against the current system
  r      roll back one generation          (confirms first)
  S      switch to the selected generation (confirms first)
  x      delete the selected generation    (confirms first)
  X      collect garbage older than 7 days (confirms first)
  i      flake input ages
  R      rebuild pane — b build, S switch, o boot, e open the error
  ?      full help
`)
}

// buildVersion prefers the ldflags value and falls back to whatever the Go
// toolchain stamped in, so a `go install github.com/…/lazynix@latest` build
// still reports something useful rather than "dev".
func buildVersion() string {
	if version != "dev" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return version
}

// resolveProfile turns --profile into a nix.Profile, defaulting to the system
// one.
//
// A bad path is reported with the profiles that DO exist on this machine,
// because the realistic mistake is not a typo but not knowing where nix keeps
// them — home-manager's live under ~/.local/state/nix/profiles, which is not a
// place anyone guesses.
func resolveProfile(path string) (nix.Profile, error) {
	if path == "" {
		return nix.SystemProfile(), nil
	}

	p, err := nix.ProfileAt(path)
	if err == nil {
		return p, nil
	}

	known := nix.KnownProfiles()
	if len(known) == 0 {
		return nix.Profile{}, err
	}

	names := make([]string, 0, len(known))
	for _, k := range known {
		names = append(names, k.Path)
	}
	return nix.Profile{}, fmt.Errorf("%w\n\nprofiles on this machine:\n  %s",
		err, strings.Join(names, "\n  "))
}

// resolveFlakeDir takes the first argument, or the working directory, and makes
// it absolute. It does NOT require a flake to be there: the generation list is
// useful on its own, so a missing flake.lock degrades to an empty inputs pane
// rather than to a refusal to start.
func resolveFlakeDir(args []string) (string, error) {
	dir := "."
	if len(args) > 0 {
		dir = args[0]
	}

	// The shell expands ~ before we ever see it, so this only matters when the
	// path arrived quoted — but a quoted ~/nixconfig silently becoming a
	// relative directory named "~" is a confusing way to find an empty inputs
	// pane.
	if dir == "~" || (len(dir) > 1 && dir[:2] == "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, dir[1:])
	}

	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("resolving %s: %w", dir, err)
	}
	return abs, nil
}
