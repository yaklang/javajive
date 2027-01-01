// Command requiredci owns the reviewed, fail-closed test inventory for required CI.
package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
)

type suite struct {
	Group    string
	Package  string
	Tests    int
	TestHash string
	Include  []string
	Exclude  []string
}

var requiredSuites = []suite{
	{Group: "corpus", Package: "./ci/requiredci", Tests: 6, TestHash: "38ec9ce7d0cf47aef55f2facb53299862361febe6b1e06075e1cdd3d6a4554f6", Include: []string{"TestFixedDEXCorpusStructure", "TestSyntheticJImageStructure", "TestDecompileCancellationFailsClosed", "TestDecompileDeterministicAcrossProcesses"}},
	{Group: "algorithm", Package: "./ci/requiredci", Tests: 6, TestHash: "38ec9ce7d0cf47aef55f2facb53299862361febe6b1e06075e1cdd3d6a4554f6", Include: []string{"TestConcurrentDecompileDeterministic"}},
	{Group: "corpus", Package: "./test/cross", Tests: 116, TestHash: "157da59b01837355758cc51bff1564aa1ec849ddf904405da579a800b74fbc2e", Include: []string{"TestFixedIrreducibleCFGCorpusPureGo"}},
	{Group: "corpus", Package: "./classparser/classfilebuilder", Tests: 31, TestHash: "8b3de1ef15bf125b584936f7ddcb9ef0107e39350ed505b7ebe659ded69245c4", Exclude: []string{"TestJava8InterfaceStaticMethodVerifies", "TestJavaVerifyAll", "TestLongDoubleAndFloatConstantsExecute"}},
	{Group: "corpus", Package: "./classparser/jarwar", Tests: 26, TestHash: "fe808bfcea3c23bcf5e8671f469245b1f9dbcaf93528fdb1ab92be73165db078", Exclude: []string{"TestDesugaredArchiveRoundTrip"}},
	{Group: "corpus", Package: "./classparser/decompiler/jar", Tests: 1, TestHash: "e84c19ac824483c172a763d735732079fb808d6dd0153c53e573b18513d23553"},
	{Group: "corpus", Package: "./jimage", Tests: 16, TestHash: "f68b01a6c2a476c2a5921fc30f5ab3a6c0b700fe04748ac1e1d5d9573e283df8", Exclude: []string{"TestJLinkBigEndianImage", "TestJLinkCompactCPImage", "TestOpenJDKImage"}},
	{Group: "corpus", Package: "./classparser", Tests: 3857, TestHash: "8d2bc9183dd57771cb1c19026edc30137f6c8f6a79d5d0d21b4c3aee0139ff73", Include: []string{"TestDetectCrossingExceptionHandlers", "TestDumpMethodsPointerFastPathKeepsDescriptor", "TestJoinRuleChainExactOutput", "TestRegisteredSourceRewriteOrderIsEmpty", "TestRetiredRewriteSchedulerOptionPreservesStructuredOutput", "TestLeakedExceptionSentinelIgnoresSourceData", "TestLeakedExceptionSentinelRecognizesBareOperands", "TestPrecisionDoesNotPublishLeakedHandlerOperands", "TestJDKObjectMetadataMatchesCatalog", "TestJDKCompressedCatalogMatchesSource", "TestJDKConstructorBundleSlimDefault", "TestLoopAnalysisCacheMatchesUncachedDecompile", "FuzzDecompileWithLimitsNeverPanics", "TestAdversarialT4bPhiConvergentAndLiveStore", "TestAdversarialThisAliasSuperCall", "TestAdversarialConstructorIrreducibleDispatch", "TestAdversarialLoopNormalizationWithConstPrefixAndAssign", "TestAdversarialR8RetainUnprovedSourceFallbacks", "TestAdversarialP1ConstructorPrefixAndStrictGating", "TestAdversarialP1CheckedEscapeIncompleteHierarchy", "TestAdversarialP1NilSlotSafe", "TestAdversarialLoopConstPrefixRejectsCondAndBodyMutationBytecode", "TestRetainedConstructorPrefixPureEscapingDeferral", "TestRetainedConstructorPrefixOrderedMultiArgAndFailClosed", "TestRetainedConstructorPrefixArrayInitializer", "TestRetainedConstructorThisAliasAndRemainingFieldStores", "TestStubMethodNameSanitizedAsSafeIdentifier", "TestStaticSyntheticBridgeMethodEmitted", "TestSameJarNestedNamesPreserved", "TestNativeMethodsEmitNativeModifierAndKeepVoidAndThrows", "TestObjectClassNoSuperclassOmitsExtends", "TestRetainedUnclosedNestLambdaEmitsArrowNotStub", "TestRetainedFlattenedInnerClassErasesUnprovedEnclosingTypeVars", "TestRetainedStrippedCovariantBridgeSuppressed", "TestRetainedConstructorPrefixHoistsBranchLocalAndChecksFoldedReads", "TestRetainedGenericInterfaceInheritanceReconciled", "TestRetainedSerializableLambdaAltMetafactoryEmitsIntersectionNotStub", "TestAnnotationWildcardBoundErasedOnlyWhenRetained", "TestMultiSiteInertObjectInitAllowedOnlyWhenRetained", "TestPackCarrierStaticFieldArgAndPostSuperSwitch", "TestFlatEnumConstantBodyJava11OptionalMethodParameters", "TestRetainLambdaParameterMetadataJava8Fallback", "TestPrecisionPostDelegationDiscardedTernary", "TestPrecisionSuperNewParentArgDoesNotPrematurelyDelegate", "TestLambdaBeforeConstructorDelegation", "TestPrecisionActiveSSABytecode", "TestPrecisionRetainedEnumInitializers", "TestRetainedConstructorEscapedScalarPackAndDeclaredThrows", "TestDropSourceModifierRemovesOnlyWholeWords", "TestConstructorStrictfpIsNotRendered", "TestLambdaWritesOnlyMutableFormals", "TestInheritedMemberTypeShadowsImportedType", "TestSiblingInnerLoopsSharingOuterLoopExitKeepBreaks", "TestLabeledBlockStatementSupportedInNamespaceAndScopeVisitors", "TestLabeledBlockNormalContinuations", "TestWave4EmptyAndMalformedExceptionsAttribute", "TestWave4OpcodeCachesRejectInPlaceMutation", "TestWave4LambdaSummaryMatchesOpcodeExclusiveUseAndWorkBudget", "TestWave4JarParsedCacheConcurrentSafety", "TestLongtailParsedCacheClockEvictionAndInnerSummary", "TestLongtailLeakedExceptionSentinelBoundaryPrecheck", "TestLongtailDeclarationSourceNameRejectsKeywords", "TestLongtailRecordCanonicalCtorAnnotationsAndExplicitFallback", "TestLongtailExternalCallerNeedsNativeMemberDump", "TestLongtailUtf8ASCIIFastPath", "TestLongtailDumpClassCachePoolStampAndBootstrap", "TestLongtailNonRetryableUnsupportedSourceError", "TestLongtailLabeledBlockEscapingBreakAndTermination", "TestLongtailStubMethodPreservesDeclaredThrows", "TestLongtailAnnotationClassLiteralDoesNotDoubleShortenNestedType", "TestLongtailStaticMethodSkipsEnclosingTypeVarSignature", "TestLongtailCrossUnitCanonicalRecordAccessorRewrite", "TestLongtailStringNullLiteralReceiverPreserved", "TestLongtailTopLevelTryFinallyConsumesSharedNullReturn", "TestLongtailEnumConstantInlineGenericVarargsArray", "TestLongtailForStatementSynchronizedPrefixAndNoMonitorLeak", "TestLongtailNonStaticGuardAndShortCircuitPrimitiveArrayReturn", "TestLongtailGuardAndInteriorCheckcastShortCircuitReturn", "TestLongtailParsedCacheHeapWeightAndCloseRelease", "TestLongtailSiblingClassSigNoImportLeak", "TestErasedBridgeSyntheticMethodTypeAnnotationPaths", "TestParseResolvedNamedReusesCachedArchiveClass", "TestLongtailScanBytecodeFastPaths", "TestLongtailJava21NestedAnonymousForestVersion", "TestLongtailIfElseChainFlatteningAndInductiveElseIf", "TestLongtailLambdaSummaryCacheBoundariesAndParsedClassKey", "TestInlineInnerClassesPromotesExplicitOuterCaptureToStatic", "TestLongtailR18StaticMethodInGenericClassDoesNotLeakClassTypeVar", "TestLongtailR18ClinitForwardStaticFieldReadQualified", "TestLongtailR18DecoupledRawAndSiblingMetaCacheLifecycle", "TestLongtailR24MangledBinaryClassNamePreInitPutfield", "TestLongtailR24RetainedLambdaDeserBSMBridgesAndFinalFlag", "TestLongtailR24ReadOnlyOpcodeCacheMultiWayAndLargeTier", "TestLongtailR25PreSuperT18ConcatPreservesCheckcastSlotValue", "TestLongtailR25RetainedConstructorThisAliasCanonicalization", "TestLongtailR25RetainedConstructorThisAliasDelegateReceiverSharedRef", "TestLongtailR27NestedEnumWithBridgeTypeVarSignatureNotGeneric", "TestLongtailR27UnduplicatedNewSpecialInitEmitsAllocationStatement", "TestLongtailR28OuterInnerArchiveSizeSymmetryAndSiblingOwnerSummary", "TestLongtailR28RecordMembersIndexedLedgerEquivalence", "TestLongtailR29NativeProjectStructuredBlocksCopiesLabeledBlockStatement", "TestLongtailR30ShadowedSuperFieldAndGenericPackCarrierAndCPArena", "TestLongtailR31RecordVarargsCtorRetainAndWalkerAndParserFastPaths"}},

	{Group: "algorithm", Package: "./classparser/decompiler", Tests: 12, TestHash: "8cbbf419400f9b1a7809a87c957fb462de0213f3540e7b874a1386b8b83b7755"},
	{Group: "algorithm", Package: "./classparser/decompiler/core", Tests: 485, TestHash: "0e38d52e39fcfe8761f5fb563994ad4687cead872ed25db363172b86d0fa3e19", Exclude: []string{"TestSSALocalBooleanSinksCompileAndExecute"}},
	{Group: "algorithm", Package: "./classparser/decompiler/core/callbinding", Tests: 17, TestHash: "e7eafd33ec36c2219f362b5c45872f126dde5a81dab84d931023fd1abc1836cc"},
	{Group: "algorithm", Package: "./classparser/decompiler/core/class_context", Tests: 36, TestHash: "dbc946efd70e21addee0dfbf2fa902e86ff9fc3640ba45e223d28deb3e7b1198"},
	{Group: "algorithm", Package: "./classparser/decompiler/core/fieldbinding", Tests: 2, TestHash: "a18fbbbfadc078b5dcd9ea036dbba534634c09782dac3080071a19c399cb623a"},
	{Group: "algorithm", Package: "./classparser/decompiler/core/frametransfer", Tests: 34, TestHash: "813648699d92eb89fe54ea843da2e3265098b1908f090339e78df40360f45497"},
	{Group: "algorithm", Package: "./classparser/decompiler/core/methodir", Tests: 16, TestHash: "b598005789cefc27e146ea009ec098aef2edc0da16ac3878d472921a991d5614"},
	{Group: "algorithm", Package: "./classparser/decompiler/core/ssabuild", Tests: 44, TestHash: "4917a3e5d8028a2f42b26074115afad2a15be9355a9b6fe32f5d10f1b825d146"},
	{Group: "algorithm", Package: "./classparser/decompiler/core/ssalower", Tests: 39, TestHash: "8c2b133f045c78566abc869138619668c043327505cd3136a49e9f8bff8b8e4f"},
	{Group: "algorithm", Package: "./classparser/decompiler/core/statements", Tests: 64, TestHash: "56fd5e5120920b034fdfe233e5184b4c7fe1ee57f2c1313644eb81aab7f655e2"},
	{Group: "algorithm", Package: "./classparser/decompiler/core/typesolve", Tests: 24, TestHash: "4bb02802bd469b05b2e3f062d8df09155897238216684b6e9a6dade63e4f4069"},
	{Group: "algorithm", Package: "./classparser/decompiler/core/utils", Tests: 1, TestHash: "c61a9ae4aa460e137bc15bcde124f9d3dfc464f94e99c3fd22738dcab036f492"},
	{Group: "algorithm", Package: "./classparser/decompiler/core/values", Tests: 365, TestHash: "7a4c1634bc288dc3513f10acd1ff3a3a6c2b3eee9ec5cd72477eec28d8c40569", Exclude: []string{"TestJavaUnitsExhaustiveJVMCodeUnitOracle", "TestTaskT03C03_CharLiterals"}},
	{Group: "algorithm", Package: "./classparser/decompiler/core/values/types", Tests: 79, TestHash: "e6c50129240cb24b69ee1c4103e90e33caa0b5a5c1576d5cf93ef6a6c80ced83"},
	{Group: "algorithm", Package: "./classparser/decompiler/rewriter", Tests: 361, TestHash: "82b69bd1985e139ea63bdb416324b4c7314a1e3e8c14c737317062631256f2a8", Exclude: []string{"TestDispatcherPrecisionExecution"}},
	{Group: "algorithm", Package: "./internal/workbudget", Tests: 18, TestHash: "65392d3777e80434dbb407fc6cf21ab1eabfdd1ea3087103dcbd3fb2e47c9751"},
	{Group: "algorithm", Package: "./internal/filesys", Tests: 10, TestHash: "6190a39e97751b227711d50820f4b70b2723c4ca9482a312165b2d50cad1c9cf"},

	{Group: "dex", Package: "./dex2jar", Tests: 74, TestHash: "764542678c2ba4cdf0bf36cd8af01eac06ca16f193538f2c61cfc7924ef4cd59", Exclude: []string{"TestAcceptedCorpusJVMOracle", "TestCoverageBaselineContract", "TestStrictAcceptedDEXRoundtripGate"}},
	{Group: "dex", Package: "./dex2jar/input", Tests: 29, TestHash: "844071aa7e90139404051e03c1ef3df85c6fac7f91f08550ce021075dffa7193"},
	{Group: "dex", Package: "./dex2jar/ir", Tests: 56, TestHash: "2d6dd88837dbcd79e354700f4722b55d2114ae3dcc5817092f8ad986b53399e9"},
	{Group: "dex", Package: "./dex2jar/lower", Tests: 104, TestHash: "85aaac1d4b2b5162e3098e74bdc95073108843a96469798d7c00a4c26743dc73", Exclude: []string{
		"TestClassParsesVerifiesAndExecutes", "TestIntArrayPathVerifiesAndExecutes", "TestUnsupportedStubsVerifyAndThrow", "TestThisDelegationVerifiesAndExecutes",
		"TestLowerEmitsMetadataAttributes", "TestLowerFilledNewArrayAndNarrowArrayElements", "TestLowerEmitsAnnotationDefaultForReflection", "TestLowerEmitsClassMetadataAndArrayOwnerInvoke", "TestLowerMovesPreDelegationFieldStoreAfterSuper", "TestLowerInterleavedAllocationKeepsArgumentOrder", "TestLowerCapturesDeferredStoreValueBeforeReassignment",
		"TestRecoverFailsClosedForUnsupportedStaticInitializer", "TestRecoverClassVerifiesWithoutInitialization", "TestRecoverChildFirstInterfaceShellsVerifyOnJVM",
		"TestInvokeResultUsesMoveResultCategory", "TestLowerWideValuesVerifyAndExecute", "TestLowerMonitorsVerifyAndExecute", "TestLowerTryCatchVerifiesAndExecutes", "TestLowerCatchAllHandlerVerifiesAndExecutes", "TestHandlerWithoutMoveExceptionDiscardsCaughtValue", "TestLowerInterfaceStaticMethodsVerifyAndExecute", "TestLowerSwitchesVerifyAndExecute", "TestLowerFillArrayDataVerifyAndExecute",
	}},
	{Group: "dex", Package: "./dex2jar/report", Tests: 7, TestHash: "6121738f00eca84495e4795ebdd9887db39a8ff30f761bd307bfb7bf0eed2081"},
	{Group: "dex", Package: "./inspect", Tests: 15, TestHash: "c41925870c744e143a8908cf84369c33959529e5deb0965ac7f6dfb72088c797"},
	{Group: "dex", Package: "./internal/dexparser", Tests: 16, TestHash: "7bde655ab3cffb986e9f02303b3580a3f9c36b64d6fd75351a8bb40028bf5857"},
	{Group: "dex", Package: "./internal/inputkind", Tests: 6, TestHash: "b1aeb5061859deadc6a597d2b2feb84cd8ebeb199b08006adbfc86e63838a6fa"},
	{Group: "dex", Package: "./internal/mutf8", Tests: 6, TestHash: "f176fe43927c9dff4e9f378419d80c0d889d67e93aa568f3250e7edc8dd3ad72"},
	{Group: "dex", Package: "./internal/zipx", Tests: 5, TestHash: "857a5ce89ad62e0f429837474b83c787675f29f352c7266e1e8fed3c481fe674"},

	{Group: "contract", Package: "./tools/requiredci", Tests: 6, TestHash: "76472166ee629021a07398756a3005174d8b6ca9adb8fe08d9671ea9f4f55742"},
}

