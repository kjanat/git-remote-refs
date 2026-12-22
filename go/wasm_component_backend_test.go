package gitremoterefs

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kjanat/git-remote-refs/go/internal/kjanat/git-remote-refs/git"
	"github.com/kjanat/wacogo"
	"github.com/kjanat/wacogo/wasi"
)

func TestLoadFailures(t *testing.T) {
	ctx := context.Background()
	original := component
	t.Cleanup(func() { component = original })
	for _, tc := range []struct {
		name  string
		bytes string
		want  string
	}{
		{"not wasm", "not wasm", ""},
		{"trapping start", "\x00asm\x0d\x00\x01\x00\x01\x2d\x00asm\x01\x00\x00\x00\x01\x04\x01\x60\x00\x00\x03\x02\x01\x00\x08\x01\x00\x0a\x05\x01\x03\x00\x00\x0b\x00\x0f\x04name\x00\x02\x01m\x01\x04\x01\x00\x01s\x02\x04\x01\x00\x00\x00\x00\x17\x0e\x63omponent-name\x01\x06\x00\x11\x01\x00\x01m", ""},
		{"no export", "\x00asm\x0d\x00\x01\x00", "does not export kjanat:git-remote-refs/git"},
	} {
		component = []byte(tc.bytes)
		_, err := New(ctx, http.DefaultClient)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: New = %v", tc.name, err)
		}
	}
	closed := &Runtime{engine: wacogo.NewEngine(ctx)}
	if err := closed.engine.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := closed.load(ctx, bytes.NewReader(original)); err == nil {
		t.Error("load succeeded on a closed engine")
	}
	component = original
	stopped, err := New(ctx, http.DefaultClient)
	if err != nil {
		t.Fatal(err)
	}
	if err := stopped.runtime.factory.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := stopped.ListRefs(ctx, repo(v2, "sha1")); err == nil {
		t.Error("ListRefs succeeded with a closed factory")
	}
	if err := stopped.Close(ctx); err != nil {
		t.Error(err)
	}
}

type fault struct {
	method string
	call   int
	result any
	err    error
	calls  map[string]int
}

func (f *fault) trip(method string) bool {
	f.calls[method]++
	return method == f.method && f.calls[method] == f.call
}

func inject[T any](f *fault, method string, real func() (T, error)) (T, error) {
	if !f.trip(method) {
		return real()
	}
	result, _ := f.result.(T)
	return result, f.err
}

type faultyGit struct {
	git.Git
	f *fault
}

func (g faultyGit) Candidates(ctx context.Context, name string) (git.ResultListStringError, error) {
	return inject(g.f, "Candidates", func() (git.ResultListStringError, error) { return g.Git.Candidates(ctx, name) })
}

func (g faultyGit) ParseAdvertisement(ctx context.Context, body []uint8) (git.ResultRefListError, error) {
	return inject(g.f, "ParseAdvertisement", func() (git.ResultRefListError, error) { return g.Git.ParseAdvertisement(ctx, body) })
}

func (g faultyGit) NewRemote(ctx context.Context, url string) (git.ResultRemoteError, error) {
	result, err := inject(g.f, "NewRemote", func() (git.ResultRemoteError, error) { return g.Git.NewRemote(ctx, url) })
	if ok, isOk := result.(git.ResultRemoteErrorOk); isOk && err == nil {
		return git.ResultRemoteErrorOk{Value: git.NewRemoteHandle(faultyRemote{ok.Value, g.f})}, nil
	}
	return result, err
}

type faultyRemote struct {
	real *git.RemoteHandle
	f    *fault
}

func (r faultyRemote) Drop(ctx context.Context) error { return r.real.Drop(ctx) }

func (r faultyRemote) ObjectFormat(ctx context.Context) (git.ResultObjectFormatError, error) {
	return inject(r.f, "ObjectFormat", func() (git.ResultObjectFormatError, error) { return r.real.ObjectFormat(ctx) })
}

func (r faultyRemote) Advertisement(ctx context.Context) (git.ResultOptionRefListError, error) {
	return inject(r.f, "Advertisement", func() (git.ResultOptionRefListError, error) { return r.real.Advertisement(ctx) })
}

