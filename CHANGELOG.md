# Changelog

## v1.4.4 — 2027-01-01

**v1.4.4 maintenance, convergence & performance release (Rounds 23–30 Pure-GitHub Long-Tail Convergence to 624 Artifacts / 2.73M+ Classes / 160 Runtime Oracles incl. 26 Android APK E2E, JLS `super.<field>` / ECJ / Pre-Java-6 `jsr` / Forward-Region / Generic Constructor Recovery & Constant-Pool / Opcode / Loop CSR Slab Performance Overhaul)** — pure-Go Java & Android decompilation and bytecode toolkit (`CGO_ENABLED=0`, zero assembly, zero `JDEC_*` tokens, zero `sourceRewrite` text/regex patches, zero third-party library/app names in non-test `.go` files). All existing public Go APIs (`package javajive`, `package yserx`) and CLI flags remain 100% backward-compatible with `v1.0.0`–`v1.4.3`.

- **CFG, Exception-Table, ECJ & Pre-Java-6 `jsr`/`ret` Soundness (`classparser/decompiler/`, PR #54)**
  - **Forward-region & sibling rewrite-order invariance (`forward_region.go`, `forward_structured_entry.go`, `try_rewriter.go`)**: extended `closedForwardRegionWithSiblingExits` to handle strictly dominated reducible natural loops, raw typed `MiddleTryStart` nodes/exits, and ECJ return-hole forward regions, eliminating dominator-tree sibling rewrite-order regressions across multi-DEX APKs and JARs.
  - **ECJ & pre-Java-6 `jsr`/`ret` `try`/`catch`/`finally` recovery (`try_rewriter.go`, `try_finally_fallthrough_tail.go`, `try_finally_flag_binding.go`, `try_finally_nested_cleanup.go`, `jsr_inline.go`)**: handled ECJ non-terminating sole `catch(Throwable)` handlers merging at shared normal cleanup tails (`handlerCollectedNormalFrontier`), allowed single nested `TryCatchStatement` prefixes in `factorFinallyFallthroughTail`, supported nested typed `try-catch` blocks inside duplicated `finally` sequences and split-slot flag bindings, and stopped pre-Java-6 `jsr` catch-any intervals before inlined subroutine bodies while pruning vacuous single-`astore` self-handlers.
  - **Stack-phi & DEX lowering soundness (`switch_stack_phi.go`, `code_analyser.go`, `dex2jar/lower/method.go`)**: added forced Pass-1 loop-backedge & inner-try stack-phi lowering, order-independent boolean stack-phi joins, side-effect allocation statements for un-duplicated `NEW`+`INVOKESPECIAL <init>`, and `dex2jar` `invokespecial` receiver checkcast soundness (0 `VerifyError` across 29 additional multi-DEX APKs).
- **JLS `super.<field>` Hiding, Generic Constructors, Kotlin K2 & Archive Symmetry (`classparser/`, `classparser/decompiler/core/`, PR #54)**
  - **JLS §15.11.2 + §6.6.2.1 `super.<field>` selection (`fieldbinding/selection.go`, `values/field_selection_binding.go`)**: added `fieldbinding.SuperSelection` proving `super.<field>` across cross-package `protected` and shadowed superclass fields (plus `RetainUnprovedSource` external-superclass hiding recovery).
  - **Generic constructor pack/prefix helpers & pre-`super` control flow (`constructor_pack_carrier.go`, `constructor_retain_prefix.go`, `checked_escape.go`)**: propagated class formal type parameters (`staticHelperTypeParamsClause`) onto static constructor pack/prefix helpers, supported `synchronized`/`try-catch`/labeled blocks in retained pre-`super` prefixes, recovered omitted `super()` across straight-line register prologues, and canonicalized `this`-alias constructor delegates.
  - **Java 17–21 generics, enums & archive cap symmetry (`dumper.go`, `retained_generic_bridges.go`, `methodref_receiver_type.go`, `jar_parsed_cache.go`)**: unified the 2 MiB outer/inner archive admission cap with negative caching & compact `ownerSummary`, prevented generic type-parameter injection on `ACC_ENUM`/`ACC_ANNOTATION` headers, supported varargs enum bodies & `LabeledBlockStatement` assertion projection, and fixed mangled binary class names and retained bridged/deserialized lambdas.
- **`pprof`-driven Stage B allocation & throughput optimizations (pure Go, `0` `unsafe`, PR #54)**
  - **Single-slab `constantPoolArena` + zero-alloc `unitsMatchDisplay` (`cosntant_info.go`, `cp_utf8.go`, `class_parser.go`)**: batched per-entry constant-pool structs and pure-ASCII UTF-8 backing slabs (`cap == len`) per classfile — **cutting total heap object allocations by `-48.1%` (`80.31M → 41.69M` objects)** on 400-class APK profiles and **cutting full 3-APK Stage B wall time across 79,507 classes by `-21.9%` (`1,116.55s → 872.00s`, peak RSS `-18.5%` on 29K-class `safehabits`)**.
  - **Single-slab `decodeOpcodes`, zero-map `MethodSigLookup`, loop CSR & giant-class indexing (`code_analyser.go`, `op_factory.go`, `types/generic.go`, `loop_rewriter.go`, `switch_rewriter.go`, `member_ledger.go`, `ssabuild/`, `ssalower/`)**: pre-counted single-slab `OpCode` + operand arena (`decodeOpcodes` `-30.8%` allocs, overflow slabs `91 MB → 0`), zero-map generic hierarchy `MethodSigLookup` (`114 MB → 0`), flat reusable CSR buffers in `loop_rewriter.go` (`-4.9%` to `-46.6%` allocs), O(K) switch case-exit summaries, `member_ledger` pre-indexing (`2.5×` giant-class speedup), and SSA/coalesce scratch pooling.
- **8 consecutive pure-GitHub long-tail validation rounds (Rounds 23–30, `+109` new artifacts / `+548,294` classes / `+31` runtime oracles)**
  - Expanded canonical validation ledger (`docs/validation/tested-artifacts.json`) from `515 → 624` verified production artifacts (`174` real Android APKs [`2.37M+` classes], `446` JARs, `3` AARs, `1` JDK 21 JImage across `616` unique families), **`2,733,277` verified classes/files**, **`160 / 160` byte-identical differential runtime oracles** (`134` JARs + **`26` full Android APK E2E oracles**, adding `DCScanner`, `bag`, `Madhumangal`, `SaveTools`, `AutoTools`, `create_pdf`, `prempoddar-oaf`, and `SafeHabits` plus 23 unseen JARs incl. `kanzi`, `jbbp`, `dampcake-bencode`, `nayuki-flac`, `gorilla-tsc`, `twitter-hpack`, `brics-automaton`, `javaewah`, `paguro`, `super-csv`, `mug`), **`0` panics / `0` `VerifyError` / `0` `ClassFormatError` / `0` `javac` syntax errors**; achieved **3 consecutive `0`-stub JAR rounds (R28–R30: 30 JARs / 5,415 classes)** and lowered multi-DEX APK stub rate to **`0.328%`** (99.67% recovery).
- **Verification**: `gofmt -l`, `go vet ./...`, dual `CGO_ENABLED=0` builds (`default` & `-tags javajive_full_jdk`), `go run ./tools/requiredci -check` + `contract`/`dex`/`corpus`/`algorithm`, `-race` across modified packages, and all 5 GitHub Actions CI checks — all green.


## v1.4.3 — 2026-12-25

**v1.4.3 maintenance & hardening release (Rounds 13–22 Pure-GitHub Long-Tail Convergence to 515 Artifacts / 2.18M+ Classes / 129 Runtime Oracles incl. 18 Android APK E2E, Register-VM / Kotlin Decompilation Recovery, Non-Static Inner-Class Inlining Fix & SSA/Cache Optimizations)** — pure-Go Java & Android decompilation and bytecode toolkit (`CGO_ENABLED=0`, zero assembly, zero `JDEC_*` tokens, zero `sourceRewrite` text/regex patches, zero third-party library/app names in non-test `.go` files). All existing public Go APIs (`package javajive`, `package yserx`) and CLI flags remain 100% backward-compatible with `v1.0.0`–`v1.4.2`.

- **Register-VM / Kotlin bytecode recovery & DEX/R8 semantic hardening (`classparser/decompiler/`, PR #52)**
  - Recovered register-VM allocation/constructor chains, `monitorenter`/`monitorexit` original monitor scopes (`original_monitor.go`), cross-class JDK exception LUB hierarchies (`crossclass_lub.go`, `hierarchy.go`), and fixed `PerSite` `checkcast`/move-web lowering hazards (`structuring_evidence.go`, `code_analyser.go`, `forward_region.go`, `irreducible_dispatch.go`).
  - Fixed P0 D8/DEX shadowed-outer `try`/`catch` nesting inversion (`restoreInvertedOuterTry`, `exception_handler_layers.go`), P0 reference-stack lifetime hazards (`stack_lifetime.go`, `phi_constraints.go`), P0 `iinc` `PerSite` & loop structured-`if` / switch `sharedTail` / `IfRewriter` exit-drop / `HideNext` break-retargeting CFG bugs, and P0/P1 multi-catch terminal `try` boundaries (`try_typed_boundary.go`) + Java 9+ `StringConcatFactory` `OriginPC` tracking (`t18_concat.go`, `try_finally.go`).
- **Java 14–21 generics, lambdas, pattern switches & inner-class inlining (`classparser/`, PR #50, PR #51, PR #52)**
  - Marked inlined non-static inner classes with explicit outer-instance capture as `static` (`inline_unit_members.go`, PR #51, also included in the `v1.4.2` tag).
  - Supported Java 21 JEP 441 `String`/`Integer` constant labels in `SwitchBootstraps.typeSwitch`, guarded nested record deconstruction (`t21_deconstruction.go`), JSpecify `TYPE_USE` erased bridge annotations (`t08_type_annotations.go`), Java 11–21 `NestHost`/`NestMembers` anonymous forest fallback, and Java 14+ switch-expression joins inside catch handlers.
  - Guarded `SourceGenericInvocationBound` calls against cloning in erased-result/input planners (eliminating stubs in both Standard & strict `Precision` modes) and added `RetainUnprovedSource`-gated generic/method-ref bridges (`retained_generic_bridges.go`, `methodref_erased_receiver.go`, `erased_return_cast.go`, `lambda_forwarding_retained.go`, `generic_method_targets.go`, `instanceof_source.go`) covering supertype parameterized `this` receivers, static generic overload disambiguation, partially-erased functional args & fixed-`Object` subtypes (e.g. `Properties → Map`), `Object` sentinel receiver erasure, bounded zero-arg factories, and erased static factory returns.
- **`pprof`-verified Stage B & archive optimizations (byte-identical `diff -rq == 0`, PR #50 & PR #52)**
  - **SSA & dominators**: slot-by-slot CSR + epoch-stamped reusable block arrays + DSU reclamation in `destinationBindings` (`alloc_space` `2.75 GB → 0.48 GB` `-82.5%`, CPU `3.09×`), immutable `LocalsGen` + O(1) dedup in `registryForWithCounter` (`2.90×` CPU), DAG post-order collapse, `DominateIndex` (`1.07×`), and `ScanBytecode` allocation reduction.
  - **Parsing, generics & archive I/O**: zero-alloc `skipSigType`/`HasClassFormalTypeParams`, `SlashToDot` JDK fast path, lazy `signatureReferences` (`1.30×` generic-heavy JAR speedup, `-21.9%` allocs), decoupled `JarFS` sibling caches (`jar_parsed_cache.go`), slimmed `readonly_opcode_cache.go`, and pooled `flate.Reader` in `internal/zipx/register.go`.
- **10 consecutive pure-GitHub long-tail validation rounds (Rounds 13–22, `+136` new artifacts / `+580,324` classes / `+57` runtime oracles)**
  - Expanded canonical validation ledger (`docs/validation/tested-artifacts.json`) from `379 → 515` verified production artifacts (`145` real Android APKs, `366` JARs, `3` AARs, `1` JDK 21 JImage across `507` unique families), **`2,184,983` verified classes/files**, **`129 / 129` byte-identical differential runtime oracles** (`111` JARs + **`18` full Android APK E2E oracles**, adding `Dialer-FP4`, `EtchDroid`, `Solid Explorer`, `ShosetsuPreview`, `YTDLnis`, `XDA Labs`, `andOTP`, `nissanconnect`, `Noor`, and `Quickoffice` plus 47 unseen JARs), **`0` panics / `0` `VerifyError` / `0` `ClassFormatError` / `0` `javac` syntax errors**.
- **Verification**: `gofmt -l`, `go vet ./...`, dual `CGO_ENABLED=0` builds (`default` & `-tags javajive_full_jdk`), `go run ./tools/requiredci -check` + `contract`/`dex`/`corpus`/`algorithm`, `-race` across modified packages, and all 5 GitHub Actions CI checks — all green.


## v1.4.1 — 2026-12-15

**v1.4.1 maintenance & performance release (Stage B RSS Memory Overhaul `-69%` to `-72%` Peak RSS, Rounds 11–12 GitHub-Only Hardening to 379 Artifacts / 1.60M Classes / 72 Oracles, Java 22–24 Classfile Support & Same-Unit Inner-Class Inlining)** — pure-Go Java & Android decompilation and bytecode toolkit (`CGO_ENABLED=0`, zero assembly, zero `JDEC_*` tokens, zero `sourceRewrite` text/regex patches, zero third-party library/app names in non-test `.go` files). All existing public Go APIs (`package javajive`, `package yserx`) and CLI flags remain 100% backward-compatible with `v1.0.0`–`v1.4.0`.

- **Stage B RSS memory & cross-class determinism overhaul (`classparser/`, `classparser/decompiler/`, PR #48)**
  - **Eliminated `ssabuild.Build` `frontier.high` retained-slice leak & switched to deterministic RPO min-heap worklist (`ssabuild/retained.go`, `ssabuild/solver.go`)**: immediately deletes freed `*Origin` backing pointers from `frontier.high` when refcount drops to 0 (with amortized orphan sweep and post-loop clear) so fixpoint overwrites no longer pin dead `[]Origin` slices (`134.8 MB` live leak eliminated on a single 233-local 10 KB `.class`); switched default worklist (`!opt.LIFO && !opt.Shuffle`) to deterministic Reverse Postorder min-heap, cutting redundant diamond/loop re-evaluations.
  - **Staged SSA pipeline release & dense `destinationBindings` (`decompiler/ssa_driver.go`)**: releases `low`, `co`, `ts`, `fn.Blocks`, per-instruction `Before`/`BeforeOrigins`/`Uses`/`Results`, and `fn.EdgeStates` payloads before `destinationBindings` runs, and widens pointer-free dense `inputDense` (`[]int32`) cap (`262,144 → 2,097,152`).
  - **Heap-weighted `JarFS` parsed cache, shared missing sentinel, full `Close()` cleanup & slimmed global opcode cache (`jar_parsed_cache.go`, `native_member_archive.go`, `fs.go`, `readonly_opcode_cache.go`)**: accounts real Go heap footprint (`estimatedParsedClassBytes`, `32 MiB` cache / `1 MiB` entry cap) instead of raw `.class` length; removes cold one-pass scan pollution from `originalMemberIndex`; uses a shared read-only `missingArchiveClassEntry` sentinel; releases `nativeMembersIndex`, `desugaredCandidates` (Go 1.22-compatible `clearSyncMap`), `jarReleaseSelection`, and `source*` authorities on `JarFS.Close()`; slims global `readOnlyOpcodeCache` (`256/16 → 64/4`, `32K → 8K`).
  - **Fixed cross-class sibling constructor signature import-leak / cache-order nondeterminism (`classparser/dumper.go`)**: `buildSiblingClassSig` now passes `nil` instead of caller's `c.FuncCtx` to `types.ParseMethodSignatureFull` when counting constructor signature parameters, preventing sibling bound types from leaking into caller imports on cache misses.
  - **Verified `CGO_ENABLED=0` CLI A/B across 40,209 real classes (`diff -rq == 0` byte-identical)**:
    - `TwidereX.jar` (16,661 classes, 30.9 MB Stage A JAR): **peak RSS `1,793.41 MB → 507.63 MB` (`-71.7%` / `3.53×` lower)**, **peak live `inuse_space` `701.14 MB → 169.62 MB` (`-75.8%` / `4.13×`)**, **end post-GC heap `83.05 MB → 19.8 MB` (`-76.2%` / `4.19×`)**, **wall time `171.24s → 154.60s` (`1.11×`)**.
    - `smarttube.jar` (23,481 classes, 67.2 MB Stage A JAR): **peak RSS `2,073.44 MB → 637.75 MB` (`-69.2%` / `3.25×` lower, `-1.40 GiB`)**.
    - Single pathological 233-local serializer class: **peak `HeapAlloc` `571.6 MB → 108.5 MB` (`-81.0%` / `5.27×`)**, **`TotalAlloc` `934.8 MB → 87.0 MB` (`-90.7%`)**, **wall `2.01s → 0.61–0.81s` (`2.5–3.3×`)**.
- **Rounds 11–12 GitHub-only long-tail hardening (`+29` unseen artifacts, 10 P0/P1 fixes & 8 P2 Stage B opts, PR #48)**
  - **P0/P1 correctness fixes**: fixed silent `aconst_null → "null"` string corruption when `JavaLiteral` narrows in-place to `java.lang.String` (3,961 sites eliminated across 4 production APKs); fixed Java 14+ switch-expression silent arm drops on nested `if/else` arms (`ifNodesFormSingleDecisionTree`) and sub-int/boolean literal joins (`joinStackPhiTypes`); fixed JLS §14.8 discarded array-creation syntax error (`anewarray; pop`); fixed ternary branch overflow, retry receiver typing, `for`-statement synchronized prefixes without monitor leaks, non-static guard & interior `checkcast` short-circuit returns, parameterized raw-type method-ref/lambda retention, nested conditional `finally` rethrow stripping & scoped internal switch coverage, and JDK functional interface return-position / static generic factory receiver planning.
  - **P2 Stage B optimizations**: in-place `Build`-owned phi-copy rewrite, `overwriteEpoch` shared-locals fast path in `registryForWithCounter`, reusable epoch-stamped BFS scratch in `singleUseStoreReachesOtherLoad`, zero-alloc cycle-safe stack visited set in `NodeRoute`, and `t26_graph_cache` graph walk reuse.
  - **Expanded canonical validation ledger (`docs/validation/tested-artifacts.json`)**: **379 verified production artifacts** (`106` Android APKs, `269` JARs, `3` AARs, `1` JDK 21 JImage) across **371 unique families**, **`1,604,659` verified classes/files**, **`72 / 72` byte-identical differential runtime oracles** (adding 16 new rebuilt-only oracles incl. `dev-mccue-json`, `luaj-core`, `yamlbeans`, `json-java`, `automaton`, `ed25519`, `exp4j`, `jchardet`, `jcommander`, `jmustache`, `jsemver`, `minimal-json`, `parsii`, `qr-code-gen`, plus **2 new Android APK E2E oracles** `SD Maid SE` & `AdAway` → **8 total APK E2E oracles**), **`0` panics / `0` `VerifyError` / `0` `ClassFormatError` / `0` `javac` syntax errors**.
- **Same-unit inner-class inlining, crossing exception diagnostics & Java 22–24 support (`classparser/`, `internal/inputkind/`, PR #46 & PR #47)**
  - Added `DecompileOptions.InlineInnerClasses` (`classparser/inline_unit_members.go`) to resolve `$` inner-class references via `InnerClasses`/`NestMembers` and inline same-compilation-unit nested classes, enums, records, sealed hierarchies, and synthetic enum-switch maps.
  - Added strictly crossing JVM `exception_table` detection with structured `crossing_exception_handlers` diagnostics & partial status reporting, and migrated synthetic expression wrappers to bounded streaming renderers.
  - Added support for **Java 22–24 classfile major versions (`66–68`)** (`classparser/classfile_version.go`) and standalone DEX magic detection (`internal/inputkind/inputkind.go`).
- **Verification**: `gofmt -l`, `go vet ./...`, dual `CGO_ENABLED=0` builds (`default` & `-tags javajive_full_jdk`), `go run ./tools/requiredci -check` + `contract`/`dex`/`corpus`/`algorithm`, `-race` on all modified packages, and all 5 GitHub Actions CI checks — all green.


## v1.4.0 — 2026-12-13

**v1.4.0 GA release (Stage A Streaming Memory Overhaul, 10-Round 1.48M-Class Long-Tail Hardening, 56/56 Runtime Oracles incl. 6 Android APK E2E, Up to 6.92× Speedups & Security/Algorithmic Audit Hardening)** — pure-Go Java & Android decompilation and bytecode toolkit (`CGO_ENABLED=0`, zero assembly, zero `JDEC_*` tokens, zero `sourceRewrite` text/regex patches, zero third-party library/app names in non-test `.go` files). All existing public Go APIs (`package javajive`, `package yserx`) and CLI flags remain 100% backward-compatible with `v1.0.0`–`v1.3.1`.

- **Stage A DEX→JAR streaming memory & allocation overhaul (`dex2jar/`, `dex2jar/input/`, `dex2jar/ir/`, `dex2jar/lower/`, `internal/dexparser/`, `classparser/classfilebuilder/`, PR #40)**
  - Streamed file-based Android containers (`DexFileToJarWithOptions`) through `os.File` (`ParseApplicationReaderAtWithOptions`) with pre-sized `readZipEntry` buffers (`bytes.Buffer.Grow(want + bytes.MinRead)`), eliminating whole-archive `os.ReadFile` and repeated `io.ReadAll` doublings.
  - Added a buffered temporary disk spool (`dex2jar/spool.go`) with progressive `releaseClassCode` cleanup during parallel lowering and explicit AST release (`app = nil`) prior to streaming sorted entries into the atomic `zip.Writer`, plus exact `out.Grow` sizing on the in-memory `writeJar` path, zero-alloc method/entry accounting, fast-path `recoverMinimalDependencies`, and reusable `ir.DecodeInto` + bounded table growth in `dex2jar/r8_init.go`.
  - Added contiguous parser slabs (`codeSlab`/`insnsSlab`/`debugSlab`, per-DEX ASCII string arena), per-DEX offset deduplication for shared `type_list`, `annotation_item`, `annotation_set_item`, `annotation_set_ref_list_item`, and `prefixInfo` pc-to-pc `DebugInfo` streams (with immutable copy-on-filter `translateSystemAnnotations`), small-class map avoidance (`<= 8` annotations), and zero-alloc `shortyMatches` validation.
  - Pooled `classfilebuilder` (`ConstantPool`, `Code`, retained `labelChunk` slabs, compact value-embedded instructions, straight-line `calculateFrames`, `Class.Release()`), `dex2jar/ir` (`Method.Release()`, binary-search CFG without maps, zero-alloc `EffectsAt`), and `dex2jar/lower` (`arena.go`, packed `uint64` bitset `validateDefiniteAssignments`, zero-alloc singleton `descriptorSet`, dense label slices, lazy copy-on-collision `resolvedSlab` in `emitStackMapTable`).
  - Verified on 11-DEX production APK (`myexpenses.apk`, 36 MB APK / 30.0 MB DEX / 34,904 classes) with 2× alternating `CGO_ENABLED=0` CLI A/B: **peak RSS `966.80 MB → 436.01 MB` (`-54.9%`)**, **cumulative `TotalAlloc` `10,347.16 MB → 2,180.40 MB` (`-78.9%`)**, **`Mallocs` `112.46M → 17.33M` (`-84.6%`)**, **peak live `inuse_space` `339.51 MB → 153.48 MB` (`-54.8%`)**, **CLI wall time `27.92s → 16.41s` (`1.70×`)**, **100% byte-identical output JAR (`cmp -s == 0`, 95,050,698 B)**, and **`0` `-Xverify:all` errors across all 34,904 classes**.
- **Long-tail correctness & semantic soundness across 10 cumulative unseen production rounds (`+186` unseen artifacts, PR #40 + PR #43)**
  - **DEX / JVM verifier soundness (`dex2jar/lower/`, `dex2jar/ir/`)**: retargeted cross-package `protected` virtual invokes on subclass receivers to satisfy JVMS §4.10.1.8 (`1 → 0` `VerifyError`); fixed monomorphic `Bits32` companion-slot lowering (`14 → 0` `VerifyError`); fixed `provablyAssignableToKnownPlatformClass` assignability (`1 → 0` `VerifyError`); fixed block-0 loop-header back-edge handling and trailing/explicit-zero static `ConstantValue` materialization.
  - **P0 silent runtime semantic fixes (`classparser/`)**: fixed String literal `"null"` misclassification in `IsNullLiteral` / `IsNullInitialized` and 14 raw `lit.Data == "null"` sites (preventing `"null".equals(x)` from miscompiling to `((String)(null)).equals(x)`); fixed 8 silent control-flow & type-coercion bugs surfaced by standalone `rebuilt-only` differential runtime oracles (`oro`, `univocity-parsers`, `joni`, `ahocorasick`, `lucene-queries`, `compiler`, etc.).
  - **Decompiler syntax, Java 17–21 & full-`javac` compilation soundness (`classparser/`)**: fixed Scala 3 keyword-colliding nested member dot-splitting (`90 → 0` syntax errors), Java 14+ restricted `yield()` call qualification, Java 21 `SwitchBootstraps` pattern switches, record canonical constructor annotations & verified cross-unit canonical record accessors, `RecoverCatchAllFinally` enclosing-loop exits & top-level `FinallyConsumesSharedReturn`, unique static generic varargs `DUP` array inlining for enum constant hoisting, JLS §15.12.2.6 unchecked-conversion return erasure, non-constructor `super.m(..., null)` casts, unbounded-type-var JDK static factories (`CompletableFuture`, `Optional`, `Objects`), parameterized SAM parameter token invariance, inapplicable varargs overload filtering, primitive-to-boxed method-reference adaptation, nested-type double-shortening, stub `throws` preservation, and static enclosing type-var signature guards.
- **Stage B decompiler performance & allocation optimizations (`classparser/`, PR #40 + PR #43)**
  - Optimized `JarFS` Clock eviction (`2.08×`), parser/UTF-8 ASCII fast paths (`jsqlparser-5.4.jar` **`6.92×`**, `-80.7%` allocs), SSA/expression/rewriter hot paths (`zio-streams_3` **`6.85×`**, `-82.6%` / `-9.47 GB` allocs), CSR SSA solver & zero-alloc `ScanBytecode` (`-14.2%` allocs, `diff -rq == 0`), and Wave 2 Stage B GC/CPU pressure (`-25–31%` `TotalAlloc`, `1.30–1.36×`, `diff -rq == 0`).
- **Deep security & algorithmic audit hardening (`classparser/`, `internal/utils/`, `internal/workbudget/`, PR #44)**
  - **MEM-03 (`jsr_inline.go`)**: Pre-checked 16-bit bytecode size and copy ceiling before cloning JSR subroutine opcodes.
  - **REC-05 (`t22_budget.go`, `generic.go`, `util.go`, `statement_wrap.go`)**: Enforced default safe `MaxASTDepth = 512`, cancellable context checks in `RenderGuarded()`, bounded generic signature & array descriptor recursion (`<= 256` / `<= 255`), and converted `ScanCoreInfo()` (`walkIfStatement`) to an iterative explicit frame stack with `WorkBudget` charging.
  - **ALG-08 (`expression.go`, `replace_walk.go`, `rewrite_var.go`, `node_route.go`)**: Rewrote `JavaExpression.String` with iterative O(N) `strings.Builder` rendering, added a central `maxReplaceVisits` counter in `replaceVarChild`, enforced exact expanded-tree DAG rejection in `AssertStatementsAcyclic`, and added `visited` sets in `NodeRoute`.
  - **MEM-10 (`util.go`, `internal/utils/cache.go`)**: Cloned & length-capped keys in `javaClassTypeCache` and added bounded capacity + expired-entry sweeps to `internal/utils.CacheWithKey`.
  - **SEM-07 (`t10_exception_regions.go`, `code_analyser.go`)**: Replaced `crossingSingleSpanCoverage` tracking with a min-end heap (catching nested crossing handlers inside an outer `try`) and fixed per-element `addUser` accounting in `OP_DUP2_X1`.
- **Validation ledger, landing site & sealed CI gates**
  - Expanded `docs/validation/tested-artifacts.json` to **350 verified production artifacts** (`98` APKs, `248` JARs, `3` AARs, `1` JDK 21 JImage) across **342 unique families** (**`1,479,625` total classes/files**, **56 / 56 differential runtime oracles passed** including **6 full Android APK end-to-end DEX→JAR→Java→recompiled-only execution oracles**, **`0` panics / `0` `VerifyError` / `0` `ClassFormatError` / `0` `javac` syntax errors**).
  - Synchronized landing site (`site/` → `https://javajive.yaklang.com/`), `README.md`, and `README.zh-CN.md` to `v1.4.0 GA`.
  - All sealed CI gates green: `gofmt -l`, `go vet ./...`, dual `CGO_ENABLED=0` builds (default & `-tags javajive_full_jdk`), `go run ./tools/requiredci -check` + `contract|corpus|algorithm|dex` (with `-race` & DEX coverage contract `0` zero-covered functions), and all 5 GitHub Actions CI checks green.



## v1.3.1 — 2026-12-08

**v1.3.1 maintenance release (Explicit Serialization `writeObject` Layouts & JVM Modified UTF-8 String Support)** — pure-Go Java & Android decompilation and bytecode toolkit (`CGO_ENABLED=0`). All existing public Go APIs (`package javajive`, `package yserx`) and CLI flags remain backward-compatible with `v1.0.0`–`v1.3.0`.

- **Explicit class-specific `writeObject` layouts (`serialization/parser.go`, `serialization/core.go`, `serialization/README.md`)**
  - Added `WriteObjectLayout` (`DefaultFieldsThenAnnotation` / `AnnotationOnly`), `ParseOptions`, `ParseJavaSerializedWithOptions`, and `ParseMultiJavaSerializedWithOptions` so callers can parse known `SC_SERIALIZABLE | SC_WRITE_METHOD` classes that omit `defaultWriteObject()` without heuristic tag-byte guessing or built-in class-name special cases.
  - Preserved default-fields-first semantics across all existing no-options parsing entry points, kept superclass/subclass slot ownership and top-level block data boundaries exact, eliminated read-ahead beyond limited-count parses (`ParseSingleJavaSerializedFromReader` / `ParseMultiJavaSerializedEx`), and rejected truncated or unterminated started annotations with `io.ErrUnexpectedEOF` while preserving legacy empty-annotation EOF compatibility.
- **JVM Modified UTF-8 string encoding & lossless roundtrip (`serialization/tc_string.go`, `serialization/core.go`, `serialization/utils.go`)**
  - Reused `internal/mutf8` in default encoding mode (`cfg == nil` or `StringCharLength <= 1`) across `TC_STRING`, `TC_LONGSTRING`, and descriptor UTF strings (`TC_CLASSDESC` class names, proxy interface names, field names): encodes NUL as `C0 80` and supplementary characters as 6-byte UTF-16 surrogate pairs, while preserving non-default `StringCharLength > 1` compatibility encoding and `utils.SimplifyUtf8` fallback.
  - Decoded valid MUTF-8 wire bytes into standard Go UTF-8 in `JavaString.Value` while retaining exact wire bytes in `JavaString.Raw`, fixing mixed NUL+supplementary roundtrip corruption and preserving unpaired surrogates losslessly across binary and JSON roundtrips.
  - Evaluated `IsLong` and `> 0xffff` `TC_LONGSTRING` upgrades against encoded MUTF-8 byte lengths so explicit `NewJavaLongString` calls and NUL/astral-expanded strings emit accurate wire lengths.
- **Verification**
  - `go test -count=1 . ./serialization ./cmd/... ./inspect ./internal/mutf8 ./internal/utils`, `go test -count=1 -race . ./serialization`, `go vet ./serialization`, `CGO_ENABLED=0 go build ./...`, `CGO_ENABLED=0 go build -tags javajive_full_jdk ./...`, 10s `FuzzParseSerializedNeverPanics` (`3,297,186` execs, `0` failures), 6 benign JVM-generated boundary fixtures, OpenJDK bidirectional MUTF-8 oracle (`28/28` exact UTF-16 matches), and all 5 GitHub Actions CI gates on PR #42 — all green.


## v1.3.0 — 2026-12-06

**v1.3.0 GA release (Production Resilience, Resilient Default CLI, MR-JAR Caching, DEX Verifier / Surrogate / Throwable LCA Soundness, `TC_LONGSTRING` + `TC_BLOCKDATALONG` Byte-Exact Serialization & Java 21 Guarded Nested Record Patterns)** — pure-Go Java & Android decompilation and bytecode toolkit (`CGO_ENABLED=0`, zero assembly, zero `JDEC_*` tokens, zero `sourceRewrite` text/regex patches, zero third-party library/app names in non-test `.go` files). All public Go APIs (`package javajive`) and existing CLI flags remain 100% backward-compatible with `v1.0.0`–`v1.2.0`.

- **Resilient default CLI, empty archive fix & per-entry / corrupt-sibling-DEX fault containment**
  - Made the CLI produce usable output out of the box without requiring extra recovery flags: `javajive decompile` and `javajive dex2jar` default to `DexFailureRecover` for DEX/APK/APKS/XAPK/APKM/AAB containers (**21 / 21** real-world production APKs across Wave-1 & Wave-2 now succeed with default CLI, up from `0 / 12` in `v1.2.0`), and `javajive decompile` defaults to `Precision` + `RetainUnprovedSource` on Java archives/directories/classes; added `--strict` to restore fail-fast DEX/Android error behavior and zero-retention `Precision` (mutually exclusive with `--best-effort` / `--stub-methods-only`).
  - Fixed `PathForest.ReadOnly()` missing `w.readOnly = true` (`internal/utils/tree.go`) and zero-entry ZIP root queries (`internal/filesys/zip_fs.go`), allowing `empty.jar` to decompile cleanly (`exit=0`) instead of failing with `stat archive entry "WEB-INF"`.
  - Added per-entry panic containment (`defer recover()`) and corrupt nested-archive isolation in `classparser/jarwar/jarwar.go` (preserving `workbudget.Is(err)` propagation), plus corrupt/duplicate sibling `classesN.dex` skipping (`TolerateCorruptDEXEntries` under `FailureRecover`, `dex2jar/{model,input,dex2jar.go}`) so one corrupt sibling DEX never aborts healthy DEX files while still failing closed if zero DEX entries survive or under `--strict`.
- **MR-JAR bounded parsed-class caching & zero-allocation budget reads**
  - Added a bounded `64 MiB` per-`JarFS`-view parsed-class / raw-bytes / hash / binding-name cache (`classparser/jar_parsed_cache.go`) and zero-unzip class existence checks (`jarClassExists`), preserving `WorkBudget` work accounting and read-limit enforcement, and replaced per-read map allocations in `classparser/class_reader.go` with zero-allocation `WorkBudget.ChargeRead` (`internal/workbudget/budget.go`).
  - Eliminated the >240s multi-release JAR hang on `byte-buddy-1.15.11.jar` (5,795 classes): now completes in **22.32s** (default CLI, 13 stubs; **21.77s** in strict `Precision`), and accelerated AAR/WAR/Fat-JAR decompilation up to **2.55×** (`compose-ui-android-1.7.5.aar` `10.5s → 4.11s`, `material-1.12.0.aar` `7.1s → 3.56s` with `0` stubs, `appcompat-1.7.0.aar` `2.8s → 1.49s` with `0` stubs).
- **DEX lone UTF-16 surrogates, multi-catch `Throwable` provenance, Android API 34 hierarchy & `move`/`Bits32` JVM verifier fixes**
  - Preserved exact UTF-16 code units (`File.StringUnits`) for DEX string literals containing legal unpaired UTF-16 surrogates (`internal/dexparser/parser.go`, `classparser/classfilebuilder/`, `dex2jar/lower/`) while continuing to reject unpaired surrogates in type/proto/field/method/call-site identifiers.
  - Added `slotEntry.throwable` provenance across `move*` / `move-exception` / `joinSlotFrames` (`dex2jar/lower/stackmap.go`) so multi-catch joins of external `Throwable` subclasses stay assignable to `java/lang/Throwable`, and added 50 missing public Android API 34 exception superclasses (`dex2jar/lower/stackmap_platform.go`).
  - Added `Float↔Int` and `Double↔Long` bit-cast lowering for DEX `move`/`move-wide` into untyped `Bits32`/`Bits64` destinations (`dex2jar/lower/method.go`, `stackmap.go`) and promoted `Bits32`-bearing webs in `dex2jar/lower/webs.go` so `const/4 #0` materializes as `iconst_0; istore` rather than `aconst_null; astore`.
  - Unblocked `nextcloud-files-gplay-350010090.apk` (147.2 MB, 7 DEX 039, **58,432 classes**, `359,101 / 376,829` methods) from a 0.6s fatal crash to **22.08s** (`0` `VerifyError`), and eliminated all **45 → 0 `VerifyError`s** across `jellyfin-android-v2.7.3-libre-debug.apk` (21 DEX, **43,758 classes**); across all 9 Wave-2 massive APKs (**141,324 classes**, 64 DEX, up to 338.6 MB / 29 DEX): **`0` `VerifyError`, `0` `ClassFormatError`, `0` `ICCE`, `0` syntax errors**.
- **Serialization `TC_LONGSTRING` (`0x7c`) & `TC_BLOCKDATALONG` (`0x7a`) byte-exact JSON & binary roundtrip**
  - Fixed `serialization/core.go`, `serialization/tc_string.go`, `serialization/tc_blockdata.go`, and `serialization/utils.go` to preserve `IsLong` across `TC_LONGSTRING` (`0x7c`) and `TC_BLOCKDATALONG` (`0x7a`) JSON roundtrips and auto-upgrade >65,535 B strings and >255 B block-data payloads. Verified **byte-exact** against OpenJDK 21 `ObjectInputStream` across 70,009 B `TC_LONGSTRING`, 4,096 B `TC_BLOCKDATALONG`, `TC_PROXYCLASSDESC`, `Externalizable`, and cyclic primitive-array/NaN/lone-surrogate payloads.
- **Decompiler CFG, AST visitors, lambda & Java 21 pattern-matching fixes**
  - **Multi-exit loops with early returns & nested loops (`rewriter/loop_rewriter.go`, `loop_shared_exit.go`, `loop_terminal_continuation.go`)**: filtered early terminal exits when identifying shared continuations and safely allowed reaching nested `DoWhileStatement` loops while rejecting trapped cycles and preserving sibling-loop break structure — fixing `$Gson$Types.resolve` (`gson-2.11.0.jar` **0 stubs**, promoting our unseen differential runtime oracles to **7 / 7 `IDENTICAL=true`**, including `rhino-1.7.15` JS compiler and `h2-2.3.232` SQL engine).
  - **Java 21 guarded nested polymorphic record deconstruction & stack-phi joins (`core/t21_typeswitch.go`, `t21_deconstruction.go`, `effectful_stack_phi.go`)**: added `recoverGuard` after `recoverRecordPattern`, `simExprOp` support for `div`/`rem`/`neg`, subtype `instanceof` + optional `checkcast` in `detectNestedComponent`, and retained-mode reference join above unchanged stack prefixes — taking the 16-feature `Java21Torture` suite from 3 stubs to **0 stubs**, clean `--release 21 --enable-preview` recompile, and full runtime execution.
  - **AST `LabeledBlockStatement` visitors, parameter-namespace fallback & lambda over-stubbing (`classparser/native_anonymous_source.go`, `checked_escape_rethrow.go`, `dumper.go`, `code_analyser.go`, `method_source_exclusive_use.go`, `method_source_nest_use.go`, `lambda_parameter_metadata.go`, `core/t19_lambda.go`)**: added `*statements.LabeledBlockStatement` handling across all 4 AST visitors; gated retained-mode parameter-namespace fallback, reflective-lambda rejection, widened static lambda ports, and `altMetafactory` `FLAG_BRIDGES` on `RetainUnprovedSource` (keeping strict `Precision` 100% untouched) — achieving **`0` stubs** on `kafka-clients-3.9.0.jar` (`3,842 / 3,842`), `protobuf-java-4.29.1.jar` (`738 / 738`), and `reactor-core-3.7.1.jar` (`948 / 948`), cutting `guava-33.4.0-jre.jar` (`240 → 1`), `spring-core-6.2.1.jar` (`16 → 4`), and eliminating all 81 `altMetafactory` bridge stubs in `scala3-library_3-3.6.2.jar` (`149 → 112`). Across all 20 unseen Wave-2 JARs (**25,664 `.java` files**): **`0` `javac` syntax errors** and **11 / 20 at `0` stubs**.
  - **String-literal widening, discarded field reads & empty `if` inversion (`values/java_value.go`, `values/t22_render.go`, `core/discarded_value.go`, `classparser/dumper.go`)**: preserved `isString` quoting across `ResetType(Object)` (eliminating unquoted `"Control-?"` in Clojure and empty-RHS `Object var21 = ;` in Obtainium `c30.java:844`), materialized pre-delegation popped field reads in retained mode (eliminating bare `Iterator$.MODULE$;` in Scala), and folded empty `if (c) {} else { body }` to `if (!c) { body }` in retained mode.
- **Wave-3 Production Hardening, 11.7M-Exec Fuzzing, Coverage Uplift & 200-Cycle Soak**
  - **Eliminated catastrophic untrusted-input bugs across `internal/zipx` and `serialization/`**: fixed nil `f.password()` panic on encrypted/pseudo-encrypted ZIP entries (`FuzzNewReaderMalformed` crash at 1.74s) and ZipCrypto upfront `r.Size()` OOM (`internal/zipx/{reader,zipcrypto}.go`); hardened `serialization/` against 14 adversarial OOM/panic/cycle/stack-overflow/typed-nil failure modes (chunked `ReadBytesLength` with 64 MiB safety limit, `TC_REFERENCE`/`SuperClass` cycle guards, `maxSerialDepth=256`, nil-safe `Marshal`/`initTCType`, `clearTypedNil` across all 5 dispatchers caught by `FuzzParseSerializedNeverPanics`).
  - **Forensic panic diagnostics, single-class / `--structured` fault isolation & FD/memory hygiene**: added `utils.ConcisePanicLocation` (`pkg.Func(file:line)`) across `dex2jar`, `jarwar`, `inspect`, and `cmd/javajive`; `dex2jar` `FailureRecover` isolates a single panicked or malformed-descriptor class (`skip_class_panic`) instead of aborting the rest of an APK; `--structured` archive export isolates corrupt nested JARs/classes into `ArchiveEntryReport{Kind: "failed"}`; exposed `JarWar.FailedEntries()`; fixed FD leaks in `NewWithAnalysisBudget` & `decompileArchiveStructured`; guarded malformed `BootstrapMethods` CP refs in `classparser/code_analyser.go`; cleared pooled `*core.Node` pointers and capped oversized `sync.Pool` scratch buffers (`commonExitPool`, `dominatorScratchPool`); released per-archive caches on `JarFS.Close()`.
  - **Coverage uplift, 10-target fuzzing & 200-cycle multi-APK soak**: boosted coverage on root `javajive` (`46.6% → 78.1%`), `serialization` (`35.8% → 66.6%`), `internal/zipx` (`17.9% → 44.8%`), `cmd/javajive` (`55.9% → 72.6%`), `inspect` (`76.2% → 81.3%`), and `dex2jar/input` (`87.7% → 90.8%`); **10 / 10 native Go fuzz targets** passed **`11,699,242` mutated executions (`0` crashes)**; **200-cycle single-process soak** across all 21 real production APKs + 16 Maven JARs (`120` sequential + `80` 4-way concurrent, `27m37s`): **`200 / 200` pass, `0` errors, `0` panics, `goroutines=1` (base `1`), `tempLeaks=0`, flat post-GC `HeapAlloc = 14.8 MiB`**.
- **Wave-4 55-Artifact Blind Corpus Audit (`265,756` Classes) & `pprof`-Guided Performance Breakthroughs**
  - **5 correctness fixes across 36 new Maven JARs (`50,756` `.java`) + 19 new production APKs (`215,000` classes)**: fixed nil `.Type()` dereference panics in `ParseBytesCode` dup-collapse (`jruby-core-9.4.9.0.jar`: `2` panics → `0`) + concise panic location reporting; fixed empty `ExceptionsAttribute` emitting dangling `throws  {` & unchecked CP cast (`undertow-core-2.3.18.Final.jar`: `2` syntax errors → `0`); fixed loop-internal `synchronized` break arms & trailing catch-all `monitor_exit;` leaks (`grpc-core-1.68.1.jar`: `3 → 0` syntax errors, `0` stubs; `Tusky__133.apk`: `1 → 0` syntax errors); added 56 missing Android API 34 public SDK `Throwable` superclasses in `dex2jar/lower/stackmap_platform.go` (`Home Assistant` 54,589 classes: `2 → 0 VerifyError`s); added prologue zero-initialization for try/catch-joined uninitialized non-parameter locals (`Aves` 13,574 classes: `1 → 0 VerifyError`). Final Wave-4 totals: **`55 / 55` `exit=0`, `0` panics, `0` `VerifyError`/`ClassFormatError`/`ICCE` (`215,000` APK classes), `0` `javac` syntax errors (`123,475` compiled `.java` files)**, plus **3 new bit-exact differential runtime oracles** (`commons-math3-3.6.1.jar`, `commons-compress-1.27.1.jar` & `bcprov-jdk18on-1.79.jar` SHA-256/AES-128 under `-Xverify:all`, cumulative **10 / 10 `IDENTICAL=true`**).
  - **8 `pprof`-guided performance optimizations**: bitset-slab `assignWebs` (`60×` fewer allocs) + O(1) `blockOfInstruction`, in-place `joinSlotFramesInto` (`12×` fewer allocs), dirty-worklist `solveCategories`/`refineConstants`, dense-slice `referenceState` (`>60×` fewer allocs), lazy O(1) `r8FileIndex` + `hasRawInitInvoke` pre-filter (`StreetComplete` `protoSignature` `13.96 GB → <14 MB`), O(1) `Label.bound` in `Code.Mark`, O(1) `MethodIR.BlockOf` + Euler-tour dominators/loops + O(log N) binary-lifting LCA, zero-alloc `ScanBytecodeMotion` + pointer-free 2-tier lock-free lambda opcode summary cache + per-`JarFS` invocation/generic metadata caches (`jruby-core` total allocs `225.2 GB → 81.1 GB`, `-144.1 GB`), and verified-parent `SafeJoin` ancestor cache. Head-to-head A/B speedups: **`FairEmail` Stage A `6.50×`** (`92.84s → 14.29s`), **`tasks` Stage A `3.19×`** (`26.32s → 8.26s`), **`InnerTune` Stage A `3.10×`** (`13.97s → 4.50s`), **`StreetComplete` Stage A `2.84×`** (`23.55s → 8.29s`), **`jruby-core` `3.20×`** (`140.89s → 43.99s`), **`jooq` `2.06×`** (`24.62s → 11.98s`), **`calcite-core` `1.83×`** (`95.38s → 52.23s`), **`Tusky` Stage B `1.14×`** (`50.61s → 44.26s`); 50-cycle post-optimization soak flat at `25.1 MiB` post-GC heap (`0` leaks/errors).
- **Sealed CI & verification gates**: `CGO_ENABLED=0 go build ./...`, `CGO_ENABLED=0 go build -tags javajive_full_jdk ./...`, `go vet ./...`, `requiredci -check` & all 4 sealed groups (`contract|corpus|algorithm|dex` with coverage baseline + `-race`, 40 new regression/fuzz unit tests across Waves 1–4), `-tags javajive_full_jdk` contract proofs, `serialization`, `cmd/javajive`, `test/complexjar`, and `-race` — all green. Full report: [docs/convergence/v1.3-final-verification.md](docs/convergence/v1.3-final-verification.md).


## v1.2.0 — 2026-12-05

**v1.2.0 GA release (Next-Gen Pure-Precision Certificates, Native R8/DEX Desugaring, Java 17–21 Language Recovery & COW SSA Memory Governance)** — pure-Go Java & Android decompilation and bytecode toolkit (`CGO_ENABLED=0`, zero assembly, zero `JDEC_*` tokens, zero `sourceRewrite` text/regex patches, zero third-party library/package/method special cases). All public Go APIs (`package javajive`) and CLI subcommands remain 100% backward-compatible with `v1.0.0` and `v1.1.0`.

- **Pure `Precision` soundness certificates & case-fold archive isolation**
  - Implemented closed bytecode/constant-pool soundness Certificates 1–5 (`classparser/`) for `LambdaMetafactory` SAM recovery, `<init>` outer-`this` lexical capture & field ordering, `InnerClasses`/`EnclosingMethod` structural closure, JLS §8.9 `<clinit>` enum constant & varargs spill array inlining, and synthetic bridge elision — slashing strict zero-retention pure-Java defects by **73.7%** (`734 → 193`) and error lines by **93.1%** (`11,966 → 824`).
  - Added deterministic `__caseN/` subdirectory isolation in `classparser/jarwar` for case-colliding obfuscated archive paths (`a/A.class` vs `a/a.class`) on case-insensitive filesystems (`aegis-v3.4.3.apk` pure `Precision` `0.0% → 73.4%`).
- **Native DEX / R8 lowering & dual-stage lambda desugaring (`dex2jar` + `classparser`)**
  - Added multidex `InnerClasses`/`EnclosingMethod` reconciliation (JVMS §4.7.6/§4.7.7) plus `MethodParameters` (§4.7.24), `NestHost`/`NestMembers` (§4.7.28/29), `Record` (§4.7.30), and `PermittedSubclasses` (§4.7.31) emission, R8 enum `ACC_ENUM` propagation, and `dalvik.annotation.Signature` repair (`dex2jar/r8_signature.go`).
  - Landed Strategy A (`dex2jar/r8_desugar.go` lifting `$$ExternalSyntheticLambda` carriers to `INVOKEDYNAMIC LambdaMetafactory`) and Strategy B (`classparser/desugared_lambda.go` recovering `.jar`/AAR desugared lambdas and eliding `$r8$lambda$` bridges), plus Dalvik `[Z` vs `[B` array provenance and expanded SDK `StackMapTable` LCA.
- **Java 17–21 language constructs & JLS §15.12 / §18 precision typing**
  - Added Java 17 `sealed` / `permits` / `non-sealed` reconstruction, thread-safe per-`ClassDumper` `Record` state, and Java 21 `SwitchBootstraps.enumSwitch` & statement `typeSwitch` with guarded `when` and `case null`.
  - Completed full lexical generic scope chains (`Outer<T>.Inner<U>`), multi-catch exception LUB & catch lower-bound seeding, sub-`int` narrowing casts, JLS §15.12.2 minimal overload-disambiguation & `? super B` / raw-receiver wildcard witnesses (`hppc-0.10.0` `97.50% → 99.90%` and `rebuilt-only`), `*types.JavaPrimer{JavaString}` hierarchy LUB (`snakeyaml-engine` `100.0%`), JLS §18.5.2 target-typed generic returns (`antlr4-runtime` `100.0%`), and JLS §15.12.3 `VarHandle`/`MethodHandle` signature-polymorphic return casts (`fastdoubleparser` `96/96 = 100.0%` across Java 8–21 MR units).
- **CFG soundness, 21.4× CHK dominators & COW SSA memory governance**
  - Fixed mutual exception-handler CFG cycle recursion (`scanJmpUnchecked` `walkedStart` deduplication; `PdfViewer-33.apk` `89.9%` clean) and replaced iterative bitset dominators with flat RPO Cooper–Harvey–Kennedy (**21.4× speedup**, `310×` less memory on 2,000-node dense CFGs).
  - Eliminated large-APK memory spikes via copy-on-write `Frame.Locals` (`frametransfer`), shared immutable `[]Origin` prefixes & reference-counted `WorkBudget.CheckAlloc` (`256 MiB` per-method cap in `ssabuild`), and typed same-register web slot reuse (`dex2jar/lower/webs.go`): on `NewPipe_v0.29.3.apk` (11,501 classes), peak OS WorkingSet dropped **`13.08 GiB → 1.28 GiB` (`10.2×` lower)** and wall-clock time dropped **`332.56s → 72.74s` (`4.57×` faster)**.
- **Dual-mode (`precision` + `precision-retained`) & differential verification (OpenJDK 21.0.2 + `android-34.jar`)**
  - **28 Pure-Java JARs (`12,888` units incl. MR, `0` text patches)**: **`99.67%` clean (`12,845 / 12,888`, defects `-41.9%` `74 → 43`, errLines `-69.1%` `188 → 58`, `19 / 28` at `100.0%`)** in retained mode (`Known-13` `99.69%`; `Wave-1` blind **`99.40%`**; `Wave-2` **`99.94%`**; `Wave-3` blind **`100.0%` [`780 / 780`]**); **strict zero-retention `--mode precision` surges to `98.62%` (`13,811 / 14,004`, `+3.86pp`, `16 / 28` at `100.0%`)**; extra 30th blind JAR `commons-lang3-3.17.0` **`98.73%` (`390 / 395`)** in both modes; **`0` syntax errors** and **`0` `VerifyError`s** across all 30 JARs.
  - **15-library differential runtime oracle + 200 generative fuzzers (`java -Xverify:all`)**: **15 / 15 byte-identical (`ALL IDENTICAL: true`)** — **13 / 15 in `rebuilt-only` mode** (promoting `hppc-0.10.0` to `36/0` `rebuilt-only`; **10 / 15 `rebuilt-only`** in strict `--mode precision`, up from `7 / 15`), plus **200 / 200 `FuzzFlesh` + `Hephaestus` programs (`3,600` isolated-CP JVM runs)** 100% byte-identical in pure `Precision`.
  - **11 production Android APKs (91,386 classes, DEX 035–039)**: **0 DEX stubs, 0 JVM `VerifyError`, 0 `javac` syntax errors, 0 OOMs** in both modes; phantom-classpath lower bound **`84.7%` (`77,384 / 91,386`, `0` fallbacks)** (`Magisk` **`96.7%`**, `PdfViewer` **`89.9%`**, `NewPipe` **`87.0%`**; **`73.8%` [`67,422 / 91,386`, `+4,758` clean classes]** in strict `Precision`).
  - **Sealed CI & race gates**: `CGO_ENABLED=0 go build ./...`, `-tags javajive_full_jdk`, `go vet ./...`, `requiredci -check` & all 4 groups (`contract|corpus|algorithm|dex`, `9,595 / 11,455` DEX statements), and 22-package `go test -race` (`0` races) — all green. Full report: [docs/convergence/v1.2-final-verification.md](docs/convergence/v1.2-final-verification.md).


## v1.1.0 — 2026-12-05

**v1.1.0 GA release (Single-Core Scientific SSA Architecture & Zero-Patch Streamlining)** — pure-Go Java & Android decompilation and bytecode toolkit (`CGO_ENABLED=0`, zero assembly, zero `JDEC_*` tokens, zero `sourceRewrite` text/regex patches, zero third-party library/package/method special cases, `-30,941` net LOC deleted across 301 files: `+16,862 / -47,803`). All public Go APIs (`package javajive`) and CLI subcommands remain 100% backward-compatible with `v1.0.0`.

- **Single-core SSA takeover & legacy dual-track demolition**
  - Promoted `MethodIR → frametransfer → ssabuild → Boissinot ssalower → Bellamy/JLS §18 typesolve` (`DefaultSSATier = SSATier4AllMethods`) to the sole decompilation backbone (`core/ssa_active.go`), binding authoritative local storage identities and declaration types prior to opcode simulation with fail-closed convergence verification and narrowed single-catch exception parameter preservation.
  - Replaced legacy ad-hoc local prebind/hoist passes with a unified lexical LCA & metered JLS §16 unassigned-path definite-assignment placer (`rewriter/multidef_local_decl.go`, `rewriter/local_definite_assignment.go`).
  - Deleted all `reachingBool*Merge/SlotSplit` and `reachingRefSlot*Merge` functions from `core/code_analyser.go` (`8,637 → 5,458` LOC, `-3,179`), cut `rewriter/rewrite_var.go` by **91.3%** (`3,209 → 278` LOC), and deleted `core/reference_web_identity.go`, `rewriter/ref_type_rebuild.go`, `rewriter/missing_local_declaration.go`, `rewriter/stack_merge_phi_hoist.go`, `rewriter/widen_instanceof.go`, and `rewriter/declaration_barriers.go`.
- **Scientific type system (`core/typesolve`) & irreducible CFG structuring**
  - Implemented Bellamy/JLS §18 bidirectional constraint solver with monotone primitive lattices, multi-bound reference Least Upper Bound (`lub.go`, `hierarchy.go`), F-bound type-parameter expansion in pure `Precision`, JLS §5.1.10 fresh wildcard capture (`CAP#1`, `capture.go`) isolation, and pure JLS §18.2.3/§18.2.4 invariant formal generic return/checkcast witnesses (`values/generic_return_conflict.go`, `values/generic_checkcast.go`).
  - Implemented Janssen–Corporaal bounded Controlled Node Splitting (`rewriter/controlled_node_splitting.go`) and transactional exception-preserving scoped dispatchers (`rewriter/dispatch_projection.go`, `rewriter/irreducible_dispatch.go`) with `LabeledBlockStatement` forward exits; retired `PruneCyclicContainerReferences`.
- **100% purge of post-hoc source-patch & third-party special-case debt**
  - Deleted all 11 `classparser/*_remaining.go` files, `classparser/hardjar_shape.go` (`9,580` LOC), `classparser/leaked_exception_sentinel.go`, explicit package gates, and all 106 `sourceRewrite` registrations (`len(RegisteredSourceRewriteOrder()) == 0`; `dumper.go` reduced `13,804 → 7,361` LOC).
  - Enabled `--mode precision` directly on Java archives and DEX/APK containers in CLI and `javajive` facade APIs.
  - Eliminated large-APK memory spikes via deduplicated `ssalower` `ValueRegistry`, allocation-lean `ssabuild` fixpoint iteration, post-DEX `debug.FreeOSMemory()`, and a default 4 GiB soft `GOMEMLIMIT` (`0` OOMs across all 91,386 APK classes).
- **Dual-mode (`precision` + `precision-retained`) & generative differential fuzzer verification (OpenJDK 21.0.2 + `android-34.jar`)**
  - **28 Pure-Java JARs (12,881 base units, `0` text patches)**: **`99.43%` clean (`12,807 / 12,881`)** in retained mode (`Known-13` `99.62%`; `Wave-1` blind **`99.37%` beating v1.0.0's `99.34%`**; `Wave-2` `98.38%`; `Wave-3` blind **`100.0%` (`773 / 773`)**), `18 / 28` at `100.0%`, **`0` syntax errors**, **`0` `VerifyError`s**; **strict zero-retention `--mode precision` achieves `94.76%` (`13,263 / 13,997`)** (`100.0%` on Wave-3, `99.56%` on Wave-2) with **`0` syntax errors** and **`0` `VerifyError`s**. Pure-Kotlin `kotlinx-coroutines-1.8.1`: `70.24%` (`609 / 867`, `0` syntax errors).
  - **15-library differential runtime oracle (`java -Xverify:all`)**: **15 / 15 byte-identical (`ALL IDENTICAL: true`)** — **12 / 15 in `rebuilt-only` mode** (`9 / 11` on the 11-lib suite, upgrading `aircompressor-2.0.2` to `rebuilt-only`; `7 / 15` `rebuilt-only` in strict `--mode precision`).
  - **Generative differential fuzzers (`FuzzFlesh` + `Hephaestus`)**: **200 / 200 generated Java programs (`3,600` JVM runs)** across reducible/irreducible/protected-loop/multi-catch CFGs and F-bound/`CAP#1`/covariant-array/SAM generics pass 100% byte-identically in pure `Precision` on an isolated classpath (`-Xverify:all`).
  - **11 production Android APKs (91,386 classes, DEX 035–039)**: **0 DEX stubs, 0 JVM `VerifyError`, 0 `javac` syntax errors, 0 OOMs (`<4 GiB` heap)** in both modes; phantom-classpath lower bound **`84.5%` (`77,231 / 91,386`)** (`Magisk` `96.1%`, unseen `88.3% / 85.6% / 83.6%`; `72.0%` in strict `Precision`).
  - **Sealed CI & race gates**: `CGO_ENABLED=0 go build ./...`, `-tags javajive_full_jdk` build & catalog proofs, `go vet ./...`, `requiredci -check` and all 4 groups (`contract|corpus|algorithm|dex`), and 22-package `go test -race` (`0` races) — all green. Full report: [docs/convergence/phase4-final-verification.md](docs/convergence/phase4-final-verification.md).


## v1.0.0 — 2026-12-04

**v1.0.0 GA release** — pure-Go Java & Android decompilation and bytecode toolkit (`CGO_ENABLED=0`, zero assembly, zero `JDEC_*` switches, zero overfitting, zero `Precision`-mode degradation). All four anti-overfitting release gates passed with the single final binary (`javajive 1.0.0`, OpenJDK 21.0.2 + `android-34.jar`).

- **Control flow (JLS §14.15 & dominator-tree semantic invariants — active in both `Precision` and `Compatibility` modes)**
  - Caught by the expanded differential runtime oracle on unseen `re2j-1.8` (`Parser.parseInternal` compiled 100% and passed `-Xverify:all`, yet looped indefinitely at runtime): `externalSharedSwitchContinuation` now requires a unique non-dominated forward exit target (`len(counts) == 1`), `SwitchRewriter1` labels outer switches (`SWITCH_N:`) and emits labelled `break SWITCH_N;` across nested switches or non-matching inner loops, `switchCompletesNormally` / `blockTerminates` / `retargetSwitchExitBreaks` track labelled switch breaks, and unresolved inner switches re-check once outer switches seal escaping edges. Regression tests: `TestNestedSwitchLabelledBreakRoundtrip` (both modes), `TestSwitchCompletionTracksLabelledBreakAndRetarget`, `TestExternalSwitchContinuationRequiresUniqueForwardNonLabelJoin/competing_single_exit`.
  - Caught immediately by the new `SWITCH_N:` label across `asm`, `jgrapht`, `bcprov`, `janino`, and `ecj`: `SwitchRewriter1` previously rewrote back-edges of `while` loops headed directly at a switch's `mergeNode` into bare `break;` leaves (compiling cleanly while silently truncating those loops to one iteration). Fixed by skipping predecessors where `source == mergeNode || IsDominate(mergeNode, source)` and restricting `switchBreakNeedsLabel` to edges truly inside a nested switch or loop body. Regression test: `TestPostSwitchWhileLoopPreservesBackEdge` (both modes).
- **Method-scope generic type inference, lambdas & nestmates (all unproved recoveries gated on `RetainUnprovedSource`)**
  - Multi-alias unified `SlotWeb` F-bounded type-variable fixed-point propagation (`scoped_reference_web.go`), preserving type-variable declarations through chained calls and synthetic `checkcast erasure(T)`.
  - Method-scope generic factory return raw bridging (bounded method type variables, static generic factories fed `Object`/supertype arguments, wildcard-parameterized same-erasure receivers like `Predicate<? super T>.negate()`), zero-arg static fluent generic builder field-store bridging, and `T[]` / `Constructor<T>[]` generic array return casts (`java_statements.go`).
  - Enclosing `<init>` synthetic outer parameter (`slot == 1`) and `this` parameterization recovery from lexical parents (`field_receiver.go`, `expression.go`).
  - `LambdaMetafactory` primitive unboxing forwarding on raw receivers (JLS §5.1.8), non-erasing inline lambda SAM instantiation for unbound type params in invariant parameterized returns (`declared_lambda_target_retained.go`), and wildcard/parameterized-bound method-reference receiver erasure (`methodref_erased_receiver.go`).
  - Differential-slot minimal disambiguation casts for same-arity generic overloads and ternary raw-vs-bounded-poly bridging.
  - JEP 181 `NestHost` / `NestMembers` cross-file private member access recovery in archive decompilation (JVMS §4.7.28 / §5.4.4).
  - Same-package guard on `importedSuffixLUB` (preventing cross-package camel-suffix guesses from clobbering IR-proved supertypes) and `INEG` short/byte unary numeric promotion narrowing casts.
- **Validation (single final `v1.0.0` binary, `CGO_ENABLED=0`, OpenJDK 21.0.2 + `android-34.jar`)**
  - **Known-13 JARs (7,326 units)**: **99.86% clean (7,316 / 7,326)** — 9 / 13 at 100.0% (including `apfloat-1.10.1`), failing units 45 → **10**, error lines 99 → **13**, 0 syntax errors, 5 method stubs, 13 / 13 verified with 0 VerifyError.
  - **Wave-1 holdout (9 JARs, 4,041 units)**: 8 pure-Java JARs **99.34% clean (3,153 / 3,174)** (`ejml-ddense` **100.0%**, `vavr` 93.2% → **97.1%**, `janino` **99.6%**, `ecj` **99.2%**); pure-Kotlin stress JAR `kotlinx-coroutines-core-jvm-1.8.1` reported separately at **70.7% (613 / 867)** (0 syntax errors, 333 / 0 verified).
  - **Wave-2 (3 JARs, 1,608 units)**: **100.0% clean (1,608 / 1,608)** with optional OSGi annotations for `jctools` (**99.56%**, 1,601 / 1,608 without OSGi — all 7 are `package-info.java` `org.osgi.annotation.*`); `hppc-0.10.0` 1,040 / 1,040 = 100.0%.
  - **Wave-3 untouched blind holdout (4 new JARs: `fastdoubleparser-2.0.1`, `commonmark-0.24.0`, `re2j-1.8`, `bcel-6.10.0`; 773 units)**: **100.0% clean (773 / 773)**, 0 syntax errors, 0 VerifyError.
  - **All 28 pure-Java JARs combined (12,881 units)**: **99.76% clean (12,850 / 12,881)** (99.70% without optional OSGi annotations), **20 / 28 at 100.0%**, 0 syntax errors; **all 29 JARs (13,748 units) 29 / 29 verified under `java -Xverify:all` with 0 VerifyError / ClassFormatError / IncompatibleClassChangeError**.
  - **Differential runtime oracle (`java -Xverify:all`)**: **15 / 15 libraries byte-identical (`ALL IDENTICAL: true`)** — **13 / 15 in `rebuilt-only` mode (original library JAR excluded)** (adding `hppc`, `snakeyaml-engine`, `re2j`, `commonmark`, and upgrading `ejml-ddense` from fallback to rebuilt-only); only `jgrapht` (83 / 24) and `vavr` (96 / 26) use fallback.
  - **11 production Android APKs (8 known + 3 unseen, 91,386 classes, DEX 035–039)**: **0 DEX stubs, 0 JVM VerifyError, 0 `javac` syntax errors**, 1,150 method stubs, **85.4% (78,052 / 91,386)** phantom-classpath clean lower bound (equal or higher on all 11 apps).
  - **Sealed repository gates (100% idle CPU)**: `CGO_ENABLED=0 go build ./...`, `go build -tags javajive_full_jdk ./...`, `go vet ./...`, `requiredci -check`, `requiredci -run contract|corpus|algorithm|dex` (DEX coverage 8,700 / 10,369; sealed inventory updated to `classparser` 4,214 / `values` 296 / `rewriter` 285 tests), `./classparser/decompiler/...`, `./test/cross`, `./test/complexjar`, `./test/external` — all pass.
  - Updated `javajive.go` (`Version = "1.0.0"`), `site/index.html` (1:1 EN/ZH parity), `README.md`, `README.zh-CN.md`, `BENCHMARK.md`.


## v0.15.0 — 2026-12-04

Four-dimension, anti-overfitting convergence release. No `JDEC_*` switch, no class/package/method-keyed
rule and no source-text rewrite was added; every fix is an invariant of the JVM/DEX specification, the
CFG or the JLS type system, each new recovery is gated on `RetainUnprovedSource`, and `Precision` mode proofs
are unchanged. **Released as v0.15.0, not v1.0.0 GA**: the ≥ 99.8% clean gate is not met.

- **Types and generics**
  - javac's synthetic `checkcast erasure(T)` is recognised as type-variable bookkeeping (JLS 4.6) instead of a
    visible raw cast. It was dead code before: the erased bound was compared in descriptor form
    (`Lpkg/Name;`) against a dotted class name. JDK producers (`Class<T>.cast`, `Optional`, `List`, `Queue`) are covered.
  - A wildcard-typed argument passed to an external `super(...)` keeps its unchecked conversion
    (JLS 8.8.7.1).
  - Parameter generic types come from the method Signature; erased formals no longer up-cast inherited generic calls
    (JVMS 4.10.1.9); null receivers are not re-cast.
  - Parameterized functional targets are solved with nested type arguments and non-recursive bounds; forwarding
    lambdas and boxed method references on raw receivers (JLS 5.1.8).
  - Hybrid declaration / TYPE_USE annotations are emitted once.
- **Kotlin / R8**
  - Kotlin 1.9+ enum `values()` clones through `Object[]` (JVMS 4.9.2).
  - Synthetic return-type-only overloads are not spelled in source (JLS 8.4.2).
  - `RetainUnprovedSource` now reaches the nested-member reader, so classes with inner classes get the same retained
    recoveries as standalone classes.
- **Control flow / constructors**
  - Discarded values after `super(...)`/`this(...)` are materialised, which removes the only `javac` syntax error
    in the corpus (`LimitedDispatcher.java:38`, 1 → 0); forward-region finishing honours the while set.
- **Measurement correction.** v0.14.0 published `kotlinx-coroutines` as 866 / 867 clean. That one syntax error made
  `javac` stop in the parse phase, so the other 866 units were never type-attributed. v0.15.0 attributes all 867
  units for the first time: the true rate is 70.4% (610 / 867), which is why the holdout total reads 92.6% instead
  of the published 97.6%.
- **Validation (final v0.15.0 binary, pure Go, OpenJDK 21.0.2)**
  - Known 13 JARs (7,326 units): **99.4%** (7,281), 0 syntax errors, 5 method stubs.
  - Unseen 9 JARs (4,041 units): **92.6%** (3,741); 98.6% (3,131 / 3,174) without `kotlinx-coroutines`; ejml-ddense
    81.8% → 98.6%, vavr 88.3% → 93.2%, aircompressor 92.0% → 100.0% (harness now supplies its optional
    `hadoop-client-api`; 92.8% without).
  - **New untouched blind wave** (jctools-core, hppc, snakeyaml-engine; 1,608 units): **98.1%** (1,578), 0 syntax errors.
  - All 25 JARs (12,975 units): 12,600 clean = 97.1%; 24 pure-Java JARs 11,990 / 12,108 = 99.0%; **25 / 25 verified with
    `java -Xverify:all`, 0 VerifyError / ClassFormatError / IncompatibleClassChangeError**.
  - 11 APKs (91,386 classes, DEX 035–039): 0 VerifyError, 0 DEX stubs, 0 `javac` syntax errors; 1,150 method stubs
    (known 8: 815, was 818); phantom-classpath clean 85.3%.
  - Differential runtime oracle: **11 / 11 libraries byte-identical** (new: ejml-ddense, vavr, aircompressor).
  - Repository gates (build, full-JDK build, vet, `requiredci -check` and `-run contract|corpus|algorithm|dex`,
    `./test/cross`, `./test/complexjar`, `./test/external`): all pass; the sealed manifest was refreshed.
- **Remaining boundaries.** Clean rate is below the 99.8% GA gate; Kotlin (`kotlinx-coroutines` 70.4%, 81 method stubs,
  constructs with no Java spelling); method-scope generic inference (vavr, hipparchus, jgrapht, hppc); R8 minification
  and Kotlin erasure bound whole-APK recompilation; the runtime oracle is a deterministic workload, not a proof.


## v0.14.0 — 2026-12-04

Four-dimension, anti-overfitting convergence release. No `JDEC_*` switch, no
class/package/method-keyed rule and no source-text rewrite was added; every fix is an
invariant of the JVM/DEX specification, dominance/CFG analysis or the JLS type system,
and `Precision` mode proofs are unchanged. **Released as v0.14.0, not v1.0.0 GA**:
the measured boundaries listed below remain open.

- **CFG / loops**
  - Found by the new differential runtime oracle: two sibling inner loops that share
    one outer-loop exit lost their `break` (the outer `do { … } while (true)` never
    terminated and the following `return` was pruned as unreachable) — code that
    still compiled and verified but crashed at runtime (`RunContainer.xor` in
    RoaringBitmap; present in v0.13.0). A loop whose boundary only becomes provable
    after a sibling loop is structured now materializes that exit once, and an
    already structured `if` owns the `break` on its sole normal fall-through edge.
    Regression test: `TestSiblingInnerLoopsSharingOuterLoopExitKeepBreaks` (fails
    without the fix).
  - Loop bodies never absorb strict dominators of their header (dominance
    antisymmetry), so a pre-header whose outer loop re-enters the header no longer
    severs the outer back edge.
- **Types and generics**
  - `super.m(...)` resolves generic parameters through non-generic subclasses
    (JLS 8.4.8); `this` copies are typed `C<F1..Fn>` in generic classes; poly
    returned calls unwrap casts; `T[]` re-assignment casts are restricted to
    `Object`/`Object[]` targets of bounded rank and never touch primitive arrays;
    simple type retyping respects identifier boundaries.
  - Inherited member types of archive-resident supertypes shadow imports, so the
    shadowed type stays qualified (JLS 6.4.1, 8.5).
- **Modifiers, lambdas, nestmates, R8**
  - `strictfp` is dropped from constructors and static initializers (JLS 8.8.3).
  - Lambda `-parameters` metadata is read for class files ≥ 52; non-captured,
    non-final lambda formals may be assigned (JLS 15.27.1).
  - Java 11+ private interface methods get nestmate `default` bridges.
  - R8-stripped `ACC_ENUM` is restored on direct `java.lang.Enum` subclasses, and the
    duplicated `new Enum("NAME", ord)` store is dropped when its alias exists.
- **Validation (final v0.14.0 binary, pure Go, OpenJDK 21.0.2)**
  - **Known 13 JARs (7,326 units): 99.2%** (`7,271`), 0 syntax errors, 5 method stubs
    (25 in v0.13.0), 0 verify errors on every clean subset.
  - **Unseen holdout 9 JARs (4,041 units): 97.6%** (`3,943`; v0.13.0 on identical
    dependencies 97.5%), method stubs 92 → 86, `jts-core` and `sat4j-core` 100.0%,
    `ecj-3.38.0` (Java 17) 99.0%. VerifyJar: 0 errors on 7 of 9 (janino and
    kotlinx-coroutines did not converge to a verifiable subset).
  - **Differential runtime oracle: 8 / 8 byte-identical** (xz, jheaps, RoaringBitmap,
    asm, apfloat, jts, sat4j with the original JAR excluded; jgrapht with fallback).
  - **11 production APKs (8 known + 3 unseen, 91,386 classes, DEX 035–039):** 0
    `VerifyError`, 0 DEX stubs, 0 `javac` syntax errors; constant-pool phantom
    classpath `javac` clean rate ≥ 85.3% (73.5%–95.9% per app, a conservative lower
    bound); 3 additional fail-closed method stubs (815 → 818 on the known 8).
  - Gates: `go build`, `-tags javajive_full_jdk`, `go vet`, `requiredci -check` and
    `-run contract|corpus|algorithm|dex`, `./test/cross`, `./test/complexjar`,
    `./test/external`.
- **Remaining boundaries toward v1.0.0:** 84 Kotlin coroutine `invokeSuspend` state
  machine stubs; static generic witnesses for poly method references and F-bounded
  matrix generics (vavr, ejml-ddense); definite-assignment/overload edges in compilers
  (janino, ecj, hipparchus); whole-APK recompilation bounded by R8 minification and
  Kotlin erasure; missing verification evidence for janino and kotlinx-coroutines.
- Updated `site/index.html` (EN/ZH parity), `README.md`, `README.zh-CN.md`,
  `BENCHMARK.md`.

## v0.13.0 — 2026-12-03

Algorithmic/compiler `.class` & Android APK recovery improvements, complete retirement
of legacy `JDEC_*` environment switches and assembly/goid plumbing, and updated
landing page & benchmarks.

- **Pure-Go configuration (`JDEC_*` & `internal/jdecenv` removed)**:
  - Removed all `JDEC_*` environment switches, legacy unreachable fallback paths,
    and `internal/jdecenv` (`go:linkname` / `.s` assembly goroutine-ID plumbing);
    `CGO_ENABLED=0` builds with zero assembly files and zero global env knobs.
  - Replaced ad-hoc env overrides with typed request-scoped `DecompileOptions`
    (`Mode`, `RetainUnprovedSource`, `DisableRewriteScheduler`, `Trace`) and
    CLI `decompile --mode compatibility|precision` and `--retain-unproved`.
- **Open-source `.class` algorithmic/compiler recovery**:
  - Extended generic witness inference (`genericMethodWitnessArgParamType`) with
    receiver/argument supertype projection, owner field generic signature lookup,
    array type-variable witness propagation, and bounded enclosing type-parameter casts.
  - Added constant-pool reflection guards (`hasJavaLangClassReflectionRef`) and
    `Method.getMethod` exclusion before `wrapFieldInitializerReflection`.
  - Allowed Java 11+ nestmate flat enum bodies without `MethodParameters` when
    the body allocation proof succeeds, plus extended `isEnumPureLiteral` forms.
  - Enabled retained Java 8 private-synthetic lambda parameter metadata recovery,
    constructor escaped scalar `$pack$` rewriting, and propagated checked `throws`
    in `Compatibility` + `RetainUnprovedSource` mode (`Precision` continues to reject).
- **Android DEX/APK lowering improvements (`dex2jar/lower`)**:
  - Retargeted virtual `java/lang/Object.clone()` calls onto the concrete array
    or subtype receiver when proven in application/array hierarchy (verified with
    live `javac` + `java -Xverify:all`).
  - Refined DEX web inference and `invoke-super` interface default/hierarchy lowering.
- **Post-cleanup v0.13.0 benchmarks (`CGO_ENABLED=0`, OpenJDK 21.0.2, `android-34.jar`)**:
  - **13 open-source algorithmic / compiler / numerical / crypto JARs (7,326 units)**:
    **99.1%** clean (`7,261 / 7,326`), `0` decompiler stubs, `0` `javac` syntax
    errors, with **8/13** (`xz-1.9`, `jheaps-0.14`, `asm-9.7`, `asm-tree-9.7`,
    `asm-analysis-9.7`, `asm-commons-9.7`, `antlr4-runtime-4.13.1`,
    `RoaringBitmap-1.0.6`) achieving 100.0% tree recompile + JVM `-Xverify:all`
    with 0 verify errors (`bcprov-jdk18on` 99.9%, `apfloat` 99.4%, `javaparser-core`
    98.0%, `jgrapht-core` 97.5%, `hipparchus-core` 96.0%).
  - **8 real-world production APKs (55,390 classes across 12 DEX 035–039 entries)**:
    `0` DEX class shells, `0` DEX method stubs, and `0` JVM `VerifyError` /
    `ClassFormatError` across all 55,390 classes (`55,286` ok, `104` `missing_dep`),
    **55,390 / 55,390** `.java` files emitted (`99.72%` of 290,978 concrete DEX
    methods structured, `0` whole-class stub files, `0` `javac` syntax errors).
  - Updated `site/index.html`, `README.md`, `README.zh-CN.md`, `BENCHMARK.md`,
    and `HARNESS.md`.

## Unreleased — 2026-11-10

Universal input containers across the Java archive and Android pipelines, plus
bounded failure recovery for malformed and partially unsupported inputs.

- Harden adversarial Java ecosystem boundaries: reject JImage count and
  decompression amplification before allocation, bound compact-cp reconstruction,
  reject truncated AES ZIP metadata, verify zero-valued CRC fields, and cover the
  cases with deterministic tests and fuzz seeds.
- Make flat and structured archive exports honor the same request context, work
  budget, byte/entry limits, and multi-release target. Flat export now propagates
  per-entry path/read/write failures instead of reporting success after partial
  output.
- Validate classfile minor/preview policy, JVM Code length, and all constant-pool
  links including unused version-gated constants before source recovery.
- Keep recovered DEX interface/annotation shells JVM-valid, preserve parameter
  annotations where representable, restore annotation-interface defaults, and
  bound JAR diagnostics with an explicit truncation record.
- Replace required PR JVM/compiler process matrices with sealed pure-Go algorithm,
  race, coverage, and SHA-256-pinned corpus gates. Live compiler, verifier,
  reflection, and behavior oracles remain in the explicit extended workflow.
- Cut required-gate startup: validate only the requested inventory group instead
  of listing every package in every test job, memoize `go test -list` per package,
  list packages with bounded parallelism, precompile race/coverage suites in
  parallel, and run up to four package test binaries concurrently. Run the
  instrumented external-APK inspect suite as concurrent race-only and
  coverage-only binaries so each check keeps full coverage of its own concern.
  Warm-cache times drop from ~78 s to ~17 s for algorithm, ~81 s to ~17 s for
  DEX, ~44 s to ~15 s for corpus, and ~26 s to ~9 s for the full inventory
  check. Test binaries remain separate processes with the same selectors,
  timeouts, clean environment, sealed event checks, and fail-closed coverage
  baseline. The exhaustive 797k-case stack-diagram test no longer allocates
  per-case frame snapshots, cutting its allocation from ~2.4 GB to ~0.6 GB.
- Extend required stability coverage without adding Java processes: the sealed
  inventory now lists `Fuzz*` targets and runs every seed corpus (classparser,
  decoder audit, DEX-to-JAR, DEX input, inspect, input kind, ZIP, JImage).
  Add a concurrent class decompilation under the race detector, pre-canceled and
  mid-flight cancellation checks that publish no source, and cross-process
  fingerprint comparison so source, diagnostics, records and hashes cannot
  depend on a process-local map hash seed. Gate times remain ~26 s for
  algorithm, ~15 s for corpus and ~16 s for DEX on a warm cache.
- Remove avoidable quadratic and repeated work: index Java exception starts and
  graph adjacency, render with builders, reuse nested archive filesystems, populate
  DEX blocks in one pass, index DEX allocations/annotations/debug locals, bound
  diagnostic collection, and propagate recovery dependencies with a reverse graph.
- Rework class analysis throughput. Sparse reaching definitions now keep canonical
  node-indexed immutable facts instead of converting every slot to pointer maps;
  unchanged unions and non-wide overwrites allocate nothing, definition order no
  longer needs sorting, and repeated queries allocate only the caller's result.
  A 32-slot/32-round production benchmark drops from ~11.6 ms / 10.5 MB / 72.5k
  allocations to ~2.9 ms / 1.77 MB / 1.36k.
- Replace exception-handler coverage set comparison with exact may-throw rank
  intervals plus a single-span sweep. Validation at 1,024 handlers drops from
  ~10.8 ms to ~0.58 ms while preserving nested/disjoint/crossing semantics,
  including multi-span union crossings.
- Memoize merge-point nearest-condition discovery and reuse control-flow
  validation for non-JSR methods, removing per-merge reverse walks and two of
  three full opcode validation scans. Index opcode PCs and stack-operand uses for
  array/constructor proofs, and make the nested-array fixpoint reuse one use index
  per pass.
- Add an exact-topology statement dominator/post-dominator cache. Unchanged
  topology refreshes are ~4.6x faster for dominators and ~11.2x for
  post-dominators; scalar dominance queries allocate nothing. A randomized
  differential test checks 10,500 topologies against fresh computation.
- Remove the remaining class-analysis allocation hot spots. The dominator tree
  now reuses its map and child slices across topology epochs; loop exit BFS uses
  index-based scratch storage instead of a visited map sized for the whole
  reachable graph; reaching-definition unions share the incoming set when one
  side is a subset; switch jump-only targets are memoized because switch tables
  are analyzer-owned and never rewritten; protected loop bodies clone under one
  read lock; and per-name `\bname\b` regex compiles are replaced by an exact
  literal word scanner (randomized equivalence test against Go regexp). On the
  7 KB `FMParserTokenManager` class decompilation drops from ~4.45 s to ~3.81 s,
  allocations from 10.75 M to 7.92 M and allocated bytes from 1.54 GB to
  1.07 GB; `FMParser` drops from ~0.75 s to ~0.59 s and loop structuring from
  ~0.45 s to ~0.40 s.
- Add an ordered, conservative Compatibility rewrite scheduler. Seventeen audited
  rules skip only when their own required literals are absent; applicability is
  rebuilt after every accepted rewrite, SHA-256 state is carried forward, and the
  full rule order, diagnostics, hashes and repeated entries are locked by tests.
  A near-miss rewrite pipeline is ~11x faster with ~1290x fewer allocated bytes.
- Add an ambient-environment fast path. `jdecenv.Get` no longer parses the
  goroutine stack when the queried `JDEC_*` key is absent from every active
  snapshot and the process environment; the common lookup drops from ~4 µs to
  ~35 ns. Keys that are actually overridden keep the full goroutine-local path.
- Eliminate cold-start platform metadata work. `java/lang/Object` metadata is a
  verified static table derived from the pinned catalog, and the constructor
  archive no longer decodes the 11 MB invocation catalog at runtime; catalog
  consistency remains a pure-Go release test. A tiny single-class decompile drops
  from ~208 ms / 38.6 MB / 354k allocations to ~7 ms / 0.16 MB / 2.6k allocations.
- Replace the per-opcode slice-index-to-offset map with a compact opcode-Id
  offset slice. A large class drops from ~272 MB to ~237 MB total allocation and
  `ParseOpcode` from ~100 MB to ~77 MB. Add shared scalar `SemanticCFG.Dominates`
  for proof callers, and replace `circleElementSet`'s locked `utils.Set` traversal
  with plain map/slice state.
- Measured T32 end-to-end changes: loop 10.4 → 4.1 ms, handler-dense 7.25 →
  3.59 ms, slot 17.3 → 6.2 ms, render 4.67 → 1.02 ms; the Fastjson large-class
  seed drops from ~1.37 s to ~0.83 s.
- Repack `OpCode` from 392 to 320 bytes by grouping pointer/slice fields before
  flags and removing three never-read fields. The Fastjson seed drops from
  ~237 MB to ~212 MB total allocation, with `ParseOpcode` from ~77 MB to ~67 MB.
- Replace DEX reference analysis's dense `[]map[string]bool` with a sparse map of
  immutable sorted descriptor sets. A fixpoint block-copy benchmark changes from
  ~10.7 ms / 13.7 MB / 221k allocations to ~1.55 ms / 1.59 MB / 1.2k
  allocations (about 6.9x faster, 8.6x less memory, 189x fewer allocations).
- Shrink `ir.Category` from 32 to 24 bytes by using existing alignment padding,
  reducing a maximal dense category table by 25%.
- Pre-size DEX debug local/position tables within bounded hints; the 8192-local
  debug parse drops from ~5.87 MB to ~5.49 MB allocation.
- Parse each DEX once during archive inspection: the multidex hierarchy and
  per-class verdicts now share the same immutable `model.File` instead of
  parsing every DEX twice.
- Precompute post-dominator set cardinalities once instead of recalculating a
  bitset popcount for every immediate-parent candidate, changing extraction from
  `O(n·candidates·words)` toward `O(n·words + n·candidates)`.
- Replace the rewrite loop's repeated `slices.Contains` membership scans over
  try/if/switch/while node lists with indexed sets, removing an avoidable
  `O(nodes²)` component before any rewriting work.
- Build loop reverse adjacency with one node-index map and exact-capacity
  indexed slices. The `circleElementSet` allocation hotspot drops from ~30.6 MB
  to ~14.0 MB in the large-class profile.
- Replace arm64's goroutine-identity fallback with the runtime `g` register.
  `jdecenv.Goid` previously formatted the complete goroutine stack through
  `runtime.Stack` on every ambient lookup; `ReplaceVar` alone made that 40% of
  class-analysis CPU on Apple Silicon. An overridden `jdecenv.Get` drops from
  ~4 µs to ~23 ns, and the FMParser regression class decompile from 4.51 s to
  1.47 s.
- Restore shielded Java literals and comments in one linear marker pass instead
  of one `strings.ReplaceAll` per span. The previous loop was O(spans × source)
  and accounted for 445 MB of copying in the FMParser profile. A differential
  test against the sequential implementation covers duplicated, reordered,
  deleted and wrapper-mangled markers, with an exact fallback for overlapping
  matches. Hoist the throw-type-variable regexes out of their per-line loop.
- Cache loop bodies and loop-exit searches for the analysis-only window between
  graph mutations, and let `LoopJmpRewriter` reuse the scan's answers when its
  two pre-rewrites changed nothing. A 7 KB, 60-loop class drops from
  7.78 s / 4.79 GB / 38.6M allocations to 1.70 s / 635 MB / 3.55M allocations.
  The cache is disabled whenever protected retry boundaries could mutate node
  state, and parity with the uncached rewriter is locked by a kill-switch test
  on loop-bearing class fixtures.
- Index statement dominance queries with child-to-parent links instead of a
  recursive subtree walk, preserve the old walk for non-tree test maps, and
  reuse the cached immediate-dominator analysis without a defensive deep copy.
  Rebuild successor lists with two flat generation-stamp arrays instead of one
  dedupe map per source node. `circleElementSet` reuses its index map, slices
  and reverse adjacency across queries and no longer sorts every loop body.
- Linearize switch-case jump-only detection. The loop-exit and switch-merge
  passes asked `switchCaseHasOnlyJumpEntries` once per case target, and every
  query rebuilt the entire ordered-map key/value snapshot: O(cases²) time and
  allocation. One pass now derives the per-target predicate straight from the
  prepared tables. On the 117 KB FMParserTokenManager class this alone drops
  decompilation from 24.8 s / 21.9 GB / 45.2M allocations to
  10.4 s / 8.7 GB / 43.0M.
- Stop the per-load slot-reaching repair search as soon as it sees the current
  definition or a second distinct reaching definition; the previous backwards
  BFS always explored the whole graph to prove uniqueness. Reuse a
  generation-stamped visited map and queue across queries, and reuse the loop
  analysis scratch even when protected-retry boundaries keep the body memo
  disabled. FMParserTokenManager falls to 7.9 s / 3.65 GB / 17.7M allocations
  (3.1x faster, 6.0x less memory, 2.6x fewer allocations). Differential tests
  compare the one-pass switch predicate with the per-target query and the
  early-exit reaching query with the map-returning oracle.
- Split loop bodies into a topology-only base set and the protected-retry
  augmentation. Methods with protected ranges keep the final set uncached, but
  the base traversal now survives rewrite steps: the statement snapshot diff
  invalidates only loops whose dominator subtree or immediate adjacency changed,
  added/removed nodes and irreducible CFGs invalidate conservatively, and a body
  with no protected node shares the cached set. Bodies that do have protected
  retry boundaries clone before augmenting, preserving every `ProtectedEnd`
  side effect.
- Answer the per-load reaching-store repair from the sparse reaching facts
  instead of another backwards BFS; the structural Source walk remains only as a
  fallback when the SemanticCFG does not know the opcode. Charge visited opcodes
  against `CounterGraphScans` in batches so a pathological slot-reuse method
  fails closed instead of searching without bound.
- Reuse the mutable analysis graph, its edge storage and successor tables across
  topology epochs, and cache the child-to-parent dominance index across rewrite
  steps. `commonLoopExit` reuses generation-stamped distance maps and queues,
  exclusive-terminal tests take a cached node-live predicate, and protected-body
  augmentation no longer calls `Set.List`.
- FMParserTokenManager now decompiles in 4.8 s / 1.79 GB / 14.2M allocations,
  down from 24.8 s / 21.9 GB / 45.2M (5.2x faster, 12.2x less memory, 3.2x fewer
  allocations). FMParser, JSONReaderUTF16 and the loop-structuring fixture also
  improve to ~0.78 s, ~0.91 s and ~0.47 s. New tests cover localized loop-base
  invalidation and compare the dataflow reaching query with the structural walk.

- Harden DEX IR decoding: validate switch and fill-array payload targets with
  signed/`uint64` arithmetic before indexing, reject negative, wrapped, and
  final-word payloads, and cap instruction×register analysis state before
  allocation instead of amplifying memory from an admitted DEX.
- Add explicit DEX failure policy APIs: `DexToJarWithOptions`,
  `DexFileToJarWithOptions`, and `DecompileDEXFileWithPolicy`. The existing
  strict APIs remain transactional and unchanged. `--stub-methods-only` permits
  verifier-safe stubs for recognized method-local capability gaps;
  `--best-effort` additionally recovers class failures through fresh
  declaration-preserving, reduced-metadata, and minimal shells. Dependency
  recovery propagates from minimal superclasses/interfaces, and unsupported
  static initializers fail closed through a throwing `<clinit>`.
- Successful degradation reports `partial` with a nil error. Partial JARs carry
  deterministic `META-INF/javajive/diagnostics.json`; recovered classes carry a
  bounded `JavaJiveRecovery` attribute that the decompiler renders as leading
  source comments. Malformed containers, whole-file validation failures,
  resource limits, and internal failures still abort.
- Add `--best-effort` and `--stub-methods-only` to `dex2jar` and Android
  `decompile`; the default remains strict.
- Isolate Java archive class failures: malformed and future-version class
  entries become diagnostic fallback `.java` files while other classes continue.
  Structured `ArchiveEntryReport` now carries `status`, `stub_methods`, and
  `diagnostics`, distinguishing complete, partial, and fallback sources.
  Resource/cancellation failures still terminate the request.
- Make real external-corpus and JDK/JLink integration tests explicit local
  evaluations (`JAVAJIVE_EXTERNAL_EVAL=1`,
  `JAVAJIVE_JIMAGE_INTEGRATION=1`). Required PR CI keeps small synthetic
  container, archive-containment, DEX-policy, and no-panic regressions.
- Add `internal/inputkind`: classify inputs by content magic, then archive
  structure, and only then the filename extension. Renamed APK/APKS/JMOD/AAR
  files now reach the correct pipeline.
- JMOD: strip the four-byte `JM\x01\x00` prefix when opening a local archive and
  when recursing into nested JMOD entries, so JDK module images decompile as
  ordinary archives.
- AAR and PAR: accept both as Java archives. `classes.jar` and `libs/*.jar` in
  AAR inputs are decompiled through the existing nested-archive path.
- Fix flat archive export for nested JARs. `DumpToLocalFileSystem` now resolves
  raw bytes through `JarFS.ReadRawFile` and recovers the physical `.class` name
  behind UnifiedFS's virtual `.java` entries. WAR `WEB-INF/lib`, EAR `EAR/lib`,
  AAR `classes.jar`, fat-JAR `BOOT-INF/lib`, and arbitrary JAR-in-JAR layers
  export sources instead of logging `create child node failed`.
- Android split bundles: `.apks` / `.xapk` / `.apkm` / `.apkx` walk nested
  `.apk` entries, prefer `universal.apk`, skip resource-only splits, and merge
  identical classes across splits. Conflicting definitions fail the conversion.
- Android App Bundles: `.aab` translates every `<module>/dex/classes*.dex`
  entry across base and feature modules.
- Add bounded nested-container limits (`MaxTotalAPKSize`, `MaxNestedAPKs`) and
  global DEX count/size checks across all collected sources. The default
  nested-APK bound is 512, enough for bundletool split bundles with hundreds of
  resource/config APKs.
- Add a native `jimage` package for JDK 9+ runtime images (`lib/modules`,
  `.jimage`): parse the header, redirect/offset tables, attribute streams,
  string table, and resources on demand; inflate `zip`-compressed resources with
  zlib. `JImageToJar` and `OpenJImageFile` expose the format.
- `decompile` / `DecompileArchive` convert a JImage into a package-layout JAR
  view and reuse the flat or structured exporter. The new `jimage2jar` CLI
  subcommand exposes the conversion directly. Class resources are exported
  at package paths; `module-info.class` and non-class resources keep their
  module prefix. `inspect` reports `jimage` with per-resource hashes and
  compression state.
- Support `compact-cp` (constant-pool string sharing): reconstruct externalized
  UTF8 and descriptor entries, including `L;` type tokens, long/double slots,
  and the trailing class body. Reconstructed classes are byte-identical to the
  uncompressed image. Big-endian JImages (`jlink --endian big`) are supported
  too.
- Add pure-Go unit tests for compressed-index decoding and compact-cp constant
  pool reconstruction, plus opt-in `jlink --compress=1` and `--endian big`
  integration tests.
- Add `testdata/external` with real Tomcat WARs, bundletool APK/AAB/APKS
  (universal and a 181-APK split bundle), an AndroidX AAR, Androguard/Apktool/
  dex2jar fixtures, and synthetic XAPK/APKM/EAR containers. Tests classify,
  inspect, decompile, and translate every sample; malformed truncations assert
  no panics.
- Add fuzz seed corpora for the input classifier, JImage and compact-cp readers,
  `inspect`, and Android container parsing.
- Required CI runs small synthetic container/JImage tests and focused archive
  class-containment regressions; real external samples and JLink generation are
  opt-in local evaluations.
- `inspect` reports `jmod` / `jimage` / `aar` / `ear` / `par` / `apks` /
  `xapk` / `apkm` / `aab`, and records nested APK or AAB module DEX provenance.
- CLI `decompile` and `dex2jar` route by detected container instead of file
  extension; `--structured` now rejects Android containers with a clear error.
- Add classifier, container-parser, flat-export, JMOD/AAR/PAR, JImage, inspect,
  and end-to-end JAR tests for the new inputs, including real JDK
  `lib/modules` and `jlink --compress=2` images.

## Unreleased — 2026-11-06

Complete real-application DEX translation.

- Discover constructor sites from the register categories: an allocation's
  constructor is any direct `<init>` call whose receiver still holds that
  allocation. This is path-sensitive, so conditional constructors with
  different arguments on different branches work, and an allocation that is
  never constructed (dead API outlines) no longer fails the class.
- Capture the value of a field store that DEX places before `super()` into a
  fresh local, and emit the store after delegation, so the stored value
  survives register reuse. Constructor delegation accepts `this` aliases
  created by any move opcode, aliases retired by redefinition, and branches
  before delegation when the deferred stores dominate the constructor call.
- Model exception edges precisely: only instructions that can throw dispatch
  to a handler, the handler entry merges the register state at the start of
  each protected instruction, handler live-ins are made live in the protected
  blocks, and the backward constant analysis injects handler demands at those
  instructions. Registers that are dead at a throw point no longer conflict.
- The reference analysis uses the same exception entries, ignores unreachable
  blocks, and only requires a reference value for object array stores, since
  `aastore` performs the runtime element check.
- Array element typing follows the opcode family; a tracked component that
  contradicts the opcode (a stale descriptor from another lifetime) no longer
  rejects the method.
- Interfaces with static or default methods are emitted as Java 8 class files
  when every method is branch-free and handler-free (the translator does not
  emit stack maps), and interface method access is validated per version.
- On the Termux APK all 2,696 classes and on the F-Droid APK all 19,701
  classes now translate strictly (100%).

## Unreleased — 2026-11-06

Translate switches, array literals, monitors, and discarding exception handlers.

- Decode switch and fill-array-data payloads as data instead of rejecting the
  code stream. `packed-switch` carries a `first_key` followed by its targets,
  `sparse-switch` carries a key array followed by a target array (sorted on
  output), and
  `fill-array-data` carries its element width and raw bytes.
- Lower packed switches to `tableswitch`, sparse switches to `lookupswitch`,
  and array literals to element stores selected by the array register's flow
  type, so `int[]`, `byte[]`, `float[]` and `double[]` literals keep their
  values.
- Lower `monitor-enter`/`monitor-exit` directly; synchronized bodies and the
  handler that releases the monitor and rethrows are JVM-verified.
- Accept exception handlers that never bind the caught exception. DEX only
  makes the exception available through `move-exception`, so a handler without
  one discards it; the JVM still pushes it, and a `pop`/`goto` trampoline
  discards it before the shared handler block runs.
- Allow unreachable trailing blocks: DEX emits dead code after a terminator,
  and it is emitted without being verified or executed.
- Replace the reference descriptor of allocation aliases at `new-instance` and
  the constructor instead of merging it with an earlier register lifetime.
  This fixed false "not provably assignable" rejections for reused registers.
- Prove assignability for types declared in the application and accept
  relations whose expected type is outside it: the platform hierarchy the
  input was verified against is not in the DEX. Reference arrays are covariant
  in their components; primitive arrays stay invariant.
- Resolve `invoke-super` targets through the application superclass chain
  instead of requiring the direct superclass, and accept any DEX access flags
  on `<clinit>` (the JVM ignores them).
- Leave an unresolved array register untouched during the category fixpoint
  instead of merging an empty reference into it; the empty category used to
  poison later passes and produce spurious join conflicts.
- Walk invoke arguments by register words in the reference analysis, so the
  second half of a long or double argument is not checked as a reference.
- Model exception edges precisely: a handler entry merges the register state at
  the start of every protected instruction, and the backward demand analysis
  injects handler demands at those instructions instead of at the protected
  block exit. Definitions that happen after the last throwing instruction no
  longer leak into the handler.
- Compute block reachability after exception edges are added, and ignore
  unreachable predecessors when joining register categories.
- Read sparse switch payloads as a key array followed by a target array, and
  treat nested reference arrays as covariant in their components.
- Validate each DEX file once per conversion instead of once per method. The
  per-method whole-file check was quadratic: inspecting the F-Droid APK
  (19,701 classes) went from over 40 minutes to 15 seconds, and the Termux APK
  from 135 seconds to 4 seconds.
- On the Termux APK this raises strictly translatable classes to 2628 (97.5%);
  on the F-Droid APK (19,701 classes) to 17,431 (88.5%).

## Unreleased — 2026-11-06

Translate long, float and double register values.

- Add `Long`, `Double` and `Float` register categories. A category-2 value
  reserves two JVM local slots, so the register pair can never collide with an
  unrelated value in the second half.
- Model DEX constants as raw bit patterns of a known width: a 32-bit constant
  can become an int or a float, and a 64-bit constant a long or a double. A
  backward demand analysis over the CFG resolves each constant definition from
  its use sites, so `const-wide` feeding a `double` operation materializes a
  `CONSTANT_Double` even when definition and use sit in different blocks.
- Support `move-wide`, `move-result-wide`, `return-wide`, all `const-wide`
  forms, float/double/long comparisons, every long/float/double arithmetic and
  conversion opcode, wide fields, and wide array elements. Array element
  opcodes are selected from the array register's flow type, which also makes
  `aget`/`aput` on `float[]` emit `FALOAD`/`FASTORE`.
- Add `CONSTANT_Long`, `CONSTANT_Float` and `CONSTANT_Double` to the class
  builder, including the unusable second constant-pool slot a long or double
  occupies, plus `ldc2_w` and wide `ConstantValue` attributes.
- Fix invoke result typing: `move-result*` stores the result with the category
  from the callee prototype and the move-result definition instead of the
  register's pre-invoke category. Previously a reference result stored into a
  fresh register emitted `istore` and failed JVM verification.
- On the Termux APK this raises strictly translatable classes to 1657 (61.5%).

## Unreleased — 2026-11-06

Add DEX try/catch exception-flow translation.

- Validate the DEX try table: protected ranges must end on instruction
  boundaries, handler addresses must be instruction boundaries, handler types
  must be object descriptors, and empty or out-of-range items are rejected with
  precise diagnostics.
- Make every handler entry a basic block and add exception edges from the
  protected blocks, so liveness, definite assignment and value-category
  analysis see the same control flow the JVM will.
- `move-exception` is decoded and modelled as the definition of the caught
  exception (typed `java.lang.Throwable`), and must open a handler block.
- Lowering emits the JVM exception table preserving DEX handler order (typed
  handlers first, then catch-all), stores the dispatched exception at handler
  entry, and labels try boundaries independently of debug metadata.
- Lowering now consumes the IR's single use/define table instead of keeping a
  second copy, which is what made `move-exception` look like a register read.
- On the Termux APK this raises strictly translatable classes to 1433 (53.2%).

## Unreleased — 2026-11-05

Complete the reverse-engineering toolchain for nested archives and real DEX input.

- Fix WAR/EAR export: every `WEB-INF/lib/*.jar` and `EAR/lib/*.jar` layer is
  decompiled instead of being read from the outer ZIP. Structured export
  (`decompile --structured`, `DecompileArchiveWithOptions`) separates
  `sources/`, `resources/`, and byte-exact `archives/`, with per-entry and
  per-nested-archive provenance. The WSO2 portal WAR goes from 0 to 944 source
  files and the Jenkins WAR from 1 to its full nested inventory.
- Add `javajive inspect INPUT --format json`: read-only inventory, multidex
  provenance, deterministic DEX disassembly, per-class strict translation
  verdicts, and precise first-blocker diagnostics. `--disassembly=false`
  keeps large-application reports small without changing verdicts.
- Admit real DEX metadata: decode `debug_info` into `LineNumberTable`,
  `LocalVariableTable`, and parameter names; decode annotation directories and
  emit user annotations, `Signature`, `Exceptions`, `InnerClasses`,
  `EnclosingMethod`, `AnnotationDefault`, and `SourceDebugExtension`; emit
  `SourceFile` and `ConstantValue` for integer and string static fields.
  Malformed debug metadata degrades to "no debug information" instead of
  rejecting the class.
- Gate DEX versions by validated evidence instead of the exact 035 string:
  037/038/039 are accepted only when `map_list` proves the file carries no
  call-site, method-handle, or hidden-API sections, and rejections name the
  exact section or opcode.
- Validate header Adler-32/SHA-1, prototype shorties, `outs_size`, direct/virtual
  membership, and initializer access flags; accept DEX-compliant
  `ACC_CONSTRUCTOR` on `<clinit>` and array method owners such as `[I.clone()`.
- Extend the supported DEX subset with `filled-new-array`,
  `filled-new-array/range`, and boolean/byte/char/short array element access.
- Keep `dex2jar` transactional: unsupported semantics still produce no JAR and
  no substitute methods; the real-world `arsylk-dexfile-tiny.dex` fixture now
  converts end-to-end.

## Unreleased — 2026-11-03

Add a native, pure-Go DEX/APK-to-JAR path as a strict first vertical slice.

- Add deterministic in-memory and atomic file conversion through `DexToJar` and
  `DexFileToJar`, plus direct source output through `DecompileDEXFile` and the
  CLI `dex2jar` / DEX-aware `decompile` commands.
- Cover standard DEX 035 ordinary integer/reference control flow, fields and
  invokes, safe constructor initialization, and basic arrays. Translation is
  transactional: unsupported input fails the whole product and never emits
  fallback method stubs.
- Treat APK input as multidex code input only: translate canonical
  `classes*.dex` entries, not resources or native libraries.
- Keep the initial boundary explicit: try/catch and monitors; float, long, and
  double operations; switches, payloads, and filled arrays; DEX 038+ dynamic
  invokes; annotations/debug metadata; and CompactDex remain unsupported.
- Recover normal-edge JVM irreducible regions with deterministic state dispatch,
  including multiple entries, switch entries, multiple exits, and irreducible
  kernels nested in natural loops. The checked-in major-49 corpus verifies original,
  reviewed-equivalent, and rebuilt behavior without requiring identical bytecode.
  Constructors, exception-entry, monitor, uninitialized-object,
  non-empty-stack-boundary without a stable carrier, and uninlined `jsr`/`ret`
  regions remain explicit unsupported boundaries.
- Fix shared-exit handoff for irreducible regions whose pre-loop predecessors
  cannot be consumed as an ordinary loop guard. A synthetic skip flag keeps the
  dispatcher loop skippable while an acyclic gate preserves per-case switch
  breaks; this removes a silent miscompile for switch-default and entry-chain
  exits. Single-exit corpus sources are unchanged.
- Hoist cross-case dispatcher locals to the method root with a type-default
  initializer, fixing rebuilt sources that javac rejected as possibly
  uninitialized. The pass reuses the original variable identity and is gated by
  `JDEC_DISPATCH_LOCAL_HOIST_OFF`.
- Collapse irreducible exits that converge on one shared post-exit continuation
  into a single dispatch exit. Each member exit carries its state prefix into
  the exiting case body; the shared continuation executes once after the loop
  and reuses the skip guard for pre-loop predecessors.
- Add an opt-in adversarial classfile evaluation suite and a CI gate covering
  real javac shapes, irreducible boundary behavior, scale, and malformed input.
- Reject classfiles outside the supported major-version range (45..65) at
  decompile requests while keeping `Parse` permissive for structural
  inspection. Validate bytecode constant-pool operands before stack simulation,
  so a missing or wrong-kind constant produces a structured
  `invalid_constant_pool_reference` method diagnostic instead of a recovered
  runtime panic.

### Complex JAR hardening

- Recover stack-carried values at acyclic control-flow joins. Java switch
  expressions and ordinary shared-return joins now write the selected arm into
  a synthetic local; previously the decompiler emitted empty cases and silently
  returned only one arm. Null arms, try-protected arms, and joins whose
  producers are themselves ternaries are included.
- Do not classify a multi-source join whose value producers are independent
  switch arms as a ternary. The ternary combiner treated all arm conditions as
  one routing tree and dropped every arm except the one it picked; these joins
  now use the stack-phi path.
- Render int-to-boolean argument coercions through the streaming writer so a
  request output budget cannot reject an otherwise valid method.
- Give those synthetic join locals one method-root declaration before variable
  naming, so a value defined first inside a guarded arm cannot acquire sibling
  names.
- Forward variable rebindings through the `typeSwitch` selector/restart closure
  and render it through the request output budget, fixing colliding
  pattern-switch locals and bounded-render failures. The rendered no-match
  sentinel is `labels.length`, not `-1`, so a `case null` arm is no longer
  aliased with the default arm.
- Reconstruct a source-level pattern switch only when its value is the method
  return. A pattern switch nested in a loop or stored to a local now keeps the
  surrounding statements and uses the core dispatcher.
- Label direct switch-case breaks when a switch is the whole infinite-loop body,
  so the loop exits and the post-loop continuation stays reachable.
- Preserve record `implements` clauses when removing `extends Record`; emit an
  explicit canonical constructor when a compact constructor would contain an
  illegal `return`; and align canonical-constructor access with a flattened
  record's rendered visibility.
- Stop rendering private interface methods as `private default`, and materialize
  discarded static field reads in a boolean sink so `getstatic; pop` remains
  legal Java without losing class initialization.
- Accept modern enum constant-body classfiles (Java 9+ direct forwarding and
  `NestHost`; Kotlin's `java/lang/Object.clone` array encoding).
- Reconstruct Kotlin enums that publish their backing array through
  `EnumEntriesKt.enumEntries($VALUES)`: the `$ENTRIES` read is certified, the
  erased backing field is regenerated as `values()`, and `getEntries()` keeps
  declaration order and identity. Kotlin stdlib whole-class stubs drop from 29
  to 8 in the external stress observation.
- Resolve nested-type spelling from the archive's own emitted sibling units
  before applying stdlib dotted shortcuts, so Kotlin's flat `Outer$Inner`
  classes compile while external `java.util.Map$Entry` stays dotted.
- Add an opt-in large-method analysis budget: `DecompileOptions` values above
  1,000,000 scale the derived graph/scan/set/node caps up to 64× (64M ceiling),
  and the new `DecompileArchiveWithAnalysisBudget`,
  `DecompileDEXFileWithAnalysisBudget`, `NewJarFSFromLocalWithAnalysisBudget`
  and CLI `-analysis-budget` route the same policy through archives, DEX
  translation and single classes. The default policy is unchanged.
- Reconstruct Java 21 record deconstruction pattern switches instead of
  failing closed. T21 certifies javac's shared `Throwable`/`MatchException`
  handler, reads the target record's declared component list, emits
  `case Record(component...)` patterns, and reproduces the compiler default
  throw. Nested record components reconstruct recursively, array components
  keep a `T[]` binding, and the compiler default throw is emitted explicitly.
  The adversarial shape compiles, verifies and matches runtime behavior; a
  generated 3-round corpus exercises 1-3 records with 1-3 primitive components
  per case, plus nested and array component cases.
- Recover switch-expression joins in constructor bodies by placing the
  synthetic join local immediately after the `this()`/`super()` delegation.
  Joins in the constructor prefix (for example a switch expression passed to
  `super(...)`) have no Java statement form and now fail that method closed
  with a diagnostic instead of emitting empty cases that lose the value.
- Reconstruct `module-info.class` as a real source module declaration instead
  of a comment: `open module`, `requires` transitive/static, `exports ... to`,
  `opens ... to`, `uses`, and `provides ... with`. Fix the value-receiver
  `ConstantModuleInfo`/`ConstantPackageInfo` readers that left module and
  package names empty. The modular JAR fixture now compiles and runs with
  identical classpath and module-path behavior.
- Add `test/complexjar` with seven round-trip JARs (Java 21 features,
  control-flow torture, Java 8 legacy, 100-class scale, multi-release, module,
  and packaged irreducible classes) covering decompile → tree recompile → JVM
  verify → behavior comparison, plus Java 21 adversarial source shapes in the
  existing CI-gated suite. See `test/complexjar/REPORT.md`.

### Algorithm deepening

- Add a two-pass source typing pass. Pass one collects each VarUid's
  declaration and assigned value types; pass two derives a common supertype
  through the archive hierarchy and retypes only when every structural use
  accepts it. Member/array receivers, ternary arms, lambda captures and opaque
  values veto a retype; solved def-use webs and parameters are untouched.
- Use MethodIR/SSA as production stack-join evidence. A primitive/reference
  contradiction between the SSA phi and the expression-level join type now
  fails the method closed with a structured diagnostic; unsupported SSA inputs
  preserve the existing structural proof.
- Solve shared-handler branch results by common supertype instead of exact
  source-type equality, allowing heterogeneous but assignable results while
  preserving exception-table gaps and terminal-handler proofs.
- Normalize top-tested loop lowering into `while`/`for` forms when the body has
  no unlabeled continue and a declaration does not escape. Labeled loops and
  ambiguous bodies are untouched; `ForStatement` renders its condition and body
  with standard indentation.
- Add a generic method type-variable constraint solver for bare formals:
  repeated occurrences meet at a hierarchy LUB, null contributes no bound, and
  nested invariant occurrences fall back to the strict structural binder.
- Extend the finally proof and its cleanup-binding walker across normalized
  `while` and `for` loops. Loop-form normalization previously changed a
  protected `do-while` after the finally flag proof had been written for that
  only loop form, so a safe finally could remain desugared and duplicate close
  or cleanup effects. The proof now validates condition/init/update coverage
  and loop ownership for all three statement forms.
- Replace the blanket empty-stack gate for irreducible state dispatch with a
  per-word carrier certificate plus a target-merge certificate. Constants and
  materialized locals always cross; an effectful word may cross only when its
  producer reaches the boundary through instructions with no observable effect.
  A target with unequal incoming words must use a materialized stack-phi local.
  Carried constants, static reads, helper calls, reference values and equal
  category-2 constants now recover, while a field read carried across a
  mutating call and unequal literal merges fail closed instead of silently
  changing behavior. The adversarial matrix adds the recovered shapes and six
  fail-closed barriers, including a stale local-slot overwrite and a multi-word
  merge with a differing lower word.
- Add generated loop, SSA-contradiction and generic-constraint regression tests;
  the 38-JAR tree profile remains unchanged on commons-codec, fastjson2, guava
  and spring.

## v0.4.0 — 2026-09-19

Preserve bytecode semantics and separate decompilation results from independent
compilation, JVM verification, and runtime observations.

- Fix signed switch/default identity, wide branches and local accesses,
  exception-handler ownership, loop exits, reference joins, and array side effects.
- Add `DecompileWithOptions` with precision/compatibility modes, method-local
  analysis budgets, type resolution, rewrite provenance, and degradation diagnostics.
  Existing APIs retain compatibility behavior.
- Add immutable instruction-flow/reaching-definition analysis; remove selected
  guessed source repairs and isolate concurrent request and synthetic-catch state.
- Add 250 isolated semantic round trips to the JDK 17 and 21 CI matrix, with original
  classes absent from rebuilt classpaths and separate compile/verify/runtime records.
  Cover legal wide bytecode, malformed decoder inputs, determinism, and race checks.
- Preserve full OS/Go test coverage while sharding the large race corpus without
  reducing determinism repetitions. Cache persistent stack depth for O(1) Size.
- Repair nested JSR expansion, reference-web declaration types, constructor and
  assignment ordering, retry/cleanup regions, catch identity and Kotlin monitor boundaries.
- Enforce all 38 historical JARs in CI with 174 SHA-256-pinned artifacts. Local
  comparison records zero new regressions, retaining all 20 compile-clean baseline
  JARs and increasing full compilations to 26; 4 existing stubs remain.

The historical v0.3.0 benchmark below is not current semantic acceptance evidence.
See the [complete corpus results](docs/historical-jar-audit.md) and
[implementation boundaries](docs/decompiler-semantic-audit.md). Full operand-stack
SSA and general type constraints remain incomplete; irreducible restructuring is
limited to the audited normal-edge, stack-empty region described above.

## v0.3.0 — 2026-09-05

34-jar tree-zero: the original 8 benchmark jars plus 6 expansion jars and 20
typical libraries all decompile, tree-recompile with 0 `javac` errors,
repackage, and pass external JVM `-Xverify:all`.

- **Tree-clean 18,759 / 18,759** flattened units across 34 libraries. Syntax
  errors remain 0.
- **Full round-trip on 34/34** (locked in `provenClean`):
  original 8 (codec / gson / lang3 / jsoup / snakeyaml / fastjson2 / guava /
  spring-core), expansion 6 (jackson-databind / okhttp / collections4 / netty-handler /
  log4j-core / protobuf-java), and twenty typical libraries (asm, joda-time,
  commons-io, commons-compress, httpclient, slf4j-api, logback-core, caffeine,
  rxjava, javassist, xstream, commons-math3, HikariCP, jedis, junit, assertj-core,
  picocli, commons-pool2, zxing-core, freemarker).
- Self-hosted algorithm round-trip still **14/14** byte-identical.
- Dump reconstructs for the 20-jar remainder (boolean-zero, int-as-boolean,
  empty-synchronized missing return, checked-exception catch unions, `$closeResource`
  throws, and per-library remaining families), all kill-switched.

## v0.2.0 — 2026-09-04

8-jar tree-zero: every benchmark jar decompiles, tree-recompiles with 0 `javac` errors,
repackages, and passes external JVM `-Xverify:all`.

- **Tree-clean 4,487 / 4,487** flattened units across commons-codec 1.15, gson 2.8.9,
  jsoup 1.10.2, snakeyaml 2.2, fastjson2 2.0.43, commons-lang3 3.12.0, guava 28.2-android,
  spring-core 5.3.27. Syntax errors remain 0.
- **Full round-trip** on all 8 (locked in `provenClean`): codec 107/107, gson 199/199,
  lang3 346/346, jsoup 241/241, snakeyaml 233/233, fastjson2 689/689, guava 1892/1892,
  spring 952/952 verify.
- Rebuilt previously stubbed `Monitor.enterWhen(Guard,long,TimeUnit)` and
  `InetAddresses.textToNumericFormatV6` (`JDEC_LEAKED_EXCEPTION_SENTINEL_OFF`).
- Self-hosted algorithm round-trip **14/14** byte-identical (was 5/5).
- Generic/CFG reconstructs that zeroed guava and spring (factory raw-return bridges,
  enclosing type-var arg casts, diamond+try sentinel reconstruct, switch-break missing
  return, method-ref FI casts, objenesis NSME wrap, and the rest of the kill-switched
  dump/rewriter chain).

## v0.1.3

Prior tagged release on `main`.
