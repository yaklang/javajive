package javaclassparser

import (
	"crypto/sha256"
	"fmt"
	"strings"
)

// Historical rule IDs retained for readers of existing rewrite reports.
const (
	RewriteFixShadowFieldSuperAssign = "fixShadowFieldSuperAssign"
	RewriteFixTryBreakReturn         = "fixTryBreakReturn"
)

// Deprecated: empty source labels do not prove an exceptional method exit.
// Retained as an identifier for readers of historical rewrite reports only.
const RewriteFixEmptySwitchDefault = "fixEmptySwitchDefault"

// RewriteContract describes a narrow production rule: predicates, phase, and
// whether the Java-lexical shield must wrap the string transform.
type RewriteContract struct {
	ID            string
	Phase         string
	Preconditions string
	Shield        bool
	Apply         func(string) string
	Matches       func(string) bool
}

var rewriteContracts = map[string]RewriteContract{}

// ContractedRewriteIDs returns the IDs of active contracted source rules.
func ContractedRewriteIDs() []string {
	return []string{}
}

func lookupRewriteContract(id string) (RewriteContract, bool) {
	c, ok := rewriteContracts[id]
	return c, ok
}

// wrapContractedSourceRule is the sourceRewrite hook: contracted string rules
// run behind rewriteJavaCode so literals/comments/text-blocks are not mutated.
func wrapContractedSourceRule(id string, rule func(string) string) func(string) string {
	spec, ok := rewriteContracts[id]
	if !ok || !spec.Shield || rule == nil {
		return nil
	}
	return func(src string) string {
		return rewriteJavaCode(src, rule)
	}
}

// ApplyContractedRule applies a named production rule with lexical shielding.
func ApplyContractedRule(id, source string) string {
	spec, ok := rewriteContracts[id]
	if !ok || spec.Apply == nil {
		return source
	}
	if spec.Shield {
		return rewriteJavaCode(source, spec.Apply)
	}
	return spec.Apply(source)
}

const defaultRewriteBudget = 64

// RewriteContractEngine is a Mode-isolated registry used by T27 oscillation
// tests and as the contract view of sourceRewrite provenance.
type RewriteContractEngine struct {
	Mode        DecompileMode
	Budget      int
	Seen        map[string]bool
	Chain       []string
	Records     []RewriteRecord
	Diagnostics []DecompileDiagnostic
	applied     int
}

func NewRewriteContractEngine(mode DecompileMode) *RewriteContractEngine {
	return &RewriteContractEngine{
		Mode:   mode,
		Budget: defaultRewriteBudget,
		Seen:   map[string]bool{},
	}
}

func hashSource(s string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(s)))
}

// Apply runs one rule. Precision is a no-op. A→B→A or budget exhaustion
// rejects deterministically and records rewrite_cycle plus the rule chain.
func (e *RewriteContractEngine) Apply(id, phase, source string, rule func(string) string) string {
	if e == nil {
		return source
	}
	if e.Mode == Precision || e.Mode == "" {
		return source
	}
	if rule == nil {
		return source
	}
	if spec, ok := rewriteContracts[id]; ok && spec.Shield {
		rule = wrapContractedSourceRule(id, rule)
	}
	if e.Budget <= 0 {
		e.Budget = defaultRewriteBudget
	}
	if e.applied >= e.Budget {
		e.Diagnostics = append(e.Diagnostics, DecompileDiagnostic{
			Code:    "rewrite_budget",
			Rule:    id,
			Message: "rewrite budget exhausted; chain=" + joinRuleChain(e.Chain),
		})
		return source
	}
	e.applied++
	changed := rule(source)
	if changed == source {
		return source
	}
	before, after := hashSource(source), hashSource(changed)
	if e.Seen == nil {
		e.Seen = map[string]bool{}
	}
	e.Seen[before] = true
	if phase == "class_source" && e.Seen[after] {
		e.Chain = append(e.Chain, id)
		e.Diagnostics = append(e.Diagnostics, DecompileDiagnostic{
			Code:    "rewrite_cycle",
			Rule:    id,
			Message: "Rejected source rewrite that restores an earlier class state. chain=" + joinRuleChain(e.Chain),
		})
		return source
	}
	e.Seen[after] = true
	e.Chain = append(e.Chain, id)
	e.Records = append(e.Records, RewriteRecord{Rule: id, Phase: phase, BeforeHash: before, AfterHash: after})
	e.Diagnostics = append(e.Diagnostics, DecompileDiagnostic{
		Code:    "compatibility_rewrite",
		Rule:    id,
		Message: "Legacy source recovery changed output without bytecode-level proof; validate behavior separately.",
	})
	return changed
}

