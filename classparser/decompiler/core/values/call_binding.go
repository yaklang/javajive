package values

import (
	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/workbudget"
	"strings"
)

func bindingType(t types.JavaType) string {
	if t == nil {
		return ""
	}
	if t.IsArray() {
		return "[" + bindingType(t.ElementType())
	}
	if n := witnessRawClassName(t); n != "" {
		if !strings.ContainsRune(n, '.') {
			return "L" + n + ";"
		}
		var b strings.Builder
		b.Grow(len(n) + 2)
		b.WriteByte('L')
		for i := 0; i < len(n); i++ {
			c := n[i]
			if c == '.' {
				c = '/'
			}
			b.WriteByte(c)
		}
		b.WriteByte(';')
		return b.String()
	}
	var prim string
	if p, ok := t.RawType().(*types.JavaPrimer); ok {
		prim = p.Name
	} else {
		prim = t.String(&dummyTypeCtx)
	}
	switch prim {
	case "byte":
		return "B"
	case "char":
		return "C"
	case "double":
		return "D"
	case "float":
		return "F"
	case "int":
		return "I"
	case "long":
		return "J"
	case "short":
		return "S"
	case "boolean":
		return "Z"
	case "void":
		return "V"
	}
	return ""
}

// planCallBinding runs before text rendering. A widening cast changes javac's
// overload lookup while preserving the receiver object and dynamic dispatch.
func (f *FunctionCallExpression) planCallBinding(ctx *class_context.ClassContext) (*FunctionCallExpression, bool) {
	if ctx == nil || ctx.InvocationMetadata == nil || f.Descriptor == "" || f.FunctionName == "<init>" || f.IsSpecialInvoke || f.Kind == InvokeSpecial || f.Kind == InvokeDynamic {
		return nil, false
	}
	owner := strings.ReplaceAll(f.ClassName, ".", "/")
	if _, ok := ctx.InvocationMetadata(owner); !ok {
		return nil, false
	}
	kind := callbinding.Virtual
	if f.IsStatic || f.Kind == InvokeStatic {
		kind = callbinding.Static
	} else if f.Kind == InvokeInterface {
		kind = callbinding.Interface
	}
	ps, _, err := callbinding.Descriptor(f.Descriptor)
	if err != nil || len(ps) != len(f.Arguments) {
		return nil, false
	}
	args := make([]callbinding.Argument, len(f.Arguments))
	risk := false
	recv := ""
	if f.Object != nil {
		recv = bindingType(f.Object.Type())
		if _, ok := UnpackSoltValue(f.Object).(*JavaClassValue); ok && kind != callbinding.Static {
			recv = "Ljava/lang/Class;"
		}
		if kind != callbinding.Static && recv != "L"+owner+";" {
			risk = true
		}
	}
	for i, a := range f.Arguments {
		if a == nil {
			return nil, false
		}
		at := bindingType(a.Type())
		if _, ok := UnpackSoltValue(a).(*JavaClassValue); ok {
			at = "Ljava/lang/Class;"
		}
		if lit, ok := UnpackSoltValue(a).(*JavaLiteral); ok && (lit.Data == nil || IsNullLiteral(lit)) {
			at = "null"
		}
		poly := false
		if cv, ok := UnpackSoltValue(a).(*CustomValue); ok {
			poly = cv.Flag == "lambda" || cv.IsMethodRef
		}
		if at == "null" || boxedInvocationType(at) != "" && callbinding.Reference(ps[i]) {
			if _, known := f.argumentOverloadView(i, ctx); known {
				// The source view owns this operand's binding and keeps any
				// required null or boxing conversion at the use site.
				at = ps[i]
			}
		}
		args[i] = callbinding.Argument{Type: at, Poly: poly}
		if at != ps[i] && callbinding.Reference(ps[i]) {
			risk = true
		}
	}
	if !risk {
		return nil, false
	}
	// With an exact raw receiver type, a complete Unique family, and arguments
	// already assignable to the erased descriptor, javac has no competing
	// overload to steal the call. In that case a widening cast is unnecessary;
	// requiring the planner to prove a generic/access/bridge rewrite would mark
	// valid raw calls such as List.add(String) unsupported for no source-level
	// benefit. Parameterized receivers and incomplete/competing families still
	// go through the conservative planner below.
	if f.rawReceiverHasUniqueErasedBinding(ctx, owner, ps, args) {
		return nil, false
	}
	if f.staticCallHasUniqueErasedBinding(ctx) {
		assignable := true
		for i, arg := range args {
			if arg.Poly || !callbinding.Assignable(arg.Type, ps[i], ctx.InvocationMetadata) {
				assignable = false
				break
			}
		}
		if assignable {
			return nil, false
		}
	}
	plan := callbinding.Build(callbinding.Witness{Owner: owner, Name: f.FunctionName, Desc: f.Descriptor, Kind: kind, PC: f.OriginPC}, recv, args, ctx.InvocationMetadata)
	if !plan.Supported {
		if metadata, proved := f.originalReferenceBindingMetadata(ctx, recv, args, ps); proved {
			plan = callbinding.Build(callbinding.Witness{Owner: owner, Name: f.FunctionName, Desc: f.Descriptor, Kind: kind, PC: f.OriginPC}, recv, args, metadata)
		}
	}
	if !plan.Supported {
		// Existing generic target-typing paths own these calls. They must not be
		// replaced with erased Object casts by this bounded non-generic planner.
		if strings.Contains(plan.Reason, "generic/access/varargs/bridge") {
			return nil, false
		}
		ctx.OverloadFamilyUnproven = true
		if ctx.OnOverloadUnknown != nil {
			ctx.OnOverloadUnknown(f.ClassName, f.FunctionName, f.Descriptor)
		}
		return nil, false
	}
	out := f.Clone()
	if kind != callbinding.Static && recv != plan.ReceiverType {
		t, _ := types.ParseDescriptor(plan.ReceiverType)
		out.Object = &CastExpression{Value: f.Object, TargetType: t, OriginPC: f.OriginPC, Binding: true}
	}
	for i, desc := range plan.ArgumentTypes {
		if args[i].Type == desc {
			continue
		}

		// The scoped policy owns null descriptor pins in both planning and
		// rendering. A planner-created Binding cast must not bypass the
		// request snapshot's explicit opt-out in witnessDescriptorArgCast.

		t, e := types.ParseDescriptor(desc)
		if e != nil {
			return nil, false
		}
		out.Arguments[i] = &CastExpression{Value: f.Arguments[i], TargetType: t, OriginPC: f.OriginPC, Binding: true}
	}
	out.bindingPlanned = true
	return out, true
}