var forbiddenWorkflowWord = regexp.MustCompile(`(?i)\b(?:java|javac|javap|jlink|jmod|jimage|python(?:2|3)?)\b`)

func main() {
	check := flag.Bool("check", false, "validate the required-CI contract")
	run := flag.String("run", "", "validate and execute one inventory group")
	flag.Parse()
	if *check == (*run != "") || flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: go run ./tools/requiredci -check | -run corpus|algorithm|dex|contract")
		os.Exit(2)
	}
	root, err := repositoryRoot()
	if err == nil {
		if *run == "" {
			err = validate(root)
		} else {
			// A group job only needs its own sealed rows. The contract job
			// validates the complete inventory, so repeating that listing in
			// every test job would add startup latency without adding a gate.
			err = validateGroup(root, *run)
		}
	}
	if err == nil && *run != "" {
		err = runSuites(root, *run)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "required CI:", err)
		os.Exit(1)
	}
}

func repositoryRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if data, readErr := os.ReadFile(filepath.Join(dir, "go.mod")); readErr == nil &&
			(bytes.HasPrefix(data, []byte("module github.com/yaklang/javajive\n")) ||
				bytes.HasPrefix(data, []byte("module github.com/yaklang/javajive\r\n"))) {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("repository go.mod not found")
		}
		dir = parent
	}
}

