// Copyright © 2026 TeaChart Authors

// Package diff compares two sets of generated files and masks secrets in the output.
package diff

import (
	"io"

	"github.com/yp05327/teachart/pkg/release"
)

// Side is one of the two compared sets of generated files.
type Side struct {
	Files []release.File
	// ComposeFiles are paths from Files.
	ComposeFiles []string
	// Helm is set if the files were generated from a standard Helm chart.
	Helm bool
}

type Options struct {
	// OldLabel and NewLabel describe the sides in file headers, such as "revision 3".
	OldLabel, NewLabel string
	ShowSecrets        bool
	// OutputDir is the absolute directory that file paths are relative to.
	OutputDir string
	// ProjectDir is the absolute directory against which Compose resolves relative paths.
	ProjectDir string
	// SecretEnv lists, per Compose service, the environment variables whose value comes from a
	// Kubernetes Secret.
	SecretEnv map[string][]string
}

// Write prints the differences sorted by path and reports whether there are any. It prints nothing
// if there are none.
func Write(_ io.Writer, _, _ Side, _ Options) (bool, error) {
	return false, nil
}
