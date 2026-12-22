package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

type transport string

func (t transport) RoundTrip(req *http.Request) (*http.Response, error) {
	file, typ := "v2", "advertisement"
	if req.Method == "POST" {
		file, typ = string(t), "result"
	} else if t == "legacy" {
		file = "refs"
	}
	f, e := os.Open(file)
	if e != nil {
		panic(e)
	}
	return &http.Response{StatusCode: 200, Body: f, Header: http.Header{"Content-Type": {"application/x-git-upload-pack-" + typ}}, Request: req}, nil
}

func main() {
	ctx := context.Background()
	kind := os.Args[1]
	h := &http.Client{Transport: transport(kind)}
	c, closeClient := client(ctx, h)
	defer closeClient()
	url := "https://example.com/action"
	s, err := os.ReadFile("ids")
	if err != nil {
		panic(err)
	}
	ids := strings.Fields(string(s))
	start := time.Now()
	if kind == "trees" {
		objs, e := c.GetObjects(ctx, url, ids...)
		if e != nil {
			panic(e)
		}
		if len(objs) != 8 {
			panic("count")
		}
		for _, obj := range objs {
			if len(obj.(*tree).Entries) != 10000 {
				panic("tree")
			}
		}
	} else {
		refs, e := c.ListRefs(ctx, url, "refs/tags/v1", "refs/tags/v2")
		if e != nil {
			panic(e)
		}
		if len(refs.Refs) != 22222 {
			panic(len(refs.Refs))
		}
	}
	fmt.Println(float64(time.Since(start)) / 1e6)
}
