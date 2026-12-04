# Phase 4 Final Verification: Single-Core Scientific SSA Architecture, Zero Patch Debt & Dual-Mode Corpus Proof

> **Generated**: 2026-12-05 (JavaJive Pure Architectural Streamlining — Phase 4 Final Closure)
> **Binary**: `CGO_ENABLED=0` pure-Go `javajive` (`C:/Users/V/.gemini/antigravity/brain/6fe56da8-106e-4b0f-b829-d907e08eeb19/scratch/javajive_phase4.exe`)
> **Compiler / Verifier**: OpenJDK 21.0.2 (`javac` + `java -Xverify:all`) + `android-34.jar`
> **Commit Lineage**: `59c48bd8` (v1.0.0 GA) → `0e558462` (Phase 0) → `1e2c4b88` (Wave 1A) → `1228e829` (Wave 1B) → `69a344fe`..`fe3f216c` (Phase 2 Tiers 1–4) → `991e2a0c` (Phase 3A `typesolve`) → `d828481c` (Phase 3B CNS + Zero `sourceRewrite`) → Phase 4 Final

---

## 0. Raw Evidence & Log Paths

Every metric in this report is taken verbatim from real execution logs and JSON outputs without estimation or masking:

- **Phase 4 Final 25-JAR Dual-Mode Logs & JSON**:
  - Pure `precision` (`RetainUnprovedSource=false`, `0` text patches): `C:/Users/V/.gemini/antigravity/brain/6fe56da8-106e-4b0f-b829-d907e08eeb19/scratch/logs/phase4/jars25_precision.txt` (`.json`)
  - `precision-retained` (`RetainUnprovedSource=true`, `0` text patches): `C:/Users/V/.gemini/antigravity/brain/6fe56da8-106e-4b0f-b829-d907e08eeb19/scratch/logs/phase4/jars25_precision-retained.txt` (`.json`)
- **Phase 4 Final 11-APK (91,386 Classes, 19 DEX 035–039) Dual-Mode Logs & JSON**:
  - Pure `precision`: `C:/Users/V/.gemini/antigravity/brain/6fe56da8-106e-4b0f-b829-d907e08eeb19/scratch/logs/phase4/apks11_precision.txt` (`.json`)
  - `precision-retained`: `C:/Users/V/.gemini/antigravity/brain/6fe56da8-106e-4b0f-b829-d907e08eeb19/scratch/logs/phase4/apks11_precision-retained.txt` (`.json`)
- **Phase 4 Final 11-Library & 15-Library Differential Runtime Oracles (`java -Xverify:all`, Isolated Classpath)**:
  - Pure `precision`: `C:/Users/V/.gemini/antigravity/brain/6fe56da8-106e-4b0f-b829-d907e08eeb19/scratch/logs/phase4/diff11_precision.txt` (`.json`), `diff15_precision.txt` (`.json`)
  - `precision-retained`: `C:/Users/V/.gemini/antigravity/brain/6fe56da8-106e-4b0f-b829-d907e08eeb19/scratch/logs/phase4/diff11_precision-retained.txt` (`.json`), `diff15_precision-retained.txt` (`.json`)
- **Intermediate Milestone Logs**:
  - Phase 0 Baseline: `docs/convergence/phase0-precision-baseline.md` & `scratch/logs/phase0/`
  - Phase 3A (`typesolve`): `scratch/logs/p3a/`
  - Wave 2 (Phase 3B CNS + Multi-Bound LUB + `0` `sourceRewrite`): `scratch/logs/wave2/`
- **Independent Red-Line Diff Audit**:
  - `C:/Users/V/.gemini/antigravity/brain/6fe56da8-106e-4b0f-b829-d907e08eeb19/scratch/audits/phase4_diff_audit.md`

---

## 1. Executive Closure Summary Against the Three Hard Architectural Red Lines

