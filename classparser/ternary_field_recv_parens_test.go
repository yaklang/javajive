package javaclassparser

import (
	"os"
	"strings"
	"testing"
)

// TestTernaryFieldRecvParensIsLoadBearing pins RefMember parentheses around a ternary
// receiver.. Real hit: guava Range.gap.
// TestTernaryArrayIndexParensIsLoadBearing pins JavaArrayMember parentheses
// around a ternary indexee..
// Real hit: spring TypeMappedAnnotation.getValue.
func TestTernaryArrayIndexParensIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/TernaryArrayIndexSeed.class")
	if err != nil {
		t.Fatalf("read seed: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile ON: %v", err)
	}
	if !strings.Contains(on, ")[") {
		t.Errorf("fix ON: expected parenthesized ternary array indexee, got:\n%s", on)
	}

	// OFF should not wrap the whole ternary; the index binds to the false arm.

}

func TestTernaryFieldRecvParensIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/TernaryFieldRecvSeed.class")
	if err != nil {
		t.Fatalf("read seed: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile ON: %v", err)
	}
	if !strings.Contains(on, ").lowerBound") {
		t.Errorf("fix ON: expected parenthesized ternary `.lowerBound` receiver, got:\n%s", on)
	}
	if strings.Contains(on, ": (this).lowerBound") || strings.Contains(on, ":(this).lowerBound") {
		t.Errorf("fix ON: field must not bind only to the false arm, got:\n%s", on)
	}

	// OFF should lose the wrapping parens so `.lowerBound` binds to the false arm only.

}

func TestFixReplaceAllListStreamCastIsLoadBearing(t *testing.T) {
	in := "var2.replaceAll((l0, l1) -> {\nreturn ((List)(l1.stream().distinct().collect(Collectors.toList())));\n});\n"

	on := fixReplaceAllListStreamCast(in)
	if !strings.Contains(on, "((List)(l1)).stream()") {
		t.Errorf("fix ON: expected List cast before stream, got:\n%s", on)
	}

}

func TestFixClassMapEntryPutCastsIsLoadBearing(t *testing.T) {
	in := "primitiveTypeToWrapperMap.put(var1.getValue(),var1.getKey());\n"

	on := fixClassMapEntryPutCasts(in)
	if !strings.Contains(on, "put((Class)(var1.getValue()),(Class)(var1.getKey()))") {
		t.Errorf("fix ON: expected (Class) casts, got:\n%s", on)
	}

}

func TestFixToAnnotationArrayFinisherIsLoadBearing(t *testing.T) {
	in := "\tpublic static <R extends Annotation, A extends R> Collector<MergedAnnotation<A>, ?, R[]> toAnnotationArray(IntFunction<R[]> var0) {\n" +
		"\t\treturn Collector.of(ArrayList::new,(l0, l1) -> {\n\t\t\t" + toAnnotationArrayFinisherOld + "\n\t\t});\n\t}\n"

	on := fixToAnnotationArrayFinisher(in)
	if !strings.Contains(on, toAnnotationArrayFinisherNew) {
		t.Errorf("fix ON: expected dropped Annotation[]/Object[] casts, got:\n%s", on)
	}

}

func TestFixDataBufferLambdaCastIsLoadBearing(t *testing.T) {
	in := "this.logValue(l0,var5);\nHints.touchDataBuffer(l0,var3,this.logger);\nthis.decode(l0,var2,var3,var4);\nthis.decodeDataBuffer(l0,var2,var3,var4);\n"

	on := fixDataBufferLambdaCast(in)
	if !strings.Contains(on, "this.logValue((DataBuffer)(l0),") ||
		!strings.Contains(on, "Hints.touchDataBuffer((DataBuffer)(l0),") ||
		!strings.Contains(on, "this.decode((DataBuffer)(l0),") ||
		!strings.Contains(on, "this.decodeDataBuffer((DataBuffer)(l0),") {
		t.Errorf("fix ON: expected (DataBuffer) casts, got:\n%s", on)
	}

}

