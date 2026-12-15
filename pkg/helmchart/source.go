// Copyright © 2024 TeaChart Authors

package helmchart

import (
	"errors"
	"os"
	"strings"

	"helm.sh/helm/v3/pkg/registry"
)

type SourceKind int

const (
	SourceLocal SourceKind = iota
	SourceRepo
	SourceOCI
	SourceGit
)

func (kind SourceKind) String() string {
	switch kind {
	case SourceLocal:
		return "local"
	case SourceRepo:
		return "repo"
	case SourceOCI:
		return "oci"
	case SourceGit:
		return "git"
	default:
		return "unknown"
	}
}

type Source struct {
	// Ref is the positional argument, or the --dir value.
	Ref     string
	RepoURL string
	// Version is "" or "latest" for the newest version, otherwise a semver constraint.
	Version  string
	Username string
	Password string
}

// Kind gives an existing local path priority over every other interpretation.
func (s Source) Kind() SourceKind {
	if _, err := os.Stat(s.Ref); err == nil {
		return SourceLocal
	}
	if registry.IsOCI(s.Ref) {
		return SourceOCI
	}
	if s.RepoURL != "" {
		return SourceRepo
	}
	return SourceGit
}

func (s Source) Validate() error {
	if s.RepoURL != "" && registry.IsOCI(s.Ref) {
		if _, err := os.Stat(s.Ref); err != nil {
			return errors.New("--repo and an OCI reference cannot be used together, use only one of them")
		}
	}
	return nil
}

func (s Source) chartVersion() string {
	version := strings.TrimSpace(s.Version)
	if version == "latest" {
		return ""
	}
	return version
}
