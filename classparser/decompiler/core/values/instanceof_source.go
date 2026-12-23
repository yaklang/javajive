package values

import (
	"fmt"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/workbudget"
)

type originalInstanceOfSource struct {
	operand    JavaValue
	target     types.JavaType
	descriptor string
	pc         int
}

// Retain the decoded type test as an operation, not an opaque callback whose
// Flag happens to say instanceof. The canonical target and renderer are private;
// later formatting/capture annotations cannot change the operation being proved.
func NewOriginalInstanceOf(operand JavaValue, target types.JavaType, pc int) *CustomValue {
	descriptor := ReferenceTypeDescriptor(target, nil)
	if isNilJavaValue(operand) || descriptor == "" || len(descriptor) > 65535 || pc < 0 || pc > 65535 {
		return nil
	}
	name := strings.TrimLeft(descriptor, "[")
	if strings.HasPrefix(name, "L") {
		for _, segment := range strings.Split(strings.TrimSuffix(name[1:], ";"), "/") {
			if !class_context.PreservesJava8Identifier(segment) {
				return nil
			}
		}
	}
	canonical, err := types.ParseDescriptor(descriptor)
	if err != nil || canonical == nil || ReferenceTypeDescriptor(canonical, nil) != descriptor {
		return nil
	}
	role := &originalInstanceOfSource{operand: operand, target: canonical, descriptor: descriptor, pc: pc}
	v := NewStreamingCustomValue(role.write, func() types.JavaType { return types.NewJavaPrimer(types.JavaBoolean) })
	v.sourceInstanceOf = role
	v.Flag, v.CapturesKnown, v.Captures = "instanceof", true, []JavaValue{operand}
	v.OriginPC, v.HasOriginPC = pc, true
	return v
}

func (v *CustomValue) OriginalInstanceOfSource() (operand JavaValue, descriptor string, pc int, known bool) {
	if v == nil || v.sourceInstanceOf == nil {
		return nil, "", 0, false
	}
	role := v.sourceInstanceOf
	return role.operand, role.descriptor, role.pc, true
}

func (role *originalInstanceOfSource) write(ctx *class_context.ClassContext, out *workbudget.Writer) error {
	if role == nil || out == nil || isNilJavaValue(role.operand) || role.target == nil {
		return fmt.Errorf("incomplete original instanceof source")
	}
	if ctx == nil {
		ctx = &class_context.ClassContext{}
	}
	operandStr := AssignmentOperand(role.operand, ctx)
	if ctx.RetainUnprovedSource && instanceofNeedsObjectBridge(role.operand, role.target, ctx) {
		operandStr = "((java.lang.Object)(" + operandStr + "))"
	}
	if err := out.WriteString(operandStr); err != nil {
		return err
	}
	if err := out.WriteString(" instanceof "); err != nil {
		return err
	}
	return out.WriteString(role.target.String(ctx))
}

// instanceofNeedsObjectBridge enforces JLS 15.20.2 in RetainUnprovedSource mode:
// when the operand's static type and the instanceof target are provably
// inconvertible under JLS 5.5 (either two unrelated non-interface classes, or an
// array type against a non-array type other than Object/Cloneable/Serializable),
// javac rejects `operand instanceof Target` even though JVM `instanceof` accepts
// any reference. Widening through `((java.lang.Object)(operand))` preserves
// exact JVM runtime semantics.
func instanceofNeedsObjectBridge(operand JavaValue, target types.JavaType, ctx *class_context.ClassContext) bool {
	if ctx == nil || !ctx.RetainUnprovedSource || operand == nil || target == nil {
		return false
	}
	opType := operand.Type()
	if opType == nil {
		return false
	}
	isArraySupertype := func(name string) bool {
		return name == "java.lang.Object" || name == "java.lang.Cloneable" || name == "java.io.Serializable"
	}
	if target.IsArray() != opType.IsArray() {
		nonArray := opType
		if opType.IsArray() {
			nonArray = target
		}
		raw, ok := types.RawClassFQN(nonArray)
		if !ok || raw == "" || isArraySupertype(raw) || ctx.IsTypeParam(raw) {
			return false
		}
		return true
	}
	if target.IsArray() || opType.IsArray() || ctx.InvocationMetadata == nil {
		return false
	}
	opRaw, ok1 := types.RawClassFQN(opType)
	tgtRaw, ok2 := types.RawClassFQN(target)
	if !ok1 || !ok2 || opRaw == "" || tgtRaw == "" || opRaw == "java.lang.Object" || tgtRaw == "java.lang.Object" || sameErasureClassName(opRaw, tgtRaw) {
		return false
	}
	opInt := strings.ReplaceAll(opRaw, ".", "/")
	tgtInt := strings.ReplaceAll(tgtRaw, ".", "/")
	opMeta, opKnown := ctx.InvocationMetadata(opInt)
	tgtMeta, tgtKnown := ctx.InvocationMetadata(tgtInt)
	if !opKnown || !tgtKnown || opMeta.IsInterface || tgtMeta.IsInterface || !opMeta.ParentsComplete || !tgtMeta.ParentsComplete {
		return false
	}
	opDesc := "L" + opInt + ";"
	tgtDesc := "L" + tgtInt + ";"
	return !callbinding.Assignable(opDesc, tgtDesc, ctx.InvocationMetadata) && !callbinding.Assignable(tgtDesc, opDesc, ctx.InvocationMetadata)
}