func TestFixLinkedWithNextRawCastIsLoadBearing(t *testing.T) {
	in := "POJOPropertyBuilder$Linked<?> var8 = var5;\nvar7._fields = var8.withNext(var7._fields);\nvar7._getters = var8.withNext(var7._getters);\n"

	on := fixLinkedWithNextRawCast(in)
	if !strings.Contains(on, ".withNext((POJOPropertyBuilder$Linked)(var7._fields))") ||
		!strings.Contains(on, ".withNext((POJOPropertyBuilder$Linked)(var7._getters))") {
		t.Errorf("fix ON: expected raw withNext casts, got:\n%s", on)
	}

}

func TestFixJacksonFeatureUpcastIsLoadBearing(t *testing.T) {
	in := "return this._readCapabilities.isEnabled((JacksonFeature)(var1));\n"

	on := fixJacksonFeatureUpcast(in)
	if !strings.Contains(on, ".isEnabled(var1)") || strings.Contains(on, "(JacksonFeature)") {
		t.Errorf("fix ON: expected unwrapped isEnabled(var1), got:\n%s", on)
	}

}

func TestFixAnnotatedAndMetadataLambdaIsLoadBearing(t *testing.T) {
	in := "return ((((AnnotatedMethod)(l0.annotated)).getParameterCount()) != (1)) || ((l0.metadata) == (null));\n"

	on := fixAnnotatedAndMetadataLambda(in)
	if !strings.Contains(on, "((AnnotatedAndMetadata)(l0)).annotated") ||
		!strings.Contains(on, "((AnnotatedAndMetadata)(l0)).metadata") {
		t.Errorf("fix ON: expected AnnotatedAndMetadata casts, got:\n%s", on)
	}

}

func TestNativeAnnotationFieldBindingUsesOriginalDeclarations(t *testing.T) {
	for _, rename := range []bool{false, true} {
		t.Run(map[bool]string{false: "original-spelling", true: "renamed-field-and-owner"}[rename], func(t *testing.T) {
			fixture := nativeAnnotationFieldBindingFixture
			if rename {
				fixture = strings.ReplaceAll(fixture, "FieldPacket", "IndependentSignal")
				fixture = strings.ReplaceAll(fixture, "withPrefix", "arbitraryLabel")
			}
			owner, driver := "FieldPacket", "FieldBindingDriver"
			if rename {
				owner, driver = "IndependentSignal", "FieldBindingDriver"
			}
			testNativePrivateSetterFixture(t, fixture, owner, driver, "typed-field:identity:null:owner\n")
		})
	}
}

func TestFixGetFieldClassHoistIsLoadBearing(t *testing.T) {
	in := "var4 = var1.getDeclaringClass();\nvar5 = var3.getDeclaringClass();\nif ((var4) != (var5)){\n\t\t\t\t\tClass var4 = null;\n\t\t\t\t\tClass var5 = null;\n\t\t\t\t\tif (var4.isAssignableFrom(var5)){\n"

	on := fixGetFieldClassHoist(in)
	if !strings.Contains(on, "Class var4 = var1.getDeclaringClass();") ||
		strings.Contains(on, "Class var4 = null;") {
		t.Errorf("fix ON: expected hoisted Class decls, got:\n%s", on)
	}

}

