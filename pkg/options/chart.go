// Copyright © 2024 TeaChart Authors

package options

import (
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/yp05327/teachart/pkg/repo"
)

type ChartOptions struct {
	// Name is teachart name
	Name string
	// Version is the remote teachart version to use
	Version string
	// Commit is the remote teachart commit to use
	Commit string
	// URL is git url
	URL string
	// UserName is git login username
	UserName string
	// Password is git login password or privatekey passphrase
	Password string
	// PrivateKey is git login privatekey
	PrivateKey string
	// Dir is local dir to teachart, use for dev
	Dir string
}

// NewChartOptions returns a new ChartOptions
func NewChartOptions() *ChartOptions {
	return &ChartOptions{}
}

func (c *ChartOptions) GetAuthMethod() (transport.AuthMethod, error) {
	return repo.AuthOptions{Username: c.UserName, Password: c.Password, PrivateKeyPath: c.PrivateKey}.AuthMethod()
}
