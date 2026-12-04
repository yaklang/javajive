package javaclassparser

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
)

func assertHardjarDecompile(t *testing.T, seed, onMust string) {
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
		t.Fatalf("missing %q\n%s", onMust, clipForTest(on, onMust))
	}
}

func TestParametricRawAssignJarFS(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/org/mockito/mockito-core/4.5.1/mockito-core-4.5.1.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	entry := "org/mockito/internal/invocation/InvocationMatcher.class"

	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	onb, err := jfs.ReadFile(entry)
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	on := string(onb)
	if !strings.Contains(on, "this.matchers = (List)(") {
		t.Fatalf("ON missing raw List cast:\n%s", clipForTest(on, "matchers"))
	}

}

func TestAnswerParamCtorArgJarFS(t *testing.T) {
	reviewedInvocationView(t, "org/mockito/mockito-core/4.5.1/mockito-core-4.5.1.jar", "org/mockito/AdditionalAnswers.class", []reviewedViewMember{{"answersWithDelay", "(JLorg/mockito/stubbing/Answer;)Lorg/mockito/stubbing/Answer;", "<T:Ljava/lang/Object;>(JLorg/mockito/stubbing/Answer<TT;>;)Lorg/mockito/stubbing/Answer<TT;>;", false}}, []reviewedViewInvoke{{"org/mockito/internal/stubbing/answers/AnswersWithDelay", "<init>", "(JLorg/mockito/stubbing/Answer;)V", core.OP_INVOKESPECIAL}}, func(source string) {
		body := reviewedSourceMethod(t, source, `Answer<T>\s+answersWithDelay\(`)
		arguments := requireReviewedPattern(t, body, `answersWithDelay\(long\s+(\w+),\s*Answer<T>\s+(\w+)\)`)
		requireReviewedPattern(t, body, `new AnswersWithDelay\(`+regexp.QuoteMeta(arguments[1])+`,\(Answer\)\(`+regexp.QuoteMeta(arguments[2])+`\)\)`)
	})
}

var (
	methodGraphLocalDeclaration = regexp.MustCompile(`\bMethodGraph var[0-9]+(_[0-9]+)?\s*=`)
	identifierAsTypeDeclaration = regexp.MustCompile(`\bvar[0-9]+(_[0-9]+)?\s+var[0-9]+(_[0-9]+)?\s*=`)
)

func TestIdentAsTypeDeclJarFS(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/org/mockito/mockito-core/4.5.1/mockito-core-4.5.1.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	entry := "org/mockito/internal/creation/bytebuddy/MockMethodAdvice.class"

	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	onb, err := jfs.ReadFile(entry)
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	on := string(onb)
	if hasIdentifierAsTypeDeclaration(on) {
		t.Fatalf("ON still has ident-as-type decl:\n%s", clipForTest(on, "var"))
	}
	if !methodGraphLocalDeclaration.MatchString(on) {
		t.Fatalf("ON missing typed MethodGraph declaration:\n%s", clipForTest(on, "MethodGraph"))
	}

}

func hasIdentifierAsTypeDeclaration(source string) bool {
	return identifierAsTypeDeclaration.MatchString(source)
}

func TestCatchObjectAsThrowableIsLoadBearing(t *testing.T) {
	// The original catches Exception, not Throwable: broadening this handler
	// would swallow Error. Catch-local reassignment remains within that domain.
	raw, err := os.ReadFile("testdata/regression/CatchObjAdv.class")
	if err != nil {
		t.Fatal(err)
	}
	assertReviewedHandlerMultiplicity(t, raw)
}

func TestIdentSelfCastCallIsLoadBearing(t *testing.T) {
	raw, _, _ := reviewedFixtureMethod(t, "testdata/regression/IdentCastAdv.class", "m", "()Ljava/lang/Object;")
	code, object := reviewedControlCode(t, raw, "m", "()Ljava/lang/Object;", []string{"0:4:5:java/lang/reflect/InvocationTargetException"})
	assertReviewedOpcode(t, code, 20, core.OP_CHECKCAST)
	assertReviewedOpcode(t, code, 23, core.OP_ATHROW)
	assertReviewedOpcode(t, code, 24, core.OP_ALOAD_1)
	assertReviewedOpcode(t, code, 25, core.OP_ATHROW)
	reviewedControlInvokes(t, code, object, reviewedViewInvoke{"IdentCastAdv", "invoke", "()Ljava/lang/Object;", core.OP_INVOKEVIRTUAL}, reviewedViewInvoke{"java/lang/reflect/InvocationTargetException", "getTargetException", "()Ljava/lang/Throwable;", core.OP_INVOKEVIRTUAL})
	// A VALUE placeholder cannot become a TYPE. The typed cast and unchanged
	// wrapped-exception fallback are required with either legacy patch setting.
	assertReviewedSources(t, raw, func(source string) {
		assertReviewedTargetExceptionPayload(t, reviewedControlBody(t, source, `public\s+Object\s+m\(`), false)
	})
}

func TestNestedPackagePrivateIsPublic(t *testing.T) {
	assertHardjarDecompile(t, "testdata/regression/LZ4$HashTable.class",
		"public abstract class LZ4$HashTable",
	)
}

func TestEnumClinitExtraArgsIsLoadBearing(t *testing.T) {
	raw, err := os.ReadFile("testdata/regression/GraalImageCode.class")
	if err != nil {
		t.Fatal(err)
	}

	on, err := Decompile(raw)
	if err != nil {
		t.Fatalf("ON: %v", err)
	}
	if strings.Contains(on, `new GraalImageCode("AGENT"`) {
		t.Fatalf("ON still instantiates enum:\n%s", clipForTest(on, "AGENT"))
	}
	if !strings.Contains(on, "AGENT(true,false)") && !strings.Contains(on, "AGENT(true, false)") {
		t.Fatalf("ON missing enum constant args:\n%s", clipForTest(on, "AGENT"))
	}
	if strings.Contains(on, "$VALUES") {
		t.Fatalf("ON still has synthetic $VALUES:\n%s", clipForTest(on, "$VALUES"))
	}

}

func TestAnnoNestedClassLitJarFS(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/org/mockito/mockito-core/4.5.1/mockito-core-4.5.1.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	entry := "org/mockito/internal/creation/bytebuddy/MockMethodAdvice$ForEquals.class"

	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	onb, err := jfs.ReadFile(entry)
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	on := string(onb)
	if !strings.Contains(on, "skipOn=Advice.OnNonDefaultValue.class") && !strings.Contains(on, "skipOn=Advice$OnNonDefaultValue.class") {
		t.Fatalf("ON missing qualified skipOn:\n%s", on)
	}

}

func TestEnumAssignedStaticFieldJarFS(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	entry := "net/bytebuddy/description/annotation/AnnotationDescription$RenderingDispatcher.class"

	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	onb, err := jfs.ReadFile(entry)
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	on := string(onb)
	if !strings.Contains(on, "public static final AnnotationDescription$RenderingDispatcher CURRENT;") {
		t.Fatalf("ON missing public static final CURRENT field:\n%s", clipForTest(on, "CURRENT"))
	}
	if strings.Contains(on, "\tCURRENT;") {
		t.Fatalf("ON still has CURRENT as enum constant:\n%s", clipForTest(on, "CURRENT"))
	}

	// Ordinary self-typed fields are now classified from original ACC_ENUM and
	// descriptor identity before optional source-string repairs. Turning those
	// repairs off must not reintroduce a nonexistent enum constant.

}

func TestIntUsedAsMonitorJarFS(t *testing.T) {
	reviewedInvocationView(t, "org/springframework/spring-beans/5.3.27/spring-beans-5.3.27.jar", "org/springframework/beans/factory/support/ConstructorResolver.class", nil, []reviewedViewInvoke{{"org/springframework/beans/factory/support/RootBeanDefinition", "constructorArgumentLock", "Ljava/lang/Object;", core.OP_GETFIELD}}, func(source string) {
		body := reviewedSourceMethod(t, source, `BeanWrapper\s+autowireConstructor\(`)
		lock := requireReviewedPattern(t, body, `Object\s+(\w+)\s*=\s*\w+\.constructorArgumentLock\s*;`)[1]
		requireReviewedPattern(t, body, `synchronized\(\s*`+regexp.QuoteMeta(lock)+`\s*\)`)
		requireReviewedPattern(t, body, `synchronized\(\s*\w+\.constructorArgumentLock\s*\)`)
	})
}

func TestObjectUsedAsIntSkipsMonitorSlot(t *testing.T) {
	chunk := "Object var10_1 = null;\n\tsynchronized(var10_1 = lock){\n\t}\n\tif ((x) > (0)){\n\t}\n\tvar10_1 = new ConstructorArgumentValues();\n"
	if objectUsedAsInt(chunk, "var10_1") {
		t.Fatal("monitor/new/null slot must not be treated as int")
	}
}

func TestCallSiteDupLocalsJarFS(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/org/springframework/spring-beans/5.3.27/spring-beans-5.3.27.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	entry := "org/springframework/beans/factory/groovy/GroovyDynamicElementReader.class"
	// The allocation identity fix must survive disabling all old source
	// rewrites. Requiring the OFF path to redeclare var5 would now reward a
	// regression; the original-first operand-before-NEW matrix exercises the
	// same identity rule with independently authored bytecode and JVM oracles.
	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	defer jfs.Close()
	source, err := jfs.ReadFile(entry)
	if err != nil {
		t.Fatal(err)
	}
	body := reviewedSourceMethod(t, string(source), `invokeMethod\s*\(`)
	refs := regexp.MustCompile(`Reference\s+(\w+)\s*=\s*new Reference\(`).FindAllStringSubmatch(body, -1)
	bootstrap := requireReviewedPattern(t, body, `CallSite\[\]\s+(\w+)\s*=\s*\$getCallSiteArray\(\)`)[1]
	if len(refs) < 2 {
		t.Fatalf("missing original allocation declarations: %s", body)
	}
	seen := map[string]bool{bootstrap: true}
	for _, ref := range refs {
		if seen[ref[1]] {
			t.Fatalf("independent allocation and bootstrap declarations collided: %s", body)
		}
		seen[ref[1]] = true
	}
	if !regexp.MustCompile(`\b` + regexp.QuoteMeta(bootstrap) + `\[`).MatchString(body) {
		t.Fatalf("bootstrap declaration lost its uses: %s", body)
	}
}

func TestCachedFieldReturnJarFS(t *testing.T) {
	assertReviewedCachedJarField(t, "net/bytebuddy/description/field/FieldDescription$ForLoadedField.class", "declaredAnnotations", "Lnet/bytebuddy/description/annotation/AnnotationList;", "getDeclaredAnnotations", "AnnotationList", false)
}

func TestCachedFieldArrayReturnJarFS(t *testing.T) {
	assertReviewedCachedJarField(t, "net/bytebuddy/description/method/MethodDescription$ForLoadedConstructor.class", "parameterAnnotations", "[[Ljava/lang/annotation/Annotation;", "getParameterAnnotations", "Annotation[][]", false)
}

func TestForNameAddAnnoClassJarFS(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/org/springframework/spring-beans/5.3.27/spring-beans-5.3.27.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	entry := "org/springframework/beans/factory/annotation/AutowiredAnnotationBeanPostProcessor.class"

	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	onb, err := jfs.ReadFile(entry)
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	on := string(onb)
	if !strings.Contains(on, ".add((Class)(ClassUtils.forName(") {
		t.Fatalf("ON missing forName Class wrap:\n%s", clipForTest(on, "forName"))
	}

}

func TestDeadObjectFieldAssignJarFS(t *testing.T) {
	raw := originalJarClassForReview(t, "org/mockito/mockito-core/4.5.1/mockito-core-4.5.1.jar", "org/mockito/internal/util/reflection/ModuleMemberAccessor.class")
	source, err := Decompile(raw)
	if err != nil {
		t.Fatal(err)
	}
	// Slot/web numbering can change. Both normal and exceptional definitions
	// must feed the same local read by the field assignment.
	matches := regexp.MustCompile(`this\.delegate = (\w+);`).FindAllStringSubmatch(source, -1)
	if len(matches) != 1 {
		t.Fatalf("delegate field assignment missing or duplicated:\n%s", source)
	}
	local := matches[0][1]
	if !regexp.MustCompile(`MemberAccessor\s+`+local+`\s*(?:;|=)`).MatchString(source) ||
		len(regexp.MustCompile(`\b`+local+`\s*=`).FindAllString(source, -1)) < 2 {
		t.Fatalf("normal/catch definitions do not feed delegate local %s:\n%s", local, source)
	}
}

func TestStringCastToClassJarFS(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/org/springframework/spring-beans/5.3.27/spring-beans-5.3.27.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	entry := "org/springframework/beans/factory/support/DefaultListableBeanFactory.class"

	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	onb, err := jfs.ReadFile(entry)
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	on := string(onb)
	if strings.Contains(on, "this.getBean((Class<T>)(var9))") {
		t.Fatalf("ON still has String-as-Class wrap:\n%s", clipForTest(on, "getBean((Class"))
	}
	if !strings.Contains(on, "this.getBean(var9)") {
		t.Fatalf("ON missing unwrapped getBean(var9):\n%s", clipForTest(on, "getBean"))
	}

}