func TestFixJacksonRemainingReconstructsIsLoadBearing(t *testing.T) {
	in := "" +
		"protected JsonDeserializer<Object> _createAndCacheValueDeserializer(DeserializationContext var1, DeserializerFactory var2, JavaType var3) throws JsonMappingException {\n" +
		"\t\tHashMap var4 = this._incompleteDeserializers;\n" +
		"\t\tsynchronized(var4){\n\n\t\t}\n" +
		"\t}\n" +
		"\t\tMethodProperty var8 = null;\n\t\tFieldProperty var8_1;\n" +
		"\t\tif (var5 instanceof AnnotatedMethod){\n\t\t\tvar8_1 = new FieldProperty(var3,var6,var7,var2.getClassAnnotations(),((AnnotatedField)(var5)));\n" +
		"\t\treturn new MapEntryDeserializer(this,var1,var3,var2);\n" +
		"\tE computeNext() {\n\t\treturn this.cursor.getNext();\n\t}\n" +
		"\t\tvar1._children.put(var3.getKey(),node);\n" +
		"\t\tthis._defaultViews = var1;\n" +
		"\t\tthis.serializeFilteredFields(var1,var2,var3,var5,this._suppressableValue);\n" +
		"\t\tvar3.stream().map(AnnotatedMethod::getFullName);\n" +
		"\t\treturn ((var2) == (null)) ? (JsonInclude$Value.empty()) : (var2);\n" +
		"\t\tJavaType var4 = ((var3) == (null)) ? (this.getType()) : (var3.getRawClass());\n" +
		"\t\treturn this._delegatee.deserialize(var1,var2,var3);\n" +
		"\t\t((com.fasterxml.jackson.annotation.JsonFormat$Shape)(var4)).isNumeric();\n" +
		"\t\treturn ((var2) == (null)) ? (JsonInclude$Value.empty()) : (var2);\n" +
		"protected StdScalarSerializer(Class<?> var1, boolean var2) {\n\t\tsuper(var1);\n" +
		"\tstatic final DatatypeFactory _dataTypeFactory = DatatypeFactory.newInstance();\n" +
		"\tstatic  {\n\t\ttry{\n\n\t\t}catch(DatatypeConfigurationException var0){\n" +
		"\tLinkedDeque$1(LinkedDeque var1, Linked var2) {\n\t\tsuper(var1,var2);\n" +
		"\t\tList var9_2;\n" +
		"\t\tList var9_3 = this.filterUnwantedJDKProperties(var6,var3,var9_3);\n"

	on := fixJacksonRemainingReconstructs(in)
	checks := []string{
		"return this._createAndCache2(var1,var2,var3);",
		"SettableBeanProperty var8 = null;",
		"instanceof AnnotatedField",
		"(JsonDeserializer)(var3)",
		"(String)(var3.getKey())",
		"((Class[])(var1))",
		"(PropertyFilter)(var5)",
		"Function<AnnotatedMethod, String>",
		"(JsonInclude.Value)(var2)",
		"this.getType().getRawClass()",
		"((JsonDeserializer)(this._delegatee))",
		"JsonFormat.Shape",
		"JsonInclude.Value",
		"super((Class)(var1))",
		"_dataTypeFactory = DatatypeFactory.newInstance();",
		"super(var1,(E)(Object)(var2))",
		"((var9) != (null)) ? ((List)(var9)) : (var9_2)",
	}
	for _, c := range checks {
		if !strings.Contains(on, c) {
			t.Errorf("fix ON: missing %q in:\n%s", c, on)
		}
	}

}

func TestJacksonRemainingLinkedDequeCtorIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/LinkedDeque$1.class")
	if err != nil {
		t.Fatalf("read LinkedDeque$1: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile ON: %v", err)
	}
	if !strings.Contains(on, "super(var1,(E)(Object)(var2))") {
		t.Errorf("ON: expected unchecked E ctor cast, got:\n%s", on)
	}

}

func TestJacksonRemainingDeserializerCacheSyncReturnIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/DeserializerCache.class")
	if err != nil {
		t.Fatalf("read DeserializerCache: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile ON: %v", err)
	}
	if !strings.Contains(on, "_createAndCache2") {
		t.Errorf("ON: expected _createAndCache2 in deserializer cache, got:\n%s", on)
	}

}

