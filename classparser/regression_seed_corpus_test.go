package javaclassparser

import (
	"bytes"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
)

func TestIntegerAssertDropsNumberCastIsLoadBearing(t *testing.T) {
	// Keep the historical inventory entry, but retire its unsafe contract:
	// source text cannot license erasing the physical descriptor's Number
	// view. This single-class input lacks the receiver's declaration table.
	// The original-first numeric fixture independently checks actual overload
	// binding, receiver checks and full ABI with complete declarations.
	raw, err := os.ReadFile("testdata/regression/AbstractIntegerAssert.class")
	if err != nil {
		t.Fatal(err)
	}
	result, err := DecompileWithOptions(bytes.Clone(raw), DecompileOptions{
		Mode:   Compatibility,
		Limits: Limits{MaxGraphScans: 10_000_000},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Source, "this.integers.assertIsZero((AssertionInfo)(this.info),(Number)(((Integer)(this.actual)))") {
		t.Fatalf("unresolved class binding lost its descriptor view:\n%s", result.Source)
	}
}

func TestBigDecimalAssertDropsStringCastIsLoadBearing(t *testing.T) {
	assertReviewedAssertjObjectDelegation(t, "AbstractBigDecimalAssert", 9, `new BigDecimal\(\w+\)`)
}

func TestInstantAssertDropsStringParseCastIsLoadBearing(t *testing.T) {
	assertReviewedAssertjObjectDelegation(t, "AbstractInstantAssert", 10, `this\.parse\(\w+\)`)
}

func TestObjectArrayAssertKeepsElementActualIsLoadBearing(t *testing.T) {
	// Retain the inventory entry, but derive the contract from the saved class:
	// all eleven helpers consume Object[] after an actual field CHECKCAST.
	// A missing declaration family cannot authorize choosing a narrower rival.
	// The authored original-first fixture checks the complete family, binary
	// callers, exceptions, array effects and literal data in both modes/profiles.
	raw, err := os.ReadFile("testdata/regression/AbstractObjectArrayAssert.class")
	if err != nil {
		t.Fatal(err)
	}
	original := arrayProducerCheckedInvocations(t, raw)
	for _, op := range arrayFieldViewOperations() {
		tail := "Lorg/assertj/core/api/Condition;)V"
		if op.count == "count" {
			tail = "I" + tail
		}
		if strings.Contains(op.parameters, "Comparator") {
			tail = "Ljava/util/Comparator;)V"
		}
		invocation := "b6:org/assertj/core/internal/ObjectArrays." + op.name + "(Lorg/assertj/core/api/AssertionInfo;[Ljava/lang/Object;" + tail
		found := false
		for _, row := range strings.Split(original, "\n") {
			if at := strings.Index(row, invocation); at >= 0 {
				if !strings.Contains(row[:at], "checkcast:[Ljava/lang/Object;") {
					t.Fatal("original helper lost its physical array check", row)
				}
				found = true
			}
		}
		if !found {
			t.Fatal("saved original helper/descriptor missing", invocation)
		}
	}
	for _, mode := range []DecompileMode{Precision, Compatibility} {
		// This full historical class contains over a hundred method bodies.
		// Give their shared proof budget room; resource-limit tests retain
		// the production defaults. Do not trim unrelated original methods.
		result, err := DecompileWithOptions(bytes.Clone(raw), DecompileOptions{Mode: mode, TargetSourceVersion: 8, Limits: Limits{MaxGraphScans: 100_000_000}})
		if err != nil {
			t.Fatal(err)
		}
		for _, op := range arrayFieldViewOperations() {
			var found string
			for _, line := range strings.Split(result.Source, "\n") {
				if strings.Contains(line, "this.arrays."+op.name+"(") {
					if found != "" {
						t.Fatal("ambiguous historical helper source", op.name)
					}
					found = strings.TrimSpace(line)
				}
			}
			if found == "" || !strings.Contains(found, "(Object[])") || !strings.Contains(found, "this.actual") {
				t.Fatalf("%s lost original checked array view: %s", mode, found)
			}
		}
	}
}

func TestNaturalOrderComparatorUsesCompareToIsLoadBearing(t *testing.T) {
	// Retain the historical inventory entry, but use the actual original
	// invocation graph. The generic receiver proof now restores this factory
	// through its original erasure, rather than replacing it by source spelling.
	// The independent authored factory-spelling fixture checks effects and
	// unchanged binary callers; the generic-factory fixture additionally checks
	// both compiler profiles, complete declarations and all lowering instructions.
	raw, err := os.ReadFile("testdata/regression/NaturalOrderComparator.class")
	if err != nil {
		t.Fatal(err)
	}
	original := arrayProducerCheckedInvocations(t, raw)
	if !strings.Contains(original, "b8:java/util/Comparator.naturalOrder()Ljava/util/Comparator;") ||
		!strings.Contains(original, "b9:java/util/Comparator.compare(Ljava/lang/Object;Ljava/lang/Object;)I") {
		t.Fatal("saved original no longer supplies the factory and interface dispatch", original)
	}
	for _, mode := range []DecompileMode{Precision, Compatibility} {
		result, err := DecompileWithOptions(bytes.Clone(raw), DecompileOptions{Mode: mode, TargetSourceVersion: 8})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(result.Source, ".naturalOrder()") || !strings.Contains(result.Source, ".compare(") || strings.Contains(result.Source, ".compareTo(") {
			t.Fatalf("%s lost the original factory or selected operation:\n%s", mode, result.Source)
		}
	}
}

func TestJoinStreamCtorCastIsLoadBearing(t *testing.T) {
	// Verify the original selected constructor after real recompilation. The
	// former counterfactual disabled typed binding and assumed every original
	// parameter was named var1; neither assumption is a constructor contract.
	testReviewedJoinConstructorContract(t)
}

func TestPreferredAssumptionFlatMapIsLoadBearing(t *testing.T) {
	jar := "org/assertj/assertj-core/3.24.2/assertj-core-3.24.2.jar"
	entry := "org/assertj/core/configuration/PreferredAssumptionException.class"
	raw := originalJarClassForReview(t, jar, "org/assertj/core/configuration/PreferredAssumptionException$1.class")
	assertReviewedRemainingSAMTarget(t, raw, "org/assertj/core/configuration/PreferredAssumptionException$1", "lambda$autoDetectAssumptionExceptionClass$1", "(Ljava/util/Optional;)Ljava/util/stream/Stream;", "(Ljava/lang/Object;)Ljava/lang/Object;", "(Ljava/util/Optional;)Ljava/util/stream/Stream;")
	object, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	cp := NewConstantPoolWithConstant(&object.ConstantPool)
	found := false
	for _, method := range object.Methods {
		if cp.GetUtf8(int(method.NameIndex)).Value != "autoDetectAssumptionExceptionClass" {
			continue
		}
		for _, attr := range method.Attributes {
			if code, ok := attr.(*CodeAttribute); ok {
				assertReviewedOpcode(t, code, 40, 185)
				found = true
			}
		}
	}
	if !found {
		t.Fatal("original flatMap path missing")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	fs, err := NewJarFSFromLocal(home + "/.m2/repository/" + jar)
	if err != nil {
		t.Fatal(err)
	}
	data, err := fs.ReadFile(entry)
	fs.Close()
	if err != nil {
		t.Fatal(err)
	}
	source := string(data)
	carrier := requireReviewedPattern(t, source, `Function\s+(\w+)\s*=\s*\(Function\)\s*\(\(Function<Optional,\s*Stream>\)`)[1]
	requireReviewedPattern(t, source, `\.map\(\(Function\)[^;]*Function<Class,\s*Stream>[^;]*Stream::of[^;]*\.orElse\(\(Object\)\(Stream\.empty\(\)\)\)`)
	if !strings.Contains(source, ".flatMap("+carrier+").findFirst()") || !strings.Contains(source, "AUTO_DETECT((String)(null)) {") {
		t.Fatal("optional stream SAM carrier or original enum override detached")
	}
}

func TestMapsClonePreservesDeclaredException(t *testing.T) {
	raw, _, _ := reviewedFixtureMethod(t, "testdata/regression/Maps.class", "clone", "(Ljava/util/Map;)Ljava/util/Map;")
	assertReviewedSources(t, raw, func(source string) {
		requireReviewedPattern(t, source, `private static <K, V> Map<K, V> clone\(Map<K, V> \w+\) throws NoSuchMethodException \{`)
	})
}

func TestAssumptionsGetConstructorCatchesNSMEIsLoadBearing(t *testing.T) {
	// The four types share one original handler PC. Its membership must be
	// derived from the exception table even when the source workaround is off.
	raw, err := os.ReadFile("testdata/regression/Assumptions.class")
	if err != nil {
		t.Fatal(err)
	}
	assertReviewedHandlerMultiplicity(t, raw)
}

func TestUnsafeAccessStaticInitIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/UnsafeAccess.class",
		"UNSAFE = load(\"theUnsafe\",\"THE_ONE\");",
	)
}

func TestAbstractLinkedDequeIteratorIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/AbstractLinkedDeque$1.class",
		"this.this$0.getNext(this.cursor)",
	)
}

func TestT19LocalAsyncCacheCallTargetIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/LocalAsyncCache.class",
		"BiFunction<? super K, Executor, CompletableFuture<V>> var5 =",
		// With original class formal parameters available, disabling the poly
		// target leaves an erased interface local, rather than invented concrete
		// type arguments. The ON target contract is unchanged.
	)
}

