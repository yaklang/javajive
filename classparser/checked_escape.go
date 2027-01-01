package javaclassparser

import (
	"fmt"
	"slices"
	"strings"

	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/classparser/decompiler/core/callbinding"
	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/statements"
	"github.com/yaklang/javajive/classparser/decompiler/core/values"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
	"github.com/yaklang/javajive/classparser/decompiler/rewriter"
)

func originalMethodExceptions(object *ClassObject, method *MemberInfo) ([]string, bool) {
	if object == nil || method == nil {
		return nil, false
	}
	var out []string
	for _, attribute := range method.Attributes {
		if attr, ok := attribute.(*ExceptionsAttribute); ok {
			for _, index := range attr.ExceptionIndexTable {
				constant, err := object.getConstantInfo(index)
				if err != nil {
					return nil, false
				}
				class, ok := constant.(*ConstantClassInfo)
				if !ok || class == nil {
					return nil, false
				}
				name, err := object.getUtf8(class.NameIndex)
				if err != nil || name == "" {
					return nil, false
				}
				out = append(out, strings.ReplaceAll(name, ".", "/"))
			}
		}
	}
	return out, true
}

func exactInvocationExceptions(provider callbinding.Provider, owner, name, descriptor string) ([]string, bool) {
	if provider == nil {
		return nil, false
	}
	queue := []string{strings.ReplaceAll(owner, ".", "/")}
	seen := map[string]bool{}
	for len(queue) > 0 && len(seen) < 128 {
		current := queue[0]
		queue = queue[1:]
		if seen[current] {
			continue
		}
		seen[current] = true
		class, ok := provider(current)
		if !ok || !class.MembersComplete {
			return nil, false
		}
		var found []callbinding.Method
		for _, method := range class.Methods {
			if method.Name == name && method.Desc == descriptor {
				found = append(found, method)
			}
		}
		if len(found) > 1 {
			return nil, false
		}
		if len(found) == 1 {
			return slices.Clone(found[0].Exceptions), found[0].ExceptionsKnown
		}
		if name == "<init>" || !class.ParentsComplete {
			return nil, false
		}
		if len(queue)+len(class.Parents) > 128 {
			return nil, false
		}
		queue = append(queue, class.Parents...)
	}
	return nil, false
}

func originalExceptionCovered(exception, declared string, provider callbinding.Provider) bool {
	if exception == declared || declared == "java/lang/Throwable" {
		return true
	}
	if provider == nil {
		return false
	}
	queue := []string{exception}
	seen := map[string]bool{}
	for len(queue) > 0 && len(seen) < 128 {
		current := queue[0]
		queue = queue[1:]
		if seen[current] {
			continue
		}
		seen[current] = true
		class, known := provider(current)
		parents := class.Parents
		if !known || strings.ReplaceAll(class.Name, ".", "/") != current || !class.ParentsComplete {
			platformParents, platformKnown := types.KnownPlatformSuperTypes(strings.ReplaceAll(current, "/", "."))
			if !platformKnown {
				return false
			}
			parents = make([]string, len(platformParents))
			for i, parent := range platformParents {
				parents[i] = strings.ReplaceAll(parent, ".", "/")
			}
		}
		if len(queue)+len(parents) > 128 {
			return false
		}
		for _, parent := range parents {
			if parent == declared {
				return true
			}
			queue = append(queue, parent)
		}
	}
	return false
}

func originalExceptionUnchecked(exception string, provider callbinding.Provider) bool {
	for _, anchor := range []string{"java/lang/RuntimeException", "java/lang/Error"} {
		if originalExceptionCovered(exception, anchor, provider) {
			return true
		}
	}
	return false
}

