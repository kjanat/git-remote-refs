package main

import (
	"context"
	"net/http"

	git "github.com/kjanat/git-remote-refs/go"
)

type tree = git.Tree

func client(ctx context.Context, h *http.Client) (*git.Client, func()) {
	c, err := git.New(ctx, h)
	if err != nil {
		panic(err)
	}
	return c, func() {
		if err := c.Close(ctx); err != nil {
			panic(err)
		}
	}
}
