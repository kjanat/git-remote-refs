//go:build !gitremoterefs_pure_go_backend

// Command resolve runs a GitHub lookup with a local WebAssembly component.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	refs "github.com/kjanat/git-remote-refs/go"
	"github.com/kjanat/wacogo"
)

func main() {
	if len(os.Args) != 3 {
		log.Fatal("usage: resolve component.wasm owner/repo@ref")
	}
	if err := resolve(os.Args[1], os.Args[2]); err != nil {
		log.Fatal(err)
	}
}

func resolve(path, spec string) (err error) {
	repo, name, ok := strings.Cut(spec, "@")
	if !ok || name == "" || strings.Count(repo, "/") != 1 || strings.ContainsAny(repo, "?#%:") {
		return fmt.Errorf("expected owner/repo@ref, got %q", spec)
	}
	wasm, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, wasm.Close()) }()
	ctx := context.Background()
	engine := wacogo.NewEngine(ctx, wacogo.WithAsync())
	defer func() { err = errors.Join(err, engine.Close(ctx)) }()
	runtime, err := refs.LoadReleaseRuntime(ctx, engine, wasm)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, runtime.Close(ctx)) }()
	client, err := runtime.NewClient(http.DefaultClient, refs.ClientOptions{})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, client.Close(ctx)) }()
	lookup, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return client.WithSession(lookup, "https://github.com/"+repo+".git", func(s *refs.Session) error {
		resolution, err := s.Resolve(name)
		if err != nil {
			return err
		}
		var oid string
		switch match := resolution.(type) {
		case *refs.RefMatch:
			oid = match.Ref.OID
		case *refs.ObjectMatch:
			oid = match.OID
		default:
			return fmt.Errorf("could not resolve %s", spec)
		}
		chain, err := s.Peel(oid)
		if err != nil {
			return err
		}
		commit, ok := chain.Target.(*refs.Commit)
		if !ok {
			return fmt.Errorf("%s points to a %s", spec, chain.Target.Kind())
		}
		fmt.Println(commit.OID)
		return nil
	})
}
