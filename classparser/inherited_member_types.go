package javaclassparser

// computeInheritedMemberTypes returns the simple names of the member types a
// class inherits from its archive-resident supertypes (JLS 8.5): accessible
// nested classes and interfaces declared by any superclass or superinterface.
// Such a name is in scope in the whole class body and shadows an import or a
// same-package type of the same simple name (JLS 6.4.1), so a reference to the
// shadowed type has to stay qualified. The result is derived only from the
// InnerClasses attributes of resolvable supertypes; an unresolvable supertype
// contributes nothing, which keeps the previous spelling.
func (c *ClassObjectDumper) computeInheritedMemberTypes() map[string]string {
	if c == nil || c.obj == nil || c.foldSiblingResolver == nil {
		return nil
	}
	self := c.obj.GetClassName()
	pkg := nestPackage(self)
	seen := map[string]bool{self: true}
	queue := append([]string{c.obj.GetSupperClassName()}, c.obj.GetInterfacesName()...)
	var result map[string]string
	for steps := 0; len(queue) > 0 && steps < 128; steps++ {
		name := queue[0]
		queue = queue[1:]
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		data, ok := c.foldSiblingResolver(name)
		if !ok || len(data) == 0 {
			continue
		}
		super, err := c.parseResolvedNamed(name, data)
		if err != nil || super == nil || super.GetClassName() != name {
			continue
		}
		className := func(index uint16) string {
			constant, err := super.getConstantInfo(index)
			if err != nil {
				return ""
			}
			class, ok := constant.(*ConstantClassInfo)
			if !ok || class == nil {
				return ""
			}
			text, err := super.getUtf8(class.NameIndex)
			if err != nil {
				return ""
			}
			return text
		}
		for _, attribute := range super.Attributes {
			table, ok := attribute.(*InnerClassesAttribute)
			if !ok || table == nil {
				continue
			}
			for _, row := range table.Classes {
				if row == nil || row.OuterClassInfoIndex == 0 || className(row.OuterClassInfoIndex) != name {
					continue
				}
				flags := row.InnerClassAccessFlags
				if flags&0x0002 != 0 || flags&0x0005 == 0 && nestPackage(name) != pkg {
					continue // private, or package-private across packages: not inherited
				}
				simple, err := super.getUtf8(row.InnerNameIndex)
				binary := className(row.InnerClassInfoIndex)
				if err != nil || simple == "" || binary == "" {
					continue
				}
				if result == nil {
					result = map[string]string{}
				}
				if _, exists := result[simple]; !exists {
					result[simple] = binary
				}
			}
		}
		queue = append(queue, super.GetSupperClassName())
		queue = append(queue, super.GetInterfacesName()...)
	}
	return result
}