func TestLocalLoadingCacheLoadAllIsLoadBearing(t *testing.T) {

	path := "testdata/regression/LocalLoadingCache.class"
	desc := "(Lcom/github/benmanes/caffeine/cache/CacheLoader;)Ljava/util/function/Function;"
	raw, _, _ := reviewedFixtureMethod(t, path, "newBulkMappingFunction", desc)
	assertReviewedTypeVarMethod(t, raw, "newBulkMappingFunction", desc, "<K:Ljava/lang/Object;V:Ljava/lang/Object;>(Lcom/github/benmanes/caffeine/cache/CacheLoader<-TK;TV;>;)Ljava/util/function/Function<Ljava/lang/Iterable<+TK;>;Ljava/util/Map<TK;TV;>;>;")
	assertReviewedTypeVarInvoke(t, path, "lambda$newBulkMappingFunction$3", "(Lcom/github/benmanes/caffeine/cache/CacheLoader;Ljava/lang/Iterable;)Ljava/util/Map;", 2, 185, "com/github/benmanes/caffeine/cache/CacheLoader", "loadAll", "(Ljava/lang/Iterable;)Ljava/util/Map;")
	assertReviewedSeedSAM(t, raw, "(Ljava/lang/Object;)Ljava/lang/Object;", "(Ljava/lang/Iterable;)Ljava/util/Map;")
	reviewedSeedSources(t, path, false, func(source string) {
		body := reviewedSourceMethod(t, source, `newBulkMappingFunction\(CacheLoader<\? super K, V> [^)]*\)`)
		carrier := reviewedFunctionalCarrier(t, body, "Function<Iterable<? extends K>, Map<K, V>>", "(Function) ((Function<Iterable, Map>)")
		mapped := requireReviewedPattern(t, body, `Map\s+(\w+)\s*=\s*\w+\.loadAll\(\w+\);`)[1]
		if !strings.Contains(body, "return "+mapped+";") {
			t.Fatal("bulk callback changed map result identity")
		}

		if !strings.Contains(body, "return "+carrier+";") {
			t.Fatal("lost typed bulk callback return")
		}
	})
}

func TestBoundedLocalCachePutVar6InitIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/BoundedLocalCache.class",
		"Node var6 = null;",
	)
}

func TestCollections4MultiValueMapClassCastIsLoadBearing(t *testing.T) {

	path := "testdata/regression/MultiValueMap.class"
	desc := "(Ljava/util/Map;)Lorg/apache/commons/collections4/map/MultiValueMap;"
	raw, _, _ := reviewedFixtureMethod(t, path, "multiValueMap", desc)
	assertReviewedTypeVarMethod(t, raw, "multiValueMap", desc, "<K:Ljava/lang/Object;V:Ljava/lang/Object;>(Ljava/util/Map<TK;-Ljava/util/Collection<TV;>;>;)Lorg/apache/commons/collections4/map/MultiValueMap<TK;TV;>;")
	target := "(Ljava/util/Map;Ljava/lang/Class;)Lorg/apache/commons/collections4/map/MultiValueMap;"
	assertReviewedTypeVarMethod(t, raw, "multiValueMap", target, "<K:Ljava/lang/Object;V:Ljava/lang/Object;C::Ljava/util/Collection<TV;>;>(Ljava/util/Map<TK;-TC;>;Ljava/lang/Class<TC;>;)Lorg/apache/commons/collections4/map/MultiValueMap<TK;TV;>;")
	assertReviewedTypeVarInvoke(t, path, "multiValueMap", desc, 3, 184, "org/apache/commons/collections4/map/MultiValueMap", "multiValueMap", target)
	reviewedSeedSources(t, path, false, func(source string) {
		body := reviewedSourceMethod(t, source, `multiValueMap\(Map<K, \? super Collection<V>> [^)]*\)`)
		compact := compactReviewedGenericSource(body)
		if !strings.Contains(compact, "multiValueMap((Map)(") || !strings.Contains(compact, ",(Class)(ArrayList.class))") || !strings.Contains(compact, "(MultiValueMap<K,V>)(MultiValueMap)") {
			t.Fatal("lost original erased Map/Class factory tuple or generic result view: " + body)
		}
	})
}

// The former OFF expectation synthesized a RuntimeException which does not
// occur in this member. Both original switch defaults reach ICONST_0/IRETURN.
// TestAdversarialSiblingSwitchDefaultEqualityIdentityRoundTrip independently
// checks fallthrough effects, unchanged receiver fields and thrown identity.
func TestCollections4Flat3MapContainsValueDefaultIsLoadBearing(t *testing.T) {
	const path = "testdata/regression/Flat3Map.class"
	const descriptor = "(Ljava/lang/Object;)Z"
	raw, code, _ := reviewedFixtureMethod(t, path, "containsValue", descriptor)
	decoder := core.NewDecompiler(code.Code, nil)
	if err := decoder.ParseOpcode(); err != nil {
		t.Fatal(err)
	}
	for _, sw := range []struct {
		pc       uint16
		fallback int32
		targets  [3]int32
	}{{24, 79, [3]int32{70, 61, 52}}, {86, 151, [3]int32{138, 125, 112}}} {
		op := decoder.OpcodeByPC(sw.pc)
		if op == nil || op.Instr.OpCode != core.OP_TABLESWITCH || op.SwitchDefaultOffset != sw.fallback || op.SwitchJmpCase.Len() != 3 {
			t.Fatal("original size switch/default tuple changed")
		}
		for key, target := range sw.targets {
			actual, ok := op.SwitchJmpCase.Get(key + 1)
			if !ok || actual != target {
				t.Fatal("original case fallthrough entry changed")
			}
		}
	}
	assertReviewedOpcode(t, code, 79, core.OP_GOTO, 0, 72)
	assertReviewedOpcode(t, code, 151, core.OP_ICONST_0)
	assertReviewedOpcode(t, code, 152, core.OP_IRETURN)
	for _, op := range decoder.Opcodes() {
		if op.Instr.OpCode == core.OP_NEW || op.Instr.OpCode == core.OP_ATHROW {
			t.Fatal("original member now allocates or throws; review default contract again")
		}
	}
	for _, pc := range []uint16{117, 130, 143} {
		assertReviewedTypeVarInvoke(t, path, "containsValue", descriptor, pc, core.OP_INVOKEVIRTUAL, "java/lang/Object", "equals", descriptor)
	}
	assertReviewedTypeVarInvoke(t, path, "containsValue", descriptor, 12, core.OP_INVOKEVIRTUAL, "org/apache/commons/collections4/map/AbstractHashedMap", "containsValue", descriptor)
	assertReviewedSources(t, raw, func(source string) {
		body := reviewedSourceMethod(t, source, `public boolean containsValue\(Object (\w+)\)`)
		needle := requireReviewedPattern(t, body, `public boolean containsValue\(Object (\w+)\)`)[1]
		if strings.Contains(body, "throw ") || strings.Contains(body, "new RuntimeException") {
			t.Fatalf("invented exceptional default:\n%s", body)
		}
		starts := regexp.MustCompile(`switch\s*\(this\.size\)\s*\{`).FindAllStringIndex(body, -1)
		if len(starts) != 2 {
			t.Fatalf("original two size switches lost:\n%s", body)
		}
		for index, span := range starts {
			open := span[1] - 1
			close := javaMatchBrace(body, open)
			if close < 0 {
				t.Fatal("unclosed size switch")
			}
			sw := body[open+1 : close]
			requireReviewedPattern(t, sw, `default:\s*return false;`)
			positions := make([]int, 3)
			for slot := 1; slot <= 3; slot++ {
				label := []string{"", "1", "2", "3"}[slot]
				marker := "case " + label + ":"
				positions[slot-1] = strings.Index(sw, marker)
				if positions[slot-1] < 0 {
					t.Fatal("original size case lost")
				}
				next := len(sw)
				if slot > 1 {
					next = strings.Index(sw, "case "+[]string{"", "1", "2"}[slot-1]+":")
				}
				arm := sw[positions[slot-1]:next]
				if index == 0 {
					requireReviewedPattern(t, arm, `this\.value`+label+`\)\s*==\s*\(null\)`)
				} else {
					requireReviewedPattern(t, arm, regexp.QuoteMeta(needle)+`\.equals\(this\.value`+label+`\)`)
				}
				requireReviewedPattern(t, arm, `return true;`)
				if slot > 1 && strings.Contains(arm, "break;") {
					t.Fatal("original equality fallthrough became break")
				}
			}
			if !(positions[2] < positions[1] && positions[1] < positions[0]) {
				t.Fatal("original reverse case evaluation order changed")
			}
		}
		requireReviewedPattern(t, body, `return this\.delegateMap\.containsValue\(`+regexp.QuoteMeta(needle)+`\);`)
	})
}

func TestWildcardFileFilterThisFirstIsLoadBearing(t *testing.T) {
	// javap identifies seven same-owner invokespecial <init> delegations.
	// Every emitted delegation must precede declarations; the String constructor
	// also retains requireWildcards inside the delegated array argument.
	assertReviewedConstructorDelegations(t, "testdata/regression/WildcardFileFilter.class", "WildcardFileFilter", 7,
		"this(IOCase.SENSITIVE,new String[]{", "requireWildcards")
}

func TestZipMethodEnumCtorIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/ZipMethod.class",
		"this(-1);",
	)
}

func TestDumpArchiveInputStreamQueueIsLoadBearing(t *testing.T) {

	path := "testdata/regression/DumpArchiveInputStream.class"
	desc := "(Ljava/io/InputStream;Ljava/lang/String;)V"
	raw, _, _ := reviewedFixtureMethod(t, path, "<init>", desc)
	assertReviewedGenericField(t, raw, "queue", "Ljava/util/Queue;", "Ljava/util/Queue<Lorg/apache/commons/compress/archivers/dump/DumpArchiveEntry;>;")
	assertReviewedTypeVarInvoke(t, path, "<init>", desc, 196, 183, "java/util/PriorityQueue", "<init>", "(ILjava/util/Comparator;)V")
	assertReviewedSeedSAM(t, raw, "(Ljava/lang/Object;Ljava/lang/Object;)I", "(Lorg/apache/commons/compress/archivers/dump/DumpArchiveEntry;Lorg/apache/commons/compress/archivers/dump/DumpArchiveEntry;)I")
	reviewedOriginalFamilySources(t, raw, "org/apache/commons/commons-compress/1.26.2/commons-compress-1.26.2.jar", func(source string) {
		carrier := reviewedFunctionalCarrier(t, source, "Comparator<DumpArchiveEntry>", "(l0, l1) ->")
		if !strings.Contains(compactReviewedGenericSource(source), "this.queue=newPriorityQueue(10,"+carrier+");") {
			t.Fatal("lost typed queue comparator binding")
		}
		if !strings.Contains(source, "l0.getOriginalName()") || !strings.Contains(source, "l1.getOriginalName()") {
			t.Fatal("lost comparator input checks and reads")
		}
	})
}

func TestZipArchiveEntryMergeExtraFieldsIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/ZipArchiveEntry.class",
		"var7 = this.getExtraField(var6.getHeaderId());",
	)
}

