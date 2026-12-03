package javaclassparser

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/yaklang/javajive/classparser/decompiler/core"
)

func TestLutherFieldTLocalIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/LutherFieldStepInterpolator.class",
		"T var9 = ((T)(((T)(((T)(var1.getZero())).add(21D))).sqrt()))")
}

func TestNewtonRaphsonDropsUnivariateFunctionCastIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/NewtonRaphsonSolver.class",
		"super.solve(var1,var2,")
}

func TestPolynomialFitterDropsParametricCastIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/PolynomialFitter.class",
		"this.fit(var1,new PolynomialFunction$Parametric(),var2)")
}

func TestSummaryStatisticsMeanDropsFirstMomentCastIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/SummaryStatistics.class",
		"new Mean(this.secondMoment)")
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

func TestSparseGradientPutDoubleCastIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/SparseGradient.class",
		"var2.derivatives.put(Integer.valueOf(var5),(Double)(var4.getValue()))")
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

func TestArrayFieldVectorTypedCastIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/ArrayFieldVector.class",
		"(ArrayFieldVector<T>)(var1)")
}

func TestOpenIntToFieldHashMapAccessTIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/OpenIntToFieldHashMap.class",
		"(T)(((T)(var1.getZero())))")
}

func TestNetworkPutLongKeyIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/Network.class",
		"(Long)(var3.getKey())")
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

func TestMathRecoveryPreservesLoopDeclarationIdentities(t *testing.T) {
	body := "package org.apache.commons.math3.distribution;\nclass BetaDistribution$ChengBetaSampler {\n double scan() {\n\t\tdouble var10 = 0.0;\n\t\tdouble var6 = (var2) + ((1D) / (var5));\n\t\tdo{\n\t\t\tdouble var7 = 2;\n var14 = (var2) * (FastMath.exp(var13));\n } while(true); } }"
	if got := fixMath3RemainingReconstructs(body); got != body {
		t.Fatalf("changed a proved declaration or its store:\n%s", got)
	}
}

func TestMathRemainingKeepsRawConstructorBinding(t *testing.T) {
	// The caller's T is not evidence for an allocated class's instantiation.
	// The exact raw constructor accepts its descriptor's FieldElement[][]; a
	// textual <T> adds a stricter constraint and then needs an invented check.
	in := `class Any<T extends RealFieldElement<T>> {void copy(){this.update = new Array2DRowFieldMatrix(matrix.getData());}}`
	got := fixMath3RemainingReconstructs(in)
	if !strings.Contains(got, "new Array2DRowFieldMatrix(matrix.getData())") || strings.Contains(got, "new Array2DRowFieldMatrix<T>") {
		t.Fatal(got)
	}
}

func TestAdversarialMathSourceNamesCannotAuthorizeValueRewrites(t *testing.T) {
	// Both are valid programs. A library-like class name supplies no evidence
	// that an assignment should target another local, or that a false result
	// should become a field comparison. Renaming must not change either body.
	programs := []string{
		"class RectangularCholeskyDecomposition { int choose(int var11) { int var10 = 1; int var14 = 2; var14 = var11; return 100 * var10 + var14; } }",
		"class ResizableDoubleArray { int numElements, startIndex; boolean same(Object var1) {\n\t\t\t\tResizableDoubleArray var2 = this;\n\t\t\t\tsynchronized(this){\n\n\t\t\t\t}\n\t\t\t\treturn false;\n} }",
	}
	for _, program := range programs {
		for _, renamed := range []bool{false, true} {
			text := program
			if renamed {
				text = strings.NewReplacer("RectangularCholeskyDecomposition", "LocalTransfer", "ResizableDoubleArray", "MonitorResult").Replace(text)
			}
			if got := fixMath3RemainingReconstructs(text); got != text {
				t.Errorf("class name changed program values (renamed=%v):\n%s", renamed, got)
			}
		}
	}
}
