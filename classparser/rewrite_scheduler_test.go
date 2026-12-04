package javaclassparser

import (
	"crypto/sha256"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// rewriteRuleExpectedOutput applies the same contract shield sourceRewrite
// applies, without consulting the scheduler.
func rewriteRuleExpectedOutput(id string, rule func(string) string, source string) string {
	if wrapped := wrapContractedSourceRule(id, rule); wrapped != nil {
		return wrapped(source)
	}
	return rule(source)
}

// TestRewriteSchedulerOrderMatchesDumperCallSites locks the immutable ordered
// registry to the actual inline call sites, including every repeated entry and
// the method-local phase order. A reordering of dumper.go must update the
// registry deliberately.
func TestRewriteSchedulerOrderMatchesDumperCallSites(t *testing.T) {
	data, err := os.ReadFile("dumper.go")
	if err != nil {
		t.Fatal(err)
	}
	callRe := regexp.MustCompile(`c\.sourceRewrite\("([^"]+)", "(class_source|method_source)"`)
	var gotClass, gotMethod []string
	for _, match := range callRe.FindAllStringSubmatch(string(data), -1) {
		switch match[2] {
		case "class_source":
			gotClass = append(gotClass, match[1])
		case "method_source":
			gotMethod = append(gotMethod, match[1])
		}
	}
	if !slices.Equal(gotClass, classSourceRewriteOrder) {
		t.Fatalf("class-source order drifted:\n got=%v\nwant=%v", gotClass, classSourceRewriteOrder)
	}
	if !slices.Equal(gotMethod, methodSourceRewriteOrder) {
		t.Fatalf("method-source order drifted:\n got=%v\nwant=%v", gotMethod, methodSourceRewriteOrder)
	}
	if len(classSourceRewriteOrder) != 13 {
		t.Fatalf("class-source registry length = %d, want 13", len(classSourceRewriteOrder))
	}
	if len(methodSourceRewriteOrder) != 2 {
		t.Fatalf("method-source registry length = %d, want 2", len(methodSourceRewriteOrder))
	}
	classCount := map[string]int{}
	for _, id := range classSourceRewriteOrder {
		classCount[id]++
	}
	for key := range rewriteRuleSpecs {
		if key.Phase != "class_source" {
			t.Errorf("prefilter spec %q has unexpected phase %q", key.ID, key.Phase)
		}
		if classCount[key.ID] == 0 {
			t.Errorf("prefilter spec %q is absent from the ordered class-source registry", key.ID)
		}
	}
}

func TestRewriteSchedulerNecessaryConditionDNF(t *testing.T) {
	spec := rewriteRuleSpec{Alternatives: []rewriteNeedleSet{
		{"alpha", "beta"},
		{"gamma"},
	}}
	indexFor := func(source string) *rewriteApplicabilityIndex {
		return &rewriteApplicabilityIndex{source: source, presence: map[string]bool{}}
	}
	if !rewriteSpecApplicable(spec, indexFor("alpha beta")) {
		t.Fatal("first alternative with both needles was rejected")
	}
	if rewriteSpecApplicable(spec, indexFor("alpha only")) {
		t.Fatal("incomplete first alternative was accepted")
	}
	if !rewriteSpecApplicable(spec, indexFor("gamma")) {
		t.Fatal("second alternative was rejected")
	}
	if rewriteSpecApplicable(spec, indexFor("delta")) {
		t.Fatal("source with no alternative was accepted")
	}
	if !rewriteSpecApplicable(rewriteRuleSpec{}, indexFor("")) {
		t.Fatal("Always rule was rejected")
	}
	if !rewriteRuleApplicable("unregistered-rule", "class_source", "") {
		t.Fatal("unregistered rule must remain Always")
	}
	if !rewriteRuleApplicable("fixBooleanZeroLiteral", "method_source", "") {
		t.Fatal("phase mismatch must remain Always")
	}
}

type schedulerRuleFixture struct {
	id       string
	phase    string
	positive string
	nearMiss string
	rule     func(string) string
}

func schedulerRuleFixtures() []schedulerRuleFixture {
	return []schedulerRuleFixture{
		{
			id: "removeUnreachableSwitchBreak", phase: "class_source",
			rule: removeUnreachableSwitchBreak,
			positive: "class T {\n" +
				"\tvoid f() {\n" +
				"\t\tint var0 = 0;\n" +
				"\t\tswitch (var0) {\n" +
				"\t\t\tcase 1:\n" +
				"\t\t\t\tswitch (var0) {\n" +
				"\t\t\t\t\tdefault:\n" +
				"\t\t\t\t\t\treturn;\n" +
				"\t\t\t\t}\n" +
				"\t\t\t\tbreak;\n" +
				"\t\t}\n" +
				"\t}\n" +
				"}\n",
			nearMiss: "class T {\n" +
				"\tvoid f() {\n" +
				"\t\tint var0 = 0;\n" +
				"\t\tswitch (var0) {\n" +
				"\t\t\tcase 1:\n" +
				"\t\t\t\tswitch (var0) {\n" +
				"\t\t\t\t\tdefault:\n" +
				"\t\t\t\t\t\treturn;\n" +
				"\t\t\t\t}\n" +
				"\t\t\t\tcontinue;\n" +
				"\t\t}\n" +
				"\t}\n" +
				"}\n",
		},
		{
			id: "fixThrowTypeVarCast", phase: "class_source",
			rule: fixThrowTypeVarCast,
			positive: "\tpublic <T extends Throwable> void f(Throwable var0) throws T {\n" +
				"\t\tthrow var0;\n" +
				"\t}\n",
			nearMiss: "\tpublic <T extends Throwable> void f(Throwable var0) {\n" +
				"\t\tthrow var0;\n" +
				"\t}\n",
		},
		{
			id: "fixBooleanZeroLiteral", phase: "class_source",
			rule:     fixBooleanZeroLiteral,
			positive: "boolean var10 = this.excludeField(var9,true);\n\t\t\t\tif (((var10) == (0)) && (!(var11))){\n\t\t\t\t\tvar10 = 0;\n\t\t\t\t\tvar10 = 1;\n",
			nearMiss: "int var10 = this.excludeField(var9,true);\n\t\t\t\tif (((var10) == (0)) && (!(var11))){\n\t\t\t\t\tvar10 = 0;\n\t\t\t\t\tvar10 = 1;\n",
		},
	}
}

func TestRewriteSchedulerPositiveAndNearMissExactOutput(t *testing.T) {
	fixtures := schedulerRuleFixtures()
	if len(fixtures) != len(rewriteRuleSpecs) {
		t.Fatalf("fixture count = %d, prefilter spec count = %d; every prefilttered rule needs a fixture", len(fixtures), len(rewriteRuleSpecs))
	}
	for _, fixture := range fixtures {
		fixture := fixture
		t.Run(fixture.id, func(t *testing.T) {
			direct := rewriteRuleExpectedOutput(fixture.id, fixture.rule, fixture.positive)
			if direct == fixture.positive {
				t.Fatalf("positive fixture did not exercise the rule:\n%s", fixture.positive)
			}
			on, stats := runScheduledRewrite(fixture.id, fixture.phase, fixture.positive, fixture.rule, false)
			if on != direct {
				t.Fatalf("scheduler output differs from direct rule output:\n got=%q\nwant=%q", on, direct)
			}
			if want := (rewriteSchedulerMetrics{Considered: 1, Candidates: 1, Invoked: 1}); stats != want {
				t.Fatalf("positive stats = %+v, want %+v", stats, want)
			}
			off, offStats := runScheduledRewrite(fixture.id, fixture.phase, fixture.positive, fixture.rule, true)
			if off != direct {
				t.Fatalf("kill-switch output differs from direct rule output:\n got=%q\nwant=%q", off, direct)
			}
			if want := (rewriteSchedulerMetrics{Considered: 1, Candidates: 1, Invoked: 1}); offStats != want {
				t.Fatalf("kill-switch stats = %+v, want %+v", offStats, want)
			}

			if rewriteRuleApplicable(fixture.id, fixture.phase, fixture.nearMiss) {
				t.Fatalf("near miss is still considered applicable:\n%s", fixture.nearMiss)
			}
			if nearDirect := rewriteRuleExpectedOutput(fixture.id, fixture.rule, fixture.nearMiss); nearDirect != fixture.nearMiss {
				t.Fatalf("necessary condition is unsound: rule changed a near miss:\n got=%q", nearDirect)
			}
			nearOn, nearStats := runScheduledRewrite(fixture.id, fixture.phase, fixture.nearMiss, fixture.rule, false)
			if nearOn != fixture.nearMiss {
				t.Fatalf("scheduler changed a near miss:\n got=%q", nearOn)
			}
			if want := (rewriteSchedulerMetrics{Considered: 1, Skipped: 1}); nearStats != want {
				t.Fatalf("near-miss stats = %+v, want %+v", nearStats, want)
			}
			nearOff, _ := runScheduledRewrite(fixture.id, fixture.phase, fixture.nearMiss, fixture.rule, true)
			if nearOff != fixture.nearMiss {
				t.Fatalf("kill-switch rule changed a near miss:\n got=%q", nearOff)
			}
		})
	}
}

func runScheduledRewrite(id, phase, source string, rule func(string) string, disabled bool) (string, rewriteSchedulerMetrics) {
	d := &ClassObjectDumper{
		options:                  DecompileOptions{Mode: Compatibility},
		rewriteSchedulerDisabled: disabled,
	}
	out := d.sourceRewrite(id, phase, source, rule)
	return out, d.rewriteSchedulerStats
}

func schedulerTestHash(source string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(source)))
}

