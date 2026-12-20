package zip

import (
	"bytes"
	"fmt"
	"io"
	"sync"
	"testing"
)

func TestPooledFlateReaderConcurrentReuseAndCloseSafety(t *testing.T) {
	var buf bytes.Buffer
	zw := NewWriter(&buf)
	const entries = 16
	want := make([]string, entries)
	for i := 0; i < entries; i++ {
		w, err := zw.Create(fmt.Sprintf("entry-%02d.txt", i))
		if err != nil {
			t.Fatalf("Create %d: %v", i, err)
		}
		payload := bytes.Repeat([]byte(fmt.Sprintf("payload-%02d-abcdef0123456789;", i)), 32)
		want[i] = string(payload)
		if _, err := w.Write(payload); err != nil {
			t.Fatalf("Write %d: %v", i, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("Close writer: %v", err)
	}

	raw := buf.Bytes()
	zr, err := NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("NewReader: %v", err)
	}

	// Concurrently open, read, and close deflated entries to exercise flateReaderPool under -race.
	var wg sync.WaitGroup
	errCh := make(chan error, entries*4)
	for round := 0; round < 4; round++ {
		for i := 0; i < entries; i++ {
			idx := i
			wg.Add(1)
			go func() {
				defer wg.Done()
				rc, err := zr.File[idx].Open()
				if err != nil {
					errCh <- fmt.Errorf("open %d: %w", idx, err)
					return
				}
				got, rerr := io.ReadAll(rc)
				cerr := rc.Close()
				if rerr != nil {
					errCh <- fmt.Errorf("read %d: %w", idx, rerr)
					return
				}
				if cerr != nil {
					errCh <- fmt.Errorf("close %d: %w", idx, cerr)
					return
				}
				if string(got) != want[idx] {
					errCh <- fmt.Errorf("content mismatch for %d", idx)
					return
				}
			}()
		}
	}
	wg.Wait()
	close(errCh)
	for e := range errCh {
		t.Fatal(e)
	}

	// Verify pooledFlateReader rejects Read after Close and tolerates double Close.
	fr := newFlateReader(bytes.NewReader(nil))
	if err := fr.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := fr.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, err := fr.Read(make([]byte, 8)); err == nil {
		t.Fatalf("expected error reading from closed pooledFlateReader")
	}
}
