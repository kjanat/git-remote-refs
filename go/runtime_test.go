package gitremoterefs

import (
	"bytes"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kjanat/wacogo"
)

func TestNewRuntimeLinksOnlyTheWazeroInterpreter(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a linux/arm64 program")
	}
	const (
		compiler    = "github.com/kjanat/wazero/internal/engine/wazevo.NewEngine"
		interpreter = "github.com/kjanat/wazero/internal/engine/interpreter.NewEngine"
	)
	binary := filepath.Join(t.TempDir(), "newruntime")
	build := exec.CommandContext(t.Context(), "go", "build", "-trimpath", "-o", binary, "./testdata/newruntime")
	build.Env = append(os.Environ(), "GOOS=linux", "GOARCH=arm64", "CGO_ENABLED=0", "GOFLAGS=")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, output)
	}
	output, err := exec.CommandContext(t.Context(), "go", "tool", "nm", binary).CombinedOutput()
	if err != nil {
		t.Fatalf("go tool nm: %v\n%s", err, output)
	}
	symbols := make(map[string]bool)
	for line := range strings.SplitSeq(string(output), "\n") {
		if fields := strings.Fields(line); len(fields) == 3 {
			symbols[fields[2]] = true
		}
	}
	if symbols[compiler] {
		t.Errorf("NewRuntime links the wazero compiler: %s", compiler)
	}
	if !symbols[interpreter] {
		t.Errorf("NewRuntime does not link the wazero interpreter: %s", interpreter)
	}
}

func TestLoadRuntimeRejectsIncompatibleInterface(t *testing.T) {
	ctx := t.Context()
	engine := wacogo.NewEngine(ctx, wacogo.WithAsync())
	defer func() {
		if err := engine.Close(ctx); err != nil {
			t.Error(err)
		}
	}()

	// Equal-length renames keep the component valid while changing its WIT.
	for _, tc := range []struct{ original, renamed string }{
		{"parse-advertisement", "other-advertisement"},
		{"[method]remote.object-format", "[method]remote.object-foobar"},
		{"content-type", "content-kind"},
	} {
		wasm := bytes.ReplaceAll(component, []byte(tc.original), []byte(tc.renamed))
		rt, err := LoadRuntime(ctx, engine, bytes.NewReader(wasm))
		if rt != nil || err == nil || !strings.Contains(err.Error(), "incompatible component") || !strings.Contains(err.Error(), tc.original) {
			t.Fatalf("renamed %s: runtime=%v err=%v", tc.original, rt, err)
		}
	}

	// Failed loads must leave the caller's engine usable.
	rt, err := LoadRuntime(ctx, engine, bytes.NewReader(component))
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Close(ctx); err != nil {
		t.Error(err)
	}
}

func TestReleaseComponent(t *testing.T) {
	ctx := t.Context()
	engine := wacogo.NewEngine(ctx)
	defer closeResource(t, engine.Close)

	// CI passes the exact file staged for publication. Locally test the tracked artifact.
	path := os.Getenv("GIT_REMOTE_REFS_COMPONENT")
	if path == "" {
		path = "git-remote-refs.wasm"
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := LoadReleaseRuntime(ctx, engine, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer closeResource(t, rt.Close)
	client, err := rt.NewClient(http.DefaultClient, ClientOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer closeResource(t, client.Close)

	checkDiscoveredFormats(t, client)
}

func TestLoadReleaseRuntimeRejectsMismatches(t *testing.T) {
	ctx := t.Context()
	engine := wacogo.NewEngine(ctx)
	defer closeResource(t, engine.Close)
	// A custom section changes the digest without changing the interface.
	other := append(bytes.Clone(component), 0, 2, 1, 'x')
	custom, err := LoadRuntime(ctx, engine, bytes.NewReader(other))
	if err != nil {
		t.Fatal(err)
	}
	defer closeResource(t, custom.Close)
	changed := bytes.Clone(component)
	changed[len(changed)-1] ^= 1
	for _, mismatch := range [][]byte{other, component[:len(component)-1], changed} {
		rt, err := LoadReleaseRuntime(ctx, engine, bytes.NewReader(mismatch))
		if rt != nil || err == nil || !strings.Contains(err.Error(), "expected SHA-256") {
			t.Fatalf("mismatched component: runtime=%v err=%v", rt, err)
		}
	}
}
