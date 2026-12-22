// Code generated from ../large_pack_benchmark_test.go by sync-shared.sh; DO NOT EDIT.

package gitremoterefs

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	largePackBigFileVersions = 300
	largePackBigFileLines    = 12_000
	largePackSmallFiles      = 5_000
)

func appendFastImportData(stream *bytes.Buffer, data []byte) {
	fmt.Fprintf(stream, "data %d\n", len(data))
	stream.Write(data)
	stream.WriteByte('\n')
}

func generatedLargeRepositoryStream() []byte {
	var stream bytes.Buffer
	mark := 0
	nextMark := func() int {
		mark++
		return mark
	}
	smallMarks := make([]int, largePackSmallFiles)
	for i := range smallMarks {
		smallMarks[i] = nextMark()
		fmt.Fprintf(&stream, "blob\nmark :%d\n", smallMarks[i])
		appendFastImportData(&stream, fmt.Appendf(nil, "asset %d\n%s\n", i, strings.Repeat(fmt.Sprintf("payload-%d ", i), 64)))
	}
	previousCommit := 0
	for version := range largePackBigFileVersions {
		var big bytes.Buffer
		for line := range largePackBigFileLines {
			value := line
			if line%400 == version%400 {
				value = line * (version + 1)
			}
			fmt.Fprintf(&big, "line %06d value %d\n", line, value)
		}
		blobMark := nextMark()
		fmt.Fprintf(&stream, "blob\nmark :%d\n", blobMark)
		appendFastImportData(&stream, big.Bytes())
		commitMark := nextMark()
		fmt.Fprintf(&stream, "commit refs/heads/main\nmark :%d\ncommitter Ada Lovelace <ada@example.com> %d +0000\n", commitMark, 1_767_315_845+version)
		appendFastImportData(&stream, fmt.Appendf(nil, "version %d", version))
		if previousCommit != 0 {
			fmt.Fprintf(&stream, "from :%d\n", previousCommit)
		} else {
			for i, smallMark := range smallMarks {
				fmt.Fprintf(&stream, "M 100644 :%d assets/file-%05d\n", smallMark, i)
			}
		}
		fmt.Fprintf(&stream, "M 100644 :%d big.txt\n\n", blobMark)
		previousCommit = commitMark
	}
	return stream.Bytes()
}

func runGitInRepository(b *testing.B, repository string, stdin []byte, args ...string) []byte {
	b.Helper()
	command := exec.Command("git", append([]string{"-C", repository}, args...)...)
	command.Env = append(os.Environ(), gitEnv...)
	command.Stdin = bytes.NewReader(stdin)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		b.Fatalf("git %v: %v: %s", args, err, stderr.Bytes())
	}
	return output
}

func generatedLargePack(b *testing.B) (pack []byte, tip string) {
	b.Helper()
	directory := b.TempDir()
	repository := filepath.Join(directory, "large.git")
	runGitInRepository(b, directory, nil, "init", "--quiet", "--bare", "--object-format=sha1", "--initial-branch=main", repository)
	runGitInRepository(b, repository, generatedLargeRepositoryStream(), "fast-import", "--quiet")
	runGitInRepository(b, repository, nil, "repack", "-a", "-d", "-f", "-q")
	tip = strings.TrimSpace(string(runGitInRepository(b, repository, nil, "rev-parse", "refs/heads/main")))
	pack = runGitInRepository(b, repository, []byte("refs/heads/main\n"), "pack-objects", "--stdout", "--revs", "--delta-base-offset", "-q")
	return pack, tip
}

func sidebandPackfile(pack []byte) []byte {
	body := pkt([]byte("packfile\n"))
	for chunk := range slices.Chunk(pack, 65515) {
		body = append(body, pkt(append([]byte{1}, chunk...))...)
	}
	return append(body, "0000"...)
}

func BenchmarkGetObjectFromGeneratedLargePack(b *testing.B) {
	pack, tip := generatedLargePack(b)
	advertisement := append(pkt([]byte("version 2\n")), pkt([]byte("ls-refs\n"))...)
	advertisement = append(advertisement, pkt([]byte("fetch=shallow\n"))...)
	advertisement = append(advertisement, "0000"...)
	reply := sidebandPackfile(pack)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		contentType, body := "application/x-git-upload-pack-advertisement", advertisement
		if r.Method == http.MethodPost {
			contentType, body = resultT, reply
		}
		w.Header().Set("Content-Type", contentType)
		if _, err := w.Write(body); err != nil {
			b.Error(err)
		}
	}))
	b.Cleanup(server.Close)
	ctx := b.Context()
	b.SetBytes(int64(len(pack)))
	b.ReportAllocs()
	for b.Loop() {
		object, err := shared.GetObject(ctx, server.URL+"/large.git", tip)
		if err != nil {
			b.Fatal(err)
		}
		if object.ObjectID() != tip {
			b.Fatalf("object = %s, want %s", object.ObjectID(), tip)
		}
	}
}
