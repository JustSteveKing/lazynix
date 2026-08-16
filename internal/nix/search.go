package nix

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// SEARCHING NIXPKGS, AND THE PART THAT IS NOT JUST `nix search`.
//
// Finding a package is the easy half — `nix search nixpkgs foo --json` does
// that. The half nothing answers is "and do I already have it, at what
// version": on a config-managed NixOS the useful question about ripgrep is
// rarely "does it exist" and almost always "is it in my system already, and is
// mine older than the one in nixpkgs".
//
// lazynix already reads the running system's closure for its diffs, so it can
// answer that for free. Every result comes back annotated.

// SearchResult is one package from nixpkgs.
type SearchResult struct {
	// Attr is the flake attribute, with the `legacyPackages.<system>.` prefix
	// stripped — what you would write in a config, rather than what nix prints.
	Attr        string
	Name        string
	Version     string
	Description string

	// Installed is the version present in the closure searched against, empty
	// when the package is not in it.
	Installed string
}

// InstalledIsOlder reports whether the running system has an older version than
// nixpkgs offers.
//
// A string comparison, and deliberately not dressed up as more than that:
// version ordering is genuinely hard (1.10 vs 1.9, dates, -unstable suffixes)
// and getting it subtly wrong would be worse than not claiming to know. It is
// used only to nudge a row, never to decide anything.
func (r SearchResult) InstalledIsOlder() bool {
	return r.Installed != "" && r.Version != "" && r.Installed < r.Version
}

// rawSearchResult is what `nix search --json` emits, keyed by full attribute
// path.
type rawSearchResult struct {
	Description string `json:"description"`
	Pname       string `json:"pname"`
	Version     string `json:"version"`
}

// SearchArgs is the command a search runs, exposed for the same reason every
// other argv here is: so the UI can show it.
func SearchArgs(query string) []string {
	return []string{"nix", "search", "nixpkgs", query, "--json"}
}

// Search queries nixpkgs.
//
// The first call on a machine takes ten seconds or more while nix builds its
// evaluation cache; every call after is about a second. That is why the UI
// debounces rather than searching per keystroke, and why it says what it is
// doing on the first one.
func Search(ctx context.Context, query string) ([]SearchResult, error) {
	if strings.TrimSpace(query) == "" {
		return nil, nil
	}

	argv := SearchArgs(query)
	out, err := run(ctx, argv[0], argv[1:]...)
	if err != nil {
		return nil, fmt.Errorf("searching nixpkgs: %w", err)
	}

	var raw map[string]rawSearchResult
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, fmt.Errorf("parsing search results: %w", err)
	}

	results := make([]SearchResult, 0, len(raw))
	for attr, r := range raw {
		results = append(results, SearchResult{
			Attr:        shortAttr(attr),
			Name:        r.Pname,
			Version:     r.Version,
			Description: r.Description,
		})
	}

	// Exact name matches first, then alphabetically. nix returns them in map
	// order, which is to say none — and the package you searched for by name
	// belongs at the top rather than wherever the hash put it.
	q := strings.ToLower(strings.TrimSpace(query))
	sort.Slice(results, func(i, j int) bool {
		ei := strings.EqualFold(results[i].Name, q)
		ej := strings.EqualFold(results[j].Name, q)
		if ei != ej {
			return ei
		}
		return results[i].Attr < results[j].Attr
	})

	return results, nil
}

// shortAttr strips the `legacyPackages.<system>.` prefix nix reports, leaving
// what you would actually write in a configuration.
func shortAttr(attr string) string {
	for _, prefix := range []string{"legacyPackages.", "packages."} {
		if !strings.HasPrefix(attr, prefix) {
			continue
		}
		rest := attr[len(prefix):]
		// Drop the system component that follows.
		if i := strings.Index(rest, "."); i >= 0 {
			return rest[i+1:]
		}
		return rest
	}
	return attr
}

// AnnotateInstalled marks each result with the version present in a closure.
//
// Matching is by package NAME rather than by attribute, because the two do not
// correspond: `nix search` reports `bat-extras.batgrep` whose pname is
// `batgrep`, and the closure only knows the latter. Name is the only thing both
// sides agree on.
func AnnotateInstalled(results []SearchResult, closure Closure) []SearchResult {
	installed := make(map[string]string, len(closure.Paths))
	for _, p := range closure.Paths {
		if p.Name == "" {
			continue
		}
		// Keep the highest version when a name appears more than once, which is
		// normal — different dependents pulling in different versions.
		if existing, ok := installed[p.Name]; !ok || p.Version > existing {
			installed[p.Name] = p.Version
		}
	}

	for i, r := range results {
		if v, ok := installed[r.Name]; ok {
			// A package with no parseable version still counts as installed;
			// a space marks "present, version unknown" rather than absent.
			if v == "" {
				v = "·"
			}
			results[i].Installed = v
		}
	}
	return results
}

// ShellArgs opens a shell with a package available, without installing it
// anywhere.
//
// The honest thing to offer from a search on a config-managed NixOS: there is
// no `install` that would not fight the configuration. Trying it in a subshell
// is what you actually want before deciding to add it to a config file.
func ShellArgs(attr string) []string {
	return []string{"nix", "shell", "nixpkgs#" + attr}
}