// A typed handler contains its incoming checked exception when every typed path
// exits normally or throws an operand permitted by the caller's declaration at
// its original decoded ATHROW. That includes unchecked throws and independently
// declared checked wrappers. Raw catch-all cleanup never proves containment:
// its synthetic ATHROW propagates the original exception.
func typedAbsorbingHandlers(body []statements.Statement, permittedThrows map[int]bool) map[int]bool {
	result := map[int]bool{}
	remaining := 1024
	var absorbs func([]statements.Statement) bool
	absorbs = func(list []statements.Statement) bool {
		for _, statement := range list {
			remaining--
			if remaining < 0 || statement == nil {
				return false
			}
			switch x := statement.(type) {
			case *statements.CustomStatement:
				// A sealed break/continue has no value or invocation operand and
				// cannot rethrow this handler's incoming exception. Its target
				// binding belongs to the control-flow proof; catch containment
				// does not require that the transfer exit the surrounding loop.
				// Opaque text and legacy Name/LoopTransferKind annotations do
				// not grant this capability. Other decoded effects and throws
				// remain checked independently at their original bytecode PCs.
				if x.SourceTransferOnly() {
					continue
				}
				if x == nil || x.ThrownValue == nil || !x.HasOriginPC || !permittedThrows[x.OriginPC] {
					return false
				}
			case *statements.IfStatement:
				if x == nil || !absorbs(x.IfBody) || !absorbs(x.ElseBody) {
					return false
				}
			case *statements.TryCatchStatement:
				if x == nil || !absorbs(x.TryBody) {
					return false
				}
				for _, arm := range x.CatchBodies {
					if !absorbs(arm) {
						return false
					}
				}
			// These containers add no explicit throw. Validate every statement
			// position, including for init/update and every switch arm. Actual
			// callee exceptions and ATHROW PCs are checked against raw handler
			// ranges independently below; this is not an effect waiver.
			case *statements.WhileStatement:
				if x == nil || x.ConditionValue == nil || !absorbs(x.Body) {
					return false
				}
			case *statements.DoWhileStatement:
				if x == nil || x.ConditionValue == nil || !absorbs(x.Body) {
					return false
				}
			case *statements.ForStatement:
				if x == nil || x.Condition == nil || !absorbs([]statements.Statement{x.InitVar, x.EndExp}) || !absorbs(x.SubStatements) {
					return false
				}
			case *statements.SwitchStatement:
				if x == nil || x.Value == nil {
					return false
				}
				for _, arm := range x.Cases {
					if arm == nil || !absorbs(arm.Body) {
						return false
					}
				}
			case *statements.SynchronizedStatement:
				if x == nil {
					return false
				}
				if _, known := x.OriginalMonitorEnterPC(); !known || !absorbs(x.Body) {
					return false
				}
			case *statements.AssignStatement, *statements.ExpressionStatement, *statements.ReturnStatement, *values.JavaExpression:
			case *statements.MiddleStatement:
				if x == nil || x.Data != nil || (x.Flag != "start" && x.Flag != "end") {
					return false
				}
			default:
				return false
			}
		}
		return true
	}
	var visit func([]statements.Statement)
	visit = func(list []statements.Statement) {
		for _, statement := range list {
			remaining--
			if remaining < 0 {
				return
			}
			switch x := statement.(type) {
			case *statements.TryCatchStatement:
				if x == nil {
					continue
				}
				catchBodies := x.CatchBodies
				if view, known := rewriter.RecoverCatchAllFinally(x); known {
					// The copied enclosing cleanup is outside these typed
					// handlers. Its nested synthetic rethrows cannot make a
					// handler propagate the exception it already contained.
					// All real invokes/throws are still checked at raw PCs.
					catchBodies = view.CatchBodies
				}
				for i, handler := range x.Handlers {
					if !handler.CatchAll && handler.EntryPC >= 0 && i < len(catchBodies) && absorbs(catchBodies[i]) {
						result[handler.EntryPC] = true
					}
				}
				visit(x.TryBody)
				for _, arm := range x.CatchBodies {
					visit(arm)
				}
			case *statements.IfStatement:
				if x != nil {
					visit(x.IfBody)
					visit(x.ElseBody)
				}
			case *statements.WhileStatement:
				if x != nil {
					visit(x.Body)
				}
			case *statements.DoWhileStatement:
				if x != nil {
					visit(x.Body)
				}
			case *statements.ForStatement:
				if x != nil {
					visit(x.SubStatements)
				}
			case *statements.SynchronizedStatement:
				if x != nil {
					visit(x.Body)
				}
			case *statements.SwitchStatement:
				if x != nil {
					for _, arm := range x.Cases {
						if arm != nil {
							visit(arm.Body)
						}
					}
				}
			}
		}
	}
	visit(body)
	return result
}

// Positive evidence comes from the actual callee declaration and decoded
// invoke PC. An absent declaration is unknown, never a guessed checked throw.
// Unknown exception ancestry is conservatively treated as potentially checked;
// the resulting bridge propagates the same Throwable without wrapping it.
func (c *ClassObjectDumper) methodNeedsCheckedEscape(code *CodeAttribute, body []statements.Statement, method *MemberInfo, plans ...*constructorSourceBoundary) (bool, error) {
	return c.methodNeedsCheckedEscapeProof(code, body, method, nil, plans...)
}

func (c *ClassObjectDumper) methodNeedsCheckedEscapeProof(code *CodeAttribute, body []statements.Statement, method *MemberInfo, ordinary *ordinaryConstructorThrowsScope, plans ...*constructorSourceBoundary) (bool, error) {
	return c.methodNeedsCheckedEscapeAllProof(code, body, method, ordinary, nil, plans...)
}