var requiredGroups = []string{"corpus", "algorithm", "dex", "contract"}

// maxListWorkers bounds concurrent `go test -list` processes. Listing is
// process-heavy but mostly independent; four workers fit the four-vCPU public
// runners and keep startup latency off the critical path. The Go build cache
// serializes its own writes safely.
const maxListWorkers = 4

var (
	testListMu sync.Mutex
	testLists  = map[string][]string{}
)

func validate(root string) error {
	if err := validateRequiredWorkflow(root); err != nil {
		return err
	}
	if err := validateSuites(root, requiredSuites); err != nil {
		return err
	}
	groups := map[string]bool{}
	for _, item := range requiredSuites {
		groups[item.Group] = true
	}
	for _, group := range requiredGroups {
		if !groups[group] {
			return fmt.Errorf("required group %q has no inventory", group)
		}
	}
	return nil
}

func validateGroup(root, group string) error {
	if err := validateRequiredWorkflow(root); err != nil {
		return err
	}
	rows, err := suitesForGroup(group)
	if err != nil {
		return err
	}
	return validateSuites(root, rows)
}

func validateRequiredWorkflow(root string) error {
	data, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "ci.yml"))
	if err != nil {
		return fmt.Errorf("read required workflow: %w", err)
	}
	return validateWorkflow(string(data))
}

