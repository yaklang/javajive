package javaclassparser

import (
	"slices"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/classfilebuilder"
)

func buildMinimalNestedClassBytes(t *testing.T, thisName, outerName, innerSimple string) []byte {
	t.Helper()
	b := classfilebuilder.NewClass(thisName, "java/lang/Object", 0x0001).SetVersion(61)
	if outerName != "" {
		b.SetInnerClasses([]classfilebuilder.InnerClassSpec{{
			Inner: "L" + thisName + ";",
			Outer: "L" + outerName + ";",
			Name:  innerSimple,
			Flags: 0x0001 | StaticFlag,
		}})
	}
	raw, err := b.Bytes()
	if err != nil {
		t.Fatalf("build %s: %v", thisName, err)
	}
	return raw
}

func TestLongtailDeclarationSourceNameRejectsKeywords(t *testing.T) {
	files := map[string][]byte{
		"example/package":          buildMinimalNestedClassBytes(t, "example/package", "", ""),
		"example/package$Duration": buildMinimalNestedClassBytes(t, "example/package$Duration", "example/package", "Duration"),
		"example/Outer":            buildMinimalNestedClassBytes(t, "example/Outer", "", ""),
		"example/Outer$default":    buildMinimalNestedClassBytes(t, "example/Outer$default", "example/Outer", "default"),
		"example/Outer$Member":     buildMinimalNestedClassBytes(t, "example/Outer$Member", "example/Outer", "Member"),
	}
	hostRaw := buildMinimalNestedClassBytes(t, "example/Host", "", "")
	hostObj, err := Parse(hostRaw)
	if err != nil {
		t.Fatalf("parse host: %v", err)
	}
	d := NewClassObjectDumper(hostObj)
	d.declarationResolver = func(name string) ([]byte, bool) {
		raw, ok := files[name]
		return raw, ok
	}
	resolve := d.buildDeclarationSourceNames()
	if resolve == nil {
		t.Fatal("buildDeclarationSourceNames returned nil")
	}
	if src, ok := resolve("example.package$Duration"); ok || src != "" {
		t.Fatalf("keyword outer class must not dot: got (%q, %v)", src, ok)
	}
	if src, ok := resolve("example.Outer$default"); ok || src != "" {
		t.Fatalf("keyword inner class must not dot: got (%q, %v)", src, ok)
	}
	if src, ok := resolve("example.Outer$Member"); !ok || src != "example.Outer.Member" {
		t.Fatalf("valid nested class = (%q, %v), want (example.Outer.Member, true)", src, ok)
	}
}