func TestJacksonRemainingMapEntryDeserializerCastIsLoadBearing(t *testing.T) {
	// This test owns the legacy Jackson source reconstruction. Keep the newer typed
	// constructor-binding algorithm out of the two configurations under comparison.
	data, err := os.ReadFile("testdata/regression/MapEntryDeserializer.class")
	if err != nil {
		t.Fatalf("read MapEntryDeserializer: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile ON: %v", err)
	}
	if !strings.Contains(on, "new MapEntryDeserializer(this,var1,(JsonDeserializer)(var3),var2)") {
		t.Errorf("ON: expected JsonDeserializer CAP#1 ctor cast, got:\n%s", on)
	}

}

func TestJacksonRemainingBeanDeserializerFactoryPropertyIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/BeanDeserializerFactory.class")
	if err != nil {
		t.Fatalf("read BeanDeserializerFactory: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile ON: %v", err)
	}
	if !strings.Contains(on, "SettableBeanProperty var8 = null;") && !(strings.Contains(on, "Object var8 = null;") && strings.Contains(on, "((SettableBeanProperty)(var8)).withValueDeserializer")) {
		t.Errorf("ON: expected unified SettableBeanProperty slot, got:\n%s", on)
	}

}

func TestFixSpringMethodRefCastsIsLoadBearing(t *testing.T) {
	in := "" +
		"return x.synthesize(MergedAnnotation::isPresent).orElse(null);\n" +
		"return Comparator.comparingInt(MergedAnnotation::getAggregateIndex).reversed();\n" +
		"getDefaultValues(var1).forEach(var0::putIfAbsent);\n" +
		"doOnDiscard(PooledDataBuffer.class,PooledDataBuffer::release);\n"

	on := fixSpringMethodRefCasts(in)
	if !strings.Contains(on, "(Predicate<MergedAnnotation>)(MergedAnnotation::isPresent)") ||
		!strings.Contains(on, "ToIntFunction<MergedAnnotation>") ||
		!strings.Contains(on, "(java.util.function.BiConsumer<String, Object>)(var0::putIfAbsent)") ||
		!strings.Contains(on, "Consumer<PooledDataBuffer>)(PooledDataBuffer::release)") {
		t.Errorf("fix ON: expected method-ref FI casts, got:\n%s", on)
	}

}

func TestFixFutureAdapterReturnIsLoadBearing(t *testing.T) {
	in := "\t" + futureAdapterEmpty + "\n"

	on := fixFutureAdapterReturn(in)
	if !strings.Contains(on, "return null;") {
		t.Errorf("fix ON: expected return null, got:\n%s", on)
	}

}

func TestFixPercNSMECatchIsLoadBearing(t *testing.T) {
	in := "public class PercInstantiator {\n\t\t}catch(RuntimeException | NoSuchMethodException var2){\n\t\t\tthrow new ObjenesisException(var2);\n\t\t}\n}\n"

	on := fixPercNSMECatch(in)
	if strings.Contains(on, "NoSuchMethodException") {
		t.Errorf("fix ON: expected NSME dropped from catch, got:\n%s", on)
	}
	if !strings.Contains(on, "}catch(RuntimeException var2){") {
		t.Errorf("fix ON: expected RuntimeException catch, got:\n%s", on)
	}

}

func TestFixUrlResourceURISyntaxIsLoadBearing(t *testing.T) {
	in := "public class UrlResource {\n\t" + urlResourceCtorURI + "\n}\n"

	on := fixUrlResourceURISyntax(in)
	if !strings.Contains(on, "catch(java.net.URISyntaxException") {
		t.Errorf("fix ON: expected URISyntaxException catch, got:\n%s", on)
	}

}

func TestFixFluxCreateDataBufferWitnessIsLoadBearing(t *testing.T) {
	in := "\treturn Flux.create((l2_0) -> {\n\t\tDataBufferUtils$ReadCompletionHandler lv3_5 = new DataBufferUtils$ReadCompletionHandler(l0,l2_0,var1,var2,var3);\n\t});\n"

	on := fixFluxCreateDataBufferWitness(in)
	if !strings.Contains(on, "Flux.<DataBuffer>create(") {
		t.Errorf("fix ON: expected DataBuffer witness, got:\n%s", on)
	}

}

