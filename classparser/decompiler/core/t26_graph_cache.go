package core

import (
	"container/list"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// VirtualExitSentinel is the analysis-only postdominator used when a domain has
// no real return/throw exit, or when an infinite component is connected to the
// virtual sink. It is never a real SemanticCFG node and must not be emitted as a
// return.
const VirtualExitSentinel = -2

const defaultGraphAnalysisCacheCapacity = 64

// AnalysisKind selects a cached graph query.
type AnalysisKind uint8

const (
	AnalysisDominators AnalysisKind = iota
	AnalysisPostDominators
	AnalysisLoopForest
)

// GraphAnalysisDomain is part of the cache key: sorted roots plus whether
// exception edges are in the analyzed graph.
type GraphAnalysisDomain struct {
	Roots            []int
	IncludeException bool
}

// CachedNaturalLoop is one natural loop (header + body + back-edges).
type CachedNaturalLoop struct {
	Header    int
	Nodes     []int
	BackEdges [][2]int
}

// GraphAnalysis is an immutable snapshot of a cached query. Callers receive a
// deep copy; mutating the returned slices must not poison the cache.
type GraphAnalysis struct {
	Kind              AnalysisKind
	Domain            GraphAnalysisDomain
	IDom              []int
	IPDom             []int
	VirtualExitUsed   bool
	LoopHeaders       []int
	Loops             []CachedNaturalLoop
	NodeCount         int
	domTin, domTout   []int
	pdomTin, pdomTout []int
}

// graphAnalysisState is attached to an immutable SemanticCFG.
type graphAnalysisState struct {
	id    uint64
	cache *GraphAnalysisCache
}

var (
	nextAnalysisGraphID atomic.Uint64
	analysisInitMu      sync.Mutex
)

type cacheKey struct {
	graphID    uint64
	epoch      uint64
	kind       AnalysisKind
	includeExc bool
	roots      string
}

type cacheEntry struct {
	key cacheKey
	val *GraphAnalysis
	el  *list.Element
}

// GraphAnalysisCache is a bounded LRU of dominance / postdominance / loop-forest
// results. Immutable SemanticCFG caches and mutable rewriter-style graphs must
// use distinct GraphAnalysisCache instances (and distinct graph IDs).
type GraphAnalysisCache struct {
	mu           sync.Mutex
	capacity     int
	entries      map[cacheKey]*cacheEntry
	lru          *list.List
	computes     int64
	nodesTouched int64
}

// NewGraphAnalysisCache returns an LRU cache. Capacity < 1 is treated as 1 so
// T26-C05 can exercise the eviction bound.
func NewGraphAnalysisCache(capacity int) *GraphAnalysisCache {
	if capacity < 1 {
		capacity = 1
	}
	return &GraphAnalysisCache{
		capacity: capacity,
		entries:  map[cacheKey]*cacheEntry{},
		lru:      list.New(),
	}
}

// SetCapacity updates the eviction bound. Existing entries above the new
// capacity are dropped from the LRU tail.
func (c *GraphAnalysisCache) SetCapacity(capacity int) {
	if c == nil {
		return
	}
	if capacity < 1 {
		capacity = 1
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.capacity = capacity
	for c.lru.Len() > c.capacity {
		c.evictTailLocked()
	}
}

// ComputeCount is the number of actual constructions (cache misses).
func (c *GraphAnalysisCache) ComputeCount() int64 {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.computes
}

// NodesTouched is the sum of node counts processed during constructions.
func (c *GraphAnalysisCache) NodesTouched() int64 {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.nodesTouched
}

func (c *GraphAnalysisCache) evictTailLocked() {
	back := c.lru.Back()
	if back == nil {
		return
	}
	ent := back.Value.(*cacheEntry)
	c.lru.Remove(back)
	delete(c.entries, ent.key)
}

func domainRootsKey(roots []int) string {
	if len(roots) == 0 {
		return ""
	}
	cp := append([]int(nil), roots...)
	sort.Ints(cp)
	var b strings.Builder
	for i, r := range cp {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.Itoa(r))
	}
	return b.String()
}

func cloneAnalysis(a *GraphAnalysis) *GraphAnalysis {
	if a == nil {
		return nil
	}
	out := *a
	out.IDom = append([]int(nil), a.IDom...)
	out.IPDom = append([]int(nil), a.IPDom...)
	out.domTin = append([]int(nil), a.domTin...)
	out.domTout = append([]int(nil), a.domTout...)
	out.pdomTin = append([]int(nil), a.pdomTin...)
	out.pdomTout = append([]int(nil), a.pdomTout...)
	out.LoopHeaders = append([]int(nil), a.LoopHeaders...)
	out.Domain.Roots = append([]int(nil), a.Domain.Roots...)
	if len(a.Loops) > 0 {
		out.Loops = make([]CachedNaturalLoop, len(a.Loops))
		for i, lp := range a.Loops {
			out.Loops[i] = CachedNaturalLoop{
				Header:    lp.Header,
				Nodes:     append([]int(nil), lp.Nodes...),
				BackEdges: append([][2]int(nil), lp.BackEdges...),
			}
		}
	}
	return &out
}

func (c *GraphAnalysisCache) getOrCompute(graphID, epoch uint64, kind AnalysisKind, domain GraphAnalysisDomain, succs [][]int) *GraphAnalysis {
	return cloneAnalysis(c.getOrComputeShared(graphID, epoch, kind, domain, succs))
}

// getOrComputeShared returns the cache-owned immutable snapshot without the
// defensive deep copy GetOrCompute performs. It is for scalar queries
// (Dominates / PostDominates) that only read the result. The returned snapshot
// must not be mutated or embedded in caller-visible state; holding the pointer
// across eviction is safe because the value itself is never mutated.
func (c *GraphAnalysisCache) getOrComputeShared(graphID, epoch uint64, kind AnalysisKind, domain GraphAnalysisDomain, succs [][]int) *GraphAnalysis {
	key := cacheKey{
		graphID:    graphID,
		epoch:      epoch,
		kind:       kind,
		includeExc: domain.IncludeException,
		roots:      domainRootsKey(domain.Roots),
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if ent, ok := c.entries[key]; ok {
		c.lru.MoveToFront(ent.el)
		return ent.val
	}
	n := len(succs)
	var computed *GraphAnalysis
	switch kind {
	case AnalysisDominators:
		idom := computeImmediateDominators(n, succs, domain.Roots)
		tin, tout := computeParentTreeIntervals(idom)
		computed = &GraphAnalysis{
			Kind:      AnalysisDominators,
			Domain:    GraphAnalysisDomain{Roots: append([]int(nil), domain.Roots...), IncludeException: domain.IncludeException},
			IDom:      idom,
			NodeCount: n,
			domTin:    tin,
			domTout:   tout,
		}
	case AnalysisPostDominators:
		ipdom, used := computeImmediatePostDominators(n, succs, domain.Roots)
		ptin, ptout := computeParentTreeIntervals(ipdom)
		computed = &GraphAnalysis{
			Kind:            AnalysisPostDominators,
			Domain:          GraphAnalysisDomain{Roots: append([]int(nil), domain.Roots...), IncludeException: domain.IncludeException},
			IPDom:           ipdom,
			VirtualExitUsed: used,
			NodeCount:       n,
			pdomTin:         ptin,
			pdomTout:        ptout,
		}
	case AnalysisLoopForest:
		idom := computeImmediateDominators(n, succs, domain.Roots)
		tin, tout := computeParentTreeIntervals(idom)
		headers, loops := computeLoopForestWithIntervals(n, succs, idom, tin, tout)
		computed = &GraphAnalysis{
			Kind:        AnalysisLoopForest,
			Domain:      GraphAnalysisDomain{Roots: append([]int(nil), domain.Roots...), IncludeException: domain.IncludeException},
			IDom:        idom,
			LoopHeaders: headers,
			Loops:       loops,
			NodeCount:   n,
			domTin:      tin,
			domTout:     tout,
		}
	default:
		computed = &GraphAnalysis{Kind: kind, NodeCount: n}
	}
	c.computes++
	c.nodesTouched += int64(n)
	ent := &cacheEntry{key: key, val: computed}
	ent.el = c.lru.PushFront(ent)
	c.entries[key] = ent
	if c.lru.Len() > c.capacity {
		c.evictTailLocked()
	}
	return computed
}

func (g *SemanticCFG) analysisState() *graphAnalysisState {
	analysisInitMu.Lock()
	defer analysisInitMu.Unlock()
	if g.analysis == nil {
		g.analysis = &graphAnalysisState{
			id:    nextAnalysisGraphID.Add(1),
			cache: NewGraphAnalysisCache(defaultGraphAnalysisCacheCapacity),
		}
	}
	return g.analysis
}

// SetAnalysisCacheCapacity bounds the SemanticCFG analysis LRU (tests use 1).
func (g *SemanticCFG) SetAnalysisCacheCapacity(capacity int) {
	g.analysisState().cache.SetCapacity(capacity)
}

// AnalysisComputeCount reports cache misses on this CFG.
func (g *SemanticCFG) AnalysisComputeCount() int64 {
	if g.analysis == nil || g.analysis.cache == nil {
		return 0
	}
	return g.analysis.cache.ComputeCount()
}

// AnalysisNodesTouched reports construction work on this CFG.
func (g *SemanticCFG) AnalysisNodesTouched() int64 {
	if g.analysis == nil || g.analysis.cache == nil {
		return 0
	}
	return g.analysis.cache.NodesTouched()
}

func (g *SemanticCFG) initAdjacency() {
	g.adjacencyOnce.Do(func() {
		idx := make(map[*OpCode]int, len(g.Nodes))
		if g.order != nil && len(g.order) == len(g.Nodes) {
			for n, i := range g.order {
				idx[n] = i
			}
		} else {
			for i, n := range g.Nodes {
				idx[n] = i
			}
		}
		g.nodeIndexes = idx
		for mode := range g.successors {
			includeException := mode == 1
			counts := make([]int, len(g.Nodes))
			total := 0
			hasExceptionEdge := false
			for _, e := range g.Edges {
				if e.Kind == EdgeException {
					hasExceptionEdge = true
					if !includeException {
						continue
					}
				}
				if u, ok := idx[e.From]; ok {
					if _, ok2 := idx[e.To]; ok2 {
						counts[u]++
						total++
					}
				}
			}
			succs := make([][]int, len(g.Nodes))
			var slab []int
			if total > 0 {
				slab = make([]int, total)
				off := 0
				for u, c := range counts {
					if c > 0 {
						succs[u] = slab[off : off : off+c]
						off += c
					}
				}
			}
			var seen []map[int]struct{}
			for _, e := range g.Edges {
				if !includeException && e.Kind == EdgeException {
					continue
				}
				u, ok1 := idx[e.From]
				v, ok2 := idx[e.To]
				if !ok1 || !ok2 {
					continue
				}
				if seen != nil && seen[u] != nil {
					if _, dup := seen[u][v]; dup {
						continue
					}
					seen[u][v] = struct{}{}
					succs[u] = append(succs[u], v)
					continue
				}
				list := succs[u]
				dup := false
				for _, existing := range list {
					if existing == v {
						dup = true
						break
					}
				}
				if dup {
					continue
				}
				list = append(list, v)
				succs[u] = list
				if len(list) >= 8 {
					if seen == nil {
						seen = make([]map[int]struct{}, len(g.Nodes))
					}
					m := make(map[int]struct{}, len(list)*2)
					for _, existing := range list {
						m[existing] = struct{}{}
					}
					seen[u] = m
				}
			}
			g.successors[mode] = succs
			if mode == 0 && !hasExceptionEdge {
				g.successors[1] = succs
				break
			}
		}
	})
}

func (g *SemanticCFG) nodeIndexMap() map[*OpCode]int {
	g.initAdjacency()
	out := make(map[*OpCode]int, len(g.nodeIndexes))
	for node, index := range g.nodeIndexes {
		out[node] = index
	}
	return out
}

func cloneIndexLists(in [][]int) [][]int {
	out := make([][]int, len(in))
	for i := range in {
		out[i] = append([]int(nil), in[i]...)
	}
	return out
}

func (g *SemanticCFG) cachedSuccessorIndexLists(includeException bool) [][]int {
	g.initAdjacency()
	if includeException {
		return g.successors[1]
	}
	return g.successors[0]
}

func (g *SemanticCFG) successorIndexLists(includeException bool) [][]int {
	return cloneIndexLists(g.cachedSuccessorIndexLists(includeException))
}

// GetOrCompute returns a copied analysis snapshot for this immutable CFG.
func (g *SemanticCFG) GetOrCompute(kind AnalysisKind, domain GraphAnalysisDomain) *GraphAnalysis {
	st := g.analysisState()
	return st.cache.getOrCompute(st.id, 0, kind, domain, g.cachedSuccessorIndexLists(domain.IncludeException))
}

// Dominates is the scalar query used by proofs that only need a yes/no answer.
// It reuses the cache-owned analysis and allocates nothing; callers must not use
// it to obtain mutable analysis arrays.
func (g *SemanticCFG) Dominates(dominator, node int) bool {
	if g == nil || dominator < 0 || node < 0 {
		return false
	}
	st := g.analysisState()
	analysis := st.cache.getOrComputeShared(st.id, 0, AnalysisDominators,
		GraphAnalysisDomain{Roots: []int{0}, IncludeException: true},
		g.cachedSuccessorIndexLists(true))
	return analysis != nil && analysis.Dominates(dominator, node)
}

// Dominates reports whether dominator dominates node in this snapshot.
func (a *GraphAnalysis) Dominates(dominator, node int) bool {
	if a == nil {
		return false
	}
	if len(a.domTin) == len(a.IDom) && len(a.domTout) == len(a.IDom) {
		if dominator < 0 || dominator >= len(a.domTin) || node < 0 || node >= len(a.domTin) {
			return false
		}
		dt := a.domTin[dominator]
		nt := a.domTin[node]
		return dt > 0 && nt > 0 && dt <= nt && a.domTout[node] <= a.domTout[dominator]
	}
	return idomDominates(a.IDom, dominator, node)
}

// PostDominates reports whether p postdominates n. The virtual exit is never a
// real return, so PostDominates(VirtualExitSentinel, n) is always false.
func (a *GraphAnalysis) PostDominates(p, n int) bool {
	if a == nil || n < 0 || n >= len(a.IPDom) {
		return false
	}
	if p == VirtualExitSentinel {
		return false
	}
	if len(a.pdomTin) == len(a.IPDom) && len(a.pdomTout) == len(a.IPDom) {
		if p < 0 || p >= len(a.pdomTin) {
			return false
		}
		pt := a.pdomTin[p]
		nt := a.pdomTin[n]
		return pt > 0 && nt > 0 && pt <= nt && a.pdomTout[n] <= a.pdomTout[p]
	}
	// -1 denotes a node outside this root domain, including self queries.
	if a.IPDom[n] == -1 {
		return false
	}
	if p == n {
		return true
	}
	// A parent relation has one successor per node. After len(parents)
	// steps, a nonterminating walk must have revisited a node; a per-query
	// visited map cannot discover another ancestor.
	cur := n
	for steps := 0; steps < len(a.IPDom) && cur >= 0 && cur < len(a.IPDom); steps++ {
		d := a.IPDom[cur]
		if d == p {
			return true
		}
		if d == VirtualExitSentinel || d < 0 {
			return false
		}
		if d == cur {
			return cur == p
		}
		cur = d
	}
	return false
}

func uniqueInts(in []int) []int {
	if len(in) == 0 {
		return nil
	}
	seen := map[int]struct{}{}
	out := make([]int, 0, len(in))
	for _, v := range in {
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

type dominatorScratch struct {
	reach    []bool
	stack    []int
	filtered []int
	succs2   [][]int
	preds    [][]int
	rpoIndex []int
	idom2    []int
	color    []uint8
	post     []int
	frames   []rpoFrame
}

type rpoFrame struct{ u, i int }

var dominatorScratchPool = sync.Pool{New: func() any { return &dominatorScratch{} }}

func reachableFrom(n int, succs [][]int, roots []int) []bool {
	mark, _ := reachableFromInto(n, succs, roots, nil, nil)
	return mark
}

func reachableFromInto(n int, succs [][]int, roots []int, mark []bool, stack []int) ([]bool, []int) {
	if cap(mark) < n {
		mark = make([]bool, n)
	} else {
		mark = mark[:n]
		clear(mark)
	}
	stack = stack[:0]
	for _, r := range roots {
		if r >= 0 && r < n && !mark[r] {
			mark[r] = true
			stack = append(stack, r)
		}
	}
	for len(stack) > 0 {
		u := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, v := range succs[u] {
			if v >= 0 && v < n && !mark[v] {
				mark[v] = true
				stack = append(stack, v)
			}
		}
	}
	return mark, stack
}

func reversePostorder(n int, succs [][]int, starts []int) []int {
	return reversePostorderInto(n, succs, starts, &dominatorScratch{})
}

func reversePostorderInto(n int, succs [][]int, starts []int, scratch *dominatorScratch) []int {
	if scratch == nil {
		scratch = &dominatorScratch{}
	}
	color := scratch.color
	if cap(color) < n {
		color = make([]uint8, n)
	} else {
		color = color[:n]
		clear(color)
	}
	post := scratch.post[:0]
	if cap(post) < n {
		post = make([]int, 0, n)
	}
	stack := scratch.frames[:0]
	if cap(stack) < n {
		stack = make([]rpoFrame, 0, n)
	}
	for _, s := range starts {
		if s < 0 || s >= n || color[s] != 0 {
			continue
		}
		stack = append(stack, rpoFrame{s, 0})
		color[s] = 1
		for len(stack) > 0 {
			top := &stack[len(stack)-1]
			if top.i < len(succs[top.u]) {
				v := succs[top.u][top.i]
				top.i++
				if v >= 0 && v < n && color[v] == 0 {
					color[v] = 1
					stack = append(stack, rpoFrame{v, 0})
				}
				continue
			}
			color[top.u] = 2
			post = append(post, top.u)
			stack = stack[:len(stack)-1]
		}
	}
	for i, j := 0, len(post)-1; i < j; i, j = i+1, j-1 {
		post[i], post[j] = post[j], post[i]
	}
	scratch.color = color
	scratch.post = post
	scratch.frames = stack
	return post
}

func resizeIntLists(lists [][]int, n int) [][]int {
	if cap(lists) < n {
		return make([][]int, n)
	}
	lists = lists[:n]
	for i := range lists {
		lists[i] = lists[i][:0]
	}
	return lists
}

func resizeIntSlice(values []int, n int) []int {
	if cap(values) < n {
		return make([]int, n)
	}
	return values[:n]
}

// computeImmediateDominators is the cached Lengauer-style iterative IDom
// (Cooper/Harvey/Kennedy). A virtual source is used only when the domain has
// multiple roots.
func computeImmediateDominators(n int, succs [][]int, roots []int) []int {
	idom := make([]int, n)
	for i := range idom {
		idom[i] = -1
	}
	if n == 0 {
		return idom
	}
	scratch := dominatorScratchPool.Get().(*dominatorScratch)
	defer func() {
		const maxPooledDominatorNodes = 4096
		if cap(scratch.succs2) <= maxPooledDominatorNodes && cap(scratch.preds) <= maxPooledDominatorNodes {
			dominatorScratchPool.Put(scratch)
		}
	}()
	roots = uniqueInts(roots)
	reach, stack := reachableFromInto(n, succs, roots, scratch.reach, scratch.stack)
	scratch.reach, scratch.stack = reach, stack[:0]
	filtered := scratch.filtered[:0]
	for _, r := range roots {
		if r >= 0 && r < n && reach[r] {
			filtered = append(filtered, r)
		}
	}
	scratch.filtered = filtered[:0]
	if len(filtered) == 0 {
		return idom
	}
	vs := n
	total := n + 1
	succs2 := resizeIntLists(scratch.succs2, total)
	scratch.succs2 = succs2
	for i := 0; i < n; i++ {
		if !reach[i] {
			continue
		}
		for _, v := range succs[i] {
			if v >= 0 && v < n && reach[v] {
				succs2[i] = append(succs2[i], v)
			}
		}
	}
	succs2[vs] = append(succs2[vs][:0], filtered...)
	preds := resizeIntLists(scratch.preds, total)
	scratch.preds = preds
	for u := 0; u < total; u++ {
		for _, v := range succs2[u] {
			preds[v] = append(preds[v], u)
		}
	}
	start := [1]int{vs}
	rpo := reversePostorderInto(total, succs2, start[:], scratch)
	rpoIndex := resizeIntSlice(scratch.rpoIndex, total)
	scratch.rpoIndex = rpoIndex
	for i := range rpoIndex {
		rpoIndex[i] = -1
	}
	for i, u := range rpo {
		rpoIndex[u] = i
	}
	idom2 := resizeIntSlice(scratch.idom2, total)
	scratch.idom2 = idom2
	for i := range idom2 {
		idom2[i] = -1
	}
	idom2[vs] = vs
	intersect := func(b1, b2 int) int {
		for b1 != b2 {
			for rpoIndex[b1] > rpoIndex[b2] {
				b1 = idom2[b1]
				if b1 < 0 {
					return b2
				}
			}
			for rpoIndex[b2] > rpoIndex[b1] {
				b2 = idom2[b2]
				if b2 < 0 {
					return b1
				}
			}
		}
		return b1
	}
	changed := true
	for changed {
		changed = false
		for _, b := range rpo {
			if b == vs {
				continue
			}
			newIdom := -1
			for _, p := range preds[b] {
				if idom2[p] != -1 {
					newIdom = p
					break
				}
			}
			if newIdom == -1 {
				continue
			}
			for _, p := range preds[b] {
				if p == newIdom {
					continue
				}
				if idom2[p] != -1 {
					newIdom = intersect(p, newIdom)
				}
			}
			if idom2[b] != newIdom {
				idom2[b] = newIdom
				changed = true
			}
		}
	}
	for i := 0; i < n; i++ {
		if !reach[i] {
			continue
		}
		d := idom2[i]
		if d == vs || d == i {
			idom[i] = i
		} else if d >= 0 && d < n {
			idom[i] = d
		} else {
			idom[i] = i
		}
	}
	return idom
}

func canReachExitMarks(n int, succs [][]int, reach []bool, exits []bool) []bool {
	rev := make([][]int, n)
	for u := 0; u < n; u++ {
		if !reach[u] {
			continue
		}
		for _, v := range succs[u] {
			if v >= 0 && v < n && reach[v] {
				rev[v] = append(rev[v], u)
			}
		}
	}
	mark := make([]bool, n)
	stack := make([]int, 0, n)
	for i := 0; i < n; i++ {
		if exits[i] {
			mark[i] = true
			stack = append(stack, i)
		}
	}
	for len(stack) > 0 {
		u := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, p := range rev[u] {
			if !mark[p] {
				mark[p] = true
				stack = append(stack, p)
			}
		}
	}
	return mark
}

// computeImmediatePostDominators attaches a virtual exit to every real exit and
// to every reachable node that cannot reach a real exit (infinite components).
// The virtual node is analysis-only.
func computeImmediatePostDominators(n int, succs [][]int, roots []int) ([]int, bool) {
	ipdom := make([]int, n)
	for i := range ipdom {
		ipdom[i] = -1
	}
	if n == 0 {
		return ipdom, false
	}
	reach := reachableFrom(n, succs, roots)
	exits := make([]bool, n)
	hasExit := false
	for i := 0; i < n; i++ {
		if !reach[i] {
			continue
		}
		alive := false
		for _, v := range succs[i] {
			if v >= 0 && v < n && reach[v] {
				alive = true
				break
			}
		}
		if !alive {
			exits[i] = true
			hasExit = true
		}
	}
	canExit := canReachExitMarks(n, succs, reach, exits)
	ve := n
	total := n + 1
	fwd := make([][]int, total)
	for i := 0; i < n; i++ {
		if !reach[i] {
			continue
		}
		for _, v := range succs[i] {
			if v >= 0 && v < n && reach[v] {
				fwd[i] = append(fwd[i], v)
			}
		}
		if exits[i] || !canExit[i] {
			fwd[i] = append(fwd[i], ve)
		}
	}
	rev := make([][]int, total)
	for u := 0; u < total; u++ {
		for _, v := range fwd[u] {
			rev[v] = append(rev[v], u)
		}
	}
	idomRev := computeImmediateDominators(total, rev, []int{ve})
	used := false
	for i := 0; i < n; i++ {
		if !reach[i] {
			continue
		}
		d := idomRev[i]
		if d == ve {
			ipdom[i] = VirtualExitSentinel
			used = true
		} else if d >= 0 && d < n && d != i {
			ipdom[i] = d
		} else if d == i {
			ipdom[i] = i
		}
	}
	if !hasExit {
		used = true
	}
	return ipdom, used
}

func idomDominates(idom []int, dominator, node int) bool {
	if node < 0 || node >= len(idom) || dominator < 0 {
		return false
	}
	if idom[node] < 0 {
		return false
	}
	if dominator == node {
		return true
	}
	// A parent relation has one successor per node. After len(parents)
	// steps, a nonterminating walk must have revisited a node; a per-query
	// visited map cannot discover another ancestor.
	cur := node
	for steps := 0; steps < len(idom) && cur >= 0 && cur < len(idom); steps++ {
		d := idom[cur]
		if d == dominator {
			return true
		}
		if d < 0 || d == cur {
			return d == dominator
		}
		cur = d
	}
	return false
}

// computeParentTreeIntervals computes Euler-tour DFS entry/exit timestamps for
// a parent-pointer forest (idom or ipdom) in O(n) time so ancestor queries
// run in O(1) instead of O(tree depth). Unreachable nodes (-1) stay tin=0;
// roots are nodes whose parent is themselves or VirtualExitSentinel.
func computeParentTreeIntervals(parents []int) (tin, tout []int) {
	n := len(parents)
	if n == 0 {
		return nil, nil
	}
	firstChild := make([]int, n)
	nextSibling := make([]int, n)
	for i := 0; i < n; i++ {
		firstChild[i] = -1
		nextSibling[i] = -1
	}
	var roots []int
	for i, p := range parents {
		if p == -1 {
			continue
		}
		if p == i || p == VirtualExitSentinel || p < 0 || p >= n {
			roots = append(roots, i)
			continue
		}
		nextSibling[i] = firstChild[p]
		firstChild[p] = i
	}
	tin = make([]int, n)
	tout = make([]int, n)
	type frame struct {
		node  int
		child int
	}
	stack := make([]frame, 0, 64)
	timer := 0
	for _, r := range roots {
		if tin[r] != 0 {
			continue
		}
		timer++
		tin[r] = timer
		stack = append(stack, frame{node: r, child: firstChild[r]})
		for len(stack) > 0 {
			top := &stack[len(stack)-1]
			c := top.child
			if c != -1 {
				top.child = nextSibling[c]
				if tin[c] == 0 {
					timer++
					tin[c] = timer
					stack = append(stack, frame{node: c, child: firstChild[c]})
				}
			} else {
				tout[top.node] = timer
				stack = stack[:len(stack)-1]
			}
		}
	}
	return tin, tout
}

func computeLoopForest(n int, succs [][]int, idom []int) ([]int, []CachedNaturalLoop) {
	tin, tout := computeParentTreeIntervals(idom)
	return computeLoopForestWithIntervals(n, succs, idom, tin, tout)
}

func computeLoopForestWithIntervals(n int, succs [][]int, idom []int, tin, tout []int) ([]int, []CachedNaturalLoop) {
	preds := make([][]int, n)
	for u := 0; u < n; u++ {
		for _, v := range succs[u] {
			if v >= 0 && v < n {
				preds[v] = append(preds[v], u)
			}
		}
	}
	type loopAcc struct {
		header    int
		nodes     map[int]struct{}
		backEdges [][2]int
	}
	byHeader := map[int]*loopAcc{}
	for u := 0; u < n; u++ {
		if idom[u] < 0 {
			continue
		}
		tu := tin[u]
		tou := tout[u]
		for _, v := range succs[u] {
			if v < 0 || v >= n || idom[v] < 0 {
				continue
			}
			tv := tin[v]
			if tv <= 0 || tu <= 0 || tv > tu || tou > tout[v] {
				continue
			}
			acc := byHeader[v]
			if acc == nil {
				acc = &loopAcc{header: v, nodes: map[int]struct{}{v: {}}}
				byHeader[v] = acc
			}
			acc.backEdges = append(acc.backEdges, [2]int{u, v})
			acc.nodes[v] = struct{}{}
			stack := []int{u}
			if _, ok := acc.nodes[u]; !ok {
				acc.nodes[u] = struct{}{}
			} else {
				stack = stack[:0]
			}
			for len(stack) > 0 {
				x := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				for _, p := range preds[x] {
					if p == v {
						continue
					}
					if _, seen := acc.nodes[p]; seen {
						continue
					}
					if idom[p] < 0 {
						continue
					}
					acc.nodes[p] = struct{}{}
					stack = append(stack, p)
				}
			}
		}
	}
	headers := make([]int, 0, len(byHeader))
	for h := range byHeader {
		headers = append(headers, h)
	}
	sort.Ints(headers)
	loops := make([]CachedNaturalLoop, 0, len(headers))
	for _, h := range headers {
		acc := byHeader[h]
		nodes := make([]int, 0, len(acc.nodes))
		for x := range acc.nodes {
			nodes = append(nodes, x)
		}
		sort.Ints(nodes)
		sort.Slice(acc.backEdges, func(i, j int) bool {
			if acc.backEdges[i][0] != acc.backEdges[j][0] {
				return acc.backEdges[i][0] < acc.backEdges[j][0]
			}
			return acc.backEdges[i][1] < acc.backEdges[j][1]
		})
		loops = append(loops, CachedNaturalLoop{Header: h, Nodes: nodes, BackEdges: acc.backEdges})
	}
	return headers, loops
}

// MutableAnalysisGraph is an independent mutation-epoch graph for rewriter-style
// Node CFGs. It must not share a cache with an immutable SemanticCFG.
type MutableAnalysisGraph struct {
	id    uint64
	epoch uint64
	n     int
	edges []mutableEdge
	cache *GraphAnalysisCache
	// Successor index lists are derived from edges and are rebuilt only when
	// the epoch changes. Scalar Dominates/PostDominates queries would otherwise
	// rebuild the same lists on every call.
	succNormal    [][]int
	succException [][]int
	succValid     bool
	// Scratch arrays reused by buildSuccessorIndexLists across topology epochs.
	countsScratch []int
	stampScratch  []uint64
	markScratch   []uint64
}

type mutableEdge struct {
	from, to  int
	exception bool
}

// NewMutableAnalysisGraph constructs a mutable analysis graph with its own cache.
func NewMutableAnalysisGraph(nodes int, cache *GraphAnalysisCache) *MutableAnalysisGraph {
	if cache == nil {
		cache = NewGraphAnalysisCache(defaultGraphAnalysisCacheCapacity)
	}
	return &MutableAnalysisGraph{
		id:    nextAnalysisGraphID.Add(1),
		n:     nodes,
		cache: cache,
	}
}

func (m *MutableAnalysisGraph) bump() {
	m.epoch++
	m.succValid = false
}

// Epoch is the mutation counter; any add/delete/replace of a node or edge misses
// previously cached results.
func (m *MutableAnalysisGraph) Epoch() uint64 { return m.epoch }

// Reset discards every edge and sets a new node count while preserving the
// graph identity and reusable scratch storage. The epoch advances, so cached
// analyses for the previous topology remain distinct even if it is later
// evicted from the LRU.
func (m *MutableAnalysisGraph) Reset(nodes int) {
	if nodes < 0 {
		nodes = 0
	}
	m.n = nodes
	m.edges = m.edges[:0]
	m.epoch++
	m.succValid = false
}

func (m *MutableAnalysisGraph) AddNode() int {
	id := m.n
	m.n++
	m.bump()
	return id
}

func (m *MutableAnalysisGraph) AddEdge(from, to int, exception bool) {
	m.edges = append(m.edges, mutableEdge{from, to, exception})
	m.bump()
}

func (m *MutableAnalysisGraph) DeleteEdge(from, to int, exception bool) {
	out := m.edges[:0]
	for _, e := range m.edges {
		if e.from == from && e.to == to && e.exception == exception {
			continue
		}
		out = append(out, e)
	}
	m.edges = out
	m.bump()
}

// ReplaceNode retires node id and rewires its incident edges onto a fresh node.
func (m *MutableAnalysisGraph) ReplaceNode(id int) int {
	fresh := m.n
	m.n++
	for i := range m.edges {
		if m.edges[i].from == id {
			m.edges[i].from = fresh
		}
		if m.edges[i].to == id {
			m.edges[i].to = fresh
		}
	}
	m.bump()
	return fresh
}

func (m *MutableAnalysisGraph) successorIndexLists(includeException bool) [][]int {
	if !m.succValid {
		m.succNormal = m.buildSuccessorIndexLists(false)
		m.succException = m.buildSuccessorIndexLists(true)
		m.succValid = true
	}
	if includeException {
		return m.succException
	}
	return m.succNormal
}

func (m *MutableAnalysisGraph) buildSuccessorIndexLists(includeException bool) [][]int {
	// The previous implementation allocated one dedupe map per source node and
	// let every successor list grow by append. Statement dominance rebuilds this
	// table after each topology change, so on a loop-heavy method those maps
	// dominated the analysis allocation. Count first to size each list exactly,
	// then dedupe with generation stamps over two flat arrays. The successor
	// table, counts, and stamps are reused across epochs; no analysis result
	// retains them after computation.
	n := m.n
	outer := &m.succNormal
	if includeException {
		outer = &m.succException
	}
	succs := *outer
	if cap(succs) < n {
		succs = make([][]int, n)
	} else {
		succs = succs[:n]
		for i := range succs {
			succs[i] = succs[i][:0]
		}
	}
	if cap(m.countsScratch) < n {
		m.countsScratch = make([]int, n)
	} else {
		m.countsScratch = m.countsScratch[:n]
		clear(m.countsScratch)
	}
	counts := m.countsScratch
	for _, e := range m.edges {
		if !includeException && e.exception {
			continue
		}
		if e.from < 0 || e.from >= n || e.to < 0 || e.to >= n {
			continue
		}
		counts[e.from]++
	}
	for from, count := range counts {
		if count > 0 && cap(succs[from]) < count {
			succs[from] = make([]int, 0, count)
		}
	}
	if cap(m.stampScratch) < n {
		m.stampScratch = make([]uint64, n)
	} else {
		m.stampScratch = m.stampScratch[:n]
		clear(m.stampScratch)
	}
	if cap(m.markScratch) < n {
		m.markScratch = make([]uint64, n)
	} else {
		m.markScratch = m.markScratch[:n]
		clear(m.markScratch)
	}
	stamps, marks := m.stampScratch, m.markScratch
	var stamp uint64
	for _, e := range m.edges {
		if !includeException && e.exception {
			continue
		}
		if e.from < 0 || e.from >= n || e.to < 0 || e.to >= n {
			continue
		}
		if stamps[e.from] == 0 {
			stamp++
			stamps[e.from] = stamp
		}
		if marks[e.to] == stamps[e.from] {
			continue
		}
		marks[e.to] = stamps[e.from]
		succs[e.from] = append(succs[e.from], e.to)
	}
	*outer = succs
	return succs
}

// GetOrCompute is the mutable-graph counterpart of SemanticCFG.GetOrCompute.
func (m *MutableAnalysisGraph) GetOrCompute(kind AnalysisKind, domain GraphAnalysisDomain) *GraphAnalysis {
	return m.cache.getOrCompute(m.id, m.epoch, kind, domain, m.successorIndexLists(domain.IncludeException))
}

// GetOrComputeShared returns the cache-owned analysis without the defensive
// deep copy. The caller must treat it as read-only and must not retain it past
// a mutation of this graph. Rewriter-internal analysis state uses it to avoid
// cloning IDom/IPDom/loop tables at every topology change.
func (m *MutableAnalysisGraph) GetOrComputeShared(kind AnalysisKind, domain GraphAnalysisDomain) *GraphAnalysis {
	return m.cache.getOrComputeShared(m.id, m.epoch, kind, domain, m.successorIndexLists(domain.IncludeException))
}

// Dominates reports whether dominator dominates node in the current graph
// epoch. Unlike GetOrCompute it does not deep-copy the cached analysis, so it
// is the scalar query for repeated dominance tests.
func (m *MutableAnalysisGraph) Dominates(domain GraphAnalysisDomain, dominator, node int) bool {
	if m == nil || m.cache == nil {
		return false
	}
	analysis := m.cache.getOrComputeShared(m.id, m.epoch, AnalysisDominators, domain, m.successorIndexLists(domain.IncludeException))
	return analysis != nil && analysis.Dominates(dominator, node)
}

// PostDominates reports whether post postdominates node in the current graph
// epoch without copying the cached analysis.
func (m *MutableAnalysisGraph) PostDominates(domain GraphAnalysisDomain, post, node int) bool {
	if m == nil || m.cache == nil {
		return false
	}
	analysis := m.cache.getOrComputeShared(m.id, m.epoch, AnalysisPostDominators, domain, m.successorIndexLists(domain.IncludeException))
	return analysis != nil && analysis.PostDominates(post, node)
}

func (m *MutableAnalysisGraph) ComputeCount() int64 { return m.cache.ComputeCount() }

func equalIntSlices(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func analysesEqual(a, b *GraphAnalysis) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Kind != b.Kind || a.VirtualExitUsed != b.VirtualExitUsed || a.NodeCount != b.NodeCount {
		return false
	}
	if a.Domain.IncludeException != b.Domain.IncludeException || domainRootsKey(a.Domain.Roots) != domainRootsKey(b.Domain.Roots) {
		return false
	}
	if !equalIntSlices(a.IDom, b.IDom) || !equalIntSlices(a.IPDom, b.IPDom) || !equalIntSlices(a.LoopHeaders, b.LoopHeaders) {
		return false
	}
	if len(a.Loops) != len(b.Loops) {
		return false
	}
	for i := range a.Loops {
		if a.Loops[i].Header != b.Loops[i].Header {
			return false
		}
		if !equalIntSlices(a.Loops[i].Nodes, b.Loops[i].Nodes) {
			return false
		}
		if len(a.Loops[i].BackEdges) != len(b.Loops[i].BackEdges) {
			return false
		}
		for j := range a.Loops[i].BackEdges {
			if a.Loops[i].BackEdges[j] != b.Loops[i].BackEdges[j] {
				return false
			}
		}
	}
	return true
}

func formatIDom(idoms []int) string {
	return fmt.Sprintf("%v", idoms)
}