func joinRuleChain(chain []string) string {
	var out strings.Builder
	for i, id := range chain {
		if i > 0 {
			out.WriteString("->")
		}
		out.WriteString(id)
	}
	return out.String()
}

// classSourceRewriteOrder mirrors the Compatibility call sites in dumper.go.
var classSourceRewriteOrder = []string{
	"fixLambdaLoopCapture",
	"removeUnreachableSwitchBreak",
	"fixThrowTypeVarCast",
	"fixAlreadyCaughtDuplicateCatch",
	"fixDupThrowableCatchFinally",
	"fixCtorNPECheckBeforeThis",
	"fixCtorDelegationArgumentSpills",
	"fixEnumClinitIllegalNew",
	"fixKotlinEnumEntries",
	"fixHardjarShapes",
	"fixBooleanZeroLiteral",
	"fixObjectUsedAsInt",
	"fixThrowObjectAsThrowable",
}

// methodSourceRewriteOrder mirrors the passes run for each method.
var methodSourceRewriteOrder = []string{
	"hoistSameTypeEscapedLocals",
	"addMissingGeneratedLocalDecls",
}

// rewriteRuleKey names one rule in one phase. A rule may carry different
// necessary conditions in different phases, so the phase is part of the key.
type rewriteRuleKey struct {
	ID    string
	Phase string
}

// rewriteNeedleSet is one DNF alternative: every literal must be present in
// the source before the rule can change it. An alternative is not a sufficient
// condition; it only permits invocation.
type rewriteNeedleSet []string

// rewriteRuleSpec is immutable applicability metadata. An empty Alternatives
// list means the rule is Always applicable and must execute conservatively.
type rewriteRuleSpec struct {
	Alternatives []rewriteNeedleSet
}

// rewriteRuleSpecs holds necessary-condition metadata for the small, audited
// prefilter set. Rules absent from this map are Always applicable. The map is
// initialized once and never mutated. Every needle below is a literal that the
// rule implementation itself requires (either an explicit early guard or an
// exact pattern it must find), so absence proves the rule cannot change source.
var rewriteRuleSpecs = map[rewriteRuleKey]rewriteRuleSpec{
	{ID: "removeUnreachableSwitchBreak", Phase: "class_source"}: {
		// The rule only removes a line matching ^(\t+)break;$.
		Alternatives: []rewriteNeedleSet{{"break;"}},
	},
	{ID: "fixThrowTypeVarCast", Phase: "class_source"}: {
		// Requires a `throws T {` signature and a `throw <var>;` statement.
		// The keywords (not the following whitespace) are the necessary
		// condition: the implementation accepts any \s+ separator.
		Alternatives: []rewriteNeedleSet{{"throws", "throw"}},
	},
	{ID: "fixBooleanZeroLiteral", Phase: "class_source"}: {
		// The rule only rewrites chunks belonging to a `boolean varN` local.
		Alternatives: []rewriteNeedleSet{{"boolean var"}},
	},
}

func lookupRewriteRuleSpec(id, phase string) (rewriteRuleSpec, bool) {
	spec, ok := rewriteRuleSpecs[rewriteRuleKey{ID: id, Phase: phase}]
	return spec, ok
}

// rewriteApplicabilityIndex caches literal presence for one immutable source
// state. Callers must rebuild it whenever the source changes; the dumper also
// stamps it with a mutation epoch so a stale index is never consulted.
type rewriteApplicabilityIndex struct {
	source   string
	epoch    uint64
	presence map[string]bool
}

func (i *rewriteApplicabilityIndex) contains(needle string) bool {
	if present, ok := i.presence[needle]; ok {
		return present
	}
	present := strings.Contains(i.source, needle)
	i.presence[needle] = present
	return present
}

// rewriteSpecApplicable evaluates DNF: at least one alternative must have every
// one of its literal needles present. It never proves applicability; it only
// rejects rules whose required literals are provably absent.
func rewriteSpecApplicable(spec rewriteRuleSpec, index *rewriteApplicabilityIndex) bool {
	if len(spec.Alternatives) == 0 {
		return true
	}
	for _, alternative := range spec.Alternatives {
		if len(alternative) == 0 {
			return true
		}
		present := true
		for _, needle := range alternative {
			if !index.contains(needle) {
				present = false
				break
			}
		}
		if present {
			return true
		}
	}
	return false
}

// rewriteRuleApplicable is the index-free form used by focused tests.
func rewriteRuleApplicable(id, phase, source string) bool {
	spec, ok := lookupRewriteRuleSpec(id, phase)
	if !ok {
		return true
	}
	return rewriteSpecApplicable(spec, &rewriteApplicabilityIndex{
		source:   source,
		presence: make(map[string]bool),
	})
}