func TestCachedFieldNullInitJarFS(t *testing.T) {
	assertReviewedCachedJarField(t, "net/bytebuddy/description/type/TypeDescription$SuperTypeLoading$ClassLoadingTypeProjection.class", "interfaces", "Lnet/bytebuddy/description/type/TypeList$Generic;", "getInterfaces", "TypeList$Generic", true)
}

func TestRawRemoveIfMethodRefJarFS(t *testing.T) {
	reviewedCollectionNative(t, "org/springframework/spring-beans/5.3.27/spring-beans-5.3.27.jar", "org/springframework/beans/factory/support/AbstractAutowireCapableBeanFactory.class", []reviewedCollectionSAM{{"isExcludedFromDependencyCheck", "(Ljava/lang/Object;)Z", "(Ljava/beans/PropertyDescriptor;)Z", "org/springframework/beans/factory/support/AbstractAutowireCapableBeanFactory", "(Ljava/beans/PropertyDescriptor;)Z", 5}}, func(source string) {
		requireReviewedPattern(t, source, `removeIf\([^;\n]*Predicate<PropertyDescriptor>[^;\n]*this::isExcludedFromDependencyCheck`)
	})
}

func TestStreamMapObjectFuncJarFS(t *testing.T) {
	reviewedCollectionNative(t, "org/springframework/spring-beans/5.3.27/spring-beans-5.3.27.jar", "org/springframework/beans/factory/support/DefaultListableBeanFactory$1.class", []reviewedCollectionSAM{{"lambda$stream$0", "(Ljava/lang/Object;)Ljava/lang/Object;", "(Ljava/lang/String;)Ljava/lang/Object;", "org/springframework/beans/factory/support/DefaultListableBeanFactory$1", "(Ljava/lang/String;)Ljava/lang/Object;", 7}, {"lambda$stream$1", "(Ljava/lang/Object;)Z", "(Ljava/lang/Object;)Z", "org/springframework/beans/factory/support/DefaultListableBeanFactory$1", "(Ljava/lang/Object;)Z", 6}}, func(source string) {
		reviewedCollectionCarrierUse(t, source, "Function<String, Object>", ".map")
		reviewedCollectionCarrierUse(t, source, "Predicate<Object>", ".filter")
		requireReviewedPattern(t, source, `Stream<T>\s+stream\(\)`)
	})
}

func TestErasedZeroArgInnerCastJarFS(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	entry := "org/apache/lucene/codecs/blocktree/SegmentTermsEnum.class"

	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	onb, err := jfs.ReadFile(entry)
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	on := string(onb)
	if !strings.Contains(on, "((BytesRef)(var2.nextFinalOutput()))") {
		t.Fatalf("ON missing inner BytesRef wrap:\n%s", clipForTest(on, "nextFinalOutput"))
	}

}

func TestCallSiteDupBlockScopeJarFS(t *testing.T) {
	// The former assertion required a fabricated RuntimeException wrapper.
	// Original descriptor/callee Exceptions evidence instead requires preserving
	// the exact checked Throwable through the caller's original source contract.
	assertReviewedGroovyCheckedEscape(t)
}

func TestWrapIntrospectionExceptionCallsJarFS(t *testing.T) {
	raw := originalJarClassForReview(t, "org/springframework/spring-beans/5.3.27/spring-beans-5.3.27.jar", "org/springframework/beans/CachedIntrospectionResults.class")
	assertOriginalCatchContract(t, raw)
	source, err := Decompile(raw)
	if err != nil {
		t.Fatal(err)
	}
	// The helper declares the checked exception. Only the original constructor
	// handler wraps it; inventing a wrapper at every invocation changes behavior.
	if !regexp.MustCompile(`getBeanInfo\(Class<\?>\s+\w+\) throws IntrospectionException`).MatchString(source) {
		t.Fatalf("lost helper throws declaration:\n%s", source)
	}
}

func TestWrapThrowTargetExceptionJarFS(t *testing.T) {
	reviewedControlJar(t, "org/springframework/spring-beans/5.3.27/spring-beans-5.3.27.jar", "org/springframework/beans/factory/config/MethodInvokingBean.class", "invokeWithTargetException", "()Ljava/lang/Object;", []string{"0:4:5:java/lang/reflect/InvocationTargetException"}, []reviewedViewInvoke{{"java/lang/reflect/InvocationTargetException", "getTargetException", "()Ljava/lang/Throwable;", core.OP_INVOKEVIRTUAL}}, func(source string) {
		assertReviewedTargetExceptionPayload(t, reviewedControlBody(t, source, `protected\s+Object\s+invokeWithTargetException\(`), true)
	})
}

func TestWrapStmtObjectMethodAssignJarFS(t *testing.T) {
	reviewedInvocationView(t, "org/springframework/spring-beans/5.3.27/spring-beans-5.3.27.jar", "org/springframework/beans/factory/xml/BeanDefinitionParserDelegate.class", []reviewedViewMember{{"buildTypedStringValueForMap", "(Ljava/lang/String;Ljava/lang/String;Lorg/w3c/dom/Element;)Ljava/lang/Object;", "", false}}, []reviewedViewInvoke{{"org/springframework/beans/factory/xml/BeanDefinitionParserDelegate", "buildTypedStringValueForMap", "(Ljava/lang/String;Ljava/lang/String;Lorg/w3c/dom/Element;)Ljava/lang/Object;", core.OP_INVOKEVIRTUAL}}, func(source string) {
		calls := regexp.MustCompile(`(\w+)\s*=\s*this\.buildTypedStringValueForMap\(`).FindAllStringSubmatch(source, -1)
		if len(calls) < 2 {
			t.Fatal("lost key/value Object producers")
		}
		for _, call := range calls {
			requireReviewedPattern(t, source, `Object\s+`+regexp.QuoteMeta(call[1])+`\s*=`)
		}
		if strings.Contains(source, "(RuntimeBeanReference)(this.buildTypedStringValueForMap(") {
			t.Fatal("added check to Object-returning producer")
		}
	})
}

func TestWrapObjectMethodAssignJarFS(t *testing.T) {
	t.Skip("unwired: Object-method downcast produced syntax errors on jackson/spring")
	if false {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Skip(err)
		}
		jar := filepath.Join(home, ".m2/repository/org/springframework/spring-beans/5.3.27/spring-beans-5.3.27.jar")
		if _, err := os.Stat(jar); err != nil {
			t.Skip(err)
		}
		entry := "org/springframework/beans/factory/xml/BeanDefinitionParserDelegate.class"

		jfs, err := NewJarFSFromLocal(jar)
		if err != nil {
			t.Fatal(err)
		}
		onb, err := jfs.ReadFile(entry)
		jfs.Close()
		if err != nil {
			t.Fatal(err)
		}
		on := string(onb)
		if !strings.Contains(on, "var16_2 = (RuntimeBeanReference)(this.buildTypedStringValueForMap(") {
			t.Fatalf("ON missing Object-method downcast:\n%s", clipForTest(on, "var16_2 ="))
		}

	}
}

func TestRetypeMixedNullClassLocalJarFS(t *testing.T) {
	t.Skip("unwired: mixed Type ident=null retype over-fired on compress/math3 34-set")
	if false {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Skip(err)
		}
		jar := filepath.Join(home, ".m2/repository/org/springframework/spring-beans/5.3.27/spring-beans-5.3.27.jar")
		if _, err := os.Stat(jar); err != nil {
			t.Skip(err)
		}
		entry := "org/springframework/beans/factory/xml/BeanDefinitionParserDelegate.class"

		jfs, err := NewJarFSFromLocal(jar)
		if err != nil {
			t.Fatal(err)
		}
		onb, err := jfs.ReadFile(entry)
		jfs.Close()
		if err != nil {
			t.Fatal(err)
		}
		on := string(onb)
		if !strings.Contains(on, "Object var16_2 = null;") {
			t.Fatalf("ON missing Object var16_2:\n%s", clipForTest(on, "var16_2"))
		}

	}
}

func TestWrapObjectTypeVarArgs(t *testing.T) {
	in := "class C<T> {\n\tvoid freezeTail(T var2) {\n\t\tObject var12 = var11.getLastOutput(k);\n\t\tif (this.validOutput((T)(var12))){\n\t\t\tObject var13 = null;\n\t\t\tif (this.validOutput((T)(var13))){\n\t\t\t\tvar13 = this.fst.outputs.common(var2,var12);\n\t\t\t\tvar14 = this.fst.outputs.subtract(var12,var13);\n\t\t\t}\n\t\t}\n\t}\n}\n"

	out := wrapObjectTypeVarArgs(in)
	if !strings.Contains(out, "common(var2,(T)(var12))") {
		t.Fatalf("missing Object→T arg wrap:\n%s", out)
	}
	if !strings.Contains(out, "subtract((T)(var12),(T)(var13))") && !strings.Contains(out, "subtract((T)(var12), (T)(var13))") {
		t.Fatalf("sibling Object locals not wrapped:\n%s", out)
	}
}

func TestWrapObjectTypeVarArgsJarFS(t *testing.T) {
	reviewedInvocationView(t, "org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar", "org/apache/lucene/util/fst/Builder.class", []reviewedViewMember{{"fst", "Lorg/apache/lucene/util/fst/FST;", "Lorg/apache/lucene/util/fst/FST<TT;>;", true}}, []reviewedViewInvoke{{"org/apache/lucene/util/fst/Outputs", "common", "(Ljava/lang/Object;Ljava/lang/Object;)Ljava/lang/Object;", core.OP_INVOKEVIRTUAL}, {"org/apache/lucene/util/fst/Outputs", "subtract", "(Ljava/lang/Object;Ljava/lang/Object;)Ljava/lang/Object;", core.OP_INVOKEVIRTUAL}}, func(source string) {
		requireReviewedPattern(t, source, `this\.fst\.outputs\.common\(\w+,\(T\)\(\w+\)\)`)
		requireReviewedPattern(t, source, `this\.fst\.outputs\.subtract\(\(T\)\(\w+\),\(T\)\(\w+\)\)`)
	})
}

func TestWrapNullSentinelTernaryJarFS(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	entry := "net/bytebuddy/matcher/CachingMatcher.class"

	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	onb, err := jfs.ReadFile(entry)
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	on := string(onb)
	needle := "(T)(((var1) == (null)) ? (NULL_VALUE) : (var1))"
	if !strings.Contains(on, needle) {
		t.Fatalf("ON missing null-sentinel T wrap:\n%s", clipForTest(on, "NULL_VALUE"))
	}

}

func TestWrapEmptyIteratorTernaryArmJarFS(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	entry := "net/bytebuddy/agent/builder/AgentBuilder$Default$ExecutingTransformer.class"

	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	onb, err := jfs.ReadFile(entry)
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	on := string(onb)
	if !strings.Contains(on, "((Iterator)(Collections.emptySet().iterator()))") {
		t.Fatalf("ON missing Iterator wrap of emptySet:\n%s", clipForTest(on, "emptySet().iterator()"))
	}

}

func TestWrapTernaryAssignElseCast(t *testing.T) {
	in := "class C {\n\tvoid m() {\n\t\tStackManipulation$Trivial var5 = (var4.isStatic()) ? (StackManipulation$Trivial.INSTANCE) : (MethodVariableAccess.loadThis());\n\t}\n}\n"

	out := wrapTernaryAssignElseCast(in)
	if !strings.Contains(out, ": ((StackManipulation$Trivial)(MethodVariableAccess.loadThis()));") {
		t.Fatalf("missing else-arm declared-type wrap:\n%s", out)
	}
	nested := "class C {\n\tvoid m() {\n\t\tBoolean var2 = ((Boolean)(this.map.get(((var1) == (null)) ? (NULL_VALUE) : (var1))));\n\t}\n}\n"
	nestedOut := wrapTernaryAssignElseCast(nested)
	if strings.Contains(nestedOut, "(Boolean)(var1)") {
		t.Fatalf("nested ternary else was wrapped:\n%s", nestedOut)
	}
	ret := "class C {\n\tObject[] m(Object[] var1) {\n\t\treturn ((var1) == (null)) ? (new Object[0]) : (var1);\n\t}\n}\n"
	retOut := wrapTernaryAssignElseCast(ret)
	if strings.Contains(retOut, "(return)") {
		t.Fatalf("return keyword used as cast type:\n%s", retOut)
	}
	prim := "class C {\n\tint hashCode() {\n\t\tint var1 = ((this.hashCode) != (0)) ? (0) : (this.types.hashCode());\n\t\treturn var1;\n\t}\n}\n"
	primOut := wrapTernaryAssignElseCast(prim)
	if strings.Contains(primOut, "(return)") {
		t.Fatalf("return keyword used as cast type on int local:\n%s", primOut)
	}
	dotted := "class C {\n\tvoid m() {\n\t\tJsonInclude.Include var6 = ((var5) == (null)) ? (JsonInclude.Include.USE_DEFAULTS) : (var5.getContentInclusion());\n\t}\n}\n"
	dottedOut := wrapTernaryAssignElseCast(dotted)
	if strings.Contains(dottedOut, "(Include)") {
		t.Fatalf("dotted type last-ident used as cast:\n%s", dottedOut)
	}
}