func TestRewriteSchedulerPreservesRecordsDiagnosticsAndHashes(t *testing.T) {
	initial := "class T {\n" +
		"\tpublic <T extends Throwable> void f(Throwable var1) throws T {\n" +
		"\t\tboolean var0 = false;\n" +
		"\t\tvar0 = 0;\n" +
		"\t\tthrow var1;\n" +
		"\t}\n" +
		"}\n"

	run := func(disabled bool) (string, *DecompileResult, rewriteSchedulerMetrics) {
		report := &DecompileResult{}
		d := &ClassObjectDumper{
			options:                  DecompileOptions{Mode: Compatibility},
			report:                   report,
			rewriteSchedulerDisabled: disabled,
		}
		source := initial
		source = d.sourceRewrite("fixBooleanZeroLiteral", "class_source", source, fixBooleanZeroLiteral)
		source = d.sourceRewrite("fixThrowTypeVarCast", "class_source", source, fixThrowTypeVarCast)
		source = d.sourceRewrite("scheduler-always-rule", "class_source", source, func(src string) string {
			return strings.ReplaceAll(src, "class T", "class U")
		})
		// The fixture has no switch breaks, so the scheduler can skip this rule.
		source = d.sourceRewrite("removeUnreachableSwitchBreak", "class_source", source, removeUnreachableSwitchBreak)
		return source, report, d.rewriteSchedulerStats
	}

	onSource, onReport, onStats := run(false)
	offSource, offReport, offStats := run(true)
	if onSource != offSource {
		t.Fatalf("scheduler changed final source:\n on=%q\noff=%q", onSource, offSource)
	}
	if !reflect.DeepEqual(onReport.RulesApplied, offReport.RulesApplied) {
		t.Fatalf("rewrite records diverged:\n on=%+v\noff=%+v", onReport.RulesApplied, offReport.RulesApplied)
	}
	if !reflect.DeepEqual(onReport.Diagnostics, offReport.Diagnostics) {
		t.Fatalf("diagnostics diverged:\n on=%+v\noff=%+v", onReport.Diagnostics, offReport.Diagnostics)
	}
	if onStats.Considered != 4 || offStats.Considered != 4 {
		t.Fatalf("considered counts = on:%d off:%d, want 4/4", onStats.Considered, offStats.Considered)
	}
	if onStats.Skipped != 1 {
		t.Fatalf("expected exactly one prefiltered rule: %+v", onStats)
	}
	if offStats.Skipped != 0 {
		t.Fatalf("kill switch skipped a rule: %+v", offStats)
	}
	if onStats.Candidates+onStats.Skipped != onStats.Considered {
		t.Fatalf("candidate/skip accounting = %+v", onStats)
	}

	s0 := initial
	s1 := fixBooleanZeroLiteral(s0)
	s2 := fixThrowTypeVarCast(s1)
	s3 := strings.ReplaceAll(s2, "class T", "class U")
	want := []RewriteRecord{
		{Rule: "fixBooleanZeroLiteral", Phase: "class_source", BeforeHash: schedulerTestHash(s0), AfterHash: schedulerTestHash(s1)},
		{Rule: "fixThrowTypeVarCast", Phase: "class_source", BeforeHash: schedulerTestHash(s1), AfterHash: schedulerTestHash(s2)},
		{Rule: "scheduler-always-rule", Phase: "class_source", BeforeHash: schedulerTestHash(s2), AfterHash: schedulerTestHash(s3)},
	}
	if !reflect.DeepEqual(onReport.RulesApplied, want) {
		t.Fatalf("hashes/records differ from historical values:\n got=%+v\nwant=%+v", onReport.RulesApplied, want)
	}
	if len(onReport.Diagnostics) != 3 {
		t.Fatalf("diagnostic count = %d, want 3: %+v", len(onReport.Diagnostics), onReport.Diagnostics)
	}
}

