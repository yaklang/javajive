package dex2jar

import (
	"bufio"
	"io"
	"os"
	"sync"

	"github.com/yaklang/javajive/dex2jar/model"
)

const (
	spoolBufferSize    = 256 * 1024
	spoolCopyChunkSize = 64 * 1024
)

// jarSpool stores lowered class payloads sequentially in a temporary file so
// file-based conversions do not retain every lowered .class byte slice in heap
// alongside the parsed DEX model.
type jarSpool struct {
	mu     sync.Mutex
	file   *os.File
	buf    *bufio.Writer
	offset int64
	path   string
}

func newJarSpool() (*jarSpool, error) {
	file, err := os.CreateTemp("", ".javajive-spool-*")
	if err != nil {
		return nil, err
	}
	return &jarSpool{
		file: file,
		buf:  bufio.NewWriterSize(file, spoolBufferSize),
		path: file.Name(),
	}, nil
}

func (s *jarSpool) append(data []byte) (int64, int, error) {
	if len(data) == 0 {
		return 0, 0, nil
	}
	s.mu.Lock()
	off := s.offset
	n, err := s.buf.Write(data)
	s.offset += int64(n)
	s.mu.Unlock()
	if err != nil {
		return 0, 0, err
	}
	return off, n, nil
}

func (s *jarSpool) flush() error {
	s.mu.Lock()
	err := s.buf.Flush()
	s.mu.Unlock()
	return err
}

func (s *jarSpool) copyRange(dst io.Writer, offset int64, length int, scratch []byte) error {
	remaining := length
	pos := offset
	for remaining > 0 {
		chunk := remaining
		if chunk > len(scratch) {
			chunk = len(scratch)
		}
		n, err := s.file.ReadAt(scratch[:chunk], pos)
		if n > 0 {
			if _, werr := dst.Write(scratch[:n]); werr != nil {
				return werr
			}
			pos += int64(n)
			remaining -= n
		}
		if err != nil {
			if err == io.EOF && remaining == 0 {
				break
			}
			return err
		}
	}
	return nil
}

func (s *jarSpool) close() {
	if s == nil {
		return
	}
	if s.file != nil {
		_ = s.file.Close()
		s.file = nil
	}
	if s.path != "" {
		_ = os.Remove(s.path)
		s.path = ""
	}
}

// releaseClassCode clears heavy per-method bytecode payloads once a class has
// been lowered and spooled. It preserves Code != nil and all method/class
// metadata required by cross-class hierarchy checks, shell recovery, and report
// accounting.
func releaseClassCode(class *model.Class) {
	for i := range class.DirectMethods {
		if code := class.DirectMethods[i].Code; code != nil {
			code.Instructions = nil
			code.Tries = nil
			code.Debug = nil
			code.PatchedMethods = nil
			code.PatchedNullArgs = nil
		}
	}
	for i := range class.VirtualMethods {
		if code := class.VirtualMethods[i].Code; code != nil {
			code.Instructions = nil
			code.Tries = nil
			code.Debug = nil
			code.PatchedMethods = nil
			code.PatchedNullArgs = nil
		}
	}
}
