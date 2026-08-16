# A VHS tape: https://github.com/charmbracelet/vhs
#
#   nix run nixpkgs#vhs -- demo.tape
#
# VHS drives a headless terminal, which is the only way to record this — the
# rendering tests can print a pane but cannot show it responding to a keypress,
# and a real pty capture never paints because Bubble Tea blocks waiting for
# terminal capability responses that a captured session never sends.
#
# The recording is deliberately read-only. Nothing here rolls back, deletes or
# collects garbage: those are the parts that need a confirmation, and a demo
# that shows the confirmation being accepted teaches the wrong reflex.

Output demo.gif

Set Shell zsh
Set FontSize 15
Set Width 1160
Set Height 480
Set Padding 18
Set Theme "Catppuccin Mocha"
Set TypingSpeed 45ms

# Point at the palette checked in beside this tape, so the recording shows the
# themed UI rather than the built-in fallback — and so it looks the same for
# anyone who re-records it, rather than depending on a palette installed by
# somebody's NixOS config.
Hide
Type "export LAZYNIX_PALETTE=$PWD/palette.json"
Enter
Type "clear"
Enter
Show

# Start on the generation list. The flake argument is explicit so the recording
# does not depend on the shell's working directory.
Type "lazynix ~/nixconfig"
Enter
Sleep 2.5s

# The list: dates, ages, kernels, commits, and the reboot question in the
# header. Move down so the size column fills in for a second generation —
# closures are measured on selection, not up front.
Down
Sleep 1.2s
Down
Sleep 1.5s

# Jump to the oldest generation and diff it against the current system, which
# gives a diff worth looking at. `enter` would compare against the immediate
# predecessor instead — the "what did that one rebuild change" question — but
# on a machine that rebuilds often that is frequently a single line.
Type "G"
Sleep 1.2s
Type "d"
Sleep 3s

# Scroll it: changed first, then added, then removed.
Down@100ms 12
Sleep 2s
Escape
Sleep 1s

# Tab moves between sections; the sidebar shows each one's live state.
Type "2"
Sleep 2.5s
Escape
Sleep 800ms

# The store: what is pinning it, and what a collection would free.
Type "3"
Sleep 2s
Type "s"
Sleep 6s

# The rebuild pane, showing the exact command before anything runs.
Type "4"
Sleep 2.5s
Escape
Sleep 800ms

# The full keymap.
Type "?"
Sleep 2.5s

Type "q"
Sleep 500ms
