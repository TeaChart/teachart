//go:build samples

package samples_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"
)

var client = http.Client{
	Timeout:       10 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func request(ctx context.Context, endpoint, user string, form url.Values) ([]byte, error) {
	method := http.MethodGet
	if form != nil {
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	if user != "" {
		req.SetBasicAuth(user, fixturePassword)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	return doRequest(&client, req)
}

var errNoResponse = errors.New("no HTTP response")

func connectionLostBeforeResponse(err error) bool {
	return errors.Is(err, errNoResponse) && (errors.Is(err, syscall.ECONNREFUSED) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF))
}

func doRequest(c *http.Client, req *http.Request) ([]byte, error) {
	resp, err := c.Do(req)
	if err != nil {
		// Keep authentication query parameters out of failure logs.
		if u, ok := err.(*url.Error); ok {
			err = u.Err
		}
		if resp == nil {
			return nil, fmt.Errorf("%s %s: %w: %w", req.Method, req.URL.Path, errNoResponse, err)
		}
		return nil, fmt.Errorf("%s %s failed: %w", req.Method, req.URL.Path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s returned HTTP %d", req.URL.Path, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 2<<20))
}

func giteaPage(ctx context.Context, base string) error {
	page, err := request(ctx, base+"/", "", nil)
	if err != nil {
		return err
	}
	if !strings.Contains(string(page), "Gitea") {
		return fmt.Errorf("missing Gitea homepage")
	}
	return nil
}

func (s sample) checkWeb(ctx context.Context, base, management string) error {
	switch s.name {
	case "gitea":
		if err := giteaPage(ctx, base); err != nil {
			return err
		}
		return admin(ctx, base+"/api/v1/user", "gitea_admin", "is_admin")
	case "grafana":
		if err := health(ctx, base+"/api/health", "database", "ok"); err != nil {
			return err
		}
		return admin(ctx, base+"/api/user", "admin", "isGrafanaAdmin")
	case "keycloakx":
		if err := health(ctx, management+"/health/ready", "status", "UP"); err != nil {
			return err
		}
		return keycloakAdmin(ctx, base)
	}
	return fmt.Errorf("no web check for %s", s.name)
}

func keycloakAdmin(ctx context.Context, base string) error {
	if err := checkRealmAccess(ctx, base, url.Values{
		"client_id": {"admin-cli"}, "grant_type": {"password"},
		"username": {"admin"}, "password": {fixturePassword},
	}); err != nil {
		return fmt.Errorf("admin-cli: %w", err)
	}
	return consoleLogin(ctx, base)
}

const oidcPath = "/realms/master/protocol/openid-connect/"

func checkRealmAccess(ctx context.Context, base string, grant url.Values) error {
	body, err := request(ctx, base+oidcPath+"token", "", grant)
	if err != nil {
		return err
	}
	var token struct {
		Access string `json:"access_token"`
	}
	if json.Unmarshal(body, &token) != nil || token.Access == "" {
		return fmt.Errorf("Keycloak did not issue an access token")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/admin/realms/master", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token.Access)
	body, err = doRequest(&client, req)
	if err != nil {
		return err
	}
	var realm struct {
		Name string `json:"realm"`
	}
	if json.Unmarshal(body, &realm) != nil || realm.Name != "master" {
		return fmt.Errorf("Keycloak admin API did not return the master realm")
	}
	return nil
}

func health(ctx context.Context, endpoint, key, want string) error {
	body, err := request(ctx, endpoint, "", nil)
	if err != nil {
		return err
	}
	var result map[string]any
	if json.Unmarshal(body, &result) != nil || result[key] != want {
		return fmt.Errorf("expected %s=%s at %s", key, want, endpoint)
	}
	return nil
}

func admin(ctx context.Context, endpoint, user, flag string) error {
	body, err := request(ctx, endpoint, user, nil)
	if err != nil {
		return err
	}
	var result map[string]any
	if json.Unmarshal(body, &result) != nil || result["login"] != user || result[flag] != true {
		return fmt.Errorf("administrator identity not confirmed by %s", endpoint)
	}
	return nil
}
