package nix

import (
	"context"
	"strings"
	"testing"
	"time"
)

// The attribute nix reports is not the attribute you would write in a config —
// it carries a `legacyPackages.<system>.` prefix that is noise everywhere
// except inside nix search's own output.
func TestShortAttr(t *testing.T) {
	cases := map[string]string{
		"legacyPackages.x86_64-linux.ripgrep":            "ripgrep",
		"legacyPackages.x86_64-linux.bat-extras.batgrep": "bat-extras.batgrep",
		"legacyPackages.aarch64-darwin.vim":              "vim",
		"packages.x86_64-linux.default":                  "default",

		// Anything else is passed through rather than guessed at.
		"ripgrep": "ripgrep",
		"":        "",
	}

	for in, want := range cases {
		if got := shortAttr(in); got != want {
			t.Errorf("shortAttr(%q) = %q, want %q", in, got, want)
		}
	}
}

// THE COLUMN THAT MAKES THIS MORE THAN A `nix search` WRAPPER.
//
// Matching is by package NAME, not attribute: nix search reports
// `bat-extras.batgrep` whose pname is `batgrep`, and a closure only knows the
// latter. Matching on the attribute would mark everything as absent.
func TestAnnotateInstalled(t *testing.T) {
	const hash = "sdg18bn42dlvlfdg2vxpbw33i0spx05i"

	closure := Closure{Paths: map[string]Package{}}
	closure.add("/nix/store/"+hash+"-ripgrep-14.1.0", 100)
	closure.add("/nix/store/"+hash+"-batgrep-2024.08.24", 100)
	closure.add("/nix/store/"+hash+"-etc", 100) // no version

	results := AnnotateInstalled([]SearchResult{
		{Attr: "ripgrep", Name: "ripgrep", Version: "15.2.0"},
		{Attr: "bat-extras.batgrep", Name: "batgrep", Version: "2024.08.24"},
		{Attr: "ripgrep-all", Name: "ripgrep-all", Version: "0.10.10"},
		{Attr: "etc", Name: "etc"},
	}, closure)

	byAttr := map[string]SearchResult{}
	for _, r := range results {
		byAttr[r.Attr] = r
	}

	if got := byAttr["ripgrep"].Installed; got != "14.1.0" {
		t.Errorf("ripgrep installed = %q, want 14.1.0", got)
	}
	// Matched through the pname despite a dotted attribute.
	if got := byAttr["bat-extras.batgrep"].Installed; got != "2024.08.24" {
		t.Errorf("batgrep installed = %q, want 2024.08.24", got)
	}
	// Not present must stay empty rather than becoming a zero version.
	if got := byAttr["ripgrep-all"].Installed; got != "" {
		t.Errorf("ripgrep-all installed = %q, want empty", got)
	}
	// Present but versionless is still present.
	if got := byAttr["etc"].Installed; got == "" {
		t.Error("a versionless installed package was reported as absent")
	}

	// An older local version is worth nudging; an equal one is not.
	if !byAttr["ripgrep"].InstalledIsOlder() {
		t.Error("14.1.0 vs 15.2.0 was not reported as older")
	}
	if byAttr["bat-extras.batgrep"].InstalledIsOlder() {
		t.Error("an equal version was reported as older")
	}
	if byAttr["ripgrep-all"].InstalledIsOlder() {
		t.Error("a package that is not installed was reported as older")
	}
}

func TestSearchArgs(t *testing.T) {
	argv := SearchArgs("ripgrep")
	joined := strings.Join(argv, " ")

	if argv[0] == "sudo" {
		t.Error("search does not need root")
	}
	if !strings.Contains(joined, "nix search nixpkgs ripgrep") {
		t.Errorf("argv = %v", argv)
	}
	if !strings.Contains(joined, "--json") {
		t.Errorf("search does not ask for JSON: %v", argv)
	}
}

// Trying a package must not install it anywhere — on a config-managed NixOS a
// package belongs in a file, and an imperative profile would fight it.
func TestShellArgsInstallsNothing(t *testing.T) {
	argv := ShellArgs("ripgrep")

	if argv[0] == "sudo" {
		t.Errorf("trying a package is privileged: %v", argv)
	}
	joined := strings.Join(argv, " ")
	if strings.Contains(joined, "profile") || strings.Contains(joined, "install") {
		t.Errorf("this installs something: %v", argv)
	}
	if !strings.Contains(joined, "nix shell nixpkgs#ripgrep") {
		t.Errorf("argv = %v", argv)
	}
}

// An empty query must not shell out at all — nix search with no term returns
// the whole of nixpkgs.
func TestSearchIgnoresAnEmptyQuery(t *testing.T) {
	for _, q := range []string{"", "   ", "\t"} {
		results, err := Search(context.Background(), q)
		if err != nil {
			t.Errorf("Search(%q) errored: %v", q, err)
		}
		if len(results) != 0 {
			t.Errorf("Search(%q) returned %d results", q, len(results))
		}
	}
}

// Against real nixpkgs. Slow on a cold cache, so it is skippable.
func TestSearchAgainstNixpkgs(t *testing.T) {
	requireNixOS(t)
	if testing.Short() {
		t.Skip("skipping the real search in -short mode")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	results, err := Search(ctx, "ripgrep")
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) == 0 {
		t.Fatal("no results for ripgrep")
	}

	// The exact name match sorts first — nix returns them in map order, which
	// is to say none, and the thing you searched for belongs at the top.
	if results[0].Name != "ripgrep" {
		t.Errorf("first result is %q, want the exact match", results[0].Name)
	}
	if results[0].Attr != "ripgrep" {
		t.Errorf("attribute is %q, want it stripped to ripgrep", results[0].Attr)
	}

	for _, r := range results {
		if r.Attr == "" {
			t.Error("a result has no attribute")
		}
		if strings.HasPrefix(r.Attr, "legacyPackages") {
			t.Errorf("an attribute kept its prefix: %s", r.Attr)
		}
	}

	t.Logf("%d results, first: %s %s — %s",
		len(results), results[0].Attr, results[0].Version, results[0].Description)
}