func (c *ClassObjectDumper) methodNeedsCheckedEscapeAllProof(code *CodeAttribute, body []statements.Statement, method *MemberInfo, ordinary *ordinaryConstructorThrowsScope, functional *genericFunctionalThrowsScope, plans ...*constructorSourceBoundary) (bool, error) {
	if code == nil || c.FuncCtx == nil {
		return false, nil
	}
	declared, known := originalMethodExceptions(c.obj, method)
	if !known {
		return false, fmt.Errorf("unknown caller Exceptions metadata")
	}
	provider := c.FuncCtx.InvocationMetadata
	type checkedEscapeOp struct {
		pc       uint16
		cpIndex  uint16
		opcode   uint8
		hasIndex bool
	}
	var (
		opIdx      int
		first0Op   int
		first0PC   uint16
		first1Op   int
		first1PC   uint16
		first1Idx  uint16
		first1Data bool
		sites      []checkedEscapeOp
	)
	if err := core.ScanBytecode(code.Code, func(opcode int, pc uint16, isWide bool, data []byte) bool {
		if opIdx == 0 {
			first0Op = opcode
			first0PC = pc
		} else if opIdx == 1 {
			first1Op = opcode
			first1PC = pc
			if len(data) >= 2 {
				first1Idx = uint16(core.Convert2bytesToInt(data[:2]))
				first1Data = true
			}
		}
		opIdx++
		switch opcode {
		case core.OP_ATHROW:
			sites = append(sites, checkedEscapeOp{pc: pc, opcode: uint8(opcode)})
		case core.OP_INVOKEVIRTUAL, core.OP_INVOKESTATIC, core.OP_INVOKESPECIAL, core.OP_INVOKEINTERFACE:
			s := checkedEscapeOp{pc: pc, opcode: uint8(opcode)}
			if len(data) >= 2 {
				s.cpIndex = uint16(core.Convert2bytesToInt(data[:2]))
				s.hasIndex = true
			}
			sites = append(sites, s)
		}
		return true
	}); err != nil {
		return false, err
	}
	delegatePC := constructorDelegationPC(body)
	var sourcePlan *constructorSourceBoundary
	if len(plans) > 0 {
		sourcePlan = plans[0]
		if sourcePlan != nil {
			delegatePC = sourcePlan.pc
		}
	}
	// The IR may omit an implicit no-argument superclass delegation. Recover
	// its exact raw prefix only when complete declaration metadata proves all
	// checked exceptions are already declared by this caller. The implicit
	// Java super() still runs first, preserving its effects and failures.
	if delegatePC < 0 && opIdx >= 2 && first0Op == core.OP_ALOAD_0 && first0PC == 0 && first1Op == core.OP_INVOKESPECIAL && first1Data {
		member, ok := GetValueFromCP(c.ConstantPool, int(first1Idx)).(*values.JavaClassMember)
		if ok && member != nil && strings.ReplaceAll(member.Name, ".", "/") == c.obj.GetSupperClassName() && member.Member == "<init>" && member.Description == "()V" {
			exceptions, complete := exactInvocationExceptions(provider, member.Name, member.Member, member.Description)
			// Object() is a language-defined no-throws constructor; every
			// other superclass requires its original declaration witness.
			if strings.ReplaceAll(member.Name, ".", "/") == "java/lang/Object" {
				exceptions, complete = nil, true
			}
			for _, exception := range exceptions {
				if originalExceptionUnchecked(exception, provider) {
					continue
				}
				covered := false
				for _, allowed := range declared {
					covered = covered || originalExceptionCovered(exception, allowed, provider)
				}
				if !covered {
					complete = false
					break
				}
			}
			if complete {
				delegatePC = int(first1PC)
			}
		}
	}
	if delegatePC < 0 && c.options.RetainUnprovedSource {
		if mName, _ := c.obj.getUtf8(method.NameIndex); mName == "<init>" {
			delegatePC = c.retainedOmittedSuperInitPC(code)
		}
	}
	thrownTypes := checkedEscapeThrownTypes(body, provider)
	if len(thrownTypes) != 0 {
		for pc, precise := range c.preciseCatchRethrows(body, code) {
			if precise {
				delete(thrownTypes, pc)
			}
		}
	}
	permittedThrows := map[int]bool{}
	for _, site := range sites {
		if int(site.opcode) == core.OP_ATHROW {
			pc := int(site.pc)
			if name := thrownTypes[pc]; name != "" {
				permitted := originalExceptionUnchecked(name, provider)
				for _, allowed := range declared {
					permitted = permitted || originalExceptionCovered(name, allowed, provider)
				}
				permittedThrows[pc] = permitted
			}
		}
	}
	absorbing := typedAbsorbingHandlers(body, permittedThrows)
	var retainedCatchAllAbsorbing map[int]bool
	if c.options.RetainUnprovedSource {
		retainedCatchAllAbsorbing = catchAllNonFinallyAbsorbingHandlers(body, permittedThrows)
	}
	for _, site := range sites {
		var exceptions []string
		invocationAllowed := declared
		needsDelegateSourceThrows := false
		if int(site.opcode) == core.OP_ATHROW {
			// An invocation is not required for a checked object to escape.
			// Pair the typed operand with the actual decoded ATHROW PC.
			if exception := thrownTypes[int(site.pc)]; exception != "" {
				exceptions = []string{exception}
			} else {
				continue
			}
		} else {
			if !site.hasIndex {
				return false, fmt.Errorf("truncated invoke witness")
			}
			member, ok := GetValueFromCP(c.ConstantPool, int(site.cpIndex)).(*values.JavaClassMember)
			if !ok || member == nil {
				return false, fmt.Errorf("missing invoke member")
			}
			var known bool
			exceptions, known = exactInvocationExceptions(provider, member.Name, member.Member, member.Description)
			if !known {
				continue
			}
			if functional != nil && int(site.pc) == functional.call.OriginPC {
				if !functional.fresh() {
					return false, fmt.Errorf("stale generic functional throws proof")
				}
				exceptions = []string{functional.exception}
			}
			if member.Member == "<init>" {
				// A source throws formal never grants its erased upper bound as
				// concrete coverage, including when finite NEW inference is unknown.
				needsDelegateSourceThrows = true
			}
			if sourcePlan != nil && sourcePlan.delegate != nil && int(site.pc) == sourcePlan.pc {
				receipt, admission := c.constructorInvocationThrowsAdmission(code, method, member, int(site.pc), sourcePlan)
				switch admission {
				case constructorThrowsRefused:
					return false, fmt.Errorf("generic constructor invocation lacks original source throws binding")
				case constructorThrowsProved:
					sourcePlan.throwsReceipt = receipt
					exceptions = receipt.exceptions
				}
				needsDelegateSourceThrows = true
			} else if ordinary != nil && member.Member == "<init>" {
				receipt, admission := ordinary.admit(member, int(site.pc))
				switch admission {
				case constructorThrowsRefused:
					return false, fmt.Errorf("ordinary constructor invocation lacks original source throws binding")
				case constructorThrowsProved:
					exceptions = receipt.exceptions
				}
			}
		}
		for _, exception := range exceptions {
			if originalExceptionUnchecked(exception, provider) {
				continue
			}
			// Source throws coverage is an obligation only for a potentially
			// checked exception. A known empty or all-unchecked declaration
			// needs no caller Signature projection; native member constructors
			// may have logical Signature ports unlike their physical descriptor.
			// Unknown ancestry remains potentially checked and requires proof.
			if needsDelegateSourceThrows {
				concrete, sourceKnown := c.constructorDelegationSourceThrows(method, declared)
				if !sourceKnown {
					if c.options.RetainUnprovedSource {
						continue
					}
					return false, fmt.Errorf("constructor delegation requires original source throws metadata")
				}
				invocationAllowed = concrete
				if sourcePlan != nil && int(site.pc) == sourcePlan.pc {
					if projected, proved := c.constructorCheckedSuperSource(sourcePlan, method); proved {
						invocationAllowed = projected
					}
				}
				needsDelegateSourceThrows = false
			}
			covered := false
			for _, allowed := range invocationAllowed {
				covered = covered || originalExceptionCovered(exception, allowed, provider)
			}
			if covered {
				continue
			}
			for _, entry := range code.ExceptionTable {
				if entry == nil || site.pc < entry.StartPc || site.pc >= entry.EndPc {
					continue
				}
				if entry.CatchType == 0 {
					if c.options.RetainUnprovedSource && retainedCatchAllAbsorbing[int(entry.HandlerPc)] &&
						(int(site.opcode) != core.OP_ATHROW || checkedEscapeThrowableType(exception, provider)) {
						covered = true
						break
					}
					continue
				}
				if !absorbing[int(entry.HandlerPc)] {
					continue
				}
				catch, ok := GetValueFromCP(c.ConstantPool, int(entry.CatchType)).(*values.JavaClassValue)
				if !ok || catch == nil {
					continue
				}
				if name, ok := valuesClassName(catch); ok && originalExceptionCovered(exception, name, provider) {
					covered = true
					break
				}
			}
			if !covered {
				name, _ := c.obj.getUtf8(method.NameIndex)
				if name == "<init>" {
					if sourcePlan != nil && sourcePlan.bridgeNames[int(site.pc)] != "" {
						continue
					}
					retainedPrefixOrder := c.options.RetainUnprovedSource && sourcePlan != nil && int(site.pc) < delegatePC &&
						(sourcePlan.omitExplicitSuper || sourcePlan.emitPrefixAfterSuper || sourcePlan.carrier != "" || sourcePlan.packCarrier)
					if !retainedPrefixOrder && (delegatePC < 0 || int(site.pc) <= delegatePC) {
						if c.options.RetainUnprovedSource && delegatePC >= 0 && int(site.pc) <= delegatePC {
							continue
						}
						// Java requires this/super (including its argument effects)
						// before any try. A body bridge cannot cover that prefix.
						return false, fmt.Errorf("checked constructor delegation requires original declared throws")
					}
				}
				if _, complete := c.checkedEscapeInheritedNames(); !complete && !c.options.RetainUnprovedSource {
					return false, fmt.Errorf("checked escape helper requires complete inherited member names")
				}
				return true, nil
			}
		}
	}
	return false, nil
}

