package values

import (
	"fmt"
	"github.com/yaklang/javajive/internal/javaliteral"

	"strconv"
	"strings"
	"sync/atomic"

	"github.com/yaklang/javajive/classparser/decompiler/core/class_context"
	"github.com/yaklang/javajive/classparser/decompiler/core/utils"
	"github.com/yaklang/javajive/classparser/decompiler/core/values/types"
)

type JavaRef struct {
	originalLambdaResult               *originalLambdaResult
	originalDynamicOperand             *originalDynamicOperand
	originalLocalWeb                   *originalLocalWeb
	originalLocalDeclaration           bool
	originalLocalPC, originalLocalSlot int
	originalLocalSeed                  JavaValue
	originalDeclarationAliases         *originalDeclarationAliases
	sourceDeclarationAliases           *sourceDeclarationAliases
	originalParameter                  bool
	originalReceiver                   bool
	originalParameterSlot              int
	originalParameterSeed              JavaValue
	VarUid                             string
	Id                                 *utils.VariableId
	StackVar                           JavaValue
	CustomValue                        *CustomValue
	IsThis                             bool
	// IsThisAlias marks a local initialized solely from `this` (or another
	// IsThisAlias) in its reaching-def web so non-<init>, super-class
	// invokespecial calls still render `super.m(...)` instead of virtual self-calls.
	IsThisAlias                        bool
	originalStackMaterialization       bool
	originalStackPC, originalStackKind int
	originalStackValue                 JavaValue
	// stackMergePhi marks a synthetic local that materializes a stack-carried
	// value at an acyclic control-flow join (a switch expression's selected
	// arm). The declaration must dominate every incoming edge; RewriteVar
	// hoists it to the method root before naming so the same identity cannot
	// acquire sibling-scope names.
	stackMergePhi bool
	// IsParam marks a ref that was seeded from a method parameter (declared at method scope, live
	// for the whole body). A parameter reassigned with an assignable reference value (`seq = str`
	// where seq is a CharSequence param and str a String) must stay the SAME variable; splitting it
	// into a fresh block-scoped local makes a later read of the slot reference an out-of-scope name.
	IsParam bool
	Val     JavaValue
	typ     types.JavaType
	// WebDeclType is the declaration type solved from all definitions in an
	// immutable local def-use web. Keep it separate from mutable expression types.
	WebDeclType types.JavaType
	// SolvedWebIdentity is immutable evidence from the complete def-use web.
	// Source naming may change Id, but must not split this proved identity.
	SolvedWebIdentity *utils.VariableId
	// nullTypeAdopted records that a null-initialized slot (`T x = null`, Val is the null literal so
	// IsNullInitialized stays true forever) has ALREADY adopted a concrete reference type via the
	// AssignVarGuarded null-adopt shortcut. Because ResetVarType only repoints typ and never clears
	// Val, the same ref would otherwise keep adopting every subsequent incompatible store, collapsing
	// disjoint-live variables that merely reuse the JVM slot (try-with-resources synthetic
	// `Throwable primaryExc = null` reused as a later `Map.Entry e` loop variable). Once committed,
	// a further incompatible store is a genuine slot reuse and must mint a fresh variable. See
	// AssignVarGuarded;.
	nullTypeAdopted bool
}

// MarkOriginalParameter binds a descriptor-seeded JVM local to its immutable
// slot and initial value. Source renaming cannot exchange equal-typed parameters.
func (j *JavaRef) MarkOriginalParameter(slot int) {
	if j != nil && !j.originalParameter && slot >= 0 {
		j.originalParameter = true
		j.originalParameterSlot = slot
		j.originalParameterSeed = j.Val
	}
}
func (j *JavaRef) OriginalParameterSlot() (int, bool) {
	if j == nil || !j.originalParameter || j.originalReceiver || !j.IsParam || j.IsThis || j.CustomValue != nil || j.StackVar != nil || !sameOriginalValueIdentity(j.originalParameterSeed, j.Val) {
		return 0, false
	}
	return j.originalParameterSlot, true
}

// OriginalReceiverSlot is the descriptor-seeded implicit instance parameter.
// A later IsThis flag or equal source name alone cannot create this witness.
func (j *JavaRef) MarkOriginalReceiver() {
	if j != nil && j.originalParameter && j.originalParameterSlot == 0 && j.IsParam && j.IsThis && sameOriginalValueIdentity(j.originalParameterSeed, j.Val) {
		j.originalReceiver = true
	}
}
func (j *JavaRef) OriginalReceiverSlot() (int, bool) {
	if j == nil || !j.originalReceiver || !j.originalParameter || j.originalParameterSlot != 0 || !j.IsParam || !j.IsThis || j.CustomValue != nil || j.StackVar != nil || !sameOriginalValueIdentity(j.originalParameterSeed, j.Val) {
		return 0, false
	}
	return 0, true
}

// MarkOriginalLocalDeclaration records the actual local STORE emitted by
// bytecode decoding. It identifies a value definition, not a source spelling
// or a reaching-definition join. Only a stable original seed can retain it.
func (j *JavaRef) MarkOriginalLocalDeclaration(pc, slot int, seed JavaValue) {
	if j == nil || j.originalLocalDeclaration || j.IsParam || j.IsThis || pc < 0 || pc > 65535 || slot < 0 || slot > 65535 || isNilJavaValue(seed) || !sameOriginalValueIdentity(seed, j.Val) {
		return
	}
	j.originalLocalDeclaration = true
	j.originalLocalPC, j.originalLocalSlot, j.originalLocalSeed = pc, slot, seed
	j.originalDeclarationAliases = &originalDeclarationAliases{members: map[*JavaRef]string{j: j.VarUid}}
}

func (j *JavaRef) OriginalLocalDeclaration(seed JavaValue) (pc, slot int, known bool) {
	if j == nil || !j.originalLocalDeclaration || j.IsParam || j.IsThis || j.CustomValue != nil || j.StackVar != nil || !sameOriginalValueIdentity(seed, j.originalLocalSeed) || !sameOriginalValueIdentity(j.Val, j.originalLocalSeed) {
		return 0, 0, false
	}
	return j.originalLocalPC, j.originalLocalSlot, true
}

// ReplaceVar implements JavaValue.
func (j *JavaRef) ReplaceVar(oldId *utils.VariableId, newId *utils.VariableId) {
	if j == nil {
		return
	}
	if j.Id == oldId {
		j.Id = newId
	}
	if j.StackVar != nil {
		j.StackVar.ReplaceVar(oldId, newId)
	}
}

