package dex2jar

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	javaclassparser "github.com/yaklang/javajive/classparser"
	"github.com/yaklang/javajive/dex2jar/model"
)

func systemAnnotation(name string, elements ...model.AnnotationElement) model.Annotation {
	return model.Annotation{Type: "Ldalvik/annotation/" + name + ";", Visibility: model.AnnotationSystem, Elements: elements}
}

func element(name string, value model.EncodedValue) model.AnnotationElement {
	return model.AnnotationElement{Name: name, Value: value}
}

func array(values ...model.EncodedValue) model.EncodedValue {
	return model.EncodedValue{Type: model.ValueArray, Array: values}
}

func TestMultidexClassAttributesAndReflection(t *testing.T) {
	const host, member, record = "Lmeta/Host;", "Lmeta/M;", "Lmeta/R;"
	ref := func(index uint64) model.EncodedValue {
		return model.EncodedValue{Type: model.ValueTypeRef, Unsigned: index}
	}
	str := func(index uint64) model.EncodedValue {
		return model.EncodedValue{Type: model.ValueString, Unsigned: index}
	}
	integer := func(n int64) model.EncodedValue { return model.EncodedValue{Type: model.ValueInt, Signed: n} }
	nested := func(name string, elements ...model.AnnotationElement) model.EncodedValue {
		return model.EncodedValue{Type: model.ValueAnnotation, Annotation: &model.EncodedAnnotation{Type: name, Elements: elements}}
	}
	first := &model.File{Entry: "classes.dex", Types: []model.Type{{Descriptor: member}}, Classes: []model.Class{
		{Descriptor: host, Superclass: "Ljava/lang/Object;", AccessFlags: 1,
			Annotations: []model.Annotation{systemAnnotation("NestMembers", element("value", array(ref(0)))),
				systemAnnotation("PermittedSubclasses", element("value", array(ref(0))))},
			InnerClasses: []model.InnerClass{{Inner: member, Outer: host}}},
	}}
	second := &model.File{Entry: "classes2.dex", Types: []model.Type{{Descriptor: host}, {Descriptor: "Ljava/util/List;"},
		{Descriptor: "I"}, {Descriptor: "J"}, {Descriptor: "F"}, {Descriptor: "D"},
		{Descriptor: "[Ljava/lang/String;"}, {Descriptor: "[Ljava/lang/Integer;"}, {Descriptor: "[F"}, {Descriptor: "Ljava/lang/Object;"}, {Descriptor: "[I"}},
		Strings: []string{"items", "Ljava/util/List<", "Ljava/lang/String;>;", "count"},
		Protos: []model.Proto{{ReturnType: "V"}, {ReturnType: "I", Parameters: []string{"I", "I"}, ParameterTypes: []uint32{2, 2}},
			{ReturnType: "Ljava/lang/Class;"},
			{ReturnType: "Ljava/lang/Object;", Parameters: []string{"I", "[Ljava/lang/String;", "[Ljava/lang/Integer;"}, ParameterTypes: []uint32{2, 6, 7}},
			{ReturnType: "V", Parameters: []string{"Ljava/lang/Object;"}, ParameterTypes: []uint32{9}},
			{ReturnType: "F", Parameters: []string{"[F"}, ParameterTypes: []uint32{8}},
			{ReturnType: "I", Parameters: []string{"I", "[I"}, ParameterTypes: []uint32{2, 10}}},
	}
	method := func(owner, name string, proto uint16, code *model.Code) model.EncodedMethod {
		id := model.MethodID{Class: owner, Name: name, ProtoIndex: proto}
		idx := len(second.Methods)
		second.Methods = append(second.Methods, id)
		return model.EncodedMethod{MethodIndex: uint32(idx), Method: id, AccessFlags: 9, Code: code}
	}
	scope := method(member, "scope", 0, &model.Code{Instructions: []uint16{0xe}})
	probe := model.Class{Descriptor: "Lmeta/Probe;", Superclass: "Ljava/lang/Object;", AccessFlags: 1}
	p := method(probe.Descriptor, "select", 1, &model.Code{RegistersSize: 2, InsSize: 2,
		Instructions: []uint16{0x0038, 3, 0x000f, 0x010f}})
	probe.MethodAnnotations = []model.MethodAnnotation{{MethodIndex: p.MethodIndex, Annotations: []model.Annotation{
		systemAnnotation("MethodParameters", element("names", array(str(3), model.EncodedValue{Type: model.ValueNull})),
			element("accessFlags", array(integer(16), integer(0x8000))))}}}
	probe.DirectMethods = []model.EncodedMethod{p}
	for i, name := range []string{"longClass", "floatClass", "doubleClass"} {
		probe.DirectMethods = append(probe.DirectMethods, method(probe.Descriptor, name, 2,
			&model.Code{RegistersSize: 1, Instructions: []uint16{0x001c, uint16(i + 3), 0x0011}}))
	}
	arrayJoin := method(probe.Descriptor, "arrayJoin", 3, &model.Code{RegistersSize: 5, InsSize: 3,
		Instructions: []uint16{
			0x0238, 4, 0x3007, 0x0228, 0x4007, // choose String[] or Integer[] in v0
			0x0112, 0x0046, 0x0100, 0x0011, // return v0[0]
		}})
	consume := method(probe.Descriptor, "consume", 4, &model.Code{RegistersSize: 1, InsSize: 1, Instructions: []uint16{0xe}})
	fill := method(probe.Descriptor, "fill", 5, &model.Code{RegistersSize: 2, InsSize: 1, OutsSize: 1,
		Instructions: []uint16{
			0x1071, uint16(consume.MethodIndex), 1, // consume the float array as Object
			0x0126, 7, 0, 0x0012, 0x0044, 1, 0x000f, // fill it and return its first element
			0x0300, 4, 1, 0, 0, 0x3fc0, // one float, 1.5
		}})
	loop := method(probe.Descriptor, "loop", 6, &model.Code{RegistersSize: 4, InsSize: 2, OutsSize: 1,
		Instructions: []uint16{
			0x0112, 0x0128, // v1 = 0, enter loop
			0x0044, 0x0103, 0x0238, 8, // v0 = v3[v1], exit if v2 == 0
			0x1071, uint16(consume.MethodIndex), 3, // consume the array as Object on the backedge
			0x02d8, 0xff02, 0xf728, 0x000f, // decrement v2, loop, return v0
		}})
	probe.DirectMethods = append(probe.DirectMethods, arrayJoin, consume, fill, loop)
	second.Classes = []model.Class{
		{Descriptor: member, Superclass: host, AccessFlags: 17, InnerClasses: []model.InnerClass{{Inner: member, Name: "Member", Flags: 25}},
			Annotations: []model.Annotation{systemAnnotation("NestHost", element("value", ref(0)))}, DirectMethods: []model.EncodedMethod{scope}},
		{Descriptor: "Lmeta/L;", Superclass: "Ljava/lang/Object;", AccessFlags: 1, Enclosing: &model.EnclosingMethod{Class: member, Method: "scope", Proto: "()V"},
			InnerClasses: []model.InnerClass{{Inner: "Lmeta/L;", Name: "Local"}}},
		{Descriptor: "Lmeta/A;", Superclass: "Ljava/lang/Object;", AccessFlags: 1, Enclosing: &model.EnclosingMethod{Class: member},
			InnerClasses: []model.InnerClass{{Inner: "Lmeta/A;"}}},
		{Descriptor: record, Superclass: "Ljava/lang/Record;", AccessFlags: 17, Annotations: []model.Annotation{
			systemAnnotation("Record", element("componentNames", array(str(0))), element("componentTypes", array(ref(1))),
				element("componentSignatures", array(nested("Ldalvik/annotation/Signature;", element("value", array(str(1), str(2)))))),
				element("componentAnnotations", array(array(nested("Ljava/lang/Deprecated;")))),
				element("componentAnnotationVisibilities", array(array(model.EncodedValue{Type: model.ValueByte, Signed: 1}))))}},
		probe,
	}
	raw, _, err := applicationToJar(&model.Application{Files: []*model.File{second, first}})
	if err != nil {
		t.Fatal(err)
	}
	reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	for path, major := range map[string]uint16{"meta/Host.class": 61, "meta/M.class": 55, "meta/R.class": 60, "meta/Probe.class": 52} {
		f, err := reader.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		classBytes, err := io.ReadAll(f)
		f.Close()
		if err != nil || len(classBytes) < 8 || binary.BigEndian.Uint16(classBytes[6:8]) != major {
			t.Fatalf("%s header: %v", path, err)
		}
		if _, err := javaclassparser.Parse(classBytes); err != nil {
			t.Fatalf("Parse(%s): %v", path, err)
		}
	}
	java, err := exec.LookPath("java")
	if err != nil {
		return
	}
	dir := t.TempDir()
	jar := filepath.Join(dir, "classes.jar")
	if err := os.WriteFile(jar, raw, 0644); err != nil {
		t.Fatal(err)
	}
	driver := filepath.Join(dir, "Verify.java")
	const source = `import java.lang.reflect.*;
class Verify {
  static void check(boolean b) { if (!b) throw new AssertionError(); }
  public static void main(String[] args) throws Exception {
    Class<?> host = Class.forName("meta.Host"), member = Class.forName("meta.M");
    check(host.getDeclaredClasses().length == 1 && host.getDeclaredClasses()[0] == member);
    check(member.isMemberClass() && member.getDeclaringClass() == host && member.getEnclosingMethod() == null);
    check(member.getSimpleName().equals("Member") && Modifier.isStatic(member.getModifiers()));
    check(host.getPermittedSubclasses()[0] == member && member.getNestHost() == host && host.getNestMembers().length == 2);
    Class<?> local = Class.forName("meta.L"), anon = Class.forName("meta.A");
    check(local.isLocalClass() && local.getDeclaringClass() == null && local.getEnclosingMethod().getName().equals("scope"));
    check(anon.isAnonymousClass() && anon.getEnclosingClass() == member && anon.getEnclosingMethod() == null);
    RecordComponent[] components = Class.forName("meta.R").getRecordComponents();
    check(components.length == 1 && components[0].getName().equals("items"));
    check(components[0].getGenericType().getTypeName().equals("java.util.List<java.lang.String>"));
    check(components[0].isAnnotationPresent(Deprecated.class));
    Class<?> probe = Class.forName("meta.Probe");
    Method select = probe.getMethod("select",int.class,int.class);
    Parameter[] ps = select.getParameters();
    check(ps[0].getName().equals("count") && Modifier.isFinal(ps[0].getModifiers()));
    check(!ps[1].isNamePresent() && ps[1].isImplicit() && select.invoke(null,0,5).equals(5));
    check(probe.getMethod("longClass").invoke(null) == long.class);
    check(probe.getMethod("floatClass").invoke(null) == float.class);
    check(probe.getMethod("doubleClass").invoke(null) == double.class);
    Method join = probe.getMethod("arrayJoin",int.class,String[].class,Integer[].class);
    check(join.invoke(null,1,new String[]{"s"},new Integer[]{7}).equals("s"));
    check(join.invoke(null,0,new String[]{"s"},new Integer[]{7}).equals(7));
    check(probe.getMethod("fill",float[].class).invoke(null,new float[1]).equals(1.5f));
    check(probe.getMethod("loop",int.class,int[].class).invoke(null,2,new int[]{17}).equals(17));
  }
}`
	if err := os.WriteFile(driver, []byte(source), 0644); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(java, "-Xverify:all", "-cp", jar, driver).CombinedOutput(); err != nil {
		t.Fatalf("verification: %v\n%s", err, output)
	}
}