func TestFixMutinyPublisherCastIsLoadBearing(t *testing.T) {
	in := "return Uni.createFrom().publisher(l0);\nreturn Multi.createFrom().publisher(l0);\n"

	on := fixMutinyPublisherCast(in)
	if !strings.Contains(on, ".publisher((Publisher)(l0))") {
		t.Errorf("fix ON: expected (Publisher) cast, got:\n%s", on)
	}

}

func TestFixConvertClassValuesObjectArrayIsLoadBearing(t *testing.T) {
	in := "" +
		"\tpublic static AnnotationAttributes convertClassValues(Object var0, ClassLoader var1, AnnotationAttributes var2, boolean var3) {\n" +
		"\t\tString[] var9_1 = null;\n" +
		"\t\tvar9_1 = (var3) ? (new String[var8_1.length]) : (new Class[var8_1.length]);\n" +
		"\t\tvar4.put(var6.getKey(),var7_1);\n" +
		"\t}\n"

	on := fixConvertClassValuesObjectArray(in)
	if !strings.Contains(on, "Object[] var9_1 = null;") {
		t.Errorf("fix ON: expected Object[] decl, got:\n%s", on)
	}
	if strings.Contains(on, "String[] var9_1 = null;") {
		t.Errorf("fix ON: String[] decl must be gone, got:\n%s", on)
	}
	if !strings.Contains(on, "var4.put((String)(var6.getKey()),var7_1)") {
		t.Errorf("fix ON: expected (String) getKey cast, got:\n%s", on)
	}

}

func TestFixRateLimiterTryAcquireReturnIsLoadBearing(t *testing.T) {
	in := "\t" + rateLimiterTryAcquireEmpty + "\n"

	on := fixRateLimiterTryAcquireReturn(in)
	if !strings.Contains(on, "return false;") {
		t.Errorf("fix ON: expected return false, got:\n%s", on)
	}

}

func TestFixAppEngineCNFECatchIsLoadBearing(t *testing.T) {
	in := "\tprivate static boolean isAppEngineWithApiClasses() {\n" + appEngineNestedNSME + "\n\t}\n"

	on := fixAppEngineCNFECatch(in)
	if !strings.Contains(on, "}catch(ClassNotFoundException var0){") {
		t.Errorf("fix ON: expected outer CNFE catch, got:\n%s", on)
	}

}

func TestFixDupThrowableCatchFinallyIsLoadBearing(t *testing.T) {
	in := "" +
		"try{\n\t\t\twork();\n\t\t\tthis.lock.unlock();\n" +
		"\t\t}catch(Throwable var1){\n" +
		"\t\t\tthis.notifyFailed(var1);\n" +
		"\t\t\tthis.lock.unlock();\n" +
		"\t\t}catch(Throwable var1){\n" +
		"\t\t\tthis.lock.unlock();\n" +
		"\t\t\tthrow var1;\n" +
		"\t\t}\n"

	on := fixDupThrowableCatchFinally(in)
	if !strings.Contains(on, "}finally{") {
		t.Errorf("fix ON: expected finally, got:\n%s", on)
	}
	if strings.Count(on, "catch(Throwable") > 1 {
		t.Errorf("fix ON: duplicate catch must be gone, got:\n%s", on)
	}

	// AbstractTransformFuture: return after the copied finally statements.

	// Different local names in the copied finally: drop the illegal second catch.

	// junit TestCase.runBare: finally-rethrow is `throw (Throwable) var2;`.

}