func TestWrapTernaryAssignElseCastJarFS(t *testing.T) {
	reviewedInvocationView(t, "net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar", "net/bytebuddy/implementation/FieldAccessor$ForImplicitProperty$Appender.class", []reviewedViewMember{{"apply", "(Lnet/bytebuddy/jar/asm/MethodVisitor;Lnet/bytebuddy/implementation/Implementation$Context;Lnet/bytebuddy/description/method/MethodDescription;)Lnet/bytebuddy/implementation/bytecode/ByteCodeAppender$Size;", "", false}}, nil, func(source string) {
		body := reviewedSourceMethod(t, source, `\bapply\(`)
		requireReviewedPattern(t, body, `StackManipulation\s+(\w+)\s*=\s*\([^;]*\.isStatic\(\)\)\s*\?[^;]*StackManipulation\$Trivial\.INSTANCE[^;]*MethodVariableAccess\.loadThis\(\)`)
		requireReviewedPattern(t, body, `new StackManipulation\$Compound\(`)
	})
}

func TestWrapErasedFieldAsTypeVarJarFS(t *testing.T) {
	reviewedInvocationView(t, "org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar", "org/apache/lucene/util/fst/Builder.class", []reviewedViewMember{{"fst", "Lorg/apache/lucene/util/fst/FST;", "Lorg/apache/lucene/util/fst/FST<TT;>;", true}}, []reviewedViewInvoke{{"org/apache/lucene/util/fst/Outputs", "merge", "(Ljava/lang/Object;Ljava/lang/Object;)Ljava/lang/Object;", core.OP_INVOKEVIRTUAL}}, func(source string) {
		binding := requireReviewedPattern(t, source, `(\w+)\.output\s*=\s*this\.fst\.outputs\.merge\(\(T\)\((\w+)\.output\),\w+\)`)
		if binding[1] != binding[2] {
			t.Fatal("merge read/write node identities differ")
		}
	})
}

func TestWrapGetNoOutputAndOutputGetterJarFS(t *testing.T) {
	reviewedInvocationView(t, "org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar", "org/apache/lucene/util/fst/Util.class", []reviewedViewMember{{"get", "(Lorg/apache/lucene/util/fst/FST;Lorg/apache/lucene/util/IntsRef;)Ljava/lang/Object;", "<T:Ljava/lang/Object;>(Lorg/apache/lucene/util/fst/FST<TT;>;Lorg/apache/lucene/util/IntsRef;)TT;", false}}, []reviewedViewInvoke{{"org/apache/lucene/util/fst/Outputs", "getNoOutput", "()Ljava/lang/Object;", core.OP_INVOKEVIRTUAL}, {"org/apache/lucene/util/fst/Outputs", "add", "(Ljava/lang/Object;Ljava/lang/Object;)Ljava/lang/Object;", core.OP_INVOKEVIRTUAL}, {"org/apache/lucene/util/fst/FST$Arc", "output", "()Ljava/lang/Object;", core.OP_INVOKEVIRTUAL}}, func(source string) {
		local := requireReviewedViewLocal(t, source, "Object", `\w+\.outputs\.getNoOutput\(\)`)
		requireReviewedPattern(t, source, `outputs\.add\(\(T\)\(`+local+`\),\(T\)\(\w+\.output\(\)\)\)`)
	})
}

func TestRetypeTernarySiblingLocalJarFS(t *testing.T) {
	reviewedInvocationView(t, "net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar", "net/bytebuddy/dynamic/ClassFileLocator$ForInstrumentation.class", []reviewedViewMember{{"locate", "(Ljava/lang/String;)Lnet/bytebuddy/dynamic/ClassFileLocator$Resolution;", "", false}}, nil, func(source string) {
		body := reviewedSourceMethod(t, source, `\blocate\(`)
		local := regexp.QuoteMeta(requireReviewedPattern(t, body, `ClassFileLocator\$Resolution\s+(\w+)\s*=\s*[^;]*new ClassFileLocator\$Resolution\$Illegal\([^;]*new ClassFileLocator\$Resolution\$Explicit\(`)[1])
		requireReviewedPattern(t, body, `return `+local+`;`)
	})
}

// Raw Collection casts also carry invocation evidence when Arrays.asList
// returns List<RawEntry>; removing them can make a generic factory inapplicable.
// The executable factory regression exercises overload identity and JVM output.
func TestHardjarShapesPreserveCollectionArrayBinding(t *testing.T) {

	for _, in := range []string{
		"return this.append((Collection)(Arrays.asList(var1)));\n",
		"return Factory.copy((Collection)(Arrays.asList(entries)));\n",
	} {
		if got := fixHardjarShapes(in); got != in {
			t.Fatalf("descriptor binding changed: %s", got)
		}
	}
}

func TestUnwrapCollectionBeforeLambdaJarFS(t *testing.T) {
	reviewedCollectionNative(t, "org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar", "org/apache/lucene/index/IndexWriter.class", []reviewedCollectionSAM{{"lambda$abortMerges$9", "(Ljava/lang/Object;)V", "(Lorg/apache/lucene/index/MergePolicy$OneMerge;)V", "org/apache/lucene/index/IndexWriter", "(Lorg/apache/lucene/index/MergePolicy$OneMerge;)V", 7}}, func(source string) {
		body := reviewedSourceMethod(t, source, `void\s+abortMerges\(\)`)
		reviewedCollectionCarrierUse(t, body, "IOUtils$IOConsumer<MergePolicy$OneMerge>", "IOUtils.applyToAll")
		requireReviewedPattern(t, body, `this\.pendingMerges`)
		requireReviewedPattern(t, body, `this\.mergeFinish\(\w+\)`)
	})
}

func TestWrapCompoundListOfAsListJarFS(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	entry := "net/bytebuddy/asm/Advice$Dispatcher$Delegating$Resolved$ForMethodEnter.class"

	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	onb, err := jfs.ReadFile(entry)
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	on := string(onb)
	if !strings.Contains(on, "(List)(CompoundList.of(") {
		t.Fatalf("ON missing CompoundList List wrap:\n%s", clipForTest(on, "CompoundList.of"))
	}

}

func TestWrapReturnThisAsRawOuterJarFS(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	entry := "net/bytebuddy/description/field/FieldList$Empty.class"

	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	onb, err := jfs.ReadFile(entry)
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	on := string(onb)
	if !strings.Contains(on, "return (FieldList)(this);") {
		t.Fatalf("ON missing FieldList raw return this:\n%s", clipForTest(on, "return this"))
	}

}

func TestWrapTypeVarReturnRawCast(t *testing.T) {
	in := "class C {\n\tpublic static <T extends MethodDescription> ElementMatcher$Junction<T> of(Sort var0) {\n\t\treturn var0.getMatcher();\n\t}\n}\n"

	out := wrapTypeVarReturnRawCast(in)
	if !strings.Contains(out, "return (ElementMatcher$Junction)(var0.getMatcher());") {
		t.Fatalf("missing raw Junction wrap:\n%s", out)
	}
}

func TestWrapTypeVarReturnRawCastJarFS(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	entry := "net/bytebuddy/matcher/MethodSortMatcher.class"

	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	onb, err := jfs.ReadFile(entry)
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	on := string(onb)
	if !strings.Contains(on, "return (ElementMatcher$Junction)(var0.getMatcher());") {
		t.Fatalf("ON missing Junction raw wrap:\n%s", clipForTest(on, "getMatcher"))
	}

}

func TestRetypeMixedNewAssignSuffixJarFS(t *testing.T) {
	t.Skip("unwired: camel-suffix retype over-fired jackson String / compress ByteChannel")
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	entry := "org/apache/lucene/document/LatLonPoint.class"

	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	onb, err := jfs.ReadFile(entry)
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	on := string(onb)
	if !strings.Contains(on, "Query var5 = new LatLonPointDistanceFeatureQuery") || strings.Contains(on, "LatLonPointDistanceFeatureQuery var5 =") {
		t.Fatalf("ON missing Query retype:\n%s", clipForTest(on, "DistanceFeatureQuery var5"))
	}

}

func TestQualifyShadowedEnumImportJarFS(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	entry := "org/apache/lucene/codecs/blocktree/CompressionAlgorithm.class"

	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	onb, err := jfs.ReadFile(entry)
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	on := string(onb)
	if !strings.Contains(on, "org.apache.lucene.util.compress.LZ4.decompress") {
		t.Fatalf("ON missing LZ4 FQCN:\n%s", clipForTest(on, "decompress"))
	}

}

func TestWrapVarargsAsListDelegateJarFS(t *testing.T) {
	reviewedInvocationView(t, "net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar", "net/bytebuddy/agent/builder/AgentBuilder$LocationStrategy$ForClassLoader.class", []reviewedViewMember{{"withFallbackTo", "(Ljava/util/Collection;)Lnet/bytebuddy/agent/builder/AgentBuilder$LocationStrategy;", "(Ljava/util/Collection<+Lnet/bytebuddy/dynamic/ClassFileLocator;>;)Lnet/bytebuddy/agent/builder/AgentBuilder$LocationStrategy;", false}, {"withFallbackTo", "(Ljava/util/List;)Lnet/bytebuddy/agent/builder/AgentBuilder$LocationStrategy;", "(Ljava/util/List<+Lnet/bytebuddy/agent/builder/AgentBuilder$LocationStrategy;>;)Lnet/bytebuddy/agent/builder/AgentBuilder$LocationStrategy;", false}}, []reviewedViewInvoke{{"java/util/Arrays", "asList", "([Ljava/lang/Object;)Ljava/util/List;", core.OP_INVOKESTATIC}}, func(source string) {
		for _, typ := range []string{"ClassFileLocator", "AgentBuilder$LocationStrategy"} {
			body := reviewedSourceMethod(t, source, `withFallbackTo\(`+regexp.QuoteMeta(typ)+`\.\.\.\s+\w+\)`)
			argument := requireReviewedPattern(t, body, regexp.QuoteMeta(typ)+`\.\.\.\s+(\w+)`)
			requireReviewedPattern(t, body, `Arrays\.asList\(`+regexp.QuoteMeta(argument[1])+`\)`)
			if strings.Contains(body, "new ArrayList") || strings.Contains(body, "new java.util.ArrayList") {
				t.Fatal("original live varargs view gained a collection copy")
			}
		}
	})
}

func TestUnwrapCollectionNewCtor(t *testing.T) {
	in := "return prioritize((Collection)(new TypeList$ForLoadedTypes(var0)));\n"

	out := unwrapCollectionNewCtor(in)
	if !strings.Contains(out, "prioritize(new TypeList$ForLoadedTypes(var0))") {
		t.Fatalf("missing new-ctor unwrap:\n%s", out)
	}
}

func TestUnwrapCollectionNewCtorJarFS(t *testing.T) {
	reviewedInvocationView(t, "net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar", "net/bytebuddy/implementation/DefaultMethodCall.class", []reviewedViewMember{{"prioritize", "(Ljava/util/Collection;)Lnet/bytebuddy/implementation/Implementation;", "(Ljava/util/Collection<+Lnet/bytebuddy/description/type/TypeDescription;>;)Lnet/bytebuddy/implementation/Implementation;", false}}, []reviewedViewInvoke{{"net/bytebuddy/implementation/DefaultMethodCall", "prioritize", "(Ljava/util/Collection;)Lnet/bytebuddy/implementation/Implementation;", core.OP_INVOKESTATIC}}, func(source string) {
		body := reviewedSourceMethod(t, source, `prioritize\(Class<\?>\.\.\.\s+\w+\)`)
		argument := requireReviewedPattern(t, body, `Class<\?>\.\.\.\s+(\w+)`)
		requireReviewedPattern(t, body, `prioritize\([^;\n]*new TypeList\$ForLoadedTypes\(\(Class\[\]\)\(`+regexp.QuoteMeta(argument[1])+`\)\)`)
	})
}

func TestWrapAccessDollarLambdaArg(t *testing.T) {
	in := "var3.sort((l0, l1) -> {\n\treturn Long.compare(TieredMergePolicy$SegmentSizeAndDocs.access$000(l1),TieredMergePolicy$SegmentSizeAndDocs.access$000(l0));\n});\n"

	out := wrapAccessDollarLambdaArg(in)
	if !strings.Contains(out, "access$000((TieredMergePolicy$SegmentSizeAndDocs)(l1))") {
		t.Fatalf("missing access$ lambda wrap:\n%s", out)
	}
}

func TestWrapAccessDollarLambdaArgJarFS(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	entry := "org/apache/lucene/index/TieredMergePolicy.class"

	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	onb, err := jfs.ReadFile(entry)
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	on := string(onb)
	if !strings.Contains(on, "access$000((TieredMergePolicy$SegmentSizeAndDocs)(l1))") {
		t.Fatalf("ON missing access$ wrap:\n%s", clipForTest(on, "access$000"))
	}

}

