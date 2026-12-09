package workbudget

import (
	"context"
	"testing"
)

func TestFixedCounterArraysAndCustomCounterFallback(t *testing.T) {
	b := New(context.Background(), Limits{
		MaxReadBytes:         100,
		MaxOutputBytes:       50,
		MaxArchiveEntryBytes: 64,
		MaxASTDepth:          2,
		MaxRequestWork:       500,
	})

	// Untouched counters must not appear in Snapshot.
	if snap := b.Snapshot(); len(snap) != 0 {
		t.Fatalf("expected empty initial snapshot, got %v", snap)
	}

	if err := b.ChargeRead(30, 5); err != nil {
		t.Fatalf("ChargeRead failed: %v", err)
	}
	if err := b.Charge(CounterGraphScans, 12); err != nil {
		t.Fatalf("Charge(known) failed: %v", err)
	}
	const customCounter Counter = "custom_test_counter"
	if err := b.Charge(customCounter, 7); err != nil {
		t.Fatalf("Charge(custom) failed: %v", err)
	}
	if err := b.CheckAlloc(40); err != nil {
		t.Fatalf("CheckAlloc failed: %v", err)
	}
	if err := b.CheckArchiveEntryBytes(24); err != nil {
		t.Fatalf("CheckArchiveEntryBytes failed: %v", err)
	}
	if err := b.Enter(CounterASTDepth); err != nil {
		t.Fatalf("Enter(known) failed: %v", err)
	}
	if err := b.Enter(customCounter); err != nil {
		t.Fatalf("Enter(custom) failed: %v", err)
	}
	b.Leave(customCounter)
	b.Leave(CounterASTDepth)

	if got := b.Used(CounterReadBytes); got != 30 {
		t.Fatalf("read_bytes=%d, want 30", got)
	}
	if got := b.Used(CounterReadOps); got != 5 {
		t.Fatalf("read_ops=%d, want 5", got)
	}
	if got := b.Used(CounterGraphScans); got != 12 {
		t.Fatalf("graph_scans=%d, want 12", got)
	}
	if got := b.Used(customCounter); got != 7 {
		t.Fatalf("custom_test_counter=%d, want 7", got)
	}
	if got := b.Used(CounterRequestWork); got != 30+5+12+7 {
		t.Fatalf("request_work=%d, want 54", got)
	}
	if got := b.Used(CounterIntermediateBytes); got != 40 {
		t.Fatalf("intermediate_bytes=%d, want 40", got)
	}
	if got := b.Used(CounterArchiveEntryBytes); got != 24 {
		t.Fatalf("archive_entry_bytes=%d, want 24", got)
	}
	if got := b.Used(CounterASTDepth); got != 1 {
		t.Fatalf("ast_depth=%d, want 1", got)
	}

	snap := b.Snapshot()
	if len(snap) != 8 {
		t.Fatalf("unexpected snapshot size %d: %v", len(snap), snap)
	}
	if snap[CounterGraphScans] != 12 || snap[customCounter] != 7 || snap[CounterRequestWork] != 54 {
		t.Fatalf("snapshot mismatch: %v", snap)
	}
	if _, ok := snap[CounterNodeCopies]; ok {
		t.Fatalf("unwritten counter node_copies leaked into snapshot: %v", snap)
	}
}
