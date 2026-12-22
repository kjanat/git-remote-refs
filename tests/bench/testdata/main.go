package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

func main() {
	run, closeClient := operation(os.Args[1], os.Args[2])
	defer closeClient()
	start := time.Now()
	run()
	fmt.Println(float64(time.Since(start)) / 1e6)
}

func operation(kind, url string) (func(), func()) {
	ctx := context.Background()
	c, closeClient := client(ctx, http.DefaultClient)
	s, err := os.ReadFile("ids")
	if err != nil {
		panic(err)
	}
	ids := strings.Fields(string(s))
	return func() {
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
			_, first := refs.Refs["refs/tags/v1"]
			_, last := refs.Refs["refs/tags/v29999"]
			_, outside := refs.Refs["refs/tags/v3"]
			if len(refs.Refs) != 22222 || !first || !last || outside {
				panic("unexpected Git refs")
			}
		}
	}, closeClient
}