func (r faultyRemote) PushDiscovery(ctx context.Context, chunk []byte) error {
	_, err := inject(r.f, "PushDiscovery", func() (struct{}, error) { return struct{}{}, r.real.PushDiscovery(ctx, chunk) })
	return err
}

func (r faultyRemote) PushList(ctx context.Context, chunk []byte) (git.Result_Error, error) {
	return inject(r.f, "PushList", func() (git.Result_Error, error) { return r.real.PushList(ctx, chunk) })
}

func (r faultyRemote) AcceptDiscovery(ctx context.Context, response git.Response) (git.Result_Error, error) {
	return inject(r.f, "AcceptDiscovery", func() (git.Result_Error, error) { return r.real.AcceptDiscovery(ctx, response) })
}

type faultyDecoder struct {
	real *git.FetchDecoderHandle
	f    *fault
}

func (r faultyRemote) BeginFetch(ctx context.Context, status uint16, contentType git.OptionString, oids []string) (git.ResultFetchDecoderError, error) {
	result, err := inject(r.f, "BeginFetch", func() (git.ResultFetchDecoderError, error) { return r.real.BeginFetch(ctx, status, contentType, oids) })
	if ok, yes := result.(git.ResultFetchDecoderErrorOk); yes && err == nil {
		return git.ResultFetchDecoderErrorOk{Value: git.NewFetchDecoderHandle(faultyDecoder{ok.Value, r.f})}, nil
	}
	return result, err
}

func (d faultyDecoder) Drop(ctx context.Context) error { return d.real.Drop(ctx) }
func (d faultyDecoder) Push(ctx context.Context, chunk []byte) (git.Result_Error, error) {
	return inject(d.f, "Push", func() (git.Result_Error, error) { return d.real.Push(ctx, chunk) })
}

func (d faultyDecoder) Finish(ctx context.Context) (git.ResultListGitObjectError, error) {
	return inject(d.f, "Finish", func() (git.ResultListGitObjectError, error) { return d.real.Finish(ctx) })
}

func (r faultyRemote) AcceptFetch(ctx context.Context, response git.Response, oids []string) (git.ResultFetchedError, error) {
	return inject(r.f, "AcceptFetch", func() (git.ResultFetchedError, error) { return r.real.AcceptFetch(ctx, response, oids) })
}

func (r faultyRemote) AcceptList(ctx context.Context, response git.Response) (git.Result_Error, error) {
	return inject(r.f, "AcceptList", func() (git.Result_Error, error) { return r.real.AcceptList(ctx, response) })
}

func (r faultyRemote) DiscoveryRequest(ctx context.Context) (git.Request, error) {
	return inject(r.f, "DiscoveryRequest", func() (git.Request, error) { return r.real.DiscoveryRequest(ctx) })
}

func (r faultyRemote) FetchRequest(ctx context.Context, oids []string) (git.ResultRequestError, error) {
	return inject(r.f, "FetchRequest", func() (git.ResultRequestError, error) { return r.real.FetchRequest(ctx, oids) })
}

func (r faultyRemote) ListRequest(ctx context.Context, prefixes []string) (git.ResultOptionRequestError, error) {
	return inject(r.f, "ListRequest", func() (git.ResultOptionRequestError, error) { return r.real.ListRequest(ctx, prefixes) })
}

func (r faultyRemote) Refs(ctx context.Context) (git.ResultRefListError, error) {
	return inject(r.f, "Refs", func() (git.ResultRefListError, error) { return r.real.Refs(ctx) })
}

func (r faultyRemote) Resolve(ctx context.Context, name string) (git.ResultResolutionError, error) {
	return inject(r.f, "Resolve", func() (git.ResultResolutionError, error) { return r.real.Resolve(ctx, name) })
}

