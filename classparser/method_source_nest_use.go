package javaclassparser

import (
	"github.com/yaklang/javajive/classparser/decompiler/core"
	"github.com/yaklang/javajive/internal/workbudget"
)

func (c *ClassObjectDumper) lambdaOriginalNestUsesClosed(method *MemberInfo, work *workbudget.Budget) bool {
	if c == nil || c.obj == nil {
		return false
	}
	if work == nil {
		work = c.Work
	}
	if hasOriginalNestAttribute(c.obj, "NestHost") || hasOriginalNestAttribute(c.obj, "NestMembers") {
		allowRetainedUnclosed := func() bool {
			if !c.options.RetainUnprovedSource {
				return false
			}
			if work != nil && work.Err() != nil {
				return false
			}
			if c.Work != nil && c.Work.Err() != nil {
				return false
			}
			return true
		}
		var objects map[string]*ClassObject
		if family := c.nativeMemberRoot; family != nil && !family.failed && family.modernNestObjects[c.obj.GetClassName()] == c.obj {
			objects = family.modernNestObjects
		} else {
			var closed bool
			objects, closed = c.lambdaOriginalNestObjects(work)
			if !closed {
				return allowRetainedUnclosed()
			}
		}
		if !nativeLambdaBodyNestUsesClosed(c.obj, method, objects, work) {
			return allowRetainedUnclosed()
		}
	}
	return true
}

func (c *ClassObjectDumper) lambdaOriginalNestObjects(work *workbudget.Budget) (map[string]*ClassObject, bool) {
	self := c.obj.GetClassName()
	host := c.obj
	if hasOriginalNestAttribute(c.obj, "NestHost") {
		names, known := originalNestAttribute(c.obj, "NestHost")
		if !known || len(names) != 1 {
			return nil, false
		}
		host, known = c.resolveBridgeClass(names[0])
		if !known {
			return nil, false
		}
	}
	hostName := host.GetClassName()
	members, known := originalNestAttribute(host, "NestMembers")
	if !known || len(members) == 0 || !nativeProofWork(work, int64(len(members))) ||
		work != nil && work.CheckAlloc(int64(len(members)+1)*512) != nil {
		return nil, false
	}
	objects := map[string]*ClassObject{hostName: host}
	for _, name := range members {
		if objects[name] != nil || nestPackage(name) != nestPackage(hostName) {
			return nil, false
		}
		peer := c.obj
		if name != self {
			peer, known = c.resolveBridgeClass(name)
			if !known {
				return nil, false
			}
		}
		objects[name] = peer
	}
	return objects, objects[self] == c.obj
}

func (c *ClassObjectDumper) allowRetainedSerializableLambda(work *workbudget.Budget) bool {
	if c == nil || !c.options.RetainUnprovedSource {
		return false
	}
	if work != nil && work.Err() != nil {
		return false
	}
	if c.Work != nil && c.Work.Err() != nil {
		return false
	}
	return true
}

// Declaration ownership is independent of an arrow or compiler-reference
// source representation. Each renderer must still close its own port, compiler
// metadata and final source consumption obligations.
func (c *ClassObjectDumper) lambdaOriginalDeclarationUsesClosed(method *MemberInfo, work *workbudget.Budget) bool {
	if !c.lambdaOriginalNestUsesClosed(method, work) {
		return false
	}
	parameters, known := nativeLambdaBodyDeclarationSchema(c.obj, method, work)
	if known || parameters != nil && nativeLambdaBodyUseProjection(c.obj, method, work, parameters, nil, true) {
		return true
	}
	if c.precisionLambdaParametersClosed(method, work) {
		return true
	}
	if c.serializableArrowImplementationClosed(method) {
		return true
	}
	if !c.allowRetainedSerializableLambda(work) {
		return false
	}
	parameters, known = nativeLambdaBodyDeclarationSchemaWithOptions(c.obj, method, work, true)
	return known || parameters != nil && nativeLambdaBodyUseProjectionWithOptions(c.obj, method, work, parameters, nil, true, true)
}

func (c *ClassObjectDumper) lambdaBodyOriginalUseClosed(method *MemberInfo, work *workbudget.Budget) bool {
	return c.lambdaBodyOriginalUseClosedAtFactory(method, nil, work)
}

func (c *ClassObjectDumper) lambdaBodyOriginalUseClosedAtFactory(method *MemberInfo, factory *lambdaSourceFactory, work *workbudget.Budget) bool {
	if !c.lambdaOriginalNestUsesClosed(method, work) {
		return false
	}
	parameters, known := c.originalLambdaParameterMetadataAtFactory(method, factory, work)
	if !known {
		return false
	}
	if parameters != nil || nativeLambdaBodyOriginalUseClosed(c.obj, method, work) {
		return true
	}
	if c.precisionLambdaParametersClosed(method, work) {
		return true
	}
	if c.serializableArrowImplementationClosed(method) {
		return true
	}
	return c.allowRetainedSerializableLambda(work) && nativeLambdaBodyOriginalUseClosedWithOptions(c.obj, method, work, true)
}

