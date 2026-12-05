package javaclassparser

import (
	"encoding/binary"
	"strings"
	"testing"

	"github.com/yaklang/javajive/internal/workbudget"
)

func TestPrecisionSerializableArrowCertificates(t *testing.T) {
	javac, _ := t04Tools(t)
	files := compileLambdaParameterMetadataFixture(t, javac, ModernJavac, `class ArrowOwner {
		static Runnable zero(){return (Runnable & java.io.Serializable) () -> {};}
		static java.util.function.IntSupplier capture(int value){
			return (java.util.function.IntSupplier & java.io.Serializable) () -> value + 1;
		}
	}`, "ArrowOwner", "none", true)
	raw := files["ArrowOwner.class"]
	object, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	plan := buildSerializableLambdaProtocol(object, nil, true)
	if plan == nil || len(plan.sites) != 2 || plan.sites[0].tuple.arrow == nil || plan.sites[1].tuple.arrow == nil {
		t.Fatal("original arrow deserializer does not close")
	}
	result, err := DecompileWithOptions(raw, DecompileOptions{Mode: Precision})
	if err != nil || strings.Contains(result.Source, "$deserializeLambda$") || strings.Contains(result.Source, DecompileStubMarker) ||
		strings.Count(result.Source, "->") != 2 || !strings.Contains(result.Source, "& Serializable") {
		t.Fatalf("serializable arrows: %v\n%s\n%+v", err, result.Source, result.Diagnostics)
	}
	rebuilt := nativeCompileClasses(t, result.Source)
	fresh, err := Parse(rebuilt["ArrowOwner.class"])
	if err != nil {
		t.Fatal(err)
	}
	protocol := buildSerializableLambdaProtocol(fresh, nil, true)
	if protocol == nil || len(protocol.sites) != len(plan.sites) {
		t.Fatal("recompiled arrows do not regenerate the deserializer routes")
	}
	identities := map[nativeLambdaHandleTarget]bool{}
	for _, site := range protocol.sites {
		identities[site.tuple.implementation] = true
	}
	for _, site := range plan.sites {
		if !identities[site.tuple.implementation] {
			t.Fatalf("serialized implementation identity changed: %s\nrebuilt: %v\n%s", site.tuple.implementation.name, identities, result.Source)
		}
	}
	for _, method := range object.Methods {
		if name, _ := sourceBridgeUTF8(object, method.NameIndex); name != "capture" {
			continue
		}
		for i, attribute := range method.Attributes {
			if raw, ok := attribute.(*UnparsedAttribute); ok && raw.Name == "MethodParameters" {
				method.Attributes = append(method.Attributes[:i], method.Attributes[i+1:]...)
				break
			}
		}
	}
	reader := NewClassObjectDumper(object)
	reader.options.Mode = Precision
	reader.prepareSerializableReferenceProtocol()
	if reader.serializableReferencePlan != nil {
		t.Fatal("captured-name-sensitive serialization accepted with missing parameter metadata")
	}
}

func TestPrecisionNestConstantPoolLimitPerClass(t *testing.T) {
	files := nativeCompileReleaseClasses(t, `class PoolOwner {
		static class Peer {}
		static Runnable make(){return () -> {};}
	}`, "none", "11")
	objects := map[string]*ClassObject{}
	for name, raw := range files {
		object, err := Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		for len(object.ConstantPool) < 34000 {
			object.ConstantPool = append(object.ConstantPool, &ConstantIntegerInfo{})
		}
		objects[strings.TrimSuffix(name, ".class")] = object
	}
	object := objects["PoolOwner"]
	var body *MemberInfo
	for _, method := range object.Methods {
		if name, _ := sourceBridgeUTF8(object, method.NameIndex); strings.HasPrefix(name, "lambda$") {
			body = method
		}
	}
	if !nativeLambdaBodyNestUsesClosed(object, body, objects, nil) {
		t.Fatal("two legal constant pools exceed the old aggregate limit")
	}
	work := workbudget.New(nil, workbudget.Limits{MaxGraphScans: 1000})
	if nativeLambdaBodyNestUsesClosed(object, body, objects, work) || work.Err() == nil {
		t.Fatal("nest scan did not charge the work budget")
	}
	peer := objects["PoolOwner$Peer"]
	peer.ConstantPool = append(peer.ConstantPool, make([]ConstantInfo, 65536-len(peer.ConstantPool))...)
	if nativeLambdaBodyNestUsesClosed(object, body, objects, nil) {
		t.Fatal("oversized peer constant pool accepted")
	}
}

