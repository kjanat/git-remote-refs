package main

import (
	"context"

	gitremoterefs "github.com/kjanat/git-remote-refs/go"
)

func main() {
	ctx := context.Background()
	rt, err := gitremoterefs.NewRuntime(ctx)
	if err != nil {
		panic(err)
	}
	if err := rt.Close(ctx); err != nil {
		panic(err)
	}
}