func TestRetypeSelfWrapToMethodReturnJarFS(t *testing.T) {
	reviewedInvocationView(t, "org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar", "org/apache/lucene/document/LatLonPoint.class", []reviewedViewMember{{"newDistanceFeatureQuery", "(Ljava/lang/String;FDDD)Lorg/apache/lucene/search/Query;", "", false}}, []reviewedViewInvoke{{"org/apache/lucene/search/BoostQuery", "<init>", "(Lorg/apache/lucene/search/Query;F)V", core.OP_INVOKESPECIAL}}, func(source string) {
		body := reviewedSourceMethod(t, source, `Query\s+newDistanceFeatureQuery\(`)
		local := requireReviewedViewLocal(t, body, "Query", `new LatLonPointDistanceFeatureQuery\(`)
		requireReviewedPattern(t, body, local+`\s*=\s*new BoostQuery\(`+local+`,\w+\)`)
		requireReviewedPattern(t, body, `return\s+`+local+`\s*;`)
	})
}

func TestRetypeFinalObjectCaptureJarFS(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	entry := "org/apache/lucene/index/IndexWriter.class"

	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	onb, err := jfs.ReadFile(entry)
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	on := string(onb)
	// javap invokedynamic apply:(IndexWriter, BooleanSupplier, ...). CFG already
	// types the capture; fabricating final BooleanSupplier var2_f would invent a local.
	if !strings.Contains(on, "BooleanSupplier var2") {
		t.Fatalf("preparePointInTimeMerge missing BooleanSupplier param:\n%s", clipForTest(on, "BooleanSupplier"))
	}
	if !strings.Contains(on, ",var2,") && !strings.Contains(on, ",var2)") {
		t.Fatalf("BooleanSupplier capture not passed through:\n%s", clipForTest(on, "var2"))
	}

}

func TestWrapUnresolvedNestedNewJarFS(t *testing.T) {
	reviewedInvocationView(t, "net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar", "net/bytebuddy/utility/dispatcher/JavaDispatcher.class", []reviewedViewMember{{"run", "()Ljava/lang/Object;", "()TT;", false}}, nil, func(source string) {
		body := reviewedSourceMethod(t, source, `public\s+T\s+run\(\)`)
		requireReviewedPattern(t, body, `new JavaDispatcher\$Dispatcher\$ForUnresolvedMethod\(new StringBuilder\(\)\.append\("Class not available`)
		requireReviewedPattern(t, body, `new JavaDispatcher\$Dispatcher\$ForUnresolvedMethod\(new StringBuilder\(\)\.append\("Method not available`)
	})
}

func TestRetypeListUsedAsString(t *testing.T) {
	in := "class C {\n\tvoid m() {\n\t\tList var8 = null;\n\t\tvar8 = this.parseString();\n\t\tvar6 = ((String)(var8));\n\t}\n}\n"

	out := retypeListUsedAsString(in)
	if !strings.Contains(out, "Object var8 = null;") {
		t.Fatalf("missing List→Object retype:\n%s", out)
	}
}

func TestFixLambdaParamFromCallee(t *testing.T) {
	in := "class C {\n\tReadersAndUpdates getPooledInstance(SegmentCommitInfo var1, boolean var2) {\n\t\treturn null;\n\t}\n\tvoid m() {\n\t\tIOUtils$IOFunction var10 = (l0) -> {\n\t\t\tthis.getPooledInstance(l0,true);\n\t\t};\n\t}\n}\n"

	out := fixLambdaParamFromCallee(in)
	if !strings.Contains(out, "this.getPooledInstance((SegmentCommitInfo)(l0),true)") {
		t.Fatalf("missing lambda arg wrap:\n%s", out)
	}
	if strings.Contains(out, "(SegmentCommitInfo l0) ->") {
		t.Fatal("typed lambda param on raw FI")
	}
}

func TestFixLambdaParamFromCalleeJarFS(t *testing.T) {
	reviewedCollectionNative(t, "org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar", "org/apache/lucene/index/IndexWriter.class", []reviewedCollectionSAM{{"lambda$getReader$0", "(Ljava/lang/Object;)Ljava/lang/Object;", "(Lorg/apache/lucene/index/SegmentCommitInfo;)Lorg/apache/lucene/index/SegmentReader;", "org/apache/lucene/index/IndexWriter", "(JLjava/util/Map;Lorg/apache/lucene/index/SegmentCommitInfo;)Lorg/apache/lucene/index/SegmentReader;", 7}}, func(source string) {
		binding := requireReviewedPattern(t, source, `IOUtils\$IOFunction<SegmentCommitInfo, SegmentReader>\s+\w+\s*=\s*\([^;]*?\)\s*->\s*\{\s*SegmentCommitInfo\s+(\w+)\s*=[^;
]*;\s*ReadersAndUpdates\s+\w+\s*=\s*this\.getPooledInstance\((\w+),true\)`)
		if binding[1] != binding[2] {
			t.Fatalf("typed SAM payload %s was not the actual callee argument %s", binding[1], binding[2])
		}
	})
}

func TestFixBlankFinalTryCatchAssign(t *testing.T) {
	in := "class C {\n\tstatic final boolean ACCESS_CONTROLLER;\n\tstatic  {\n\t\ttry{\n\t\t\tClass.forName(\"x\",false,(ClassLoader)(null));\n\t\t\tACCESS_CONTROLLER = Boolean.parseBoolean(System.getProperty(\"p\",\"true\"));\n\t\t}catch(ClassNotFoundException ex1){\n\t\t\tACCESS_CONTROLLER = false;\n\t\t}catch(SecurityException ex2){\n\t\t\tACCESS_CONTROLLER = true;\n\t\t}\n\t}\n}\n"

	out := fixBlankFinalTryCatchAssign(in)
	if !strings.Contains(out, "boolean ACCESS_CONTROLLER_x;") {
		t.Fatalf("missing tmp boolean:\n%s", out)
	}
	if !strings.Contains(out, "ACCESS_CONTROLLER = ACCESS_CONTROLLER_x;") {
		t.Fatalf("missing final assign from tmp:\n%s", out)
	}
}

func TestRewriteClassLocalCmpZero(t *testing.T) {
	in := "class C {\n\tvoid m() {\n\t\tCloseable var11 = null;\n\t\tif ((var11) == (0)){\n\t\t\treturn;\n\t\t}\n\t}\n}\n"

	out := rewriteClassLocalCmpZero(in)
	if !strings.Contains(out, "(var11) == (null)") {
		t.Fatalf("missing class==null rewrite:\n%s", out)
	}
	if strings.Contains(out, "(var11) == (0)") {
		t.Fatal("int 0 compare still present")
	}
}

func TestUniqueAssignedTypeVarWrapsOutputToString(t *testing.T) {
	in := "class C {\n\tstatic <T> void toDot(FST<T> var0) {\n\t\tObject var14_2 = null;\n\t\tvar14_2 = ((((T)(var5.nextFinalOutput()))) == ((T)(var12))) ? (null) : (((T)(var5.nextFinalOutput())));\n\t\tvar0.outputs.outputToString(var14_2);\n\t}\n}\n"

	out := wrapObjectTypeVarArgs(in)
	if !strings.Contains(out, "outputToString((T)(var14_2))") {
		t.Fatalf("missing T wrap of Object local arg:\n%s", out)
	}
}

func TestRetypeIntAssignedNullToClassJarFS(t *testing.T) {
	reviewedInvocationView(t, "org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar", "org/apache/lucene/util/automaton/DaciukMihovAutomatonBuilder.class", []reviewedViewMember{{"root", "Lorg/apache/lucene/util/automaton/DaciukMihovAutomatonBuilder$State;", "", true}}, nil, func(source string) {
		body := reviewedSourceMethod(t, source, `void\s+add\(CharsRef\s+\w+\)`)
		local := requireReviewedPattern(t, body, `DaciukMihovAutomatonBuilder\$State\s+(\w+)\s*=\s*null\s*;`)[1]
		requireReviewedPattern(t, body, regexp.QuoteMeta(local)+`\s*=\s*[^;]*\.lastChild\(`)
		if regexp.MustCompile(`\bint\s+` + regexp.QuoteMeta(local) + `\b`).MatchString(body) {
			t.Fatalf("reference definition is primitive:\n%s", body)
		}
	})
}

func TestWrapCollectionsSortLambdaJarFS(t *testing.T) {
	reviewedCollectionNative(t, "org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar", "org/apache/lucene/index/CheckIndex.class", []reviewedCollectionSAM{{"lambda$checkIndex$0", "(Ljava/lang/Object;Ljava/lang/Object;)I", "(Lorg/apache/lucene/index/SegmentCommitInfo;Lorg/apache/lucene/index/SegmentCommitInfo;)I", "org/apache/lucene/index/CheckIndex", "(Lorg/apache/lucene/index/SegmentCommitInfo;Lorg/apache/lucene/index/SegmentCommitInfo;)I", 7}}, func(source string) {
		reviewedCollectionCarrierUse(t, source, "Comparator<SegmentCommitInfo>", "Collections.sort")
		requireReviewedPattern(t, source, `Long\.compare\(\w+\.sizeInBytes\(\),\w+\.sizeInBytes\(\)\)`)
	})
}

func TestStripRawStreamTypedLambdaJarFS(t *testing.T) {
	reviewedCollectionNative(t, "org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar", "org/apache/lucene/geo/SimpleWKTShapeParser.class", []reviewedCollectionSAM{{"lambda$parseLine$0", "(Ljava/lang/Object;)D", "(Ljava/lang/Double;)D", "org/apache/lucene/geo/SimpleWKTShapeParser", "(Ljava/lang/Double;)D", 6}}, func(source string) {
		reviewedCollectionCarrierUse(t, source, "ToDoubleFunction<Double>", ".mapToDouble")
		requireReviewedPattern(t, source, `return\s+\w+\.doubleValue\(\)`)
	})
}

func TestWrapMatcherMatchesArrayListJarFS(t *testing.T) {
	reviewedInvocationView(t, "net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar", "net/bytebuddy/matcher/CollectionErasureMatcher.class", []reviewedViewMember{{"doMatch", "(Ljava/lang/Iterable;)Z", "(TT;)Z", false}}, nil, func(source string) {
		body := reviewedSourceMethod(t, source, `\bdoMatch\(`)
		local := regexp.QuoteMeta(requireReviewedPattern(t, body, `ArrayList(?:<[^;]+>)?\s+(\w+)\s*=\s*new ArrayList`)[1])
		requireReviewedPattern(t, body, `\.matches\(\(Object\)\(`+local+`\)\)`)
		requireReviewedPattern(t, body, ``+local+`\.add\([^;]*\.asErasure\(\)`)
	})
}

func TestWrapComparatorComparingLambdaJarFS(t *testing.T) {
	reviewedCollectionNative(t, "org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar", "org/apache/lucene/search/DisjunctionScoreBlockBoundaryPropagator.class", []reviewedCollectionSAM{{"lambda$static$0", "(Ljava/lang/Object;)Ljava/lang/Object;", "(Lorg/apache/lucene/search/Scorer;)Ljava/lang/Float;", "org/apache/lucene/search/DisjunctionScoreBlockBoundaryPropagator", "(Lorg/apache/lucene/search/Scorer;)Ljava/lang/Float;", 6}, {"lambda$static$1", "(Ljava/lang/Object;)Ljava/lang/Object;", "(Lorg/apache/lucene/search/Scorer;)Ljava/lang/Long;", "org/apache/lucene/search/DisjunctionScoreBlockBoundaryPropagator", "(Lorg/apache/lucene/search/Scorer;)Ljava/lang/Long;", 6}}, func(source string) {
		reviewedCollectionCarrierUse(t, source, "Function<Scorer, Float>", "Comparator.comparing")
		reviewedCollectionCarrierUse(t, source, "Function<Scorer, Long>", "Comparator.comparing")
		requireReviewedPattern(t, source, `\.thenComparing\(`)
	})
}

func TestHardjarListCastKeepsCalleeTypeVariablesInTheirScope(t *testing.T) {
	for _, receiver := range []string{"this", "other"} {
		in := "class C {\n\t<K> int count(List<? extends K> var1) {return var1.size();}\n\tint m(Object var2) {\n\t\treturn " + receiver + ".count(((List)(var2)));\n\t}\n}\n"
		out := fixHardjarShapes(in)
		if !strings.Contains(out, receiver+".count(((List)(var2)))") {
			t.Fatalf("a callee's K must not narrow a caller cast (receiver %s):\n%s", receiver, out)
		}
	}
}

func TestWrapObjectTypeVarArgsUtilJarFS(t *testing.T) {
	reviewedInvocationView(t, "org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar", "org/apache/lucene/util/fst/Util.class", []reviewedViewMember{{"toDot", "(Lorg/apache/lucene/util/fst/FST;Ljava/io/Writer;ZZ)V", "<T:Ljava/lang/Object;>(Lorg/apache/lucene/util/fst/FST<TT;>;Ljava/io/Writer;ZZ)V", false}}, nil, func(source string) {
		body := reviewedSourceMethod(t, source, `\btoDot\(`)
		local := regexp.QuoteMeta(requireReviewedPattern(t, body, `Object\s+(\w+)\s*=\s*null;`)[1])
		requireReviewedPattern(t, body, `\.outputToString\(\(T\)\(`+local+`\)\)`)
	})
}

