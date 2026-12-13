package workbudget

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
)

// Counter names match the T22/T23 production contract.
type Counter string

const (
	CounterInputBytes        Counter = "input_bytes"
	CounterReadBytes         Counter = "read_bytes"
	CounterReadOps           Counter = "read_ops"
	CounterParseItems        Counter = "parse_items"
	CounterGraphScans        Counter = "graph_scans"
	CounterGraphEdges        Counter = "graph_edges"
	CounterSetElementWork    Counter = "set_element_work"
	CounterAnalysisUpdates   Counter = "analysis_updates"
	CounterRequestWork       Counter = "request_work"
	CounterOutputBytes       Counter = "output_bytes"
	CounterDiagnostics       Counter = "diagnostics"
	CounterASTDepth          Counter = "ast_depth"
	CounterArchiveEntries    Counter = "archive_entries"
	CounterArchiveEntryBytes Counter = "archive_entry_bytes"
	CounterArchiveTotalBytes Counter = "archive_total_bytes"
	CounterArchiveDepth      Counter = "archive_depth"
	CounterNodeCopies        Counter = "node_copies"
	// CounterIntermediateBytes is the high-water of one construction allocation
	// (not retained source). Cap is derived from MaxOutputBytes (CheckAlloc).
	// It does not add to RequestWork.
	CounterIntermediateBytes Counter = "intermediate_bytes"
)

const (
	idxInputBytes = iota
	idxReadBytes
	idxReadOps
	idxParseItems
	idxGraphScans
	idxGraphEdges
	idxSetElementWork
	idxAnalysisUpdates
	idxRequestWork
	idxOutputBytes
	idxDiagnostics
	idxASTDepth
	idxArchiveEntries
	idxArchiveEntryBytes
	idxArchiveTotalBytes
	idxArchiveDepth
	idxNodeCopies
	idxIntermediateBytes
	numKnownCounters
)

var knownCounterNames = [numKnownCounters]Counter{
	idxInputBytes:        CounterInputBytes,
	idxReadBytes:         CounterReadBytes,
	idxReadOps:           CounterReadOps,
	idxParseItems:        CounterParseItems,
	idxGraphScans:        CounterGraphScans,
	idxGraphEdges:        CounterGraphEdges,
	idxSetElementWork:    CounterSetElementWork,
	idxAnalysisUpdates:   CounterAnalysisUpdates,
	idxRequestWork:       CounterRequestWork,
	idxOutputBytes:       CounterOutputBytes,
	idxDiagnostics:       CounterDiagnostics,
	idxASTDepth:          CounterASTDepth,
	idxArchiveEntries:    CounterArchiveEntries,
	idxArchiveEntryBytes: CounterArchiveEntryBytes,
	idxArchiveTotalBytes: CounterArchiveTotalBytes,
	idxArchiveDepth:      CounterArchiveDepth,
	idxNodeCopies:        CounterNodeCopies,
	idxIntermediateBytes: CounterIntermediateBytes,
}

func knownCounterIndex(c Counter) int {
	switch c {
	case CounterInputBytes:
		return idxInputBytes
	case CounterReadBytes:
		return idxReadBytes
	case CounterReadOps:
		return idxReadOps
	case CounterParseItems:
		return idxParseItems
	case CounterGraphScans:
		return idxGraphScans
	case CounterGraphEdges:
		return idxGraphEdges
	case CounterSetElementWork:
		return idxSetElementWork
	case CounterAnalysisUpdates:
		return idxAnalysisUpdates
	case CounterRequestWork:
		return idxRequestWork
	case CounterOutputBytes:
		return idxOutputBytes
	case CounterDiagnostics:
		return idxDiagnostics
	case CounterASTDepth:
		return idxASTDepth
	case CounterArchiveEntries:
		return idxArchiveEntries
	case CounterArchiveEntryBytes:
		return idxArchiveEntryBytes
	case CounterArchiveTotalBytes:
		return idxArchiveTotalBytes
	case CounterArchiveDepth:
		return idxArchiveDepth
	case CounterNodeCopies:
		return idxNodeCopies
	case CounterIntermediateBytes:
		return idxIntermediateBytes
	default:
		return -1
	}
}