func suitesForGroup(group string) ([]suite, error) {
	rows := make([]suite, 0, len(requiredSuites))
	for _, item := range requiredSuites {
		if item.Group == group {
			rows = append(rows, item)
		}
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("unknown or empty inventory group %q", group)
	}
	return rows, nil
}

type listedSuite struct {
	item suite
	all  []string
	err  error
}

// validateSuites lists every package's tests and seals each row. Listings run
// concurrently, then rows are checked in declaration order so inventory
// failures stay deterministic.
func validateSuites(root string, rows []suite) error {
	seen := map[string]bool{}
	for _, item := range rows {
		key := item.Group + "\x00" + item.Package
		if seen[key] || item.Group == "" || !strings.HasPrefix(item.Package, "./") || len(item.Include) > 0 && len(item.Exclude) > 0 {
			return fmt.Errorf("invalid inventory row: %+v", item)
		}
		seen[key] = true
	}
	results := make([]listedSuite, len(rows))
	workers := boundedWorkers(maxListWorkers, len(rows))
	jobs := make(chan int)
	var wait sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for index := range jobs {
				all, err := listTestsCached(root, rows[index].Package)
				results[index] = listedSuite{item: rows[index], all: all, err: err}
			}
		}()
	}
	for index := range rows {
		jobs <- index
	}
	close(jobs)
	wait.Wait()
	for _, result := range results {
		if result.err != nil {
			return result.err
		}
		item := result.item
		if item.TestHash != "" && (len(result.all) != item.Tests || testHash(result.all) != item.TestHash) {
			return fmt.Errorf("%s inventory changed: tests=%d hash=%s; review and update the sealed row", item.Package, len(result.all), testHash(result.all))
		}
		if _, err := selectedTests(item, result.all); err != nil {
			return err
		}
	}
	return nil
}