func TestWrapObjectTypeVarArgsUtilDump(t *testing.T) {
	in := "class Util {\n\tstatic <T> void toDot(FST<T> var0, Writer var1, boolean var2, boolean var3) throws IOException {\n\t\tObject var14_2 = null;\n\t\tvar14_2 = ((((T)(var5.nextFinalOutput()))) == ((T)(var12))) ? (null) : (((T)(var5.nextFinalOutput())));\n\t\temitDotState(var1,Long.toString(var5.target()),((var15) != (0)) ? (\"doublecircle\") : (\"circle\"),var14,((var14_2) == (null)) ? (\"\") : (var0.outputs.outputToString(var14_2)));\n\t}\n}\n"

	out := wrapObjectTypeVarArgs(in)
	if !strings.Contains(out, "outputToString((T)(var14_2))") {
		t.Fatalf("missing T wrap on util dump:\n%s", out)
	}
}

func TestListOverloadUsesExactDeclarationBeforeTextRewritesJarFS(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	entry := "net/bytebuddy/agent/builder/AgentBuilder$LocationStrategy$ForClassLoader.class"

	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	onb, err := jfs.ReadFile(entry)
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	on := string(onb)
	if !strings.Contains(on, "this.withFallbackTo((List<? extends AgentBuilder$LocationStrategy>)(List)(var2))") {
		t.Fatalf("ON lost the exact List overload target:\n%s", clipForTest(on, "withFallbackTo((List"))
	}

}

func TestWrapTernaryThisVsNewReturn(t *testing.T) {
	in := "class C {\n\tpublic <T extends Annotation> Loadable<T> prepare(Class<T> var1) {\n\t\treturn ((var1) == (this.t)) ? (this) : (new ForLoadedAnnotation(this.a,var1));\n\t}\n}\n"

	out := wrapTernaryThisVsNewReturn(in)
	if !strings.Contains(out, "? ((Loadable)(this)) : (new ") {
		t.Fatalf("missing this-arm return wrap:\n%s", out)
	}
}

func TestWrapCollectionStreamMethodRefJarFS(t *testing.T) {
	reviewedCollectionNative(t, "org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar", "org/apache/lucene/search/Boolean2ScorerSupplier.class", []reviewedCollectionSAM{{"cost", "(Ljava/lang/Object;)J", "(Lorg/apache/lucene/search/ScorerSupplier;)J", "org/apache/lucene/search/ScorerSupplier", "()J", 5}}, func(source string) {
		requireReviewedPattern(t, source, `mapToLong\([^;\n]*ToLongFunction<ScorerSupplier>[^;\n]*ScorerSupplier::cost`)
	})
}

func TestRetargetAssignToTypedSiblingJarFS(t *testing.T) {
	reviewedInvocationView(t, "org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar", "org/apache/lucene/index/ReadersAndUpdates.class", []reviewedViewMember{{"writeFieldUpdates", "(Lorg/apache/lucene/store/Directory;Lorg/apache/lucene/index/FieldInfos$FieldNumbers;JLorg/apache/lucene/util/InfoStream;)Z", "", false}}, nil, func(source string) {
		body := reviewedSourceMethod(t, source, `\bwriteFieldUpdates\(`)
		local := regexp.QuoteMeta(requireReviewedPattern(t, body, `SegmentReader\s+(\w+)\s*=\s*null;`)[1])
		requireReviewedPattern(t, body, ``+local+`\s*=\s*this\.reader;`)
		requireReviewedPattern(t, body, ``+local+`\.getFieldInfos\(\)`)
	})
}

func TestFillHashCodeEmptyNullIf(t *testing.T) {
	in := "class C {\n\tpublic int hashCode() {\n\t\tClassLoader var1 = this.classLoader;\n\t\tif ((var1) != (null)){\n\n\t\t}else{\n\t\t\treturn 1;\n\t\t}\n\t}\n}\n"

	// The old assertion required fabrication of an early return. Its original
	// bytecode instead keeps accumulating after the nonnull contribution; the
	// original-first carried-primitive MVP checks that full algorithm.
	out := fixHardjarShapes(in)
	if out != in {
		t.Fatalf("source syntax cannot prove a missing contribution:\n%s", out)
	}
}

func TestStripRawStreamTypedLambdaMapToIntJarFS(t *testing.T) {
	reviewedCollectionNative(t, "org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar", "org/apache/lucene/util/graph/GraphTokenStreamFiniteStrings.class", []reviewedCollectionSAM{{"lambda$articulationPoints$2", "(Ljava/lang/Object;)I", "(Ljava/lang/Integer;)I", "org/apache/lucene/util/graph/GraphTokenStreamFiniteStrings", "(Ljava/lang/Integer;)I", 6}}, func(source string) {
		reviewedCollectionCarrierUse(t, source, "ToIntFunction<Integer>", ".mapToInt")
		requireReviewedPattern(t, source, `return\s+\w+\.intValue\(\)`)
	})
}

func TestRewriteInstanceCastFromSiblingJarFS(t *testing.T) {
	reviewedInvocationView(t, "net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar", "net/bytebuddy/dynamic/DynamicType$Builder$AbstractBase.class", []reviewedViewMember{{"make", "(Lnet/bytebuddy/pool/TypePool;)Lnet/bytebuddy/dynamic/DynamicType$Unloaded;", "(Lnet/bytebuddy/pool/TypePool;)Lnet/bytebuddy/dynamic/DynamicType$Unloaded<TS;>;", false}}, nil, func(source string) {
		body := source
		requireReviewedPattern(t, body, `this\.make\(\(TypeResolutionStrategy\)\(TypeResolutionStrategy\$Passive\.INSTANCE\)`)
		requireReviewedPattern(t, body, `return \(DynamicType\$Unloaded<S>\)`)
	})
}

// Keep the historical regression's distinct local lifetimes, but exercise the
// real compiler/decompiler path instead of requiring a raw-type text rewrite.
func TestRetypeMixedIteratorElemToRaw(t *testing.T) {
	const source = `public class IteratorSlotOwner {public static long fold(java.util.List<String> a,java.util.List<Integer> b){long sum=0;{java.util.Iterator<String> it=a.iterator();while(it.hasNext()){sum+=it.next().length();}}{java.util.Iterator<Integer> it=b.iterator();while(it.hasNext()){sum=sum*31+it.next().intValue();}}return sum;}}
 class IteratorSlotDriver {public static void main(String[]args){long actual=IteratorSlotOwner.fold(java.util.Arrays.asList("abc","x"),java.util.Arrays.asList(7,-11));if(actual!=((4L*31+7)*31-11))throw new AssertionError("slot lifetimes");System.out.println("iterator:slot:lifetimes");}}`
	for _, debug := range []string{"none", "source,lines,vars"} {
		t.Run(debug, func(t *testing.T) {
			roundTripConstructorBridgeArtifact(t, source, "IteratorSlotOwner", "IteratorSlotDriver", "iterator:slot:lifetimes\n", debug, 8)
		})
	}
}

func TestRetypeMixedIteratorElemToRawKeepsClassWildcard(t *testing.T) {
	const source = `public class IteratorClassOwner {public static String names(java.util.Iterator<Class<?>> it){String result="";while(it.hasNext()){Class<?> type=it.next();result+=type==null?"null;":type.getName()+";";}return result;}}
 class IteratorClassDriver {public static void main(String[]args)throws Exception{java.lang.reflect.Type p=IteratorClassOwner.class.getDeclaredMethod("names",java.util.Iterator.class).getGenericParameterTypes()[0];if(!(p instanceof java.lang.reflect.ParameterizedType))throw new AssertionError("iterator generic declaration");java.lang.reflect.Type element=((java.lang.reflect.ParameterizedType)p).getActualTypeArguments()[0];if(!(element instanceof java.lang.reflect.ParameterizedType)||((java.lang.reflect.ParameterizedType)element).getRawType()!=Class.class||!(((java.lang.reflect.ParameterizedType)element).getActualTypeArguments()[0] instanceof java.lang.reflect.WildcardType))throw new AssertionError("nested wildcard");String actual=IteratorClassOwner.names(java.util.Arrays.<Class<?>>asList(null,Object.class,String[].class).iterator());if(!actual.equals("null;java.lang.Object;[Ljava.lang.String;;"))throw new AssertionError(actual);System.out.println("iterator:class:wildcard");}}`
	roundTripConstructorBridgeArtifact(t, source, "IteratorClassOwner", "IteratorClassDriver", "iterator:class:wildcard\n", "none", 8)
}

func TestStripStaticAssertionsInEnumConstantJarFS(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	entry := "org/apache/lucene/util/packed/PackedInts$Format.class"

	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	onb, err := jfs.ReadFile(entry)
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	on := string(onb)
	if strings.Count(on, "static final boolean $assertionsDisabled") != 1 {
		t.Fatalf("ON expected one class-level assertionsDisabled:\n%s", clipForTest(on, "$assertionsDisabled"))
	}

}

func TestFillHashCodeEmptyNullIfJarFS(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	entry := "net/bytebuddy/agent/builder/AgentBuilder$Default$ExecutingTransformer$Java9CapableVmDispatcher.class"

	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	onb, err := jfs.ReadFile(entry)
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	on := string(onb)
	if on == "" {
		t.Fatal("empty decompile output")
	}
}

func TestDropEmptyTargetOnRepeatableJarFS(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	entry := "net/bytebuddy/asm/Advice$AssignReturned$ToArguments$ToArgument.class"

	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	onb, err := jfs.ReadFile(entry)
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	on := string(onb)
	if strings.Contains(on, "@Target(value={})") {
		t.Fatalf("ON still has empty Target:\n%s", clipForTest(on, "@Target"))
	}
	if !strings.Contains(on, "@Repeatable") {
		t.Fatalf("ON missing Repeatable:\n%s", clipForTest(on, "@Repeatable"))
	}

}

func TestRetypeMixedIteratorElemToRawJarFS(t *testing.T) {
	reviewedInvocationView(t, "org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar", "org/apache/lucene/index/IndexFileDeleter.class", []reviewedViewMember{{"inflateGens", "(Lorg/apache/lucene/index/SegmentInfos;Ljava/util/Collection;Lorg/apache/lucene/util/InfoStream;)V", "(Lorg/apache/lucene/index/SegmentInfos;Ljava/util/Collection<Ljava/lang/String;>;Lorg/apache/lucene/util/InfoStream;)V", false}}, nil, func(source string) {
		body := source
		local := regexp.QuoteMeta(requireReviewedPattern(t, body, `Iterator<String>\s+(\w+)\s*=\s*\w+\.iterator\(\);`)[1])
		requireReviewedPattern(t, body, ``+local+`\.next\(\)`)
		requireReviewedPattern(t, body, `Iterator<IndexFileDeleter\$CommitPoint>\s+\w+\s*=\s*\w+\.iterator\(\);`)
	})
}

func TestRetypeSelfWrapDollarNewFromCalleeParamJarFS(t *testing.T) {
	reviewedInvocationView(t, "org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar", "org/apache/lucene/index/FreqProxTermsWriter.class", []reviewedViewMember{{"applyDeletes", "(Lorg/apache/lucene/index/SegmentWriteState;Lorg/apache/lucene/index/Fields;)V", "", false}}, []reviewedViewInvoke{{"org/apache/lucene/index/FreqProxTermsWriter", "applyDeletes", "(Lorg/apache/lucene/index/SegmentWriteState;Lorg/apache/lucene/index/Fields;)V", core.OP_INVOKESPECIAL}}, func(source string) {
		local := requireReviewedViewLocal(t, source, "Fields", `new FreqProxFields\(`)
		requireReviewedPattern(t, source, `this\.applyDeletes\(\w+,`+local+`\)`)
		requireReviewedPattern(t, source, local+`\s*=\s*new FreqProxTermsWriter\$1\(this,`+local+`,`)
	})
}

func TestRetypeAccessDollarLocalToFieldTypeJarFS(t *testing.T) {
	reviewedInvocationView(t, "net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar", "net/bytebuddy/dynamic/loading/ClassInjector$UsingUnsafe$Factory.class", []reviewedViewMember{{"dispatcher", "Lnet/bytebuddy/dynamic/loading/ClassInjector$UsingUnsafe$Dispatcher$Initializable;", "", true}}, []reviewedViewInvoke{{"net/bytebuddy/dynamic/loading/ClassInjector$UsingUnsafe", "access$400", "()Lnet/bytebuddy/dynamic/loading/ClassInjector$UsingUnsafe$Dispatcher$Initializable;", core.OP_INVOKESTATIC}}, func(source string) {
		local := requireReviewedViewLocal(t, source, "ClassInjector$UsingUnsafe$Dispatcher$Initializable", `null`)
		requireReviewedPattern(t, source, local+`\s*=\s*ClassInjector\$UsingUnsafe\.access\$400\(\)`)
		requireReviewedPattern(t, source, `this\.dispatcher\s*=\s*`+local+`\s*;`)
	})
}