func (j *JavaRef) Type() types.JavaType {
	if j == nil || j.typ == nil {
		// Fallback for a nil ref or a ref created without a proper type (e.g.
		// from the getVarScope fallback in complex CFG paths). Return Object to
		// avoid nil pointer dereference downstream.
		return types.NewJavaClass("java.lang.Object")
	}
	if j.IsParam {
		if _, primitive := j.typ.RawType().(*types.JavaPrimer); primitive {
			return j.typ.Copy()
		}
	}
	return j.typ
}

// ResetVarType repoints the variable's declared type. Used when a slot first seen as a
// null initializer (Object-typed) is later assigned a concrete reference type: the slot is
// kept as one variable and adopts the concrete type instead of being split.
func (j *JavaRef) ResetVarType(t types.JavaType) {
	j.typ = t
	if j.WebDeclType != nil && t != nil {
		j.WebDeclType = t.Copy()
	}
}

// IsNullInitialized reports whether this variable's stored value is the `null` literal, i.e.
// it was declared as `T x = null` with no committed concrete type yet.
func (j *JavaRef) IsNullInitialized() bool {
	if j == nil {
		return false
	}
	return IsNullLiteral(j.Val)
}

// MarkNullTypeAdopted records that this null-initialized ref has committed to a concrete reference
// type through the AssignVarGuarded null-adopt shortcut. See the nullTypeAdopted field.
func (j *JavaRef) MarkNullTypeAdopted() {
	if j != nil {
		j.nullTypeAdopted = true
	}
}

// NullTypeAdopted reports whether this null-initialized ref already adopted a concrete reference type.
func (j *JavaRef) NullTypeAdopted() bool {
	return j != nil && j.nullTypeAdopted
}

func IsNullLiteral(v JavaValue) bool {
	if v == JavaNull {
		return true
	}
	lit, ok := v.(*JavaLiteral)
	if !ok || lit == nil {
		return false
	}
	if lit.isNullLiteralValue() {
		return true
	}
	if lit.isStringLiteral() {
		return false
	}
	// Null literals carry the sentinel string "null" with a non-String type.
	// A java.lang.String literal whose text is "null" has isStringLiteral()==true
	// and must never be confused with the JVM null reference.
	s, ok := lit.Data.(string)
	return ok && s == "null"
}

func (j *JavaRef) String(funcCtx *class_context.ClassContext) string {
	if j == nil {
		return IncompleteSourceValue(funcCtx)
	}
	if j.IsThis {
		return "this"
	}
	if j.CustomValue != nil {
		return j.CustomValue.String(funcCtx)
	}
	if j.StackVar != nil {
		return j.StackVar.String(funcCtx)
	}
	if funcCtx != nil {
		if name := funcCtx.LocalNames[j.Id]; name != "" {
			return name
		}
	}
	return j.Id.String()
}

// javaRefUidCounter backs VarUid generation. VarUid only needs to be unique per
// JavaRef instance (it is used as a map key and for instance equality), so a process
// wide monotonic counter is sufficient. This replaces a per-variable uuid.NewString()
// call: under the parallel jdsc workload its crypto/rand getentropy() syscalls
// serialize on a kernel lock and burn a large fraction of CPU (profiled as the top
// cost), which the counter eliminates entirely.
var javaRefUidCounter atomic.Int64

func NewJavaRef(id *utils.VariableId, val JavaValue, typ types.JavaType) *JavaRef {
	return &JavaRef{
		VarUid: "ref-" + strconv.FormatInt(javaRefUidCounter.Add(1), 10),
		Id:     id,
		Val:    val,
		typ:    typ,
	}
}

type JavaArray struct {
	Class    *types.JavaClass
	Length   JavaValue
	JavaType types.JavaType
}

// ReplaceVar implements JavaValue.
func (j *JavaArray) ReplaceVar(oldId *utils.VariableId, newId *utils.VariableId) {
	j.Length.ReplaceVar(oldId, newId)
}

func (j *JavaArray) replaceVarBudget(oldId *utils.VariableId, newId *utils.VariableId, visits *int) {
	replaceVarChild(j.Length, oldId, newId, visits)
}

func (j *JavaArray) Type() types.JavaType {
	return j.JavaType
}

func (j *JavaArray) String(funcCtx *class_context.ClassContext) string {
	return fmt.Sprintf("%s[%d]", j.Class.String(funcCtx), j.Length)
}

func NewJavaArray(class *types.JavaClass, length JavaValue) *JavaArray {
	return &JavaArray{
		Class:    class,
		Length:   length,
		JavaType: types.NewJavaArrayType(class),
	}
}

type JavaLiteral struct {
	originalNull *originalNull
	JavaType     types.JavaType
	Data         any
	Units        []uint16 // lossless; when non-nil, String() uses Units for String/char
	isString     bool
	isNull       bool
}

func isCharLiteralType(t types.JavaType) bool {
	if t == nil {
		return false
	}
	p, ok := t.RawType().(*types.JavaPrimer)
	return ok && p != nil && p.Name == types.JavaChar
}

func isStringLiteralType(t types.JavaType) bool {
	if t == nil {
		return false
	}
	switch r := t.RawType().(type) {
	case *types.JavaPrimer:
		return r != nil && r.Name == types.JavaString
	case *types.JavaClass:
		return r != nil && (r.Name == "java.lang.String" || r.Name == "String")
	}
	return false
}

func (j *JavaLiteral) isNullLiteralValue() bool {
	if j == nil || !j.isNull {
		return false
	}
	s, ok := j.Data.(string)
	return ok && s == "null"
}

func (j *JavaLiteral) isStringLiteral() bool {
	if j == nil || j.isNullLiteralValue() {
		return false
	}
	if j.isString {
		return true
	}
	if j.Units != nil && !isCharLiteralType(j.JavaType) {
		return true
	}
	return isStringLiteralType(j.JavaType)
}

// ReplaceVar implements JavaValue.
func (j *JavaLiteral) ReplaceVar(oldId *utils.VariableId, newId *utils.VariableId) {
}

func (j *JavaLiteral) Type() types.JavaType {
	// A noncanonical JVM int word does not become a Java boolean merely
	// because an inference consumer requested Z. Retain its numeric category:
	// branches test nonzero, while Z return/store consumers keep only bit zero.
	if j.JavaType != nil {
		if p, ok := j.JavaType.RawType().(*types.JavaPrimer); ok && p.Name == types.JavaBoolean {
			if word, ok := j.Data.(int); ok && word != 0 && word != 1 {
				return types.NewJavaPrimer(types.JavaInteger)
			}
		}
	}
	return j.JavaType
}