func TestZipFileOpenZipChannelIsLoadBearing(t *testing.T) {

	path := "testdata/regression/ZipFile.class"
	desc := "(Ljava/nio/file/Path;J[Ljava/nio/file/OpenOption;)Ljava/nio/channels/SeekableByteChannel;"
	raw, _, _ := reviewedFixtureMethod(t, path, "openZipChannel", desc)
	assertReviewedTypeVarMethod(t, raw, "openZipChannel", desc, "")
	assertReviewedTypeVarInvoke(t, path, "openZipChannel", desc, 119, 184, "java/nio/ByteBuffer", "allocate", "(I)Ljava/nio/ByteBuffer;")
	reviewedSeedSources(t, path, false, func(source string) {
		body := reviewedSourceMethod(t, source, `openZipChannel\(Path [^)]*\)`)
		match := requireReviewedPattern(t, body, `(\w+)\s*=\s*ByteBuffer\.allocate\(2\);`)
		local := regexp.QuoteMeta(match[1])
		requireReviewedPattern(t, body, `ByteBuffer\s+`+local+`\s*(?:=|;)`)
		requireReviewedPattern(t, body, `ByteBuffer\.allocate\(2\);\s*`+local+`\.order\(ByteOrder\.LITTLE_ENDIAN\);\s*[\w.]*readFully\([^;\n]*,\s*`+local+`\);\s*`+local+`\.flip\(\);[^;\n]*\n[^;\n]*`+local+`\.getShort\(\)`)
		collection := requireReviewedPattern(t, body, `ArrayList\s+(\w+)\s*=\s*new ArrayList\(\);`)[1]
		if collection == local {
			t.Fatal("incompatible collection/buffer local slots merged")
		}
	})
}

func TestSevenZFileIntegerLongValueIsLoadBearing(t *testing.T) {

	path := "testdata/regression/SevenZFile.class"
	desc := "(Ljava/nio/ByteBuffer;Lorg/apache/commons/compress/archivers/sevenz/SevenZFile$ArchiveStatistics;)V"
	raw, _, _ := reviewedFixtureMethod(t, path, "sanityCheckSubStreamsInfo", desc)
	assertReviewedTypeVarMethod(t, raw, "sanityCheckSubStreamsInfo", desc, "")
	assertReviewedTypeVarInvoke(t, path, "sanityCheckSubStreamsInfo", desc, 72, 185, "java/util/stream/Stream", "mapToLong", "(Ljava/util/function/ToLongFunction;)Ljava/util/stream/LongStream;")
	assertReviewedSeedSAM(t, raw, "(Ljava/lang/Object;)J", "(Ljava/lang/Integer;)J")
	reviewedSeedSources(t, path, false, func(source string) {
		body := reviewedSourceMethod(t, source, `sanityCheckSubStreamsInfo\(ByteBuffer [^)]*\)`)
		if !strings.Contains(compactReviewedGenericSource(body), ".mapToLong((ToLongFunction)(((ToLongFunction<Integer>)(Integer::longValue)))).sum()") {
			t.Fatal("lost instantiated Integer SAM check before unboxing: " + body)
		}
	})
}

func TestBandSetForEachIsLoadBearing(t *testing.T) {

	path := "testdata/regression/BandSet.class"
	desc := "(Ljava/lang/String;[ILorg/apache/commons/compress/harmony/pack200/BHSDCodec;Lorg/apache/commons/compress/harmony/pack200/BandSet$BandData;Lorg/apache/commons/compress/harmony/pack200/BandSet$BandAnalysisResults;)V"
	raw, _, _ := reviewedFixtureMethod(t, path, "encodeWithPopulationCodec", desc)
	assertReviewedTypeVarMethod(t, raw, "encodeWithPopulationCodec", desc, "")
	assertReviewedTypeVarInvoke(t, path, "encodeWithPopulationCodec", desc, 34, 185, "java/util/Map", "forEach", "(Ljava/util/function/BiConsumer;)V")
	assertReviewedSeedSAM(t, raw, "(Ljava/lang/Object;Ljava/lang/Object;)V", "(Ljava/lang/Integer;Ljava/lang/Integer;)V")
	reviewedSeedSources(t, path, false, func(source string) {
		body := reviewedSourceMethod(t, source, `encodeWithPopulationCodec\(String [^)]*\)`)
		carrier := reviewedFunctionalCarrier(t, body, "BiConsumer<Integer, Integer>", "(Integer l0, Integer l1) ->")
		requireReviewedPattern(t, body, `\w+\.forEach\(`+carrier+`\);`)
		if !strings.Contains(body, "l1.intValue()") || !strings.Contains(body, ".add(l0)") {
			t.Fatal("lost integer callback consumption")
		}
	})
}

func TestIcBandsSortIsLoadBearing(t *testing.T) {

	path := "testdata/regression/IcBands.class"
	desc := "(Ljava/lang/String;Lorg/apache/commons/compress/harmony/unpack200/bytecode/ClassConstantPool;)[Lorg/apache/commons/compress/harmony/unpack200/IcTuple;"
	raw, _, _ := reviewedFixtureMethod(t, path, "getRelevantIcTuples", desc)
	assertReviewedTypeVarMethod(t, raw, "getRelevantIcTuples", desc, "")
	assertReviewedTypeVarInvoke(t, path, "getRelevantIcTuples", desc, 389, 185, "java/util/List", "sort", "(Ljava/util/Comparator;)V")
	assertReviewedSeedSAM(t, raw, "(Ljava/lang/Object;Ljava/lang/Object;)I", "(Lorg/apache/commons/compress/harmony/unpack200/IcTuple;Lorg/apache/commons/compress/harmony/unpack200/IcTuple;)I")
	reviewedSeedSources(t, path, false, func(source string) {
		body := reviewedSourceMethod(t, source, `getRelevantIcTuples\(String [^)]*\)`)
		carrier := reviewedFunctionalCarrier(t, body, "Comparator<IcTuple>", "(l0, l1) ->")
		requireReviewedPattern(t, body, `\w+\.sort\(`+carrier+`\);`)
		if !strings.Contains(body, "l0.getTupleIndex()") || !strings.Contains(body, "l1.getTupleIndex()") {
			t.Fatal("lost comparator tuple reads")
		}
	})
}

func TestAES256OptionsCipherInitIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/AES256Options.class",
		"this.cipher = Cipher.getInstance(\"AES/CBC/NoPadding\");",
	)
}

func TestFreemarkerBooleanZeroIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/BeansWrapper.class",
		"boolean var8 = false;",
	)
}

func TestFreemarkerIntBareIfIsLoadBearing(t *testing.T) {
	path := "testdata/regression/UnifiedCall.class"
	_, code, _ := reviewedFixtureMethod(t, path, "dump", "(Z)Ljava/lang/String;")
	assertReviewedOpcode(t, code, 63, 3)
	assertReviewedOpcode(t, code, 64, 54, 4)
	assertReviewedOpcode(t, code, 96, 21, 4)
	assertReviewedOpcode(t, code, 98, 153)
	assertReviewedOpcode(t, code, 125, 132, 4, 1)
	reviewedSeedSources(t, path, false, func(source string) {
		body := reviewedSourceMethod(t, source, `String\s+dump\(boolean`)
		counter := requireReviewedPattern(t, body, `if\s*\(\((\w+)\)\s*!=\s*\(0\)\)\{\s*\w+\.append\(\(char\)\(44\)\);`)[1]
		requireReviewedPattern(t, body, `int\s+`+counter+`\s*(?:=|;)`)
		requireReviewedPattern(t, body, `\b`+counter+`\s*=\s*0;`)
		requireReviewedPattern(t, body, `\.get\(`+counter+`\)`)
		requireReviewedPattern(t, body, `\b`+counter+`\+\+\s*[;)]`)
	})
}

func TestFreemarkerTemplateCtorThisFirstIsLoadBearing(t *testing.T) {
	// Eight original constructor delegations (excluding getPlainTextTemplate
	// allocation), independently confirmed with javap; local IDs are not ABI.
	assertReviewedConstructorDelegations(t, "testdata/regression/Template.class", "Template", 8,
		"this.setEncoding(", "this.getParserConfiguration()")
}

// Constructor invocation precedes inert declarations in the core, independently
// of the legacy FreeMarker source reconstruction switch.
func TestFreemarkerFMParserPreservesConstructorOrder(t *testing.T) {
	// Eight constructor delegations (excluding the createExpressionParser
	// factory's ordinary allocation), with original post-delegation validation.
	assertReviewedConstructorDelegations(t, "testdata/regression/FMParser.class", "FMParser", 8,
		"NullArgumentException.check(var4);")
}

// Assignment operands must be parenthesized before instanceof in both policies.
func TestFreemarkerIsoBIPreservesAssignmentPrecedence(t *testing.T) {
	assertDecompileBothPreserve(t, "testdata/regression/BuiltInsForDates$iso_BI$Result.class",
		"if ((var4 = ((AdapterTemplateModel)(var2)).getAdaptedObject(TimeZone.class)) instanceof TimeZone){")
}

func TestFreemarkerUnknownSettingSuperIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/Configurable$UnknownSettingException.class",
		"super(var1,new Object[]{\"Unknown FreeMarker configuration setting: \"",
	)
}

