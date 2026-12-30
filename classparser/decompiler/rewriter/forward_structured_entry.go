package rewriter

import (
	"slices"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
)

// A completed decision or structured try-catch keeps its original incoming
// boundary even though its wrapper is not an original instruction. Only
// forward-region boundaries use this witness: it cannot justify moving effects
// or invent an opcode origin.
type forwardEntry struct {
	statement *statements.IfStatement
	tryStmt   *statements.TryCatchStatement
	pc        int
}

func rememberForwardEntry(m *RewriteManager, original, replacement *core.Node) {
	if m == nil || original == nil || replacement == nil || !original.HasOriginPC || original.OriginPC < 0 || original.OriginPC > 65535 || original.HideNext != nil || original.IsCatchStart || original.IsTryCatch || original.HasProtectedRange || replacement.HasOriginPC || len(m.forwardEntries) >= 4096 {
		return
	}
	raw, ok := original.Statement.(*statements.ConditionStatement)
	if !ok || raw == nil || raw.Condition == nil {
		return
	}
	completed, ok := replacement.Statement.(*statements.IfStatement)
	if !ok || completed == nil || completed.Condition == nil {
		return
	}
	if m.forwardEntries == nil {
		m.forwardEntries = map[*core.Node]forwardEntry{}
	}
	m.forwardEntries[replacement] = forwardEntry{statement: completed, pc: original.OriginPC}
}

func rememberForwardTryEntry(m *RewriteManager, original, replacement *core.Node) {
	if m == nil || original == nil || replacement == nil || !original.HasProtectedRange || original.ProtectedStartPC < 0 || original.ProtectedStartPC > 65535 || original.ProtectedStartPC >= original.ProtectedEndPC || original.HideNext != nil || original.IsCatchStart || replacement.HasOriginPC || replacement.HideNext != nil || replacement.IsCatchStart || replacement.HasProtectedRange || len(m.forwardEntries) >= 4096 {
		return
	}
	raw, ok := original.Statement.(*statements.MiddleStatement)
	if !ok || raw == nil || raw.Flag != statements.MiddleTryStart {
		return
	}
	completed, ok := replacement.Statement.(*statements.TryCatchStatement)
	if !ok || completed == nil || len(completed.Exception) == 0 || len(completed.Handlers) != len(completed.Exception) {
		return
	}
	if m.forwardEntries == nil {
		m.forwardEntries = map[*core.Node]forwardEntry{}
	}
	m.forwardEntries[replacement] = forwardEntry{tryStmt: completed, pc: original.ProtectedStartPC}
}

func rawTypedTryEntryPC(m *RewriteManager, n *core.Node) (int, bool) {
	if m == nil || n == nil || n.HasOriginPC || n.HideNext != nil || n.IsCatchStart || n.HasPendingTryDispatch() || !n.HasProtectedRange || n.ProtectedStartPC < 0 || n.ProtectedStartPC > 65535 || n.ProtectedStartPC >= n.ProtectedEndPC {
		return 0, false
	}
	raw, ok := n.Statement.(*statements.MiddleStatement)
	if !ok || raw == nil || raw.Flag != statements.MiddleTryStart {
		return 0, false
	}
	hasHandler := false
	for _, nx := range n.Next {
		if nx == nil || !nx.IsCatchStart {
			continue
		}
		hasHandler = true
		if nx.CatchHandler == nil || nx.CatchHandler.CatchAll || !nx.HasOriginPC || nx.OriginPC < 0 || nx.OriginPC > 65535 || !m.ownsNode(n, nx) {
			return 0, false
		}
	}
	if !hasHandler {
		return 0, false
	}
	return n.ProtectedStartPC, true
}

