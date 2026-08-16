{
  description = "lazynix — a TUI for NixOS generations, closures and rebuilds";

  inputs.nixpkgs.url = "github:nixos/nixpkgs/nixos-unstable";

  # No flake-utils, matching the go template this was lifted from: it would be
  # a second input to lock and update for the sake of one function.
  outputs =
    { self, nixpkgs, ... }:
    let
      systems = [
        "x86_64-linux"
        "aarch64-linux"
        "x86_64-darwin"
        "aarch64-darwin"
      ];
      forAllSystems = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
    in
    {
      devShells = forAllSystems (pkgs: {
        default = pkgs.mkShell {
          packages = with pkgs; [
            go
            gopls # language server
            gotools # goimports — gopls does not rewrite the import block
            delve # dlv, the debugger
            golangci-lint
            just

            # For `just race` ONLY. Nothing here needs a C compiler to build —
            # but Go's race detector is implemented in C and cannot run without
            # one, and this codebase has genuinely concurrent code worth
            # checking: internal/nix/stream.go drains two pipes into one shared
            # log parser.
            #
            # An earlier version of this comment argued that adding gcc was the
            # wrong fix. That was right about the BUILD and wrong about the
            # detector; both are true at once, which is why gcc is here and
            # CGO_ENABLED is still off by default.
            gcc
          ];

          # Off by default. The toolchain tries to build runtime/cgo otherwise
          # and, on a machine without gcc, fails with
          # `cgo: C compiler "gcc" not found` before reaching any of this code —
          # while golangci-lint fails differently and more confusingly, saying
          # it cannot typecheck os/user. `just race` turns it back on for the
          # one command that needs it.
          CGO_ENABLED = "0";
        };
      });

      packages = forAllSystems (pkgs: {
        default = pkgs.buildGoModule {
          pname = "lazynix";
          version = "0.1.0";
          src = self;

          # NOT null. `null` means "the vendor directory is checked in", and
          # with dependencies in go.mod but no vendor/ the build fails deep
          # inside `go mod verify` complaining about modules.txt rather than
          # about the hash. Update this whenever go.mod changes; nix prints the
          # correct value on the mismatch.
          vendorHash = "sha256-gPLuRTQ9suGQuDDA39rP6H9MIXnkB6BIzVTfraTeYl4=";

          # Nothing here needs a C compiler, and the sandbox has no reason to
          # provide one. Without this the build fails on runtime/cgo.
          env.CGO_ENABLED = "0";

          # Stamp the version so `lazynix --version` reports something other
          # than "dev". `self.shortRev` only exists on a clean tree; a dirty
          # build says so rather than claiming a revision it is not.
          ldflags = [
            "-s"
            "-w"
            "-X main.version=${self.shortRev or self.dirtyShortRev or "dirty"}"
          ];

          # The palette is injected by whoever packages this — see
          # nixconfig/users/features/lazynix.nix. Without one, the binary falls
          # back to its built-in Catppuccin Mocha copy, so it is never unstyled.
          meta = {
            description = "A TUI for NixOS generations, closures and rebuilds";
            homepage = "https://github.com/JustSteveKing/lazynix";
            license = pkgs.lib.licenses.mit;
            mainProgram = "lazynix";

            # Linux only, and stated rather than left to default. This reads
            # /nix/var/nix/profiles and shells out to nixos-rebuild; there is
            # nothing for it to do on darwin, and a package that builds there
            # and then fails at runtime is worse than one that will not build.
            #
            # The devShells above are still declared for darwin, which is
            # deliberate — the code can be worked on and unit-tested anywhere,
            # since everything that touches a real system skips cleanly.
            platforms = pkgs.lib.platforms.linux;
          };
        };
      });
    };
}
