# CGO IS OFF FOR EVERYTHING, and that is not a preference.
#
# The devShell has no gcc — nothing in the dependency tree needs a C compiler —
# but the Go toolchain still tries to build runtime/cgo, and every command
# fails with `cgo: C compiler "gcc" not found` before it gets anywhere near
# this code. The linter fails differently and more confusingly: it reports that
# it cannot typecheck os/user.
#
# The devShell in flake.nix sets CGO_ENABLED=0 too, so this is belt and braces
# for anyone running just outside `nix develop`.
#
# NOTE ON THE COMMENTS BELOW: `just --list` shows the LAST contiguous comment
# line above a recipe as its description, so anything longer than one line goes
# in a block separated by a blank line, with a single-line description directly
# above the recipe. Otherwise the listing shows a sentence fragment.
export CGO_ENABLED := "0"

# List the recipes.
default:
    @just --list

# Compile everything.
build:
    go build ./...

# Run the whole suite, including the tests that touch the real system.
test:
    go test ./... -timeout 15m

# Skips the tests that shell out to nixos-rebuild — useful off NixOS, and the
# fast loop when only the parsing has changed.

# Run the suite without the slow system tests.
test-short:
    go test ./... -short

# The rendering tests print the panes, which is the closest thing to a preview
# without a terminal.

# Print the rendered panes.
show:
    go test ./internal/ui/ -run TestRender -v

# Lint with the config in .golangci.yml.
lint:
    golangci-lint run ./...

# Format in place.
fmt:
    gofmt -w .

# Report suspicious constructs.
vet:
    go vet ./...

# The race detector is written in C, so it is the one thing here that needs
# cgo — and therefore gcc, which the devShell carries for exactly this.
#
# Worth running after touching anything in internal/nix/stream.go, which drains
# two pipes into one shared log parser and is the only genuinely concurrent
# code in the tool.

# Run the suite under the race detector.
race:
    CGO_ENABLED=1 go test -race ./... -timeout 15m

# Everything CI runs.
check: fmt vet lint test race

# Install to $GOPATH/bin, which dev.nix already puts on PATH.
install:
    go install ./cmd/lazynix

# Run from source.
run *ARGS:
    go run ./cmd/lazynix {{ARGS}}

# Builds the nix package that nixconfig will consume. Note this runs the test
# suite inside the sandbox, where nixos-rebuild is absent — the guards in
# requireNixOS are what keep that from failing the build.

# Build the nix package.
package:
    nix build .#default

# There is no way to compute the hash without a failed build, so this triggers
# one and reports what nix expected.

# Print the vendorHash to put in flake.nix after changing go.mod.
vendor-hash:
    @nix build .#default 2>&1 | grep -A1 'specified:' || echo "vendorHash is current"
