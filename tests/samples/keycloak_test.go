//go:build samples

package samples_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
)

func consoleLogin(ctx context.Context, base string) error {
	const console = "security-admin-console"
	redirect := base + "/admin/master/console/"
	jar, err := cookiejar.New(nil)
	if err != nil {
		return err
	}
	session := http.Client{Jar: jar, Timeout: client.Timeout, CheckRedirect: client.CheckRedirect}
	verifier := rand.Text() + rand.Text()
	digest := sha256.Sum256([]byte(verifier))
	state := rand.Text()
	params := url.Values{
		"client_id": {console}, "redirect_uri": {redirect}, "state": {state},
		"response_type": {"code"}, "scope": {"openid"},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(digest[:])},
		"code_challenge_method": {"S256"},
	}
	auth, err := http.NewRequestWithContext(ctx, http.MethodGet, base+oidcPath+"auth?"+params.Encode(), nil)
	if err != nil {
		return fmt.Errorf("invalid Keycloak authorization URL")
	}
	form, err := doRequest(&session, auth)
	if err != nil {
		return err
	}
	action, err := loginAction(auth.URL, form)
	if err != nil {
		return err
	}
	credentials := url.Values{"username": {"admin"}, "password": {fixturePassword}}
	login, err := http.NewRequestWithContext(ctx, http.MethodPost, action, strings.NewReader(credentials.Encode()))
	if err != nil {
		return fmt.Errorf("invalid Keycloak login request")
	}
	login.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := session.Do(login)
	if err != nil {
		return fmt.Errorf("Keycloak login submission failed")
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound && resp.StatusCode != http.StatusSeeOther {
		return fmt.Errorf("expected Keycloak login redirect, got HTTP %d", resp.StatusCode)
	}
	location, err := resp.Location()
	if err != nil {
		return fmt.Errorf("missing or invalid Keycloak login redirect")
	}
	query := location.Query()
	location.RawQuery = ""
	if location.String() != redirect || query.Get("state") != state || query.Get("code") == "" {
		return fmt.Errorf("Keycloak did not return a matching console authorization redirect")
	}
	if err := checkRealmAccess(ctx, base, url.Values{
		"client_id": {console}, "redirect_uri": {redirect}, "grant_type": {"authorization_code"},
		"code": {query.Get("code")}, "code_verifier": {verifier},
	}); err != nil {
		return fmt.Errorf("security-admin-console: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, redirect, nil)
	if err != nil {
		return err
	}
	page, err := doRequest(&session, req)
	if err != nil {
		return err
	}
	if !bytes.Contains(page, []byte(`data-page-id="admin"`)) {
		return fmt.Errorf("missing Keycloak admin console markup")
	}
	return nil
}

func loginAction(origin *url.URL, page []byte) (string, error) {
	for i := bytes.Index(page, []byte("<form")); i >= 0; i = bytes.Index(page, []byte("<form")) {
		decoder := xml.NewDecoder(bytes.NewReader(page[i:]))
		decoder.Strict = false
		decoder.Entity = xml.HTMLEntity
		token, err := decoder.RawToken()
		page = page[i+len("<form"):]
		form, ok := token.(xml.StartElement)
		if err != nil || !ok || form.Name.Local != "form" {
			continue
		}
		attrs := make(map[string]string)
		for _, attr := range form.Attr {
			attrs[attr.Name.Local] = attr.Value
		}
		if attrs["id"] != "kc-form-login" || !strings.EqualFold(attrs["method"], "post") {
			continue
		}
		action, err := origin.Parse(attrs["action"])
		if err != nil || action.Scheme != origin.Scheme || action.Host != origin.Host || action.User != nil || action.Path != "/realms/master/login-actions/authenticate" {
			return "", fmt.Errorf("unexpected Keycloak login form action")
		}
		return action.String(), nil
	}
	return "", fmt.Errorf("Keycloak login form not found")
}
