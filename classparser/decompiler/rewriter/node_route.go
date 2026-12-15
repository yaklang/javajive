package rewriter

import (
	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/internal/utils"
)

type NodeRoute struct {
	ConditionNode *core.Node
	SwitchNode    *core.Node
	TryNode       *core.Node
	Parent        []*NodeRoute
	NodeMap       *utils.Set[*core.Node]
	Children      []*NodeRoute
}

func (s *NodeRoute) AddParent(nodeMap *NodeRoute) {
	s.Parent = append(s.Parent, nodeMap)
}
func (s *NodeRoute) Add(node *core.Node) {
	s.NodeMap.Add(node)
}

// nodeRouteVisited tracks visited *NodeRoute pointers on the stack for the
// common small graphs (<=16 distinct routes) and promotes lazily to a heap map
// above 16, avoiding per-call map allocations while preserving cycle safety.
type nodeRouteVisited struct {
	small [16]*NodeRoute
	n     int
	large map[*NodeRoute]struct{}
}

func (v *nodeRouteVisited) mark(r *NodeRoute) bool {
	if v.large != nil {
		if _, seen := v.large[r]; seen {
			return false
		}
		v.large[r] = struct{}{}
		return true
	}
	for i := 0; i < v.n; i++ {
		if v.small[i] == r {
			return false
		}
	}
	if v.n < len(v.small) {
		v.small[v.n] = r
		v.n++
		return true
	}
	v.large = make(map[*NodeRoute]struct{}, 32)
	for i := 0; i < v.n; i++ {
		v.large[v.small[i]] = struct{}{}
	}
	v.large[r] = struct{}{}
	return true
}

func (s *NodeRoute) getMapList() []*NodeRoute {
	var list []*NodeRoute
	var buf [16]*NodeRoute
	var visited nodeRouteVisited
	stack := append(buf[:0], s)
	for len(stack) > 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if current == nil || !visited.mark(current) {
			continue
		}
		list = append(list, current)
		stack = append(stack, current.Parent...)
	}
	return list
}
func (s *NodeRoute) GetFirstSameParentCondition(m *NodeRoute) *core.Node {
	list := s.getMapList()
	parentMap := map[*core.Node]bool{}
	for _, n := range m.getMapList() {
		parentMap[n.ConditionNode] = true
	}
	for i := 0; i < len(list); i++ {
		if _, ok := parentMap[list[i].ConditionNode]; ok {
			if list[i].ConditionNode == nil {
				continue
			}
			return list[i].ConditionNode
		}
	}
	return nil
}
func (s *NodeRoute) HasPre(node *core.Node) (*utils.Set[*core.Node], bool) {
	var buf [16]*NodeRoute
	var visited nodeRouteVisited
	stack := append(buf[:0], s)
	var allRoutes []*NodeRoute
	for len(stack) > 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if current == nil || !visited.mark(current) {
			continue
		}
		if current.NodeMap.Has(node) {
			continue
		}
		allRoutes = append(allRoutes, current)
		stack = append(stack, current.Parent...)
	}
	res := utils.NewSet[*core.Node]()
	for _, route := range allRoutes {
		res = res.Or(route.NodeMap)
	}
	return res, false
}
func (s *NodeRoute) ChildrenHas(node *core.Node) bool {
	if s == nil {
		return false
	}
	if s.NodeMap == nil {
		return false
	}
	if s.NodeMap.Has(node) {
		return true
	}
	if len(s.Children) == 0 {
		return false
	}
	var buf [16]*NodeRoute
	var visited nodeRouteVisited
	visited.mark(s)
	stack := append(buf[:0], s.Children...)
	for len(stack) > 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if current == nil || !visited.mark(current) {
			continue
		}
		if current.NodeMap == nil {
			continue
		}
		if current.NodeMap.Has(node) {
			return true
		}
		stack = append(stack, current.Children...)
	}
	return false
}
func (s *NodeRoute) Has(node *core.Node) (*NodeRoute, bool) {
	if s == nil {
		return nil, false
	}
	if s.NodeMap.Has(node) {
		return s, true
	}
	if len(s.Parent) == 0 {
		return nil, false
	}
	var buf [16]*NodeRoute
	var visited nodeRouteVisited
	visited.mark(s)
	stack := append(buf[:0], s.Parent...)
	for len(stack) > 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if current == nil || !visited.mark(current) {
			continue
		}
		if current.NodeMap.Has(node) {
			return current, true
		}
		stack = append(stack, current.Parent...)
	}
	return nil, false
}
func NewRootNodeRoute() *NodeRoute {
	return &NodeRoute{
		NodeMap: utils.NewSet[*core.Node](),
	}
}
func (s *NodeRoute) NewChild(conditionNode *core.Node) *NodeRoute {
	m := NewRootNodeRoute()
	m.Parent = []*NodeRoute{s}
	s.Children = append(s.Children, m)
	m.ConditionNode = conditionNode
	return m
}
func CheckIsPreNode(infoGetter func(node *core.Node) *NodeExtInfo, node, pre *core.Node) bool {
	return _CheckIsPreNode(utils.NewSet[*core.Node](), infoGetter, node, pre)
}
func _CheckIsPreNode(checked *utils.Set[*core.Node], infoGetter func(node *core.Node) *NodeExtInfo, node, pre *core.Node) bool {
	if node == nil || pre == nil {
		return false
	}
	if checked.Has(node) {
		return false
	}
	checked.Add(node)
	if pre == node {
		return true
	}
	info := infoGetter(node)
	if info == nil {
		return false
	}
	for _, nodeMap := range info.AllPreNodeRoute {
		if nodeMap == nil {
			continue
		}
		if _, ok := nodeMap.Has(pre); ok {
			return true
		}
	}
	for _, nodeMap := range info.AllPreNodeRoute {
		if nodeMap == nil {
			continue
		}
		if _CheckIsPreNode(checked, infoGetter, nodeMap.ConditionNode, pre) {
			return true
		}
	}
	return false
}
