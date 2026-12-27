// Copyright © 2026 TeaChart Authors

package helmchart

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/yp05327/teachart/internal/query"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/registry"
	"oras.land/oras-go/v2/errdef"
	orasregistry "oras.land/oras-go/v2/registry"
)

type PushOptions struct {
	// Username and Password are sent only to the target registry. If both are empty, saved logins are used.
	Username string
	Password string
	// Force overwrites an existing version without checking for it.
	Force bool
}

type PushedChart struct {
	// Ref has no scheme, and "_" instead of "+" in the tag.
	Ref    string
	Digest string
}

// Push uploads a packaged TeaChart chart unchanged to target/<name>:<version>, where target is an
// oci:// address. It validates all input before the first request.
func Push(ctx context.Context, archive, target string, opts PushOptions) (*PushedChart, error) {
	if (opts.Username == "") != (opts.Password == "") {
		return nil, errors.New("--username and --password must be used together")
	}
	base, err := pushTarget(target)
	if err != nil {
		return nil, err
	}
	data, modified, err := readArchive(archive)
	if err != nil {
		return nil, err
	}
	ch, err := loader.LoadArchive(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("cannot load chart archive %s: %w", archive, err)
	}
	if err := checkPackage(ch, "push"); err != nil {
		return nil, err
	}
	ref, err := pushReference(base, ch.Metadata)
	if err != nil {
		return nil, err
	}

	client, err := query.Await(ctx, func() (*registry.Client, error) {
		return newRegistryClient(base, opts.Username, opts.Password)
	})
	if err != nil {
		return nil, queryError(ctx, "cannot push "+ref, err, "", opts.Password)
	}
	if !opts.Force {
		if err := checkAbsent(ctx, client, ref, opts.Password); err != nil {
			return nil, err
		}
	}
	result, err := query.Await(ctx, func() (*registry.PushResult, error) {
		// The time is part of the digest, so pushing the same file again must not change it.
		return client.Push(data, base+"/"+ch.Name()+":"+ch.Metadata.Version,
			registry.PushOptCreationTime(modified.Format(time.RFC3339)))
	})
	if err != nil {
		return nil, queryError(ctx, "cannot push "+ref, explainWithheldCredentials(err), "", opts.Password)
	}
	return &PushedChart{Ref: result.Ref, Digest: result.Manifest.Digest}, nil
}

// pushTarget returns target without its scheme. Its errors do not repeat target, which may contain a password.
func pushTarget(target string) (string, error) {
	if !registry.IsOCI(target) {
		return "", errors.New("the push target must be an oci:// address, such as oci://registry.example.com/charts")
	}
	if strings.ContainsAny(target, "?#") {
		return "", errors.New("the push target cannot contain a query or fragment")
	}
	if err := checkOCICredentials(target); err != nil {
		return "", err
	}
	if PinnedReference(target) {
		return "", errors.New("the push target cannot contain a tag or digest, the tag is the version of the chart")
	}
	base := strings.TrimRight(strings.TrimPrefix(target, registry.OCIScheme+"://"), "/")
	host, path, hasPath := strings.Cut(base, "/")
	parsed := orasregistry.Reference{Registry: host, Repository: path}
	if host == "" || parsed.ValidateRegistry() != nil {
		return "", errors.New("the push target has an invalid registry host")
	}
	if hasPath && parsed.ValidateRepository() != nil {
		return "", fmt.Errorf("the path %q of the push target is invalid, OCI registries only allow lowercase letters, digits and single separators", path)
	}
	return base, nil
}

func readArchive(path string) (data []byte, modified time.Time, err error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, modified, fmt.Errorf("cannot read chart archive: %w", err)
	}
	if info.IsDir() {
		return nil, modified, fmt.Errorf("%s is a directory, create an archive with `teachart package` first", path)
	}
	data, err = os.ReadFile(path)
	if err != nil {
		return nil, modified, fmt.Errorf("cannot read chart archive: %w", err)
	}
	return data, info.ModTime(), nil
}

func pushReference(base string, metadata *chart.Metadata) (string, error) {
	if _, err := semver.StrictNewVersion(metadata.Version); err != nil {
		return "", fmt.Errorf("chart version %q cannot be pushed, it must be a full version such as 1.0.0", metadata.Version)
	}
	tag := strings.ReplaceAll(metadata.Version, "+", "_")
	parsed := orasregistry.Reference{Repository: metadata.Name, Reference: tag}
	if parsed.ValidateRepository() != nil {
		return "", fmt.Errorf("chart name %q cannot be pushed, OCI registries only allow lowercase letters, digits and single separators in names", metadata.Name)
	}
	if parsed.ValidateReferenceAsTag() != nil {
		return "", fmt.Errorf("chart version %q cannot be pushed, it is not a valid OCI tag", metadata.Version)
	}
	return base + "/" + metadata.Name + ":" + tag, nil
}

func checkAbsent(ctx context.Context, client *registry.Client, ref, password string) error {
	_, err := query.Await(ctx, func() (string, error) {
		found, err := client.Resolve(ref)
		return found.Digest.String(), err
	})
	switch {
	case err == nil:
		return fmt.Errorf("%s already exists, use --force to overwrite it", ref)
	case errors.Is(err, errdef.ErrNotFound):
		return nil
	}
	err = queryError(ctx, fmt.Sprintf("cannot check whether %s already exists", ref), explainWithheldCredentials(err), "", password)
	return fmt.Errorf("%w. Use --force to push without this check, which overwrites an existing version", err)
}
