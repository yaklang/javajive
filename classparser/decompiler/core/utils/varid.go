package utils

import (
	"strconv"

	"github.com/samber/lo"
	"github.com/yaklang/javajive/internal/log"
)

type VariableId struct {
	Name     string
	parent   *VariableId
	children []*VariableId
}

func NewRootVariableId() *VariableId {
	return &VariableId{}
}

//	func (v *VariableId) Uid() string {
//		return fmt.Sprintf("var%d", v.Uid())
//	}
func (v *VariableId) Id() int {
	cur := v
	slow := v
	depth := 0
	for cur.parent != nil {
		cur = cur.parent
		depth++
		if depth&1 == 0 {
			slow = slow.parent
		}
		if cur == slow {
			return v.idWithCycle()
		}
	}
	return depth - 1
}

func (v *VariableId) idWithCycle() int {
	seen := make(map[*VariableId]struct{})
	depth := 0
	for cur := v; cur != nil; cur = cur.parent {
		if _, ok := seen[cur]; ok {
			log.Errorf("cycle detected in variable id")
			return depth - 1
		}
		seen[cur] = struct{}{}
		if cur.parent == nil {
			return depth - 1
		}
		depth++
	}
	return depth - 1
}

func (v *VariableId) SetName(name string) {
	v.Name = name
}
func (v *VariableId) String() string {
	if v.Name != "" {
		return v.Name
	}
	return "var" + strconv.Itoa(v.Id())
}

func (v *VariableId) Delete() {
	for _, child := range v.children {
		child.parent = nil
	}
	if v.parent != nil {
		v.parent.children = lo.Filter(v.parent.children, func(item *VariableId, index int) bool {
			return item != v
		})
		for _, child := range v.children {
			child.parent = v.parent
		}
	}
}
func (v *VariableId) Horizontal() *VariableId {
	newV := v.parent.Next()
	return newV
}
func (v *VariableId) Next() *VariableId {
	newV := &VariableId{
		parent: v,
	}
	v.children = append(v.children, newV)
	return newV
}
