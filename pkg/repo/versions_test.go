// Copyright © 2026 TeaChart Authors

package repo

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/go-git/go-git/v5/plumbing/transport/ssh"
	"github.com/stretchr/testify/require"
)

type tagRemote struct {
	*Client
	t *testing.T
}

func newTagRemote(t *testing.T) tagRemote {
	t.Helper()
	c := NewClient(t.TempDir(), NewClientOptions{})
	require.NoError(t, c.Init("file:///unused"))
	return tagRemote{c, t}
}

func (r tagRemote) signature(day int) *object.Signature {
	return &object.Signature{Name: "test", Email: "test@example.org", When: time.Date(2026, 1, day, 0, 0, 0, 0, time.UTC)}
}

func (r tagRemote) commit(day int) plumbing.Hash {
	r.t.Helper()
	w, err := r.gitRepo.Worktree()
	require.NoError(r.t, err)
	hash, err := w.Commit("commit", &git.CommitOptions{Author: r.signature(day), AllowEmptyCommits: true})
	require.NoError(r.t, err)
	return hash
}

func (r tagRemote) tag(name string, hash plumbing.Hash) {
	r.t.Helper()
	require.NoError(r.t, r.gitRepo.Storer.SetReference(plumbing.NewHashReference(plumbing.NewTagReferenceName(name), hash)))
}

func (r tagRemote) store(o interface {
	Encode(plumbing.EncodedObject) error
}) plumbing.Hash {
	r.t.Helper()
	encoded := r.gitRepo.Storer.NewEncodedObject()
	require.NoError(r.t, o.Encode(encoded))
	hash, err := r.gitRepo.Storer.SetEncodedObject(encoded)
	require.NoError(r.t, err)
	return hash
}

func (r tagRemote) annotate(name string, target plumbing.Hash, kind plumbing.ObjectType) plumbing.Hash {
	r.t.Helper()
	hash := r.store(&object.Tag{Name: name, Tagger: *r.signature(28), Message: name, TargetType: kind, Target: target})
	r.tag(name, hash)
	return hash
}

func (r tagRemote) list() *RemoteTags {
	r.t.Helper()
	tags, err := ListRemoteTags(r.t.Context(), r.Path(), nil)
	require.NoError(r.t, err)
	return tags
}

func gitHTTPHandler(t *testing.T, dir string) http.Handler {
	t.Helper()
	path, err := exec.LookPath("git")
	require.NoError(t, err)
	return &cgi.Handler{
		Path: path,
		Args: []string{"http-backend"},
		Env:  []string{"GIT_PROJECT_ROOT=" + dir, "GIT_HTTP_EXPORT_ALL=1"},
	}
}

func useEmptyTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	setTempDir(t, dir)
	return dir
}

func requireEmptyDir(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, entries)
}

func TestVersionsCandidates(t *testing.T) {
	remote := newTagRemote(t)
	first := remote.commit(1)
	remote.tag("web-1.0.0", first)
	remote.tag("web-1.2.0", remote.commit(2))
	remote.tag("db-3.0.0", remote.commit(3))
	tags := remote.list()
	require.Equal(t, []TagCandidate{
		{Name: "db-3.0.0", Version: "db-3.0.0"},
		{Name: "web-1.0.0", Version: "web-1.0.0"},
		{Name: "web-1.2.0", Version: "web-1.2.0"},
	}, tags.Candidates())

	candidates := []TagCandidate{
		{Name: "web-1.0.0", Version: "1.0.0"},
		{Name: "web-1.2.0", Version: "1.2.0"},
		{Name: "web-9.0.0", Version: "9.0.0"},
	}
	list, err := tags.Versions(t.Context(), candidates)
	require.NoError(t, err)
	require.Equal(t, []string{"web-1.2.0", "web-1.0.0"}, tagNames(list.Versions))
	require.Equal(t, "1.2.0", list.Versions[0].Version)
	require.Equal(t, "1.0.0", list.Versions[1].Version)
	require.Equal(t, "web-1.2.0", list.Latest.Name)
	require.Equal(t, "1.2.0", list.Latest.Version)

	current, err := tags.Current(t.Context(), candidates, first.String())
	require.NoError(t, err)
	require.Equal(t, &TagCandidate{Name: "web-1.0.0", Version: "1.0.0"}, current)
}