// Project the original source throws positions without asking their unrelated
// parameter/owner types to erase to the physical constructor ports. Native
// member constructors recover those ports through their own source proof. This
// projection grants only concrete throws coverage; formal upper bounds validate
// Exceptions identity and never become additional source throws declarations.
func (c *ClassObjectDumper) constructorDelegationSourceThrows(method *MemberInfo, declared []string) ([]string, bool) {
	if c == nil || c.obj == nil || c.FuncCtx == nil || method == nil || len(declared) > 128 {
		return nil, false
	}
	methodSig, methodKnown := c.constructorThrowsOriginalSignature(method.Attributes)
	classSig, classKnown := c.constructorThrowsOriginalSignature(c.obj.Attributes)
	if !methodKnown || !classKnown || len(methodSig)+len(classSig) > 16384 || !nativeProofWork(c.Work, int64(len(methodSig)+len(classSig))*4+1) || c.Work != nil && c.Work.CheckAlloc(int64(len(methodSig)+len(classSig))*16+4096) != nil {
		return nil, false
	}
	if methodSig == "" {
		return declared, true
	}
	methodFormals, _, valid := types.SignatureTypeVariableReferences(methodSig)
	if !valid || len(methodFormals) > 128 {
		return nil, false
	}
	classFormals := []string{}
	if classSig != "" {
		classFormals, _, valid = types.SignatureTypeVariableReferences(classSig)
		if !valid || len(classFormals) > 128 {
			return nil, false
		}
	}
	_, _, result, thrown := types.ParseMethodSignatureFullWithThrows(methodSig, &class_context.ClassContext{})
	if result == nil {
		return nil, false
	}
	// The actual header writer uses Exceptions when Signature omits throws.
	if len(thrown) == 0 {
		return declared, true
	}
	if len(thrown) != len(declared) {
		return nil, false
	}
	var concrete []string
	for i, exception := range thrown {
		if !nativeProofWork(c.Work, 1) {
			return nil, false
		}
		if name, formal := types.TypeVariableName(exception); formal {
			// A method declaration shadows the same class formal. Resolve only
			// that declaration's original first bound, not enclosing references
			// elsewhere in the class Signature or any rendered type name.
			scope, formals := classSig, classFormals
			if slices.Contains(methodFormals, name) {
				scope, formals = methodSig, methodFormals
			}
			if !slices.Contains(formals, name) || !nativeProofWork(c.Work, int64(len(scope))+1) {
				return nil, false
			}
			bounds, known := types.FormalTypeBounds(scope)
			if !known || len(bounds[name]) == 0 {
				return nil, false
			}
			bound := bounds[name][0]
			raw, known := types.RawClassFQN(bound)
			if !known || !constructorInvocationThrowsSimpleType(bound, false) || strings.ReplaceAll(raw, ".", "/") != declared[i] {
				return nil, false
			}
			continue
		}
		raw, known := types.RawClassFQN(exception)
		if !known || !constructorInvocationThrowsSimpleType(exception, false) || strings.ReplaceAll(raw, ".", "/") != declared[i] {
			return nil, false
		}
		concrete = append(concrete, declared[i])
	}
	return concrete, true
}