const intermediateOutputFactor int64 = 8

func intermediateLimit(l Limits) int64 {
	maxOut := l.MaxOutputBytes
	if maxOut <= 0 {
		return 0
	}
	if maxOut > math.MaxInt64/intermediateOutputFactor {
		return math.MaxInt64
	}
	return maxOut * intermediateOutputFactor
}

const (
	KindBudget   = "analysis_budget_exceeded"
	KindResource = "resource_limit"
	KindCanceled = "canceled"
)

// Limits are request-scoped. Zero fields are unlimited; negative fields are invalid.
type Limits struct {
	MaxInputBytes        int64
	MaxReadBytes         int64
	MaxParseItems        int64
	MaxGraphScans        int64
	MaxGraphEdges        int64
	MaxSetElementWork    int64
	MaxRequestWork       int64
	MaxOutputBytes       int64
	MaxASTDepth          int
	MaxDiagnostics       int
	MaxArchiveEntries    int64
	MaxArchiveEntryBytes int64
	MaxArchiveTotalBytes int64
	MaxArchiveDepth      int
	MaxNodeCopies        int64
}

// Validate reports a config error for any negative field. The message must not
// claim the class bytes are invalid.
func (l Limits) Validate() error {
	v := reflect.ValueOf(l)
	t := v.Type()
	for i := 0; i < v.NumField(); i++ {
		f := v.Field(i)
		switch f.Kind() {
		case reflect.Int, reflect.Int64:
			if f.Int() < 0 {
				return fmt.Errorf("negative limit %s", t.Field(i).Name)
			}
		}
	}
	return nil
}

func (l Limits) limitFor(c Counter) int64 {
	switch c {
	case CounterInputBytes:
		return l.MaxInputBytes
	case CounterReadBytes:
		return l.MaxReadBytes
	case CounterParseItems:
		return l.MaxParseItems
	case CounterGraphScans:
		return l.MaxGraphScans
	case CounterGraphEdges:
		return l.MaxGraphEdges
	case CounterSetElementWork:
		return l.MaxSetElementWork
	case CounterAnalysisUpdates:
		return 0
	case CounterRequestWork:
		return l.MaxRequestWork
	case CounterOutputBytes:
		return l.MaxOutputBytes
	case CounterDiagnostics:
		return int64(l.MaxDiagnostics)
	case CounterASTDepth:
		return int64(l.MaxASTDepth)
	case CounterArchiveEntries:
		return l.MaxArchiveEntries
	case CounterArchiveEntryBytes:
		return l.MaxArchiveEntryBytes
	case CounterArchiveTotalBytes:
		return l.MaxArchiveTotalBytes
	case CounterArchiveDepth:
		return int64(l.MaxArchiveDepth)
	case CounterNodeCopies:
		return l.MaxNodeCopies
	default:
		return 0
	}
}

// Error is the structured budget/cancel failure.
type Error struct {
	Kind    string
	Counter Counter
	Used    int64
	Limit   int64
	Err     error
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Err != nil {
		return fmt.Sprintf("%s: counter=%s used=%d limit=%d: %v", e.Kind, e.Counter, e.Used, e.Limit, e.Err)
	}
	return fmt.Sprintf("%s: counter=%s used=%d limit=%d", e.Kind, e.Counter, e.Used, e.Limit)
}

func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// Is reports whether err is or wraps a budget Error.
func Is(err error) bool {
	var e *Error
	return errors.As(err, &e)
}

// Budget is request-scoped, concurrency-safe, and not reset per method.
type Budget struct {
	mu            sync.Mutex
	ctx           context.Context
	limits        Limits
	knownUsed     [numKnownCounters]int64
	knownUsedMask uint32
	knownNesting  [numKnownCounters]int64
	extraUsed     map[Counter]int64
	extraNesting  map[Counter]int64
	err           error
	failed        atomic.Bool
}

func New(ctx context.Context, limits Limits) *Budget {
	return &Budget{
		ctx:    ctx,
		limits: limits,
	}
}

func (b *Budget) getUsedLocked(c Counter) int64 {
	if idx := knownCounterIndex(c); idx >= 0 {
		return b.knownUsed[idx]
	}
	return b.extraUsed[c]
}