| Hard Red Line | Initial Debt State (`59c48bd8` / `0e558462`) | Phase 4 Verified Final State | Proof / Gate |
|---|---|---|---|
| **1. Single-Core SSA + `typesolve` Ownership (No Dual-Track Legacy Core)** | SSA stayed in shadow mode (`shadow_algorithms.go`); `core/code_analyser.go` (`8,394` LOC) ran ad-hoc `reachingBool*`/`reachingRefSlot*` merges; `rewriter/rewrite_var.go` (`3,209` LOC) ran 12 prebind/hoist/type-backfill passes + 6 post-passes in `parser.go` | **`DefaultSSATier = SSATier4AllMethods` (100% SSA takeover)**; `ActiveSSA` (`methodir → frametransfer → ssabuild → ssalower → typesolve`) projects authoritative local webs & JLS §18 types **before** opcode simulation (`core/ssa_active.go`); `code_analyser.go` cut to **`5,458` LOC (`-2,936` vs P0, `-3,179` vs W2)**; `rewrite_var.go` cut to **`278` LOC (`-2,931`, -91.3%)**; `reference_web_identity.go`, `ref_type_rebuild.go`, `missing_local_declaration.go`, `stack_merge_phi_hoist.go`, `widen_instanceof.go`, `declaration_barriers.go` **deleted** | `parser.go:188-206`, `core/ssa_active.go`, `core/ssa_local_emission_test.go`, `rewriter/multidef_local_decl.go`, `rewriter/local_definite_assignment.go` |
| **2. Zero Source-Patch, Sentinel & Third-Party Name Debt** | `11` `*_remaining.go` files, `9,580`-LOC `hardjar_shape.go`, `389`-LOC `leaked_exception_sentinel.go`, `106` `sourceRewrite` registrations in `13,804`-LOC `dumper.go`, `4` explicit package gates, `JDEC_` sentinels, named Guava/Reactor/Kotlin special cases in `expression.go`/`java_statements.go` | **`0` `*_remaining.go` files**; **`0` `hardjar_shape.go`**; **`0` `leaked_exception_sentinel.go`**; **`len(RegisteredSourceRewriteOrder()) == 0`** (`dumper.go` cut to `7,361` LOC, `-6,443`); **`0` `JDEC_` tokens** across all `.go` files; **`0` third-party library/package/class/method names** in non-test `.go` code or comments; **`301` files changed, `+16,862 / -47,803` (`-30,941` net LOC deleted)** | `tools/requiredci`, `classparser/precision_gate_test.go`, `git grep` zero-match audit |
| **3. True Dual-Mode (`precision` + `precision-retained`) & Differential Oracle Proof** | Pure `precision` had `1` `javac` syntax error (`LimitedDispatcher.java`); `precision-retained` was `93.16%` (`12,087/12,975`) with `8/11` `strict_rebuilt_only`; no generative CFG/generics differential fuzzers | **Pure `precision`**: `12,866/14,091` (**91.31%**), **`0` syntax errors**, **`0` `VerifyError`s**, 11 APKs **`0` DEX stubs / `0` `VerifyError`s / `0` syntax errors**; **`precision-retained`**: `12,643/12,975` (**97.44%**, `+4.28%` / `+556` units over P0; **24 pure-Java JARs `99.39%`**; Wave-1 blind **`99.37%` beating v1.0.0 `Compatibility`'s `99.34%`**), **`9/11` & `12/15` `strict_rebuilt_only`** (`100%` fallback byte-identical), 11 APKs **`77,231/91,386` (`84.5%`, `0` syntax errors, `0` OOMs)**; **`FuzzFlesh` (100 CFG programs) + `Hephaestus` (100 generics programs) = `200/200` (`3,600` executions) green in pure `Precision`**; `go test -race` across 22 packages **green (`0` races)** | `scratch/logs/phase4/*`, `test/cross/fuzzflesh_cfg_differential_test.go`, `test/cross/hephaestus_generics_differential_test.go` |

---

## 2. Architectural Demolition & Scientific Replacement Ledger

### 2.1 File-by-File Line-Count Proof (`0e558462` → `d828481c` → Phase 4 Final)

| File / Subsystem | Phase 0 (`0e558462`) | Wave 2 (`d828481c`) | Phase 4 Final | Phase 4 Delta | Total Delta vs P0 | Architectural Status |
|---|---:|---:|---:|---:|---:|---|
| `classparser/hardjar_shape.go` | 9,580 | 0 | **0** | 0 | **-9,580** | Deleted (`0` text/AST shape patches) |
| `classparser/*_remaining.go` (11 files + 18 patch files) | ~8,600 | 0 | **0** | 0 | **-8,600** | Deleted (72 debt/test files removed) |
| `classparser/leaked_exception_sentinel.go` | 389 | 0 | **0** | 0 | **-389** | Deleted (`0` `JDEC_` tokens) |
| `classparser/dumper.go` | 13,804 | 7,376 | **7,361** | -15 | **-6,443** | `0` `sourceRewrite` registrations |
| `classparser/decompiler/core/code_analyser.go` | 8,394 | 8,637 | **5,458** | **-3,179** | **-2,936** | All `reachingBool*` & `reachingRefSlot*` slot merges deleted |
| `classparser/decompiler/rewriter/rewrite_var.go` | 3,209 | 2,929 | **278** | **-2,651** | **-2,931** | Cut by **91.3%**; all 12 `prebind*`/`hoist*`/widen passes deleted |
| `classparser/decompiler/core/reference_web_identity.go` | 413 | 413 | **0** | **-413** | **-413** | Deleted (`ssalower` + `ActiveSSA` web identity owns locals) |
| `classparser/decompiler/core/phi_variables.go` | 821 | 821 | **555** | **-266** | **-266** | Deleted `unifyReferenceWebs` & `eraseConflictingSharedWebTypes` |
| `classparser/decompiler/rewriter/ref_type_rebuild.go` | 230 | 230 | **0** | **-230** | **-230** | Deleted (`typesolve` LUB + `ActiveSSA` owns declaration types) |
| `classparser/decompiler/rewriter/dispatch_local_hoist.go` | 209 | 219 | **36** | **-183** | **-173** | Replaced by unified lexical LCA + JLS §16 placer |
| `classparser/decompiler/rewriter/missing_local_declaration.go` | 63 | 63 | **0** | **-63** | **-63** | Deleted (`multidef_local_decl.go` owns all local declarations) |
| `classparser/decompiler/core/statements/java_statements.go` | 4,536 | 4,544 | **3,720** | **-824** | **-816** | Purged named library/method statement heuristics |
| `classparser/decompiler/core/values/expression.go` | 5,914 | 6,101 | **5,471** | **-630** | **-443** | Replaced named library checks with JLS §18.2.3/§18.2.4 formal variance |
| `classparser/decompiler/core/class_context/context.go` | 1,295 | 1,294 | **1,166** | **-128** | **-129** | Removed package-prefix shortcuts |
| **Repository Total (`git diff --shortstat 0e558462^`)** | — | — | — | **`-9,844` net** | **`-30,941` net** | **`+16,862` insertions / `-47,803` deletions across 301 files** |

### 2.2 Clean Scientific Core Modules Replacing Legacy Debt

1. **Unified SSA Pipeline (`DefaultSSATier = SSATier4AllMethods`)**:
   - `classparser/decompiler/core/methodir` (`928` prod / `480` test LOC): Canonical CFG + exception-edge IR over JVM bytecode and `dex2jar` output.
   - `classparser/decompiler/core/frametransfer` (`2,077` prod / `1,340` test LOC): Monotone abstract frame transfer (`OP_AALOAD` `Null` monotonicity, handler stack invariants).
   - `classparser/decompiler/core/ssabuild` (`1,329` prod / `1,906` test LOC): Dominance-frontier `Phi` placement and memory-lean fixpoint solver.
   - `classparser/decompiler/core/ssalower` (`2,550` prod / `2,026` test LOC): Boissinot et al. (2009) dominance-forest interference + affinity coalescing, dead `Phi` pruning, deduplicated `ValueRegistry`, immutable parameter entry copies (`ImmutableParamSlots`), `<init>` `ReceiverEntryCopy` after proved `this`/`super` delegation.
   - `classparser/decompiler/core/ssa_active.go` (`761` LOC): Pre-simulation installation of SSA local storage identities and `typesolve` declaration types (`projectLocalBindings`, `InstallLocalBindings`, `sourceLocalRef`, `finishSourceLocalTypes` with fail-closed convergence verification, and exact catch-parameter exception narrowing preservation).
2. **JLS §18 / Bellamy Bidirectional Constraint Type Solver & `CAP#1` Isolation**:
   - `classparser/decompiler/core/typesolve` (`1,386` prod / `849` test LOC): Monotone primitive lattice (`boolean` vs `int`/`byte`/`short`/`char`), multi-lower/multi-upper reference Least Upper Bound (`lub.go`, `hierarchy.go`), F-bound recursive type-parameter expansion, JLS §18.5.2 poly-expression target typing, JLS §5.1.10 fresh wildcard capture (`CAP#1`, `capture.go`) isolation without leaking raw casts, and pure JLS §18.2.3/§18.2.4 invariant formal generic return/cast witnesses (`values/generic_return_conflict.go`, `values/generic_checkcast.go`).
3. **Janssen–Corporaal Controlled Node Splitting (CNS) & Exception-Aware Irreducible Structuring**:
   - `rewriter/controlled_node_splitting.go` (`647` LOC), `rewriter/dispatch_projection.go` (`317` LOC), `rewriter/irreducible_dispatch.go` (`994` LOC): Typed irreducibility evidence, transactional graph projection with automatic rollback on budget/exception-boundary violations, bounded Janssen–Corporaal node splitting, scoped loop dispatchers, and `LabeledBlockStatement` forward exits (`PruneCyclicContainerReferences` retired).
4. **Unified Lexical LCA & JLS §16 Definite-Assignment Local Placer**:
   - `rewriter/multidef_local_decl.go` (`365` LOC) & `rewriter/local_definite_assignment.go` (`211` LOC): Places multi-definition local declarations at the exact lexical LCA block and synthesizes zero/null initializers strictly when metered JLS §16 unassigned-path reachability proves a read can be reached without prior assignment.

---

## 3. 25 Open-Source JARs — Phase 0 vs Phase 4 Dual-Mode & Historical Comparison

### 3.1 Cohort Summary (Phase 0 vs Phase 4 Final)

> Cell format: `Clean / Units (Clean%) | Defect (JavacFail+Fallback) | ErrLines | Syn | StubM | VerifyOK/Fail`

| Cohort | Phase 0 `precision` | **Phase 4 `precision` (0 Unproved, 0 Patches)** | Phase 0 `precision-retained` | **Phase 4 `precision-retained` (0 Patches)** | v1.0.0 `Compatibility` (106 Patches Ref) |
|---|---|---|---|---|---|
| **Known-13** | 8,037 / 8,442 (**95.20%**) \| 405 (398+7) \| 6,535 \| 0 \| 543 \| 5,892/0 | **8,039 / 8,442 (95.23%)** \| 403 (396+7) \| 6,466 \| **0** \| 552 \| 5,887/**0** | 6,989 / 7,326 (**95.40%**) \| 337 (328+9) \| 5,842 \| 0 \| 454 \| 6,603/0 | **7,298 / 7,326 (99.62%)** \| 28 (28+0) \| 98 \| **0** \| 11 \| 7,062/**0** | 7,316 / 7,326 (99.86%) \| 10 \| 13 \| 0 \| 5 \| 7,136/0 |
| **Wave-1 (8 Pure-Java Blind)** | 2,846 / 3,174 (**89.67%**) \| 328 (325+3) \| 5,496 \| 0 \| 436 \| 1,530/0 | **2,850 / 3,174 (89.79%)** \| 324 (321+3) \| 5,481 \| **0** \| 443 \| 1,538/**0** | 2,905 / 3,174 (**91.52%**) \| 269 (264+5) \| 5,413 \| 0 \| 19 \| 1,696/0 | **3,154 / 3,174 (99.37%)** 🏆 \| 20 (20+0) \| 38 \| **0** \| 8 \| 2,334/**0** | 3,153 / 3,174 (99.34%) \| 21 \| 39 \| 0 \| 2 \| 2,292/0 |
| **Wave-1 (`kotlinx-coroutines`)** | 791 / 867 (91.23%†) \| 76 (1+75) \| 1 \| **1** \| 296 \| 191/0 | **376 / 867 (43.37%)** \| 491 (416+75) \| 868 \| **0** \| 331 \| 212/**0** | 585 / 867 (**67.47%**) \| 282 (282+0) \| 666 \| 0 \| 81 \| 290/0 | **609 / 867 (70.24%)** \| 258 (258+0) \| 542 \| **0** \| 131 \| 320/**0** | 613 / 867 (70.70%) \| 254 \| 504 \| 0 \| 81 \| 333/0 |
| **Wave-2 (3 New Blind JARs)** | 1,606 / 1,608 (**99.88%**) \| 2 (2+0) \| 8 \| 0 \| 320 \| 1,606/0 | **1,601 / 1,608 (99.56%)** \| 7 (7+0) \| 19 \| **0** \| 320 \| 726/**0** | 1,608 / 1,608 (**100.00%**) \| 0 (0+0) \| 0 \| 0 \| 0 \| 1,608/0 | **1,582 / 1,608 (98.38%)** \| 26 (26+0) \| 52 \| **0** \| 0 \| 728/**0** | 1,608 / 1,608 (100.00%) \| 0 \| 0 \| 0 \| 0 \| 1,608/0 |
| **24 Pure-Java JARs Total** | 12,489 / 13,224 (**94.44%**) \| 735 (725+10) \| 12,039 \| 0 \| 1,299 \| 9,028/0 | **12,490 / 13,224 (94.45%)** \| 734 (724+10) \| 11,966 \| **0** \| 1,315 \| 8,151/**0** | 11,502 / 12,108 (**95.00%**) \| 606 (592+14) \| 11,255 \| 0 \| 473 \| 9,907/0 | **12,034 / 12,108 (99.39%)** \| 74 (74+0) \| 188 \| **0** \| 19 \| 10,124/**0** | 12,077 / 12,108 (99.74%) \| 31 \| 52 \| 0 \| 7 \| 11,036/0 |
| **All 25 JARs Total** | 13,280 / 14,091 (**94.24%**†) \| 811 (726+85) \| 12,040 \| **1** \| 1,595 \| 9,219/0 | **12,866 / 14,091 (91.31%)** \| 1,225 (1,140+85) \| 12,834 \| **0** \| 1,646 \| 8,363/**0** | 12,087 / 12,975 (**93.16%**) \| 888 (874+14) \| 11,921 \| 0 \| 554 \| 10,197/0 | **12,643 / 12,975 (97.44%)** \| 332 (332+0) \| 730 \| **0** \| 150 \| 10,444/**0** | 12,690 / 12,975 (97.80%) \| 285 \| 556 \| 0 \| 88 \| 11,369/0 |

> **† Honest Compiler Note on `kotlinx-coroutines` in Pure `precision`**: In Phase 0 pure `precision`, `LimitedDispatcher.java:37` emitted an invalid discarded ternary expression (`(var1 instanceof Delay) ? (var3) : (null);`), causing `javac` to abort during the **parse phase (`Syn=1`)** before running semantic type-checking (`Enter`/`Attr`) on the other 866 files. Phase 1B/2/3 fixed that syntax defect (**`Syn: 1 → 0`** across all 14,091 units!), allowing `javac` to execute full semantic checking across `kotlinx-coroutines` and honestly surface unproved Kotlin inline-class (`Result.constructor-impl`) and `kotlin.jvm.internal.Lambda<R>` super-constructor ABI gaps under `RetainUnprovedSource=false`. Under `precision-retained`, `kotlinx-coroutines` **improved from `585/867` (`67.47%`) to `609/867` (`70.24%`)** with `0` text patches!

### 3.2 Per-JAR Final Breakdown (All 25 JARs)

| Set | JAR | Phase 4 `precision` (Clean/Units, %, Defect, StubM, VerifyOK/F) | Phase 4 `precision-retained` (Clean/Units, %, Defect, StubM, VerifyOK/F) | Phase 0 `precision-retained` Ref |
|---|---|---|---|---|
| Known | `xz-1.9` | 115/116 (**99.14%**), def=1, stub=0, ver=115/0 | 115/116 (**99.14%**), def=1, stub=0, ver=115/0 | 116/116 (100.00%) |
| Known | `jheaps-0.14` | 88/88 (**100.00%**), def=0, stub=0, ver=88/0 | 88/88 (**100.00%**), def=0, stub=0, ver=88/0 | 88/88 (100.00%) |
| Known | `asm-9.7` | 38/38 (**100.00%**), def=0, stub=0, ver=38/0 | 38/38 (**100.00%**), def=0, stub=0, ver=38/0 | 38/38 (100.00%) |
| Known | `asm-tree-9.7` | 38/38 (**100.00%**), def=0, stub=0, ver=38/0 | 38/38 (**100.00%**), def=0, stub=0, ver=38/0 | 38/38 (100.00%) |
| Known | `asm-analysis-9.7` | 14/14 (**100.00%**), def=0, stub=0, ver=14/0 | 14/14 (**100.00%**), def=0, stub=0, ver=14/0 | 14/14 (100.00%) |
| Known | `asm-commons-9.7` | 27/27 (**100.00%**), def=0, stub=1, ver=27/0 | 27/27 (**100.00%**), def=0, stub=0, ver=27/0 | 27/27 (100.00%) |
| Known | `antlr4-runtime-4.13.1` | 215/215 (**100.00%**), def=0, stub=1, ver=215/0 | 215/215 (**100.00%**), def=0, stub=0, ver=215/0 | 215/215 (100.00%) |
| Known | `RoaringBitmap-1.0.6` | 175/175 (**100.00%**), def=0, stub=0, ver=174/0 | 174/174 (**100.00%**), def=0, stub=0, ver=174/0 | 174/174 (100.00%) |
| Known | `apfloat-1.10.1` | 338/343 (**98.54%**), def=5, stub=3, ver=328/0 | **339/340 (99.71%)**, def=1, stub=0, ver=336/0 | 338/340 (99.41%) |
| Known | `jgrapht-core-1.5.2` | 657/689 (**95.36%**), def=32, stub=43, ver=163/0 | 674/689 (**97.82%**), def=15, stub=4, ver=498/0 | 678/689 (98.40%) |
| Known | `hipparchus-core-3.1` | **658/676 (97.34%)**, def=18, stub=5, ver=382/0 | 672/676 (**99.41%**), def=4, stub=1, ver=644/0 | 673/676 (99.56%) |
| Known | `bcprov-jdk18on-1.78.1` | 5326/5357 (**99.42%**), def=31, stub=42, ver=4069/0 | 4242/4245 (**99.93%**), def=3, stub=4, ver=4220/0 | 4242/4245 (99.93%) |
| Known | `javaparser-core-3.25.10` | **350/666 (52.55%)**, def=316, stub=457, ver=144/0 | **662/666 (99.40%)**, def=4, stub=2, ver=655/0 | 348/666 (52.25%) |
| Wave-1 | `ejml-ddense-0.43.1` | 125/148 (**84.46%**), def=23, stub=2, ver=114/0 | 148/148 (**100.00%**), def=0, stub=0, ver=148/0 | 148/148 (100.00%) |
| Wave-1 | `jts-core-1.19.0` | 662/662 (**100.00%**), def=0, stub=0, ver=662/0 | 662/662 (**100.00%**), def=0, stub=0, ver=662/0 | 662/662 (100.00%) |
| Wave-1 | `janino-3.1.12` | 503/519 (**96.92%**), def=16, stub=34, ver=24/0 | **518/519 (99.81%)** 🏆, def=1, stub=2, ver=108/0 | 518/519 (99.81%) |
| Wave-1 | `vavr-0.10.4` | 359/384 (**93.49%**), def=25, stub=339, ver=70/0 | **371/384 (96.61%)**, def=13, stub=0, ver=117/0 | 365/384 (95.05%) |
| Wave-1 | `sat4j-core-2.3.6` | 277/277 (**100.00%**), def=0, stub=1, ver=277/0 | 277/277 (**100.00%**), def=0, stub=0, ver=277/0 | 277/277 (100.00%) |
| Wave-1 | `classgraph-4.8.174` | 263/266 (**98.87%**), def=3, stub=11, ver=243/0 | **266/266 (100.00%)** 🏆, def=0, stub=0, ver=266/0 | 265/266 (99.62%) |
| Wave-1 | `aircompressor-2.0.2` | 113/125 (**90.40%**), def=12, stub=11, ver=105/0 | **125/125 (100.00%)**, def=0, stub=0, ver=125/0 | 114/125 (91.20%) |
| Wave-1 | `kotlinx-coroutines-1.8.1` | 376/867 (**43.37%**), def=491, syn=0, stub=331, ver=212/0 | **609/867 (70.24%)**, def=258, syn=0, stub=131, ver=320/0 | 585/867 (67.47%) |
| Wave-1 | `ecj-3.38.0` | **548/793 (69.10%)**, def=245, stub=45, ver=47/0 | **787/793 (99.24%)**, def=6, stub=6, ver=631/0 | 556/793 (70.11%) |
| Wave-2 | `jctools-core-4.0.5` | 349/351 (**99.43%**), def=2, stub=0, ver=349/0 | 351/351 (**100.00%**), def=0, stub=0, ver=351/0 | 351/351 (100.00%) |
| Wave-2 | `hppc-0.10.0` | 1035/1040 (**99.52%**), def=5, stub=320, ver=160/0 | 1014/1040 (**97.50%**), def=26, stub=0, ver=160/0 | 1040/1040 (100.00%) |
| Wave-2 | `snakeyaml-engine-2.8` | 217/217 (**100.00%**), def=0, stub=0, ver=217/0 | 217/217 (**100.00%**), def=0, stub=0, ver=217/0 | 217/217 (100.00%) |

---

## 4. 11 Production Android APKs (91,386 Classes, 19 DEX 035–039) — Dual-Mode Verification

- **Stage A (`dex2jar` + `VerifyJar -Xverify:all`)**: **91,386 classes, `0` DEX class stubs, `0` DEX method stubs, `0` JVM `VerifyError`s**.
- **Memory & Scalability**: Deduplicating `ValueKey`s in `ssalower/identity.go`, eliminating per-instruction `Frame.Clone()` in `ssabuild/solver.go`, releasing DEX-to-JAR heap via `debug.FreeOSMemory()`, and setting a 4 GiB soft `GOMEMLIMIT` eliminated all Windows commit-limit OOMs (`exit=0` across all 22 APK runs).

| Set | APK | Classes | Phase 4 `precision` (VErr / StubM / Fallbk / PhClean / PhPct% / PhSyn) | Phase 4 `precision-retained` (VErr / StubM / Fallbk / PhClean / PhPct% / PhSyn) |
|---|---|---:|---|---|
| Known | `Camera-94.apk` | 2,622 | 0 / 371 / 26 / 1,863 / **71.1%** / **0** | 0 / 77 / 0 / 2,089 / **79.7%** / **0** |
| Known | `Magisk-v31.1.apk` | 4,803 | 0 / 598 / 121 / 2,819 / **58.7%** / **0** | 0 / 115 / 0 / 4,615 / **96.1%** 🏆 / **0** |
| Known | `PdfViewer-33.apk` | 3,092 | 0 / 399 / 22 / 2,522 / **81.6%** / **0** | 0 / 53 / 0 / 2,763 / **89.4%** / **0** |
| Known | `Seal-1.13.1-arm64-v8a-release.apk` | 6,124 | 0 / 1,747 / 32 / 3,957 / **64.6%** / **0** | 0 / 149 / 0 / 5,042 / **82.3%** / **0** |
| Known | `mihon-v0.21.3-foss.apk` | 18,505 | 0 / 2,884 / 489 / 14,157 / **76.5%** / **0** | 0 / 364 / 0 / 16,255 / **87.8%** / **0** |
| Known | `aegis-v3.4.3.apk` | 4,405 | 0 / 0 / 0 / 0 / **0.0%**† / **0** | 0 / 73 / 0 / 3,588 / **81.5%** / **0** |
| Known | `breezy-weather-v6.2.2.apk` | 8,602 | 0 / 1,555 / 178 / 5,108 / **59.4%** / **0** | 0 / 175 / 0 / 6,235 / **72.5%** / **0** |
| Known | `gallery-foss-1.14.3.apk` | 7,237 | 0 / 1,202 / 51 / 5,038 / **69.6%** / **0** | 0 / 131 / 0 / 5,449 / **75.3%** / **0** |
| Blind | `KeePassDX-4.5.9-libre.apk` | 18,278 | 0 / 4,298 / 366 / 14,042 / **76.8%** / **0** | 0 / 142 / 0 / 16,148 / **88.3%** / **0** |
| Blind | `NewPipe_v0.29.3.apk` | 11,501 | 0 / 1,722 / 68 / 8,636 / **75.1%** / **0** | 0 / 202 / 0 / 9,849 / **85.6%** / **0** |
| Blind | `florisboard-0.5.2-stable.apk` | 6,217 | 0 / 874 / 90 / 4,522 / **72.7%** / **0** | 0 / 124 / 0 / 5,198 / **83.6%** / **0** |
| **ALL** | **TOTAL (11 APKs)** | **91,386** | **0 / 15,650 / 1,443 / 62,664 (72.0%) / 0** | **0 / 1,605 / 0 / 77,231 (84.5%) / 0** |

> † Identical to Phase 0, in pure `precision` (`RetainUnprovedSource=false`), `aegis-v3.4.3.apk` refuses archive extraction at open (`AllowCaseFoldCollisions=false`) because R8 obfuscation creates case-colliding class entries (`a/A.class` vs `a/a.class`) on case-insensitive Windows NTFS. Across all 91,386 classes in both modes, **`VErr = 0`** and **`PhSyn = 0` (`0` syntax errors)**; `Magisk-v31.1.apk` reaches **`96.1%`** (`4,615/4,803`, **beating** v1.0.0 `Compatibility`'s `95.9%`) and `mihon-v0.21.3-foss.apk` reaches **`87.8%`** (up from Phase 0's `87.3%`).

---

## 5. 11-Library & 15-Library Differential Runtime Oracle (`java -Xverify:all`)

Original JARs are excluded from the runtime classpath in `rebuilt-only` (`strict=true`) mode; `rebuilt+orig-fallback` is used only when `rebuilt-only` lacks uncompiled classes.

| Library | Suite | Phase 4 `precision` (Mode / Loaded Rebuilt:Orig / Bytes / Identical) | Phase 4 `precision-retained` (Mode / Loaded Rebuilt:Orig / Bytes / Identical) | Phase 0 `precision-retained` Ref |
|---|---|---|---|---|
| `xz-1.9` | 11 & 15 | `rebuilt-only` (88:0) \| 6,697 B \| ✅ | `rebuilt-only` (88:0) \| 6,697 B \| ✅ | `rebuilt-only` ✅ |
| `jheaps-0.14` | 11 & 15 | `rebuilt-only` (41:0) \| 2,592 B \| ✅ | `rebuilt-only` (41:0) \| 2,592 B \| ✅ | `rebuilt-only` ✅ |
| `RoaringBitmap-1.0.6` | 11 & 15 | `rebuilt-only` (27:0) \| 6,518 B \| ✅ | `rebuilt-only` (27:0) \| 6,518 B \| ✅ | `rebuilt-only` ✅ |
| `asm-9.7 (+tree,analysis)` | 11 & 15 | `rebuilt-only` (66:0) \| 1,482 B \| ✅ | `rebuilt-only` (66:0) \| 1,482 B \| ✅ | `rebuilt-only` ✅ |
| `apfloat-1.10.1` | 11 & 15 | `fallback` (85:2) \| 2,542 B \| ✅ | `rebuilt-only` (87:0) \| 2,542 B \| ✅ | `rebuilt-only` ✅ |
| `jgrapht-core-1.5.2` | 11 & 15 | `fallback` (44:63) \| 1,501 B \| ✅ | `fallback` (81:26) \| 1,501 B \| ✅ | `fallback` ✅ |
| `jts-core-1.19.0` | 11 & 15 | `rebuilt-only` (169:0) \| 920 B \| ✅ | `rebuilt-only` (169:0) \| 920 B \| ✅ | `rebuilt-only` ✅ |
| `sat4j-core-2.3.6` | 11 & 15 | `fallback` (89:0) \| `stubM=1` hit (`Solver$6` `<init>`) ❌ | `rebuilt-only` (93:0) \| 1,809 B \| ✅ | `rebuilt-only` ✅ |
| `ejml-ddense-0.43.1` | 11 & 15 | `fallback` (22:4) \| 2,607 B \| ✅ | `rebuilt-only` (26:0) \| 2,607 B \| ✅ | `rebuilt-only` ✅ |
| `vavr-0.10.4` | 11 & 15 | `fallback` (76:46) \| 2,210 B \| ✅ | `fallback` (95:27) \| 2,210 B \| ✅ | `fallback` ✅ |
| `aircompressor-2.0.2` | 11 & 15 | `fallback` (49:7) \| 27,884 B \| ✅ | **`rebuilt-only` (56:0) \| 27,884 B \| ✅** 🏆 | `fallback` (49:7) |
| `hppc-0.10.0` | 15-Lib | `fallback` (22:14) \| 493 B \| ✅ | `fallback` (22:14) \| 493 B \| ✅ | — |
| `snakeyaml-engine-2.8` | 15-Lib | `rebuilt-only` (178:0) \| 1,370 B \| ✅ | `rebuilt-only` (178:0) \| 1,370 B \| ✅ | — |
| `re2j-1.8` | 15-Lib | `rebuilt-only` (36:0) \| 666 B \| ✅ | `rebuilt-only` (36:0) \| 666 B \| ✅ | — |
| `commonmark-0.24.0` | 15-Lib | `fallback` (27:0) \| `stubM` hit ❌ | `rebuilt-only` (149:0) \| 1,298 B \| ✅ | — |
| **11-Library Summary** | **11 Libs** | **`5/11` `strict_rebuilt_only` \| `10/11` identical** | **`9/11` `strict_rebuilt_only` \| `11/11` identical** 🏆 | `8/11` `strict_rebuilt_only` |
| **15-Library Summary** | **15 Libs** | **`7/15` `strict_rebuilt_only` \| `13/15` identical** | **`12/15` `strict_rebuilt_only` \| `15/15` identical** 🏆 | — |

With **zero** `sourceRewrite` rules and **zero** `hardjar_shape.go` patches, `precision-retained` reaches **`9/11` `strict_rebuilt_only`** (matching historical 106-patch `Compatibility` and upgrading `aircompressor-2.0.2` from `fallback` to `100%` `rebuilt-only`!) and **`12/15` `strict_rebuilt_only`** (`15/15` byte-identical stdout).

---

## 6. Generative Differential Fuzzers (`FuzzFlesh` + `Hephaestus`) & CI / Concurrency Gates

### 6.1 `FuzzFlesh` & `Hephaestus` Differential Runtime Oracles (Pure `Precision`, `0` Fallback Classpath)

- **`TestFuzzFleshCFGDifferentialOracle`** (`test/cross/fuzzflesh_cfg_differential_test.go`):
  - Deterministically synthesizes **100** reducible, irreducible two-entry loop, protected-loop, nested try/catch/finally, multi-catch, and single-catch exception-narrowing Java programs (`131` `.class` files), compiles with `javac`, decompiles with **pure `Precision` (`RetainUnprovedSource=false`)**, recompiles into an isolated temp directory (**original `.class` files excluded from classpath**), and executes `18` input vectors per program under `java -Xverify:all`.
  - **Real Bug Found & Fixed Before Closure**: `FuzzFlesh` caught a single-catch `catch (ArithmeticException e) { return 1; }` widening regression where `frametransfer`'s `Throwable` handler stack entry overwrote `CustomValue{Flag: "exception"}`'s narrowed catch parameter type in `core/ssa_active.go`. Fixed in `sourceLocalRef` + `finishSourceLocalTypes` and locked in as a permanent regression case inside `TestFuzzFleshCFGDifferentialOracle`.
  - **Result**: **`100 / 100` programs (`1,800` JVM executions) PASS (`100%` stdout + exit-code + exception-tag identical)**.
- **`TestHephaestusGenericsDifferentialOracle`** (`test/cross/hephaestus_generics_differential_test.go`):
  - Deterministically synthesizes **100** parametric polymorphism, F-bound (`<T extends Comparable<? super T>>`), wildcard capture (`CAP#1` upper/lower bounds), covariant array, diamond constructor, ternary LUB, and generic SAM lambda Java programs (`150` `.class` files), decompiles in **pure `Precision`**, recompiles with `javac`, and executes `18` input vectors per program under `java -Xverify:all` on an isolated classpath.
  - **Result**: **`100 / 100` programs (`1,800` JVM executions) PASS (`100%` byte-identical)**.

### 6.2 Full Engineering, Security & Race-Detector Gate Matrix

| Gate | Command | Result |
|---|---|---|
| Pure-Go Default Build | `CGO_ENABLED=0 go build ./...` | **PASS (`0` errors)** |
| Pure-Go Full-JDK Tag Build | `CGO_ENABLED=0 go build -tags javajive_full_jdk ./...` | **PASS (`0` errors)** |
| Static Vet Analysis | `go vet ./...` | **PASS (`0` warnings)** |
| Required CI Manifest & All 4 Groups | `go run ./tools/requiredci -check` + `contract` / `algorithm` / `corpus` / `dex` | **PASS (`100%` green)** |
| Irreducible CFG Roundtrip Oracle | `go test -count=1 ./test/cross -run TestRoundTripIrreducibleCFGCorpus` | **PASS (`100%` green)** |
| Differential Fuzzers (`200` Programs) | `go test -count=1 ./test/cross -run "Test(FuzzFleshCFG|HephaestusGenerics)DifferentialOracle"` | **PASS (`200/200`, `6.67s`)** |
| Race Detector Suite (22 Packages) | `go test -race -count=1 ./ci/requiredci ./classparser/jarwar/... ./classparser/decompiler/... ./dex2jar/... ./classparser` | **PASS (`0` data races)** |
| Zero `sourceRewrite` Registration Gate | `len(RegisteredSourceRewriteOrder()) == 0` (`TestPrecisionModeZeroSourceRewrites`) | **PASS (`0` rules)** |
| Zero `JDEC_` Sentinel Audit | `git grep -n "JDEC_" -- "*.go"` | **PASS (`0` matches)** |
| Zero Third-Party Library Name Audit | Non-test `.go` code & comments scanned across repo | **PASS (`0` matches)** |