func TestFreemarkerLineTableReadIntIsLoadBearing(t *testing.T) {
	path := "testdata/regression/LineTableBuilder.class"
	_, code, object := reviewedFixtureMethod(t, path, "read", "()I")
	assertReviewedTypeVarInvoke(t, path, "read", "()I", 4, 182, "java/io/Reader", "read", "()I")
	assertReviewedTypeVarInvoke(t, path, "read", "()I", 10, 183, "freemarker/template/Template$LineTableBuilder", "handleChar", "(I)V")
	assertReviewedTypeVarInvoke(t, path, "read", "()I", 18, 183, "freemarker/template/Template$LineTableBuilder", "rememberException", "(Ljava/lang/Exception;)Ljava/io/IOException;")
	assertReviewedOpcode(t, code, 7, 60)
	assertReviewedOpcode(t, code, 13, 27)
	assertReviewedOpcode(t, code, 14, 172)
	assertReviewedOpcode(t, code, 21, 191)
	cp := NewConstantPoolWithConstant(&object.ConstantPool)
	if len(code.ExceptionTable) != 1 || code.ExceptionTable[0].StartPc != 0 || code.ExceptionTable[0].EndPc != 14 || code.ExceptionTable[0].HandlerPc != 15 || cp.GetClassName(int(code.ExceptionTable[0].CatchType)) != "java/lang/Exception" {
		t.Fatal("read/handle exception domain changed")
	}
	reviewedSeedSources(t, path, false, func(source string) {
		body := reviewedSourceMethod(t, source, `public\s+int\s+read\(\)`)
		// The sole successful store at PC7 dominates the PC13 load and PC14
		// IRETURN. A primitive local return cannot throw; moving its lexical
		// position into the try does not widen any effect's handler domain.
		// The failed read/handle path terminates at the original ATHROW PC21.
		result := requireReviewedPattern(t, body, `try\{\s*(?:int\s+)?(\w+)\s*=\s*this\.in\.read\(\);`)[1]
		name := regexp.QuoteMeta(result)
		requireReviewedPattern(t, body, `try\{\s*(?:int\s+)?`+name+`\s*=\s*this\.in\.read\(\);\s*this\.handleChar\(`+name+`\);\s*(?:return\s+`+name+`;\s*)?\}catch\(Exception\s+\w+\)\{`)
		caught := requireReviewedPattern(t, body, `catch\(Exception\s+(\w+)\)\{`)[1]
		requireReviewedPattern(t, body, `catch\(Exception\s+`+regexp.QuoteMeta(caught)+`\)\{\s*throw this\.rememberException\(`+regexp.QuoteMeta(caught)+`\);\s*\}\s*(?:return\s+`+name+`;\s*)?\}$`)
		if strings.Count(body, "return "+result+";") != 1 {
			t.Fatal("successful read must return the same stored result exactly once")
		}
	})
	// Trusted authored methods use the same exception-producing domains and
	// terminal remembering path; the original JVM is the identity oracle.
	roundTripGenericFlowUnits(t, "ReadBoundaryDriver", `import java.io.*;import java.lang.reflect.*;
class ReadBoundaryState{static String trace="";static int mode,handleMode,value;static final IOException io=new IOException("identity");static final RuntimeException runtime=new IllegalStateException("identity");static final Error error=new AssertionError("identity");static final Exception checked=new Exception("identity");static <E extends Throwable>void sneaky(Throwable failure)throws E{throw (E)failure;}}
class ReadBoundaryReader extends Reader{public int read()throws IOException{ReadBoundaryState.trace+="R";switch(ReadBoundaryState.mode){case 1:throw ReadBoundaryState.io;case 2:throw ReadBoundaryState.runtime;case 3:throw ReadBoundaryState.error;case 4:ReadBoundaryState.<RuntimeException>sneaky(ReadBoundaryState.checked);}return ReadBoundaryState.value;}public int read(char[]a,int b,int c)throws IOException{return read();}public void close(){}}
class ReadBoundaryConsumer{final Reader in;ReadBoundaryConsumer(Reader in){this.in=in;}int read()throws IOException{try{int result=in.read();handleChar(result);return result;}catch(Exception failure){throw rememberException(failure);}}private void handleChar(int result){ReadBoundaryState.trace+="H";if(ReadBoundaryState.handleMode==1)throw ReadBoundaryState.runtime;if(ReadBoundaryState.handleMode==2)throw ReadBoundaryState.error;}private IOException rememberException(Exception failure){ReadBoundaryState.trace+="E";if(failure instanceof IOException)return(IOException)failure;if(failure instanceof RuntimeException)throw(RuntimeException)failure;throw new UndeclaredThrowableException(failure);}}
public class ReadBoundaryDriver{public static void main(String[]args){ReadBoundaryConsumer consumer=new ReadBoundaryConsumer(new ReadBoundaryReader());for(int value:new int[]{-1,0,127,65535})for(int mode=0;mode<5;mode++)for(int handle=0;handle<3;handle++){ReadBoundaryState.value=value;ReadBoundaryState.mode=mode;ReadBoundaryState.handleMode=handle;ReadBoundaryState.trace="";try{System.out.println(consumer.read()+":"+ReadBoundaryState.trace);}catch(Throwable failure){System.out.println((failure==ReadBoundaryState.io)+":"+(failure==ReadBoundaryState.runtime)+":"+(failure==ReadBoundaryState.error)+":"+(failure.getCause()==ReadBoundaryState.checked)+":"+ReadBoundaryState.trace);}}}}
`, nil, []string{"ReadBoundaryConsumer"}, Precision, Compatibility, "legacy")
}

func TestFreemarkerInfiniteDoWhileThrowIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/FMParserTokenManager.class",
		"} while (true);\n\t}",
	)
}

func TestFreemarkerNfaLoopBreakIsLoadBearing(t *testing.T) {
	assertDecompileBothPreserve(t, "testdata/regression/FMParserTokenManager.class",
		"if ((var4) == (var3)){\n\t\t\t\t\t\tbreak LOOP_1;", "break LOOP_2;", "this.jjstateSet[this.jjnewStateCnt++]")
}

func TestFreemarkerParserLoopExitIsLoadBearing(t *testing.T) {
	assertDecompileBothPreserve(t, "testdata/regression/FMParser.class",
		"LOOP_1:", "break LOOP_1;", "this.jj_la1[0] = this.jj_gen;", "return var1;",
		"case 153:\n\t\t\t\tswitch (")
}

func TestFreemarkerTruncateStaticInitIsLoadBearing(t *testing.T) {
	path := "testdata/regression/DefaultTruncateBuiltinAlgorithm.class"
	_, code, object := reviewedFixtureMethod(t, path, "<clinit>", "()V")
	assertReviewedTypeVarInvoke(t, path, "<clinit>", "()V", 5, 182, "freemarker/core/HTMLOutputFormat", "fromMarkup", "(Ljava/lang/String;)Lfreemarker/core/CommonTemplateMarkupOutputModel;")
	assertReviewedOpcode(t, code, 11, 179)
	assertReviewedOpcode(t, code, 27, 187)
	assertReviewedOpcode(t, code, 43, 187)
	if len(code.ExceptionTable) != 1 {
		t.Fatal("original initialization domains changed")
	}
	handler := code.ExceptionTable[0]
	cp := NewConstantPoolWithConstant(&object.ConstantPool)
	if handler.StartPc != 0 || handler.EndPc != 14 || handler.HandlerPc != 17 || cp.GetClassName(int(handler.CatchType)) != "freemarker/template/TemplateModelException" {
		t.Fatal("markup initialization handler boundary changed")
	}
	reviewedSeedSources(t, path, false, func(source string) {
		if !strings.Contains(source, "public static final TemplateHTMLOutputModel STANDARD_M_TERMINATOR;") {
			t.Fatal("checked initializer left field declaration")
		}
		body := reviewedControlBody(t, source, `static\s*\{`)
		compact := compactReviewedGenericSource(body)
		value := `[^;]*HTMLOutputFormat\.INSTANCE\.fromMarkup\("(?:\\.|[^"\\])*"\)\)*;`
		if !regexp.MustCompile(`^static\{try\{STANDARD_M_TERMINATOR=` + value).MatchString(compact) {
			local := requireReviewedPattern(t, compact, `^static\{try\{TemplateHTMLOutputModel(\w+)=`+value)[1]
			requireReviewedPattern(t, compact, `;STANDARD_M_TERMINATOR=`+regexp.QuoteMeta(local)+`;\}catch`)
		}
		requireReviewedPattern(t, compact, `;\}catch\(TemplateModelException\w+\)\{thrownewIllegalStateException\([^;]*;\}ASCII_INSTANCE=newDefaultTruncateBuiltinAlgorithm\([^;]*STANDARD_M_TERMINATOR[^;]*;UNICODE_INSTANCE=newDefaultTruncateBuiltinAlgorithm\([^;]*STANDARD_M_TERMINATOR[^;]*;\}`)
	})
}

func TestFreemarkerBuilderCallCheckedExceptionsIsLoadBearing(t *testing.T) {
	// Original handler membership (including nested wrapper handlers) is the
	// contract. Reuse of a catch local number is a printer choice.
	raw, err := os.ReadFile("testdata/regression/BuilderCallExpression.class")
	if err != nil {
		t.Fatal(err)
	}
	assertReviewedHandlerMultiplicity(t, raw)
	assertDecompileBothPreserve(t, "testdata/regression/BuilderCallExpression.class",
		"return ClassUtil.forName(this.className).newInstance();")
}

func TestFreemarkerDebuggerServerPasswordInitIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/DebuggerServer.class",
		"this.password = SecurityUtilities.getSystemProperty(\"freemarker.debug.password\",\"\").getBytes(\"UTF-8\");",
	)
}

func TestFreemarkerRmiDebuggerServiceCtorInitIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/RmiDebuggerService.class",
		"this.debugger = new RmiDebuggerImpl(this);",
	)
}

func TestFreemarkerNodeListModelGetReturnIsLoadBearing(t *testing.T) {
	assertDecompileBothPreserve(t, "testdata/regression/NodeListModel.class",
		"var3 = NAMED_CHILDREN_OP;", "evaluateElementOperation(var2,this.nodes)", "return createNodeListModel(var5_1,this.namespaces);")
}

func TestFreemarkerRhinoWrapperStaticInitIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/RhinoWrapper.class",
		"UNDEFINED_INSTANCE = AccessController.doPrivileged((PrivilegedExceptionAction)(new RhinoWrapper$1()));",
	)
}

