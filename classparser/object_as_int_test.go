package javaclassparser

import (
	"os"
	"strings"
	"testing"
)

func TestNextMemberStartStopsAtByteArrayMethod(t *testing.T) {
	in := "" +
		"\tbyte[] createCentralFileHeader() {\n" +
		"\t\tObject var6 = null;\n" +
		"\t\tvar6 = var5_1.length;\n" +
		"\t\tbyte[] var11 = new byte[(var6) + (1)];\n" +
		"\t\treturn var11;\n" +
		"\t}\n" +
		"\tbyte[] createLocalFileHeader() {\n" +
		"\t\tZipExtraField var6 = null;\n" +
		"\t\tif (var6 instanceof ResourceAlignmentExtraField){\n" +
		"\t\t}\n" +
		"\t}\n"
	decl := strings.Index(in, "Object var6")
	if decl < 0 {
		t.Fatal("missing decl")
	}
	end := nextMemberStart(in, decl)
	chunk := in[decl:end]
	if strings.Contains(chunk, "instanceof") {
		t.Fatalf("chunk leaked into next method:\n%s", chunk)
	}
	if !strings.Contains(chunk, ") + (1)") {
		t.Fatalf("chunk dropped int uses:\n%s", chunk)
	}
}

func TestObjectUsedAsIntRequiresSameEmbeddedComparison(t *testing.T) {
	input := "" +
		"class C {\n" +
		"\tvoid refresh() {\n" +
		"\t\tObject var6 = null;\n" +
		"\t\tif ((var6 = node.getKey()) != (null)){\n" +
		"\t\t\tif ((elapsed) > (limit)){ use(var6); }\n" +
		"\t\t}\n" +
		"\t}\n" +
		"}\n"

	if got := fixObjectUsedAsInt(input); got != input {
		t.Fatalf("unrelated numeric comparison retyped a reference assignment:\n%s", got)
	}

	numeric := "" +
		"class C {\n" +
		"\tvoid drain() {\n" +
		"\t\tObject var5 = null;\n" +
		"\t\twhile ((var5 = input.read()) != (-1)){ write(var5); }\n" +
		"\t}\n" +
		"}\n"
	if ref, num := embeddedAssignComparisonEvidence(numeric, "var5"); ref || !num {
		t.Fatalf("numeric embedded comparison evidence = reference:%v numeric:%v", ref, num)
	}
	if !objectUsedAsInt(numeric[strings.Index(numeric, "Object var5"):], "var5") {
		t.Fatal("same-expression numeric evidence was discarded by objectUsedAsInt")
	}
	if got := fixObjectUsedAsInt(numeric); !strings.Contains(got, "int var5 = 0;") {
		t.Fatalf("same-expression numeric comparison was not recovered:\n%s", got)
	}
}

func TestBoundedLocalCacheRefreshEmbeddedReferencesStayObject(t *testing.T) {
	raw, err := os.ReadFile("testdata/regression/BoundedLocalCache.class")
	if err != nil {
		t.Fatal(err)
	}

	on, err := Decompile(raw)
	if err != nil {
		t.Fatal(err)
	}
	body := reviewedSourceMethod(t, on, `void refreshIfNeeded\(`)
	key := requireReviewedPattern(t, body, `(\w+)\s*=\s*\w+\.getKey\(\)\)\s*!=\s*\(null\)`)[1]
	value := requireReviewedPattern(t, body, `(\w+)\s*=\s*\w+\.getValue\(\)\)\s*!=\s*\(null\)`)[1]
	if key == value {
		t.Fatalf("key and value share a local:\n%s", body)
	}
	for _, local := range []string{key, value} {
		requireReviewedPattern(t, body, `\bObject\s+`+local+`\s*(?:=\s*null)?;`)
	}
}

func TestZipArchiveOutputStreamExtraLengthIsLoadBearing(t *testing.T) {
	raw, _, _ := reviewedFixtureMethod(t, "testdata/regression/ZipArchiveOutputStream.class", "createCentralFileHeader", "(Lorg/apache/commons/compress/archivers/zip/ZipArchiveEntry;Ljava/nio/ByteBuffer;Lorg/apache/commons/compress/archivers/zip/ZipArchiveOutputStream$EntryMetaData;Z)[B")
	assertReviewedSources(t, raw, func(source string) {
		body := reviewedSourceMethod(t, source, `byte\[\] createCentralFileHeader\(ZipArchiveEntry \w+, ByteBuffer`)
		length := requireReviewedPattern(t, body, `\b(\w+)\s*=\s*\w+\.length;`)[1]
		requireReviewedPattern(t, body, `\bint\s+`+length+`\s*(?:=|;)`)
	})
}

func TestTemplateCacheTemplateOrExceptionStaysObject(t *testing.T) {
	raw, err := os.ReadFile("testdata/regression/TemplateCache.class")
	if err != nil {
		t.Fatal(err)
	}
	on, err := Decompile(raw)
	if err != nil {
		t.Fatal(err)
	}
	local := requireReviewedPattern(t, on, `\b(\w+)\s*=\s*\w+\.templateOrException;`)[1]
	requireReviewedPattern(t, on, `\bObject\s+`+local+`\s*(?:=\s*null)?;`)
}

func TestObjectUsedAsIntRewritesReadLength(t *testing.T) {
	in := "\tObject var9 = null;\n\t\t\t\t\tif ((-1) != (var9 = var0.read(var4,0,var6))){\n"

	on := fixObjectUsedAsInt(in)
	if !strings.Contains(on, "int var9 = 0;") {
		t.Errorf("ON expected int var9, got:\n%s", on)
	}

}
