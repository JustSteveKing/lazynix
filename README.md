# lazynix

[![ci](https://github.com/JustSteveKing/lazynix/actions/workflows/ci.yml/badge.svg)](https://github.com/JustSteveKing/lazynix/actions/workflows/ci.yml)
[![go reference](https://pkg.go.dev/badge/github.com/JustSteveKing/lazynix.svg)](https://pkg.go.dev/github.com/JustSteveKing/lazynix)
[![licence](https://img.shields.io/github/license/JustSteveKing/lazynix)](LICENSE)

A TUI for NixOS generations, closures and rebuilds.

`nixos-rebuild list-generations` prints a flat table with no sizes and no notion
of what changed. `nix store diff-closures` prints an ANSI wall with no `--json`.
Neither answers the question a machine that rebuilds often actually has: *does
this difference require a reboot, and what can I delete*.

![lazynix](demo.gif)

## Installing

As a flake input, which is how it is meant to be used — the wrapper is where the
palette gets injected, so this is also what makes it theme with the rest of the
system:

```nix
inputs.lazynix = {
  url = "github:JustSteveKing/lazynix";
  inputs.nixpkgs.follows = "nixpkgs";
};

# then, in a home-manager or NixOS module
home.packages = [ inputs.lazynix.packages.${pkgs.system}.default ];
```

To try it without adding anything:

```bash
nix run github:JustSteveKing/lazynix
```

Or without Nix in the loop at all, though it then has no packaged palette and
falls back to the built-in one:

```bash
go install github.com/JustSteveKing/lazynix/cmd/lazynix@latest
```

Everything it reads is unprivileged. The only commands that need `sudo` are the
ones behind a confirmation, and they are listed under
[Privileged actions](#privileged-actions).

## Usage

```
lazynix                          # against the flake in the current directory
lazynix ~/nixconfig              # or an explicit one
lazynix --profile ~/.nix-profile # a profile other than the system one
lazynix --palette tokyo.json     # theme it without rebuilding
lazynix --version
lazynix --help
```

The flake directory is only used for reading `flake.lock` and for the rebuild
pane. The generation list and closure diffs come from the profile and work from
anywhere.

**Flakes are not required.** A directory with no `flake.nix` is a channel-based
system, which is a supported thing to be — the rebuild pane drops the `--flake`
argument and everything else is unaffected. Only the flake-input pane needs a
`flake.lock`, and it stays empty rather than complaining without one.

**Profiles other than the system one** work with `--profile`, which is how you
look at a standalone home-manager. Those listings are poorer by necessity: the
NixOS version, kernel version and configuration revision live in files inside a
*system* closure and simply are not there. The number, the date and the closure
are, which is enough for the list and the diff.

`NO_COLOR` is honoured. Bold is kept — the spec is about colour, and the ●/○
markers and `+`/`-`/`~` prefixes carry the same information without either.

## Getting around

A permanent sidebar lists every section with its live state, so the shape of
the machine is visible without opening anything:

```
▸ Generations 6     │  gen   when          age   kernel   commit     size
  Inputs      28    │● 85    16 Aug 10:31  4h    7.1.6    fc4c05665c 18 GiB
  Store       4.1G  │  84    16 Aug 03:59  11h   7.1.6    —          18 GiB
  Rebuild           │  83    14 Aug 03:50  2d    7.1.6    —          …
```

`tab` and `shift-tab` cycle sections; `1`–`5` jump straight to one. In the
search section almost every key is text, so only tab, esc and ctrl-c stay
global there. Below 84
columns the sidebar is dropped and the detail takes the full width.

Diffs and update previews are **overlays inside a section** rather than
sections of their own — a diff belongs to the generation you opened it from, so
`esc` closes it and leaves you where you were rather than somewhere you never
went.

| key | |
|---|---|
| `tab` / `shift-tab` | next / previous section |
| `1`–`5` | jump to a section |
| `↑`/`k`, `↓`/`j` | move |
| `g`, `G` | top, bottom |
| `enter` | diff against the previous generation |
| `d` | diff against the current system |
| `space` | mark a generation, then `enter` to diff the two |
| `esc` | close an overlay, or dismiss an error |
| `?` | full help |
| `q` | quit |

Actions — each opens a confirmation showing the exact command, and runs nothing
until you press `y`:

| key | |
|---|---|
| `r` | roll back one generation |
| `S` | switch to the selected generation |
| `x` | delete the selected generation |
| `X` | collect garbage older than 7 days |

In the rebuild pane:

| key | |
|---|---|
| `b` | build — no sudo, streams into the pane with live counts |
| `S` | switch — build and activate now (confirms first) |
| `T` | test — activate now, but add no boot entry (confirms first) |
| `o` | boot — build and make it the default at next start (confirms first) |
| `c` | cancel a running build |
| `e` | open the failing file in your editor |

## Updating

There is no per-package update on NixOS. A package's version is a consequence
of which nixpkgs your flake is pinned to, so the unit of update is an **input**,
and moving one moves everything that came from it — "update nixpkgs" can mean
four hundred packages and a kernel.

Which is exactly why the update is worth previewing rather than just running:

| key | in the inputs pane |
|---|---|
| `u` | update the selected input |
| `U` | update every input |

Both confirm first, showing the exact command. Then:

1. the lock is moved
2. the result is **built without being activated**
3. the closure is diffed against the running system
4. you keep it or revert

```
update  nixpkgs
  inputs moved:
  ~ nixpkgs                 3497aa5 → 9f2b1c4  (4 Aug → 16 Aug)
  ~ home-manager            a1b2c3d → e5f6a7b  (9 Aug → 15 Aug)

what this would change on the running system
340 changed · 12 added · 0 removed · closure +1.2 GiB
  ⚠ the kernel moves — this one needs a reboot after switching

  keep this update?  y keep the lock   n revert it
  nothing has been activated — keeping only means the next rebuild uses it
```

Reverting is a file write: `flake.lock` **is** the state, so putting the old
bytes back is a complete undo, and nothing was activated in the meantime. The
build produces a store path and stops.

An input that is already current changes nothing, and the flow says so rather
than spending a minute building to discover an empty diff.

**Never run as root.** `flake.lock` belongs to whoever checked the repo out, and
updating it under sudo leaves root owning the file — after which every later
unprivileged update fails with a permission error naming the file but not the
cause. The command lazynix shows and runs has no sudo in it, and a test asserts
it never will.

The preview builds with `nix build --no-link --print-out-paths` rather than
`nixos-rebuild build`, so no `result` symlink is left in a config repo pointing
at something you may be about to throw away.

## Searching nixpkgs

The **Search** section (`5`). Type; results appear after a short pause.

```
search nixpkgs
› ripgrep
8 results  ·  installed shows what this system already has

  attribute              version    installed   description
  ripgrep                15.2.0     15.2.0      Utility that combines the usability…
  bat-extras.batgrep     2024.08.24 —           Quickly search through and highlight…
  ripgrep-all            0.10.10    —           Ripgrep, but also search in PDFs, E…
```

The **installed** column is why this is a section rather than a shell alias for
`nix search`. On a config-managed NixOS the useful question about a package is
rarely "does it exist" and almost always "do I already have it, and is mine
older" — lazynix reads the system closure for its diffs anyway, so it answers
that for free. An older local version is highlighted.

Matching is by package NAME rather than attribute, because the two differ:
`bat-extras.batgrep` has the pname `batgrep`, and a closure only knows the
latter.

`enter` opens a shell with the selection on PATH. There is no "install" to
offer that would not fight the configuration — a package belongs in a file, not
an imperative profile — and trying it in a subshell is what you actually want
before deciding to add it. It leaves nothing behind.

The first search on a machine takes ten seconds or more while nix builds its
evaluation cache; the rest are about a second. The section says so rather than
looking hung.

## The store

The **Store** section (`3`, or tab to it). A nix store only grows until something lets go, so
"why is this 23 gigabytes" is really "what are the roots and what do they pin".

```
store  666 roots  ·  648 held by running processes  ·  7 you could remove
  4.2 GiB in 1532 dead paths — X collects it

  kind          closure     root
  dev shell     925 MiB     /home/steve/brain/.repos/forum/.direnv/flake-profile-…
  dev shell     202 MiB     /home/steve/brain/.repos/forum/.direnv/flake-inputs/…
  build result  …           /home/steve/brain/.repos/rig/result
  running       …           /run/current-system
  generation    …           /nix/var/nix/profiles/system-80-link
```

`nix-store --gc --print-roots` answers the same question with six hundred lines,
no sizes, and no indication of which ones you could act on. Roots are
categorised and the actionable kinds sort first — on the machine this was
written for, 648 of 666 roots are held by running processes, which are neither
removable nor interesting. What is left is usually a forgotten `result` symlink
and a handful of direnv shells pinning whole flake inputs.

`s` scans for reclaimable space. That is a separate action rather than
something the pane does on open, because it takes the better part of ten
seconds: two to enumerate the dead paths and the rest to size them.

**Closure sizes do not add up.** Six generations share nearly everything, so
summing them gives a number several times the size of the store. Each one
answers "how much would exist if only this root did" — a useful per-root
question and a meaningless total. The pane says so under the list.

## What it does that the built-in tools don't

**Answers the reboot question honestly.** `switch` activates almost everything
in place — units restart, PATH changes, the desktop reloads. What it cannot
replace under a running kernel is the kernel and the initrd. So a differing
system closure means very little and a differing kernel means everything.
lazynix compares `<system>/kernel` and `<system>/initrd` rather than the closure,
and says which.

**Tells a rebuild from an upgrade.** `fzf 0.74.2 → 0.74.2-man` is not a version
change, it is fzf's man output joining the closure. lazynix separates nix output
suffixes from versions, and reports same-version size changes as `(rebuilt)`
rather than either inventing an upgrade or dropping them silently.

**Notices when the booted generation is gone.** `nix-collect-garbage
--delete-older-than` keeps `/run/booted-system` alive as a GC root but removes
its profile entry, leaving you running a configuration you cannot roll back to.
Nothing else says so.

**Points errors at files you can edit.** A flake with a git source is copied
into the store before evaluation, so nix reports failures at
`/nix/store/<hash>-source/users/features/desktop.nix:12:5` — a read-only copy
whose edits go nowhere. `e` rewrites that back to the worktree and opens it
there.

**Never runs a privileged command you have not seen.** Every mutating action
renders its exact argv and waits for `y`. `enter` is deliberately not bound to
confirm: it is the key most likely to be hit by reflex, and these actions
activate and delete system generations.

**Shows real build progress.** The build runs under `--log-format
internal-json`, so the counts are numbers nix reported rather than a bar
scraped out of a redrawn terminal:

```
running…
  built 3/47 (2 running)  ·  fetched 10/120
  building '/nix/store/9wq1x0y2z-noctalia-shell-4.7.7.drv'
```

A fully cached rebuild starts no build activity, so it correctly shows nothing
rather than `0 of 0`. The privileged kinds deliberately do *not* ask for JSON —
they get a real terminal handed to them so sudo can prompt, and nothing parses
their output, so nix's own progress bar is the right thing there.

## Privileged actions

They run through `tea.ExecProcess`, which restores the terminal, runs the
command against the real stdin and stdout, and resumes afterwards. That is what
makes `sudo` work at all — Bubble Tea owns the terminal, and a password prompt
written into that gets painted over on the next frame, leaving a UI that appears
to have hung while a prompt nobody can see waits forever.

The cost is that their output is neither captured nor styled. For an activation
that is the right trade: seeing exactly what `switch-to-configuration` printed
matters more than seeing it in the palette.

Switching to a generation is two commands, and the second does not run if the
first fails — `--switch-generation` moves the profile symlink but changes
nothing about the running system, and `switch-to-configuration` activates
whatever the profile currently points at. Running only the first leaves a
machine whose profile and running state disagree.

Note that deleting a generation frees no disk space by itself. The closure stays
until a garbage collection runs; `X` is the one that actually reclaims space.

Of the three activations, `T` is the one to reach for when a change could take
the session down — a compositor, a display manager, a graphics driver. `test`
activates exactly like `switch` does, services and all, but writes no boot
entry, so a configuration that leaves you without a desktop is undone by holding
the power button rather than by finding a tty and rolling back blind. The
confirmation says as much, because "test" reads like a dry run and is not one.

## Theming

lazynix reads a base16 palette as JSON, in this order:

1. `$LAZYNIX_PALETTE`
2. `<dir of binary>/../share/lazynix/palette.json`
3. a built-in Catppuccin Mocha fallback

The point is that it wears the same palette as the rest of the desktop. When
packaged from a NixOS config, write the palette out at build time:

```nix
postInstall = ''
  install -Dm444 ${pkgs.writeText "palette.json" (builtins.toJSON (import ./palette.nix))} \
    $out/share/lazynix/palette.json
'';
```

To preview another scheme without rebuilding:

```bash
nix eval --impure --json --expr 'import ./palettes/tokyo-night-dark.nix' > /tmp/t.json
LAZYNIX_PALETTE=/tmp/t.json lazynix
```

## Generation commits

The `commit` column comes from `system.configurationRevision`, which NixOS does
not set by default — every generation then reports `Unknown` and is untraceable
to the config that built it. To populate it:

```nix
system.configurationRevision = self.rev or self.dirtyRev or "dirty";
```

It only applies to generations built after the change; existing ones cannot be
retrofitted, and render as `—`.

## Development

```bash
nix develop     # go, gopls, gotools, delve, golangci-lint, just
just            # list the recipes
just check      # fmt, vet, lint, test — what CI runs
just show       # print the rendered panes
just package    # build the nix package
```

**Everything runs with `CGO_ENABLED=0`**, set by the devShell and the justfile.
Nothing in the dependency tree needs a C compiler, but the toolchain still tries
to build `runtime/cgo` and fails with `cgo: C compiler "gcc" not found` before
reaching any of this code. golangci-lint fails differently and more
confusingly, reporting that it cannot typecheck `os/user`. Adding gcc would
also work and is the wrong fix — it pulls a compiler in to satisfy a dependency
that does not exist.

**`nix build` only sees git-tracked files.** A new file that has never been
`git add`ed is invisible to it, and the failure names a missing path rather than
the git problem behind it. `vendorHash` in `flake.nix` also has to be updated
whenever `go.mod` changes — `just vendor-hash` prints the value nix expected.

The tests under `internal/nix` include ones that run against the real system
profile and skip cleanly anywhere that is not NixOS. They are the ones that
would catch a JSON shape change in `nix` or `nixos-rebuild`, which is what this
package is most exposed to.

`internal/ui` renders through `Update`/`View` and asserts on the output string
rather than driving a pty. Run with `-v` to see the panes:

```bash
go test ./internal/ui/ -run TestRender -v
```

Build with `CGO_ENABLED=0` — nothing here needs cgo, and a NixOS shell without
gcc will otherwise fail on `runtime/cgo`.

## Licence

MIT — see [LICENSE](LICENSE).

## Re-recording the demo

```bash
go install ./cmd/lazynix   # the tape records whatever `lazynix` resolves to
nix run nixpkgs#vhs -- demo.tape
```

VHS drives a headless terminal, which is the only way to record this: the
rendering tests can print a pane but cannot show it responding to a keypress,
and a plain pty capture never paints at all, because Bubble Tea blocks waiting
for terminal capability responses a captured session never sends.

The tape points `LAZYNIX_PALETTE` at the `palette.json` beside it, so the
recording looks the same for anyone who re-records it rather than depending on
a palette some NixOS config installed.

**Remove `~/go/bin/lazynix` afterwards** if lazynix is also installed through
Nix. `go install` puts a binary in `~/go/bin`, and a typical NixOS setup has
that earlier on `PATH` than the profile — so a development build silently
shadows the packaged one. It carries no palette and falls back to its built-in
copy, which is invisible while the theme is Catppuccin because the fallback
*is* Catppuccin. `command -v lazynix` shows which one is winning, and
`lazynix --version` gives it away too: a development build reports `dev` rather
than a revision.

## Status

Implemented: generations, closure diffs, flake input ages **and updating them
with a preview**, rollback, switching to a generation, deleting generations,
garbage collection, `build`/`switch`/`test`/`boot` from the rebuild pane, live
build progress, error extraction with structured positions, non-flake (channel)
systems, profiles other than the system one, specialisations, and `NO_COLOR`.

Plus the store section, and searching nixpkgs with an installed column.

The race detector runs in CI as a job of its own — `internal/nix/stream.go`
drains two pipes into one shared log parser and is the only genuinely concurrent
code here. It has been clean since it first ran.

Not done: `nix why-depends` from the store pane, to answer why something is in a
closure at all — the argv is there (`nix.WhyDependsArgs`) but nothing calls it.
Also missing: per-generation closure sizes computed in the background rather
than on selection, a filter on the diff pane, and a recover that restores the
terminal if `Update` ever panics.

The privileged actions are the least-exercised part. They are covered at the
argv level and behind confirmations, but rollback, switch, delete and garbage
collection have not each been run against a real machine as often as the
read-only paths have. Read the command in the confirmation before pressing `y`
— it is shown in full for that reason.

Not done: 
`nix.Rebuild`, because `-race` requires cgo and everything here builds with
`CGO_ENABLED=0`. Also missing: per-generation closure sizes computed in the
background rather than on selection, `test` alongside `switch` and `boot`, a
filter on the diff pane for rebuilds that touch hundreds of packages, and a
recover that restores the terminal if `Update` ever panics.