func TestHttpclientBrowserCompatSpecSuperArrayIsLoadBearing(t *testing.T) {
	path := "testdata/regression/BrowserCompatSpec.class"
	descriptor := "([Ljava/lang/String;Lorg/apache/http/impl/cookie/BrowserCompatSpecFactory$SecurityLevel;)V"
	raw, code, _ := reviewedFixtureMethod(t, path, "<init>", descriptor)
	assertReviewedOpcode(t, code, 1, core.OP_BIPUSH, 7)
	assertReviewedOpcode(t, code, 3, core.OP_ANEWARRAY)
	assertReviewedOpcode(t, code, 6, core.OP_DUP)
	for _, pc := range []uint16{15, 25, 52, 62, 72, 82, 110} {
		assertReviewedOpcode(t, code, pc, core.OP_AASTORE)
	}
	assertReviewedTypeVarInvoke(t, path, "<init>", descriptor, 111, core.OP_INVOKESPECIAL, "org/apache/http/impl/cookie/CookieSpecBase", "<init>", "([Lorg/apache/http/cookie/CommonCookieAttributeHandler;)V")
	resolver := reviewedBrowserDelegationMetadata(t)
	source, err := DecompileWithResolver(raw, resolver)
	if err != nil {
		t.Fatal(err)
	}
	declaration := `public\s+BrowserCompatSpec\(String\[\]\s+\w+,\s*BrowserCompatSpecFactory\$SecurityLevel\s+\w+\)`
	body := reviewedControlBody(t, source, declaration)
	owned := `new BasicPathHandler\(\)\s*/\*jdec-owned-anonymous-ordinal:1:org/apache/http/impl/cookie/BrowserCompatSpec\*/\s*\{\s*public void validate\([^)]*\) throws MalformedCookieException \{\s*\}\s*\}`
	pattern := `\)\s*\{\s*super\(new CommonCookieAttributeHandler\[\]\{new BrowserCompatVersionAttributeHandler\(\),\s*new BasicDomainHandler\(\),[^;]*?(?:new BrowserCompatSpec\$1\(\)|` + owned + `)[^;]*new BasicPathHandler\(\)[^;]*,\s*new BasicMaxAgeHandler\(\),\s*new BasicSecureHandler\(\),\s*new BasicCommentHandler\(\),\s*new BasicExpiresHandler\([^;]*\.clone\(\)[^;]*DEFAULT_DATE_PATTERNS[^;]*\}\);\s*\}`
	requireReviewedPattern(t, body, pattern)
	if strings.Count(body, "super(") != 1 || strings.Contains(body, "Object[]") {
		t.Fatal("delegation or runtime array component changed")
	}
	missing := func(name string) ([]byte, bool) {
		if name == "org/apache/http/impl/cookie/BasicPathHandler" {
			return nil, false
		}
		return resolver(name)
	}
	source, err = DecompileWithResolver(raw, missing)
	if err != nil {
		t.Fatal(err)
	}
	body = reviewedControlBody(t, source, declaration)
	if strings.Contains(body, "super(new CommonCookieAttributeHandler[]{") || !strings.Contains(body, "new CommonCookieAttributeHandler[7]") {
		t.Fatal("missing parent proof guessed a folded initializer")
	}
}

// The structured switch now retains the shared continuation and its actual
// returns. No guessed return before the catch is required (A15 semantic family).
func TestHttpclientAuthenticatorContinuationRetired(t *testing.T) {
	raw, err := os.ReadFile("testdata/regression/HttpAuthenticator.class")
	if err != nil {
		t.Fatal(err)
	}
	src, err := Decompile(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"var3.select(var6,var1,var2,var5)", "var7.processChallenge(var8)", "var4.update(var8_1)", "return true;", "return false;"} {
		if !strings.Contains(src, want) {
			t.Errorf("missing real control flow %s", want)
		}
	}
	if strings.Contains(src, "Decompilation failed") {
		t.Fatal("stub hid failure")
	}
}

func TestJavassistExprEditorDoitFlagIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/ExprEditor.class",
		"boolean var6 = false;",
	)
}

// The semantic assignment target retains Token without the legacy Object repair.
func TestJavassistLexTokenPreservesCoreDeclaration(t *testing.T) {
	reviewedSeedSources(t, "testdata/regression/Lex.class", false, func(source string) {
		local := requireReviewedPattern(t, source, `this\.currentToken\s*=\s*(\w+)\s*=\s*this\.lookAheadTokens;\s*return\s+\w+\.tokenId;`)[1]
		name := regexp.QuoteMeta(local)
		requireReviewedPattern(t, source, `Token\s+`+name+`\s*(?:=\s*null)?;[^}]*this\.currentToken\s*=\s*`+name+`\s*=\s*this\.lookAheadTokens;\s*return\s+`+name+`\.tokenId;`)
	})
}

func TestJavassistMemberResolverIteratorIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/MemberResolver.class")
	if err != nil {
		t.Fatalf("read seed: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("ON: %v", err)
	}
	if strings.Contains(on, "var9.notmatch") {
		t.Errorf("ON still var9.notmatch:\n%s", on)
	}

}

func TestJedisRemainingCatchRedeclareIsLoadBearing(t *testing.T) {
	assertReviewedConnectionCatchBinding(t)
}

func clipForTest(s, needle string) string {
	i := strings.Index(s, needle)
	if i < 0 {
		if len(s) > 800 {
			return s[:800]
		}
		return s
	}
	a := i - 120
	if a < 0 {
		a = 0
	}
	b := i + len(needle) + 120
	if b > len(s) {
		b = len(s)
	}
	return s[a:b]
}

func TestLog4jEnglishEnumsValueOfIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/Log4jFilterResult.class")
	if err != nil {
		t.Fatalf("read Log4jFilterResult: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile ON: %v", err)
	}
	if !strings.Contains(on, "EnglishEnums.valueOf(Filter$Result.class") {
		t.Fatalf("expected EnglishEnums.valueOf, got:\n%s", on)
	}
	if strings.Contains(on, "valueOf(Filter$Result.class,var0,(Enum)") {
		t.Errorf("ON: must NOT pass raw (Enum) to EnglishEnums.valueOf, got:\n%s", on)
	}

}

// The generic annotation constant renderer now owns primitive width and bits.
// The old class-name substitution is retired: disabling unrelated legacy
// rewrites must preserve the valid float default. Independent reflection of
// rebuilt defaults, precision and exceptional values is covered by
// TestAdversarialAnnotationNumericConstantsPreserveBits.
func TestLog4jPluginAttributeFloatDefaultIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/Log4jPluginAttribute.class")
	if err != nil {
		t.Fatalf("read Log4jPluginAttribute: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile ON: %v", err)
	}
	if !strings.Contains(on, "float defaultFloat() default 0F;") {
		t.Errorf("ON: expected typed zero float default, got:\n%s", on)
	}

}

func TestLogbackEchoEncoderGetBytesIsLoadBearing(t *testing.T) {
	path := "testdata/regression/EchoEncoder.class"
	raw, _, _ := reviewedFixtureMethod(t, path, "encode", "(Ljava/lang/Object;)[B")
	assertReviewedTypeVarMethod(t, raw, "encode", "(Ljava/lang/Object;)[B", "(TE;)[B")
	assertReviewedTypeVarInvoke(t, path, "encode", "(Ljava/lang/Object;)[B", 1, 184, "java/lang/String", "valueOf", "(Ljava/lang/Object;)Ljava/lang/String;")
	assertReviewedTypeVarInvoke(t, path, "encode", "(Ljava/lang/Object;)[B", 14, 182, "java/lang/String", "getBytes", "()[B")
	reviewedSeedSources(t, path, false, func(source string) {
		body := reviewedSourceMethod(t, source, `byte\[\]\s+encode\(E`)
		value := requireReviewedPattern(t, body, `String\s+(\w+)\s*=\s*String\.valueOf\(\(Object\)\(\w+\)\);`)[1]
		separator := requireReviewedPattern(t, body, `String\s+(\w+)\s*=\s*CoreConstants\.LINE_SEPARATOR;`)[1]
		concat := requireReviewedPattern(t, body, `String\s+(\w+)\s*=\s*`+value+`\s*\+\s*`+separator+`;`)[1]
		if !strings.Contains(body, "return "+concat+".getBytes();") {
			t.Fatal("getBytes receiver lost complete concatenation")
		}
	})
}

func echoEncoderGetBytesParenthesized(src string) bool {
	return strings.Contains(src, "(var1 + CoreConstants.LINE_SEPARATOR).getBytes()") ||
		strings.Contains(src, "(String.valueOf(var1) + CoreConstants.LINE_SEPARATOR).getBytes()")
}

// The CFG structurer now owns this retry loop. Both settings of the unrelated
// library workaround switch must preserve it; see the independent interrupt
// and finally behavior oracle in TestAdversarialRetryInterruptCleanupRoundTrip.
func TestLogbackPutUninterruptiblyUsesStructuredRetry(t *testing.T) {
	path := "testdata/regression/AsyncAppenderBase.class"
	raw, code, object := reviewedFixtureMethod(t, path, "putUninterruptibly", "(Ljava/lang/Object;)V")
	assertReviewedTypeVarMethod(t, raw, "putUninterruptibly", "(Ljava/lang/Object;)V", "(TE;)V")
	assertReviewedTypeVarInvoke(t, path, "putUninterruptibly", "(Ljava/lang/Object;)V", 7, 185, "java/util/concurrent/BlockingQueue", "put", "(Ljava/lang/Object;)V")
	assertReviewedTypeVarInvoke(t, path, "putUninterruptibly", "(Ljava/lang/Object;)V", 28, 182, "java/lang/Thread", "interrupt", "()V")
	assertReviewedTypeVarInvoke(t, path, "putUninterruptibly", "(Ljava/lang/Object;)V", 43, 182, "java/lang/Thread", "interrupt", "()V")
	// The retry handler protects put only; the cleanup handler protects both
	// the attempt and the retry path. Its self-entry is the javac finally guard.
	expected := [][3]uint16{{2, 12, 15}, {2, 21, 34}, {34, 36, 34}}
	if len(code.ExceptionTable) != len(expected) {
		t.Fatal("original retry/cleanup domains changed")
	}
	cp := NewConstantPoolWithConstant(&object.ConstantPool)
	for i, handler := range code.ExceptionTable {
		if handler.StartPc != expected[i][0] || handler.EndPc != expected[i][1] || handler.HandlerPc != expected[i][2] {
			t.Fatal("original retry/cleanup coverage changed")
		}
		if i == 0 {
			if cp.GetClassName(int(handler.CatchType)) != "java/lang/InterruptedException" {
				t.Fatal("original retry exception changed")
			}
		} else if handler.CatchType != 0 {
			t.Fatal("cleanup is not original catch-all")
		}
	}
	{
		source, err := Decompile(raw)
		if err != nil {
			t.Fatal(err)
		}
		body := retryMethodSource(t, source, "void putUninterruptibly(")
		flag := requireReviewedPattern(t, body, `boolean\s+(\w+)\s*=\s*false;`)[1]
		input := requireReviewedPattern(t, body, `putUninterruptibly\(E\s+(\w+)\)`)[1]
		compact := compactReviewedGenericSource(body)
		compact = strings.ReplaceAll(compact, "if(false)thrownewInterruptedException();", "")
		// Match the complete nested scope: put and its success break are inside
		// the retry catch, the loop is inside one outer try, and the same flag
		// controls interrupt restoration in that try's finally on every exit.
		requireReviewedPattern(t, compact, `try\{do\{try\{this\.blockingQueue\.put\(`+input+`\);break;\}catch\(InterruptedException\w+\)\{`+flag+`=true;continue;\}\}while\(true\);return;\}finally\{if\(`+flag+`\)\{Thread\.currentThread\(\)\.interrupt\(\);\}\}`)
		if strings.Count(compact, "this.blockingQueue.put("+input+");") != 1 || strings.Count(compact, "Thread.currentThread().interrupt();") != 1 {
			t.Fatal("retry operation or terminal cleanup duplicated")
		}
	}
}

