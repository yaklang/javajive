package ssabuild

import (
	"fmt"

	"github.com/yaklang/javajive/classparser/decompiler/core/frametransfer"
)

// AllocCounter receives the estimated live bytes of retained SSA slot arrays.
type AllocCounter interface {
	CheckAlloc(bytes int64) error
}

const DefaultMaxRetainedBytes int64 = 256 << 20

type retainedMemory struct {
	types   map[*frametransfer.Type]int
	origins map[*Origin]int
	bytes   int64
	limit   int64
	counter AllocCounter
}

func newRetainedMemory(limit int64, ctr WorkCounter) *retainedMemory {
	if limit <= 0 {
		limit = DefaultMaxRetainedBytes
	}
	c, _ := ctr.(AllocCounter)
	return &retainedMemory{types: make(map[*frametransfer.Type]int), origins: make(map[*Origin]int), limit: limit, counter: c}
}

// All retained views start at the beginning of their allocation and preserve
// its capacity, including prefixes left by popping stack slots.
func replaceSlice[T any](refs map[*T]int, old, next []T, elementBytes int64) int64 {
	old, next = old[:cap(old)], next[:cap(next)]
	if len(old) == len(next) && (len(old) == 0 || &old[0] == &next[0]) {
		return 0
	}
	var delta int64
	if len(old) > 0 {
		p := &old[0]
		refs[p]--
		if refs[p] == 0 {
			delete(refs, p)
			delta -= int64(len(old)) * elementBytes
		}
	}
	if len(next) > 0 {
		p := &next[0]
		if refs[p] == 0 {
			delta += int64(len(next)) * elementBytes
		}
		refs[p]++
	}
	return delta
}

func (m *retainedMemory) frameDelta(old, next frametransfer.Frame) int64 {
	return replaceSlice(m.types, old.Locals, next.Locals, 64) + replaceSlice(m.types, old.Stack, next.Stack, 64)
}

func (m *retainedMemory) replaceState(old, next frametransfer.Frame, prev, origins []Origin) error {
	return m.check(m.frameDelta(old, next) + replaceSlice(m.origins, prev, origins, 32))
}

func (m *retainedMemory) replaceRecord(old, next InstructionValues) error {
	delta := m.frameDelta(old.Before, next.Before)
	delta += replaceSlice(m.origins, old.BeforeOrigins, next.BeforeOrigins, 32)
	delta += replaceSlice(m.origins, old.Uses, next.Uses, 32)
	delta += replaceSlice(m.origins, old.Results, next.Results, 32)
	return m.check(delta)
}

func (m *retainedMemory) check(delta int64) error {
	m.bytes += delta
	if delta <= 0 {
		return nil
	}
	if m.counter != nil {
		if err := m.counter.CheckAlloc(m.bytes); err != nil {
			return err
		}
	}
	if m.bytes > m.limit {
		return fmt.Errorf("work_limit: ssa retained bytes %d exceeds limit %d", m.bytes, m.limit)
	}
	return nil
}