func literalPayloadBytes(i any) int {
	switch v := i.(type) {
	case string:
		return len(v)
	case []byte:
		return len(v)
	default:
		return len(fmt.Sprint(i))
	}
}

func (j *JavaLiteral) String(funcCtx *class_context.ClassContext) string {
	guard := renderGuarded(funcCtx)
	if guard {
		if err := beginValueRender(funcCtx); err != nil {
			return ""
		}
		defer endValueRender(funcCtx)
		n := literalExactOutputBytes(j, funcCtx)
		if j.isStringLiteral() {
			if err := funcCtx.CheckAlloc(int64(JavaUnitsStringLiteralCap(literalUnitCount(j.Data, j.Units)))); err != nil {
				return ""
			}
		}
		if err := funcCtx.PreflightOutput(n); err != nil {
			return ""
		}
	}
	if j.isNullLiteralValue() {
		return "null"
	}
	typeStr := j.Type().String(funcCtx)
	switch typeStr {
	case types.NewJavaPrimer(types.JavaBoolean).String(funcCtx):
		if v, ok := j.Data.(int); ok {
			if v == 0 {
				return "false"
			}
			return "true"
		}
	case types.NewJavaPrimer(types.JavaLong).String(funcCtx):
		s := fmt.Sprint(j.Data)
		if s != "" && !strings.HasSuffix(s, "L") && !strings.HasSuffix(s, "l") {
			s += "L"
		}
		return s
	case types.NewJavaPrimer(types.JavaFloat).String(funcCtx):
		return javaFloatLiteralExpr(j.Data, funcCtx)
	case types.NewJavaPrimer(types.JavaDouble).String(funcCtx):
		return javaDoubleLiteralExpr(j.Data, funcCtx)
	case types.NewJavaPrimer(types.JavaChar).String(funcCtx):
		if u, ok := javaLiteralCharUnit(j); ok {
			return JavaUnitToCharLiteral(u)
		}
	}
	if j.isStringLiteral() {
		if j.Units != nil {
			return JavaUnitsToStringLiteral(j.Units)
		}
		return JavaStringToLiteral(j.Data)
	}
	return fmt.Sprint(j.Data)
}

// literalToFloat64 normalizes the numeric payload of a float/double literal.
func literalToFloat64(data any) (float64, bool) {
	switch v := data.(type) {
	case float32:
		return float64(v), true
	case float64:
		return v, true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case int32:
		return float64(v), true
	}
	return 0, false
}

// Runtime operands can need a bit reinterpretation to preserve a NaN payload;
// ConstantValue declarations and annotations use a separate constant renderer.
func javaFloatLiteralExpr(data any, funcCtx *class_context.ClassContext) string {
	if value, ok := data.(float32); ok {
		// A float32 -> float64 -> float32 conversion can quiet a signaling
		// word before the source renderer has recorded the original bits.
		return javaliteral.RuntimeFloat32Call(value, literalStaticCallPrefix(funcCtx))
	}
	f, ok := literalToFloat64(data)
	if !ok {
		return fmt.Sprint(data)
	}
	return javaliteral.RuntimeFloat32Call(float32(f), literalStaticCallPrefix(funcCtx))
}

func javaDoubleLiteralExpr(data any, funcCtx *class_context.ClassContext) string {
	f, ok := literalToFloat64(data)
	if !ok {
		return fmt.Sprint(data)
	}
	return javaliteral.RuntimeFloat64Call(f, literalStaticCallPrefix(funcCtx))
}

func literalStaticCallPrefix(ctx *class_context.ClassContext) func(string, string, string) string {
	if ctx == nil {
		return nil
	}
	return ctx.StaticClassCallPrefix
}

func NewJavaLiteral(data any, typ types.JavaType) *JavaLiteral {
	isStr := isStringLiteralType(typ)
	isNull := false
	if !isStr {
		if s, ok := data.(string); ok && s == "null" {
			isNull = true
		}
	}
	return &JavaLiteral{
		JavaType: typ,
		Data:     data,
		isString: isStr,
		isNull:   isNull,
	}
}

type JavaClassValue struct {
	types.JavaType
	// An evaluated ldc class literal resolves at this original instruction.
	// Symbolic class names used only as invocation/type metadata have no PC.
	OriginPC    int
	HasOriginPC bool
}

// ReplaceVar implements JavaValue.
func (j *JavaClassValue) ReplaceVar(oldId *utils.VariableId, newId *utils.VariableId) {
}

// String implements JavaValue.
// Subtle: this method shadows the method (JavaType).String of JavaClassValue.JavaType.
func (j *JavaClassValue) String(funcCtx *class_context.ClassContext) string {
	// A JavaClassValue is a Class-object literal (ldc of a class constant), so in expression
	// position it must render as `Type.class` — both for the array form (boolean[].class) and the
	// ordinary form (String.class). Rendering the bare type ("String") produced broken output when
	// the literal was used as a value (e.g. `return Integer.class`) or as the receiver of an
	// instance method on the Class object (e.g. `String.class.getName()` came out as
	// `String.getName()`). Static method invocations (Integer.parseInt(...)) use the bare type name
	// and are handled in FunctionCallExpression.String via Type(), so they never reach this method.
	if j.JavaType != nil && j.JavaType.IsArray() {
		return j.JavaType.String(funcCtx) + ".class"
	}
	return j.JavaType.String(funcCtx) + ".class"
}

func (j *JavaClassValue) Type() types.JavaType {
	// The referenced type is the intrinsic payload of an ldc class literal or
	// a symbolic invocation owner. A receiving local has type java.lang.Class;
	// assignment inference cannot change Foo.class into Class.class. Return an
	// independent view just as NEW and invocation descriptors do.
	if j == nil || j.JavaType == nil {
		return nil
	}
	return j.JavaType.Copy()
}
func NewJavaClassValue(typ types.JavaType) *JavaClassValue {
	return &JavaClassValue{
		JavaType: typ,
	}
}

// MethodOwnerKind records the original CP method-reference category. A
// Methodref requires a class owner; an InterfaceMethodref requires an interface.
// Synthetic members with no original category remain unknown.
type MethodOwnerKind uint8

const (
	MethodOwnerUnknown MethodOwnerKind = iota
	MethodOwnerClass
	MethodOwnerInterface
)

type JavaClassMember struct {
	MethodOwnerKind   MethodOwnerKind
	originalFieldRead *originalFieldRead
	OriginPC          int
	HasOriginPC       bool
	Name              string
	Member            string
	Description       string
	JavaType          types.JavaType
	// RefKind is the CONSTANT_MethodHandle reference_kind (JVMS 5.4.3.5) when this
	// member was resolved through a method handle (bootstrap, condy, indy impl).
	// Zero means the kind was not recovered and must not whitelist-match T17 builtins.
	RefKind uint8
	// QualifiedRead forces explicit owner qualification (Owner.FIELD) when a
	// <clinit> reads an own static field before definite assignment (JLS 8.3.3/16.8).
	QualifiedRead bool
}