// listTestsCached memoizes the authoritative test inventory for this process.
// Validation and runSuites ask for the same package list; without the cache
// every job re-ran `go test -list` for every package in its group.
func listTestsCached(root, pkg string) ([]string, error) {
	testListMu.Lock()
	if tests, ok := testLists[pkg]; ok {
		testListMu.Unlock()
		return tests, nil
	}
	testListMu.Unlock()
	tests, err := listTests(root, pkg)
	if err != nil {
		return nil, err
	}
	testListMu.Lock()
	testLists[pkg] = tests
	testListMu.Unlock()
	return tests, nil
}

func validateWorkflow(text string) error {
	if !strings.Contains(text, "pull_request:") || !strings.Contains(text, "push:") {
		return errors.New("ci.yml must remain the push and pull-request workflow")
	}
	if forbiddenWorkflowWord.MatchString(text) {
		return fmt.Errorf("ci.yml contains forbidden external-tool word %q", forbiddenWorkflowWord.FindString(text))
	}
	allowedActions := map[string]bool{
		"actions/checkout@11d5960a326750d5838078e36cf38b85af677262": true,
		"actions/setup-go@40f1582b2485089dde7abd97c1529aa768e1baff": true,
	}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "uses:") && !strings.HasPrefix(line, "- uses:") {
			continue
		}
		spec := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(line, "- "), "uses:"))
		if !allowedActions[spec] {
			return fmt.Errorf("ci.yml uses unapproved action %q", spec)
		}
	}
	for _, required := range []string{"go run ./tools/requiredci -check", "CGO_ENABLED=0 go build ./...", "-run corpus", "-run algorithm", "-run dex", "-run contract"} {
		if strings.Count(text, required) != 1 {
			return fmt.Errorf("ci.yml must contain exactly one %q", required)
		}
	}
	if strings.Contains(text, "go test ./...") {
		return errors.New("ci.yml may not bypass the committed test inventory")
	}
	return nil
}

func listTests(root, pkg string) ([]string, error) {
	goPath, err := exec.LookPath("go")
	if err != nil {
		return nil, err
	}
	command := exec.Command(goPath, "test", pkg, "-list", "^(Test|Fuzz)")
	command.Dir = root
	command.Env = sanitizedEnvironment("")
	output, err := command.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("list %s: %w\n%s", pkg, err, output)
	}
	var tests []string
	for _, line := range strings.Split(string(output), "\n") {
		if strings.HasPrefix(line, "Test") || strings.HasPrefix(line, "Fuzz") {
			tests = append(tests, line)
		}
	}
	sort.Strings(tests)
	return tests, nil
}

func selectedTests(item suite, all []string) ([]string, error) {
	known := make(map[string]bool, len(all))
	for _, name := range all {
		known[name] = true
	}
	if len(item.Include) > 0 {
		for _, name := range item.Include {
			if !known[name] {
				return nil, fmt.Errorf("%s includes missing test %s", item.Package, name)
			}
		}
		return append([]string(nil), item.Include...), nil
	}
	excluded := map[string]bool{}
	for _, name := range item.Exclude {
		if !known[name] {
			return nil, fmt.Errorf("%s excludes missing test %s", item.Package, name)
		}
		excluded[name] = true
	}
	selected := make([]string, 0, len(all)-len(excluded))
	for _, name := range all {
		if !excluded[name] {
			selected = append(selected, name)
		}
	}
	if len(selected) == 0 {
		return nil, fmt.Errorf("%s selects no required tests", item.Package)
	}
	return selected, nil
}

func testHash(tests []string) string {
	sum := sha256.Sum256([]byte(strings.Join(tests, "\n") + "\n"))
	return hex.EncodeToString(sum[:])
}

type testEvent struct {
	Action string
	Test   string
}