func TestPrecisionEnumLambdaWithAssertionPrefix(t *testing.T) {
	files := nativeCompileClasses(t, `enum EnumOwner {
		UNIT(value -> value + 2);
		static final int FOLLOW = Integer.parseInt("9");
		final java.util.function.IntUnaryOperator op;
		EnumOwner(java.util.function.IntUnaryOperator op){this.op = op;}
		int check(int value){assert value > 0; return op.applyAsInt(value) + FOLLOW;}
	}`)
	for _, retain := range []bool{false, true} {
		result, err := DecompileWithOptions(files["EnumOwner.class"], DecompileOptions{Mode: Precision, RetainUnprovedSource: retain})
		if err != nil || !strings.Contains(result.Source, "enum EnumOwner") || !strings.Contains(result.Source, "UNIT(") ||
			!strings.Contains(result.Source, "->") || !strings.Contains(result.Source, "assert ") || strings.Contains(result.Source, "$assertionsDisabled") ||
			strings.Contains(result.Source, DecompileStubMarker) {
			t.Fatalf("retention=%v: %v\n%s\n%+v", retain, err, result.Source, result.Diagnostics)
		}
		nativeCompileClasses(t, result.Source)
	}
}

func TestPrecisionPrivateLambdaParameterCertificate(t *testing.T) {
	files := nativeCompileClasses(t, `class ParameterOwner {
		static java.util.function.IntUnaryOperator get(){return value -> value + 1;}
	}`)
	object, err := Parse(files["ParameterOwner.class"])
	if err != nil {
		t.Fatal(err)
	}
	pool := NewConstantPoolWithConstant(&object.ConstantPool)
	pool.AddUtf8Info("MethodParameters")
	for _, method := range object.Methods {
		name, _ := sourceBridgeUTF8(object, method.NameIndex)
		if strings.HasPrefix(name, "lambda$") {
			method.Attributes = append(method.Attributes, &UnparsedAttribute{Name: "MethodParameters", Length: 5, Info: []byte{1, 0, 0, 0x80, 0x10}})
		}
	}
	result, err := DecompileWithOptions(object.Bytes(), DecompileOptions{Mode: Precision})
	if err != nil || !strings.Contains(result.Source, "->") || strings.Contains(result.Source, DecompileStubMarker) {
		t.Fatalf("private parameter metadata: %v\n%s\n%+v", err, result.Source, result.Diagnostics)
	}
}

func TestPrecisionLambdaOrdinalRequiresExclusiveUse(t *testing.T) {
	for _, reflective := range []bool{false, true} {
		members := ""
		if reflective {
			members = "static java.lang.reflect.Method[] inspect(){return OrdinalOwner.class.getDeclaredMethods();}"
		}
		files := nativeCompileClasses(t, `class OrdinalOwner {
			static final Runnable TASK = () -> {};
		`+members+`}`)
		object, err := Parse(files["OrdinalOwner.class"])
		if err != nil {
			t.Fatal(err)
		}
		rename := uint16(NewConstantPoolWithConstant(&object.ConstantPool).AddUtf8Info("lambda$91"))
		for _, method := range object.Methods {
			name, _ := sourceBridgeUTF8(object, method.NameIndex)
			if !strings.HasPrefix(name, "lambda$") {
				continue
			}
			prior := method.NameIndex
			method.NameIndex = rename
			for _, entry := range object.ConstantPool {
				if tuple, ok := entry.(*ConstantNameAndTypeInfo); ok && tuple.NameIndex == prior {
					tuple.NameIndex = rename
				}
			}
		}
		result, err := DecompileWithOptions(object.Bytes(), DecompileOptions{Mode: Precision})
		emitted := err == nil && strings.Contains(result.Source, "->")
		if emitted == reflective {
			t.Fatalf("reflective=%v: %v\n%s\n%+v", reflective, err, result.Source, result.Diagnostics)
		}
	}
}

