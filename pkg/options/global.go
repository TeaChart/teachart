// Copyright © 2024 TeaChart Authors

package options

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	compose_cmd "github.com/docker/compose/v5/cmd/compose"
	"github.com/yp05327/teachart/pkg/app"
	"github.com/yp05327/teachart/pkg/values"
)

// GlobalOptions is the global configuration
type GlobalOptions struct {
	// ProjectDir is the project dir to the workspace
	ProjectDir string
	// ProjectName is the project name of docker compose
	ProjectName string
	// TempDirName is the folder name of saving generated docker compose files
	TempDirName string
	// Quiet is true if the output should be quiet
	Quiet bool
	// Debug is true if the output should be verbose
	Debug bool
	// LogLevel is the log level to use.
	LogLevel string

	// reposDirName is the folder next to the executable where earlier versions saved repos.
	reposDirName string
}

// NewGlobalOptions return a new globaloptions
func NewGlobalOptions(reposDirName string) *GlobalOptions {
	return &GlobalOptions{
		reposDirName: reposDirName,
	}
}

// GetProjectDir returns the projectdir flag
func (g *GlobalOptions) GetProjectDir() string {
	projectDir := g.ProjectDir
	if projectDir == "" {
		projectDir, _ = os.Getwd()
	}
	return projectDir
}

// GetProjectName returns the project name flag
func (g *GlobalOptions) GetProjectName() string {
	if g.ProjectName != "" {
		return g.ProjectName
	}
	return filepath.Base(g.GetProjectDir())
}

// GetTempDir returns the temp dir path
func (g *GlobalOptions) GetTempDir() string {
	return filepath.Join(g.GetProjectDir(), g.TempDirName)
}

// RepoRootDir returns the folder of the current user where new repos are saved
func (g *GlobalOptions) RepoRootDir() (string, error) {
	dir, err := userDir("XDG_DATA_HOME", ".local/share", "Library/Application Support")
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, app.DefaultUserDir, app.DefaultRepoDir), nil
}

// LegacyRepoRootDir returns the folder next to the executable, empty if it is unknown
func (g *GlobalOptions) LegacyRepoRootDir() string {
	path, err := os.Executable()
	if err != nil || g.reposDirName == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(path), g.reposDirName)
}

// DependencyCacheDir returns the folder of the current user where Git dependencies are cached
func (g *GlobalOptions) DependencyCacheDir() (string, error) {
	dir, err := userDir("XDG_CACHE_HOME", ".cache", "Library/Caches")
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, app.DefaultUserDir, app.DefaultDependencyDir), nil
}

// os.UserCacheDir fails on a relative XDG path, which the XDG specification says to ignore.
func userDir(xdgEnv, unixDir, darwinDir string) (string, error) {
	sub := unixDir
	switch runtime.GOOS {
	case "windows":
		dir := os.Getenv("LOCALAPPDATA")
		if !filepath.IsAbs(dir) {
			return "", errors.New("cannot determine the user directory: %LOCALAPPDATA% is not set to an absolute path")
		}
		return dir, nil
	case "darwin":
		sub = darwinDir
	default:
		if dir := os.Getenv(xdgEnv); filepath.IsAbs(dir) {
			return dir, nil
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot determine the user directory: %w", err)
	}
	if !filepath.IsAbs(home) {
		return "", fmt.Errorf("cannot determine the user directory: home directory %q is not an absolute path", home)
	}
	return filepath.Join(home, sub), nil
}

func (g *GlobalOptions) GetProjectOptions() *compose_cmd.ProjectOptions {
	return &compose_cmd.ProjectOptions{
		ProjectName: g.GetProjectName(),
		ProjectDir:  g.GetProjectDir(),
	}
}

func (g *GlobalOptions) GetTeaChart() *values.TeaChart {
	return &values.TeaChart{
		ProjectName: g.GetProjectName(),
		ProjectDir:  g.GetProjectDir(),
		TempDir:     g.GetTempDir(),
	}
}
