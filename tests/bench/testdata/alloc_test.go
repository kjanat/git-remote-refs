package main

import (
	"flag"
	"testing"
)

var repo = flag.String("repo", "", "Git HTTP benchmark repository")

func BenchmarkListManyRefs(b *testing.B) {
	run, closeClient := operation("refs", *repo)
	defer closeClient()
	for b.Loop() {
		run()
	}
}

func BenchmarkGetLargeTrees(b *testing.B) {
	run, closeClient := operation("trees", *repo)
	defer closeClient()
	for b.Loop() {
		run()
	}
}
