// Copyright © 2024 TeaChart Authors

package repo

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"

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
	found, err := hasChartFile(c.path)
	if err != nil {
		return fmt.Errorf("%w: Chart.yaml: %w", ErrNotChart, err)
	}
	if !found {
		return fmt.Errorf("%w: Chart.yaml not found", ErrNotChart)
	}
	data, err := os.ReadFile(filepath.Join(c.path, chartFile))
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