func checkedEscapeThrowableType(name string, provider callbinding.Provider) bool {
	// Use the existing finite canonical platform hierarchy for standard
	// Throwable types, then require original complete declaration ancestry
	// for user classes. A spelling ending in Exception supplies no evidence.
	if types.IsThrowableRooted(strings.ReplaceAll(name, "/", ".")) {
		return true
	}
	queue := []string{name}
	seen := map[string]bool{}
	for len(queue) > 0 && len(seen) < 128 {
		current := queue[0]
		queue = queue[1:]
		if types.IsThrowableRooted(strings.ReplaceAll(current, "/", ".")) {
			return true
		}
		if seen[current] {
			continue
		}
		seen[current] = true
		if provider == nil {
			return false
		}
		table, known := provider(current)
		if !known || table.Name != current || !table.ParentsComplete || len(queue)+len(table.Parents) > 128 {
			return false
		}
		queue = append(queue, table.Parents...)
	}
	return false
}

// Inspect the emitted source view, not the synthetic rethrow of a proved
// finally. That rethrow propagates the protected operation's exception; its
// broad stack type is not a new source-level checked throw. Original invoke
// declarations and explicit ATHROWs are still checked at their decoded PCs.
// Missing origins, erased/unknown type variables,
// contradictory copies and opaque statements cannot establish an escape.
func checkedEscapeThrownTypes(body []statements.Statement, provider callbinding.Provider) map[int]string {
	result, ambiguous := map[int]string{}, map[int]bool{}
	queue := append([]statements.Statement{}, body...)
	seen := map[statements.Statement]bool{}
	for len(queue) > 0 && len(seen) < 8192 {
		st := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		if st == nil || seen[st] {
			continue
		}
		seen[st] = true
		if thrown, ok := st.(*statements.CustomStatement); ok && thrown != nil && thrown.HasOriginPC && thrown.OriginPC >= 0 && thrown.ThrownValue != nil && thrown.ThrownValue.Type() != nil && !values.IsNullLiteral(values.UnpackSoltValue(thrown.ThrownValue)) {
			if raw, ok := types.RawClassFQN(thrown.ThrownValue.Type()); ok && raw != "" && provider != nil {
				name := strings.ReplaceAll(raw, ".", "/")
				if checkedEscapeThrowableType(name, provider) {
					pc := thrown.OriginPC
					if previous := result[pc]; previous != "" && previous != name {
						ambiguous[pc] = true
					} else {
						result[pc] = name
					}
				}
			}
		}
		switch st := st.(type) {
		case *statements.IfStatement:
			if st == nil {
				continue
			}
			queue = append(queue, st.IfBody...)
			queue = append(queue, st.ElseBody...)
		case *statements.TryCatchStatement:
			if st == nil {
				continue
			}
			if view, ok := rewriter.RecoverCatchAllFinally(st); ok {
				if view.Continuation != nil {
					queue = append(queue, view.Continuation)
				}
				queue = append(queue, view.TryBody...)
				queue = append(queue, view.Cleanup...)
				for _, handler := range view.CatchBodies {
					queue = append(queue, handler...)
				}
				break
			}
			queue = append(queue, st.TryBody...)
			for _, handler := range st.CatchBodies {
				queue = append(queue, handler...)
			}
		case *statements.WhileStatement:
			if st == nil {
				continue
			}
			queue = append(queue, st.Body...)
		case *statements.DoWhileStatement:
			if st == nil {
				continue
			}
			queue = append(queue, st.Body...)
		case *statements.ForStatement:
			if st == nil {
				continue
			}
			queue = append(queue, st.SubStatements...)
		case *statements.SynchronizedStatement:
			if st == nil {
				continue
			}
			queue = append(queue, st.Body...)
		case *statements.SwitchStatement:
			if st == nil {
				continue
			}
			for _, arm := range st.Cases {
				if arm != nil {
					queue = append(queue, arm.Body...)
				}
			}
		}
		if len(queue)+len(seen) > 8192 {
			return map[int]string{}
		}
	}
	if len(queue) > 0 {
		return map[int]string{}
	}
	for pc := range ambiguous {
		delete(result, pc)
	}
	return result
}

