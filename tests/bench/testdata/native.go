package main

import (
	"context"
	"net/http"

	git "github.com/kjanat/git-remote-refs"
)

type tree = git.Tree

func client(_ context.Context, h *http.Client) (*git.Client, func()) { return git.New(h), func() {} }
