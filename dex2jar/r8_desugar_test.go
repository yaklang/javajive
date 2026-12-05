package dex2jar

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	javaclassparser "github.com/yaklang/javajive/classparser"
	"github.com/yaklang/javajive/dex2jar/model"
)

func TestDesugarGenericSignatures(t *testing.T) {
	const (
		lambda       = "Ldesugar/Lambda;"
		existing     = "Ldesugar/Existing;"
		custom       = "Ldesugar/Custom;"
		identity     = "Ldesugar/Identity;"
		factory      = "Ldesugar/Factory;"
		target       = "Ldesugar/Targets;"
		processor    = "Ldesugar/Processor;"
		inherited    = "Ldesugar/SpecializedProcessor;"
		keeper       = "Ldesugar/Keeper;"
		companion    = "Ldesugar/Keeper$-CC;"
		function     = "Ljava/util/function/Function;"
		serializable = "Ljava/io/Serializable;"
		list         = "Ljava/util/List;"
		number       = "Ljava/lang/Number;"
		str          = "Ljava/lang/String;"
		integer      = "Ljava/lang/Integer;"
		builder      = "Ljava/lang/StringBuilder;"
	)
	first := &model.File{Entry: "classes.dex", Types: []model.Type{{Descriptor: str}, {Descriptor: builder}}}
	second := &model.File{Entry: "classes2.dex"}
	method := func(file *model.File, owner, name, result string, params []string, flags uint32, code *model.Code) model.EncodedMethod {
		protoIdx := uint16(len(file.Protos))
		file.Protos = append(file.Protos, model.Proto{ReturnType: result, Parameters: params, ParameterTypes: make([]uint32, len(params))})
		id := model.MethodID{Class: owner, Name: name, ProtoIndex: protoIdx}
		index := uint32(len(file.Methods))
		file.Methods = append(file.Methods, id)
		return model.EncodedMethod{MethodIndex: index, AccessFlags: flags, Method: id, Code: code}
	}
	annotation := func(file *model.File, pieces ...string) model.Annotation {
		var values []model.EncodedValue
		for _, piece := range pieces {
			values = append(values, model.EncodedValue{Type: model.ValueString, Unsigned: uint64(len(file.Strings))})
			file.Strings = append(file.Strings, piece)
		}
		return systemAnnotation("Signature", element("value", array(values...)))
	}
	retNull := &model.Code{InsSize: 1, RegistersSize: 1, Instructions: []uint16{0x0012, 0x0011}}
	convert := method(second, target, "convert", list, []string{str}, r8DexPublic|r8DexStatic, retNull)
	unwrap := method(second, target, "unwrap", integer, []string{list}, r8DexPublic|r8DexStatic, retNull)
	identityTarget := method(second, target, "identity", r8ObjectDescriptor, []string{r8ObjectDescriptor}, r8DexPublic|r8DexStatic,
		&model.Code{InsSize: 1, RegistersSize: 1, Instructions: []uint16{0x0011}})
	convertRef := method(first, target, "convert", list, []string{str}, 0, nil)
	unwrapRef := method(first, target, "unwrap", integer, []string{list}, 0, nil)
	identityRef := method(first, target, "identity", r8ObjectDescriptor, []string{r8ObjectDescriptor}, 0, nil)
	construct := method(first, builder, "<init>", "V", nil, 0, nil)
	applyCode := &model.Code{InsSize: 2, RegistersSize: 3, OutsSize: 1, Instructions: []uint16{
		0x2007, 0x001f, 0, // alias v2 into v0, then cast the alias
		0x0177, uint16(convertRef.MethodIndex), 0, // invoke-static/range {v0}
		0x000c, 0x0011,
	}}
	apply := method(first, lambda, "apply", r8ObjectDescriptor, []string{r8ObjectDescriptor}, r8DexPublic, applyCode)
	preserved := method(first, existing, "apply", r8ObjectDescriptor, []string{r8ObjectDescriptor}, r8DexPublic, applyCode)
	process := method(first, custom, "process", r8ObjectDescriptor, []string{list}, r8DexPublic,
		&model.Code{InsSize: 2, RegistersSize: 2, OutsSize: 1, Instructions: []uint16{0x1071, uint16(unwrapRef.MethodIndex), 1, 0x000c, 0x0011}})
	applyIdentity := method(first, identity, "apply", r8ObjectDescriptor, []string{r8ObjectDescriptor}, r8DexPublic,
		&model.Code{InsSize: 2, RegistersSize: 2, OutsSize: 1, Instructions: []uint16{
			0x011f, 0, 0x1071, uint16(identityRef.MethodIndex), 1, 0x000c, 0x0011,
		}})
	get := method(first, factory, "get", r8ObjectDescriptor, nil, r8DexPublic,
		&model.Code{InsSize: 1, RegistersSize: 2, OutsSize: 1, Instructions: []uint16{
			0x0022, 1, 0x1070, uint16(construct.MethodIndex), 0, 0x0011,
		}})
	abstractProcess := method(second, processor, "process", r8ObjectDescriptor, []string{list}, r8DexPublic|r8DexAbstract, nil)
	echo := method(second, keeper, "echo", number, []string{number}, r8DexPublic|r8DexAbstract, nil)
	shadow := method(second, keeper, "shadow", r8ObjectDescriptor, []string{r8ObjectDescriptor}, r8DexPublic|r8DexAbstract, nil)
	defaultEcho := method(first, companion, "$default$echo", number, []string{keeper, number}, r8DexPublic|r8DexStatic,
		&model.Code{InsSize: 2, RegistersSize: 2, Instructions: []uint16{0x0111}})
	defaultShadow := method(first, companion, "$default$shadow", r8ObjectDescriptor, []string{keeper, r8ObjectDescriptor}, r8DexPublic|r8DexStatic,
		&model.Code{InsSize: 2, RegistersSize: 2, Instructions: []uint16{0x0111}})
	var synthetic = r8DexPublic | r8DexFinal | r8DexSynthetic
	var iface = r8DexPublic | r8DexInterface | r8DexAbstract
	first.Classes = []model.Class{
		{Descriptor: lambda, Superclass: r8ObjectDescriptor, AccessFlags: synthetic,
			Interfaces: []string{function, serializable}, VirtualMethods: []model.EncodedMethod{apply}},
		{Descriptor: existing, Superclass: r8ObjectDescriptor, AccessFlags: synthetic,
			Interfaces: []string{function}, VirtualMethods: []model.EncodedMethod{preserved},
			Annotations: []model.Annotation{annotation(first, r8ObjectDescriptor, function)}},
		{Descriptor: custom, Superclass: r8ObjectDescriptor, AccessFlags: synthetic,
			Interfaces: []string{inherited}, VirtualMethods: []model.EncodedMethod{process}},
		{Descriptor: companion, Superclass: r8ObjectDescriptor, AccessFlags: synthetic,
			DirectMethods: []model.EncodedMethod{defaultEcho, defaultShadow}},
		{Descriptor: identity, Superclass: r8ObjectDescriptor, AccessFlags: synthetic,
			Interfaces: []string{"Ljava/util/function/UnaryOperator;"}, VirtualMethods: []model.EncodedMethod{applyIdentity}},
		{Descriptor: factory, Superclass: r8ObjectDescriptor, AccessFlags: synthetic,
			Interfaces: []string{"Ljava/util/function/Supplier;"}, VirtualMethods: []model.EncodedMethod{get}},
	}
	second.Classes = []model.Class{
		{Descriptor: target, Superclass: r8ObjectDescriptor, AccessFlags: r8DexPublic, DirectMethods: []model.EncodedMethod{convert, unwrap, identityTarget},
			MethodAnnotations: []model.MethodAnnotation{
				{MethodIndex: convert.MethodIndex, Annotations: []model.Annotation{annotation(second, "("+str+")", "Ljava/util/List<"+integer+">;")}},
				{MethodIndex: unwrap.MethodIndex, Annotations: []model.Annotation{annotation(second, "(Ljava/util/List<"+integer+">;)"+integer)}},
				{MethodIndex: identityTarget.MethodIndex, Annotations: []model.Annotation{annotation(second, "<U:Ljava/lang/Object;>(TU;)TU;")}},
			}},
		{Descriptor: processor, Superclass: r8ObjectDescriptor, AccessFlags: iface, VirtualMethods: []model.EncodedMethod{abstractProcess},
			Annotations: []model.Annotation{annotation(second, "<X:"+r8ObjectDescriptor+">", r8ObjectDescriptor)},
			MethodAnnotations: []model.MethodAnnotation{
				{MethodIndex: abstractProcess.MethodIndex, Annotations: []model.Annotation{annotation(second, "(Ljava/util/List<TX;>;)TX;")}},
			}},
		{Descriptor: inherited, Superclass: r8ObjectDescriptor, AccessFlags: iface, Interfaces: []string{processor},
			Annotations: []model.Annotation{annotation(second, "<Y:"+r8ObjectDescriptor+">"+r8ObjectDescriptor+"Ldesugar/Processor<TY;>;")}},
		{Descriptor: keeper, Superclass: r8ObjectDescriptor, AccessFlags: iface, VirtualMethods: []model.EncodedMethod{echo, shadow},
			Annotations: []model.Annotation{annotation(second, "<T:"+number+":Ljava/lang/Comparable<TT;>;>"+r8ObjectDescriptor)},
			MethodAnnotations: []model.MethodAnnotation{
				{MethodIndex: echo.MethodIndex, Annotations: []model.Annotation{annotation(second, "<E:Ljava/lang/Exception;>(TT;)TT;^TE;")}},
				{MethodIndex: shadow.MethodIndex, Annotations: []model.Annotation{annotation(second, "<T:Ljava/lang/Object;>(TT;)TT;")}},
			}},
	}
	app := &model.Application{Files: []*model.File{first, second}}
	if _, _, err := applicationToJarWithPolicy(app, FailureStrict); err != nil {
		t.Fatalf("strict conversion: %v", err)
	}
	if first.Classes[0].Signature != "" || first.Classes[3].DirectMethods[0].Signature != "" {
		t.Fatal("strict conversion synthesized a signature")
	}
	raw, report, err := applicationToJarWithPolicy(app, FailureRecover)
	if err != nil {
		t.Fatalf("recovery conversion: %v", err)
	}
	if report.Status != "complete" {
		t.Fatalf("recovery conversion status = %s, want complete", report.Status)
	}
	reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"desugar/Lambda.class":     r8ObjectDescriptor + "Ljava/util/function/Function<" + str + "Ljava/util/List<" + integer + ">;>;" + serializable,
		"desugar/Existing.class":   r8ObjectDescriptor + function,
		"desugar/Custom.class":     r8ObjectDescriptor + "Ldesugar/SpecializedProcessor<" + integer + ">;",
		"desugar/Identity.class":   r8ObjectDescriptor + "Ljava/util/function/UnaryOperator<" + str + ">;",
		"desugar/Factory.class":    r8ObjectDescriptor + "Ljava/util/function/Supplier<" + builder + ">;",
		"desugar/Keeper$-CC.class": "<T:" + number + ":Ljava/lang/Comparable<TT;>;E:Ljava/lang/Exception;>(Ldesugar/Keeper<TT;>;TT;)TT;^TE;",
	}
	for _, entry := range reader.File {
		expected, ok := want[entry.Name]
		if !ok {
			continue
		}
		stream, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(stream)
		stream.Close()
		if err != nil {
			t.Fatal(err)
		}
		class, err := javaclassparser.Parse(data)
		if err != nil {
			t.Fatal(err)
		}
		attrs := class.Attributes
		if entry.Name == "desugar/Keeper$-CC.class" {
			attrs = class.Methods[0].Attributes
		}
		var got string
		for _, attr := range attrs {
			if signature, ok := attr.(*javaclassparser.SignatureAttribute); ok {
				got = class.ConstantPoolManager.GetUtf8(int(signature.SignatureIndex)).Value
			}
		}
		if got != expected {
			t.Errorf("%s Signature = %q, want %q", entry.Name, got, expected)
		}
		delete(want, entry.Name)
	}
	if len(want) != 0 {
		t.Fatalf("missing classes: %v", want)
	}
	shadowSignature := "<T$:" + number + ":Ljava/lang/Comparable<TT$;>;T:Ljava/lang/Object;>(Ldesugar/Keeper<TT$;>;TT;)TT;"
	if got := first.Classes[3].DirectMethods[1].Signature; got != shadowSignature {
		t.Fatalf("shadowed companion signature = %q, want %q", got, shadowSignature)
	}
	if java, err := exec.LookPath("java"); err == nil {
		dir := t.TempDir()
		jar := filepath.Join(dir, "recovered.jar")
		if err := os.WriteFile(jar, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		driver := filepath.Join(dir, "Driver.java")
		const source = `
import java.lang.reflect.*;
import java.util.*;
import java.util.function.Function;
class Driver {
    public static void main(String[] args) throws Exception {
        Type[] implemented = Class.forName("desugar.Lambda").getGenericInterfaces();
        ParameterizedType function = (ParameterizedType) implemented[0];
        if (function.getRawType() != Function.class || implemented[1] != java.io.Serializable.class)
            throw new AssertionError(Arrays.toString(implemented));
        Type[] types = function.getActualTypeArguments();
        ParameterizedType list = (ParameterizedType) types[1];
        if (types[0] != String.class || list.getRawType() != List.class || list.getActualTypeArguments()[0] != Integer.class)
            throw new AssertionError(Arrays.toString(types));
        Type preserved = Class.forName("desugar.Existing").getGenericInterfaces()[0];
        if (preserved != Function.class) throw new AssertionError(preserved);
        ParameterizedType processor = (ParameterizedType) Class.forName("desugar.Custom").getGenericInterfaces()[0];
        if (processor.getActualTypeArguments()[0] != Integer.class) throw new AssertionError(processor);
        ParameterizedType identity = (ParameterizedType) Class.forName("desugar.Identity").getGenericInterfaces()[0];
        if (identity.getActualTypeArguments()[0] != String.class) throw new AssertionError(identity);
        ParameterizedType factory = (ParameterizedType) Class.forName("desugar.Factory").getGenericInterfaces()[0];
        if (factory.getActualTypeArguments()[0] != StringBuilder.class) throw new AssertionError(factory);
        Method echo = Class.forName("desugar.Keeper$-CC").getDeclaredMethod("$default$echo",
            Class.forName("desugar.Keeper"), Number.class);
        TypeVariable<?>[] vars = echo.getTypeParameters();
        Type[] params = echo.getGenericParameterTypes();
        if (vars.length != 2 || vars[0].getBounds()[0] != Number.class || !echo.getGenericReturnType().equals(vars[0]) ||
            !((ParameterizedType) params[0]).getActualTypeArguments()[0].equals(vars[0]) || !params[1].equals(vars[0]) ||
            !echo.getGenericExceptionTypes()[0].equals(vars[1]))
            throw new AssertionError(echo.toGenericString());
        if (!echo.invoke(null, null, 42).equals(42)) throw new AssertionError();
        Method shadow = Class.forName("desugar.Keeper$-CC").getDeclaredMethod("$default$shadow",
            Class.forName("desugar.Keeper"), Object.class);
        TypeVariable<?>[] shadowVars = shadow.getTypeParameters();
        if (!shadowVars[0].equals(((ParameterizedType) shadow.getGenericParameterTypes()[0]).getActualTypeArguments()[0]) ||
            !shadowVars[1].equals(shadow.getGenericReturnType()) || !shadow.invoke(null, null, "kept").equals("kept"))
            throw new AssertionError(shadow.toGenericString());
    }
}`
		if err := os.WriteFile(driver, []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
		if output, err := exec.Command(java, "-Xverify:all", "-cp", jar, driver).CombinedOutput(); err != nil {
			t.Fatalf("java -Xverify:all: %v\n%s", err, output)
		}
	}
}

func TestDesugarRejectsMalformedSignatures(t *testing.T) {
	class := &model.Class{Superclass: r8ObjectDescriptor, Interfaces: []string{"Ljava/util/function/Supplier;"}}
	for _, bad := range []string{
		"Ljava/lang/Object;Ljava/util/function/Supplier<>;",
		"Ljava/lang/Object;Ljava/util/function/Supplier<I>;",
		"Ljava/lang/Object;Ljava/util/function/Supplier<TMissing;>;",
		"Ljava/lang/Object;Ljava/util/function/Supplier<Ljava/lang/String;>;;",
		"Ljava/lang/Object;Ljava/util/function/Supplier<Ljava//lang/String;>;",
		"<T:TT;>Ljava/lang/Object;Ljava/util/function/Supplier<TT;>;",
	} {
		if _, ok := parseR8ClassSignature(bad, class); ok {
			t.Errorf("accepted malformed class signature %q", bad)
		}
	}
	for _, bad := range []string{
		"<T:Ljava/lang/Number;>(TT;)TT;", // erasure disagrees with the prototype
		"(TT;)TT;",                       // unbound type variable
		"<T:Ljava/lang/Object;>(TT;)TT;^I",
		"<T:Ljava/lang/Object;T:Ljava/lang/Object;>(TT;)TT;",
	} {
		proto := model.Proto{Parameters: []string{r8ObjectDescriptor}, ReturnType: r8ObjectDescriptor}
		if _, ok := parseR8MethodSignature(bad, proto, r8SignatureFormals{}); ok {
			t.Errorf("accepted malformed method signature %q", bad)
		}
	}
	badArity := "Ljava/lang/Object;Ljava/util/function/Supplier<Ljava/util/List<Ljava/lang/String;Ljava/lang/String;>;>;"
	sig, ok := parseR8ClassSignature(badArity, class)
	if !ok || (r8DesugarHierarchy{}).validTypeArguments(sig.interfaces[0]) {
		t.Fatalf("did not reject invalid type argument count in %q", badArity)
	}
	erasedProto := model.Proto{ReturnType: r8ObjectDescriptor}
	specProto := model.Proto{ReturnType: "Ljava/lang/String;"}
	bridgeFile := &model.File{Protos: []model.Proto{erasedProto, specProto}}
	noBridgeCls := &model.Class{VirtualMethods: []model.EncodedMethod{
		{Method: model.MethodID{Name: "get", ProtoIndex: 1}, AccessFlags: 1, Code: &model.Code{Instructions: []uint16{0x0011}}},
	}}
	if r8HasSAMBridge(bridgeFile, noBridgeCls, "get", erasedProto) {
		t.Fatal("unexpected SAM bridge match without bridge method")
	}
	withBridgeCls := &model.Class{VirtualMethods: append(noBridgeCls.VirtualMethods, model.EncodedMethod{
		Method: model.MethodID{Name: "get", ProtoIndex: 0}, AccessFlags: 1 | r8DexBridge, Code: &model.Code{Instructions: []uint16{0x0011}},
	})}
	if !r8HasSAMBridge(bridgeFile, withBridgeCls, "get", erasedProto) {
		t.Fatal("expected SAM bridge match on erased bridge method")
	}
	nameA, _, sigA, protoA, okA := r8PlatformSAM("Ljava/util/function/Supplier;")
	nameB, _, sigB, protoB, okB := r8PlatformSAM("Ljava/util/concurrent/Callable;")
	samA := r8SAM{name: nameA, proto: protoA, signature: sigA}
	samB := r8SAM{name: nameB, proto: protoB, signature: sigB}
	if !okA || !okB || !samA.sameTypes(samA) || samA.sameTypes(samB) {
		t.Fatal("unexpected r8SAM.sameTypes behavior")
	}
}
