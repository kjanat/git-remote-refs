package smarthttpsession

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/kjanat/git-remote-refs/internal/gitprotocol"
)

func packetLine(data []byte) []byte {
	return append(fmt.Appendf(nil, "%04x", len(data)+4), data...)
}

func packedBlob(t *testing.T, data []byte) []byte {
	t.Helper()
	header := []byte{byte(3<<4 | len(data)&15)}
	if rest := len(data) >> 4; rest > 0 {
		header[0] |= 0x80
		for ; rest > 0; rest >>= 7 {
			next := byte(rest & 0x7f)
			if rest > 0x7f {
				next |= 0x80
			}
			header = append(header, next)
		}
	}
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	if _, err := writer.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return append(header, compressed.Bytes()...)
}

func packfileReply(t *testing.T, blobs ...[]byte) []byte {
	t.Helper()
	pack := []byte("PACK")
	pack = binary.BigEndian.AppendUint32(pack, 2)
	pack = binary.BigEndian.AppendUint32(pack, uint32(len(blobs)))
	for _, blob := range blobs {
		pack = append(pack, packedBlob(t, blob)...)
	}
	sum := sha1.Sum(pack)
	pack = append(pack, sum[:]...)
	body := packetLine([]byte("packfile\n"))
	body = append(body, packetLine(append([]byte{1}, pack...))...)
	return append(body, "0000"...)
}

func blobID(data []byte) string {
	return gitprotocol.ComputeObjectID(gitprotocol.ObjectFormatSHA1, gitprotocol.KindBlob, data).String()
}

func openWithFetchReplies(t *testing.T, replies ...[]byte) *Session {
	t.Helper()
	var fetches atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
			body := append(packetLine([]byte("version 2\n")), packetLine([]byte("fetch=shallow\n"))...)
			_, _ = w.Write(append(body, "0000"...))
			return
		}
		index := int(fetches.Add(1)) - 1
		if index >= len(replies) {
			t.Errorf("unexpected fetch %d", index+1)
			http.Error(w, "unexpected fetch", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/x-git-upload-pack-result")
		_, _ = w.Write(replies[index])
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() {
		if got := int(fetches.Load()); got != len(replies) {
			t.Errorf("got %d fetches, want %d", got, len(replies))
		}
	})
	session, err := Open(t.Context(), server.Client(), 1<<20, server.URL+"/repository.git")
	if err != nil {
		t.Fatal(err)
	}
	return session
}

func requireLimitExceeded(t *testing.T, err error, detail string) {
	t.Helper()
	var failure *gitprotocol.Error
	if !errors.As(err, &failure) || *failure != (gitprotocol.Error{Code: gitprotocol.ErrorCodeLimitExceeded, Detail: detail}) {
		t.Fatalf("error = %v, want limit-exceeded %q", err, detail)
	}
}

func TestObjectBatchChargesEachRetainedObjectOnceAcrossPacks(t *testing.T) {
	file, empty, more := []byte("one\n"), []byte{}, []byte("1\n2\n3\n")
	fileID, emptyID, moreID := blobID(file), blobID(empty), blobID(more)
	withExtra := packfileReply(t, empty, file)
	session := openWithFetchReplies(t,
		packfileReply(t, file),
		withExtra,
		packfileReply(t, more),
		withExtra,
	)

	batch := newObjectBatch()
	batch.retainedBytes = MaximumBatchRetainedBytes - int64(len(file))
	if err := batch.fetch(session, []string{fileID}); err != nil {
		t.Fatal(err)
	}
	original := batch.objects[fileID]
	if err := batch.fetch(session, []string{emptyID}); err != nil {
		t.Fatal(err)
	}
	if batch.retainedBytes != MaximumBatchRetainedBytes || batch.objects[fileID] != original {
		t.Fatal("duplicate blob was charged or replaced")
	}
	requireLimitExceeded(t, batch.fetch(session, []string{moreID}), "batch object bytes")
	if batch.objects[moreID] != nil || batch.retainedBytes != MaximumBatchRetainedBytes {
		t.Fatal("retained an over-budget wanted blob")
	}

	batch = newObjectBatch()
	batch.retainedBytes = MaximumBatchRetainedBytes - int64(len(file)) + 1
	requireLimitExceeded(t, batch.fetch(session, []string{emptyID}), "batch object bytes")
	if batch.objects[fileID] != nil || batch.retainedBytes != MaximumBatchRetainedBytes-int64(len(file))+1 {
		t.Fatal("retained an over-budget extra blob")
	}
}

func heapAllocatedBytesAfterGC() uint64 {
	runtime.GC()
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	return stats.HeapAlloc
}

func TestObjectBatchReleasesDuplicateObjectsFromLaterPacks(t *testing.T) {
	const laterRounds = 4
	large := bytes.Repeat([]byte("large\n"), 1<<18)
	firstWant := []byte("want 0\n")
	replies := [][]byte{packfileReply(t, firstWant, large)}
	wants := []string{blobID(firstWant)}
	for round := 1; round <= laterRounds; round++ {
		want, extra := fmt.Appendf(nil, "want %d\n", round), fmt.Appendf(nil, "extra %d\n", round)
		replies = append(replies, packfileReply(t, want, large, extra))
		wants = append(wants, blobID(want))
	}
	session := openWithFetchReplies(t, replies...)

	batch := newObjectBatch()
	if err := batch.fetch(session, wants[:1]); err != nil {
		t.Fatal(err)
	}
	before := heapAllocatedBytesAfterGC()
	for _, want := range wants[1:] {
		if err := batch.fetch(session, []string{want}); err != nil {
			t.Fatal(err)
		}
	}
	after := heapAllocatedBytesAfterGC()
	if after > before && after-before > uint64(len(large)) {
		t.Fatalf("heap grew by %d bytes over %d rounds that each repeated a cached %d-byte blob", after-before, laterRounds, len(large))
	}
	if batch.objects[blobID(large)] == nil {
		t.Fatal("large blob left the batch")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestGetObjectsFailsWhenCancelledAfterTheResponseArrives(t *testing.T) {
	blob := []byte("one\n")
	reply := packfileReply(t, blob)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		header := http.Header{"Content-Type": {"application/x-git-upload-pack-advertisement"}}
		body := append(packetLine([]byte("version 2\n")), packetLine([]byte("fetch=shallow\n"))...)
		body = append(body, "0000"...)
		if r.Method == http.MethodPost {
			cancel()
			header.Set("Content-Type", "application/x-git-upload-pack-result")
			body = reply
		}
		return &http.Response{StatusCode: http.StatusOK, Header: header, Body: io.NopCloser(bytes.NewReader(body)), Request: r}, nil
	})
	session, err := Open(ctx, &http.Client{Transport: transport}, 1<<20, "https://example.com/repository.git")
	if err != nil {
		t.Fatal(err)
	}
	objects, err := session.GetObjects([]string{blobID(blob)})
	if !errors.Is(err, context.Canceled) || objects != nil {
		t.Fatalf("GetObjects = %v, %v, want context.Canceled", objects, err)
	}
}
