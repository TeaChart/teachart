// Copyright © 2026 TeaChart Authors

package repo

import (
	"fmt"

	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/go-git/go-git/v5/plumbing/transport/ssh"
)

type AuthOptions struct {
	Username       string
	Password       string
	PrivateKeyPath string
}

func (a AuthOptions) AuthMethod() (transport.AuthMethod, error) {
	if a.PrivateKeyPath != "" {
		key, err := ssh.NewPublicKeysFromFile("git", a.PrivateKeyPath, a.Password)
		if err != nil {
			return nil, fmt.Errorf("private key %s: %w", a.PrivateKeyPath, err)
		}
		return key, nil
	}
	if a.Username != "" {
		return &http.BasicAuth{Username: a.Username, Password: a.Password}, nil
	}
	return nil, nil
}