func TestVersionsOrder(t *testing.T) {
	type tag struct {
		name string
		day  int // 0 tags a tree
	}
	for _, tc := range []struct {
		name   string
		tags   []tag
		want   []string
		latest string
	}{
		{"stable", []tag{{"v1.0.0", 1}, {"v2.0.0", 2}, {"v1.0.5", 3}, {"nightly", 4}}, []string{"v2.0.0", "v1.0.5", "v1.0.0"}, "v2.0.0"},
		{"prereleases interleaved", []tag{{"v1.0.0", 1}, {"v2.0.0-rc.1", 2}, {"v2.0.0", 3}, {"v2.1.0-rc.1", 4}}, []string{"v2.1.0-rc.1", "v2.0.0", "v2.0.0-rc.1", "v1.0.0"}, "v2.0.0"},
		{"only prereleases", []tag{{"v1.0.0-rc.2", 1}, {"v1.0.0-rc.10", 2}, {"v1.0.0-beta", 3}}, []string{"v1.0.0-rc.10", "v1.0.0-rc.2", "v1.0.0-beta"}, "v1.0.0-rc.10"},
		{"no versions", []tag{{"blue", 2}, {"green", 3}, {"tree", 0}, {"red", 1}}, []string{"green", "blue", "red"}, "green"},
		{"equal versions", []tag{{"v1.0.0", 1}, {"1.0.0", 2}, {"0.9.0", 3}, {"v0.9.0", 4}}, []string{"1.0.0", "v1.0.0", "v0.9.0", "0.9.0"}, "1.0.0"},
		{"case differs", []tag{{"Blue", 1}, {"blue", 2}}, []string{"blue", "Blue"}, "blue"},
		{"tops are not commits", []tag{{"v3.0.0", 0}, {"v2.0.0", 0}, {"v1.0.0", 1}, {"v4.0.0-rc.1", 0}, {"v1.1.0-rc.1", 2}}, []string{"v1.1.0-rc.1", "v1.0.0"}, "v1.0.0"},
		{"equal version is not a commit", []tag{{"v1.0.0", 0}, {"1.0.0", 1}}, []string{"1.0.0"}, "1.0.0"},
		{"no version is a commit", []tag{{"v1.0.0", 0}, {"nightly", 1}}, []string{"nightly"}, "nightly"},
		{"nothing is a commit", []tag{{"v1.0.0", 0}}, nil, ""},
		{"no tags", nil, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			remote := newTagRemote(t)
			remote.commit(20)
			tree := remote.store(&object.Tree{})
			targets := make(map[string]plumbing.Hash)
			for _, tag := range tc.tags {
				targets[tag.name] = tree
				if tag.day != 0 {
					targets[tag.name] = remote.commit(tag.day)
				}
			}
			// Loose refs cannot differ only by case on every file system.
			var packed strings.Builder
			for name, hash := range targets {
				packed.WriteString(hash.String() + " refs/tags/" + name + "\n")
			}
			require.NoError(t, os.WriteFile(filepath.Join(remote.Path(), ".git", "packed-refs"), []byte(packed.String()), 0644))

			temp := useEmptyTempDir(t)
			tags := remote.list()
			candidates := tags.Candidates()
			list, err := tags.Versions(t.Context(), candidates)
			require.NoError(t, err)
			require.Equal(t, append([]string{}, tc.want...), tagNames(list.Versions))
			if tc.latest == "" {
				require.Nil(t, list.Latest)
			} else {
				require.Equal(t, tc.latest, list.Latest.Name)
			}
			require.Equal(t, tags.Candidates(), candidates)
			requireEmptyDir(t, temp)
		})
	}
}