func TestPrecisionSyntheticConstructorBridgeRequiresForwarding(t *testing.T) {
	files := nativeCompileClasses(t, `class BridgeOwner {
		private BridgeOwner(){}
		BridgeOwner(Void unused){this();}
		BridgeOwner(int value, Void unused){}
	}`)
	object, err := Parse(files["BridgeOwner.class"])
	if err != nil {
		t.Fatal(err)
	}
	d := NewClassObjectDumper(object)
	for _, method := range object.Methods {
		descriptor, _ := sourceBridgeUTF8(object, method.DescriptorIndex)
		if strings.Contains(descriptor, "Ljava/lang/Void;") {
			method.AccessFlags |= 0x1000
			if got := d.isSyntheticAccessBridgeCtor(descriptor, method.AccessFlags); got != (descriptor == "(Ljava/lang/Void;)V") {
				t.Fatalf("bridge proof for %s = %v", descriptor, got)
			}
		}
	}
}

func TestPrecisionArchiveRecordsRootDegradation(t *testing.T) {
	files := nativeCompileClasses(t, `class DegradedOwner {
		static class Peer {}
		static Runnable anonymous(){return new Runnable(){public void run(){}};}
		static int invalid(int value){return value;}
	}`)
	object, err := Parse(files["DegradedOwner.class"])
	if err != nil {
		t.Fatal(err)
	}
	NewConstantPoolWithConstant(&object.ConstantPool).AddUtf8Info("MethodParameters")
	for _, method := range object.Methods {
		if name, _ := sourceBridgeUTF8(object, method.NameIndex); name == "invalid" {
			method.Attributes = append(method.Attributes, &UnparsedAttribute{Name: "MethodParameters", Length: 1, Info: []byte{0}})
		}
	}
	files["DegradedOwner.class"] = object.Bytes()
	archive := nativeArchive(t, files)
	defer archive.Close()
	archive.SetDecompileMode(Precision)
	entry := archive.nativeMemberEntry(object)
	if entry == nil || entry.family != nil || !archive.nativeMemberRootSourceDegraded("DegradedOwner") {
		t.Fatal("root stub was not recorded by the failed family render")
	}
	if _, owned := archive.nativeAnonymousSource(object); owned {
		t.Fatal("anonymous fallback published a degraded root")
	}
}

func TestPrecisionUnnamedOrdinaryMethodParameters(t *testing.T) {
	files := nativeCompileClasses(t, `class ParameterOwner {
		static int add(int first, int last){return first + last;}
	}`)
	object, err := Parse(files["ParameterOwner.class"])
	if err != nil {
		t.Fatal(err)
	}
	pool := NewConstantPoolWithConstant(&object.ConstantPool)
	pool.AddUtf8Info("MethodParameters")
	index := pool.AddUtf8Info("$this$add")
	info := []byte{2, 0, 0, 0x10, 0, 0, 0, 0x80, 0}
	binary.BigEndian.PutUint16(info[5:7], uint16(index))
	for _, method := range object.Methods {
		if name, _ := sourceBridgeUTF8(object, method.NameIndex); name == "add" {
			method.Attributes = append(method.Attributes, &UnparsedAttribute{Name: "MethodParameters", Length: uint32(len(info)), Info: info})
		}
	}
	result, err := DecompileWithOptions(object.Bytes(), DecompileOptions{Mode: Precision})
	if err != nil || !strings.Contains(result.Source, "int var0, int var1") || strings.Contains(result.Source, DecompileStubMarker) {
		t.Fatalf("ordinary parameter metadata: %v\n%s\n%+v", err, result.Source, result.Diagnostics)
	}
}