func runSuites(root, group string) error {
	goPath, err := exec.LookPath("go")
	if err != nil {
		return err
	}
	emptyPath, err := os.MkdirTemp("", "javajive-required-path-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(emptyPath)
	work, err := os.MkdirTemp("", "javajive-required-work-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	rows, err := suitesForGroup(group)
	if err != nil {
		return err
	}
	prepared := make([]preparedSuite, 0, len(rows))
	for _, item := range rows {
		all, err := listTestsCached(root, item.Package)
		if err != nil {
			return err
		}
		tests, err := selectedTests(item, all)
		if err != nil {
			return err
		}
		parts := make([]string, len(tests))
		for index, name := range tests {
			parts[index] = regexp.QuoteMeta(name)
		}
		prepared = append(prepared, preparedSuite{
			item:     item,
			tests:    tests,
			selector: "^(" + strings.Join(parts, "|") + ")$",
		})
	}
	raceGroup := group == "algorithm" || group == "dex"
	if raceGroup {
		for index := range prepared {
			prepared[index].binary = filepath.Join(work, fmt.Sprintf("suite-%d.test", index))
			if group == "dex" {
				prepared[index].profile = filepath.Join(work, fmt.Sprintf("coverage-%d.out", index))
				// The external multidex APK test spends most of its time under
				// instrumentation. Race and coverage are independent checks:
				// run the same suite as a race-only binary and a coverage-only
				// binary concurrently, and merge only the latter profile.
				if prepared[index].item.Package == "./inspect" {
					prepared[index].coverageBinary = filepath.Join(work, fmt.Sprintf("suite-%d-cover.test", index))
				}
			}
		}
		fmt.Printf("required CI: compiling %d suites for %s\n", len(prepared), group)
		if err := compileSuites(goPath, root, prepared, group); err != nil {
			return err
		}
	}
	if err := runPreparedSuites(goPath, root, emptyPath, raceGroup, prepared); err != nil {
		return err
	}
	if group == "dex" {
		profiles := make([]string, 0, len(prepared))
		for _, run := range prepared {
			if run.profile != "" {
				profiles = append(profiles, run.profile)
			}
		}
		if err := checkCoverage(root, goPath, profiles); err != nil {
			return err
		}
	}
	return nil
}

type suiteRunResult struct {
	output []byte
	err    error
	ran    bool
}

// maxRunWorkers runs independent package test processes concurrently. Test
// binaries are separate processes and the suites use no shared ports or
// process-global state. Four workers fit the four-vCPU public runners; the
// effective count is capped by GOMAXPROCS so a two-vCPU private runner keeps
// its old behaviour. Each binary still has a five-minute timeout.
const maxRunWorkers = 4

func boundedWorkers(limit, jobs int) int {
	workers := limit
	if procs := runtime.GOMAXPROCS(0); workers > procs {
		workers = procs
	}
	if jobs < workers {
		workers = jobs
	}
	if workers < 1 {
		workers = 1
	}
	return workers
}

func runPreparedSuites(goPath, root, emptyPath string, raceGroup bool, prepared []preparedSuite) error {
	results := make([]suiteRunResult, len(prepared))
	if len(prepared) > 0 {
		workers := boundedWorkers(maxRunWorkers, len(prepared))
		fmt.Printf("required CI: running %d suites (%d at a time)\n", len(prepared), workers)
		jobs := make(chan int)
		stop := make(chan struct{})
		var stopOnce sync.Once
		var wait sync.WaitGroup
		for worker := 0; worker < workers; worker++ {
			wait.Add(1)
			go func() {
				defer wait.Done()
				for index := range jobs {
					select {
					case <-stop:
						continue
					default:
					}
					result := executePreparedSuite(goPath, root, emptyPath, raceGroup, prepared[index])
					results[index] = result
					if result.err != nil {
						stopOnce.Do(func() { close(stop) })
					}
				}
			}()
		}
	dispatch:
		for index := range prepared {
			select {
			case <-stop:
				break dispatch
			case jobs <- index:
			}
		}
		close(jobs)
		wait.Wait()
	}
	for _, result := range results {
		if !result.ran {
			continue
		}
		_, _ = os.Stdout.Write(result.output)
		if result.err != nil {
			return result.err
		}
	}
	return nil
}

func executePreparedSuite(goPath, root, emptyPath string, raceGroup bool, run preparedSuite) suiteRunResult {
	item := run.item
	if raceGroup {
		if run.coverageBinary != "" {
			return executeSplitSuite(goPath, root, emptyPath, run)
		}
		output, runErr := runTest2JSON(goPath, root, emptyPath, run, run.binary, run.profile)
		result := suiteRunResult{output: output, ran: true}
		if err := verifyEvents(item.Package, run.tests, output); err != nil {
			result.err = err
			return result
		}
		if runErr != nil {
			result.err = fmt.Errorf("%s failed: %w", item.Package, runErr)
		}
		return result
	}
	command := exec.Command(goPath, "test", "-json", "-count=1", "-timeout=5m", "-run", run.selector, item.Package)
	command.Dir = root
	command.Env = sanitizedEnvironment(emptyPath)
	output, runErr := command.CombinedOutput()
	result := suiteRunResult{output: output, ran: true}
	if err := verifyEvents(item.Package, run.tests, output); err != nil {
		result.err = err
		return result
	}
	if runErr != nil {
		result.err = fmt.Errorf("%s failed: %w", item.Package, runErr)
	}
	return result
}

// executeSplitSuite runs the race-only and coverage-only binaries for one
// suite concurrently. Both must pass the full sealed selector; only the
// coverage binary publishes a profile.
func executeSplitSuite(goPath, root, emptyPath string, run preparedSuite) suiteRunResult {
	var raceOutput, coverOutput []byte
	var raceErr, coverErr error
	var wait sync.WaitGroup
	wait.Add(2)
	go func() {
		defer wait.Done()
		raceOutput, raceErr = runTest2JSON(goPath, root, emptyPath, run, run.binary, "")
	}()
	go func() {
		defer wait.Done()
		coverOutput, coverErr = runTest2JSON(goPath, root, emptyPath, run, run.coverageBinary, run.profile)
	}()
	wait.Wait()
	output := make([]byte, 0, len(raceOutput)+len(coverOutput))
	output = append(output, raceOutput...)
	output = append(output, coverOutput...)
	result := suiteRunResult{output: output, ran: true}
	if err := verifyEvents(run.item.Package, run.tests, raceOutput); err != nil {
		result.err = err
		return result
	}
	if err := verifyEvents(run.item.Package, run.tests, coverOutput); err != nil {
		result.err = err
		return result
	}
	if raceErr != nil {
		result.err = fmt.Errorf("%s race run failed: %w", run.item.Package, raceErr)
		return result
	}
	if coverErr != nil {
		result.err = fmt.Errorf("%s coverage run failed: %w", run.item.Package, coverErr)
	}
	return result
}

func runTest2JSON(goPath, root, emptyPath string, run preparedSuite, binary, profile string) ([]byte, error) {
	args := []string{"tool", "test2json", "-t", "-p", run.item.Package, binary,
		"-test.v=test2json", "-test.count=1", "-test.timeout=5m", "-test.run=" + run.selector}
	if profile != "" {
		args = append(args, "-test.coverprofile="+profile)
	}
	command := exec.Command(goPath, args...)
	command.Dir = filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(run.item.Package, "./")))
	command.Env = sanitizedEnvironment(emptyPath)
	return command.CombinedOutput()
}

