package statements

import (
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func ternaryCastTestRef(name, typeName string) *values.JavaRef {
	id := utils.NewRootVariableId()
	id.SetName(name)
	return values.NewJavaRef(id, nil, types.NewJavaClass(typeName))
}

func TestTernaryArmCastOnlyPinsTheIncompatibleArm(t *testing.T) {
	ctx := &class_context.ClassContext{}
	condition := values.NewJavaLiteral(true, types.NewJavaPrimer(types.JavaBoolean))
	listTarget := ternaryCastTestRef("target", "java.util.List")
	listArm := ternaryCastTestRef("listValue", "java.util.List")
	mapArm := ternaryCastTestRef("mapValue", "java.util.Map")
	assignment := NewAssignStatement(listTarget, values.NewTernaryExpression(condition, listArm, mapArm), false)

	got := assignment.String(ctx)
	if !strings.Contains(got, "listValue") || !strings.Contains(got, "(List)(mapValue)") {
		t.Fatalf("fix must cast only the sibling Map arm to the List target: %q", got)
	}
	if strings.Contains(got, "(List)(listValue)") {
		t.Fatalf("compatible List arm must remain uncast: %q", got)
	}

	// Casting both arms would conceal a real type conflict rather than repair
	// the one-sided JVM merge this rule is designed for.

}
