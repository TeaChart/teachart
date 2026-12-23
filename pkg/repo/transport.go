// Copyright © 2026 TeaChart Authors

package repo

import (
	"context"

	"github.com/go-git/go-git/v5/plumbing/protocol/packp"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp/capability"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/client"
)

// Workaround: go-git cannot list or fetch from a remote whose detached HEAD matches no advertised ref.
// Remove this file once AdvRefs.AllReferences no longer fails for such a remote.
func init() {
	for scheme, t := range client.Protocols {
		client.InstallProtocol(scheme, detachedHeadTransport{t})
	}
}

type detachedHeadTransport struct {
	transport.Transport
}

func (t detachedHeadTransport) NewUploadPackSession(ep *transport.Endpoint, auth transport.AuthMethod) (transport.UploadPackSession, error) {
	session, err := t.Transport.NewUploadPackSession(ep, auth)
	if err != nil {
		return nil, err
	}
	return detachedHeadSession{session}, nil
}

type detachedHeadSession struct {
	transport.UploadPackSession
}

func (s detachedHeadSession) AdvertisedReferences() (*packp.AdvRefs, error) {
	refs, err := s.UploadPackSession.AdvertisedReferences()
	dropUnresolvableHead(refs)
	return refs, err
}

func (s detachedHeadSession) AdvertisedReferencesContext(ctx context.Context) (*packp.AdvRefs, error) {
	refs, err := s.UploadPackSession.AdvertisedReferencesContext(ctx)
	dropUnresolvableHead(refs)
	return refs, err
}

func dropUnresolvableHead(refs *packp.AdvRefs) {
	if refs == nil || refs.Head == nil || refs.Capabilities.Supports(capability.SymRef) {
		return
	}
	for _, hash := range refs.References {
		if hash == *refs.Head {
			return
		}
	}
	refs.Head = nil
}