func retryMethodSource(t *testing.T, source, signature string) string {
	t.Helper()
	start := strings.Index(source, signature)
	if start < 0 {
		t.Fatalf("missing method %q", signature)
	}
	end := strings.Index(source[start:], "\n\t}")
	if end < 0 {
		t.Fatalf("missing end of method %q", signature)
	}
	return source[start : start+end+3]
}

func TestLogbackConsoleAppenderOrElseThrowIsLoadBearing(t *testing.T) {
	path := "testdata/regression/ConsoleAppender.class"
	raw := reviewedRemainingSAMRaw(t, "ConsoleAppender")
	assertReviewedRemainingSAMTarget(t, raw, "ch/qos/logback/core/ConsoleAppender", "lambda$wrapWithJansi$4", "()Ljava/util/NoSuchElementException;", "()Ljava/lang/Object;", "()Ljava/util/NoSuchElementException;")
	assertReviewedTypeVarInvoke(t, path, "wrapWithJansi", "(Ljava/io/OutputStream;)Ljava/io/OutputStream;", 111, 182, "java/util/Optional", "orElseThrow", "(Ljava/util/function/Supplier;)Ljava/lang/Object;")
	assertReviewedTypeVarInvoke(t, path, "wrapWithJansi", "(Ljava/io/OutputStream;)Ljava/io/OutputStream;", 126, 182, "java/lang/reflect/Method", "invoke", "(Ljava/lang/Object;[Ljava/lang/Object;)Ljava/lang/Object;")
	reviewedSeedSources(t, path, false, func(source string) {
		body := reviewedSourceMethod(t, source, `OutputStream\s+wrapWithJansi\(`)
		supplier := requireReviewedPattern(t, body, `Supplier<NoSuchElementException>\s+(\w+)\s*=\s*\(\)\s*->`)[1]
		requireReviewedPattern(t, body, `Method[^;]*\.orElseThrow\(\(Supplier\)\(`+supplier+`\)\)[^;]*\.invoke\(null,new Object\[0\]\)`)
		if strings.Count(body, ".orElseThrow(") != 1 || !strings.Contains(body, "new NoSuchElementException(\"No value present\")") {
			t.Fatal("selected Optional supplier was replaced or duplicated")
		}
	})
}

func TestHikaricpGaugeMethodRefIsLoadBearing(t *testing.T) {
	raw := reviewedRemainingSAMRaw(t, "CodaHaleMetricsTracker")
	methods := []string{"getTotalConnections", "getIdleConnections", "getActiveConnections", "getPendingThreads", "getMaxConnections", "getMinConnections"}
	for _, method := range methods {
		assertReviewedRemainingSAMTarget(t, raw, "com/zaxxer/hikari/metrics/PoolStats", method, "()I", "()Ljava/lang/Object;", "()Ljava/lang/Integer;")
	}
	assertReviewedTypeVarInvoke(t, "testdata/regression/CodaHaleMetricsTracker.class", "<init>", "(Ljava/lang/String;Lcom/zaxxer/hikari/metrics/PoolStats;Lcom/codahale/metrics/MetricRegistry;)V", 148, 182, "com/codahale/metrics/MetricRegistry", "register", "(Ljava/lang/String;Lcom/codahale/metrics/Metric;)Lcom/codahale/metrics/Metric;")
	reviewedSeedSources(t, "testdata/regression/CodaHaleMetricsTracker.class", false, func(source string) {
		body := reviewedSourceMethod(t, source, `CodaHaleMetricsTracker\(`)
		for _, method := range methods {
			carrier := requireReviewedPattern(t, body, `Gauge\s+(\w+)\s*=\s*(\w+)::`+method+`;`)[1]
			if !strings.Contains(body, ",(Metric)("+carrier+"));") {
				t.Fatalf("%s lost Gauge-before-Metric target binding", method)
			}
		}
		if strings.Count(body, ".register(") != len(methods) || strings.Count(body, "Objects.requireNonNull(") != len(methods) {
			t.Fatal("eager bound-receiver null check or registration multiplicity changed")
		}
	})
}

func assertKillSwitchDecompile(t *testing.T, seed, onMust string) {
	t.Helper()
	raw, err := os.ReadFile(seed)
	if err != nil {
		t.Fatal(err)
	}
	on, err := Decompile(raw)
	if err != nil {
		t.Fatalf("decompile: %v", err)
	}
	if !strings.Contains(on, onMust) {
		t.Errorf("missing %q\n%s", onMust, clipForTest(on, onMust))
	}
}

func TestCholeskyBoolCounterIsLoadBearing(t *testing.T) {
	raw, code, _ := reviewedFixtureMethod(t, "testdata/regression/RectangularCholeskyDecomposition.class", "<init>", "(Lorg/apache/commons/math3/linear/RealMatrix;D)V")
	// Original slot 8 indexes a permutation and is incremented; its later reuse
	// must not turn that computational integer into a boolean source local.
	assertReviewedOpcode(t, code, 53, core.OP_IINC, 8, 1)
	assertReviewedSources(t, raw, func(source string) {
		body := reviewedSourceMethod(t, source, `public RectangularCholeskyDecomposition\(RealMatrix \w+, double \w+\)`)
		store := requireReviewedPattern(t, body, `(\w+)\[(\w+)\]\s*=\s*(\w+)\s*;`)
		if store[2] != store[3] {
			t.Fatalf("permutation initialization loses counter identity: %v", store)
		}
		requireReviewedPattern(t, body, `int\s+`+regexp.QuoteMeta(store[2])+`\s*=\s*0\s*;`)
		requireReviewedPattern(t, body, regexp.QuoteMeta(store[2])+`\+\+\s*;`)
	})
}

func TestEulerSizedFieldArrayCastIsLoadBearing(t *testing.T) {
	raw, code, _ := reviewedFixtureMethod(t, "testdata/regression/EulerFieldStepInterpolator.class", "computeInterpolatedStateAndDerivatives", "")
	// All four arrays have one initialized element; a complete initializer is
	// as valid as a sized allocation followed by a store. The generic view and
	// argument identity must survive in either representation.
	for _, pc := range []uint16{22, 37, 67, 90} {
		assertReviewedOpcode(t, code, pc, core.OP_ANEWARRAY)
	}
	for _, pc := range []uint16{29, 56, 82, 109} {
		assertReviewedOpcode(t, code, pc, core.OP_AASTORE)
	}
	source, err := Decompile(raw)
	if err != nil {
		t.Fatal(err)
	}
	body := reviewedSourceMethod(t, source, `protected FieldODEStateAndDerivative<T> computeInterpolatedStateAndDerivatives\(`)
	pattern := `T\[\]\s+(\w+)\s*=\s*\(T\[\]\)\s*\(new RealFieldElement(\[\]\{[^;]+\}|\[1\])\)\s*;`
	arrays := regexp.MustCompile(pattern).FindAllStringSubmatch(body, -1)
	if len(arrays) != 4 {
		t.Fatalf("expected four typed initialized one-element arrays:\n%s", body)
	}
	for i, array := range arrays {
		if array[2] == "[1]" {
			requireReviewedPattern(t, body, regexp.QuoteMeta(array[1])+`\[0\]\s*=`)
		}
		call := []string{"previousStateLinearCombination", "derivativeLinearCombination", "currentStateLinearCombination", "derivativeLinearCombination"}[i]
		requireReviewedPattern(t, body, regexp.QuoteMeta(call)+`\(`+regexp.QuoteMeta(array[1])+`\)`)
	}
}

func TestAdversarialPoissonBoolAsDoubleIsLoadBearing(t *testing.T) {
	raw, err := os.ReadFile("testdata/regression/PoissonDistribution.class")
	if err != nil {
		t.Fatal(err)
	}
	source, err := Decompile(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(source, "? (1) : (0)") {
		t.Fatalf("missing opcode-based bool/int conversion:\n%s", source)
	}
	for _, decl := range regexp.MustCompile(`boolean (var[0-9_]+)`).FindAllStringSubmatch(source, -1) {
		if strings.Contains(source, "(double)("+decl[1]+")") {
			t.Fatalf("illegal boolean-to-double cast: %s", decl[1])
		}
	}
}

// Their original initialization and control-flow evidence now drives source.
// These historical classes must no longer depend on a named text replacement;
// generic effect/exception and declaration-permutation JVM tests exercise the
// behavior independently, including renamed controls and Precision mode.
func TestAdversarialMathInitializationAndDecisionsNeedNoNamedRepair(t *testing.T) {
	for _, name := range []string{"SymmLQ$State", "Erf", "RectangularCholeskyDecomposition"} {
		t.Run(name, func(t *testing.T) {
			raw, err := os.ReadFile("testdata/regression/" + name + ".class")
			if err != nil {
				t.Fatal(err)
			}
			with, err := Decompile(raw)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(with, DecompileStubMarker) {
				t.Fatalf("original-evidence recovery emitted stub:\n%s", with)
			}
		})
	}
}

func TestAbstractSniHandlerLookupOverloadIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/AbstractSniHandler.class")
	if err != nil {
		t.Fatalf("read AbstractSniHandler: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile ON: %v", err)
	}
	if !strings.Contains(on, "this.lookup(var1,this.hostname)") &&
		!strings.Contains(on, "this.lookup(var1,(ByteBuf)(this.hostname))") {
		t.Errorf("fix ON: expected a lookup(ctx, hostname) call, got:\n%s", on)
	}
}

