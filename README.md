# lazynix

A TUI for NixOS generations, closures and rebuilds.

`nixos-rebuild list-generations` prints a flat table with no sizes and no notion
of what changed. `nix store diff-closures` prints an ANSI wall with no `--json`.
Neither answers the question a machine that rebuilds often actually has: *does
this difference require a reboot, and what can I delete*.

```
lazynix  5 generations  ·  Catppuccin Mocha
✓ no reboot needed — system changed since boot, but kernel and initrd have not
  the booted generation has been collected — there is no rollback target for it

  gen   when            age     kernel      commit      size
● 84    15 Aug 13:03    5h      7.1.6       a1b2c3d     4.2 GiB
  83    14 Aug 03:50    2d      7.1.6       9f8e7d6
```

## Usage

```
lazynix                          # against the flake in the current directory
lazynix ~/nixconfig              # or an explicit one
lazynix --palette tokyo.json     # theme it without rebuilding
lazynix --version
lazynix --help
```

The flake directory is only used for reading `flake.lock`. The generation list
and closure diffs come from the system profile and work from anywhere.

| key | |
|---|---|
| `↑`/`k`, `↓`/`j` | move |
| `g`, `G` | top, bottom |
| `enter` | diff against the previous generation |
| `d` | diff against the current system |
| `space` | mark a generation, then `enter` to diff the two |
| `i` | flake inputs |
| `R` | rebuild pane |
| `esc` | back, or dismiss an error |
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
| `o` | boot — build and make it the default at next start (confirms first) |
| `c` | cancel a running build |
| `e` | open the failing file in your editor |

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

## Status

Implemented: generations, closure diffs, flake input ages, rollback, switching
to a generation, deleting generations, garbage collection, `build`/`switch`/
`boot` from the rebuild pane, live build progress, and error extraction with
structured positions.

Ideas not yet done: per-generation closure sizes computed in the background
rather than on selection, `test` alongside `switch` and `boot`, and a filter on
the diff pane for when a rebuild touches four hundred packages.