func TestComponentFailures(t *testing.T) {
	ctx := context.Background()
	main := rev(t, "sha1", "main")
	annotated := rev(t, "sha1", "annotated")
	var served atomic.Bool
	tagOnly := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if isFetch(r) && !served.Swap(true) {
			respond(t, w, http.StatusOK, resultT, packfile(sha1Pack(packedTag(t, catTag(t, "annotated")))))
			return
		}
		backend.ServeHTTP(w, r)
	})
	operations := map[string]func(*Client) error{
		"list": func(c *Client) error { _, err := c.ListRefs(ctx, repo(v2, "sha1")); return err },
		"resolve": func(c *Client) error {
			_, err := c.Resolve(ctx, repo(v2, "sha1"), "v2")
			return err
		},
		"object": func(c *Client) error { _, err := c.GetObject(ctx, repo(v2, "sha1"), main); return err },
		"peel": func(c *Client) error {
			served.Store(false)
			_, err := c.Peel(ctx, repo(tagOnly, "sha1"), annotated)
			return err
		},
		"advertisement": func(c *Client) error { _, err := c.ParseAdvertisement(ctx, []byte("0000")); return err },
		"format": func(c *Client) error {
			return c.WithSession(ctx, repo(v2, "sha1"), func(s *Session) error {
				format, err := s.ObjectFormat()
				if err != nil && format != "" {
					t.Errorf("ObjectFormat returned %q with error %v", format, err)
				}
				return err
			})
		},
		"discovery": func(c *Client) error {
			return c.WithSession(ctx, repo(v2, "sha1"), func(s *Session) error {
				_, err := s.Advertisement()
				return err
			})
		},
	}
	unexpected := "unexpected component value"
	for _, tc := range []struct {
		operation string
		method    string
		call      int
		result    any
		err       error
		want      string
	}{
		{"resolve", "Candidates", 1, nil, errInjected, ""},
		{"resolve", "Candidates", 1, nil, nil, unexpected},
		{"advertisement", "ParseAdvertisement", 1, nil, errInjected, ""},
		{"advertisement", "ParseAdvertisement", 1, nil, nil, unexpected},
		{"format", "ObjectFormat", 1, nil, errInjected, ""},
		{"format", "ObjectFormat", 1, nil, nil, unexpected},
		{"format", "ObjectFormat", 1, git.ResultObjectFormatErrorOk{Value: git.ObjectFormat(2)}, nil, "invalid object-format discriminant 2"},
		{"format", "ObjectFormat", 1, git.ResultObjectFormatErrorOk{Value: git.ObjectFormat(255)}, nil, "invalid object-format discriminant 255"},
		{"format", "ObjectFormat", 1, git.ResultObjectFormatErrorErr{Value: git.ErrorUnsupportedObjectFormat{}}, nil, "unsupported-object-format"},
		{"discovery", "Advertisement", 1, nil, errInjected, ""},
		{"discovery", "Advertisement", 1, nil, nil, unexpected},
		{"discovery", "Advertisement", 1, git.ResultOptionRefListErrorErr{Value: git.ErrorNotSmartHTTP{}}, nil, "not-smart-http"},
		{"list", "NewRemote", 1, nil, errInjected, ""},
		{"list", "NewRemote", 1, nil, nil, unexpected},
		{"list", "DiscoveryRequest", 1, nil, errInjected, ""},
		{"list", "DiscoveryRequest", 1, git.Request{URL: "http://[::1"}, nil, "missing ']' in host"},
		{"list", "PushDiscovery", 1, nil, errInjected, ""},
		{"list", "PushList", 1, nil, errInjected, ""},
		{"list", "PushList", 1, nil, nil, unexpected},
		{"list", "AcceptDiscovery", 1, nil, errInjected, ""},
		{"list", "AcceptDiscovery", 1, nil, nil, unexpected},
		{"list", "ListRequest", 1, nil, errInjected, ""},
		{"list", "ListRequest", 1, nil, nil, unexpected},
		{"list", "AcceptList", 1, nil, errInjected, ""},
		{"list", "AcceptList", 1, nil, nil, unexpected},
		{"list", "AcceptList", 1, git.Result_ErrorErr{Value: git.ErrorNotSmartHTTP{}}, nil, "not-smart-http"},
		{"list", "Refs", 1, nil, errInjected, ""},
		{"list", "Refs", 1, nil, nil, unexpected},
		{"list", "Refs", 1, git.ResultRefListErrorErr{Value: git.ErrorProtocol{Value: "injected"}}, nil, "protocol: injected"},
		{"resolve", "ListRequest", 1, nil, errInjected, ""},
		{"resolve", "Resolve", 1, nil, errInjected, ""},
		{"resolve", "Resolve", 1, nil, nil, unexpected},
		{"resolve", "Resolve", 1, git.ResultResolutionErrorOk{}, nil, unexpected},
		{"resolve", "Resolve", 1, git.ResultResolutionErrorErr{Value: git.ErrorInvalidRefName{}}, nil, "invalid-ref-name"},
		{"object", "FetchRequest", 1, nil, errInjected, ""},
		{"object", "FetchRequest", 1, nil, nil, unexpected},
		{"object", "BeginFetch", 1, nil, errInjected, ""},
		{"object", "BeginFetch", 1, nil, nil, unexpected},
		{"object", "Push", 1, nil, errInjected, ""},
		{"object", "Push", 1, nil, nil, unexpected},
		{"object", "Finish", 1, nil, errInjected, ""},
		{"object", "Finish", 1, nil, nil, unexpected},
		{"object", "Finish", 1, git.ResultListGitObjectErrorOk{Value: []git.GitObject{nil}}, nil, unexpected},
		{"object", "Finish", 1, git.ResultListGitObjectErrorOk{Value: []git.GitObject{git.GitObjectBlob{}}}, nil, unexpected},
		{"object", "Finish", 1, git.ResultListGitObjectErrorErr{}, nil, unexpected},
		{"peel", "FetchRequest", 2, nil, errInjected, ""},
	} {
		name := fmt.Sprintf("%s/%s#%d/%v/%T", tc.operation, tc.method, tc.call, tc.err, tc.result)
		f := &fault{method: tc.method, call: tc.call, result: tc.result, err: tc.err, calls: map[string]int{}}
		var err error
		withFault(f, func() { err = operations[tc.operation](shared) })
		switch {
		case tc.err != nil && !errors.Is(err, tc.err):
			t.Errorf("%s: error = %v, want %v", name, err, tc.err)
		case tc.err == nil && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: error = %v, want %q", name, err, tc.want)
		}
		if f.calls[tc.method] < tc.call {
			t.Errorf("%s: %s ran %d times", name, tc.method, f.calls[tc.method])
		}
	}

	incomplete := &fault{method: "Resolve", call: 1, result: git.ResultResolutionErrorOk{Value: git.ResolutionIncomplete{Value: []string{"refs/tags/v2"}}}, calls: map[string]int{}}
	var resolution Resolution
	var err error
	withFault(incomplete, func() { resolution, err = shared.Resolve(ctx, repo(v2, "sha1"), "v2") })
	if err != nil || !reflect.DeepEqual(resolution, &Incomplete{Missing: []string{"refs/tags/v2"}}) {
		t.Fatalf("Resolve = %+v %v", resolution, err)
	}
}

