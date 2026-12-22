// Code generated from ../internal/smarthttpsession/response.go by sync-shared.sh; DO NOT EDIT.

package gitremoterefs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// Remember transport failures even when a decoder stops on the bytes
// returned alongside the error. Probe one byte past the HTTP budget.
type responseReader struct {
	ctx context.Context
	src io.LimitedReader
	err error
}

func (r *responseReader) Read(p []byte) (int, error) {
	if r.err != nil {
		return 0, r.err
	}
	if err := r.ctx.Err(); err != nil {
		r.err = err
		return 0, err
	}
	n, err := r.src.Read(p)
	if err != nil && err != io.EOF {
		r.err = err
	}
	if r.src.N == 0 {
		return 0, io.EOF
	}
	return n, err
}

func consumeResponse(ctx context.Context, resp *http.Response, limit int64, consume func(io.Reader) error) error {
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_ = resp.Body.Close()
		return consume(http.NoBody)
	}
	r := responseReader{ctx: ctx, src: io.LimitedReader{R: resp.Body, N: limit + 1}}
	decodeErr := consume(&r)
	closeErr := resp.Body.Close()
	if r.src.N == 0 {
		return errors.Join(batchLimit(fmt.Sprintf("HTTP response exceeds %d bytes", limit)), r.err, closeErr)
	}
	if r.err != nil || closeErr != nil {
		return errors.Join(r.err, closeErr)
	}
	return decodeErr
}
