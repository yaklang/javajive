package core

import "testing"

func TestRewriteTraceKeepsRequestGateAndFilters(t *testing.T) {
	for _, scenario := range []string{"nil config", "unrelated trace", "enabled", "class miss", "method miss", "matching filters"} {
		t.Run(scenario, func(t *testing.T) {
			var cfg *TraceConfig
			switch scenario {
			case "unrelated trace":
				cfg = &TraceConfig{VarTable: true}
			case "enabled":
				cfg = &TraceConfig{RewriteVar: true}
			case "class miss":
				cfg = &TraceConfig{RewriteVar: true, ClassFilter: "missing"}
			case "method miss":
				cfg = &TraceConfig{RewriteVar: true, MethodFilter: "missing"}
			case "matching filters":
				cfg = &TraceConfig{RewriteVar: true, ClassFilter: "Example", MethodFilter: "run"}
			}
			want := scenario == "enabled" || scenario == "matching filters"
			if got := TraceRewriteVarEnabled(cfg, "probe.Example", "run"); got != want {
				t.Fatalf("got=%v want=%v", got, want)
			}
			if TraceRewriteVarEnabled(&TraceConfig{}, "probe.Example", "run") {
				t.Fatal("empty config should not enable trace")
			}
		})
	}
}