func TestRewriteSchedulerHashesEachStateOnce(t *testing.T) {
	report := &DecompileResult{}
	d := &ClassObjectDumper{
		options: DecompileOptions{Mode: Compatibility},
		report:  report,
	}
	first := d.sourceRewrite("scheduler-hash-a", "class_source", "A", func(string) string { return "B" })
	if first != "B" {
		t.Fatalf("first rewrite = %q", first)
	}
	noop := d.sourceRewrite("scheduler-hash-noop", "class_source", first, func(source string) string { return source })
	if noop != first {
		t.Fatalf("no-op rewrite changed source: %q", noop)
	}
	cycle := d.sourceRewrite("scheduler-hash-b", "class_source", first, func(string) string { return "A" })
	if cycle != first || len(report.RulesApplied) != 1 {
		t.Fatalf("cycle was not rejected: %q %+v", cycle, report)
	}
	if got := d.rewriteSchedulerStats.HashComputations; got != 2 {
		t.Fatalf("SHA-256 computations = %d, want 2 (A and B each once)", got)
	}
	if got := len(d.rewriteHashes); got != 2 {
		t.Fatalf("hash memo entries = %d, want 2", got)
	}
	if last := report.Diagnostics[len(report.Diagnostics)-1]; last.Code != "rewrite_cycle" {
		t.Fatalf("cycle diagnostic = %+v", last)
	}
}