func valuesClassName(value *values.JavaClassValue) (string, bool) {
	if value == nil {
		return "", false
	}
	name, ok := types.RawClassFQN(value.JavaType)
	return strings.ReplaceAll(name, ".", "/"), ok
}

// Generated static methods participate in inherited hiding and erasure clashes.
// Reserve every source name from the complete parent graph. Missing tables or
// cycles cannot establish that a synthetic identifier is free.
func (c *ClassObjectDumper) checkedEscapeInheritedNames() (map[string]bool, bool) {
	reserved := map[string]bool{}
	// Annotation bridges live in a new nested class. They do not add a static
	// method to the annotation's inherited method namespace; the outer binary
	// member name is reserved separately against every original nested class.
	if slices.Contains(c.obj.AccessFlagsVerbose, "annotation") {
		return reserved, true
	}
	parents := append([]string{}, c.obj.GetInterfacesName()...)
	if superclass := c.obj.GetSupperClassName(); superclass != "" {
		parents = append(parents, superclass)
	}
	complete := true
	active, seen := map[string]bool{}, map[string]bool{}
	var visit func(string, int) bool
	visit = func(owner string, depth int) bool {
		owner = strings.ReplaceAll(owner, ".", "/")
		if owner == "java/lang/Object" {
			return true
		} // fixed language-defined member namespace
		if depth > 64 || len(seen) >= 128 || active[owner] || owner == c.obj.GetClassName() {
			complete = false
			return false
		}
		if seen[owner] {
			return true
		}
		if c.FuncCtx == nil || c.FuncCtx.InvocationMetadata == nil {
			complete = false
			return false
		}
		table, known := c.FuncCtx.InvocationMetadata(owner)
		if !known || strings.ReplaceAll(table.Name, ".", "/") != owner || !table.MembersComplete || !table.ParentsComplete {
			complete = false
			if known && strings.ReplaceAll(table.Name, ".", "/") == owner {
				for _, member := range table.Methods {
					reserved[class_context.SafeIdentifier(member.Name)] = true
				}
			}
			return false
		}
		active[owner] = true
		for _, member := range table.Methods {
			reserved[class_context.SafeIdentifier(member.Name)] = true
		}
		for _, parent := range table.Parents {
			if !visit(parent, depth+1) {
				complete = false
			}
		}
		delete(active, owner)
		seen[owner] = true
		return true
	}
	for _, parent := range parents {
		if !visit(parent, 0) {
			complete = false
		}
	}
	return reserved, complete
}

func (c *ClassObjectDumper) checkedEscapeHelperName() string {
	reserved, _ := c.checkedEscapeInheritedNames()
	// Annotation lowering names a nested helper type; reserve every original
	// source identifier as well so a preserved parameter cannot shadow it.
	for _, constant := range c.ConstantPool {
		if utf8, ok := constant.(*ConstantUtf8Info); ok && utf8 != nil {
			reserved[class_context.SafeIdentifier(utf8.Value)] = true
		}
	}
	if c.FuncCtx != nil {
		for _, name := range c.FuncCtx.Arguments {
			reserved[class_context.SafeIdentifier(name)] = true
		}
		for _, name := range c.FuncCtx.LocalNames {
			reserved[class_context.SafeIdentifier(name)] = true
		}
	}
	for _, collection := range [][]*MemberInfo{c.obj.Methods, c.obj.Fields} {
		for _, member := range collection {
			name, _ := c.obj.getUtf8(member.NameIndex)
			reserved[class_context.SafeIdentifier(name)] = true
		}
	}
	for _, constant := range c.ConstantPool {
		if class, ok := constant.(*ConstantClassInfo); ok && class != nil {
			raw, _ := c.obj.getUtf8(class.NameIndex)
			prefix := c.obj.GetClassName() + "$"
			if strings.HasPrefix(raw, prefix) {
				reserved[class_context.SafeIdentifier(strings.TrimPrefix(raw, prefix))] = true
			}
		}
	}
	for i := 0; ; i++ {
		name := fmt.Sprintf("jdec$rethrow$%d", i)
		if !reserved[name] {
			return name
		}
	}
}

func (c *ClassObjectDumper) checkedEscapeCatchName() string {
	return c.freshSourceLocalName("jdec$escape$")
}

func (c *ClassObjectDumper) freshSourceLocalName(prefix string) string {
	reserved := map[string]bool{}
	// Every original parameter/debug local name is a UTF8 constant even when
	// its attribute is opaque to this reader. Reserve the source spellings as
	// well as current scoped IR names, so future debug-name preservation cannot
	// introduce a collision with this generated catch declaration.
	for _, constant := range c.ConstantPool {
		if utf8, ok := constant.(*ConstantUtf8Info); ok && utf8 != nil {
			reserved[class_context.SafeIdentifier(utf8.Value)] = true
		}
	}
	if c.FuncCtx != nil {
		for _, name := range c.FuncCtx.LocalNames {
			reserved[class_context.SafeIdentifier(name)] = true
		}
		for _, name := range c.FuncCtx.Arguments {
			reserved[class_context.SafeIdentifier(name)] = true
		}
	}
	for name := range c.nativeLexicalCaptures() {
		reserved[name] = true
	}
	for i := 0; ; i++ {
		name := fmt.Sprintf("%s%d", prefix, i)
		if !reserved[name] {
			return name
		}
	}
}