func TestLongtailRecordCanonicalCtorAnnotationsAndExplicitFallback(t *testing.T) {
	comps := []recordComponent{
		{Name: "flag", Descriptor: "Z"},
		{Name: "items", Descriptor: "Ljava/util/Map;"},
	}

	// 1. Annotated constructor with parameter annotations and explicit this.items assignment
	// must keep constructor & parameter annotations intact and emit an explicit canonical ctor.
	annoPrefix := "@Creator()\n\t"
	declPrefix := "OptionBox"
	paramsStr := "(@Prop() boolean var1, @Prop(a = \"x,y\", b = {1, 2}) Map<String, Integer> var2)"
	body := "{\n\t\tsuper();\n\t\tthis.flag = var1;\n\t\tthis.items = Objects.requireNonNull(var2);\n\t}"
	full := annoPrefix + declPrefix + paramsStr + " " + body
	headerStart := len(annoPrefix)
	paramsStart := headerStart + len(declPrefix)
	paramsEnd := paramsStart + len(paramsStr)
	blockStart := paramsEnd + 1
	dumped := &dumpedMethods{
		code:                 full,
		sourceHeaderStart:    headerStart,
		sourceParamsStart:    paramsStart,
		sourceParamsEnd:      paramsEnd,
		sourceBlockStart:     blockStart,
		sourceBodyStart:      blockStart + 1,
		sourceBodyEnd:        len(full) - 1,
		hasSourceHeaderRange: true,
		hasSourceBodyRange:   true,
	}
	memberWithParamAnnos := &MemberInfo{
		Attributes: []AttributeInfo{
			&RuntimeVisibleParameterAnnotationsAttribute{
				NumParameters: 2,
				ParameterAnnotations: [][]*AnnotationAttribute{
					{{TypeName: "LProp;"}},
					{{TypeName: "LProp;"}},
				},
			},
		},
	}
	gotExplicit := rewriteRecordCanonicalCtor(dumped, memberWithParamAnnos, comps, true)
	if !strings.HasPrefix(gotExplicit, "@Creator()\n\tpublic OptionBox(") {
		t.Fatalf("expected preserved annotation and public explicit header, got:\n%s", gotExplicit)
	}
	if !strings.Contains(gotExplicit, "@Prop() boolean flag") || !strings.Contains(gotExplicit, "@Prop(a = \"x,y\", b = {1, 2}) Map<String, Integer> items") {
		t.Fatalf("parameter annotations or generic commas corrupted:\n%s", gotExplicit)
	}
	if strings.Contains(gotExplicit, "super();") {
		t.Fatalf("implicit super() should be removed:\n%s", gotExplicit)
	}
	if !strings.Contains(gotExplicit, "this.items = Objects.requireNonNull(items);") {
		t.Fatalf("component assignment missing or parameter not renamed:\n%s", gotExplicit)
	}

	// 2. Annotated compact-eligible constructor (no parameter annotations, only this.x = x)
	// must emit valid compact syntax via fallback header scanning too.
	compactSrc := "@Deprecated(forRemoval = true)\n\tBox(int var1) {\n\t\tsuper();\n\t\tif (var1 < 0) { var1 = 0; }\n\t\tthis.x = var1;\n\t}"
	gotCompact := rewriteCompactCtor(compactSrc, []recordComponent{{Name: "x", Descriptor: "I"}}, true)
	if !strings.HasPrefix(gotCompact, "@Deprecated(forRemoval = true)\n\tpublic Box {") {
		t.Fatalf("expected annotated compact ctor header, got:\n%s", gotCompact)
	}
	if strings.Contains(gotCompact, "this.x = x;") || strings.Contains(gotCompact, "super();") {
		t.Fatalf("compact ctor kept redundant assignment or super():\n%s", gotCompact)
	}

	// 3. Explicit this.x = expr without parameter annotations still requires explicit ctor (JLS 8.10.4.2),
	// whereas comparison `this.x == 0` must NOT be misclassified as assignment.
	if !bodyAssignsRecordComponent("{ this.x = normalize(x); }", []recordComponent{{Name: "x"}}) {
		t.Fatal("expected bodyAssignsRecordComponent to detect assignment")
	}
	if bodyAssignsRecordComponent("{ if (this.x == 0) {} }", []recordComponent{{Name: "x"}}) {
		t.Fatal("bodyAssignsRecordComponent must not treat equality == as assignment")
	}

	// 4. Balanced splitParams handles nested generics, annotations, strings, and array braces.
	gotParams := splitParams("@A(\"a,b\") Map<String, List<Integer>> m, @B({1, 2}) int n")
	wantParams := []string{"@A(\"a,b\") Map<String, List<Integer>> m", "@B({1, 2}) int n"}
	if !slices.Equal(gotParams, wantParams) {
		t.Fatalf("splitParams = %#v, want %#v", gotParams, wantParams)
	}
}