func (b *Budget) setUsedLocked(c Counter, v int64) {
	if idx := knownCounterIndex(c); idx >= 0 {
		b.knownUsed[idx] = v
		b.knownUsedMask |= uint32(1) << uint(idx)
		return
	}
	if b.extraUsed == nil {
		b.extraUsed = make(map[Counter]int64, 4)
	}
	b.extraUsed[c] = v
}

func (b *Budget) addUsedLocked(c Counter, delta int64) {
	if idx := knownCounterIndex(c); idx >= 0 {
		b.knownUsed[idx] += delta
		b.knownUsedMask |= uint32(1) << uint(idx)
		return
	}
	if b.extraUsed == nil {
		b.extraUsed = make(map[Counter]int64, 4)
	}
	b.extraUsed[c] += delta
}

func (b *Budget) getNestingLocked(c Counter) int64 {
	if idx := knownCounterIndex(c); idx >= 0 {
		return b.knownNesting[idx]
	}
	return b.extraNesting[c]
}

func (b *Budget) setNestingLocked(c Counter, v int64) {
	if idx := knownCounterIndex(c); idx >= 0 {
		b.knownNesting[idx] = v
		return
	}
	if b.extraNesting == nil {
		b.extraNesting = make(map[Counter]int64, 4)
	}
	b.extraNesting[c] = v
}

// HasReadLimits reports whether this budget enforces any classfile read/parse
// or aggregate request-work cap that requires per-read accounting on cache hits.
func (b *Budget) HasReadLimits() bool {
	return b != nil && (b.limits.MaxReadBytes > 0 || b.limits.MaxParseItems > 0 || b.limits.MaxInputBytes > 0 || b.limits.MaxRequestWork > 0)
}

// Limit reports the immutable configured bound. Zero means unbounded, including
// a nil budget. Adapters must inspect the actual Work instead of claiming a
// tighter aggregate bound through their own descriptive metadata.
func (b *Budget) Limit(counter Counter) int64 {
	if b == nil {
		return 0
	}
	return b.limits.limitFor(counter)
}

func (b *Budget) Context() context.Context {
	if b == nil {
		return nil
	}
	return b.ctx
}

func (b *Budget) setErrLocked(err error) error {
	if err != nil && b.err == nil {
		b.err = err
		b.failed.Store(true)
	}
	return b.err
}