func TestRewriteSchedulerDisableOption(t *testing.T) {
	const source = "void f() {\n\tint var1 = 0;\n}\n"
	run := func(disable bool) rewriteSchedulerMetrics {
		t.Helper()
		d := &ClassObjectDumper{options: DecompileOptions{Mode: Compatibility, DisableRewriteScheduler: disable}}
		_ = d.sourceRewrite("fixBooleanZeroLiteral", "class_source", source, fixBooleanZeroLiteral)
		return d.rewriteSchedulerStats
	}
	if got := run(false); got != (rewriteSchedulerMetrics{Considered: 1, Skipped: 1}) {
		t.Fatalf("default scheduler stats = %+v, want one skip", got)
	}
	if got := run(true); got != (rewriteSchedulerMetrics{Considered: 1, Candidates: 1, Invoked: 1}) {
		t.Fatalf("disabled scheduler stats = %+v, want unconditional invocation", got)
	}
}

func TestRewriteSchedulerRebuildsApplicabilityAfterAcceptedRewrite(t *testing.T) {
	source := "class T {\n\tvoid f() {\n\t\tint var1 = 0;\n\t}\n}\n"
	d := &ClassObjectDumper{options: DecompileOptions{Mode: Compatibility}}

	// Prime the index before the boolean declaration appears.
	skipped := d.sourceRewrite("fixBooleanZeroLiteral", "class_source", source, fixBooleanZeroLiteral)
	if skipped != source {
		t.Fatalf("rule changed a source with no literal trigger: %q", skipped)
	}
	if d.rewriteSchedulerStats.Skipped != 1 || d.rewriteSchedulerStats.Invoked != 0 {
		t.Fatalf("expected one skip before mutation: %+v", d.rewriteSchedulerStats)
	}

	// An accepted rewrite must invalidate the old index.
	mutated := d.sourceRewrite("scheduler-inject-literal", "class_source", source, func(text string) string {
		return strings.Replace(text, "int var1 = 0;", "boolean var1 = false;\n\t\tvar1 = 0;", 1)
	})
	if mutated == source {
		t.Fatal("injection rewrite did not change source")
	}
	changed := d.sourceRewrite("fixBooleanZeroLiteral", "class_source", mutated, fixBooleanZeroLiteral)
	if changed == mutated {
		t.Fatal("stale applicability index skipped a now-applicable rule")
	}
	if strings.Contains(changed, "var1 = 0;") || !strings.Contains(changed, "\tvar1 = false;") {
		t.Fatalf("rewrite did not render the boolean assignment:\n%s", changed)
	}
	if d.rewriteSchedulerStats.Invoked != 2 {
		t.Fatalf("invocation count = %d, want 2 (injection + boolean literal)", d.rewriteSchedulerStats.Invoked)
	}
}

