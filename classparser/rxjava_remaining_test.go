package javaclassparser

import "testing"

func TestArray2FuncCastIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/Functions$Array2Func.class",
		"this.f.apply((T1)(var1[0]),(T2)(var1[1]))",
	)
}

func TestFlowableMapOnNextUCastIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/FlowableMap$MapSubscriber.class",
		"this.downstream.onNext((U)(var2))",
	)
}

func TestOpenHashSetKeysLocalTArrayIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/OpenHashSet.class",
		"T[] var2 = this.keys",
	)
}

func TestSwitchMapCancelledRawSentinelIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/FlowableSwitchMap$SwitchMapSubscriber.class",
		"SwitchMapInnerSubscriber CANCELLED",
	)
}

func TestRxThreadFactoryThreadLubIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/RxThreadFactory.class",
		"Thread var3 = (this.nonBlocking)",
	)
}

func TestToListSingleCallableCastIsLoadBearing(t *testing.T) {
	// This test owns the legacy RxJava source rewrite; the typed constructor
	// binding pass has its own end-to-end test and kill switch.
	assertKillSwitchDecompile(t, "testdata/regression/FlowableToListSingle.class",
		"this(var1,(Callable)(ArrayListSupplier.asCallable()))",
	)
}

func TestNotificationLiteAcceptTCastIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/NotificationLite.class",
		"var1.onNext((T)(var0))",
	)
}

func TestMapConditionalTryOnNextUCastIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/FlowableMap$MapConditionalSubscriber.class",
		"this.downstream.tryOnNext((U)(var2))",
	)
}

func TestDematerializeGetValueRCastIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/FlowableDematerialize$DematerializeSubscriber.class",
		"this.downstream.onNext((R)(var2.getValue()))",
	)
}

func TestScalarXMapZHelperApplyTCastIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/ScalarXMapZHelper.class",
		"var1.apply((T)(var5))",
	)
}

func TestParallelDispatcherDropsUnreachableClearIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/ParallelFromPublisher$ParallelDispatcher.class",
		"} while (true);\n\t}",
	)
}

func TestBehaviorProcessorDefaultCtorThisIsLoadBearing(t *testing.T) {
	assertKillSwitchDecompile(t, "testdata/regression/BehaviorProcessor.class",
		"BehaviorProcessor(T var1) {\n\t\tthis();\n\t\tthis.value.lazySet",
	)
}

func TestRxRecoveryPreservesDisjointQueueAndCounterIdentities(t *testing.T) {
	body := "package io.reactivex;\nclass FlowablePublish$PublishSubscriber {\n void scan() {Object var14;long var14_1=2;var14 = var5.poll();var14 = null;if (this.checkTerminated(var4,(var14) == (null))) return;} }"
	if got := fixRxjavaRemainingReconstructs(body); got != body {
		t.Fatalf("rewrote queue stores to an unrelated counter:\n%s", got)
	}
}

// A class formal does not establish a local's type argument. In particular,
// a raw subject accepting an erased Iterator.next must not acquire TRight from
// another member of the class. The core binding proof owns declaration views.
func TestRxRemainingKeepsUnprovedLocalArguments(t *testing.T) {
	for _, name := range []string{"GroupJoin$GroupJoinDisposable<TRight>", "SchedulerWhen<T>", "FlowableRepeatWhen<T>", "MulticastFlowable<U>", "Window<T>"} {
		body := "class " + name + " { void run() { UnicastSubject var10 = create(); var10.onNext(values.next()); FlowableProcessor var3 = create(); ConnectableFlowable var2 = create(); } }"
		if got := fixRxjavaRemainingReconstructs(body); got != body {
			t.Fatalf("unproved class-wide substitution for %s:\n%s", name, got)
		}
	}
}