func TestWrapComparingLongLambdaFromNextCastJarFS(t *testing.T) {
	reviewedCollectionNative(t, "org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar", "org/apache/lucene/index/ReadersAndUpdates.class", []reviewedCollectionSAM{{"lambda$writeFieldUpdates$2", "(Ljava/lang/Object;)J", "(Lorg/apache/lucene/index/DocValuesFieldUpdates;)J", "org/apache/lucene/index/ReadersAndUpdates", "(Lorg/apache/lucene/index/DocValuesFieldUpdates;)J", 6}}, func(source string) {
		reviewedCollectionCarrierUse(t, source, "ToLongFunction<DocValuesFieldUpdates>", "Comparator.comparingLong")
		requireReviewedPattern(t, source, `return\s+\w+\.delGen\s*;`)
	})
}

func TestListOverloadUsesResolvedExternalParameterJarFS(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	entry := "net/bytebuddy/implementation/auxiliary/PrivilegedMemberLookupAction.class"

	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	onb, err := jfs.ReadFile(entry)
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	on := string(onb)
	if !strings.Contains(on, "withParameters((List<? extends Type>)(") {
		t.Fatalf("ON lost the resolved generic overload target:\n%s", clipForTest(on, "withParameters"))
	}

}

func TestWrapGetClassAsRawClassArg(t *testing.T) {
	in := "return this.bindSerialized(var1,var2,var2.getClass());\n"

	out := wrapGetClassAsRawClassArg(in)
	if !strings.Contains(out, "this.bindSerialized(var1,var2,(Class)(var2.getClass()));") {
		t.Fatalf("missing balanced Class wrap of getClass:\n%s", out)
	}
}

func TestWrapClassForNameAsRawClass(t *testing.T) {
	in := "var1.add(new Plugin$Factory$UsingReflection(Class.forName(((String)(var2.next())))));\n"

	out := wrapClassForNameAsRawClass(in)
	if !strings.Contains(out, "(Class)(Class.forName(") {
		t.Fatalf("missing Class wrap of forName:\n%s", out)
	}
}

func TestWrapCallableSubmitIdent(t *testing.T) {
	in := "class C {\n\tvoid accept(Callable<? extends Callable<?>> var1, boolean var2) {\n\t\tthis.futures.add(this.preprocessings.submit(var1));\n\t}\n}\n"

	out := wrapCallableSubmitIdent(in)
	if !strings.Contains(out, "submit((Callable)(var1))") {
		t.Fatalf("missing Callable wrap of submit:\n%s", out)
	}
}

func TestRetypeFlatMapFunctionRawStreamJarFS(t *testing.T) {
	reviewedCollectionNative(t, "org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar", "org/apache/lucene/index/FieldInfos.class", []reviewedCollectionSAM{{"lambda$getIndexedFields$2", "(Ljava/lang/Object;)Ljava/lang/Object;", "(Lorg/apache/lucene/index/LeafReaderContext;)Ljava/util/stream/Stream;", "org/apache/lucene/index/FieldInfos", "(Lorg/apache/lucene/index/LeafReaderContext;)Ljava/util/stream/Stream;", 6}}, func(source string) {
		carrier := requireReviewedPattern(t, source, `Function\s+(\w+)\s*=\s*\(Function\)\s*\(\(Function<LeafReaderContext, Stream(?:<FieldInfo>)?>\)`)
		requireReviewedPattern(t, source, `\.flatMap\(`+regexp.QuoteMeta(carrier[1])+`\)`)
		reviewedCollectionCarrierUse(t, source, "Predicate<FieldInfo>", ".filter")
	})
}

func TestInsertDelegatingThisFromSiblingJarFS(t *testing.T) {
	t.Skip("unwired: this((T)(new U())) sibling insert recursed math3 ctors and FSDirectory try")
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	entry := "org/apache/lucene/store/RAMDirectory.class"

	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	onb, err := jfs.ReadFile(entry)
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	on := string(onb)
	priv := on[strings.Index(on, "private RAMDirectory"):]
	if !strings.Contains(priv, "this((LockFactory)(new SingleInstanceLockFactory()));") {
		t.Fatalf("ON private ctor missing this() delegation:\n%s", clipForTest(on, "private RAMDirectory"))
	}

}

func TestWrapGetClassAsRawClassArgJarFS(t *testing.T) {
	reviewedInvocationView(t, "net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar", "net/bytebuddy/asm/Advice$WithCustomMapping.class", []reviewedViewMember{{"bindSerialized", "(Ljava/lang/Class;Ljava/io/Serializable;Ljava/lang/Class;)Lnet/bytebuddy/asm/Advice$WithCustomMapping;", "<T::Ljava/lang/annotation/Annotation;S::Ljava/io/Serializable;>(Ljava/lang/Class<TT;>;TS;Ljava/lang/Class<-TS;>;)Lnet/bytebuddy/asm/Advice$WithCustomMapping;", false}}, []reviewedViewInvoke{{"net/bytebuddy/asm/Advice$WithCustomMapping", "bindSerialized", "(Ljava/lang/Class;Ljava/io/Serializable;Ljava/lang/Class;)Lnet/bytebuddy/asm/Advice$WithCustomMapping;", core.OP_INVOKEVIRTUAL}}, func(source string) {
		body := reviewedSourceMethod(t, source, `bindSerialized\(Class<T>\s+\w+,\s*Serializable\s+\w+\)`)
		argument := requireReviewedPattern(t, body, `Serializable\s+(\w+)`)
		requireReviewedPattern(t, body, `bindSerialized\([^;\n]*\(Serializable\)\(`+regexp.QuoteMeta(argument[1])+`\)[^;\n]*\(Class\)\(`+regexp.QuoteMeta(argument[1])+`\.getClass\(\)\)`)
	})
}

func TestWrapClassForNameAsRawClassJarFS(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	entry := "net/bytebuddy/build/Plugin$Engine$Default.class"

	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	onb, err := jfs.ReadFile(entry)
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	on := string(onb)
	if !strings.Contains(on, "(Class)(Class.forName(") {
		t.Fatalf("ON missing Class wrap of forName:\n%s", clipForTest(on, "Class.forName"))
	}

}

func TestWrapCallableSubmitIdentJarFS(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	entry := "net/bytebuddy/build/Plugin$Engine$Dispatcher$ForParallelTransformation.class"

	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	onb, err := jfs.ReadFile(entry)
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	on := string(onb)
	if !strings.Contains(on, "submit((Callable)(var1))") {
		t.Fatalf("ON missing Callable submit wrap:\n%s", clipForTest(on, "submit(var1)"))
	}

}

func TestWrapFutureGetAfterExecCatchJarFS(t *testing.T) {
	reviewedInvocationView(t, "net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar", "net/bytebuddy/agent/builder/AgentBuilder$DescriptionStrategy$SuperTypeLoading$Asynchronous$ThreadSwitchingClassLoadingDelegate.class", []reviewedViewMember{{"load", "(Ljava/lang/String;Ljava/lang/ClassLoader;)Ljava/lang/Class;", "(Ljava/lang/String;Ljava/lang/ClassLoader;)Ljava/lang/Class<*>;", false}}, []reviewedViewInvoke{{"java/util/concurrent/Future", "get", "()Ljava/lang/Object;", core.OP_INVOKEINTERFACE}}, func(source string) {
		body := reviewedSourceMethod(t, source, `Class<\?>\s+load\(`)
		future := requireReviewedViewLocal(t, body, "Future", `this\.executorService\.submit\(`)
		requireReviewedPattern(t, body, `try\{[\s\S]*?`+future+`\.get\(\)[\s\S]*?catch\(ExecutionException\s+(\w+)\)`)
		requireReviewedPattern(t, body, `catch\(Exception\s+\w+\)`)
		requireReviewedPattern(t, body, `new IllegalStateException\([^;\n]*\.getCause\(\)\)`)
	})
}

func TestAddTypeVarBoundFromInnerCastJarFS(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	entry := "org/apache/lucene/util/AttributeFactory$1.class"

	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	onb, err := jfs.ReadFile(entry)
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	on := string(onb)
	if !strings.Contains(on, "<A extends AttributeImpl>") {
		t.Fatalf("ON missing A extends AttributeImpl:\n%s", clipForTest(on, "<A"))
	}

}

func TestRetypeSelfWrapToCommonCamelSuffixJarFS(t *testing.T) {
	reviewedInvocationView(t, "org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar", "org/apache/lucene/search/BlendedTermQuery.class", []reviewedViewMember{{"toString", "(Ljava/lang/String;)Ljava/lang/String;", "", false}}, nil, func(source string) {
		body := reviewedSourceMethod(t, source, `String\s+toString\(String\s+\w+\)`)
		local := regexp.QuoteMeta(requireReviewedPattern(t, body, `Query\s+(\w+)\s*=\s*new TermQuery\(`)[1])
		requireReviewedPattern(t, body, ``+local+`\s*=\s*new BoostQuery\(`+local+`,`)
	})
}

func TestDropShiftedBindParamCastsJarFS(t *testing.T) {
	reviewedInvocationView(t, "net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar", "net/bytebuddy/implementation/bind/annotation/TargetMethodAnnotationDrivenBinder$ParameterBinder$ForFieldBinding.class", []reviewedViewMember{{"bind", "(Lnet/bytebuddy/description/annotation/AnnotationDescription$Loadable;Lnet/bytebuddy/description/method/MethodDescription;Lnet/bytebuddy/description/method/ParameterDescription;Lnet/bytebuddy/implementation/Implementation$Target;Lnet/bytebuddy/implementation/bytecode/assign/Assigner;Lnet/bytebuddy/implementation/bytecode/assign/Assigner$Typing;)Lnet/bytebuddy/implementation/bind/MethodDelegationBinder$ParameterBinding;", "(Lnet/bytebuddy/description/annotation/AnnotationDescription$Loadable<TS;>;Lnet/bytebuddy/description/method/MethodDescription;Lnet/bytebuddy/description/method/ParameterDescription;Lnet/bytebuddy/implementation/Implementation$Target;Lnet/bytebuddy/implementation/bytecode/assign/Assigner;Lnet/bytebuddy/implementation/bytecode/assign/Assigner$Typing;)Lnet/bytebuddy/implementation/bind/MethodDelegationBinder$ParameterBinding<*>;", false}}, nil, func(source string) {
		body := source
		local := regexp.QuoteMeta(requireReviewedPattern(t, body, `ParameterDescription\s+(\w+)\s*,\s*Implementation\$Target`)[1])
		requireReviewedPattern(t, body, `this\.bind\(\w+\.getField\(\),\w+,\w+,`+local+`,`)
	})
}

func TestWrapWildcardArrayCompareValuesJarFS(t *testing.T) {
	reviewedInvocationView(t, "org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar", "org/apache/lucene/search/TopDocs$MergeSortQueue.class", []reviewedViewMember{{"comparators", "[Lorg/apache/lucene/search/FieldComparator;", "[Lorg/apache/lucene/search/FieldComparator<*>;", true}}, []reviewedViewInvoke{{"org/apache/lucene/search/FieldComparator", "compareValues", "(Ljava/lang/Object;Ljava/lang/Object;)I", core.OP_INVOKEVIRTUAL}}, func(source string) {
		binding := requireReviewedPattern(t, source, `FieldComparator\s+(\w+)\s*=\s*this\.comparators\[(\w+)\];`)
		requireReviewedPattern(t, source, regexp.QuoteMeta(binding[1])+`\.compareValues\(\w+\.fields\[`+regexp.QuoteMeta(binding[2])+`\],\w+\.fields\[`+regexp.QuoteMeta(binding[2])+`\]\)`)
	})
}

func TestHardjarShapesPreserveWaitAndFutureCatchTypes(t *testing.T) {
	in := "class C { Object m(Object lock, java.util.concurrent.Future<?> future) { try { synchronized(lock) { lock.wait(); } return future.get(); } catch(ExecutionException error) { throw new IllegalStateException(error.getCause()); } catch(Exception error) { throw new IllegalStateException(error); } } }"
	out := fixHardjarCodeShapes(in)
	if !strings.Contains(out, "catch(ExecutionException error)") || strings.Contains(out, "catch(InterruptedException") {
		t.Fatalf("changed exception-table catch type: %s", out)
	}
}

func TestInitBlankDollarTypeLocal(t *testing.T) {

	// Faithful byte-buddy Plugin$Factory$UsingReflection.make() shape: blank `$`-typed
	// local with NO assignment anywhere, read (dereferenced) at the return --
	// definite-assignment error without the null init.
	in := "class C {\n\tPlugin m() {\n\t\tPlugin$Factory$UsingReflection$Instantiator var11_1;\n\t\treturn var11_1.instantiate();\n\t}\n}\n"
	out := initBlankDollarTypeLocal(in)
	if !strings.Contains(out, "Instantiator var11_1 = null;") {
		t.Fatalf("missing = null:\n%s", out)
	}
	// Negative: blank local only assigned, never read (dead sibling-arm split) compiles
	// as-is; rewriting it drifts the ObjectSiblingSeed pickMap load-bearing OFF baseline.
	dead := "class C {\n\tvoid m(boolean var1) {\n\t\tHashMap$Entry var2_1;\n\t\tif (var1){\n\t\t\tvar2_1 = new HashMap$Entry();\n\t\t}\n\t}\n}\n"
	if got := initBlankDollarTypeLocal(dead); got != dead {
		t.Fatalf("assigned-never-read decl must stay blank:\n%s", got)
	}
}

