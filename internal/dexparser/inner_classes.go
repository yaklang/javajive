package dexparser

import "github.com/yaklang/javajive/dex2jar/model"

// ReconcileInnerClasses joins MemberClasses declarations to the child's name
// and flags. It may run again when more files become available.
func ReconcileInnerClasses(files ...*model.File) {
	var classes []*model.Class
	rows := make(map[string]model.InnerClass)
	children := make(map[string][]string)
	enclosing := make(map[string]string)
	for _, file := range files {
		if file == nil {
			continue
		}
		for i := range file.Classes {
			c := &file.Classes[i]
			classes = append(classes, c)
			for _, row := range c.InnerClasses {
				if row.Inner != c.Descriptor && row.Outer == c.Descriptor {
					rows[row.Inner] = row
					enclosing[row.Inner] = c.Descriptor
				}
			}
		}
	}
	for _, c := range classes {
		for _, row := range c.InnerClasses {
			if row.Inner != c.Descriptor {
				continue
			}
			parent := row.Outer
			if parent == "" {
				parent = enclosing[row.Inner]
			}
			if c.Enclosing != nil {
				parent = c.Enclosing.Class
			}
			enclosing[row.Inner] = parent
			if row.Name == "" || c.Enclosing != nil && c.Enclosing.Method != "" {
				row.Outer = ""
			} else {
				row.Outer = parent
				c.Enclosing = nil
			}
			rows[row.Inner] = row
			if parent != "" {
				children[parent] = append(children[parent], row.Inner)
			}
		}
	}
	for _, c := range classes {
		var result []model.InnerClass
		seen := make(map[string]bool)
		add := func(row model.InnerClass) {
			if row.Inner != "" && !seen[row.Inner] {
				seen[row.Inner] = true
				result = append(result, row)
			}
		}
		for _, row := range c.InnerClasses {
			if canonical, ok := rows[row.Inner]; ok {
				row = canonical
			}
			add(row)
		}
		if row, ok := rows[c.Descriptor]; ok && row.Name != "" {
			add(row)
		}
		for _, child := range children[c.Descriptor] {
			add(rows[child])
		}
		// Follow lexical parents even when a local class has a zero outer
		// index. A malformed cyclic chain cannot introduce duplicate rows.
		path := make(map[string]bool)
		for parent := enclosing[c.Descriptor]; parent != "" && !path[parent]; parent = enclosing[parent] {
			path[parent] = true
			add(rows[parent])
		}
		c.InnerClasses = result
	}
}