// ReplaceVar implements JavaValue.
func (j *JavaClassMember) ReplaceVar(oldId *utils.VariableId, newId *utils.VariableId) {
}

func (j *JavaClassMember) Type() types.JavaType {
	if j != nil && j.JavaType != nil {
		if _, primitive := j.JavaType.RawType().(*types.JavaPrimer); primitive {
			return j.JavaType.Copy()
		}
	}
	return j.JavaType
}

func (j *JavaClassMember) String(funcCtx *class_context.ClassContext) string {
	if j.QualifiedRead {
		return funcCtx.StaticFieldSelectionQualified(j.Name, j.Member)
	}
	return funcCtx.StaticFieldSelection(j.Name, j.Member)
}
func NewJavaClassMember(typeName, member string, desc string, typ types.JavaType) *JavaClassMember {
	return &JavaClassMember{
		Name:        typeName,
		Member:      member,
		Description: desc,
		JavaType:    typ,
	}
}

type RefMember struct {
	originalFieldRead  *originalFieldRead
	originalFieldWrite *originalFieldRead
	OriginPC           int
	HasOriginPC        bool
	Member             string
	Object             JavaValue
	JavaType           types.JavaType
}

// ReplaceVar implements JavaValue.
func (j *RefMember) ReplaceVar(oldId *utils.VariableId, newId *utils.VariableId) {
	j.Object.ReplaceVar(oldId, newId)
}

func (j *RefMember) replaceVarBudget(oldId *utils.VariableId, newId *utils.VariableId, visits *int) {
	replaceVarChild(j.Object, oldId, newId, visits)
}

func (j *RefMember) Type() types.JavaType {
	if j != nil && j.JavaType != nil {
		if _, primitive := j.JavaType.RawType().(*types.JavaPrimer); primitive {
			return j.JavaType.Copy()
		}
	}
	return j.JavaType
}

func NewRefMember(object JavaValue, member string, typ types.JavaType) *RefMember {
	//if object.Type().RawType().(*types.JavaClass){
	//	if object.Type().String(&class_context.ClassContext{}) == "java.lang.Object" {
	//		rawObject := object
	//		newType := types.NewJavaArrayType(object.Type())
	//		object = NewCustomValue(func(funcCtx *class_context.ClassContext) string {
	//			return fmt.Sprintf("(%s)(%s)", newType.String(funcCtx), rawObject.String(funcCtx))
	//		}, func() types.JavaType {
	//			return newType
	//		})
	//	}
	//}
	return &RefMember{
		Member:   member,
		Object:   object,
		JavaType: typ,
	}
}

type JavaArrayMember struct {
	Object            JavaValue
	Index             JavaValue
	ExpectedArrayType types.JavaType
	// A folded array access may throw. Region proofs use its decoded load/store
	// PC rather than the PC of a surrounding expression or assignment.
	OriginPC    int
	HasOriginPC bool
}

// ReplaceVar implements JavaValue.
func (j *JavaArrayMember) ReplaceVar(oldId *utils.VariableId, newId *utils.VariableId) {
	j.Object.ReplaceVar(oldId, newId)
	j.Index.ReplaceVar(oldId, newId)
}

func (j *JavaArrayMember) replaceVarBudget(oldId *utils.VariableId, newId *utils.VariableId, visits *int) {
	replaceVarChild(j.Object, oldId, newId, visits)
	replaceVarChild(j.Index, oldId, newId, visits)
}

func (j *JavaArrayMember) Type() types.JavaType {
	ot := j.Object.Type()
	if ot == nil || !ot.IsArray() {
		if j.ExpectedArrayType != nil && j.ExpectedArrayType.IsArray() {
			ot = j.ExpectedArrayType
		}
	}
	if ot == nil {
		return nil
	}
	element := ot.ElementType()
	if element == nil {
		return nil
	}
	// A load's inferred value type is a use-site view. Returning the array's
	// component wrapper lets later local folding mutate the array declaration
	// and even a CHECKCAST descriptor shared with that array (int[] -> Object[]).
	return element.Copy()
}
func (j *JavaArrayMember) String(funcCtx *class_context.ClassContext) string {
	obj := AssignmentOperand(j.Object, funcCtx)
	if (j.Object == nil || j.Object.Type() == nil || !j.Object.Type().IsArray()) &&
		j.ExpectedArrayType != nil && j.ExpectedArrayType.IsArray() {
		alreadyArrayCast := false
		if cast, ok := UnpackSoltValue(j.Object).(*CastExpression); ok && cast != nil &&
			cast.TargetType != nil && cast.TargetType.IsArray() {
			alreadyArrayCast = true
		}
		if !alreadyArrayCast {
			return fmt.Sprintf("((%s)(%s))[%v]", j.ExpectedArrayType.String(funcCtx), obj, j.Index.String(funcCtx))
		}
	}
	// Parenthesize a conditional array receiver because indexing binds more tightly than the
	// conditional operator.

	switch UnpackSoltValue(j.Object).(type) {
	case *TernaryExpression, *JavaExpression:
		return fmt.Sprintf("(%s)[%v]", obj, j.Index.String(funcCtx))
	}

	return fmt.Sprintf("%s[%v]", obj, j.Index.String(funcCtx))
}

// NewTypedJavaArrayMember builds an array access that remembers its opcode-witnessed
// array type even if the base local is later widened to java.lang.Object.
func NewTypedJavaArrayMember(object JavaValue, index JavaValue, expectedArrayType types.JavaType) *JavaArrayMember {
	if expectedArrayType != nil && expectedArrayType.IsArray() {
		return &JavaArrayMember{
			Object:            object,
			Index:             index,
			ExpectedArrayType: expectedArrayType,
		}
	}
	return NewJavaArrayMember(object, index)
}

func NewJavaArrayMember(object JavaValue, index JavaValue) *JavaArrayMember {
	// object.Type() can be nil under incomplete stack simulation; guard before the IsArray/String
	// inspection so a typeless array base degrades to a plain member access instead of panicking
	// the whole method into a stub.
	if ot := object.Type(); ot != nil && !ot.IsArray() {
		if ot.String(&class_context.ClassContext{}) == "java.lang.Object" {
			rawObject := object
			newType := types.NewJavaArrayType(ot)
			object = NewCustomValue(func(funcCtx *class_context.ClassContext) string {
				return fmt.Sprintf("(%s)(%s)", newType.String(funcCtx), rawObject.String(funcCtx))
			}, func() types.JavaType {
				return newType
			})
		}
	}
	return &JavaArrayMember{
		Object: object,
		Index:  index,
	}
}

