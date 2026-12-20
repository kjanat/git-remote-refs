//go:build gitremoterefs_pure_go_backend

package gitremoterefs

import (
	"context"
	"sync/atomic"
)

type Runtime struct {
	closed atomic.Bool
}

func NewRuntime(ctx context.Context) (*Runtime, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &Runtime{}, nil
}

func (r *Runtime) Close(context.Context) error {
	r.closed.Store(true)
	return nil
}

func (r *Runtime) with(ctx context.Context, work func(protocolBackend) error) error {
	if r.closed.Load() {
		return errClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return work(pureGoProtocolBackend{})
}