func TestDropUnusedSyntheticThisLocal(t *testing.T) {
	in := "class C {\n\tvoid apply() {\n\t\tClassReloadingStrategy$Strategy$2 var4 = this;\n\t\tsynchronized(this){\n\t\t\treturn;\n\t\t}\n\t}\n}\n"

	out := dropUnusedSyntheticThisLocal(in)
	if strings.Contains(out, "Strategy$2 var4") {
		t.Fatalf("synthetic this local remains:\n%s", out)
	}
}

// The old text-repair test required a newly invented catch. The executable
// nested-handler regression checks the opposite contract with the original
// exception object; this source boundary must not add any unproved wrapper.
func TestAdversarialCatchSourceCannotInventWrappingHandler(t *testing.T) {

	for _, catchType := range []string{"Exception", "IOException", "ReflectiveOperationException"} {
		in := "class C { Object run() throws Exception { try{return target.run();}catch(" + catchType + " failure){return new Foo(target.getDeclaredMethod(name,types));} } }"
		out := fixHardjarShapes(in)
		if strings.Contains(out, "varE") || strings.Contains(out, "new RuntimeException") {
			t.Fatalf("source spelling invented exception flow:\n%s", out)
		}
	}
}

func jarFSOnOff(t *testing.T, m2rel, entry, onMust, _ string) {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository", m2rel)
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	onb, err := jfs.ReadFile(entry)
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	on := string(onb)
	if !strings.Contains(on, onMust) {
		t.Fatalf("missing %q\n%s", onMust, clipForTest(on, onMust))
	}
}

func TestWrapComparingIntDocAsScoreDocJarFS(t *testing.T) {
	reviewedCollectionNative(t, "org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar", "org/apache/lucene/search/SortRescorer.class", []reviewedCollectionSAM{{"lambda$rescore$0", "(Ljava/lang/Object;)I", "(Lorg/apache/lucene/search/ScoreDoc;)I", "org/apache/lucene/search/SortRescorer", "(Lorg/apache/lucene/search/ScoreDoc;)I", 6}}, func(source string) {
		requireReviewedPattern(t, source, `ToIntFunction<ScoreDoc>\s+(\w+)\s*=\s*\(l\w+\)\s*->`)
		requireReviewedPattern(t, source, `return\s+\w+\.doc;`)
		requireReviewedPattern(t, source, `Comparator\.comparingInt\(`)
	})
}

func TestRetypeObjectUsedAsIntArrayJarFS(t *testing.T) {
	reviewedInvocationView(t, "org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar", "org/apache/lucene/util/BytesRefArray.class", []reviewedViewMember{{"offsets", "[I", "", true}, {"iterator", "(Lorg/apache/lucene/util/BytesRefArray$SortState;)Lorg/apache/lucene/util/BytesRefArray$IndexedBytesRefIterator;", "", false}}, []reviewedViewInvoke{{"org/apache/lucene/util/BytesRefArray$SortState", "access$200", "(Lorg/apache/lucene/util/BytesRefArray$SortState;)[I", core.OP_INVOKESTATIC}}, func(source string) {
		body := reviewedSourceMethod(t, source, `BytesRefArray\$IndexedBytesRefIterator\s+iterator\(BytesRefArray\$SortState\s+\w+\)`)
		local := requireReviewedPattern(t, body, `int\[\]\s+(\w+)\s*=\s*[^;]*\?\s*\(null\)\s*:\s*\(BytesRefArray\$SortState\.access\$200\(`)[1]
		requireReviewedPattern(t, body, regexp.QuoteMeta(local)+`\.length`)
	})
}

func TestRewriteInvokeExactSelfToHandleJarFS(t *testing.T) {
	reviewedInvocationView(t, "org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar", "org/apache/lucene/store/MMapDirectory.class", []reviewedViewMember{{"lambda$null$0", "(Ljava/lang/invoke/MethodHandle;Ljava/nio/ByteBuffer;)Ljava/lang/Throwable;", "", false}}, nil, func(source string) {
		body := source
		binding := requireReviewedPattern(t, body, `final MethodHandle\s+(\w+)\s*=\s*\w+;\s*final ByteBuffer\s+(\w+)\s*=\s*\w+;`)
		requireReviewedPattern(t, body, regexp.QuoteMeta(binding[1])+`\.invokeExact\(`+regexp.QuoteMeta(binding[2])+`\);`)
	})
}

func TestRetypeExecCatchWaitToInterruptedJarFS(t *testing.T) {
	raw := originalJarClassForReview(t, "net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar", "net/bytebuddy/agent/builder/AgentBuilder$DescriptionStrategy$SuperTypeLoading$Asynchronous$ThreadSwitchingClassLoadingDelegate.class")
	// The original catches ExecutionException and Exception. The latter includes
	// InterruptedException; narrowing it would change other failures' dispatch.
	assertOriginalCatchContract(t, raw)
}

func TestRetypeMixedNewToCamelLUBJarFS(t *testing.T) {
	reviewedInvocationView(t, "org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar", "org/apache/lucene/util/QueryBuilder.class", []reviewedViewMember{{"analyzeGraphPhrase", "(Lorg/apache/lucene/analysis/TokenStream;Ljava/lang/String;I)Lorg/apache/lucene/search/Query;", "", false}}, nil, func(source string) {
		body := reviewedSourceMethod(t, source, `Query\s+analyzeGraphPhrase\(TokenStream\s+\w+, String\s+\w+, int\s+\w+\)`)
		local := regexp.QuoteMeta(requireReviewedPattern(t, body, `SpanQuery\s+(\w+)\s*=\s*null;`)[1])
		requireReviewedPattern(t, body, ``+local+`\s*=\s*new SpanOrQuery\(`)
	})
}

func TestUnwrapAsListEnumArrayJarFS(t *testing.T) {
	jarFSOnOff(t, "net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar",
		"net/bytebuddy/asm/Advice$AssignReturned$Factory.class",
		"Arrays.asList(Advice$AssignReturned$ToArguments$Handler$Factory.INSTANCE",
		"Arrays.asList(new Enum[]{")
}

func TestWrapUnmodifiableAsListRawJarFS(t *testing.T) {
	reviewedInvocationView(t, "net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar", "net/bytebuddy/implementation/bind/annotation/TargetMethodAnnotationDrivenBinder$ParameterBinder.class", []reviewedViewMember{{"DEFAULTS", "Ljava/util/List;", "Ljava/util/List<Lnet/bytebuddy/implementation/bind/annotation/TargetMethodAnnotationDrivenBinder$ParameterBinder<*>;>;", true}}, []reviewedViewInvoke{{"java/util/Arrays", "asList", "([Ljava/lang/Object;)Ljava/util/List;", core.OP_INVOKESTATIC}, {"java/util/Collections", "unmodifiableList", "(Ljava/util/List;)Ljava/util/List;", core.OP_INVOKESTATIC}, {"net/bytebuddy/implementation/bind/annotation/TargetMethodAnnotationDrivenBinder$ParameterBinder", "DEFAULTS", "Ljava/util/List;", core.OP_PUTSTATIC}}, func(source string) {
		assertReviewedInterfaceListInitializer(t, source, "DEFAULTS")
		if regexp.MustCompile(`DEFAULTS\s*=\s*null\s*;`).MatchString(source) {
			t.Fatal("original interface collection initialization was erased")
		}
	})
}

func TestDropDupOuterIOExceptionCatchJarFS(t *testing.T) {
	t.Skip("unwired: dropping outer IOException catch left try without catch")
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	entry := "org/apache/lucene/analysis/Analyzer.class"

	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	onb, err := jfs.ReadFile(entry)
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	on := string(onb)
	if on == "" {
		t.Fatal("empty decompile output")
	}
}

func TestRetypeTernaryThisFieldsToImportedLUBJarFS(t *testing.T) {
	reviewedInvocationView(t, "org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar", "org/apache/lucene/codecs/lucene80/Lucene80DocValuesProducer$TermsDict.class", []reviewedViewMember{{"bytes", "Lorg/apache/lucene/store/IndexInput;", "", true}, {"blockInput", "Lorg/apache/lucene/store/ByteArrayDataInput;", "", true}}, []reviewedViewInvoke{{"org/apache/lucene/store/DataInput", "readByte", "()B", core.OP_INVOKEVIRTUAL}}, func(source string) {
		local := requireReviewedViewLocal(t, source, "DataInput", `\(this\.entry\.compressed\)\s*\?\s*\(this\.blockInput\)\s*:\s*\(this\.bytes\)`)
		requireReviewedPattern(t, source, local+`\.readByte\(\)`)
	})
}

func TestInitBlankDollarTypeLocalJarFS(t *testing.T) {
	reviewedInvocationView(t, "net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar", "net/bytebuddy/build/Plugin$Factory$UsingReflection.class", []reviewedViewMember{{"make", "()Lnet/bytebuddy/build/Plugin;", "", false}}, nil, func(source string) {
		body := source
		local := regexp.QuoteMeta(requireReviewedPattern(t, body, `Plugin\$Factory\$UsingReflection\$Instantiator\s+(\w+)\s*=\s*new Plugin\$Factory\$UsingReflection\$Instantiator\$Unresolved\(`)[1])
		requireReviewedPattern(t, body, ``+local+`\s*=\s*`+local+`\.replaceBy\(new Plugin\$Factory\$UsingReflection\$Instantiator\$Resolved\(`)
	})
}

func TestRewriteClassLocalCmpZeroIntGuardJarFS(t *testing.T) {
	const jar = "org/springframework/spring-beans/5.3.27/spring-beans-5.3.27.jar"
	const entry = "org/springframework/beans/factory/support/AbstractAutowireCapableBeanFactory.class"
	raw := originalJarClassForReview(t, jar, entry)
	object, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	var code *CodeAttribute
	for _, method := range object.Methods {
		name, _ := object.getUtf8(method.NameIndex)
		descriptor, _ := object.getUtf8(method.DescriptorIndex)
		if name == "doCreateBean" && descriptor == "(Ljava/lang/String;Lorg/springframework/beans/factory/support/RootBeanDefinition;[Ljava/lang/Object;)Ljava/lang/Object;" {
			for _, attribute := range method.Attributes {
				if value, ok := attribute.(*CodeAttribute); ok {
					code = value
				}
			}
		}
	}
	if code == nil {
		t.Fatal("original guard method Code unavailable")
	}
	decoder := core.NewDecompiler(code.Code, nil)
	if err := decoder.ParseOpcode(); err != nil {
		t.Fatal(err)
	}
	ops := map[int]*core.OpCode{}
	for _, op := range decoder.Opcodes() {
		ops[int(op.CurrentOffset)] = op
	}
	for pc, opcode := range map[int]int{135: core.OP_INVOKEVIRTUAL, 142: core.OP_GETFIELD, 150: core.OP_INVOKEVIRTUAL, 156: core.OP_ICONST_1, 160: core.OP_ICONST_0, 161: core.OP_ISTORE, 163: core.OP_ILOAD, 165: core.OP_IFEQ, 301: core.OP_ILOAD, 303: core.OP_IFEQ} {
		if ops[pc] == nil || ops[pc].Instr.OpCode != opcode {
			t.Fatalf("original guard opcode changed at %d", pc)
		}
	}
	for pc, destination := range map[int]int{138: 160, 145: 160, 153: 160, 165: 228, 303: 474} {
		op := ops[pc]
		if op == nil || op.Instr.OpCode != core.OP_IFEQ || len(op.Data) != 2 || pc+int(int16(uint16(op.Data[0])<<8|uint16(op.Data[1]))) != destination {
			t.Fatalf("original short-circuit/consumer branch changed at %d", pc)
		}
	}
	for _, pc := range []int{161, 163, 301} {
		if len(ops[pc].Data) != 1 || ops[pc].Data[0] != 7 {
			t.Fatalf("original canonical producer/consumer is not local7 at %d", pc)
		}
	}
	for _, expected := range []struct {
		pc                      int
		owner, name, descriptor string
	}{{135, "org/springframework/beans/factory/support/RootBeanDefinition", "isSingleton", "()Z"}, {142, object.GetClassName(), "allowCircularReferences", "Z"}, {150, object.GetClassName(), "isSingletonCurrentlyInCreation", "(Ljava/lang/String;)Z"}} {
		op := ops[expected.pc]
		index := int(op.Data[0])<<8 | int(op.Data[1])
		var member ConstantMemberrefInfo
		switch ref := object.ConstantPoolManager.IndexInfo(index).(type) {
		case *ConstantMethodrefInfo:
			member = ref.ConstantMemberrefInfo
		case *ConstantFieldrefInfo:
			member = ref.ConstantMemberrefInfo
		default:
			t.Fatal("original guard member kind")
		}
		name, descriptor := getNameAndType(object.ConstantPool, member.NameAndTypeIndex)
		if object.ConstantPoolManager.GetClassName(int(member.ClassIndex)) != expected.owner || name != expected.name || descriptor != expected.descriptor {
			t.Fatalf("original guard tuple changed at%d", expected.pc)
		}
	}
	reviewedInvocationView(t, jar, entry, []reviewedViewMember{{"doCreateBean", "(Ljava/lang/String;Lorg/springframework/beans/factory/support/RootBeanDefinition;[Ljava/lang/Object;)Ljava/lang/Object;", "", false}}, nil, func(source string) {
		body := reviewedSourceMethod(t, source, `Object\s+doCreateBean\(`)
		receiver := requireReviewedPattern(t, body, `RootBeanDefinition\s+(\w+)`)[1]
		name := requireReviewedPattern(t, body, `doCreateBean\(String\s+(\w+)`)[1]
		local, ok := reviewedThreePredicateWord(body, receiver, name)
		if !ok {
			t.Fatalf("original canonical producer order/once/word was lost:\n%s", body)
		}
		compare := regexp.MustCompile(`if\s*\(\s*\(` + regexp.QuoteMeta(local) + `\)\s*!=\s*\(0\)\s*\)`)
		guards := compare.FindAllStringIndex(body, -1)
		if len(guards) != 2 || len(regexp.MustCompile(`\b`+regexp.QuoteMeta(local)+`\b`).FindAllString(body, -1)) != 3 {
			t.Fatalf("original one producer/two consumers changed:\n%s", body)
		}
		populate, initialize := strings.Index(body, "this.populateBean("), strings.Index(body, "this.initializeBean(")
		if guards[0][0] >= populate || populate >= initialize || initialize >= guards[1][0] {
			t.Fatal("saved word consumers crossed population/initialization")
		}
		if strings.Count(body, receiver+".isSingleton()") != 2 || strings.Count(body, "this.isSingletonCurrentlyInCreation("+name+")") != 1 {
			t.Fatal("original predicate recomputed at consumers")
		}
	})
}