// An implicit widening conversion need not name the formal parameter type.
// This matters when a public static API accepts a package-private ancestor of
// a public argument. Prove the complete fixed-arity source selection first:
// Unique compares parameters, so also require the full descriptor to exclude
// static hiding with a covariant return and different JVM target.
func (f *FunctionCallExpression) staticCallHasUniqueErasedBinding(ctx *class_context.ClassContext) bool {
	if f == nil || ctx == nil || ctx.InvocationMetadata == nil || !f.IsStatic || f.Kind != InvokeStatic ||
		f.IsSpecialInvoke || f.FunctionName == "<init>" {
		return false
	}
	owner := strings.ReplaceAll(f.ClassName, ".", "/")
	meta, known := ctx.InvocationMetadata(owner)
	if !known || meta.Name != owner || !meta.Public {
		return false
	}
	family, err := callbinding.FamilyOf(callbinding.Witness{Owner: owner, Name: f.FunctionName, Desc: f.Descriptor, Kind: callbinding.Static}, ctx.InvocationMetadata)
	if err != nil || !family.Complete || family.Proof != callbinding.Unique || family.Target == nil {
		return false
	}
	for _, method := range family.Methods {
		if method.Desc != f.Descriptor || !method.Public || !method.Static || method.Varargs || method.Bridge || !staticBindingParametersConcrete(method, ctx) {
			return false
		}
	}
	return true
}

// A Signature attribute can describe only a parameterized return type. That
// does not introduce a method binder or change applicability of its concrete
// parameters. Preserve complete family selection while avoiding a descriptor
// pin on null: naming a reference type would introduce a new CHECKCAST and
// therefore a class-resolution effect absent from the original instruction.
func staticBindingParametersConcrete(method callbinding.Method, ctx *class_context.ClassContext) bool {
	if !method.Generic {
		return method.Signature == ""
	}
	sig := method.Signature
	if len(sig) == 0 || len(sig) > 8192 || ctx.Work != nil && (ctx.Work.Charge(workbudget.CounterGraphScans, int64(len(sig))*130+1) != nil || ctx.Work.CheckAlloc(int64(len(sig))*256+128) != nil) {
		return false
	}
	erasure, _, valid := types.EraseConcreteMethodSignatureWithThrows(sig)
	if !valid || erasure != method.Desc {
		return false
	}
	end := strings.IndexByte(method.Desc, ')')
	// Exact parameter syntax excludes parameterization and type variables,
	// including inside arrays; the strict erasure parser checks the remainder.
	return end >= 1 && strings.HasPrefix(sig, method.Desc[:end+1])
}

func (f *FunctionCallExpression) rawReceiverHasUniqueErasedBinding(ctx *class_context.ClassContext, owner string, params []string, args []callbinding.Argument) bool {
	if f == nil || ctx == nil || ctx.InvocationMetadata == nil || f.Object == nil ||
		f.IsStatic || f.Kind == InvokeStatic || f.IsSpecialInvoke || f.Kind == InvokeSpecial ||
		len(params) != len(args) {
		return false
	}
	receiverType := f.Object.Type()
	if receiverType == nil {
		return false
	}
	receiver, ok := receiverType.RawType().(*types.JavaClass)
	if !ok {
		return false
	}
	receiverOwner := strings.ReplaceAll(receiver.Name, ".", "/")
	// A unique overload family does not prove an interchangeable declaration.
	// A concrete override may omit the symbolic owner's checked exceptions or
	// narrow its return type. Retain the original owner through the ordinary
	// widening-view planner instead of inferring equivalence from arity alone.
	if receiverOwner != owner {
		return false
	}
	metadata, ok := ctx.InvocationMetadata(receiverOwner)
	if !ok || !metadata.Public || !callbinding.Assignable("L"+receiverOwner+";", "L"+owner+";", ctx.InvocationMetadata) {
		return false
	}
	kind := callbinding.Virtual
	if metadata.IsInterface {
		kind = callbinding.Interface
	}
	family, err := callbinding.FamilyOf(callbinding.Witness{
		Owner: receiverOwner, Name: f.FunctionName, Desc: f.Descriptor, Kind: kind,
	}, ctx.InvocationMetadata)
	if err != nil || !family.Complete || family.Proof != callbinding.Unique {
		return false
	}
	for i, arg := range args {
		if !callbinding.Assignable(arg.Type, params[i], ctx.InvocationMetadata) {
			return false
		}
	}
	return true
}