func (b *Budget) Err() error {
	if b == nil {
		return nil
	}
	if !b.failed.Load() {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.err
}

func (b *Budget) Used(c Counter) int64 {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.getUsedLocked(c)
}

func (b *Budget) Snapshot() map[Counter]int64 {
	if b == nil {
		return map[Counter]int64{}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make(map[Counter]int64, len(b.extraUsed)+8)
	mask := b.knownUsedMask
	for i := 0; i < numKnownCounters; i++ {
		if mask&(uint32(1)<<uint(i)) != 0 {
			out[knownCounterNames[i]] = b.knownUsed[i]
		}
	}
	for k, v := range b.extraUsed {
		out[k] = v
	}
	return out
}

func (b *Budget) checkCancelLocked() error {
	if b.err != nil {
		return b.err
	}
	if b.ctx == nil {
		return nil
	}
	if err := b.ctx.Err(); err != nil {
		fail := &Error{Kind: KindCanceled, Err: err}
		b.setErrLocked(fail)
		return fail
	}
	return nil
}

// CheckContext also honors an explicit request context when callers supply a
// preexisting archive budget. The first error remains shared and sticky.
func (b *Budget) CheckContext(ctx context.Context) error {
	if b == nil {
		if ctx != nil {
			return ctx.Err()
		}
		return nil
	}
	if !b.failed.Load() && (b.ctx == nil || b.ctx.Err() == nil) && (ctx == nil || ctx.Err() == nil) {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.checkCancelLocked(); err != nil {
		return err
	}
	if ctx != nil && ctx.Err() != nil {
		return b.setErrLocked(&Error{Kind: KindCanceled, Err: ctx.Err()})
	}
	return nil
}

func overflowOrExceed(used, n, limit int64) bool {
	if n <= 0 {
		return false
	}
	if used > math.MaxInt64-n {
		return true
	}
	if limit <= 0 {
		return false
	}
	return used+n > limit
}

func kindFor(c Counter) string {
	if c == CounterAnalysisUpdates {
		return KindBudget
	}
	return KindResource
}

func exceedError(c Counter, used, n, limit int64) *Error {
	reported := limit
	if limit <= 0 || used > math.MaxInt64-n {
		reported = math.MaxInt64
		if limit > 0 {
			reported = limit
		}
	}
	return &Error{Kind: kindFor(c), Counter: c, Used: used, Limit: reported}
}

// Charge checks cancel, then (used+n) against the counter limit, then adds n to
// RequestWork (except when c is already RequestWork), all before the caller
// allocates. n<=0 is a cancel check only. Nil Budget is a no-op success.
func (b *Budget) Charge(c Counter, n int64) error {
	if b == nil {
		return nil
	}
	if n <= 0 && !b.failed.Load() && (b.ctx == nil || b.ctx.Err() == nil) {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.err != nil {
		return b.err
	}
	if err := b.checkCancelLocked(); err != nil {
		return err
	}
	if n <= 0 {
		return nil
	}
	return b.chargeLocked(c, n, true)
}

// ChargeRead is a zero-allocation equivalent of ChargeMany for classfile
// read_bytes and read_ops counters.
func (b *Budget) ChargeRead(readBytes, readOps int64) error {
	if b == nil {
		return nil
	}
	if readBytes <= 0 && readOps <= 0 && !b.failed.Load() && (b.ctx == nil || b.ctx.Err() == nil) {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.checkCancelLocked(); err != nil {
		return err
	}
	total := int64(0)
	if readBytes > 0 {
		if overflowOrExceed(b.knownUsed[idxReadBytes], readBytes, b.limits.MaxReadBytes) {
			return b.setErrLocked(exceedError(CounterReadBytes, b.knownUsed[idxReadBytes], readBytes, b.limits.MaxReadBytes))
		}
		total = readBytes
	}
	if readOps > 0 {
		if overflowOrExceed(b.knownUsed[idxReadOps], readOps, 0) {
			return b.setErrLocked(exceedError(CounterReadOps, b.knownUsed[idxReadOps], readOps, 0))
		}
		if total > math.MaxInt64-readOps {
			return b.setErrLocked(exceedError(CounterRequestWork, total, readOps, b.limits.MaxRequestWork))
		}
		total += readOps
	}
	if total > 0 && overflowOrExceed(b.knownUsed[idxRequestWork], total, b.limits.MaxRequestWork) {
		return b.setErrLocked(exceedError(CounterRequestWork, b.knownUsed[idxRequestWork], total, b.limits.MaxRequestWork))
	}
	if readBytes > 0 {
		b.knownUsed[idxReadBytes] += readBytes
		b.knownUsedMask |= uint32(1) << idxReadBytes
	}
	if readOps > 0 {
		b.knownUsed[idxReadOps] += readOps
		b.knownUsedMask |= uint32(1) << idxReadOps
	}
	if total > 0 {
		b.knownUsed[idxRequestWork] += total
		b.knownUsedMask |= uint32(1) << idxRequestWork
	}
	return nil
}

// ChargeMany validates every named counter and aggregate request work before
// committing any counter. Sorted names make simultaneous failures deterministic.
// Nonpositive entries retain Charge's cancellation-check-only semantics.
func (b *Budget) ChargeMany(cost map[Counter]int64) error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.checkCancelLocked(); err != nil {
		return err
	}
	return b.chargeManyLocked(cost, true)
}

func (b *Budget) chargeLocked(c Counter, n int64, aggregate bool) error {
	if n <= 0 {
		return nil
	}
	limit := b.limits.limitFor(c)
	idx := knownCounterIndex(c)
	var cur int64
	if idx >= 0 {
		cur = b.knownUsed[idx]
	} else {
		cur = b.extraUsed[c]
	}
	if overflowOrExceed(cur, n, limit) {
		return b.setErrLocked(exceedError(c, cur, n, limit))
	}
	if aggregate && overflowOrExceed(b.knownUsed[idxRequestWork], n, b.limits.MaxRequestWork) {
		return b.setErrLocked(exceedError(CounterRequestWork, b.knownUsed[idxRequestWork], n, b.limits.MaxRequestWork))
	}
	if !aggregate || c != CounterRequestWork {
		if idx >= 0 {
			b.knownUsed[idx] += n
			b.knownUsedMask |= uint32(1) << uint(idx)
		} else {
			if b.extraUsed == nil {
				b.extraUsed = make(map[Counter]int64, 4)
			}
			b.extraUsed[c] += n
		}
	}
	if aggregate {
		b.knownUsed[idxRequestWork] += n
		b.knownUsedMask |= uint32(1) << idxRequestWork
	}
	return nil
}

func (b *Budget) chargeManyLocked(cost map[Counter]int64, aggregate bool) error {
	var keyBuf [16]Counter
	keys := keyBuf[:0]
	for c, n := range cost {
		if n > 0 {
			keys = append(keys, c)
		}
	}
	if len(keys) <= len(keyBuf) {
		for i := 1; i < len(keys); i++ {
			k := keys[i]
			j := i - 1
			for j >= 0 && keys[j] > k {
				keys[j+1] = keys[j]
				j--
			}
			keys[j+1] = k
		}
	} else {
		slices.Sort(keys)
	}
	total := int64(0)
	for _, c := range keys {
		n := cost[c]
		cur := b.getUsedLocked(c)
		if overflowOrExceed(cur, n, b.limits.limitFor(c)) {
			return b.setErrLocked(exceedError(c, cur, n, b.limits.limitFor(c)))
		}
		if aggregate {
			if total > math.MaxInt64-n {
				return b.setErrLocked(exceedError(CounterRequestWork, total, n, b.limits.MaxRequestWork))
			}
			total += n
		}
	}
	if aggregate && overflowOrExceed(b.knownUsed[idxRequestWork], total, b.limits.MaxRequestWork) {
		return b.setErrLocked(exceedError(CounterRequestWork, b.knownUsed[idxRequestWork], total, b.limits.MaxRequestWork))
	}
	for _, c := range keys {
		if !aggregate || c != CounterRequestWork {
			b.addUsedLocked(c, cost[c])
		}
	}
	if aggregate {
		b.knownUsed[idxRequestWork] += total
		b.knownUsedMask |= uint32(1) << idxRequestWork
	}
	return nil
}

// CheckedProduct rejects unrepresentable allocation sizes before multiplication.
func CheckedProduct(count, width int64) (int64, error) {
	if count < 0 || width < 0 || width != 0 && count > math.MaxInt64/width {
		return 0, fmt.Errorf("resource_limit: allocation size overflow")
	}
	return count * width, nil
}

// CheckOutput reports whether retaining `total` emitted source bytes would
// exceed MaxOutputBytes. It does not increment counters.
func (b *Budget) CheckOutput(total int64) error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.checkCancelLocked(); err != nil {
		return err
	}
	if b.err != nil {
		return b.err
	}
	if total < 0 {
		total = 0
	}
	limit := b.limits.MaxOutputBytes
	if overflowOrExceed(0, total, limit) {
		fail := exceedError(CounterOutputBytes, 0, total, limit)
		fail.Used = total
		b.setErrLocked(fail)
		return fail
	}
	return nil
}

// EnsureOutput sets the high-water of retained emitted source to at least
// `total`. RequestWork is charged only for the delta above the previous
// high-water, so concatenating already-rendered fragments cannot multiply-count
// the same bytes.
func (b *Budget) EnsureOutput(total int64) error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.checkCancelLocked(); err != nil {
		return err
	}
	if b.err != nil {
		return b.err
	}
	if total < 0 {
		total = 0
	}
	used := b.knownUsed[idxOutputBytes]
	if total <= used {
		return nil
	}
	return b.chargeLocked(CounterOutputBytes, total-used, true)
}

// CheckAlloc records the high-water of one construction allocation against the
// derived intermediate cap (8 * MaxOutputBytes when MaxOutputBytes > 0).
func (b *Budget) CheckAlloc(n int64) error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.checkCancelLocked(); err != nil {
		return err
	}
	if b.err != nil {
		return b.err
	}
	if n <= 0 {
		return nil
	}
	limit := intermediateLimit(b.limits)
	if overflowOrExceed(0, n, limit) {
		fail := exceedError(CounterIntermediateBytes, 0, n, limit)
		fail.Used = n
		b.setErrLocked(fail)
		return fail
	}
	if n > b.knownUsed[idxIntermediateBytes] {
		b.knownUsed[idxIntermediateBytes] = n
		b.knownUsedMask |= uint32(1) << idxIntermediateBytes
	}
	return nil
}

// RemainingOutput is MaxOutputBytes minus the retained high-water.
// RenderGuarded reports whether value rendering must Check/Enter depth and
// preflight output. Unlimited default dumps must not pay this on every node.
func (b *Budget) RenderGuarded() bool {
	if b == nil {
		return false
	}
	if b.limits.MaxOutputBytes > 0 || b.limits.MaxASTDepth > 0 {
		return true
	}
	if b.ctx != nil && b.ctx.Done() != nil {
		return true
	}
	return false
}

func (b *Budget) RemainingOutput() int64 {
	if b == nil {
		return math.MaxInt64
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	limit := b.limits.MaxOutputBytes
	if limit <= 0 {
		return math.MaxInt64
	}
	used := b.knownUsed[idxOutputBytes]
	if used >= limit {
		return 0
	}
	return limit - used
}

// HasOutputLimit reports whether rendering has an explicit output cap. It is
// used by legacy renderers that cannot prove an allocation bound before they
// run; zero keeps the public "unlimited" meaning.
func (b *Budget) HasOutputLimit() bool {
	return b != nil && b.limits.MaxOutputBytes > 0
}

// RejectUnboundedRender fails closed before an opaque renderer can allocate a
// complete string. Budget-aware renderers should use Writer instead. The
// reason is attached to the sticky resource error because no exact prospective
// byte count exists for an opaque callback.
func (b *Budget) RejectUnboundedRender() error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.checkCancelLocked(); err != nil {
		return err
	}
	if b.err != nil {
		return b.err
	}
	fail := &Error{
		Kind:    KindResource,
		Counter: CounterOutputBytes,
		Used:    b.knownUsed[idxOutputBytes],
		Limit:   b.limits.MaxOutputBytes,
		Err:     errors.New("opaque renderer has no pre-allocation output bound"),
	}
	b.setErrLocked(fail)
	return fail
}

// FailRender makes a renderer's non-budget failure sticky and fail-closed.
// Writer operations normally set the budget error themselves; this covers a
// renderer that rejects an input without a Writer operation causing failure.
func (b *Budget) FailRender(err error) error {
	if b == nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if cancelErr := b.checkCancelLocked(); cancelErr != nil {
		return cancelErr
	}
	if b.err != nil {
		return b.err
	}
	if err == nil {
		err = errors.New("bounded renderer failed")
	}
	fail := &Error{
		Kind:    KindResource,
		Counter: CounterOutputBytes,
		Used:    b.knownUsed[idxOutputBytes],
		Limit:   b.limits.MaxOutputBytes,
		Err:     fmt.Errorf("bounded renderer failed: %w", err),
	}
	b.setErrLocked(fail)
	return fail
}

// FailOutputOverflow records an unrepresentable retained-output size. It is
// sticky even when the configured output cap is unlimited: integer wraparound
// must never turn an impossible size into a successful budget check.
func (b *Budget) FailOutputOverflow() error {
	fail := &Error{
		Kind:    KindResource,
		Counter: CounterOutputBytes,
		Used:    math.MaxInt64,
		Limit:   0,
		Err:     errors.New("output byte count overflow"),
	}
	if b == nil {
		return fail
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if cancelErr := b.checkCancelLocked(); cancelErr != nil {
		return cancelErr
	}
	if b.err != nil {
		return b.err
	}
	fail.Limit = b.limits.MaxOutputBytes
	b.setErrLocked(fail)
	return fail
}

// Writer is a bounded strings.Builder. Each WriteString checks the derived
// intermediate cap and MaxOutputBytes (base + buffer length) before appending.
type Writer struct {
	buf  strings.Builder
	work *Budget
	base int64
}

func NewWriter(work *Budget) *Writer {
	return &Writer{work: work}
}

func (w *Writer) SetBase(held int64) {
	if w != nil {
		if held < 0 {
			held = 0
		}
		w.base = held
	}
}

func (w *Writer) WriteString(s string) error {
	if w == nil {
		return nil
	}
	n := int64(len(s))
	if err := w.work.CheckAlloc(n); err != nil {
		return err
	}
	current := int64(w.buf.Len())
	if current > math.MaxInt64-w.base || n > math.MaxInt64-w.base-current {
		return w.work.FailOutputOverflow()
	}
	next := w.base + current + n
	if err := w.work.CheckOutput(next); err != nil {
		return err
	}
	w.buf.WriteString(s)
	return nil
}

func (w *Writer) String() string {
	if w == nil {
		return ""
	}
	return w.buf.String()
}

func (w *Writer) Len() int {
	if w == nil {
		return 0
	}
	return w.buf.Len()
}

// Check reports cancellation (or a sticky prior error) without consuming units.
func (b *Budget) Check() error {
	return b.Charge(CounterRequestWork, 0)
}

// CheckDepth treats c as a nesting gauge (AST / archive depth), not a cumulative
// visit counter. It does not increment RequestWork.
func (b *Budget) CheckDepth(c Counter, depth int64) error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.checkCancelLocked(); err != nil {
		return err
	}
	if b.err != nil {
		return b.err
	}
	if depth < 0 {
		depth = 0
	}
	limit := b.limits.limitFor(c)
	if limit > 0 && depth > limit {
		fail := &Error{Kind: KindResource, Counter: c, Used: depth, Limit: limit}
		b.setErrLocked(fail)
		return fail
	}
	if depth > b.getUsedLocked(c) {
		b.setUsedLocked(c, depth)
	}
	return nil
}

// Enter increases active nesting for a depth gauge. Leave must be paired.
func (b *Budget) Enter(c Counter) error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.checkCancelLocked(); err != nil {
		return err
	}
	if b.err != nil {
		return b.err
	}
	next := b.getNestingLocked(c) + 1
	limit := b.limits.limitFor(c)
	if limit > 0 && next > limit {
		fail := &Error{Kind: KindResource, Counter: c, Used: next, Limit: limit}
		b.setErrLocked(fail)
		return fail
	}
	b.setNestingLocked(c, next)
	if next > b.getUsedLocked(c) {
		b.setUsedLocked(c, next)
	}
	return nil
}

