package nix

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// Input is one entry from flake.lock.
//
// Age is measured against the lock's own lastModified, which is when the
// revision was *locked*, not when upstream last moved. So this answers "how
// long since I updated this input", not "how far behind am I" — those are
// different questions and only the first is answerable offline. Deliberately
// offline: the second needs a network round trip per input and a token to
// survive GitHub's rate limit.
type Input struct {
	Name         string
	Type         string // github, gitlab, tarball, path…
	Owner        string
	Repo         string
	Ref          string
	Rev          string
	LastModified time.Time
}

// Age since the revision was locked.
func (i Input) Age() time.Duration {
	if i.LastModified.IsZero() {
		return 0
	}
	return time.Since(i.LastModified)
}

// Source is a short human label: "owner/repo" where that makes sense, and the
// type otherwise. nixpkgs here is a release tarball rather than a github ref,
// so it has no owner or repo at all.
func (i Input) Source() string {
	if i.Owner != "" && i.Repo != "" {
		return i.Owner + "/" + i.Repo
	}
	return i.Type
}

// ShortRev is the first 7 characters, as git would show it. Tarball inputs
// often have no rev.
func (i Input) ShortRev() string {
	if len(i.Rev) < 7 {
		return i.Rev
	}
	return i.Rev[:7]
}

type lockFile struct {
	Nodes map[string]struct {
		Locked struct {
			Type         string `json:"type"`
			Owner        string `json:"owner"`
			Repo         string `json:"repo"`
			Ref          string `json:"ref"`
			Rev          string `json:"rev"`
			LastModified int64  `json:"lastModified"`
		} `json:"locked"`
	} `json:"nodes"`
	Root string `json:"root"`
}

// ReadLock parses flake.lock from a flake directory, oldest input first — the
// order that puts what most needs updating at the top.
//
// The root node is skipped: it is the flake itself and has no `locked` section.
// Duplicate-looking names (nixpkgs_2, nixpkgs_3) are kept as they appear rather
// than being merged, because they really are distinct pins — an input that did
// not `follows` and so locked its own nixpkgs.
func ReadLock(flakeDir string) ([]Input, error) {
	data, err := os.ReadFile(filepath.Join(flakeDir, "flake.lock"))
	if err != nil {
		return nil, fmt.Errorf("reading flake.lock: %w", err)
	}

	var lf lockFile
	if err := json.Unmarshal(data, &lf); err != nil {
		return nil, fmt.Errorf("parsing flake.lock: %w", err)
	}

	inputs := make([]Input, 0, len(lf.Nodes))
	for name, node := range lf.Nodes {
		if name == lf.Root || node.Locked.Type == "" {
			continue
		}
		in := Input{
			Name:  name,
			Type:  node.Locked.Type,
			Owner: node.Locked.Owner,
			Repo:  node.Locked.Repo,
			Ref:   node.Locked.Ref,
			Rev:   node.Locked.Rev,
		}
		if node.Locked.LastModified > 0 {
			in.LastModified = time.Unix(node.Locked.LastModified, 0)
		}
		inputs = append(inputs, in)
	}

	sort.Slice(inputs, func(a, b int) bool {
		if inputs[a].LastModified.Equal(inputs[b].LastModified) {
			return inputs[a].Name < inputs[b].Name
		}
		return inputs[a].LastModified.Before(inputs[b].LastModified)
	})

	return inputs, nil
}