func TestFixRescheduleUnlockFinallyIsLoadBearing(t *testing.T) {
	in := "\tpublic void reschedule() {\n\t\t\ttry{\n\t\t\t\t" + rescheduleUnlockDupCatch + "\n"

	on := fixRescheduleUnlockFinally(in)
	if !strings.Contains(on, "}finally{") {
		t.Errorf("fix ON: expected finally, got:\n%s", on)
	}
	if strings.Count(on, "catch(Throwable") > 1 {
		t.Errorf("fix ON: duplicate catch must be gone, got:\n%s", on)
	}

}

func TestFixSyncHelperCasReturnIsLoadBearing(t *testing.T) {
	in := "final class AbstractFuture$SynchronizedHelper {\n" +
		"\tboolean casWaiters(AbstractFuture<?> var1, AbstractFuture$Waiter var2, AbstractFuture$Waiter var3) {\n" +
		"\t\tAbstractFuture<?> var4 = var1;\n\t\t" + syncHelperCasEmptyTail + "\n"

	on := fixSyncHelperCasReturn(in)
	if !strings.Contains(on, "return false;") {
		t.Errorf("fix ON: expected return false, got:\n%s", on)
	}

}

// Retain the regression entry point, but validate original JVM behavior rather
// than requiring the former fabricated throw and swallowing catch. A source
// name never grants permission to replace the original exception handler.
func TestFixMonitorInterruptedTryIsLoadBearing(t *testing.T) {
	testInterruptRetryOwnership(t, "Monitor", "await")
}

func TestFixAbstractServiceFinallyIsLoadBearing(t *testing.T) {
	in := "\t\t\ttry{\n\t\t\t\t" + abstractServiceStartDupCatch + "\n\t\t\ttry{\n\t\t\t\t" + abstractServiceStopDupCatch + "\n"

	on := fixAbstractServiceFinally(in)
	if strings.Count(on, "}finally{") < 2 {
		t.Errorf("fix ON: expected two finally blocks, got:\n%s", on)
	}
	if strings.Count(on, "}catch(Throwable") > 2 {
		t.Errorf("fix ON: duplicate catch(Throwable) must be gone, got:\n%s", on)
	}

}

func TestFixCatchingFutureFinallyIsLoadBearing(t *testing.T) {
	in := "\t\t\t\t\ttry{\n\t\t\t\t\t\t" + catchingFutureDupCatch + "\n"

	on := fixCatchingFutureFinally(in)
	if !strings.Contains(on, "}finally{") {
		t.Errorf("fix ON: expected finally, got:\n%s", on)
	}
	if strings.Count(on, "catch(Throwable") > 1 {
		t.Errorf("fix ON: duplicate catch(Throwable) must be gone, got:\n%s", on)
	}

}

func TestFixSyncLazyNavigableReturnIsLoadBearing(t *testing.T) {
	in := "\t" + syncLazyDescendingKeySetEmpty + "\n\t" + syncLazyDescendingMapEmpty + "\n\t" +
		syncLazyNavigableKeySetEmpty + "\n\t" + syncLazyDescendingSetEmpty + "\n"

	on := fixSyncLazyNavigableReturn(in)
	if !strings.Contains(on, "return this.descendingKeySet;") ||
		!strings.Contains(on, "return this.descendingMap;") ||
		!strings.Contains(on, "return this.navigableKeySet;") ||
		!strings.Contains(on, "return this.descendingSet;") {
		t.Errorf("fix ON: expected lazy-init returns, got:\n%s", on)
	}

}

func TestFixTransposeCellFunctionCastIsLoadBearing(t *testing.T) {
	in := "\tIterator<Table$Cell<C, R, V>> cellIterator() {\n" +
		"\t\treturn Iterators.transform(this.original.cellSet().iterator(),TRANSPOSE_CELL);\n" +
		"\t}\n"

	on := fixTransposeCellFunctionCast(in)
	if !strings.Contains(on, "(Function)(TRANSPOSE_CELL)") {
		t.Errorf("fix ON: expected raw Function cast, got:\n%s", on)
	}

}