func (b *Budget) Leave(c Counter) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if cur := b.getNestingLocked(c); cur > 0 {
		b.setNestingLocked(c, cur-1)
	}
}

// CheckArchiveEntryBytes applies the per-entry cap to n without accumulating
// into archive_total_bytes or request_work. High-water of this counter is the
// largest single entry seen. Call Charge(CounterArchiveTotalBytes, chunk) for
// actual decompressed bytes so nested/decompile work share one aggregate.
func (b *Budget) CheckArchiveEntryBytes(n int64) error {
	if b == nil {
		return nil
	}
	if err := b.Check(); err != nil {
		return err
	}
	if n <= 0 {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.checkCancelLocked(); err != nil {
		return err
	}
	if b.err != nil {
		return b.err
	}
	limit := b.limits.MaxArchiveEntryBytes
	if overflowOrExceed(0, n, limit) {
		fail := exceedError(CounterArchiveEntryBytes, 0, n, limit)
		fail.Used = n
		b.setErrLocked(fail)
		return fail
	}
	if n > b.knownUsed[idxArchiveEntryBytes] {
		b.knownUsed[idxArchiveEntryBytes] = n
		b.knownUsedMask |= uint32(1) << idxArchiveEntryBytes
	}
	return nil
}

// ChargeArchiveEntryBytes is CheckArchiveEntryBytes plus charging n onto
// archive_total_bytes (and request_work). Use this when billing a finished
// entry as one shot. Stream readers must Check per running count and Charge
// total per chunk so bytes are not double-counted.
func (b *Budget) ChargeArchiveEntryBytes(n int64) error {
	if err := b.CheckArchiveEntryBytes(n); err != nil {
		return err
	}
	return b.Charge(CounterArchiveTotalBytes, n)
}