func (c *ClassObjectDumper) wrapCheckedEscapeBody(body string) string {
	name := c.checkedEscapeHelperName()
	caught := c.checkedEscapeCatchName()
	// The method name is unique throughout the complete family. An
	// unqualified invocation therefore binds this exact generated static
	// method without putting an owner type in the value namespace. The
	// throws-only E bound infers RuntimeException on Java 8+.
	call := name
	if slices.Contains(c.obj.AccessFlagsVerbose, "annotation") {
		call = name + ".rethrow"
	}
	return "try {\n" + body + "\n} catch (java.lang.Throwable " + caught + ") {\nthrow " + call + "(" + caught + ");\n}\n"
}

func constructorDelegationPC(body []statements.Statement) int {
	for _, statement := range body {
		if _, ok := statement.(*statements.MiddleStatement); ok {
			continue
		}
		if expr, ok := statement.(*statements.ExpressionStatement); ok && expr != nil {
			if call, ok := values.UnpackSoltValue(expr.Expression).(*values.FunctionCallExpression); ok && call != nil && call.HasOriginPC && call.Kind == values.InvokeSpecial && call.FunctionName == "<init>" {
				if receiver, ok := values.UnpackSoltValue(call.Object).(*values.JavaRef); ok && receiver != nil && receiver.IsThis {
					return call.OriginPC
				}
			}
		}
		return -1
	}
	return -1
}

func (c *ClassObjectDumper) checkedEscapeHelper() *dumpedMethods {
	name := c.checkedEscapeHelperName()
	body := "throw (E) failure;"
	access := "private static"
	if c.sourceInnerClassBody {
		access = "private"
	}
	if c.isInterfaceLike() {
		access = "static"
	}
	code := fmt.Sprintf("%s <E extends java.lang.Throwable> java.lang.RuntimeException %s(java.lang.Throwable failure) throws E {%s}", access, name, body)
	if slices.Contains(c.obj.AccessFlagsVerbose, "annotation") {
		code = fmt.Sprintf("class %s {public static <E extends java.lang.Throwable> java.lang.RuntimeException rethrow(java.lang.Throwable failure) throws E {%s}}", name, body)
	}
	return &dumpedMethods{methodName: name, code: code, bodyCode: body, checkedEscapeTemporary: access == "private static" && !c.isInterfaceLike()}
}

// retainedOmittedSuperInitPC locates an omitted implicit no-argument `super()`
// invocation at the head of a straight-line DEX/JVM constructor prologue (which
// may zero-initialize high local slots or alias `aload_0` into a low register
// before `invokespecial Super.<init>:()V`). Any control flow, side effect, or
// handler entry aborts the scan and returns -1.
func (c *ClassObjectDumper) retainedOmittedSuperInitPC(code *CodeAttribute) int {
	if c == nil || c.obj == nil || code == nil || len(code.Code) == 0 {
		return -1
	}
	superName := c.obj.GetSupperClassName()
	if superName == "" {
		return -1
	}
	handlerEntries := map[uint16]bool{}
	for _, entry := range code.ExceptionTable {
		if entry != nil {
			handlerEntries[entry.HandlerPc] = true
		}
	}
	thisSlots := map[int]bool{0: true}
	prevLoadedThis := false
	foundPC := -1
	_ = core.ScanBytecode(code.Code, func(opcode int, pc uint16, isWide bool, data []byte) bool {
		if handlerEntries[pc] {
			return false
		}
		wasLoadedThis := prevLoadedThis
		prevLoadedThis = false
		readSlot := func() int {
			if isWide && len(data) >= 2 {
				return int(core.Convert2bytesToInt(data[:2]))
			}
			if len(data) >= 1 {
				return int(data[0])
			}
			return -1
		}
		switch {
		case opcode == core.OP_NOP || (opcode >= core.OP_ACONST_NULL && opcode <= core.OP_LDC2_W):
			return true
		case opcode >= core.OP_ALOAD_0 && opcode <= core.OP_ALOAD_3:
			prevLoadedThis = thisSlots[opcode-core.OP_ALOAD_0]
			return true
		case opcode == core.OP_ALOAD:
			slot := readSlot()
			if slot < 0 {
				return false
			}
			prevLoadedThis = thisSlots[slot]
			return true
		case opcode >= core.OP_ILOAD && opcode <= core.OP_DLOAD_3:
			return true
		case opcode >= core.OP_ASTORE_0 && opcode <= core.OP_ASTORE_3:
			slot := opcode - core.OP_ASTORE_0
			if wasLoadedThis {
				thisSlots[slot] = true
			} else {
				delete(thisSlots, slot)
			}
			return true
		case opcode == core.OP_ASTORE:
			slot := readSlot()
			if slot < 0 {
				return false
			}
			if wasLoadedThis {
				thisSlots[slot] = true
			} else {
				delete(thisSlots, slot)
			}
			return true
		case opcode >= core.OP_ISTORE && opcode <= core.OP_DSTORE_3:
			var slot int
			wideVal := false
			switch {
			case opcode >= core.OP_ISTORE_0 && opcode <= core.OP_ISTORE_3:
				slot = opcode - core.OP_ISTORE_0
			case opcode >= core.OP_LSTORE_0 && opcode <= core.OP_LSTORE_3:
				slot, wideVal = opcode-core.OP_LSTORE_0, true
			case opcode >= core.OP_FSTORE_0 && opcode <= core.OP_FSTORE_3:
				slot = opcode - core.OP_FSTORE_0
			case opcode >= core.OP_DSTORE_0 && opcode <= core.OP_DSTORE_3:
				slot, wideVal = opcode-core.OP_DSTORE_0, true
			default:
				slot = readSlot()
				wideVal = opcode == core.OP_LSTORE || opcode == core.OP_DSTORE
			}
			if slot < 0 {
				return false
			}
			delete(thisSlots, slot)
			if wideVal {
				delete(thisSlots, slot+1)
			}
			return true
		case opcode == core.OP_INVOKESPECIAL:
			if wasLoadedThis && len(data) >= 2 {
				cpIdx := int(core.Convert2bytesToInt(data[:2]))
				if member, ok := GetValueFromCP(c.ConstantPool, cpIdx).(*values.JavaClassMember); ok && member != nil &&
					strings.ReplaceAll(member.Name, ".", "/") == superName && member.Member == "<init>" && member.Description == "()V" {
					foundPC = int(pc)
				}
			}
			return false
		default:
			return false
		}
	})
	return foundPC
}

