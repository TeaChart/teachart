// Copyright © 2024 TeaChart Authors

package repo

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"gopkg.in/yaml.v3"
)

func (c *Client) Init(url string) error {
	if c.path == "" {
		return fmt.Errorf("init repo failed: repo path is empty")
	}

	var err error
	c.gitRepo, err = git.PlainInit(c.path, false)
	if err != nil {
		return err
	}

	remote, err := c.gitRepo.CreateRemote(&config.RemoteConfig{
		Name:   c.remoteName,
		URLs:   []string{url},
		Mirror: false,
	})
	if err != nil {
		return err
	}
	return remote.Config().Validate()
}

func (c *Client) ValidateChart() error {
	entries, err := os.ReadDir(c.path)
	if err != nil {
		return fmt.Errorf("%w: Chart.yaml: %w", ErrNotChart, err)
	}
	if !slices.ContainsFunc(entries, func(entry os.DirEntry) bool { return entry.Name() == "Chart.yaml" }) {
		return fmt.Errorf("%w: Chart.yaml not found", ErrNotChart)
	}
	data, err := os.ReadFile(filepath.Join(c.path, "Chart.yaml"))
	if err != nil {
		return fmt.Errorf("%w: Chart.yaml: %w", ErrNotChart, err)
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	for {
		var document any
		err := decoder.Decode(&document)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%w: Chart.yaml: %w", ErrNotChart, err)
		}
	}
}