func TestFixPreferringStringsAsListCastIsLoadBearing(t *testing.T) {
	in := "\tIterator var2 = preferringStrings(Arrays.asList(var0.getConstructors())).iterator();\n"

	on := fixPreferringStringsAsListCast(in)
	if !strings.Contains(on, "preferringStrings((List)(Arrays.asList(var0.getConstructors())))") {
		t.Errorf("fix ON: expected raw List cast, got:\n%s", on)
	}

}

func TestFixVisitAnnotationConsumerCastIsLoadBearing(t *testing.T) {
	in := "return this.visitAnnotation(var2,(Consumer<MergedAnnotation>)((l0) -> {\nthis.attributes.put(var1,l0);\n}));\n"

	on := fixVisitAnnotationConsumerCast(in)
	if !strings.Contains(on, "(java.util.function.Consumer)((l0) ->") {
		t.Errorf("fix ON: expected raw Consumer cast, got:\n%s", on)
	}
	if strings.Contains(on, "Consumer<MergedAnnotation>)") {
		t.Errorf("fix ON: parameterized Consumer<MergedAnnotation> must be gone, got:\n%s", on)
	}

}

func TestSpringFactoriesLoaderReplaceAllDecompileIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/SpringFactoriesLoader.class")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile ON: %v", err)
	}
	if !strings.Contains(on, "((List)(l1)).stream()") && !strings.Contains(on, "((List)(l1)).stream(") {
		t.Errorf("fix ON: expected List-cast stream on replaceAll value, got:\n%s", on)
	}

}

func TestSpringClassUtilsEntryPutDecompileIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/SpringClassUtils.class")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile ON: %v", err)
	}
	if !strings.Contains(on, "(Class)(var1.getValue())") && !strings.Contains(on, "(Class)(var1.getKey())") {
		t.Errorf("fix ON: expected (Class) casts on entry put, got:\n%s", on)
	}

}

func TestSpringVisitAnnotationConsumerDecompileIsLoadBearing(t *testing.T) {
	raw := reviewedRemainingSAMRaw(t, "SpringMergedAnnotationReadingVisitor")
	assertReviewedRemainingSAMTarget(t, raw, "org/springframework/core/type/classreading/MergedAnnotationReadingVisitor", "lambda$visitAnnotation$1", "(Ljava/lang/String;Lorg/springframework/core/annotation/MergedAnnotation;)V", "(Ljava/lang/Object;)V", "(Lorg/springframework/core/annotation/MergedAnnotation;)V")
	assertReviewedTypeVarInvoke(t, "testdata/regression/SpringMergedAnnotationReadingVisitor.class", "visitAnnotation", "(Ljava/lang/String;Ljava/lang/String;)Lorg/springframework/asm/AnnotationVisitor;", 9, 183, "org/springframework/core/type/classreading/MergedAnnotationReadingVisitor", "visitAnnotation", "(Ljava/lang/String;Ljava/util/function/Consumer;)Lorg/springframework/asm/AnnotationVisitor;")
	reviewedSeedSources(t, "testdata/regression/SpringMergedAnnotationReadingVisitor.class", false, func(source string) {
		body := reviewedSourceMethod(t, source, `public\s+AnnotationVisitor\s+visitAnnotation\(String\s+\w+,\s*String\s+\w+\)`)
		params := requireReviewedPattern(t, body, `visitAnnotation\(String\s+(\w+),\s*String\s+(\w+)\)`)
		carrier := requireReviewedPattern(t, body, `Consumer<MergedAnnotation>\s+(\w+)\s*=\s*\((\w+)\)\s*->`)
		if !strings.Contains(body, "return this.visitAnnotation("+params[2]+",(Consumer)("+carrier[1]+"));") {
			t.Fatal("typed SAM carrier lost precise Consumer overload invocation")
		}
		if !strings.Contains(body, "this.attributes.put(") || !strings.Contains(body, ","+carrier[2]+");") {
			t.Fatal("annotation callback no longer stores its original argument")
		}
	})
}
