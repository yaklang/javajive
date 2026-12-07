package filesys

import (
	"bytes"
	"context"
	"sync"
	"testing"
)

// TestReadArchiveStreamPooledConcurrentSafety verifies that pooling the 32 KiB
// scratch read buffer in ReadArchiveStream never aliases or corrupts returned
// slices across concurrent callers under -race.
func TestReadArchiveStreamPooledConcurrentSafety(t *testing.T) {
	const workers = 8
	const iters = 32
	limits := ArchiveLimits{MaxArchiveEntryBytes: 1 << 20}

	var wg sync.WaitGroup
	errCh := make(chan string, workers)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			// Span both sub-chunk (<32 KiB) and multi-chunk (>32 KiB) payloads.
			sizes := []int{64, 4096, 40000}
			for i := 0; i < iters; i++ {
				sz := sizes[(id+i)%len(sizes)]
				want := bytes.Repeat([]byte{byte('A' + (id+i)%26)}, sz)
				got, err := ReadArchiveStream(context.Background(), bytes.NewReader(want), uint64(sz), nil, limits)
				if err != nil {
					errCh <- err.Error()
					return
				}
				if !bytes.Equal(got, want) {
					errCh <- "pooled ReadArchiveStream payload mismatch"
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errCh)
	for msg := range errCh {
		t.Fatal(msg)
	}
}
