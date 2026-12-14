package gitremoterefs

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"io"
	"net/http"
	"sync/atomic"

	"github.com/kjanat/git-remote-refs/go/internal/kjanat/git-remote-refs/git"
	"github.com/kjanat/wacogo"
	"github.com/kjanat/wacogo/host"
)

//go:embed git-remote-refs.wasm
var component []byte

var errClosed = errors.New("git-remote-refs: client or runtime is closed")

// Runtime holds the compiled WebAssembly component. It can be shared by
// concurrent clients with different HTTP transports and response limits.
type Runtime struct {
	engine     *wacogo.Engine
	ownsEngine bool
	factory    *git.Factory
	compiled   *wacogo.Component
	adapt      func(git.Git) git.Git
	closed     atomic.Bool
}

type stub struct{ git.Git }

type instance struct {
	host  *host.ComponentInstance
	guest *wacogo.ComponentInstance
	git   git.Git
}

// NewRuntime compiles and checks the embedded component once.
func NewRuntime(ctx context.Context) (*Runtime, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return loadRuntime(ctx, wacogo.NewEngine(ctx), bytes.NewReader(component), true)
}

// LoadRuntime loads a trusted git-remote-refs component into a caller-owned
// engine. An async host can share its engine with other Preview 3 components.
// Close the runtime before closing the engine. The caller owns the reader.
func LoadRuntime(ctx context.Context, engine *wacogo.Engine, wasm io.Reader) (*Runtime, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if engine == nil || wasm == nil {
		return nil, errors.New("git-remote-refs: missing engine or component")
	}
	return loadRuntime(ctx, engine, wasm, false)
}

func loadRuntime(ctx context.Context, engine *wacogo.Engine, wasm io.Reader, ownsEngine bool) (*Runtime, error) {
	r := &Runtime{engine: engine, ownsEngine: ownsEngine}
	if err := r.load(ctx, wasm); err != nil {
		return nil, errors.Join(err, r.Close(context.WithoutCancel(ctx)))
	}
	return r, nil
}

// NewClient borrows this runtime. Closing the client leaves the runtime and
// other clients usable. The caller retains ownership of httpClient.
func (r *Runtime) NewClient(httpClient *http.Client, options ClientOptions) (*Client, error) {
	if r.closed.Load() {
		return nil, errClosed
	}
	c, err := newClient(httpClient, options)
	if err != nil {
		return nil, err
	}
	c.runtime = r
	return c, nil
}

func (r *Runtime) load(ctx context.Context, wasm io.Reader) (err error) {
	if r.factory, err = git.NewFactory(ctx, r.engine); err != nil {
		return err
	}
	if r.compiled, err = r.engine.LoadComponent(ctx, wasm); err != nil {
		return err
	}
	return r.with(ctx, func(git.Git) error { return nil })
}

// Close releases the compiled component and any privately owned engine. Finish all operations on
// clients using this runtime before calling Close.
func (r *Runtime) Close(ctx context.Context) error {
	if r.closed.Swap(true) {
		return nil
	}
	var errs []error
	if r.compiled != nil {
		errs = append(errs, r.compiled.Close(ctx))
	}
	if r.factory != nil {
		errs = append(errs, r.factory.Close(ctx))
	}
	if r.ownsEngine {
		errs = append(errs, r.engine.Close(ctx))
	}
	return errors.Join(errs...)
}

func (r *Runtime) instantiate(ctx context.Context) (*instance, error) {
	i := &instance{}
	fail := func(err error) (*instance, error) {
		return nil, errors.Join(err, i.close(context.WithoutCancel(ctx)))
	}
	var err error
	if i.host, err = r.factory.NewInstance(ctx, stub{}, nil); err != nil {
		return fail(err)
	}
	if i.guest, err = r.compiled.Instantiate(ctx); err != nil {
		return fail(err)
	}
	exported := i.guest.ExportedInstance("kjanat:git-remote-refs/git")
	if exported == nil {
		return fail(errors.New("git-remote-refs: component does not export kjanat:git-remote-refs/git"))
	}
	i.git = git.WrapInstance(i.host, exported)
	if r.adapt != nil {
		i.git = r.adapt(i.git)
	}
	return i, nil
}

func (i *instance) close(ctx context.Context) error {
	var errs []error
	if i.guest != nil {
		errs = append(errs, i.guest.Close(ctx))
	}
	if i.host != nil {
		errs = append(errs, i.host.Close(ctx))
	}
	return errors.Join(errs...)
}

func (r *Runtime) with(ctx context.Context, work func(git.Git) error) (err error) {
	if r.closed.Load() {
		return errClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	i, err := r.instantiate(ctx)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, i.close(context.WithoutCancel(ctx))) }()
	return work(i.git)
}