func TestGuavaBloomFilterPutIsLoadBearing(t *testing.T) {
	outer, err := os.ReadFile("testdata/regression/BloomFilterStrategies.class")
	if err != nil {
		t.Fatal(err)
	}
	inner1, err := os.ReadFile("testdata/regression/BloomFilterStrategies$1.class")
	if err != nil {
		t.Fatal(err)
	}
	inner2, err := os.ReadFile("testdata/regression/BloomFilterStrategies$2.class")
	if err != nil {
		t.Fatal(err)
	}
	resolve := func(name string) ([]byte, bool) {
		switch {
		case strings.Contains(name, "BloomFilterStrategies$1"):
			return inner1, true
		case strings.Contains(name, "BloomFilterStrategies$2"):
			return inner2, true
		default:
			return nil, false
		}
	}

	on, err := DecompileWithResolver(outer, resolve)
	if err != nil {
		t.Fatalf("ON: %v", err)
	}
	if !strings.Contains(on, "boolean var9 = false;") {
		t.Fatalf("ON missing boolean var9:\n%s", clipForTest(on, "var9"))
	}

}

func TestSpringReflectUtilsNSMEIsLoadBearing(t *testing.T) {
	raw, err := os.ReadFile("testdata/regression/ReflectUtils.class")
	if err != nil {
		t.Fatal(err)
	}
	on, err := Decompile(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(on, "getConstructor(parseTypes") {
		t.Fatalf("missing getConstructor:\n%s", clipForTest(on, "getConstructor"))
	}
	if !strings.Contains(on, "NoSuchMethodException") {
		t.Fatalf("missing NSME on ReflectUtils dump:\n%s", clipForTest(on, "getConstructor"))
	}
}

func TestJacksonRecordAccessorNSMEIsLoadBearing(t *testing.T) {
	raw, err := os.ReadFile("testdata/regression/JDK14Util$RecordAccessor.class")
	if err != nil {
		t.Fatal(err)
	}
	// Preserve the original broad Exception handlers, including the initialization
	// failure channel. A guessed CNFE/NSME union excludes other reflective errors.
	assertOriginalCatchContract(t, raw)
}

func TestLog4jCompositeMergeStrategyNSMEIsLoadBearing(t *testing.T) {
	raw, err := os.ReadFile("testdata/regression/NsmeCatchAdv.class")
	if err != nil {
		t.Fatal(err)
	}
	// This fixture wraps only CNFE. NSME propagates as declared by make(); widening
	// its handler would incorrectly wrap a missing constructor.
	assertOriginalCatchContract(t, raw)
}

func TestNettyWildcardAddressHolderIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/PcapWriteHandler$WildcardAddressHolder.class",
		"try{\n\t\t\twildcard4 = InetAddress.getByAddress(new byte[4]);",
	)
}

func TestJSONReaderUTF16BoolExprNeIsLoadBearing(t *testing.T) {
	const path = "testdata/regression/JSONReaderUTF16.class"
	raw, code, object := reviewedFixtureMethod(t, path, "skipValue", "()V")
	for _, op := range []struct {
		pc     uint16
		opcode int
		data   []byte
	}{
		{491, core.OP_GETFIELD, nil}, {494, core.OP_BIPUSH, []byte{45}}, {496, core.OP_IF_ICMPEQ, []byte{0, 12}},
		{500, core.OP_GETFIELD, nil}, {503, core.OP_BIPUSH, []byte{43}}, {505, core.OP_IF_ICMPNE, []byte{0, 7}},
		{508, core.OP_ICONST_1, nil}, {512, core.OP_ICONST_0, nil}, {513, core.OP_ISTORE_1, nil}, {514, core.OP_ILOAD_1, nil}, {515, core.OP_IFEQ, []byte{0, 68}},
	} {
		assertReviewedOpcode(t, code, op.pc, op.opcode, op.data...)
	}
	decoder := core.NewDecompiler(code.Code, nil)
	if err := decoder.ParseOpcode(); err != nil {
		t.Fatal(err)
	}
	for _, pc := range []uint16{491, 500} {
		op := decoder.OpcodeByPC(pc)
		index := int(op.Data[0])<<8 | int(op.Data[1])
		field, ok := object.ConstantPoolManager.IndexInfo(index).(*ConstantFieldrefInfo)
		if !ok {
			t.Fatal("original character member is not a field")
		}
		name, descriptor := getNameAndType(object.ConstantPool, field.NameAndTypeIndex)
		if object.ConstantPoolManager.GetClassName(int(field.ClassIndex)) != "com/alibaba/fastjson2/JSONReaderUTF16" || name != "ch" || descriptor != "C" {
			t.Fatal("original sign predicate field tuple changed")
		}
	}
	// The original char comparisons produce a canonical word; the consumer is
	// IFEQ, not a boolean-return narrowing. Independent six-mode word/effect
	// oracles above cover both representations without this historical JVM.
	assertReviewedSources(t, raw, func(source string) {
		body := reviewedSourceMethod(t, source, `public final void skipValue\(`)
		_, end, ok := reviewedCanonicalPredicateIf(body, "this.ch==45||this.ch==43", true)
		if !ok {
			t.Fatalf("original sign predicate lost a valid canonical-word consumer:\n%s", body)
		}
		if !strings.Contains(body[end:], "this.ch = this.chars[this.offset++];") {
			t.Fatal("sign branch lost original single character advance")
		}
	})
}

func TestPool2LinkedBlockingDequeThisFirstIsLoadBearing(t *testing.T) {
	// Four original same-owner constructor calls include the collection overload;
	// its lock/iteration effects must remain after delegation.
	assertReviewedConstructorDelegations(t, "testdata/regression/LinkedBlockingDeque.class", "LinkedBlockingDeque", 4,
		"this(2147483647);", "this.lock.lock();")
}

func TestPool2EvictionPolicyNSMECatchIsLoadBearing(t *testing.T) {
	assertReviewedPoolReflectionCatchRegions(t)
}

func TestPool2SecurityManagerPrintlnIsLoadBearing(t *testing.T) {
	raw := reviewedRemainingSAMRaw(t, "SecurityManagerCallStack")
	assertReviewedRemainingSAMTarget(t, raw, "org/apache/commons/pool2/impl/SecurityManagerCallStack", "lambda$printStackTrace$1", "(Ljava/io/PrintWriter;Ljava/lang/ref/WeakReference;)V", "(Ljava/lang/Object;)V", "(Ljava/lang/ref/WeakReference;)V")
	assertReviewedTypeVarInvoke(t, "testdata/regression/SecurityManagerCallStack.class", "lambda$printStackTrace$1", "(Ljava/io/PrintWriter;Ljava/lang/ref/WeakReference;)V", 5, 182, "java/io/PrintWriter", "println", "(Ljava/lang/Object;)V")
	reviewedSeedSources(t, "testdata/regression/SecurityManagerCallStack.class", false, func(source string) {
		body := reviewedSourceMethod(t, source, `boolean\s+printStackTrace\(`)
		carrier := requireReviewedPattern(t, body, `Consumer<WeakReference>\s+(\w+)\s*=\s*\((\w+)\)\s*->`)
		if !strings.Contains(body, ".println("+carrier[2]+".get());") || !strings.Contains(body, ".forEach("+carrier[1]+")") {
			t.Fatal("weak-reference SAM carrier detached from forEach")
		}
	})
}

func TestProtobufLazyStringArrayListThisIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/ProtobufLazyStringArrayList.class")
	if err != nil {
		t.Fatalf("read seed: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile ON: %v", err)
	}
	if !strings.Contains(on, "this((ArrayList<Object>)(new ArrayList((Collection)(var1))))") {
		t.Errorf("ON: expected descriptor-pinned this() overload, got:\n%s", on)
	}
	body := reviewedSourceMethod(t, on, `public LazyStringArrayList mutableCopyWithCapacity\(`)
	local := requireReviewedPattern(t, body, `\bArrayList(?:<Object>)?\s+(\w+)\s*=\s*new ArrayList\(`)[1]
	requireReviewedPattern(t, body, `return new LazyStringArrayList\((?:\(ArrayList<Object>\)\()?`+regexp.QuoteMeta(local)+`\)?\);`)
}

func TestBehaviorProcessorDefaultCtorThisIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/BehaviorProcessor.class",
		"BehaviorProcessor(T var1) {\n\t\tthis();\n\t\tthis.value.lazySet",
	)
}

func TestSerialHookKeepsPrivateReadResolve(t *testing.T) {
	raw, code, object := reviewedFixtureMethod(t, "testdata/regression/PureJavaReflectionProvider.class", "readResolve", "()Ljava/lang/Object;")
	cp := NewConstantPoolWithConstant(&object.ConstantPool)
	for _, method := range object.Methods {
		if cp.GetUtf8(int(method.NameIndex)).Value == "readResolve" && cp.GetUtf8(int(method.DescriptorIndex)).Value == "()Ljava/lang/Object;" && method.AccessFlags&0x0002 == 0 {
			t.Fatal("original serialization hook is not private")
		}
	}
	assertReviewedOpcode(t, code, 0, core.OP_ALOAD_0)
	assertReviewedOpcode(t, code, 1, core.OP_INVOKEVIRTUAL)
	assertReviewedOpcode(t, code, 4, core.OP_ALOAD_0)
	assertReviewedOpcode(t, code, 5, core.OP_ARETURN)
	reviewedControlInvokes(t, code, object, reviewedViewInvoke{"com/thoughtworks/xstream/converters/reflection/PureJavaReflectionProvider", "init", "()V", core.OP_INVOKEVIRTUAL})
	{
		source, err := Decompile(raw)
		if err != nil {
			t.Fatal(err)
		}
		body := reviewedControlBody(t, source, `private\s+(?:java\.lang\.)?Object\s+readResolve\(\)`)
		requireReviewedPattern(t, body, `\{\s*this\.init\(\);\s*return this;\s*\}`)
		if strings.Count(body, "init()") != 1 {
			t.Fatal("serialization receiver initialization replayed")
		}
	}
}

func TestTreeUnmarshallerThrowObjectIsLoadBearing(t *testing.T) {
	assertReviewedUnmarshallerProtectedCleanup(t)
}

func TestCustomObjectInputStreamForwardRefIsLoadBearing(t *testing.T) {
	assertReviewedClassCacheInitializer(t)
}