func (j *RefMember) String(funcCtx *class_context.ClassContext) string {
	if j != nil && funcCtx != nil && funcCtx.SourceLexicalCapturedField != nil {
		pc := -1
		if j.HasOriginPC {
			pc = j.OriginPC
		}
		if source, known := funcCtx.SourceLexicalCapturedField(j, pc, j.Member); known {
			return source
		}
	}
	if funcCtx != nil && (funcCtx.SourceCapturedFieldAt != nil || funcCtx.SourceCapturedField != nil) {
		pc := -1
		if j.HasOriginPC {
			pc = j.OriginPC
		}
		ref, direct := UnpackSoltValue(j.Object).(*JavaRef)
		var text string
		var known bool
		if funcCtx.SourceCapturedFieldAt != nil {
			text, known = funcCtx.SourceCapturedFieldAt(funcCtx, pc, j.Member, direct && ref != nil && ref.IsThis)
		} else {
			text, known = funcCtx.SourceCapturedField(pc, j.Member, direct && ref != nil && ref.IsThis)
		}
		if known {
			return text
		}
	}

	//if j.Id == 0 {
	//	return j.Member
	//}
	memberAccess := class_context.SafeIdentifier(j.Member)
	if j.isCanonicalRecordAccessor(funcCtx) {
		memberAccess += "()"
	}
	if receiver := j.sourceFieldReceiver(funcCtx); receiver != nil {
		return fmt.Sprintf("%s.%s", receiver.String(funcCtx), memberAccess)
	}
	if castCls := j.objectReceiverFieldCast(funcCtx); castCls != "" {
		return fmt.Sprintf("((%s)(%s)).%s", castCls, AssignmentOperand(j.Object, funcCtx), memberAccess)
	}
	obj := AssignmentOperand(j.Object, funcCtx)
	// Parenthesize a conditional field receiver because member selection binds more tightly than
	// the conditional operator.

	switch UnpackSoltValue(j.Object).(type) {
	case *TernaryExpression, *JavaExpression:
		return fmt.Sprintf("(%s).%s", obj, memberAccess)
	}

	return fmt.Sprintf("%s.%s", obj, memberAccess)
}

type javaNull struct {
}

// ReplaceVar implements JavaValue.
func (j javaNull) ReplaceVar(oldId *utils.VariableId, newId *utils.VariableId) {
}

func (j javaNull) Type() types.JavaType {
	return types.NewJavaPrimer(types.JavaVoid)
}

func (j javaNull) String(funcCtx *class_context.ClassContext) string {
	return "null"
}

func (j javaNull) IsJavaType() {
}

var JavaNull = javaNull{}

type TernaryExpression struct {
	Condition       JavaValue
	ConditionFromOp int
	TrueValue       JavaValue
	FalseValue      JavaValue
	cachedType      types.JavaType
	computingType   bool
	replacing       bool
}

// ReplaceVar implements JavaValue.
func (j *TernaryExpression) ReplaceVar(oldId *utils.VariableId, newId *utils.VariableId) {
	visits := 0
	j.replaceVarBudget(oldId, newId, &visits)
}

func (j *TernaryExpression) replaceVarBudget(oldId *utils.VariableId, newId *utils.VariableId, visits *int) {
	if j == nil || j.replacing || *visits >= maxReplaceVisits {
		return
	}
	*visits++
	j.replacing = true
	defer func() { j.replacing = false }()
	replaceVarChild(j.Condition, oldId, newId, visits)
	replaceVarChild(j.TrueValue, oldId, newId, visits)
	replaceVarChild(j.FalseValue, oldId, newId, visits)
}

func (j *TernaryExpression) Type() (typ types.JavaType) {
	if j == nil || j.TrueValue == nil || j.FalseValue == nil {
		return nil
	}
	if j.computingType {
		return nil
	}
	// Only numeric conditional domains need the fresh promotion query below.
	// Preserve cached Boolean/reference inference, including its constant-time
	// behavior on large shared predicate graphs.
	if j.cachedType != nil {
		p, primitive := j.cachedType.RawType().(*types.JavaPrimer)
		if !primitive || p == nil || conditionalPrimitiveKind(p.Name) == "" {
			return j.cachedType
		}
	}
	j.computingType = true
	defer func() {
		j.computingType = false
		if recover() != nil {
			typ = nil
		}
		if typ != nil {
			j.cachedType = typ
		}
	}()
	// Numeric conditional typing is symmetric and depends on both resolved arms.
	// A cached first-arm type from phi assembly is not a numeric type proof.
	if numeric, ok := NumericConditionalType(j.TrueValue, j.FalseValue); ok {
		return numeric
	}
	if j.cachedType != nil {
		return j.cachedType
	}
	typ = types.MergeTypes(TernaryArmRValueType(j.TrueValue), TernaryArmRValueType(j.FalseValue))
	return typ
}

// TernaryArmRValueType reports a class literal's Class value type when computing a
// conditional's source type. A standalone class literal also retains its referenced class for
// rendering.
func TernaryArmRValueType(v JavaValue) types.JavaType {
	if v == nil {
		return nil
	}

	if _, ok := UnpackSoltValue(v).(*JavaClassValue); ok {
		return types.NewJavaClass("java.lang.Class")
	}

	return v.Type()
}

// SetCachedType overrides the ternary's memoized type. Used by the declaration-LUB pass
// (code_analyser.ternaryDeclLUB) to install the freshly-recomputed arm LUB when the originally
// memoized type was the stale narrow type minted during ternary-chain assembly (before an arm resolved
// to its final type). A no-op for nil receiver/type so callers need no guard.
func (j *TernaryExpression) SetCachedType(t types.JavaType) {
	if j == nil || t == nil {
		return
	}
	j.cachedType = t
}

// boolLiteralValue reports a boolean literal's value (unwrapping SlotValue). Java bytecode also uses
// integer 0/1 constants for boolean leaves; boolReduce only consumes those in a proven boolean arm
// pair, so ordinary value ternaries like `c ? 1 : 0` are left alone.
func boolLiteralValue(v JavaValue) (val bool, ok bool) {
	u := UnpackSoltValue(v)
	lit, isLit := u.(*JavaLiteral)
	if !isLit || lit.JavaType == nil {
		return false, false
	}
	p, isP := lit.JavaType.RawType().(*types.JavaPrimer)
	if !isP {
		return false, false
	}
	if d, isInt := lit.Data.(int); isInt {
		if d != 0 && d != 1 {
			return false, false
		}
		if p.Name != types.JavaBoolean && p.Name != types.JavaInteger {
			return false, false
		}
		return d != 0, true
	}
	return false, false
}

