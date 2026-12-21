package gitremoterefs

import (
	"os"
	"testing"

	"github.com/kjanat/wacogo"
)

func TestPreviousReleaseComponent(t *testing.T) {
	path := os.Getenv("GIT_REMOTE_REFS_PREVIOUS_COMPONENT")
	if path == "" {
		t.Skip("no previous release component supplied")
	}
	wasm, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := wasm.Close(); err != nil {
			t.Error(err)
		}
	}()

	ctx := t.Context()
	engine := wacogo.NewEngine(ctx)
	defer func() {
		if err := engine.Close(ctx); err != nil {
			t.Error(err)
		}
	}()

	runtime, err := LoadRuntime(ctx, engine, wasm)
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.Close(ctx); err != nil {
		t.Error(err)
	}
}
