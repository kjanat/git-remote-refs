package gitremoterefs

import (
	"context"
	"errors"
	"fmt"
)

var errClosed = errors.New("git-remote-refs: client or runtime is closed")

type protocolHeader struct {
	name  string
	value string
}

type protocolRequest struct {
	method  string
	url     string
	headers []protocolHeader
	body    []byte
}

type protocolResponse struct {
	status      uint16
	contentType string
	body        []byte
}

type identifiedObject struct {
	oid    string
	object Object
}

type fetchedObjects struct {
	wanted  []Object
	objects []identifiedObject
}

type protocolBackend interface {
	candidates(ctx context.Context, name string) ([]string, error)
	parseAdvertisement(ctx context.Context, body []byte) (*RefList, error)
	newRemote(ctx context.Context, url string) (protocolRemote, error)
}

type protocolRemote interface {
	discoveryRequest(ctx context.Context) (protocolRequest, error)
	acceptDiscovery(ctx context.Context, response protocolResponse) error
	objectFormat(ctx context.Context) (ObjectFormat, error)
	advertisement(ctx context.Context) (*RefList, error)
	listRequest(ctx context.Context, prefixes []string) (request protocolRequest, send bool, err error)
	acceptList(ctx context.Context, response protocolResponse) error
	completeListingAfterTransportFailure(ctx context.Context) error
	refs(ctx context.Context) (*RefList, error)
	resolve(ctx context.Context, name string) (Resolution, error)
	fetchRequest(ctx context.Context, oids []string) (protocolRequest, error)
	acceptFetch(ctx context.Context, response protocolResponse, oids []string) (fetchedObjects, error)
	drop(ctx context.Context) error
}

func unexpected(value any) error {
	return fmt.Errorf("git-remote-refs: unexpected component value %T", value)
}
