package gitremoterefs

import (
	"bytes"
	"strings"
	"testing"

	"github.com/kjanat/wacogo"
)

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