// boolReduce rewrites a boolean-valued ternary tree into an idiomatic &&/||/! connective, recursively.
// javac compiles short-circuit predicates into nested `cond ? T : F` diamonds whose leaves are the
// boolean literals true/false (often shared across arms). Reconstructing the raw tree and then
// reducing it bottom-up - flipping a comparison operator in place instead of stacking textual ! -
// recovers the original flat `a && b || c` form. Arms that are not boolean-typed (a genuine value
// ternary) are returned untouched so only boolean logic is collapsed.
//
// Arms are classified structurally (boolLiteralValue / pointer identity), never by rendering them to
// strings, so the pass is linear in the tree size rather than quadratic.
func boolReduce(v JavaValue, funcCtx *class_context.ClassContext) JavaValue {
	return boolReduceMemo(v, funcCtx, map[*TernaryExpression]JavaValue{})
}

func boolReduceMemo(v JavaValue, funcCtx *class_context.ClassContext, memo map[*TernaryExpression]JavaValue) JavaValue {
	t, ok := v.(*TernaryExpression)
	if !ok || t.Condition == nil || t.TrueValue == nil || t.FalseValue == nil {
		return v
	}
	if reduced, ok := memo[t]; ok {
		return reduced
	}
	memo[t] = v
	tv := boolReduceMemo(t.TrueValue, funcCtx, memo)
	fv := boolReduceMemo(t.FalseValue, funcCtx, memo)
	trueTyped := isBooleanTyped(tv)
	falseTyped := isBooleanTyped(fv)
	tval, tLit := boolLiteralValue(tv)
	fval, fLit := boolLiteralValue(fv)
	if !(trueTyped || falseTyped) || !(trueTyped || tLit) || !(falseTyped || fLit) {
		return v // a value ternary, not a boolean connective
	}
	boolType := types.NewJavaPrimer(types.JavaBoolean)
	notCond := func(c JavaValue) JavaValue {
		return SimplifyConditionValue(NewUnaryExpression(c, Not, boolType))
	}
	and := func(a, b JavaValue) JavaValue { return NewBinaryExpression(a, b, LOGICAL_AND, boolType) }
	or := func(a, b JavaValue) JavaValue { return NewBinaryExpression(a, b, LOGICAL_OR, boolType) }
	c := branchConditionView(t.Condition)
	var reduced JavaValue
	defer func() {
		if reduced != nil {
			memo[t] = reduced
		}
	}()
	switch {
	case tLit && fLit && tval && !fval: // c ? true : false  =>  c
		reduced = c
		return reduced
	case tLit && fLit && !tval && fval: // c ? false : true  =>  !c
		reduced = notCond(c)
		return reduced
	case tLit && tval: // c ? true : B  =>  c || B
		reduced = or(c, fv)
		return reduced
	case fLit && !fval: // c ? B : false  =>  c && B
		reduced = and(c, tv)
		return reduced
	case tLit && !tval: // c ? false : B  =>  !c && B
		reduced = and(notCond(c), fv)
		return reduced
	case fLit && fval: // c ? B : true  =>  !c || B
		reduced = or(notCond(c), tv)
		return reduced
	}
	// Factor only the exact same value node. Trailing shared leaves preserve
	// condition/arm evaluation order. Leading-leaf rules reorder c and S, so
	// require both to be pure; rendered equality supplies no such proof.
	eq := func(a, b JavaValue) bool { return a != nil && b != nil && UnpackSoltValue(a) == UnpackSoltValue(b) }
	if eq(tv, fv) { // c is still evaluated once before the shared arm.
		reduced = and(or(c, NewJavaLiteral(1, boolType)), tv)
		return reduced
	}
	if orE, isOr := tv.(*JavaExpression); isOr && orE.Op == LOGICAL_OR && len(orE.Values) == 2 {
		if eq(orE.Values[0], fv) && IsPure(c) && IsPure(fv) { // c ? (S || A) : S  =>  S || (c && A)
			reduced = or(fv, and(c, orE.Values[1]))
			return reduced
		}
		if eq(orE.Values[1], fv) { // c ? (A || S) : S  =>  (c && A) || S
			reduced = or(and(c, orE.Values[0]), fv)
			return reduced
		}
	}
	if andE, isAnd := fv.(*JavaExpression); isAnd && andE.Op == LOGICAL_AND && len(andE.Values) == 2 {
		if eq(andE.Values[0], tv) && IsPure(c) && IsPure(tv) { // c ? T : (T && A)  =>  T && (c || A)
			reduced = and(tv, or(c, andE.Values[1]))
			return reduced
		}
		if eq(andE.Values[1], tv) { // c ? T : (A && T)  =>  (c || A) && T
			reduced = and(or(c, andE.Values[0]), tv)
			return reduced
		}
	}
	if andE, ok := tv.(*JavaExpression); ok && andE.Op == LOGICAL_AND && len(andE.Values) == 2 && eq(andE.Values[1], fv) {
		reduced = and(or(notCond(c), andE.Values[0]), fv)
		return reduced
	}
	if orE, ok := fv.(*JavaExpression); ok && orE.Op == LOGICAL_OR && len(orE.Values) == 2 && eq(orE.Values[1], tv) {
		reduced = or(and(notCond(c), orE.Values[0]), tv)
		return reduced
	}
	reduced = NewTernaryExpression(c, tv, fv) // irreducible: keep a ternary over the reduced arms
	return reduced
}

func (j *TernaryExpression) String(funcCtx *class_context.ClassContext) string {
	if !boundedDecisionGraph(j, 8192, 256) {
		return IncompleteSourceValue(funcCtx)
	}
	if rendered, ok := renderIntegerDecision(j, funcCtx); ok {
		return rendered
	}
	reduced := boolReduce(j, funcCtx)
	if !boundedDecisionSource(reduced, 65536) {
		return IncompleteSourceValue(funcCtx)
	}
	// A late Boolean leaf may let reduction prove a canonical predicate even
	// while this producer retains its computational int type. Keep the source
	// view consistent with that type; Boolean consumers choose their own view.
	// Otherwise an IFEQ comparison becomes the invalid `boolean == 0`.
	if isIntTyped(j) && isBooleanTyped(reduced) {
		return booleanStackWord(reduced).String(funcCtx)
	}
	if rt, ok := reduced.(*TernaryExpression); ok {
		condition := branchConditionView(rt.Condition)
		tStr := rt.TrueValue.String(funcCtx)
		fStr := rt.FalseValue.String(funcCtx)
		if funcCtx != nil && funcCtx.RetainUnprovedSource {
			tStr, fStr = retainedTernaryRawPolyBridge(rt.TrueValue, rt.FalseValue, tStr, fStr, funcCtx)
		}
		return fmt.Sprintf("(%s) ? (%s) : (%s)", condition.String(funcCtx), tStr, fStr)
	}
	return reduced.String(funcCtx)
}

