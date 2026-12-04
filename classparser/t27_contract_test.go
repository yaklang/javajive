package javaclassparser

import (
	"os"
	"strings"
	"testing"
)

const shadowLiteralSrc = `public class ShadowLiteralShield {
  int poolLock;
  public static void main(String[] args) {
    String s = "this.poolLock = this.poolLock;";
    char c = 'x';
    System.out.println(s);
    System.out.println((int)c);
    // this.poolLock = this.poolLock;
    /* this.poolLock = this.poolLock; default: */
  }
  void real(int poolLock) { this.poolLock = poolLock; }
}
`

func TestT27_C01_LiteralShielding(t *testing.T) {
	t.Run("T27-C01", func(t *testing.T) { testT27C01(t) })
}

func testT27C01(t *testing.T) {
	pattern := "this.poolLock = this.poolLock;"
	src := "class X {\n" +
		"  int poolLock;\n" +
		"  void m(){ this.poolLock = this.poolLock; }\n" +
		"  String s = \"" + pattern + "\";\n" +
		"  char ch = 'z';\n" +
		"  // " + pattern + "\n" +
		"  /* " + pattern + " */\n" +
		"  String t = \"\"\"\n" + pattern + "\n\"\"\";\n" +
		"}\n"
	got := rewriteJavaCode(src, func(code string) string {
		return strings.ReplaceAll(code, pattern, "this.poolLock = super.poolLock;")
	})
	if !strings.Contains(got, `"`+pattern+`"`) {
		t.Fatalf("T27-C01 string literal mutated:\n%s", got)
	}
	if !strings.Contains(got, "// "+pattern) {
		t.Fatalf("T27-C01 line comment mutated:\n%s", got)
	}
	if !strings.Contains(got, "/* "+pattern+" */") {
		t.Fatalf("T27-C01 block comment mutated:\n%s", got)
	}
	if !strings.Contains(got, pattern+"\n") && !strings.Contains(got, "\"\"\"") {
		t.Fatalf("T27-C01 text block mutated:\n%s", got)
	}
	if !strings.Contains(got, "this.poolLock = super.poolLock;") {
		t.Fatalf("T27-C01 code node should still rewrite:\n%s", got)
	}

	dir := t.TempDir()
	compileJavaRelease(t, dir, map[string]string{"ShadowLiteralShield.java": shadowLiteralSrc}, "8")
	data := readClassBytes(t, dir, "ShadowLiteralShield")
	res, err := DecompileWithOptions(data, DecompileOptions{Mode: Precision})
	if err != nil || len(res.RulesApplied) != 0 {
		t.Fatalf("T27-C01 Precision decompilation: %v, %+v", err, res.RulesApplied)
	}
	if !strings.Contains(res.Source, `this.poolLock = this.poolLock;`) && !strings.Contains(res.Source, `"this.poolLock = this.poolLock;"`) {
		t.Fatalf("T27-C01 decompiled literal lost:\n%s", res.Source)
	}
	if strings.Contains(res.Source, `"this.poolLock = super.poolLock;"`) {
		t.Fatalf("T27-C01 rule rewrote a string literal:\n%s", res.Source)
	}
}

func TestT27_C02_HistoricalRulesAreRetired(t *testing.T) {
	if ids := ContractedRewriteIDs(); len(ids) != 0 {
		t.Fatalf("contract registry contains active source rewrites: %v", ids)
	}
	for _, rule := range []struct{ id, source string }{
		{RewriteFixShadowFieldSuperAssign, "this.value = this.value;"},
		{RewriteFixEmptySwitchDefault, "switch (input) { default: }"},
		{RewriteFixTryBreakReturn, "do { try { break; } catch (Exception e) {} } while (true); return input;"},
	} {
		if _, present := lookupRewriteContract(rule.id); present || ApplyContractedRule(rule.id, rule.source) != rule.source {
			t.Errorf("retired rule %s still applies", rule.id)
		}
	}
}

func TestT27_C03_ShadowedFieldRoundTrip(t *testing.T) {
	roundTripGenericFlow(t, "ShadowFieldProjection", `public class ShadowFieldProjection extends ShadowFieldParent {
 final int value;
 ShadowFieldProjection(int input) { super(input); this.value = super.value + 1; }
 public static void main(String[] args) {
  ShadowFieldProjection result = new ShadowFieldProjection(12);
  System.out.println(result.value + ":" + ((ShadowFieldParent) result).value);
 }
}
class ShadowFieldParent {
 final int value;
 ShadowFieldParent(int input) { value = input; }
}`, Precision)
}

func TestT27_C04_OscillationBudget(t *testing.T) {
	t.Run("T27-C04", func(t *testing.T) { testT27C04(t) })
}

func testT27C04(t *testing.T) {
	eng := NewRewriteContractEngine(Compatibility)
	eng.Budget = 8
	first := eng.Apply("oscA", "class_source", "A", func(string) string { return "B" })
	next := eng.Apply("oscB", "class_source", first, func(string) string { return "A" })
	if next != "B" {
		t.Fatalf("T27-C04 cycle not rejected, got %q", next)
	}
	found := false
	for _, d := range eng.Diagnostics {
		if d.Code == "rewrite_cycle" {
			found = true
			if !strings.Contains(d.Message, "oscA") || !strings.Contains(d.Message, "oscB") {
				t.Fatalf("T27-C04 missing rule chain: %s", d.Message)
			}
		}
	}
	if !found {
		t.Fatalf("T27-C04 expected rewrite_cycle, diags=%+v", eng.Diagnostics)
	}
	if len(eng.Records) != 1 {
		t.Fatalf("T27-C04 oscillating second rule must not record success, records=%+v", eng.Records)
	}

	repeat := NewRewriteContractEngine(Compatibility)
	repeat.Budget = 3
	s := "n0"
	for i := 0; i < 10; i++ {
		id := "repeat"
		s = repeat.Apply(id, "class_source", s, func(in string) string { return in + "x" })
	}
	budgeted := false
	for _, d := range repeat.Diagnostics {
		if d.Code == "rewrite_budget" {
			budgeted = true
		}
	}
	if !budgeted {
		t.Fatalf("T27-C04 expected rewrite_budget, diags=%+v chain=%v", repeat.Diagnostics, repeat.Chain)
	}

}

func TestT27_C05_PrecisionVsCompatibility(t *testing.T) {
	t.Parallel()
	t.Run("T27-C05", func(t *testing.T) { testT27C05(t) })
}

func testT27C05(t *testing.T) {
	raw, err := os.ReadFile("testdata/regression/ConnPoolByRoute.class")
	if err != nil {
		t.Skip(err)
	}
	prec, err := DecompileWithOptions(raw, DecompileOptions{Mode: Precision})
	if err != nil {
		t.Fatal(err)
	}
	if len(prec.RulesApplied) != 0 {
		t.Fatalf("T27-C05 Precision reported source rewrites, rules=%+v", prec.RulesApplied)
	}
	comp, err := DecompileWithOptions(raw, DecompileOptions{Mode: Compatibility})
	if err != nil {
		t.Fatal(err)
	}
	if prec.Mode != Precision || comp.Mode != Compatibility {
		t.Fatalf("T27-C05 mode boundary lost prec=%s comp=%s", prec.Mode, comp.Mode)
	}
	if len(comp.RulesApplied) != 0 {
		t.Fatalf("T27-C05 Compatibility reported source rewrites: %+v", comp.RulesApplied)
	}
}
