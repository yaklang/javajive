package javaclassparser

import (
	"os"
	"strings"
	"testing"
)

func TestSwitchThrowingDefaultBreakIsLoadBearing(t *testing.T) {
	data, err := os.ReadFile("testdata/regression/SpringAsmClassReader.class")
	if err != nil {
		t.Fatalf("read ClassReader seed: %v", err)
	}

	on, err := Decompile(data)
	if err != nil {
		t.Fatalf("decompile (fix ON) failed: %v", err)
	}
	onBody := opcodeSizeSwitchBody(on)
	if onBody == "" {
		t.Fatalf("fix ON: opcode-size switch (case 188 / + (2)) not found:\n%s", truncate(on, 2000))
	}
	if strings.Contains(onBody, "+ (2);\n\t\t\t\t\t\tcontinue;") {
		off, err := Decompile(data)
		if err != nil || opcodeSizeSwitchBody(off) != onBody {
			t.Fatalf("structural continue changed with source repair off: %v", err)
		}
		return
	}
	if !strings.Contains(onBody, "+ (2);\nbreak;") && !assignmentThenBreak(onBody, "+ (2);") {
		t.Errorf("fix ON: expected break after `+ (2)` in opcode-size switch, got:\n%s", onBody)
	}

}

// opcodeSizeSwitchBody extracts the unique `case 188:` … `throw new IllegalArgumentException();`
// window of ClassReader.readCode's instruction-size switch.
func opcodeSizeSwitchBody(src string) string {
	const startNeedle = "case 188:"
	const endNeedle = "throw new IllegalArgumentException();"
	idx := 0
	for {
		i := strings.Index(src[idx:], startNeedle)
		if i < 0 {
			return ""
		}
		i += idx
		rest := src[i:]
		if !strings.Contains(rest[:min(len(rest), 400)], "+ (2)") {
			idx = i + len(startNeedle)
			continue
		}
		j := strings.Index(rest, endNeedle)
		if j < 0 {
			return ""
		}
		return rest[:j+len(endNeedle)]
	}
}

func assignmentThenBreak(body, assign string) bool {
	i := strings.Index(body, assign)
	if i < 0 {
		return false
	}
	after := strings.TrimSpace(body[i+len(assign):])
	return strings.HasPrefix(after, "break;")
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
