package gitremoterefs

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func BenchmarkListManyRefs(b *testing.B) {
	advertisement := []byte("000eversion 2\n000cls-refs\n0000")
	var listing []byte
	for i := range 50000 {
		listing = append(listing, pkt(fmt.Appendf(nil, "%040x refs/tags/v%d\n", i+1, i))...)
	}
	listing = append(listing, "0000"...)
	client := benchmarkClient(advertisement, listing)
	b.ReportAllocs()
	for b.Loop() {
		refs, err := client.ListRefs(b.Context(), "https://example.com/repo", "refs/tags/v1", "refs/tags/v2")
		if err != nil || len(refs.Refs) != 22222 {
			b.Fatalf("listing failed: %v", err)
		}
	}
}

func benchmarkClient(ad, reply []byte) *Client {
	return New(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		data, typ := ad, "application/x-git-upload-pack-advertisement"
		if r.Method == http.MethodPost {
			data, typ = reply, resultT
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {typ}}, Body: io.NopCloser(bytes.NewReader(data))}, nil
	})})
}

func BenchmarkGetLargeTrees(b *testing.B) {
	repo := b.TempDir()
	runGitInRepository(b, repo, nil, "init", "--quiet", "--bare", "--object-format=sha1")
	var ids []string
	for i := range 8 {
		var tree bytes.Buffer
		for j := range 10000 {
			fmt.Fprintf(&tree, "100644 file-%d-%05d%c", i, j, 0)
			tree.Write(bytes.Repeat([]byte{byte(j%255 + 1)}, 20))
		}
		oid := runGitInRepository(b, repo, tree.Bytes(), "hash-object", "-w", "-t", "tree", "--stdin")
		ids = append(ids, strings.TrimSpace(string(oid)))
	}
	pack := runGitInRepository(b, repo, []byte(strings.Join(ids, "\n")+"\n"), "pack-objects", "--stdout")
	client := benchmarkClient([]byte("000eversion 2\n0012fetch=shallow\n0000"), sidebandPackfile(pack))
	b.ReportAllocs()
	b.SetBytes(int64(len(pack)))
	for b.Loop() {
		objects, err := client.GetObjects(b.Context(), "https://example.com/repo", ids...)
		if err != nil || len(objects) != len(ids) {
			b.Fatalf("tree fetch failed: %v", err)
		}
	}
}
