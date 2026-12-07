package yserx

import "io"

// pendingReader provides one byte of lookahead without reading ahead in the
// caller's stream beyond that byte. All recursive parser reads share it.
type pendingReader struct {
	io.Reader
	pending         [1]byte
	hasPending      bool
	advertisedDepth int
}

func (r *pendingReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if r.hasPending {
		p[0] = r.pending[0]
		r.hasPending = false
		return 1, nil
	}
	return r.Reader.Read(p)
}

func (r *pendingReader) peek() (byte, error) {
	if !r.hasPending {
		if _, err := io.ReadFull(r.Reader, r.pending[:]); err != nil {
			return 0, err
		}
		r.hasPending = true
	}
	return r.pending[0], nil
}

func startsObjectAnnotation(r io.Reader) (bool, error) {
	reader, ok := r.(*pendingReader)
	if !ok {
		return false, nil
	}
	tag, err := reader.peek()
	if err == io.EOF {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return tag == TC_BLOCKDATA || tag == TC_BLOCKDATALONG || tag == TC_ENDBLOCKDATA, nil
}