type preparedSuite struct {
	item           suite
	tests          []string
	selector       string
	binary         string
	coverageBinary string
	profile        string
}

// maxCompileWorkers bounds concurrent `go test -c` processes. Compilation is
// independent of test execution, and two workers overlap the race/coverage
// link work without competing with the test process pool.
const maxCompileWorkers = 2

func compileSuites(goPath, root string, prepared []preparedSuite, group string) error {
	workers := boundedWorkers(maxCompileWorkers, len(prepared))
	jobs := make(chan int)
	errs := make([]error, len(prepared))
	var wait sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for index := range jobs {
				run := prepared[index]
				args := []string{"test", "-c", "-race", "-o", run.binary}
				if group == "dex" && run.coverageBinary == "" {
					args = append(args, "-covermode=atomic", "-coverpkg=./dex2jar/...,./internal/dexparser")
				}
				args = append(args, run.item.Package)
				if err := compileOne(goPath, root, run.item.Package, args); err != nil {
					errs[index] = err
					continue
				}
				if run.coverageBinary != "" {
					args = []string{"test", "-c", "-covermode=atomic", "-coverpkg=./dex2jar/...,./internal/dexparser", "-o", run.coverageBinary, run.item.Package}
					if err := compileOne(goPath, root, run.item.Package+" (coverage)", args); err != nil {
						errs[index] = err
					}
				}
			}
		}()
	}
	for index := range prepared {
		jobs <- index
	}
	close(jobs)
	wait.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func compileOne(goPath, root, label string, args []string) error {
	command := exec.Command(goPath, args...)
	command.Dir = root
	command.Env = compileEnvironment()
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("compile %s: %w\n%s", label, err, output)
	}
	return nil
}