// catchAllNonFinallyAbsorbingHandlers identifies DEX/bytecode `CatchType == 0`
// handlers that are NOT `finally` rethrow cleanups (i.e. rendered in Java source
// as explicit `catch (Throwable exN) { ... }` blocks) and whose entire body
// completes normally or throws only permitted exceptions.
func catchAllNonFinallyAbsorbingHandlers(body []statements.Statement, permittedThrows map[int]bool) map[int]bool {
	result := map[int]bool{}
	remaining := 1024
	var absorbs func([]statements.Statement) bool
	absorbs = func(list []statements.Statement) bool {
		for _, statement := range list {
			remaining--
			if remaining < 0 || statement == nil {
				return false
			}
			switch x := statement.(type) {
			case *statements.CustomStatement:
				if x.SourceTransferOnly() {
					continue
				}
				if x == nil || x.ThrownValue == nil || !x.HasOriginPC || !permittedThrows[x.OriginPC] {
					return false
				}
			case *statements.IfStatement:
				if x == nil || !absorbs(x.IfBody) || !absorbs(x.ElseBody) {
					return false
				}
			case *statements.TryCatchStatement:
				if x == nil || !absorbs(x.TryBody) {
					return false
				}
				for _, arm := range x.CatchBodies {
					if !absorbs(arm) {
						return false
					}
				}
			case *statements.WhileStatement:
				if x == nil || x.ConditionValue == nil || !absorbs(x.Body) {
					return false
				}
			case *statements.DoWhileStatement:
				if x == nil || x.ConditionValue == nil || !absorbs(x.Body) {
					return false
				}
			case *statements.ForStatement:
				if x == nil || x.Condition == nil || !absorbs([]statements.Statement{x.InitVar, x.EndExp}) || !absorbs(x.SubStatements) {
					return false
				}
			case *statements.SwitchStatement:
				if x == nil || x.Value == nil {
					return false
				}
				for _, arm := range x.Cases {
					if arm == nil || !absorbs(arm.Body) {
						return false
					}
				}
			case *statements.SynchronizedStatement:
				if x == nil {
					return false
				}
				if _, known := x.OriginalMonitorEnterPC(); !known || !absorbs(x.Body) {
					return false
				}
			case *statements.AssignStatement, *statements.ExpressionStatement, *statements.ReturnStatement, *values.JavaExpression:
			case *statements.MiddleStatement:
				if x == nil || x.Data != nil || (x.Flag != "start" && x.Flag != "end") {
					return false
				}
			default:
				return false
			}
		}
		return true
	}
	var visit func([]statements.Statement)
	visit = func(list []statements.Statement) {
		for _, statement := range list {
			remaining--
			if remaining < 0 {
				return
			}
			switch x := statement.(type) {
			case *statements.TryCatchStatement:
				if x == nil {
					continue
				}
				if _, isFinally := rewriter.RecoverCatchAllFinally(x); !isFinally {
					for i, handler := range x.Handlers {
						if handler.CatchAll && handler.EntryPC >= 0 && i < len(x.CatchBodies) && absorbs(x.CatchBodies[i]) {
							result[handler.EntryPC] = true
						}
					}
				}
				visit(x.TryBody)
				for _, arm := range x.CatchBodies {
					visit(arm)
				}
			case *statements.IfStatement:
				if x != nil {
					visit(x.IfBody)
					visit(x.ElseBody)
				}
			case *statements.WhileStatement:
				if x != nil {
					visit(x.Body)
				}
			case *statements.DoWhileStatement:
				if x != nil {
					visit(x.Body)
				}
			case *statements.ForStatement:
				if x != nil {
					visit(x.SubStatements)
				}
			case *statements.SynchronizedStatement:
				if x != nil {
					visit(x.Body)
				}
			case *statements.SwitchStatement:
				if x != nil {
					for _, arm := range x.Cases {
						if arm != nil {
							visit(arm.Body)
						}
					}
				}
			}
		}
	}
	visit(body)
	return result
}