func TestXstreamCGLIBFactoryFlagIsLoadBearing(t *testing.T) {
	raw, code, _ := reviewedFixtureMethod(t, "testdata/regression/CGLIBEnhancedConverter.class", "marshal", "")
	assertReviewedOpcode(t, code, 29, core.OP_INVOKEVIRTUAL)
	assertReviewedSources(t, raw, func(source string) {
		body := reviewedSourceMethod(t, source, `public void marshal\(`)
		flag := requireReviewedPattern(t, body, `boolean\s+(\w+)\s*=\s*\w+\.isAssignableFrom\(\w+\)\s*;`)
		requireReviewedPattern(t, body, `String\.valueOf\(`+regexp.QuoteMeta(flag[1])+`\)`)
		requireReviewedPattern(t, body, `\(`+regexp.QuoteMeta(flag[1])+`\)\s*\?`)
	})
}

func TestXstreamCGLIBInterfaceLoopIndexIsLoadBearing(t *testing.T) {
	raw, code, _ := reviewedFixtureMethod(t, "testdata/regression/CGLIBEnhancedConverter.class", "marshal", "")
	assertReviewedOpcode(t, code, 163, core.OP_IINC, 7, 1)
	assertReviewedSources(t, raw, func(source string) {
		body := reviewedSourceMethod(t, source, `public void marshal\(`)
		array := requireReviewedPattern(t, body, `Class\[\]\s+(\w+)\s*=\s*\w+\.getInterfaces\(\)\s*;`)
		bound := requireReviewedPattern(t, body, `\((\w+)\)\s*<\s*\(`+regexp.QuoteMeta(array[1])+`\.length\)`)
		requireReviewedPattern(t, body, `int\s+`+regexp.QuoteMeta(bound[1])+`\s*=\s*0\s*;`)
		requireReviewedPattern(t, body, regexp.QuoteMeta(bound[1])+`\+\+\s*;`)
		requireReviewedPattern(t, body, regexp.QuoteMeta(array[1])+`\[`+regexp.QuoteMeta(bound[1])+`\]`)
	})
}

func TestCharacterSetECIEnumFoldIsLoadBearing(t *testing.T) {
	raw, code, object := reviewedFixtureMethod(t, "testdata/regression/CharacterSetECI.class", "<clinit>", "")
	assertReviewedOpcode(t, code, 12, core.OP_ICONST_0)
	assertReviewedOpcode(t, code, 13, core.OP_IASTORE)
	assertReviewedOpcode(t, code, 16, core.OP_ICONST_2)
	assertReviewedOpcode(t, code, 17, core.OP_IASTORE)
	if object.AccessFlags&0x4000 == 0 {
		t.Fatal("original declaration no longer is an enum")
	}
	assertReviewedSources(t, raw, func(source string) {
		requireReviewedPattern(t, source, `public enum CharacterSetECI\b`)
		// Spaces around the comma have no bearing on the two alias values.
		requireReviewedPattern(t, source, `Cp437\(new int\[\]\{\s*0\s*,\s*2\s*\}\s*,\s*new String\[0\]\)`)
		if strings.Contains(source, "Cp437 = new CharacterSetECI(") {
			t.Fatal("enum constant escaped into illegal explicit construction")
		}
	})
}

func TestMultiFormatReaderPreservesAssignmentArrayLength(t *testing.T) {
	reviewedSeedSources(t, "testdata/regression/MultiFormatReader.class", false, func(source string) {
		body := reviewedSourceMethod(t, source, `public void reset\(\)`)
		reader := requireReviewedPattern(t, body, `int\s+\w+\s*=\s*\((\w+)\s*=\s*this\.readers\)\.length;`)[1]
		requireReviewedPattern(t, body, `Reader\[\]\s+`+reader+`\s*(?:=\s*null)?;`)
		requireReviewedPattern(t, body, `\b`+reader+`\[\w+\]\.reset\(\);`)
	})
}

func TestISBNResultParserPreservesStringAssignmentReceiver(t *testing.T) {
	reviewedSeedSources(t, "testdata/regression/ISBNResultParser.class", false, func(source string) {
		local := requireReviewedPattern(t, source, `\((\w+)\s*=\s*getMassagedText\(\w+\)\)\.length\(\)`)[1]
		requireReviewedPattern(t, source, `String\s+`+local+`\s*(?:=\s*null)?;`)
		requireReviewedPattern(t, source, `return new ISBNParsedResult\(`+local+`\);`)
	})
}

func TestGenericGFPolyPreservesDistinctCoefficientLocals(t *testing.T) {
	reviewedSeedSources(t, "testdata/regression/GenericGFPoly.class", false, func(source string) {
		body := reviewedSourceMethod(t, source, `GenericGFPoly multiply\(GenericGFPoly \w+\)`)
		left := requireReviewedPattern(t, body, `int\s+\w+\s*=\s*\((\w+)\s*=\s*this\.coefficients\)\.length;`)[1]
		requireReviewedPattern(t, body, `int\[\]\s+`+left+`\s*(?:=\s*null)?;`)
		right := requireReviewedPattern(t, body, `int\[\]\s+(\w+)\s*=\s*\w+\.coefficients;`)[1]
		alias := requireReviewedPattern(t, body, `int\[\]\s+(\w+)\s*=\s*`+right+`;`)[1]
		if left == right || left == alias {
			t.Fatalf("coefficient arrays share a local:\n%s", body)
		}
		term := requireReviewedPattern(t, body, `int\s+(\w+)\s*=\s*`+left+`\[\w+\];`)[1]
		requireReviewedPattern(t, body, `this\.field\.multiply\(`+term+`,\s*`+alias+`\[\w+\]\)`)
	})
}

func TestURIResultParserMatcherFindIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/URIResultParser.class",
		"(var2 = URL_WITH_PROTOCOL_PATTERN.matcher((CharSequence)(var0))).find()",
	)
}

func TestPDF417GenerateBarcodeLogicStringSlotIsLoadBearing(t *testing.T) {
	raw, code, _ := reviewedFixtureMethod(t, "testdata/regression/PDF417.class", "generateBarcodeLogic", "")
	assertReviewedOpcode(t, code, 166, core.OP_INVOKEVIRTUAL)
	assertReviewedSources(t, raw, func(source string) {
		body := reviewedSourceMethod(t, source, `public void generateBarcodeLogic\(`)
		// The StringBuilder result is both an error-correction input and the
		// later barcode payload, independent of shifted temporary numbering.
		stored := requireReviewedPattern(t, body, `generateErrorCorrection\(\(CharSequence\)\((\w+)\s*=\s*\w+\.toString\(\)\)`)
		requireReviewedPattern(t, body, `String\s+`+regexp.QuoteMeta(stored[1])+`\s*(?:=\s*null\s*)?;`)
		requireReviewedPattern(t, body, `\.append\(`+regexp.QuoteMeta(stored[1])+`\)`)
	})
}

func TestQRDecoderSavedExceptionCatchIsLoadBearing(t *testing.T) {
	raw, code, _ := reviewedFixtureMethod(t, "testdata/regression/QRDecoder.class", "decode", "(Lcom/google/zxing/common/BitMatrix;Ljava/util/Map;)Lcom/google/zxing/common/DecoderResult;")
	assertReviewedOpcode(t, code, 22, core.OP_ASTORE, 4)
	assertReviewedOpcode(t, code, 27, core.OP_ASTORE, 5)
	assertReviewedOpcode(t, code, 83, core.OP_ATHROW)
	assertReviewedOpcode(t, code, 86, core.OP_ATHROW)
	assertReviewedSources(t, raw, func(source string) {
		body := reviewedSourceMethod(t, source, `public DecoderResult decode\(BitMatrix \w+, Map<`)
		for _, exception := range []string{"FormatException", "ChecksumException"} {
			caught := requireReviewedPattern(t, body, `catch\(`+exception+`\s+(\w+)\)\s*\{\s*(\w+)\s*=\s*(\w+)\s*;`)
			if caught[1] != caught[3] {
				t.Fatalf("%s saved a value other than its catch object:\n%s", exception, body)
			}
			requireReviewedPattern(t, body, `throw\s+`+regexp.QuoteMeta(caught[2])+`\s*;`)
		}
	})
}

func TestEAN13WriterChecksumTryIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/EAN13Writer.class",
		"try{\n\t\t\t\tvar4 = UPCEANReader.getStandardUPCEANChecksum((CharSequence)(var1));",
	)
}

func TestPDF417MacroBlockSwitchBreaksAreLoadBearing(t *testing.T) {
	reviewedSeedSources(t, "testdata/regression/PDF417DecodedBitStreamParser.class", false, func(source string) {
		body := reviewedSourceMethod(t, source, `int decodeMacroBlock\(`)
		requireReviewedPattern(t, body, `case 922:\s*\w+\.setLastSegment\(true\);[^;]*;\s*continue;`)
		requireReviewedPattern(t, body, `return var1;`)
	})
}

func TestDetectionResultToStringThrowRuntimeIsLoadBearing(t *testing.T) {
	// The old golden demanded a newly allocated wrapper. Original ATHROW and
	// try-with-resources cleanup instead require the same throwable identity.
	assertReviewedThrowableResource(t, "testdata/regression/DetectionResult.class", `public String toString\(\)`, 211, 242)
}

func TestPDF417ScanningDecoderToStringThrowRuntimeIsLoadBearing(t *testing.T) {
	assertReviewedThrowableResource(t, "testdata/regression/PDF417ScanningDecoder.class", `public static String toString\(BarcodeValue\[\]\[\]`, 151, 182)
}

func TestAdversarialJUnit38CatchFallbackNeedsNoSourceRepair(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/JUnit38ClassRunner.class")
	if err != nil {
		t.Fatalf("read seed: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("ON: %v", err)
	}
	if strings.Contains(on, "throw new RuntimeException") && strings.Contains(on, "return new Annotation[0]") {
		t.Errorf("ON still has throw+unreachable return:\n%s", on)
	}
	if !strings.Contains(on, "return new Annotation[0]") {
		t.Errorf("ON expected fallback return, got:\n%s", on)
	}

	// The AST now proves the enclosing continuation. Disabling the legacy
	// text repair must not reintroduce an invented throw into an empty catch.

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
	body := reviewedSourceMethod(t, on, `private Template getTemplateInternal\(`)
	binding := requireReviewedPattern(t, body, `\b(\w+)\s*=\s*(\w+\.templateOrException);`)
	requireReviewedPattern(t, body, `\bObject\s+`+regexp.QuoteMeta(binding[1])+`\s*(?:=\s*(?:null|`+regexp.QuoteMeta(binding[2])+`))?;`)
}
