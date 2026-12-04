package javaclassparser

import (
	"os"
	"strings"
	"testing"
)

// TestFactoryReturnRawBridgeIsLoadBearing pins factoryReturnRawBridge. A method returning
// Imm<K,V> with K bounded (K extends Enum<K>) that returns Imm.of() / Imm.of(k,v) needs
// `(Imm<K, V>) (Imm) (...)` — a direct parameterization cast is inconvertible. Kill-switch:
// legacy option. Real hit: guava ImmutableEnumMap.asImmutable /
// ImmutableMap.of inference-variable incompatible bounds.
func TestFactoryReturnRawBridgeIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/FactoryReturnRawBridgeSeed.class")
	if err != nil {
		t.Fatalf("read seed: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile ON: %v", err)
	}
	if !strings.Contains(on, "$Imm<K, V>)") || !strings.Contains(on, "$Imm) (") {
		t.Errorf("fix ON: expected raw-erasure bridge (Imm<K, V>) (Imm), got:\n%s", on)
	}

}

// A checked call already supplies the exception witness. Manufacturing a
// reflective call to satisfy javac adds an unrelated class-loading effect.
func TestCheckedClassLoadCatchPreservesOriginalEffects(t *testing.T) {
	const source = `
class ReviewedCheckedLoader {
 final ClassNotFoundException failure=new ClassNotFoundException("sentinel");String trace="";
 Class<?> resolve(int mode)throws ClassNotFoundException{trace+="L";if(mode==1)throw failure;if(mode==2)throw new IllegalStateException("runtime");return mode==3?null:String.class;}
}
public class CheckedLoadEffectsReview {
 final ReviewedCheckedLoader loader=new ReviewedCheckedLoader();Class<?> cached;
 Class<?> read(int mode){if(cached!=null)return cached;try{return cached=loader.resolve(mode);}catch(ClassNotFoundException caught){if(caught!=loader.failure)throw new AssertionError("identity");loader.trace+="C";return Object.class;}}
 static String run(int mode){CheckedLoadEffectsReview c=new CheckedLoadEffectsReview();String out="";try{Class<?> first=c.read(mode);Class<?> second=c.read(0);out=(first==String.class)+":"+(first==Object.class)+":"+(first==null)+":"+(second==first)+":"+(c.cached==second);}catch(RuntimeException e){out=e.getClass().getName()+":"+e.getMessage()+":"+(c.cached==null);}return out+":"+c.loader.trace;}
 public static void main(String[] args){for(int mode=0;mode<4;mode++)System.out.println(run(mode));}
}`
	_, classes := t04CompileRun(t, "8", "CheckedLoadEffectsReview", map[string]string{"CheckedLoadEffectsReview.java": source})
	resolve := func(name string) ([]byte, bool) { raw, ok := classes[name]; return raw, ok }
	{
		const setting = ""
		for _, mode := range []DecompileMode{Precision, Compatibility, "legacy"} {
			var generated string
			var err error
			if mode == "legacy" {
				generated, err = DecompileWithResolver(classes["CheckedLoadEffectsReview"], resolve)
			} else {
				var result DecompileResult
				result, err = DecompileWithOptions(classes["CheckedLoadEffectsReview"], DecompileOptions{Mode: mode, TargetSourceVersion: 8, Resolve: resolve})
				generated = result.Source
			}
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(generated, "Class.forName(") {
				t.Fatalf("%s/%q gained a reflective effect absent from the authored source:\n%s", mode, setting, generated)
			}
			if !strings.Contains(generated, ".resolve(") {
				t.Fatalf("original checked invocation missing:\n%s", generated)
			}
		}
	}
	roundTripGenericFlow(t, "CheckedLoadEffectsReview", source, Precision, Compatibility, "legacy")
}

func TestParamFieldRetRawBridgeIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/ParamFieldRetRawBridgeSeed.class")
	if err != nil {
		t.Fatalf("read seed: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile ON: %v", err)
	}
	if !strings.Contains(on, "Holder<K,") || !strings.Contains(on, "Holder) (") && !strings.Contains(on, "(Holder)") {
		// Accept either `(Holder<K, Box<V>>) (Holder) this.map` or similar spacing.
		if !strings.Contains(on, "(Holder") || !strings.Contains(on, "this.map") {
			t.Errorf("fix ON: expected raw-erasure field return bridge, got:\n%s", on)
		}
	}

}

// Generic return bridges preserve the erased Object[] factory result. The
// production binding planner supplies them even with the old workaround off.
func TestUnmodifiableListBridgeIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/UnmodifiableListBridgeSeed.class")
	if err != nil {
		t.Fatal(err)
	}
	{
		source, err := Decompile(data)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(source, "unmodifiableList") || !strings.Contains(source, "(List<E>) (List)") || !strings.Contains(source, "(Iterable<T>) (Iterable)") {
			t.Fatalf("erased factory result has no generic return witness:\n%s", source)
		}
	}
}

// Preserve the original Comparator CHECKCAST independently of the legacy
// factory spelling gate. The subtype/no-CHECKCAST case has a separate authored
// six-mode JVM oracle that verifies the general zero-input factory-chain proof.
func TestOrderingReverseBridgeIsLoadBearing(t *testing.T) {

	path := "testdata/regression/OrderingReverseBridgeSeed.class"
	raw, code, _ := reviewedFixtureMethod(t, path, "comparator", "()Ljava/util/Comparator;")
	assertReviewedTypeVarMethod(t, raw, "comparator", "()Ljava/util/Comparator;", "()Ljava/util/Comparator<-TE;>;")
	assertReviewedTypeVarInvoke(t, path, "comparator", "()Ljava/util/Comparator;", 14, 184, "OrderingReverseBridgeSeed$Ord", "natural", "()LOrderingReverseBridgeSeed$Ord;")
	assertReviewedTypeVarInvoke(t, path, "comparator", "()Ljava/util/Comparator;", 17, 182, "OrderingReverseBridgeSeed$Ord", "reverse", "()LOrderingReverseBridgeSeed$Ord;")
	// This fixture's Ord does not implement Comparator. Its original CHECKCAST
	// remains a real runtime check even when the old spelling gate is disabled.
	assertReviewedOpcode(t, code, 20, 192)
	helper, err := os.ReadFile("testdata/regression/OrderingReverseBridgeSeed$Ord.class")
	if err != nil {
		t.Fatal(err)
	}
	assertReviewedClassSignature(t, helper, "<T:Ljava/lang/Object;>Ljava/lang/Object;")
	assertReviewedTypeVarMethod(t, helper, "natural", "()LOrderingReverseBridgeSeed$Ord;", "<C::Ljava/lang/Comparable;>()LOrderingReverseBridgeSeed$Ord<TC;>;")
	assertReviewedTypeVarMethod(t, helper, "reverse", "()LOrderingReverseBridgeSeed$Ord;", "<S:TT;>()LOrderingReverseBridgeSeed$Ord<TS;>;")
	reviewedSeedSources(t, path, true, func(source string) {
		body := reviewedSourceMethod(t, source, `comparator\(\)`)
		if !strings.Contains(body, "natural().reverse()") || !strings.Contains(compactReviewedGenericSource(body), "(Comparator<?superE>)(Comparator)") {
			t.Fatal("lost original Comparator check or erased return view: " + body)
		}
	})
}

func TestFactoryFromOrderingIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/GuavaMinMaxPriorityQueueBuilder.class")
	if err != nil {
		t.Skipf("guava Builder fixture missing: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile ON: %v", err)
	}
	if !strings.Contains(on, "Ordering.from") {
		t.Fatalf("expected Ordering.from in decompile, got:\n%s", on)
	}
	if !strings.Contains(on, "(Ordering") {
		t.Errorf("fix ON: expected raw Ordering bridge around from(), got:\n%s", on)
	}

}
