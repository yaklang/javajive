package core

import (
	"fmt"
	"sort"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/internal/log"
)

// TraceConfig controls structured internal decompiler diagnostics.
type TraceConfig struct {
	ClassFilter     string
	MethodFilter    string
	VarTable        bool
	VarFold         bool
	RewriteVar      bool
	SlotVersion     bool
	CtorArrayInline bool
}

func (d *Decompiler) currentTraceConfig() TraceConfig {
	if d == nil || d.Trace == nil {
		return TraceConfig{}
	}
	return *d.Trace
}

func (d *Decompiler) traceEnabled(kind string) bool {
	cfg := d.currentTraceConfig()
	switch kind {
	case "var-table":
		if !cfg.VarTable {
			return false
		}
	case "var-fold":
		if !cfg.VarFold {
			return false
		}
	case "slot-version":
		if !cfg.SlotVersion {
			return false
		}
	case "ctor-array-inline":
		if !cfg.CtorArrayInline {
			return false
		}
	default:
		return false
	}
	if cfg.ClassFilter != "" && !strings.Contains(d.FunctionContext.ClassName, cfg.ClassFilter) {
		return false
	}
	if cfg.MethodFilter != "" && !strings.Contains(d.traceMethodName(), cfg.MethodFilter) {
		return false
	}
	return true
}

// TraceRewriteVarEnabled reports whether variable-rewriting traces are enabled for this method.
func TraceRewriteVarEnabled(cfg *TraceConfig, className, methodName string) bool {
	if cfg == nil || !cfg.RewriteVar {
		return false
	}
	if cfg.ClassFilter != "" && !strings.Contains(className, cfg.ClassFilter) {
		return false
	}
	if cfg.MethodFilter != "" && !strings.Contains(methodName, cfg.MethodFilter) {
		return false
	}
	return true
}

// TraceRewriteVar emits a variable-rewriting trace log when enabled in cfg.
func TraceRewriteVar(cfg *TraceConfig, className, methodName, format string, args ...any) {
	if !TraceRewriteVarEnabled(cfg, className, methodName) {
		return
	}
	log.Infof("[jdec-trace][rewrite-var] %s.%s "+format, append([]any{className, methodName}, args...)...)
}

func (d *Decompiler) traceMethodName() string {
	if d.FunctionContext == nil || d.FunctionContext.FunctionName == "" {
		return "<unknown>"
	}
	return d.FunctionContext.FunctionName
}

func (d *Decompiler) tracef(kind, format string, args ...any) {
	if !d.traceEnabled(kind) {
		return
	}
	log.Infof("[jdec-trace][%s] %s.%s "+format, append([]any{kind, d.FunctionContext.ClassName, d.traceMethodName()}, args...)...)
}

func traceRef(ref *values.JavaRef, ctx *class_context.ClassContext) string {
	if ref == nil {
		return "<nil>"
	}
	name := "<nil-id>"
	if ref.Id != nil {
		name = ref.Id.String()
	}
	return fmt.Sprintf("%s/%s/%s", name, ref.VarUid, traceType(ref.Type()))
}

// Trace arguments are evaluated even when tracef's gate is closed. A diagnostic
// must never render source or query a deferred lexical/constructor capability.
func traceType(t types.JavaType) string {
	if t == nil {
		return "<nil-type>"
	}
	switch raw := t.RawType().(type) {
	case *types.JavaClass:
		return raw.Name
	case *types.JavaPrimer:
		return raw.Name
	case *types.JavaFuncType:
		return raw.Desc
	default:
		return fmt.Sprintf("%T", t.RawType())
	}
}

func traceValue(v values.JavaValue, ctx *class_context.ClassContext) string {
	if v == nil {
		return "<nil>"
	}
	if ref, ok := v.(*values.JavaRef); ok {
		return traceRef(ref, ctx)
	}
	typ := traceType(v.Type())
	switch x := v.(type) {
	case *values.NewExpression:
		return fmt.Sprintf("%T/%s/newPC=%d/original=%v", v, typ, x.OriginPC, x.HasOriginPC)
	case *values.FunctionCallExpression:
		return fmt.Sprintf("%T/%s/%s.%s%s/pc=%d/original=%v", v, typ, x.ClassName, x.FunctionName, x.Descriptor, x.OriginPC, x.HasOriginPC)
	}
	return fmt.Sprintf("%T/%s", v, typ)
}

func traceVarTable(varTable map[int]*values.JavaRef, ctx *class_context.ClassContext) string {
	slots := make([]int, 0, len(varTable))
	for slot := range varTable {
		slots = append(slots, slot)
	}
	sort.Ints(slots)
	parts := make([]string, 0, len(slots))
	for _, slot := range slots {
		parts = append(parts, fmt.Sprintf("%d=%s", slot, traceRef(varTable[slot], ctx)))
	}
	return strings.Join(parts, ",")
}