func TestLongtailExternalCallerNeedsNativeMemberDump(t *testing.T) {
	buildCaller := func(refs ...string) *ClassObject {
		b := classfilebuilder.NewClass("example/Caller", "java/lang/Object", 0x0001).SetVersion(61)
		for _, r := range refs {
			if _, err := b.Pool().Class(r); err != nil {
				t.Fatalf("pool class %s: %v", r, err)
			}
		}
		raw, err := b.Bytes()
		if err != nil {
			t.Fatalf("build caller: %v", err)
		}
		obj, err := Parse(raw)
		if err != nil {
			t.Fatalf("parse caller: %v", err)
		}
		return obj
	}

	callerPlain := buildCaller()
	callerStaticOnly := buildCaller("example/Outer$StaticNested")
	callerBoth := buildCaller("example/Outer$StaticNested", "example/Outer$Inner")

	// Plain static nested member family: external caller needs no DumpClass verification.
	staticFamily := &nativeMemberFamily{
		owner: "example/Outer",
		children: map[string]*nativeMemberClass{
			"example/Outer$StaticNested": {owner: "example/Outer", name: "StaticNested", static: true},
		},
	}
	if externalCallerNeedsNativeMemberDump(staticFamily, callerPlain) {
		t.Fatal("plain static nested family should not force external caller DumpClass")
	}

	// Mixed family with one static and one non-static child:
	// caller referencing only the static child still needs no DumpClass.
	mixedFamily := &nativeMemberFamily{
		owner: "example/Outer",
		children: map[string]*nativeMemberClass{
			"example/Outer$StaticNested": {owner: "example/Outer", name: "StaticNested", static: true},
			"example/Outer$Inner":        {owner: "example/Outer", name: "Inner", static: false},
		},
	}
	if externalCallerNeedsNativeMemberDump(mixedFamily, callerStaticOnly) {
		t.Fatal("caller referencing only static child should not force DumpClass")
	}
	// Once caller references the non-static child, DumpClass verification is required.
	if !externalCallerNeedsNativeMemberDump(mixedFamily, callerBoth) {
		t.Fatal("caller referencing non-static child must run DumpClass verification")
	}

	// Conservative fail-closed checks: getters, enum switches, root/child access bridges, nil inputs.
	if !externalCallerNeedsNativeMemberDump(nil, callerPlain) || !externalCallerNeedsNativeMemberDump(staticFamily, nil) {
		t.Fatal("nil inputs must fail closed to true")
	}
	if !externalCallerNeedsNativeMemberDump(&nativeMemberFamily{
		owner:   "example/Outer",
		getters: map[string]*nativeMemberPrivateGetter{"k": {}},
	}, callerPlain) {
		t.Fatal("family with private getters must run DumpClass verification")
	}
	if !externalCallerNeedsNativeMemberDump(&nativeMemberFamily{
		owner:             "example/Outer",
		rootAccessBridges: map[string]*nativeConstructorAccessBridge{"()V": {}},
	}, callerPlain) {
		t.Fatal("family with root access bridges must run DumpClass verification")
	}
	if !externalCallerNeedsNativeMemberDump(&nativeMemberFamily{
		owner: "example/Outer",
		children: map[string]*nativeMemberClass{
			"example/Outer$StaticBridged": {
				owner:         "example/Outer",
				name:          "StaticBridged",
				static:        true,
				accessBridges: map[string]*nativeConstructorAccessBridge{"(Lexample/Outer$1;)V": {}},
			},
		},
	}, callerPlain) {
		t.Fatal("family with static child access bridges must run DumpClass verification")
	}
}

func TestLongtailUtf8ASCIIFastPath(t *testing.T) {
	if !isPureMUTF8ASCII(nil) || !isPureMUTF8ASCII([]byte("java/lang/Object")) {
		t.Fatal("expected pure ASCII payloads to pass fast-path check")
	}
	if isPureMUTF8ASCII([]byte{'a', 0x00, 'b'}) {
		t.Fatal("raw NUL byte must not take pure-ASCII fast path")
	}
	if isPureMUTF8ASCII([]byte("caf\xc3\xa9")) {
		t.Fatal("non-ASCII UTF-8 must not take pure-ASCII fast path")
	}

	readUtf8 := func(payload []byte) (*ConstantUtf8Info, error) {
		buf := make([]byte, 2+len(payload))
		buf[0] = byte(len(payload) >> 8)
		buf[1] = byte(len(payload))
		copy(buf[2:], payload)
		cp := &ClassParser{reader: NewClassReader(buf)}
		info := &ConstantUtf8Info{}
		info.readInfo(cp)
		return info, cp.reader.Err()
	}

	asciiInfo, err := readUtf8([]byte("(Ljava/lang/String;)V"))
	if err != nil || asciiInfo.Value != "(Ljava/lang/String;)V" || len(asciiInfo.Units) != len("(Ljava/lang/String;)V") {
		t.Fatalf("ascii readInfo = (%q, len=%d, err=%v)", asciiInfo.Value, len(asciiInfo.Units), err)
	}
	if _, err := readUtf8([]byte{'a', 0x00, 'b'}); err == nil {
		t.Fatal("expected MUTF-8 NUL error")
	}
	// Surrogate pair (U+1F600) + lone high surrogate (U+D800) + ASCII.
	mixedUnits := []uint16{'A', 0xD83D, 0xDE00, 0xD800, 'Z'}
	if got, want := unitsToDisplay(mixedUnits), "A😀\\uD800Z"; got != want {
		t.Fatalf("unitsToDisplay(mixed) = %q, want %q", got, want)
	}
	if got := unitsToDisplay([]uint16{'o', 'k'}); got != "ok" {
		t.Fatalf("unitsToDisplay(ascii) = %q, want ok", got)
	}
}