func TestRewriteSchedulerNearMissPipelineMetrics(t *testing.T) {
	fixtures := schedulerRuleFixtures()
	source := syntheticSchedulerNearMissSource()
	d := &ClassObjectDumper{options: DecompileOptions{Mode: Compatibility}}
	for _, fixture := range fixtures {
		if got := d.sourceRewrite(fixture.id, fixture.phase, source, fixture.rule); got != source {
			t.Fatalf("%s changed a near-miss pipeline source", fixture.id)
		}
	}
	want := rewriteSchedulerMetrics{Considered: len(fixtures), Skipped: len(fixtures)}
	if d.rewriteSchedulerStats != want {
		t.Fatalf("near-miss metrics = %+v, want %+v", d.rewriteSchedulerStats, want)
	}
}

func syntheticSchedulerNearMissSource() string {
	unit := "class Synthetic {\n" +
		"\tint field = 0;\n" +
		"\tvoid method(int var0) {\n" +
		"\t\tint var1 = var0;\n" +
		"\t\tvar1 = var1 + 1;\n" +
		"\t\tif ((var1) > (0)){\n" +
		"\t\t\tvar1 = var1 - 1;\n" +
		"\t\t}\n" +
		"\t}\n" +
		"}\n"
	return strings.Repeat(unit, 512)
}

func TestRewriteSchedulerDecompileEquivalence(t *testing.T) {
	paths := []string{
		"testdata/regression/SwitchThrowingDefaultBreakSeed.class",
		"testdata/regression/TryBreakReturnSeed.class",
		"testdata/regression/ThrowTypeVarCastSeed.class",
		"testdata/GenericMessageEndpoint.class",
		"testdata/regression/ConnPoolByRoute.class",
		"testdata/regression/XStream.class",
		"testdata/regression/CodecEncoding.class",
		"testdata/regression/TwoDigitYear.class",
		"testdata/regression/ExceptionSentinelSeed.class",
		"testdata/regression/FactoryReturnRawBridgeSeed.class",
		"testdata/regression/SpringDataBufferEncoder.class",
		"testdata/regression/Transmitter.class",
		"testdata/regression/ExchangeFinder.class",
		"testdata/regression/RealConnection.class",
		"testdata/regression/Http2Connection.class",
		"testdata/regression/Http2Stream.class",
		"testdata/regression/DiskLruCache$3.class",
		"testdata/regression/PublicSuffixDatabase.class",
	}
	for _, path := range paths {
		path := path
		t.Run(path, func(t *testing.T) {
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			on, onErr := DecompileWithOptions(raw, DecompileOptions{
				Mode: Compatibility,
			})
			off, offErr := DecompileWithOptions(raw, DecompileOptions{
				Mode:                    Compatibility,
				DisableRewriteScheduler: true,
			})
			if (onErr == nil) != (offErr == nil) {
				t.Fatalf("error presence diverged: on=%v off=%v", onErr, offErr)
			}
			if onErr != nil && onErr.Error() != offErr.Error() {
				t.Fatalf("error text diverged: on=%v off=%v", onErr, offErr)
			}
			if on.Source != off.Source {
				t.Fatalf("source diverged:\n on=%q\noff=%q", on.Source, off.Source)
			}
			if on.Status != off.Status {
				t.Fatalf("status diverged: on=%q off=%q", on.Status, off.Status)
			}
			if !reflect.DeepEqual(on.RulesApplied, off.RulesApplied) {
				t.Fatalf("rewrite records diverged:\n on=%+v\noff=%+v", on.RulesApplied, off.RulesApplied)
			}
			if !reflect.DeepEqual(on.Diagnostics, off.Diagnostics) {
				t.Fatalf("diagnostics diverged:\n on=%+v\noff=%+v", on.Diagnostics, off.Diagnostics)
			}
			if !reflect.DeepEqual(on.StubMethods, off.StubMethods) {
				t.Fatalf("stub methods diverged:\n on=%+v\noff=%+v", on.StubMethods, off.StubMethods)
			}
		})
	}
}

