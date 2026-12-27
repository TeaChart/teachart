// Copyright © 2024 TeaChart Authors

package helmchart

import (
	"errors"
	"fmt"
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
	if isOCIAddress(s.RepoURL) {
		if err := checkOCICredentials(s.RepoURL); err != nil {
			return err
		}
	}
	if isOCIAddress(s.Ref) {
		if _, err := os.Stat(s.Ref); err != nil {
			if err := checkOCICredentials(s.Ref); err != nil {
				return err
			}
		}
	}
	if s.RepoURL != "" && registry.IsOCI(s.Ref) {
		if _, err := os.Stat(s.Ref); err != nil {
			return errors.New("--repo and an OCI reference cannot be used together, use only one of them")
		}
	}
	return nil
}

// isOCIAddress also accepts an uppercase scheme, which Helm does not treat as OCI but may still precede a password.
func isOCIAddress(ref string) bool {
	scheme, _, found := strings.Cut(ref, "://")
	return found && strings.EqualFold(scheme, registry.OCIScheme)
}

// checkOCICredentials names only the host in its error, since the rest of ref may contain a password.
func checkOCICredentials(ref string) error {
	address := digestSuffix.ReplaceAllString(ref, "")
	at := strings.LastIndex(address, "@")
	if at < 0 {
		return nil
	}
	shown := ""
	if !strings.ContainsAny(address, "?#") {
		host, _, _ := strings.Cut(address[at+1:], "/")
		shown = fmt.Sprintf(" for %q", host)
	}
	return fmt.Errorf("invalid OCI address%s: only a digest can follow \"@\". Pass credentials with --username and --password instead", shown)
}

func (s Source) chartVersion() string {
	version := strings.TrimSpace(s.Version)
	if version == "latest" {
		return ""
	}
	return version
}