func rawTypedTryOwnsHandlerRow(n *core.Node, row core.HandlerRange, pc int) bool {
	if n == nil || row.CatchType == 0 {
		return false
	}
	for _, nx := range n.Next {
		if nx == nil || !nx.IsCatchStart || nx.CatchHandler == nil || nx.CatchHandler.CatchAll || !nx.HasOriginPC || nx.OriginPC != int(row.HandlerPc) {
			continue
		}
		for _, rng := range nx.CatchHandler.ProtectedRanges {
			if int(row.StartPc) >= rng[0] && int(row.EndPc) <= rng[1] && pc >= rng[0] && pc < rng[1] {
				return true
			}
		}
		if int(row.StartPc) >= n.ProtectedStartPC && int(row.EndPc) <= n.ProtectedEndPC && pc >= int(row.StartPc) && pc < int(row.EndPc) {
			return true
		}
	}
	return false
}

func forwardEntryPC(m *RewriteManager, n *core.Node) (int, bool) {
	if n == nil {
		return 0, false
	}
	if n.HasOriginPC {
		return n.OriginPC, n.OriginPC >= 0 && n.OriginPC <= 65535
	}
	if pc, ok := rawTypedTryEntryPC(m, n); ok {
		return pc, true
	}
	if m == nil || n.HideNext != nil || n.IsCatchStart || n.HasProtectedRange {
		return 0, false
	}
	proof, ok := m.forwardEntries[n]
	if !ok || proof.pc < 0 || proof.pc > 65535 {
		return 0, false
	}
	if !n.IsTryCatch {
		if current, typed := n.Statement.(*statements.IfStatement); typed && current != nil && current == proof.statement && current.Condition != nil {
			return proof.pc, true
		}
	}
	if current, typed := n.Statement.(*statements.TryCatchStatement); typed && current != nil && current == proof.tryStmt && len(current.Exception) > 0 && len(current.Handlers) == len(current.Exception) {
		return proof.pc, true
	}
	return 0, false
}

func tryCatchOwnsHandlerRow(tc *statements.TryCatchStatement, row core.HandlerRange, pc int) bool {
	if tc == nil {
		return false
	}
	for _, h := range tc.Handlers {
		if h.EntryPC != int(row.HandlerPc) || h.CatchAll != (row.CatchType == 0) {
			continue
		}
		for _, rng := range h.ProtectedRanges {
			if int(row.StartPc) >= rng[0] && int(row.EndPc) <= rng[1] && pc >= rng[0] && pc < rng[1] {
				return true
			}
		}
	}
	return false
}

func forwardExitExternalDomainMatchesOwner(m *RewriteManager, owner, exit *core.Node, remaining *int) bool {
	if m == nil || owner == nil || exit == nil || !owner.HasOriginPC || owner.OriginPC < 0 || owner.OriginPC > 65535 {
		return false
	}
	pc, ok := forwardEntryPC(m, exit)
	if !ok {
		return false
	}
	*remaining -= len(m.originalHandlers) + 1
	if *remaining < 0 {
		return false
	}
	var witnessedTry *statements.TryCatchStatement
	_, isRawTypedTry := rawTypedTryEntryPC(m, exit)
	if !exit.HasOriginPC && !isRawTypedTry {
		if proof, hasProof := m.forwardEntries[exit]; hasProof {
			if tc, isTC := exit.Statement.(*statements.TryCatchStatement); isTC && tc != nil && tc == proof.tryStmt {
				witnessedTry = tc
			}
		}
	}
	var exitExternal, ownerDomain [][2]uint16
	for _, row := range m.originalHandlers {
		if row.StartPc >= row.EndPc {
			return false
		}
		if pc >= int(row.StartPc) && pc < int(row.EndPc) && !tryCatchOwnsHandlerRow(witnessedTry, row, pc) && !(isRawTypedTry && rawTypedTryOwnsHandlerRow(exit, row, pc)) {
			exitExternal = append(exitExternal, [2]uint16{row.HandlerPc, row.CatchType})
		}
		if owner.OriginPC >= int(row.StartPc) && owner.OriginPC < int(row.EndPc) {
			ownerDomain = append(ownerDomain, [2]uint16{row.HandlerPc, row.CatchType})
		}
	}
	return slices.Equal(exitExternal, ownerDomain)
}