// retainedTernaryRawPolyBridge resolves JLS 15.25.3 poly conditional inference
// conflicts (in RetainUnprovedSource mode only) when one branch has a raw
// unparameterized reference type `R` and the other branch is a 0-arg static
// generic factory returning `R` whose method type parameter has a non-Object
// upper bound (e.g. `Comparator.naturalOrder()` alongside raw `Comparator`).
// Casting the bounded poly branch to raw `(R)` breaks target-type propagation
// into the bounded method variable with identical runtime semantics.
func retainedTernaryRawPolyBridge(trueVal, falseVal JavaValue, tStr, fStr string, funcCtx *class_context.ClassContext) (string, string) {
	if trueVal == nil || falseVal == nil || funcCtx == nil {
		return tStr, fStr
	}
	if cast := rawBridgeForBoundedPolyArm(trueVal, falseVal, funcCtx); cast != "" {
		fStr = fmt.Sprintf("(%s)(%s)", cast, fStr)
		return tStr, fStr
	}
	if cast := rawBridgeForBoundedPolyArm(falseVal, trueVal, funcCtx); cast != "" {
		tStr = fmt.Sprintf("(%s)(%s)", cast, tStr)
		return tStr, fStr
	}
	return tStr, fStr
}

func rawBridgeForBoundedPolyArm(rawArm, polyArm JavaValue, funcCtx *class_context.ClassContext) string {
	ra := UnpackSoltValue(rawArm)
	pa := UnpackSoltValue(polyArm)
	if ra == nil || pa == nil || IsNullLiteral(ra) || IsNullLiteral(pa) {
		return ""
	}
	rt := ra.Type()
	if rt == nil || rt.IsArray() {
		return ""
	}
	if _, isParam := types.AsParameterizedType(rt); isParam {
		return ""
	}
	rawClass, ok := types.RawClassFQN(rt)
	if !ok || rawClass == "" || rawClass == "java.lang.Object" || funcCtx.IsTypeParam(rawClass) {
		return ""
	}
	call, isCall := pa.(*FunctionCallExpression)
	if !isCall || call == nil || !call.IsStatic || len(call.Arguments) != 0 {
		return ""
	}
	pt := call.Type()
	if pt == nil {
		return ""
	}
	polyRaw, ok := types.RawClassFQN(pt)
	if !ok || polyRaw != rawClass {
		return ""
	}
	if !isBoundedZeroArgStaticGenericCall(call, funcCtx) {
		return ""
	}
	return types.NewJavaClass(rawClass).String(funcCtx)
}

func isBoundedZeroArgStaticGenericCall(call *FunctionCallExpression, funcCtx *class_context.ClassContext) bool {
	if call == nil || !call.IsStatic || len(call.Arguments) != 0 {
		return false
	}
	// Known JDK 0-arg static generic factories with non-Object type-parameter upper bounds.
	if call.ClassName == "java.util.Comparator" && (call.FunctionName == "naturalOrder" || call.FunctionName == "reverseOrder") {
		return true
	}
	if funcCtx == nil {
		return false
	}
	sig := ""
	if call.ClassName == funcCtx.ClassName {
		sig = funcCtx.MethodSignatureByDesc(call.FunctionName, call.Descriptor)
	}
	if sig == "" && funcCtx.SiblingClassSig != nil {
		if _, methods, ok := funcCtx.SiblingClassSig(strings.ReplaceAll(call.ClassName, ".", "/")); ok && methods != nil {
			sig = methods[class_context.MethodDescKey(call.FunctionName, call.Descriptor)]
		}
	}
	if sig == "" {
		return false
	}
	for _, bound := range types.ClassFormalTypeParamErasures(sig) {
		if bound != "" && bound != "java.lang.Object" {
			return true
		}
	}
	return false
}

func ternaryTooLarge(v JavaValue, limit int) bool {
	count := 0
	var walk func(JavaValue) bool
	walk = func(value JavaValue) bool {
		t, ok := UnpackSoltValue(value).(*TernaryExpression)
		if !ok || t == nil {
			return false
		}
		count++
		if count > limit {
			return true
		}
		return walk(t.TrueValue) || walk(t.FalseValue)
	}
	return walk(v)
}

func ternaryRawString(t *TernaryExpression, funcCtx *class_context.ClassContext) string {
	if t == nil {
		return IncompleteSourceValue(funcCtx)
	}
	condition := branchConditionView(t.Condition)
	return fmt.Sprintf("(%s) ? (%s) : (%s)",
		javaValueRawString(condition, funcCtx),
		javaValueRawString(t.TrueValue, funcCtx),
		javaValueRawString(t.FalseValue, funcCtx),
	)
}

func javaValueRawString(value JavaValue, funcCtx *class_context.ClassContext) string {
	if value == nil {
		return IncompleteSourceValue(funcCtx)
	}
	if t, ok := UnpackSoltValue(value).(*TernaryExpression); ok {
		return ternaryRawString(t, funcCtx)
	}
	return value.String(funcCtx)
}

func NewTernaryExpression(condition, v1, v2 JavaValue) *TernaryExpression {
	return &TernaryExpression{
		Condition:  condition,
		TrueValue:  v1,
		FalseValue: v2,
	}
}

// BoolTernaryCondition reports whether v is a boolean comparison materialized as the int
// `cond ? 1 : 0` (the shape javac emits when a comparison result feeds an integer bitwise op, i.e.
// the non-short-circuit `a & b` / `a | b` / `a ^ b` between two boolean expressions). When it is,
// the underlying boolean condition is returned. This lets the IAND/IOR/IXOR handler rebuild the
// original boolean connective (`cond1 & cond2`) instead of leaving `(c1?1:0) & (c2?1:0)`, which is
// int-typed and fails to compile in a boolean context (e.g. `return x > 0 & (x & (x-1)) == 0;`).
func BoolTernaryCondition(v JavaValue) (JavaValue, bool) {
	t, ok := UnpackSoltValue(v).(*TernaryExpression)
	if !ok || t.Condition == nil || t.TrueValue == nil || t.FalseValue == nil {
		return nil, false
	}
	tv, tok := boolLiteralValue(t.TrueValue)
	fv, fok := boolLiteralValue(t.FalseValue)
	if !tok || !fok || !tv || fv {
		return nil, false
	}
	// Extracting cond ? 1 : 0 selects a Boolean consumer, not the source
	// representation of cond's computational word. A nested materialized
	// decision can retain int as its producer type. Branch truth tests the
	// whole word against zero; Z stores/returns instead narrow its low bit.
	// Keep this conversion local, with one evaluation and no producer retype.
	return branchConditionView(t.Condition), true
}

