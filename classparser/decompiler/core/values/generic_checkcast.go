package values

import (
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

// parameterizedCheckCast recovers a source view of the original JVM checkcast.
// A descriptor such as ()Ljava/lang/Object; can erase a receiver formal whose
// substituted type is Cell<V>. Preserve the checkcast's original class operand.
func (c *CastExpression) parameterizedCheckCast(ctx *class_context.ClassContext, query *receiverTypeQuery) types.JavaType {
	if c == nil || ctx == nil || ctx.InvocationMetadata == nil || !query.step() || c.Binding || !c.OriginalCheckCast || c.originalCheckCastDescriptor == "" || c.TargetType == nil || c.TargetType.IsArray() {
		return nil
	}
	if _, raw := c.TargetType.RawType().(*types.JavaClass); !raw {
		return nil
	}
	call, ok := UnpackSoltValue(c.Value).(*FunctionCallExpression)
	if !ok || call == nil || !call.HasOriginPC || call.IsStatic || (call.Kind != InvokeVirtual && call.Kind != InvokeInterface) || len(call.Arguments) != 0 {
		return nil
	}
	params, erasedResult, err := callbinding.Descriptor(call.Descriptor)
	if err != nil || len(params) != 0 || !callbinding.Reference(erasedResult) || erasedResult == c.originalCheckCastDescriptor {
		return nil
	}
	_, owner, signature := erasedInvocationDeclaration(ctx, strings.ReplaceAll(call.ClassName, ".", "/"), call.FunctionName, call.Descriptor)
	if signature == "" || len(types.MethodFormalTypeParamNames(signature)) != 0 || !methodSignatureAgrees(ctx, owner, signature, call.Descriptor) {
		return nil
	}
	_, _, declaredResult := types.ParseMethodSignatureFull(signature, ctx)
	proof := call
	if ref, local := UnpackSoltValue(call.Object).(*JavaRef); local && ref != nil && !ref.IsThis && ctx.SourceLocalGenericReceiver != nil && javaTypeMentionsNames(declaredResult, types.ClassFormalTypeParamNames(owner)) {
		if producer, known := ctx.SourceLocalGenericReceiver(ref); known {
			if initializer, ok := producer.(*FunctionCallExpression); ok {
				scope := *ctx
				scope.SourceLocalGenericReceiver = nil
				if recv := initializer.SourceInvocationResultType(&scope); isParameterizedReference(recv) {
					proof = call.Clone()
					proof.Object = NewJavaRef(utils.NewRootVariableId(), nil, recv)
				}
			}
		}
	}
	_, result, formals, declaration := proof.genericMethodSignatureQuery(ctx, query)
	remaining := 512
	if !isParameterizedReference(result) || len(formals) != 0 || declaration.signature != signature || !boundedArgumentType(ctx, result, 0, &remaining, false) || !sourceDenotableJavaType(result, ctx) || !sameSourceDescriptor(ctx, result, c.originalCheckCastDescriptor) {
		return nil
	}
	return result
}

func isParameterizedReference(t types.JavaType) bool {
	p, ok := types.AsParameterizedType(t)
	return ok && !t.IsArray() && len(p.TypeArgs) != 0
}