// A private implementation is visible to its entire original modern nest.
// Reuse the existing reciprocal original scope, then close every peer's CP and
// Code uses. This grants no lexical membership or source publication permission.
// As in nativeMemberLambdaArchiveClosed, even an unused foreign symbolic
// reference cannot be borrowed as an unproved declaration-consumption receipt.
func nativeLambdaBodyNestUsesClosed(object *ClassObject, method *MemberInfo, objects map[string]*ClassObject, work *workbudget.Budget) bool {
	if object == nil || method == nil || objects[object.GetClassName()] != object || len(objects) < 2 || len(objects) > nativeNestMembersLimit+1 || !nativeModernNestSourceScopeClosed(objects, objects, work) {
		return false
	}
	owner := object.GetClassName()
	name, named := sourceBridgeUTF8(object, method.NameIndex)
	descriptor, typed := sourceBridgeUTF8(object, method.DescriptorIndex)
	if !named || !typed {
		return false
	}
	methods := 0
	for identity, peer := range objects {
		if peer == nil || identity != peer.GetClassName() || len(peer.ConstantPool) > 65535 || len(peer.Methods) > 65536-methods {
			return false
		}
		methods += len(peer.Methods)
		for _, item := range peer.ConstantPool {
			if !nativeProofWork(work, 1) {
				return false
			}
			if h, ok := item.(*ConstantMethodHandleInfo); ok {
				if h == nil {
					return false
				}
				if h.ReferenceKind >= 5 {
					target, valid := nativeLambdaOriginalHandleTarget(peer, h)
					if !valid || nativeLambdaReflectiveLookup(target.owner, target.name) {
						return false
					}
				}
			}
			if peer == object {
				continue
			}
			ref := nativeConstantMember(item)
			if ref == nil {
				continue
			}
			callee, ok := sourceBridgeClassName(peer, ref.ClassIndex)
			if !ok {
				return false
			}
			if callee != owner {
				continue
			}
			if ref.NameAndTypeIndex == 0 || int(ref.NameAndTypeIndex) > len(peer.ConstantPool) {
				return false
			}
			nt, ok := peer.ConstantPool[ref.NameAndTypeIndex-1].(*ConstantNameAndTypeInfo)
			if !ok || nt == nil {
				return false
			}
			n, nk := sourceBridgeUTF8(peer, nt.NameIndex)
			d, dk := sourceBridgeUTF8(peer, nt.DescriptorIndex)
			if !nk || !dk || n == name && d == descriptor {
				return false
			}
		}
		for _, member := range peer.Methods {
			if member == nil || !nativeProofWork(work, 1) {
				return false
			}
			codes := 0
			for _, attribute := range member.Attributes {
				if !nativeProofWork(work, 1) {
					return false
				}
				code, ok := attribute.(*CodeAttribute)
				if !ok {
					continue
				}
				if code == nil || len(code.Code) > 65535 {
					return false
				}
				codes++
				if codes > 1 || !nativeProofWork(work, int64(len(code.Code))) || work != nil && work.CheckAlloc(int64(len(code.Code))*32) != nil {
					return false
				}
				if peer == object {
					continue
				} // The own-use query scans this Code.
				summary := summarizeLambdaMethodOpcodesCached(code.Code)
				if !summary.valid {
					return false
				}
				charged := 0
				for _, ev := range summary.events {
					if ev.kind != lambdaSummaryEventLDC && ev.kind != lambdaSummaryEventInvoke {
						continue
					}
					if delta := int(ev.opIndex) + 1 - charged; delta > 0 {
						if !nativeProofWork(work, int64(delta)) {
							return false
						}
						charged += delta
					}
					if !nativeLambdaExclusiveSummaryEvent(peer, owner, name, descriptor, nil, ev, false) {
						return false
					}
				}
				if rem := summary.motionCount - charged; rem > 0 {
					if !nativeProofWork(work, int64(rem)) {
						return false
					}
				}
			}
		}
	}
	return true
}

// A stub emits no lambda factory. A Java 8 interface can omit its private
// serialization members when every original factory that needs them was
// stubbed, and the only remaining use is the verified compiler deserializer.
func (c *ClassObjectDumper) stubbedInterfaceLambdaMembers(source string, methods []*dumpedMethods) map[*MemberInfo]bool {
	if c.obj.MajorVersion != 52 || c.obj.AccessFlags&0x0200 == 0 || core.EffectiveTargetSource(c.options.TargetSourceVersion, c.obj.MajorVersion) != 8 {
		return nil
	}
	parents := map[*MemberInfo]bool{}
	for _, method := range methods {
		if method == nil || method.member == nil || !method.isStub || method.bodyCode != "stub" || method.code == "" {
			continue
		}
		name, named := sourceBridgeUTF8(c.obj, method.member.NameIndex)
		desc, typed := sourceBridgeUTF8(c.obj, method.member.DescriptorIndex)
		if !named || !typed || c.dumpedMethodsSet["name:"+name+",desc:"+desc] != method ||
			!nativeProofWork(c.Work, int64(len(source))+1) || serializableJavaPacketCount(source, method.code, true) != 1 {
			return nil
		}
		parents[method.member] = true
	}
	if len(parents) == 0 {
		return nil
	}
	plan := buildSerializableLambdaProtocol(c.obj, c.Work, true)
	if plan == nil || !c.omitLegacyInterfaceDeserializer(plan.helper) {
		return nil
	}
	omitted := map[*MemberInfo]bool{plan.helper: true}
	for _, site := range plan.sites {
		if !parents[site.method] {
			return nil
		}
		method := site.tuple.arrow
		if method == nil || omitted[method] {
			continue
		}
		if !c.lambdaOriginalNestUsesClosed(method, c.Work) ||
			!nativeLambdaBodyUseProjectionForFactories(c.obj, method, c.Work, nil, nil, true, true, true, false, parents) {
			return nil
		}
		omitted[method] = true
	}
	return omitted
}