func TestVersionsEmptyRemote(t *testing.T) {
	tags := newTagRemote(t).list()
	require.Empty(t, tags.Candidates())
	list, err := tags.Versions(t.Context(), tags.Candidates())
	require.NoError(t, err)
	require.Equal(t, &VersionList{}, list)
	current, err := tags.Current(t.Context(), tags.Candidates(), strings.Repeat("1", 40))
	require.NoError(t, err)
	require.Nil(t, current)
}

func TestVersionsAnnotatedTags(t *testing.T) {
	remote := newTagRemote(t)
	older, newer := remote.commit(1), remote.commit(2)
	remote.annotate("1.0.0", newer, plumbing.CommitObject)
	inner := remote.annotate("inner", older, plumbing.CommitObject)
	remote.annotate("v1.0.0", inner, plumbing.TagObject)
	remote.annotate("v2.0.0", remote.store(&object.Tree{}), plumbing.TreeObject)

	tags := remote.list()
	list, err := tags.Versions(t.Context(), tags.Candidates())
	require.NoError(t, err)
	require.Equal(t, []string{"1.0.0", "v1.0.0"}, tagNames(list.Versions))
	require.True(t, list.Versions[1].CommitTime.Equal(remote.signature(1).When))

	for hash, want := range map[plumbing.Hash]string{newer: "1.0.0", older: "v1.0.0"} {
		current, err := tags.Current(t.Context(), tags.Candidates(), hash.String())
		require.NoError(t, err)
		require.Equal(t, want, current.Name)
	}
}

func TestVersionsCurrent(t *testing.T) {
	remote := newTagRemote(t)
	tagged, untagged := remote.commit(1), remote.commit(2)
	for _, name := range []string{"stable", "v1.0.0", "v1.1.0", "v2.0.0-rc.1"} {
		remote.tag(name, tagged)
	}
	tags := remote.list()
	current, err := tags.Current(t.Context(), tags.Candidates(), tagged.String())
	require.NoError(t, err)
	require.Equal(t, "v1.1.0", current.Name)
	for _, commit := range []string{untagged.String(), ""} {
		current, err = tags.Current(t.Context(), tags.Candidates(), commit)
		require.NoError(t, err)
		require.Nil(t, current)
	}
}

func TestVersionsRedirectDropsCredentials(t *testing.T) {
	remote := newTagRemote(t)
	remote.tag("v1.0.0", remote.commit(1))
	var mu sync.Mutex
	var methods []string
	backend := gitHTTPHandler(t, remote.Path())
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		methods = append(methods, r.Method)
		mu.Unlock()
		if r.Header.Get("Authorization") != "" {
			t.Error("credentials reached another host")
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(target.Close)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, password, _ := r.BasicAuth(); user != "test-user" || password != "test-secret" {
			t.Error("credentials did not reach the origin")
		}
		http.Redirect(w, r, target.URL+r.URL.RequestURI(), http.StatusFound)
	}))
	t.Cleanup(origin.Close)

	withUser, err := url.Parse(origin.URL + "/.git")
	require.NoError(t, err)
	withUser.User = url.UserPassword("test-user", "test-secret")
	for remoteURL, auth := range map[string]transport.AuthMethod{
		origin.URL + "/.git": &githttp.BasicAuth{Username: "test-user", Password: "test-secret"},
		withUser.String():    nil,
	} {
		mu.Lock()
		methods = nil
		mu.Unlock()
		tags, err := ListRemoteTags(t.Context(), remoteURL, auth)
		require.NoError(t, err)
		list, err := tags.Versions(t.Context(), tags.Candidates())
		require.NoError(t, err)
		require.Equal(t, "v1.0.0", list.Latest.Name)
		mu.Lock()
		require.Contains(t, methods, http.MethodPost)
		mu.Unlock()
	}
}

