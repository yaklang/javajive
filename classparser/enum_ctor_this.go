package javaclassparser

import (
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// Java supplies enum name/ordinal implicitly to a delegated this() constructor.
// Strip only the exact two incoming synthetic locals, keeping descriptor-indexed
// rendering for every payload argument. A matching printed name is insufficient.
func enumThisDelegateSource(statement *statements.ExpressionStatement, synthetic []values.JavaValue, ctx *class_context.ClassContext) (string, bool) {
	if statement == nil || ctx == nil || ctx.FunctionName != "<init>" || len(synthetic) != 2 {
		return "", false
	}
	call, ok := values.UnpackSoltValue(statement.Expression).(*values.FunctionCallExpression)
	if !ok || call == nil || call.FunctionName != "<init>" || !call.IsSpecialInvoke ||
		call.ClassName != ctx.ClassName || len(call.Arguments) < 2 {
		return "", false
	}
	receiver, ok := values.UnpackSoltValue(call.Object).(*values.JavaRef)
	if !ok || receiver == nil || !receiver.IsThis {
		return "", false
	}
	method, err := types.ParseMethodDescriptor(call.Descriptor)
	if err != nil || method.FunctionType() == nil || len(method.FunctionType().ParamTypes) != len(call.Arguments) {
		return "", false
	}
	params := method.FunctionType().ParamTypes
	nameType, _ := types.ClassFQNOf(params[0])
	ordinalType, primitive := params[1].RawType().(*types.JavaPrimer)
	if nameType != "java.lang.String" || !primitive || ordinalType.Name != types.JavaInteger {
		return "", false
	}
	for i := 0; i < 2; i++ {
		arg, argOK := values.UnpackSoltValue(call.Arguments[i]).(*values.JavaRef)
		param, paramOK := values.UnpackSoltValue(synthetic[i]).(*values.JavaRef)
		if !argOK || !paramOK || !values.SameLocal(arg, param) {
			return "", false
		}
	}
	args := call.ArgumentStrings(ctx)
	if len(args) != len(call.Arguments) {
		return "", false
	}
	// Enum constructor Signatures omit the two implicit parameters. Therefore
	// a Signature attribute does not, by itself, mean generic source arguments.
	// Keep the exact original payload declaration when pinning the this overload;
	// otherwise this((Object)null) silently becomes this((String)null).
	sourceParams := params[2:]
	signature := ctx.ConstructorSignatureByDesc(call.Descriptor)
	if ctx.InvocationMetadata != nil {
		owner := strings.ReplaceAll(call.ClassName, ".", "/")
		if declaration, known := ctx.InvocationMetadata(owner); known && declaration.Name == owner {
			matches := 0
			for _, constructor := range declaration.Methods {
				if constructor.Name != "<init>" || constructor.Desc != call.Descriptor {
					continue
				}
				matches++
				if constructor.Signature != "" {
					if signature != "" && signature != constructor.Signature {
						return "", false
					}
					signature = constructor.Signature
				}
			}
			if matches != 1 {
				return "", false
			}
		}
	}
	if signature != "" {
		if len(types.MethodFormalTypeParamNames(signature)) != 0 {
			// Preserve the established raw enum renderer. This is not a new
			// family certificate: nativeEnumConstructorHiddenGraph separately
			// refuses delegation whose target needs method-bound inference.
			return "this(" + strings.Join(args[2:], ",") + ")", true
		}
		physical, _, err := callbinding.Descriptor(call.Descriptor)
		erased, _, known := types.EraseConcreteMethodSignatureWithThrows(signature)
		if err != nil || !known || erased != "("+strings.Join(physical[2:], "")+")V" {
			return "", false
		}
		_, declared, result := types.ParseMethodSignatureFull(signature, ctx)
		if result == nil || result.String(ctx) != "void" || len(declared) != len(sourceParams) {
			return "", false
		}
		sourceParams = declared
	}
	for i, target := range sourceParams {
		if target == nil {
			return "", false
		}
		if _, primitive := params[i+2].RawType().(*types.JavaPrimer); primitive {
			continue
		}
		raw, source := params[i+2].String(ctx), target.String(ctx)
		operand := args[i+2] // Render each original operand once, including source receipts.
		if source != raw {
			// Preserve parameterized targets without an illegal direct cast
			// between invariant arguments; both views have the original erasure.
			operand = "(" + raw + ")(" + operand + ")"
		}
		args[i+2] = "(" + source + ")(" + operand + ")"
	}
	return "this(" + strings.Join(args[2:], ",") + ")", true
}