// EmptySlotValuePlaceholder is rendered when a SlotValue has no underlying value,
// which means the stack simulation produced an incomplete result for the method.
// It is debug text only. IncompleteSourceValue separately records the renderer
// failure; an identical literal in the original program is ordinary data.
const EmptySlotValuePlaceholder = "empty slot value"

type SlotValue struct {
	val              JavaValue
	TmpType          types.JavaType
	stackLifetimeUse bool
}

// ReplaceVar implements JavaValue.
func (s *SlotValue) ReplaceVar(oldId *utils.VariableId, newId *utils.VariableId) {
	// val may be nil for an empty slot (see Type/String which already guard this);
	// without the guard rewriteVar panics with a nil pointer dereference.
	if s.val == nil {
		return
	}
	s.val.ReplaceVar(oldId, newId)
}

func (s *SlotValue) replaceVarBudget(oldId *utils.VariableId, newId *utils.VariableId, visits *int) {
	if s != nil {
		replaceVarChild(s.val, oldId, newId, visits)
	}
}

func (s *SlotValue) Type() types.JavaType {
	if s == nil || isNilJavaValue(s.val) {
		if s == nil {
			return nil
		}
		return s.TmpType
	}
	return s.val.Type()
}
func (s *SlotValue) String(funcCtx *class_context.ClassContext) string {
	if s == nil || isNilJavaValue(s.val) {
		return IncompleteSourceValue(funcCtx)
	}
	return s.val.String(funcCtx)
}
func (s *SlotValue) GetValue() JavaValue {
	return s.val
}
func (s *SlotValue) ResetValue(val JavaValue) {
	s.val = val
	// val (or its type) can be nil under incomplete stack simulation; guard before
	// propagating the slot's temp type so a typeless value degrades gracefully
	// instead of panicking the whole method into a stub.
	if val == nil {
		return
	}
	// A fold can forward another stack-use cell rather than its leaf. The
	// cell adds no definition or type constraint: look through it before
	// deciding whether this provisional type may update the producer. In
	// particular, a first-arm type cannot overwrite a solved phi merely
	// because one more LOAD/copy forwarding cell was inserted.
	leaf := val
	for depth := 0; ; depth++ {
		forwarded, ok := leaf.(*SlotValue)
		if !ok {
			break
		}
		if forwarded == nil || depth >= 512 {
			return
		}
		leaf = forwarded.GetValue()
	}
	if leaf == nil {
		return
	}
	if ref, ok := leaf.(*JavaRef); ok && ref != nil && ref.WebDeclType != nil {
		// A late reaching-definition rebind selects this solved local. The
		// SlotValue's DFS-era temporary type is not another definition and
		// must not overwrite the local's complete declaration constraints.
		return
	}
	// Folding changes the expression represented by this slot, not the JVM
	// descriptor of a call, cast/conversion, or allocation. A provisional slot
	// or branch type must not overwrite the instruction's declared type through
	// a shared wrapper (for example, a reused int slot overwriting a boolean
	// method call's return type).
	switch leaf.(type) {
	case *FunctionCallExpression, *CastExpression, *NewExpression:
		return
	}
	// Both the value's type and the slot's temp type can be nil under incomplete stack
	// simulation (e.g. a reused slot whose type was never committed). ResetTypeRef
	// dereferences its argument, so skip the propagation when either side is nil.
	if t := leaf.Type(); t != nil && s.TmpType != nil {
		t.ResetTypeRef(s.TmpType)
	}
}
func NewSlotValue(val JavaValue, typ types.JavaType) *SlotValue {
	return &SlotValue{
		val:     val,
		TmpType: typ,
	}
}

// NewStackLifetimeUseView keeps one rendered consumer distinct from shared
// stack evidence. It carries no independent type constraint: solving the
// original local web must remain visible through this forwarding layer.
func NewStackLifetimeUseView(value JavaValue) *SlotValue {
	return &SlotValue{val: value, stackLifetimeUse: true}
}

// StackLifetimeUseOperand recognizes only that private forwarding layer.
// Its presence is not an evaluation or motion certificate.
func StackLifetimeUseOperand(value JavaValue) (JavaValue, bool) {
	s, ok := value.(*SlotValue)
	if !ok || s == nil || !s.stackLifetimeUse {
		return nil, false
	}
	return s.val, true
}

// OriginalStackLifetimeUse strips bounded forwarding layers without unwrapping
// the original load slot. A redirected immutable copy remains a JavaRef and
// cannot acquire the old load slot's identity from this operation.
func OriginalStackLifetimeUse(value JavaValue) JavaValue {
	for steps := 0; steps < 32; steps++ {
		original, view := StackLifetimeUseOperand(value)
		if !view {
			return value
		}
		value = original
	}
	return nil
}

// MarkOriginalStackMaterialization records a shared stack value at its actual
// stack-operation or comparison lowering site. It does not authorize arbitrary
// local-slot reads or assignments.
func (r *JavaRef) MarkOriginalStackMaterialization(pc, kind int, value JavaValue) {
	if r == nil || r.originalStackMaterialization || pc < 0 || isNilJavaValue(value) {
		return
	}
	r.originalStackMaterialization = true
	r.originalStackPC, r.originalStackKind, r.originalStackValue = pc, kind, value
}
func (r *JavaRef) OriginalStackMaterializationWitness(value JavaValue) (pc, kind int, known bool) {
	if r == nil || !r.originalStackMaterialization || r.IsThis || r.IsParam || r.CustomValue != nil || r.StackVar != nil || !sameOriginalValueIdentity(r.originalStackValue, value) || !sameOriginalValueIdentity(r.originalStackValue, r.Val) {
		return 0, 0, false
	}
	return r.originalStackPC, r.originalStackKind, true
}

// MarkStackMergePhi identifies the synthetic result local of an acyclic
// stack join. This is a declaration-placement marker, not a value proof.
func (r *JavaRef) MarkStackMergePhi() {
	if r != nil {
		r.stackMergePhi = true
	}
}

func (r *JavaRef) IsStackMergePhi() bool {
	return r != nil && r.stackMergePhi
}