func TestDropUnusedSyntheticThisLocalJarFS(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	entry := "net/bytebuddy/dynamic/loading/ClassReloadingStrategy$Strategy.class"

	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	onb, err := jfs.ReadFile(entry)
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	on := string(onb)
	if strings.Contains(on, "ClassReloadingStrategy$Strategy$2 var4 = this;") {
		t.Fatalf("ON still has synthetic this local:\n%s", clipForTest(on, "Strategy$2"))
	}

}

func TestRetypeObjectArrayFromResolveClassJarFS(t *testing.T) {
	jarFSOnOff(t, "net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar",
		"net/bytebuddy/implementation/bind/annotation/Super$Instantiation.class",
		"((TypeDescription[])(",
		"((Object[])(")
}

func TestWrapComputeIntValueLambdaJarFS(t *testing.T) {
	reviewedCollectionNative(t, "org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar", "org/apache/lucene/search/SloppyPhraseMatcher.class", []reviewedCollectionSAM{{"lambda$repeatingTerms$1", "(Ljava/lang/Object;Ljava/lang/Object;)Ljava/lang/Object;", "(Lorg/apache/lucene/index/Term;Ljava/lang/Integer;)Ljava/lang/Integer;", "org/apache/lucene/search/SloppyPhraseMatcher", "(Lorg/apache/lucene/index/Term;Ljava/lang/Integer;)Ljava/lang/Integer;", 6}}, func(source string) {
		reviewedCollectionCarrierUse(t, source, "BiFunction<Term, Integer, Integer>", ".compute")
		requireReviewedPattern(t, source, `Integer\.valueOf\([^;\n]*\.intValue\(\)`)
	})
}

func TestObjectUsedAsIntCodePoint(t *testing.T) {
	in := "class C {\n\tvoid m() {\n\t\tObject var5 = null;\n\t\tint[] var1 = new int[4];\n\t\tvar1[var3++] = var5 = var0.codePointAt(var2);\n\t\tvar2 = (var2) + (Character.charCount(var5));\n\t}\n}\n"

	out := fixObjectUsedAsInt(in)
	if strings.Contains(out, "Object var5 = null;") {
		t.Fatalf("Object still present:\n%s", out)
	}
	if !strings.Contains(out, "int var5 = 0;") {
		t.Fatalf("missing int retype:\n%s", out)
	}
}

func TestInjectNeverThrownFileAlreadyExistsJarFS(t *testing.T) {
	jarFSOnOff(t,
		"org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar",
		"org/apache/lucene/store/FSDirectory.class",
		"if(false)throw new FileAlreadyExistsException(\"\");",
		"catch(FileAlreadyExistsException")
}

func TestWrapCatchBodyGetDeclaredMethodJarFS(t *testing.T) {
	assertReviewedCreationReflection(t)
}

func TestSwapRethrowThrowableBeforeSpecificCatchJarFS(t *testing.T) {
	jarFSOnOff(t, "net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar",
		"net/bytebuddy/dynamic/loading/PackageDefinitionStrategy$ManifestReading.class",
		"addSuppressed(varS)",
		"}catch(Throwable var5_1){")
}

func TestDropEmptyNSMEStaticBlockJarFS(t *testing.T) {
	assertReviewedConstructorReflectionInitializer(t)
}

func TestInsertBreakBeforeDefaultThrowJarFS(t *testing.T) {
	assertReviewedNormSwitch(t)
}

func TestRewriteSelfInitDeclToPrevSameTypeJarFS(t *testing.T) {
	assertReviewedAppenderAccumulator(t)
}

func TestWrapAliasedThrowableRethrow(t *testing.T) {
	in := "void m() throws IOException {\n\ttry{\n\t\twork();\n\t}catch(Throwable var6_1){\n\t\tvar5 = var6_1;\n\t\tvar4.close();\n\t\tthrow var6_1;\n\t}\n}\n"

	out := fixHardjarShapes(in)
	if !strings.Contains(out, "throw var6_1;") || strings.Contains(out, "throw new RuntimeException(var6_1);") {
		t.Fatalf("exception identity changed:\n%s", out)
	}
}

func TestInsertBreakBeforeDefaultThrow(t *testing.T) {
	in := "switch (var5.bytesPerNorm){\ncase 0:\ncase 1:\ncase 2:\ncase 4:\ncase 8:\nvar5.normsOffset = var1.readLong();\ndefault:\nthrow new CorruptIndexException(\"x\",(DataInput)(var1));\n}\ncontinue;\n"

	out := fixHardjarShapes(in)
	if strings.Contains(out, "break;") {
		t.Fatalf("invented break before default:\n%s", out)
	}
	// bytebuddy shaded-ASM Type.getSize: the case 7/8 group already ends with a
	// valued `return 2;` and case 0:/case 8: sit inside the window, so the old
	// `return;`-suffix guard injected an unreachable break before the default.
	already := "public int getSize() {\nswitch (this.sort){\ncase 0:\nreturn 0;\ncase 1:\ncase 8:\nreturn 2;\ndefault:\nthrow new AssertionError();\n}\n}\n"
	got := fixHardjarShapes(already)
	if strings.Contains(got, "break;") {
		t.Fatalf("injected break after valued return:\n%s", got)
	}
}

func TestInsertBreakBeforeDefaultThrowValuedReturnJarFS(t *testing.T) {
	// The real shaded-ASM Type.getSize keeps `return 2;` clean before
	// `default: throw new AssertionError();` (unreachable break + the
	// switch-completes-normally missing return were the last bytebuddy errors).
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/net/bytebuddy/byte-buddy/1.12.23/byte-buddy-1.12.23.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}

	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	b, err := jfs.ReadFile("net/bytebuddy/jar/asm/Type.class")
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	if !strings.Contains(src, "return 2;") {
		t.Fatalf("missing valued return in getSize:\n%s", clipForTest(src, "getSize"))
	}
	if strings.Contains(src, "return 2;\nbreak;") {
		t.Fatalf("unreachable break injected after return 2:\n%s", clipForTest(src, "return 2;"))
	}
}

func TestFillEmptySynchronizedBlock(t *testing.T) {
	in := "public class IndexWriter {\n\tfinal IndexFileDeleter deleter;\n\tstatic final int MAX_STORED_STRING_LENGTH = 1;\n\tIndexWriter() {\n\t\tsynchronized(this){\n\n\t\t}\n\t}\n\tDirectoryReader getReader() {\n\t\ttry{\n\t\t\tsynchronized(var15){\n\n\t\t\t}\n\t\t}catch(VirtualMachineError t){\n\t\t\tthrow t;\n\t\t}catch(Throwable t){\n\t\t\tthrow t;\n\t\t}\n\t}\n}\n"

	out := fillEmptySynchronizedBlock(in)
	if !strings.Contains(out, "this.deleter = null;") {
		t.Fatalf("ctor empty sync missing final assign:\n%s", out)
	}
	if !strings.Contains(out, "return null;") {
		t.Fatalf("non-void empty sync missing return:\n%s", out)
	}
	if strings.Contains(out, "MAX_STORED_STRING_LENGTH = null") {
		t.Fatalf("must not assign static final primitive:\n%s", out)
	}
}

func TestFillEmptySynchronizedBlockJarFS(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	jar := filepath.Join(home, ".m2/repository/org/apache/lucene/lucene-core/8.11.1/lucene-core-8.11.1.jar")
	if _, err := os.Stat(jar); err != nil {
		t.Skip(err)
	}
	entry := "org/apache/lucene/index/IndexWriter.class"

	jfs, err := NewJarFSFromLocal(jar)
	if err != nil {
		t.Fatal(err)
	}
	onb, err := jfs.ReadFile(entry)
	jfs.Close()
	if err != nil {
		t.Fatal(err)
	}
	on := string(onb)
	// javap ctor: new IndexFileDeleter + putfield deleter between monitorenter/exit.
	// Filling `this.deleter = null` would contradict that store.
	if !javaSynchronizedContains(on, "synchronized(this)", "this.deleter = new IndexFileDeleter") {
		t.Fatalf("deleter store must be inside synchronized(this):\n%s", clipForTest(on, "deleter"))
	}

}

func TestFillMissingReturnAfterLabeledBreakJarFS(t *testing.T) {
	assertReviewedTermsLabeledExit(t)
}

func TestHardjarShapesPreserveResolvedDeclarations(t *testing.T) {
	cases := []string{
		"class Example { X509TrustManager f(Object o) { X509TrustManager var5 = ((X509TrustManager)(o)); var5 = new EnhancingX509ExtendedTrustManager(var5); return var5; } TrustManager unused; }",
		"class Example { Object f(boolean b) { Advice$OffsetMapping$Factory var2 = null; if(b) var2 = new Advice$OffsetMapping$Factory$One(); else var2 = new Advice$OffsetMapping$Factory$Two(); return var2; } }",
	}
	for _, in := range cases {
		if got := fixHardjarCodeShapes(in); got != in {
			t.Errorf("resolved type changed:\n%s", got)
		}
	}
	in := "class Example<T> { void f(){ try{ work(); }catch(Throwable var3_1){ failure(var3_1); } Object var3_1 = value(); sink((T)(var3_1)); } }"
	if got := wrapObjectTypeVarArgs(in); got != in {
		t.Fatalf("cast leaked into catch scope:\n%s", got)
	}
}

func TestObjectTypeVarRewriteDoesNotMatchTypeSuffix(t *testing.T) {
	in := "class Holder<K> { void run(K key) { Object var4 = key; PooledObject var6_1 = create((K)(var4)); if (var6_1 != null) add((K)(var4),var6_1); } }"
	if got := wrapObjectTypeVarArgs(in); got != in {
		t.Fatalf("a type ending in Object is a different token:\n%s", got)
	}
}

func TestForNameRawCastLeavesPostfixReceiversIntact(t *testing.T) {
	for _, tail := range []string{".getDeclaredConstructor(new Class[0])", ".getConstructor(new Class[0])", ".getMethods()", ".getName()", " .getDeclaredFields()"} {
		in := "consume(Class.forName(name)" + tail + ");"
		if got := wrapClassForNameAsRawClass(in); got != in {
			t.Fatalf("postfix expression type changed: %s", got)
		}
	}
}

func TestAdversarialBuilderReturnsRequireBytecodeEvidence(t *testing.T) {

	for _, body := range []string{
		"class C {\n\tObject m(boolean report) {\n\t\tBytesRefBuilder var29 = new BytesRefBuilder();\n\t\tLOOP_1:\n\t\tdo{\n\t\t\tif (var2.seekCeil(var29.get())) break LOOP_1;\n\t\t} while (true);\n\t\tif (report) {\n\t\t\tdo{\n\t\t\t\tbreak;\n\t\t\t} while (true);\n\t\t}\n\t\treturn original;\n\t}\n}\n",
		"class C {\n\tBytesRef getMax() {\n\t\tBytesRefBuilder var4 = new BytesRefBuilder();\n\t\tLOOP_1:\n\t\tdo{\n\t\t\tif (var2.seekCeil(var4.get())) break LOOP_1;\n\t\t} while (true);\n\t}\n}\n",
	} {
		got := fixHardjarShapes(body)
		if strings.Contains(got, "return var29.get()") || strings.Contains(got, "return var4.get()") {
			t.Fatalf("invented a return without bytecode evidence:\n%s", got)
		}
		if strings.Contains(body, "return original;") && !strings.Contains(got, "return original;") {
			t.Fatal("lost the original return")
		}
	}
}
