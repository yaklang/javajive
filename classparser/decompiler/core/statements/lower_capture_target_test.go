package statements

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

func TestLowerBoundedAssignmentTarget(t *testing.T) {
	ctx := &class_context.ClassContext{
		TypeParams: []string{"K"}, CurrentMethodSig: "<K:Ljava/lang/Object;>()V",
	}
	ref := func(name, signature string) *values.JavaRef {
		value := values.NewJavaRef(utils.NewRootVariableId(), nil, types.ParseSignature(signature))
		value.Id.SetName(name)
		return value
	}
	object := ref("source", "Ljava/lang/Object;")
	key := ref("key", "TK;")
	container := types.ParseSignature("Ljava/util/function/Consumer<-TK;>;")
	capture, _ := types.AsParameterizedType(container)
	if cast, bridge := genericTargetCast(ctx, capture.TypeArgs[0], object); cast != "K" || bridge != "" {
		t.Fatalf("lower capture conversion: (%s) (%s)", cast, bridge)
	}
	for _, item := range []values.JavaValue{key, values.NewOriginalNullLiteral(1)} {
		if cast, _ := genericTargetCast(ctx, capture.TypeArgs[0], item); cast != "" {
			t.Fatalf("already assignable input gained a cast: %s", cast)
		}
	}
	raw := ref("consumer", "Ljava/util/function/Consumer;")
	if cast, _ := genericTargetCast(ctx, container, raw); cast != "" {
		t.Fatalf("raw assignment already permits unchecked conversion: %s", cast)
	}
	cast, bridge := genericTargetCast(ctx, container, object)
	if cast != "Consumer<? super K>" || bridge != "" {
		t.Fatalf("parameterized assignment conversion: (%s) (%s)", cast, bridge)
	}
	target := ref("target", "Ljava/util/function/Consumer<-TK;>;")
	assignment := (&AssignStatement{LeftValue: target, JavaValue: object, IsFirst: true}).String(ctx)
	if assignment != "Consumer<? super K> target = (Consumer<? super K>) (source)" {
		t.Fatalf("declaration: %s", assignment)
	}
	update := (&AssignStatement{LeftValue: target, JavaValue: object}).String(ctx)
	if update != "target = (Consumer<? super K>) (source)" {
		t.Fatalf("reassignment: %s", update)
	}
	if javac, err := exec.LookPath("javac"); err == nil {
		source := fmt.Sprintf(`import java.util.function.Consumer;
public class Fixture {
  static <K> void store(Object source, java.util.function.Consumer<? super K> consumer) {
    %s;
    %s;
    K key = (K) source;
    target.accept(key);
  }
}`, assignment, update)
		dir := t.TempDir()
		file := filepath.Join(dir, "Fixture.java")
		if err := os.WriteFile(file, []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(javac, "-source", "8", "-target", "8", "-d", dir, file)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("javac: %v\n%s\n%s", err, out, source)
		}
	}
}