func verifyEvents(pkg string, expected []string, output []byte) error {
	terminal := map[string]string{}
	scanner := bufio.NewScanner(bytes.NewReader(output))
	buffer := make([]byte, 64<<10)
	scanner.Buffer(buffer, 4<<20)
	for scanner.Scan() {
		var event testEvent
		if json.Unmarshal(scanner.Bytes(), &event) != nil || event.Test == "" {
			continue
		}
		if event.Action != "pass" && event.Action != "fail" && event.Action != "skip" {
			continue
		}
		if event.Action != "pass" {
			return fmt.Errorf("%s required test %s ended with %s", pkg, event.Test, event.Action)
		}
		if !strings.Contains(event.Test, "/") {
			if previous := terminal[event.Test]; previous != "" {
				return fmt.Errorf("%s test %s has duplicate terminal events", pkg, event.Test)
			}
			terminal[event.Test] = event.Action
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("%s: decode go test output: %w", pkg, err)
	}
	for _, name := range expected {
		if terminal[name] != "pass" {
			return fmt.Errorf("%s required test %s did not pass", pkg, name)
		}
	}
	if len(terminal) != len(expected) {
		return fmt.Errorf("%s terminal inventory mismatch: got %d, want %d", pkg, len(terminal), len(expected))
	}
	return nil
}

type coverageBaseline struct {
	Module               string                   `json:"module"`
	Total                coverageCount            `json:"total"`
	Packages             map[string]coverageCount `json:"packages"`
	ZeroCoveredFunctions []string                 `json:"zero_covered_functions"`
}

type coverageCount struct {
	Covered    int `json:"covered"`
	Statements int `json:"statements"`
}

type coverageBlock struct {
	Statements int
	Count      int64
}

func checkCoverage(root, goPath string, profiles []string) error {
	baselinePath := filepath.Join(root, "dex2jar", "coverage_baseline.json")
	data, err := os.ReadFile(baselinePath)
	if err != nil {
		return err
	}
	var baseline coverageBaseline
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&baseline); err != nil {
		return fmt.Errorf("decode coverage baseline: %w", err)
	}
	blocks := map[string]coverageBlock{}
	for _, profile := range profiles {
		profileData, err := os.ReadFile(profile)
		if err != nil {
			return fmt.Errorf("read coverage profile %s: %w", profile, err)
		}
		lines := strings.Split(strings.TrimSpace(string(profileData)), "\n")
		if len(lines) == 0 || lines[0] != "mode: atomic" {
			return fmt.Errorf("coverage profile %s has invalid mode", profile)
		}
		for lineNumber, line := range lines[1:] {
			fields := strings.Fields(line)
			if len(fields) != 3 {
				return fmt.Errorf("coverage profile %s line %d is malformed", profile, lineNumber+2)
			}
			statements, statErr := strconv.Atoi(fields[1])
			count, countErr := strconv.ParseInt(fields[2], 10, 64)
			if statErr != nil || countErr != nil || statements < 0 || count < 0 {
				return fmt.Errorf("coverage profile %s line %d has invalid counts", profile, lineNumber+2)
			}
			block := blocks[fields[0]]
			if block.Statements != 0 && block.Statements != statements {
				return fmt.Errorf("coverage block %s changed statement count", fields[0])
			}
			block.Statements = statements
			if count > block.Count {
				block.Count = count
			}
			blocks[fields[0]] = block
		}
	}
	actual := map[string]coverageCount{}
	prefix := baseline.Module + "/"
	for location, block := range blocks {
		filename := strings.SplitN(location, ":", 2)[0]
		if !strings.HasPrefix(filename, prefix) {
			return fmt.Errorf("coverage file is outside module: %s", filename)
		}
		pkg := filename[:strings.LastIndex(filename, "/")]
		value := actual[pkg]
		value.Statements += block.Statements
		if block.Count != 0 {
			value.Covered += block.Statements
		}
		actual[pkg] = value
	}
	for pkg, want := range baseline.Packages {
		got, ok := actual[pkg]
		if !ok {
			return fmt.Errorf("missing package coverage: %s", pkg)
		}
		if !ratioAtLeast(got, want) {
			return fmt.Errorf("coverage regression %s: %d/%d < %d/%d", pkg, got.Covered, got.Statements, want.Covered, want.Statements)
		}
	}
	for pkg := range actual {
		if _, ok := baseline.Packages[pkg]; !ok {
			return fmt.Errorf("unbaselined package coverage: %s", pkg)
		}
	}
	total := coverageCount{}
	for _, value := range actual {
		total.Covered += value.Covered
		total.Statements += value.Statements
	}
	if !ratioAtLeast(total, baseline.Total) {
		return fmt.Errorf("total coverage regression: %d/%d < %d/%d", total.Covered, total.Statements, baseline.Total.Covered, baseline.Total.Statements)
	}
	merged := filepath.Join(filepath.Dir(profiles[0]), "coverage-merged.out")
	if err := writeCoverageProfile(merged, blocks); err != nil {
		return err
	}
	command := exec.Command(goPath, "tool", "cover", "-func="+merged)
	command.Dir = root
	command.Env = compileEnvironment()
	output, err := command.CombinedOutput()
	if err != nil {
		return fmt.Errorf("inspect coverage functions: %w\n%s", err, output)
	}
	allowed := map[string]bool{}
	for _, name := range baseline.ZeroCoveredFunctions {
		allowed[name] = true
	}
	for _, line := range strings.Split(string(output), "\n") {
		if !strings.Contains(line, "\t0.0%") || strings.HasPrefix(line, "total:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 3 {
			return fmt.Errorf("unrecognized coverage function line %q", line)
		}
		fileAndLine := fields[0]
		goEnd := strings.Index(fileAndLine, ".go:")
		if goEnd < 0 {
			return fmt.Errorf("unrecognized coverage location %q", fileAndLine)
		}
		filename := fileAndLine[:goEnd+len(".go")]
		if !strings.HasPrefix(filename, prefix) {
			return fmt.Errorf("coverage function is outside module: %s", filename)
		}
		identity := strings.TrimPrefix(filename, prefix) + ":" + fields[1]
		if !allowed[identity] {
			return fmt.Errorf("new 0%%-covered function: %s", identity)
		}
	}
	fmt.Printf("required CI: DEX coverage %d/%d statements\n", total.Covered, total.Statements)
	return nil
}

func ratioAtLeast(actual, baseline coverageCount) bool {
	if actual.Statements == 0 || baseline.Statements == 0 {
		return actual.Statements == baseline.Statements
	}
	return actual.Covered*baseline.Statements >= baseline.Covered*actual.Statements
}

func writeCoverageProfile(path string, blocks map[string]coverageBlock) error {
	keys := make([]string, 0, len(blocks))
	for key := range blocks {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var output strings.Builder
	output.WriteString("mode: atomic\n")
	for _, key := range keys {
		block := blocks[key]
		fmt.Fprintf(&output, "%s %d %d\n", key, block.Statements, block.Count)
	}
	return os.WriteFile(path, []byte(output.String()), 0o600)
}

func compileEnvironment() []string {
	forbiddenPrefixes := []string{"JAVA_HOME=", "JDK_HOME=", "JRE_HOME=", "PYTHONHOME=", "PYTHONPATH="}
	result := make([]string, 0, len(os.Environ())+2)
	for _, value := range os.Environ() {
		drop := false
		for _, prefix := range forbiddenPrefixes {
			if strings.HasPrefix(value, prefix) {
				drop = true
				break
			}
		}
		if !drop {
			result = append(result, value)
		}
	}
	return append(result, "CGO_ENABLED=1", "GOTOOLCHAIN=local")
}

func sanitizedEnvironment(path string) []string {
	forbiddenPrefixes := []string{"JAVA_HOME=", "JDK_HOME=", "JRE_HOME=", "PYTHONHOME=", "PYTHONPATH=", "PATH="}
	result := make([]string, 0, len(os.Environ())+3)
	for _, value := range os.Environ() {
		drop := false
		for _, prefix := range forbiddenPrefixes {
			if strings.HasPrefix(value, prefix) {
				drop = true
				break
			}
		}
		if !drop {
			result = append(result, value)
		}
	}
	if path != "" {
		result = append(result, "PATH="+path)
	}
	return append(result, "CGO_ENABLED=0", "GOTOOLCHAIN=local")
}