func withFault(f *fault, run func()) {
	shared.runtime.adapt = func(g git.Git) git.Git { return faultyGit{g, f} }
	defer func() { shared.runtime.adapt = nil }()
	run()
}

//go:generate wasm-tools parse testdata/preview3-counter.wat -o testdata/preview3-counter.wasm
//go:embed testdata/preview3-counter.wasm
var preview3Counter []byte

func closeResource(t *testing.T, closeFn func(context.Context) error) {
	t.Helper()
	if err := closeFn(t.Context()); err != nil {
		t.Error(err)
	}
}

func TestLoadRuntimeSharesPreview3Engine(t *testing.T) {
	ctx := t.Context()
	engine := wacogo.NewEngine(ctx, wacogo.WithAsync())
	defer closeResource(t, engine.Close)
	world, err := wasi.NewPreview3World(ctx, engine, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer closeResource(t, world.Close)
	counter, err := engine.LoadComponent(ctx, bytes.NewReader(preview3Counter))
	if err != nil {
		t.Fatal(err)
	}
	defer closeResource(t, counter.Close)
	guest, err := counter.Instantiate(ctx, world.Imports()...)
	if err != nil {
		t.Fatal(err)
	}
	defer closeResource(t, guest.Close)
	// Each call awaits the WASI clock, then increments a guest global.
	next := guest.ExportedFunc("next")
	checkCounter := func(want wacogo.ValU32) {
		t.Helper()
		if got, err := next.Call(ctx); err != nil || len(got) != 1 || got[0] != want {
			t.Fatalf("next() = %v, %v, want [%d]", got, err, want)
		}
	}

	runtime, err := LoadRuntime(ctx, engine, bytes.NewReader(component))
	if err != nil {
		t.Fatal(err)
	}
	client, err := runtime.NewClient(http.DefaultClient, ClientOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ref, ok, err := client.GetRef(ctx, repo(v2, "sha1"), "refs/heads/main"); err != nil || !ok || ref.OID != rev(t, "sha1", "main") {
		t.Fatalf("ref=%v found=%v err=%v", ref, ok, err)
	}
	checkCounter(1)
	if err := runtime.Close(ctx); err != nil {
		t.Fatal(err)
	}
	checkCounter(2)
}

//go:generate sh -c "wasm-tools component embed --world git-remote-refs ../bindings/component/wit/world.wit testdata/invalid-object-format.wat | wasm-tools component new | wasm-tools strip --all -o testdata/invalid-object-format.wasm"
//go:embed testdata/invalid-object-format.wasm
var invalidObjectFormat []byte

func TestComponentRejectsInvalidObjectFormatDuringDecoding(t *testing.T) {
	ctx := t.Context()
	engine := wacogo.NewEngine(ctx)
	defer closeResource(t, engine.Close)
	rt, err := LoadRuntime(ctx, engine, bytes.NewReader(invalidObjectFormat))
	if err != nil {
		t.Fatal(err)
	}
	defer closeResource(t, rt.Close)
	inst, err := rt.instantiate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer closeResource(t, inst.close)
	created, err := inst.git.NewRemote(ctx, "https://example.com/repo.git")
	if err != nil {
		t.Fatal(err)
	}
	ok, isOK := created.(git.ResultRemoteErrorOk)
	if !isOK {
		t.Fatalf("NewRemote returned %#v", created)
	}
	remote := ok.Value

	// Invalid results poison the guest. Close the whole instance without calling
	// the remote destructor on it. The binding must fail before returning a typed result.
	result, err := remote.ObjectFormat(ctx)
	if result != nil || err == nil || !strings.Contains(err.Error(), "discriminant 2") {
		t.Fatalf("ObjectFormat returned %v, %v", result, err)
	}
}

func TestWithSessionRecoversAfterInvalidObjectFormat(t *testing.T) {
	ctx := t.Context()
	engine := wacogo.NewEngine(ctx)
	defer closeResource(t, engine.Close)
	rt, err := LoadRuntime(ctx, engine, bytes.NewReader(invalidObjectFormat))
	if err != nil {
		t.Fatal(err)
	}
	defer closeResource(t, rt.Close)
	transport := roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
	})
	client, err := rt.NewClient(&http.Client{Transport: transport}, ClientOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer closeResource(t, client.Close)

	const url = "https://example.com/repo"
	var decodeErr error
	var failed *Session
	err = client.WithSession(ctx, url, func(s *Session) error {
		failed = s
		_, decodeErr = s.ObjectFormat()
		return decodeErr
	})
	// Dropping a handle on a poisoned guest can also fail. The original
	// decoding error must survive teardown regardless of any cleanup errors.
	if decodeErr == nil || !strings.Contains(decodeErr.Error(), "discriminant 2") || !errors.Is(err, decodeErr) {
		t.Fatalf("decode error = %v, WithSession returned %v", decodeErr, err)
	}
	if _, err := failed.ObjectFormat(); !errors.Is(err, context.Canceled) {
		t.Fatalf("failed session still usable after teardown: %v", err)
	}

	called := false
	err = client.WithSession(ctx, url, func(*Session) error {
		called = true
		return nil
	})
	if !called || err != nil {
		t.Fatalf("next session on the same runtime: callback = %t, error = %v", called, err)
	}
}