func TestRewriteSchedulerSkipsInapplicableRulesOnRealClass(t *testing.T) {
	raw, err := os.ReadFile("testdata/regression/SwitchThrowingDefaultBreakSeed.class")
	if err != nil {
		t.Fatal(err)
	}
	obj, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	d := NewClassObjectDumper(obj)
	d.options = DecompileOptions{Mode: Compatibility, TargetSourceVersion: 8}
	d.report = &DecompileResult{}
	source, err := d.DumpClass()
	if err != nil {
		t.Fatal(err)
	}
	if source == "" {
		t.Fatal("empty class source")
	}
	stats := d.rewriteSchedulerStats
	t.Logf("rewrite scheduler stats for SwitchThrowingDefaultBreakSeed: %+v", stats)
	if stats.Considered < len(classSourceRewriteOrder) {
		t.Fatalf("considered = %d, want at least %d", stats.Considered, len(classSourceRewriteOrder))
	}
	if stats.Skipped == 0 {
		t.Fatalf("no rule was prefilttered on a class-source pipeline: %+v", stats)
	}
	if stats.Candidates+stats.Skipped != stats.Considered {
		t.Fatalf("candidate/skip accounting = %+v", stats)
	}
	if stats.Invoked > stats.Candidates {
		t.Fatalf("invoked exceeds candidates: %+v", stats)
	}
}

// BenchmarkDecompileSchedulerPipeline measures the whole Compatibility pass on
// a real class. Both variants produce the same source and rewrite records.
func BenchmarkDecompileSchedulerPipeline(b *testing.B) {
	raw, err := os.ReadFile("testdata/regression/RealConnection.class")
	if err != nil {
		b.Fatal(err)
	}
	for _, disabled := range []bool{true, false} {
		name := "scheduler_on"
		if disabled {
			name = "scheduler_off"
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if _, err := DecompileWithOptions(raw, DecompileOptions{
					Mode:                    Compatibility,
					DisableRewriteScheduler: disabled,
				}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkRewriteSchedulerNearMissPipeline(b *testing.B) {
	source := syntheticSchedulerNearMissSource()
	fixtures := schedulerRuleFixtures()
	for _, disabled := range []bool{true, false} {
		name := "scheduler_on"
		if disabled {
			name = "scheduler_off"
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			var stats rewriteSchedulerMetrics
			for i := 0; i < b.N; i++ {
				d := &ClassObjectDumper{
					options:                  DecompileOptions{Mode: Compatibility},
					rewriteSchedulerDisabled: disabled,
				}
				for _, fixture := range fixtures {
					_ = d.sourceRewrite(fixture.id, fixture.phase, source, fixture.rule)
				}
				stats = d.rewriteSchedulerStats
			}
			b.ReportMetric(float64(stats.Considered), "considered")
			b.ReportMetric(float64(stats.Candidates), "candidates")
			b.ReportMetric(float64(stats.Invoked), "invoked")
			b.ReportMetric(float64(stats.Skipped), "skipped")
		})
	}
}