func TestVersionsErrorsHideCredentials(t *testing.T) {
	status := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, _ := r.BasicAuth()
		w.WriteHeader(status)
		_, _ = io.WriteString(w, user+":"+password)
	}))
	t.Cleanup(server.Close)
	host := strings.TrimPrefix(server.URL, "http://")
	for _, tc := range []struct {
		name, url string
		status    int
		want      error
	}{
		{"unauthorized", "http://test-user:test-secret@" + host, http.StatusUnauthorized, transport.ErrAuthenticationRequired},
		{"forbidden", "http://test-user:test-secret@" + host, http.StatusForbidden, transport.ErrAuthorizationFailed},
		{"not found", "http://test-user:test-secret@" + host, http.StatusNotFound, transport.ErrRepositoryNotFound},
		{"server error", "http://test-user:test-secret@" + host, http.StatusInternalServerError, nil},
		{"unreachable", "http://test-user:test-secret@127.0.0.1:0/repo", 0, nil},
		{"username only", "http://test-user@127.0.0.1:0/repo", 0, nil},
		{"escaped", "http://test-user:test-secret%2F%40@127.0.0.1:0/repo", 0, nil},
		{"unparsable", "http://test-user:test-secret@host:port/repo", 0, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status = tc.status
			_, err := ListRemoteTags(t.Context(), tc.url, nil)
			require.Error(t, err)
			if tc.want != nil {
				require.ErrorIs(t, err, tc.want)
			}
			for ; err != nil; err = unwrap(err) {
				require.NotContains(t, err.Error(), "test-user")
				require.NotContains(t, err.Error(), "test-secret")
			}
		})
	}
}

func unwrap(err error) error {
	if wrapper, ok := err.(interface{ Unwrap() error }); ok {
		return wrapper.Unwrap()
	}
	return nil
}

func requireStops(t *testing.T, start <-chan struct{}, query func(context.Context) error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- query(ctx) }()
	select {
	case <-start:
	case err := <-done:
		t.Fatalf("query ended before it was canceled: %v", err)
	case <-time.After(30 * time.Second):
		t.Fatal("query did not reach the remote")
	}
	cancel()
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(10 * time.Second):
		t.Fatal("query ignored cancellation")
	}
}

func TestVersionsCancelSSHConnect(t *testing.T) {
	knownHosts := filepath.Join(t.TempDir(), "known_hosts")
	require.NoError(t, os.WriteFile(knownHosts, nil, 0600))
	t.Setenv("SSH_KNOWN_HOSTS", knownHosts)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	accepted := make(chan struct{})
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		close(accepted)
		<-release
		_ = conn.Close()
	}()
	requireStops(t, accepted, func(ctx context.Context) error {
		_, err := ListRemoteTags(ctx, "ssh://git@"+listener.Addr().String()+"/repo", &ssh.Password{User: "git", Password: "test-secret"})
		return err
	})
}

func TestVersionsCancelFetch(t *testing.T) {
	remote := newTagRemote(t)
	remote.tag("v1.0.0", remote.commit(1))
	backend := gitHTTPHandler(t, remote.Path())
	fetching := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			_, _ = io.Copy(io.Discard, r.Body)
			close(fetching)
			<-release
			return
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(release) })

	temp := useEmptyTempDir(t)
	tags, err := ListRemoteTags(t.Context(), server.URL+"/.git", nil)
	require.NoError(t, err)
	requireStops(t, fetching, func(ctx context.Context) error {
		_, err := tags.Versions(ctx, tags.Candidates())
		return err
	})
	requireEmptyDir(t, temp)
}

func TestVersionsFetchFailureRemovesTempDir(t *testing.T) {
	remote := newTagRemote(t)
	remote.tag("v1.0.0", remote.commit(1))
	tags := remote.list()
	require.NoError(t, remote.gitRepo.Storer.RemoveReference(plumbing.NewTagReferenceName("v1.0.0")))
	temp := useEmptyTempDir(t)
	_, err := tags.Versions(t.Context(), tags.Candidates())
	require.Error(t, err)
	requireEmptyDir(t, temp)
}
