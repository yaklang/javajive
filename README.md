<p align="center">
  <img src="assets/hero-en.png" alt="JavaJive — Pure-Go Java Toolkit: Decompile, Class Parse, Serialization" width="880">
</p>

# JavaJive

[![CI](https://github.com/yaklang/javajive/actions/workflows/ci.yml/badge.svg)](https://github.com/yaklang/javajive/actions/workflows/ci.yml)
[![Pages](https://github.com/yaklang/javajive/actions/workflows/deploy-pages.yml/badge.svg)](https://github.com/yaklang/javajive/actions/workflows/deploy-pages.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/yaklang/javajive.svg)](https://pkg.go.dev/github.com/yaklang/javajive)
[![License: MIT](https://img.shields.io/badge/license-MIT-E23B2E.svg)](LICENSE)

**English** | [简体中文](README.zh-CN.md) | [Website](https://javajive.yaklang.com/)

A portable, **pure-Go** Java toolkit — extracted and trimmed from
[yaklang](https://github.com/yaklang/yaklang) — focused on four things:

- **Decompile** — `.class`, Java archives (`.jar` / `.war` / `.ear` / `.aar` /
  `.par` / `.jmod` / `.zip`), and JDK runtime images (`.jimage` /
  `$JAVA_HOME/lib/modules`) → readable Java source, including nested JARs inside
  WAR/EAR/AAR and fat JARs.
- **Translate DEX** — native `.dex` / `.apk` / `.apks` / `.xapk` / `.apkm` /
  `.aab` → deterministic `.jar`, or directly to readable Java source, without
  invoking an external dex2jar tool.
- **Parse classes** — inspect the structure of a `.class` file (constant pool,
  fields, methods, version, access flags).
- **(De)serialize** — parse and re-marshal the Java serialization (ObjectStream)
  wire format with byte fidelity, and convert it to/from JSON.

Built for portability and embedding:

- **Pure Go, single binary** — **no JDK, no cgo, no ANTLR runtime**, zero
  assembly (`CGO_ENABLED=0`), and no `JDEC_*` global env switches. Cross-compiles
  to linux / macOS / windows on amd64 and arm64.
- **One import** — a unified `javajive` facade package wraps all four
  capabilities with typed `DecompileOptions`; the sub-packages remain available
  for advanced use.
- **First-class CLI** — `decompile`, `dex2jar`, `jimage2jar`, `inspect`,
  `classinfo`, and `serial` subcommands, built on the standard library.
- **Cross-tested against a real JDK** — the manual extended oracle compiles real
  `.class` / `.jar` and JDK-serialized blobs, then verifies JavaJive against them.
  Required PR CI stays pure Go and consumes hash-pinned class/JAR/DEX/JImage corpora
  (see [HARNESS-WORKFLOW.md](HARNESS-WORKFLOW.md)).
- **Trimmed dependency graph** — `utils` / `codec` / `log` / `go-funk` are
  reimplemented as a minimal, self-contained `internal/` core.

## Validation of v1.4.4 (624 Artifacts / 2.73M+ Classes, 160/160 Runtime Oracles incl. 26 Android APK E2E, JLS `super.<field>` / ECJ / Ctor Recovery & Constant-Pool / Opcode Slab Overhaul)

Measured with the pure-Go `CGO_ENABLED=0` binary (`javajive 1.4.4`, OpenJDK 21 +
`android-36.jar`), preserving **zero post-hoc source-text patches**
(`len(RegisteredSourceRewriteOrder()) == 0`, `0` `JDEC_*` tokens, `0` `unsafe`,
`0` third-party library/app names in non-test `.go` files). `v1.4.4` builds on `v1.4.3` with
**8 additional pure-GitHub unseen long-tail rounds (Rounds 23–30)** (+109 new artifacts / +548K classes
across Java 1.1 `jsr`/`ret` through Java 21, ECJ, Kotlin K2 FIR 2.4, Scala, and 29 multi-DEX R8/Compose
production APKs), **JLS §15.11.2 `super.<field>` hiding & ECJ/pre-Java-6 `try-catch-finally` recovery**,
**generic constructor pack/prefix helpers & order-invariant forward-region proofs**, and
**pure-Go slab/CSR/zero-map performance overhauls** (cutting heap object allocations `-48.1%` and multi-DEX
APK Stage B wall time `-21.9%`). Canonical static ledger: [docs/validation/tested-artifacts.json](docs/validation/tested-artifacts.json).

| Dimension | Result (`javajive 1.4.4` — Default CLI, Zero Source Patches) |
|---|---|
| 1 · 624 Verified Production Artifacts (`2,733,277` Classes/Files) | **624 unique artifacts** across **616 families** (**174 real Android APKs [`2.37M+` classes]**, **446 JARs**, **3 AARs**, **1 JDK 21 JImage**) — **`2,733,277` verified classes/files**, **`0` panics**, **`0` `VerifyError`**, **`0` `ClassFormatError`**, **`0` `javac` syntax errors**; 3 consecutive `0`-stub unseen JAR rounds (R28–R30: 30 JARs / 5,415 classes), multi-DEX APK non-stub recovery at **99.67%** (`0.328%` stubs in R30), and preserves the **99.67%** core 28-JAR zero-patch baseline (**98.62%** strict `Precision`). |
| 2 · 160 / 160 Differential Runtime Oracles (incl. 26 Android APK E2E) | **160 / 160 byte-identical (`IDENTICAL=true`)** under `java -Xverify:all -ea` with zero original JAR on classpath for rebuilt-only targets — adding **+31 unseen GitHub-only v1.4.4 oracles** (**23 JARs** incl. `kanzi`, `jbbp`, `dampcake-bencode`, `nayuki-flac`, `gorilla-tsc`, `twitter-hpack`, `brics-automaton`, `javaewah`, `paguro`, `super-csv`, `mug`, `jsonata-java`, `pragmatica-lite` + **8 new Android APK E2E oracles**: `DCScanner`, `bag`, `Madhumangal`, `SaveTools`, `AutoTools`, `create_pdf`, `prempoddar-oaf`, `SafeHabits` → **26 total APK E2E**). |
| 3 · JLS `super.<field>`, ECJ/`jsr`, Forward-Region & Generic Ctor Hardening | Added `fieldbinding.SuperSelection` for cross-package `protected` / shadowed superclass fields; recovered ECJ non-terminating `catch(Throwable)`+`finally`, nested `try-catch` cleanups, and pre-Java-6 `jsr` catch-any boundaries; added order-invariant sibling loop/typed-try forward regions, forced Pass-1 stack-phi & boolean join lowering, generic `<T...>` constructor pack helpers, 2 MiB outer/inner archive cap symmetry, and `dex2jar` `invokespecial` receiver checkcast soundness. |
| 4 · Pure-Go Slab/CSR/Zero-Map Perf Overhaul + Sealed CI | Typed single-slab `constantPoolArena` + zero-alloc `unitsMatchDisplay` (**`-48.1%` heap objects [`80.3M → 41.7M`]**, **`-21.9%` wall time** across 79.5K-class multi-DEX APKs, `safehabits` RSS **`-18.5%`**), single-slab `decodeOpcodes` (`-30.8%` allocs), zero-map `MethodSigLookup` (`114 MB → 0`), flat loop CSR buffers (`-4.9%` to `-46.6%` allocs), `member_ledger` pre-indexing (`2.5×` giant-class speedup), and SSA/coalesce pooling. All 5 GitHub Actions CI gates + `-race` green. |

## Validation of v1.4.3 (515 Artifacts / 2.18M+ Classes, 129/129 Runtime Oracles incl. 18 Android APK E2E, Register-VM / Kotlin Recovery & Rounds 13–22 Hardening)

Measured with the pure-Go `CGO_ENABLED=0` binary (`javajive 1.4.3`, OpenJDK 21 +
`android-36.jar`), preserving **zero post-hoc source-text patches**
(`len(RegisteredSourceRewriteOrder()) == 0`, `0` `JDEC_*` tokens, `0` third-party
library/app names in non-test `.go` files). `v1.4.3` builds on `v1.4.1`/`v1.4.2` with
**10 additional pure-GitHub unseen long-tail rounds (Rounds 13–22)** (+136 new artifacts
across Java 1.4–24, Kotlin/Compose/R8, Scala, Clojure, Frege, ECJ/ANTLR, and Java 21
pattern switches), **register-VM / Kotlin allocation, monitor & exception recovery**,
**non-static inner-class `static` inlining** (PR #51), **Java 14–21 generic/method-ref/multi-catch
try-boundary fixes**, and **byte-identical SSA & `JarFS` / `zipx` performance optimizations**.
Canonical static ledger: [docs/validation/tested-artifacts.json](docs/validation/tested-artifacts.json).

| Dimension | Result (`javajive 1.4.3` — Default CLI, Zero Source Patches) |
|---|---|
| 1 · 515 Verified Production Artifacts (`2,184,983` Classes/Files) | **515 unique artifacts** across **507 families** (**145 real Android APKs [`1.85M+` classes]**, **366 JARs**, **3 AARs**, **1 JDK 21 JImage**) — **`2,184,983` verified classes/files**, **`0` panics**, **`0` `VerifyError`**, **`0` `ClassFormatError`**, **`0` `javac` syntax errors**; preserves the **99.67%** core 28-JAR zero-patch baseline (**98.62%** strict `Precision`, **100.0%** Wave-3 blind). |
| 2 · 129 / 129 Differential Runtime Oracles (incl. 18 Android APK E2E) | **129 / 129 byte-identical (`IDENTICAL=true`)** under `java -Xverify:all -ea` with zero original JAR on classpath for rebuilt-only targets — adding **+57 unseen GitHub-only v1.4.3 oracles** (**47 JARs** incl. `bifurcan`, `concurrent-trees`, `nanohttpd`, `dyn4j`, `streamex`, `xz-java`, `petitparser`, `brotli`, `commonmark`, `pngj`, `cbor-java`, `typesafe-config`, `big-math`, `pcollections`, `lzma-java`, `java-record-patterns` + **10 new Android APK E2E oracles**: `Dialer-FP4`, `EtchDroid`, `Solid Explorer`, `ShosetsuPreview`, `YTDLnis`, `XDA Labs`, `andOTP`, `nissanconnect`, `Noor`, `Quickoffice` → **18 total APK E2E**). |
| 3 · Register-VM / Kotlin, CFG & Java 14–21 Generic Hardening | Recovered register-VM allocation chains, `monitorenter`/`monitorexit` scopes & cross-class JDK exception LUBs; fixed D8 shadowed-outer `try`/`catch` inversion, multi-catch terminal `try` boundaries + `StringConcatFactory` `OriginPC`, `SourceGenericInvocationBound` cloning stubs, `IfRewriter` exit drops, `HideNext` break retargeting, JEP 441 constant `typeSwitch` labels, JSpecify `TYPE_USE` bridge annotations, and `InlineInnerClasses` explicit-capture `static` marking. |
| 4 · Byte-Exact SSA, Generic & I/O Optimizations + Sealed CI | `destinationBindings` CSR/DSU (`-82.5%` allocs, `3.09×` CPU), `registryForWithCounter` `LocalsGen` O(1) dedup (`2.90×` CPU), `signatureReferences`/`skipSigType` (`1.30×` generic JAR speedup), decoupled `JarFS` sibling caches, pooled `zipx` `flate.Reader`, and preserved Stage B `-71.7%` / Stage A `-54.9%` peak RSS cuts. All 5 GitHub Actions CI gates + `-race` green. |

## Validation of v1.4.1 (Stage B RSS Overhaul `-69%` to `-72%`, 379 Artifacts / 1.60M Classes, 72/72 Runtime Oracles, Java 22–24 & Inner-Class Inlining)

Measured with the pure-Go `CGO_ENABLED=0` binary (`javajive 1.4.1`, OpenJDK 21 +
`android-36.jar`), preserving **zero post-hoc source-text patches**
(`len(RegisteredSourceRewriteOrder()) == 0`, `0` `JDEC_*` tokens, `0` third-party
library/app names in non-test `.go` files). `v1.4.1` builds on `v1.4.0 GA` with a
**Stage B RSS memory & determinism overhaul** (fixing the `ssabuild.Build` `frontier.high`
slice leak, adding a deterministic RPO min-heap worklist, staging SSA pipeline release,
heap-weighting `JarFS.parsedClasses`, sharing a read-only missing-class sentinel, releasing
all archive indices on `JarFS.Close()`, and eliminating sibling constructor signature import
leaks), **2 additional GitHub-only unseen long-tail rounds** (+29 artifacts across Java 6–24,
Kotlin/Compose/R8, Clojure AOT, and Java 21 `SwitchBootstraps`/Records), **same-unit
`InlineInnerClasses` & crossing exception-table diagnostics**, and **Java 22–24 classfile
support (`major 66–68`)**. Canonical static ledger:
[docs/validation/tested-artifacts.json](docs/validation/tested-artifacts.json).

| Dimension | Result (`javajive 1.4.1` — Default CLI, Zero Source Patches) |
|---|---|
| 1 · 379 Verified Production Artifacts (`1,604,659` Classes/Files) | **379 unique artifacts** across **371 families** (**106 real Android APKs**, **269 JARs**, **3 AARs**, **1 JDK 21 JImage**) — **`1,604,659` verified classes/files**, **`0` panics**, **`0` `VerifyError`**, **`0` `ClassFormatError`**, **`0` `javac` syntax errors**; preserves the **99.67%** core 28-JAR zero-patch baseline (**98.62%** strict `Precision`, **100.0%** Wave-3 blind). |
| 2 · 72 / 72 Differential Runtime Oracles (incl. 8 Android APK E2E) | **72 / 72 byte-identical (`IDENTICAL=true`)** under `java -Xverify:all -ea` with zero original JAR on classpath for rebuilt-only targets — adding **16 unseen GitHub-only v1.4.1 oracles** (14 JARs incl. `dev-mccue-json` Java 21 Records/`SwitchBootstraps`, `luaj-core`, `yamlbeans`, `json-java`, `automaton`, `ed25519`, `exp4j`, `jchardet`, `jcommander`, `jmustache`, `jsemver`, `minimal-json`, `parsii`, `qr-code-gen` + **2 new Android APK E2E oracles**: `SD Maid SE`, `AdAway` → **8 total APK E2E**). |
| 3 · Stage B RSS Memory Overhaul (`-69%` to `-72%` Peak RSS, Byte-Exact) | `CGO_ENABLED=0` CLI A/B across 40,209 real classes (`diff -rq == 0`): **`TwidereX.jar`** (16,661 cls, 30.9 MB) **peak RSS `1,793.41 → 507.63 MB` (`-71.7%` / `3.53×`)**, live peak heap `701.1 → 169.6 MB` (`-75.8%`), end post-GC heap `83.1 → 19.8 MB` (`-76.2%`), wall `171.24s → 154.60s` (`1.11×`); **`smarttube.jar`** (23,481 cls, 67.2 MB) **peak RSS `2,073.44 → 637.75 MB` (`-69.2%` / `3.25×`, `-1.40 GiB`)**; 233-local serializer peak heap **`571.6 → 108.5 MB` (`-81.0%`)**, `TotalAlloc` `-90.7%`, `2.5–3.3×` faster. |
| 4 · Java 22–24 Support, `InlineInnerClasses` & Long-Tail Correctness | Supports Java 22–24 classfiles (`major 66–68`) & standalone DEX detection; `DecompileOptions.InlineInnerClasses` & crossing `exception_table` diagnostics; fixed 10 Round 11–12 P0/P1 defects (silent `aconst_null → "null"` narrowing across 3,961 APK sites, Java 14+ switch-expression arm drops, discarded `anewarray`, ternary overflow, synchronized `for`-prefixes, guard/interior `checkcast` returns, and sibling constructor signature import-leak nondeterminism). All 5 GitHub Actions CI gates + `-race` green. |

## Validation of v1.4.0 GA (Stage A Streaming Memory Overhaul, 1.48M-Class Long-Tail Ledger, 56/56 Runtime Oracles & Audit Hardening)

Measured with the pure-Go `CGO_ENABLED=0` binary (`javajive 1.4.0`, OpenJDK 21 +
`android-36.jar`), preserving **zero post-hoc source-text patches**
(`len(RegisteredSourceRewriteOrder()) == 0`, `0` `JDEC_*` tokens, `0` third-party
library/app names in non-test `.go` files). `v1.4.0 GA` builds on `v1.3.0`/`v1.3.1`
(explicit `WriteObjectLayout` & lossless JVM Modified UTF-8 serialization) with a
full Stage A streaming memory architecture, **10 cumulative unseen long-tail
validation rounds** (+186 new artifacts across Java 6–21, Kotlin/Compose/R8,
Scala 3, Clojure, ECJ, and legacy `jsr`/`ret`), and **5 classes of deep security &
algorithmic audit hardening** (`MEM-03`, `REC-05`, `ALG-08`, `MEM-10`, `SEM-07`).
Canonical static ledger:
[docs/validation/tested-artifacts.json](docs/validation/tested-artifacts.json).

| Dimension | Result (`javajive 1.4.0` — Default CLI, Zero Source Patches) |
|---|---|
| 1 · 350 Verified Production Artifacts (`1,479,625` Classes/Files) | **350 unique artifacts** across **342 families** (**98 real Android APKs**, **248 Maven JARs**, **3 AARs**, **1 JDK 21 JImage**) — **`1,479,625` verified classes/files**, **`0` panics**, **`0` `VerifyError`**, **`0` `ClassFormatError`**, **`0` `javac` syntax errors**; preserves the **99.67%** core 28-JAR zero-patch baseline (**98.62%** strict `Precision`, **100.0%** Wave-3 blind). |
| 2 · 56 / 56 Differential Runtime Oracles (incl. 6 Android APK E2E) | **56 / 56 byte-identical (`IDENTICAL=true`)** under `java -Xverify:all -ea` with zero original JAR on classpath for rebuilt-only targets — adding **31 unseen v1.4.0 oracles** (25 JARs incl. `HdrHistogram`, `eddsa`, `univocity-parsers`, `javapoet`, `failsafe`, `tagsoup`, `google-java-format`, `jenetics`, `zip4j`, `joni`, `oro`, `fastcsv` + **6 full Android APK E2E DEX→JAR→Java→recompiled-only oracles**: `OpenCamera`, `Markor`, `Tasks`, `Fossify Contacts`, `Podverse`, `PipePipe`). Caught & fixed P0 silent semantic bugs including String literal `"null"` misclassification (`IsNullLiteral`) and 8 control-flow/type-coercion defects. |
| 3 · Stage A Streaming Memory Overhaul & Up to `6.92×` `pprof` Speedups | On 11-DEX `myexpenses.apk` (36 MB / 34,904 classes, 2× alternating A/B): **peak RSS `966.80 → 436.01 MB` (`-54.9%`)**, **cumulative `TotalAlloc` `10.35 → 2.18 GB` (`-78.9%`)**, **`Mallocs` `-84.6%`**, **wall time `27.92s → 16.41s` (`1.70×`)**, **100% byte-identical JAR (`cmp -s == 0`)**. Stage B speedups: **`jsqlparser-5.4` `6.92×`** (`-80.7%` allocs), **`zio-streams_3` `6.85×`** (`-82.6%` / `-9.47 GB` allocs), **`JarFS` Clock `2.08×`**, CSR SSA & Wave 2 Stage B `-25–31%` allocs (`1.30–1.36×`, `diff -rq == 0`). |
| 4 · Security & Algorithmic Audit Hardening (`MEM-03`, `REC-05`, `ALG-08`, `MEM-10`, `SEM-07`) | Pre-checked JSR 16-bit bytecode & copy ceiling (`jsr_inline.go`); default safe `MaxASTDepth = 512`, cancellable `RenderGuarded()`, bounded generic/array signature recursion (`<= 256`/`<= 255`), and iterative explicit-stack `ScanCoreInfo()` with `WorkBudget` charging; iterative O(N) `strings.Builder` `JavaExpression.String`, central `maxReplaceVisits`, exact expanded-tree DAG rejection (`AssertStatementsAcyclic`), and `visited` sets in `NodeRoute`; cloned/capped keys in `javaClassTypeCache` & bounded `CacheWithKey`; min-end heap `crossingSingleSpanCoverage` & per-element `OP_DUP2_X1` user tracking. All 5 GitHub Actions CI gates + `-race` green. |

## Validation of v1.3.0 GA (Production Resilience, Resilient CLI Defaults, MR-JAR Caching & DEX/Java 21/Serialization Hardening)

Measured with the single final pure-Go `CGO_ENABLED=0` binary (`javajive 1.3.0`,
OpenJDK 21.0.2 + `android-34.jar`), preserving **zero post-hoc source-text patches**
(`len(RegisteredSourceRewriteOrder()) == 0`, `0` `JDEC_*` tokens, `0` third-party
library/app names in non-test `.go` files). `v1.3.0 GA` resolves 13 production
availability, verifier, serialization, and decompiler defects uncovered across
two independent unseen-corpus GA audit waves (**32 unseen Maven JARs**, **21
real-world production APKs** up to 338.6 MB / 29 DEX / 58,432 classes, and **7
unseen differential runtime oracles**): resilient default CLI (`DexFailureRecover`
on Android containers + retained `Precision` on archives, with `--strict` to opt
into fail-fast zero-retention), per-entry panic, corrupt nested-JAR & corrupt
sibling-DEX containment, empty JAR support, bounded `64 MiB` MR-JAR parsed-class
caching + zero-alloc `WorkBudget.ChargeRead`, DEX lone UTF-16 surrogate literal
preservation + multi-catch `Throwable` provenance + 50 Android API 34 exception
superclasses + `move`/`move-wide` float/int & `Bits32`-zero verifier fixes,
byte-exact `TC_LONGSTRING` (`0x7c`) & `TC_BLOCKDATALONG` (`0x7a`) serialization
roundtrip, and decompiler fixes for multi-exit nested loops, Java 21 guarded
nested polymorphic record patterns, `LabeledBlockStatement` AST visitors,
reflection/bridge lambda over-stubbing, and widened string literals.
Full verification ledger:
[docs/convergence/v1.3-final-verification.md](docs/convergence/v1.3-final-verification.md).

| Dimension | Result (`javajive 1.3.0` — Default CLI, Zero Extra Flags) |
|---|---|
| 1 · 32 Unseen Maven JARs (Wave-1 & Wave-2, MR-JAR, Legacy `jsr`/`ret`, Non-Java JVM) | **Wave-1 (12 JARs + 3 AARs)**: `byte-buddy-1.15.11.jar` (5,795 classes, MR-JAR) **>240s hang → `22.32s`** (`13` stubs); `guava-33.4.0-jre.jar` **`2.78s`, `1` stub** (was `240`); `spring-core-6.2.1.jar` **`2.10s`, `4` stubs** (was `16`); `reactor-core-3.7.1.jar` **`0` stubs**; `gson-2.11.0.jar` **`0` stubs**; `clojure-1.12.0` & `scala-library-2.13.15` targeted syntax errors fixed. AARs up to **2.55×** faster (`appcompat`/`material` `0` stubs). **Wave-2 (20 new JARs, `25,664` `.java` files)**: **`0` `javac` syntax errors across all 25,664 files**, **11 / 20 at `0` stubs** including `kafka-clients-3.9.0.jar` (`3,842 / 3,842`, `0` stubs, was `7`), `protobuf-java-4.29.1.jar` (`738 / 738`, `0` stubs, was `3`), `poi-5.3.0`, `pdfbox-3.0.3`, `jetty-server-12.0.15`, `netty-codec-http2`, `duckdb_jdbc-1.1.3` (69.5 MB), and all 4 legacy Java 1.2–1.4 `jsr`/`ret` JARs (`axis-1.4`, `bcel-5.1`, `commons-httpclient-3.1`, `xercesImpl-2.6.2`); `scala3-library_3-3.6.2` dropped 81 `altMetafactory` bridge stubs (`149 → 112`). |
| 2 · 21 Production APKs (Nextcloud 58,432 Classes & 9 Wave-2 APKs / 141,324 Classes) | **21 / 21 real-world production APKs succeed (`exit=0`) with default CLI** (up from `0 / 12` in `v1.2.0`). `nextcloud-files-gplay-350010090.apk` (147.2 MB, 7 DEX 039, **58,432 classes**, `359,101 / 376,829` methods): **0.6s fatal crash → `22.08s`** and **`0` `VerifyError` / `0` `ClassFormatError`** under `java -Xverify:all`. **Wave-2 9 massive APKs** (up to 338.6 MB Element X, 29-DEX Termux, 21-DEX **43,758-class Jellyfin** `45 → 0 VerifyError`s): **141,324 classes / 64 DEX**, **`0` `VerifyError`, `0` `ClassFormatError`, `0` `ICCE`, `0` `javac` syntax errors** across 33,770 scanned files. |
| 3 · 7 Unseen Runtime Oracles, Java 21 Torture & Byte-Exact Serialization | **7 / 7 unseen differential runtime oracles `IDENTICAL=true`** under `-Xverify:all` (`snakeyaml-2.3`, `jackson-core-2.18.2`, `gson-2.11.0`, `jsoup-1.18.3`, `commons-collections4-4.4`, plus Wave-2 heavyweights `rhino-1.7.15` JS compiler [`99.08%`] and `h2-2.3.232` SQL engine [`98.39%`]). 16-feature **Java 21 torture fixture**: **`0` stubs** (was `3`), clean `--release 21 --enable-preview` recompile & execution. **`javajive serial`**: byte-exact + OpenJDK 21 verified across 70,009 B `TC_LONGSTRING` (`70796B`), 4,096 B `TC_BLOCKDATALONG` (`8297B`), `TC_PROXYCLASSDESC` (`180B`), `Externalizable` (`63B`), and cyclic primitive-array/NaN/lone-surrogate streams (`70477B`). |
| 4 · Fault Isolation, Fuzzing (11.7M Execs), 200-Cycle Soak & CI | `empty.jar` exits cleanly (`exit=0`, `20ms`); per-entry panic recovery with concise `file:line` stack diagnostics (`ConcisePanicLocation`) across `dex2jar` (`skip_class_panic`), `jarwar` (flat & `--structured`), `inspect`, and CLI; corrupt nested-JAR & corrupt/duplicate sibling-DEX isolation under `FailureRecover`; fixed encrypted-ZIP nil-password panic (`zipx`) and 14 `serialization/` OOM/cycle/stack-overflow/typed-nil hazards; bounded `sync.Pool` & `JarFS.Close()` cache reclamation. **10 / 10 Go fuzz targets (`11,699,242` execs, `0` crashes)**; **200-cycle multi-APK/JAR soak** (`120` seq + `80` 4-way concurrent across 21 APKs & 16 JARs, `27m37s`): **`200 / 200` pass, `0` errors, `goroutines=1`, `tempLeaks=0`, flat `14.8 MiB` post-GC heap**. Coverage uplifted (`javajive` `78.1%`, `serialization` `66.6%`, `zipx` `44.8%`, `cmd` `72.6%`, `inspect` `81.3%`, `dex2jar/input` `90.8%`). All `CGO_ENABLED=0` builds, `go vet`, `requiredci` (4 groups + coverage + `-race`, 40 new tests), and `-race`: **all pass**. |
| 5 · Wave-4 55-Artifact Audit (`265,756` Classes) & Up to `6.50×` `pprof` Speedups | **36 additional unseen Maven JARs (`50,756` `.java`) + 19 additional unseen production APKs (`215,000` classes)** (cumulative v1.3.0: **68 JARs + 3 AARs + 40 APKs**, `>450k` classes): **`55 / 55` `exit=0`**, **`0` panics** (`jruby-core` `2 → 0`), **`0` `VerifyError`/`ClassFormatError`/`ICCE`** across `215,000` APK classes (`Home Assistant` 54,589 cls `2 → 0`, `Aves` 13,574 cls `1 → 0`), **`0` `javac` syntax errors** across `123,475` compiled `.java` files (`grpc-core` `3 → 0`, `undertow-core` `2 → 0`, `Tusky` `1 → 0`), plus **3 new bit-exact runtime oracles** (`commons-math3`, `commons-compress` & `bcprov-jdk18on` SHA-256/AES-128, cumulative **10 / 10 `IDENTICAL=true`**). 8 `pprof`-guided optimizations deliver head-to-head A/B speedups: **`FairEmail` Stage A `6.50×`** (`92.84s → 14.29s`, allocs `-75.7%`), **`tasks` `3.19×`**, **`InnerTune` `3.10×`**, **`StreetComplete` `2.84×`** (`protoSignature` `13.96 GB → <14 MB`), **`jruby-core` `3.20×`** (`140.89s → 43.99s`, allocs `225.2 GB → 81.1 GB`), **`jooq` `2.06×`**, **`calcite-core` `1.83×`**, **`Tusky` Stage B `1.14×`**; 50-cycle post-opt soak flat at `25.1 MiB` heap (`0` leaks). |

## Validation of v1.2.0 GA (Next-Gen Pure-Precision Certificates, R8/DEX Desugaring & COW SSA Memory Governance)

Measured with the single final pure-Go `CGO_ENABLED=0` binary (`javajive 1.2.0`,
OpenJDK 21.0.2 + `android-34.jar`) across **both** retained production mode and
strict zero-retention `Precision` mode (`RetainUnprovedSource=false`), preserving
**zero post-hoc source-text patches** (`len(RegisteredSourceRewriteOrder()) == 0`,
`0` `JDEC_*` tokens, `0` third-party library/app names in non-test `.go` files).
`v1.2.0 GA` lands Pure-`Precision` Bytecode Soundness Certificates 1–5, `__caseN/`
case-fold archive directory isolation, multidex JVMS §4.7 attribute reconciliation,
Strategy A+B R8 lambda desugaring, Java 17 `sealed`/`permits` & Java 21
`enumSwitch`/statement `typeSwitch`, JLS §15.12.2/§15.12.3/§18.5.2 overload,
wildcard, `VarHandle` polymorphic-signature & target-typed return witnesses, a
**21.4×** CHK dominator engine, and copy-on-write SSA/Frame + DEX web slot reuse.
Full dual-mode ledger:
[docs/convergence/v1.2-final-verification.md](docs/convergence/v1.2-final-verification.md).

| Dimension | Result (`javajive 1.2.0` — 0 `sourceRewrite` Text Patches) |
|---|---|
| 1 · Multi-wave JARs (Dual-Mode: Retained / Strict `Precision`) | **All 28 pure-Java JARs (12,888 units incl. MR)**: **99.67% clean (`12,845 / 12,888`)** in retained mode (defects **-41.9%** `74 → 43`, error lines **-69.1%** `188 → 58`, **19 / 28 at 100.0%**) and **98.62% clean (`13,811 / 14,004`, +3.86pp)** in strict zero-retention `Precision` (defects **-73.7%** `734 → 193`, error lines **-93.1%** `11,966 → 824`, **16 / 28 at 100.0%**; `javaparser` `52.55% → 95.35%`, `ecj` `69.10% → 97.48%`, `ejml` `84.46% → 97.97%`, `aircompressor` `90.40% → 99.20%`) — **0 `javac` syntax errors and 0 `VerifyError` in both modes**. **Wave-3 untouched blind holdout** (`fastdoubleparser` incl. Java 11–21 `VarHandle` MR units, `commonmark`, `re2j`, `bcel`; 780 units / 773 base): **100.0% (`780 / 780`) in both modes**. **Wave-2**: **99.94% (`1,607 / 1,608`)** (`hppc` `97.50% → 99.90%`). **Wave-1 pure-Java holdout**: **99.40% (`3,155 / 3,174`)**. **Known-13**: **99.69% (`7,303 / 7,326`, `bcprov` `99.98%`)**. **Extra 30th blind JAR** (`commons-lang3-3.17.0`): **98.73% (`390 / 395`) in both modes**. Pure-Kotlin `kotlinx-coroutines-1.8.1`: **70.13% (`608 / 867`)**, 0 syntax errors. |
| 2 · `javac` + `java -Xverify:all` & 11 Production APKs | **30 / 30 JARs verified under `java -Xverify:all` with 0 `VerifyError` / `ClassFormatError` / `IncompatibleClassChangeError`**. **11 production Android APKs (91,386 classes, DEX 035–039)**: **0 DEX stubs, 0 `VerifyError`, 0 `javac` syntax errors, 0 OOMs** in both modes; **84.7% (`77,384 / 91,386`, 0 fallbacks)** zero-patch phantom-classpath lower bound (`Magisk` **96.7%**, `PdfViewer` **89.9%**, unseen holdouts **88.1% / 87.0% / 84.5%**; **73.8% [`67,422 / 91,386`, +4,758 clean classes]** in strict `Precision`, `aegis` `0.0% → 73.4%`). |
| 3 · 15-Lib Runtime Oracle + 200 Generative Fuzzers | **15 / 15 libraries byte-identical (`ALL IDENTICAL: true`)** under `-Xverify:all`, with **13 / 15 in `rebuilt-only` mode** (`hppc-0.10.0` promoted to `36/0` `rebuilt-only`; **10 / 15 `rebuilt-only`** in strict `Precision`, newly promoting `ejml`, `aircompressor`, and `commonmark`). **Generative differential fuzzers (`FuzzFlesh` + `Hephaestus`)**: **200 / 200 programs (`3,600` JVM executions) byte-identical in strict `Precision`**. |
| 4 · Memory Governance, Performance & Sealed CI Gates | On `NewPipe_v0.29.3.apk` (11,501 classes), COW `Frame.Locals`, shared `[]Origin`, reference-counted `WorkBudget.CheckAlloc` (`256 MiB` per-method cap), and DEX web slot reuse cut CLI peak WorkingSet **13.08 GiB → 1.28 GiB (10.2× lower)** and wall time **332.56s → 72.74s (4.57× faster)**; CHK dominator engine runs **21.4× faster**. `CGO_ENABLED=0 go build ./...`, `-tags javajive_full_jdk`, `go vet ./...`, `requiredci -check` & all 4 groups (`9,595 / 11,455` DEX stmts), and 22-package `go test -race` (`0` races): **all pass**. |

## Validation of v1.1.0 GA (Single-Core Scientific SSA & Zero Text Patches)

Measured with the single final pure-Go `CGO_ENABLED=0` binary (`javajive 1.1.0`,
OpenJDK 21.0.2 + `android-34.jar`) across **both** retained production mode and
strict zero-retention `Precision` mode (`RetainUnprovedSource=false`). `v1.1.0 GA`
retires legacy dual-track local/slot heuristics and purges **100% of post-hoc
source-text/regex patches** (`len(RegisteredSourceRewriteOrder()) == 0`, `0`
`*_remaining.go` files, `0` `hardjar_shape.go`, `0` `JDEC_*` tokens, `0`
third-party library/method names in non-test `.go` files; **`-30,941` net LOC
deleted**: `+16,862 / -47,803` across 301 files) in favor of a single-core
scientific SSA pipeline (`MethodIR → frametransfer → ssabuild → Boissinot
ssalower → Bellamy/JLS §18 typesolve → Janssen–Corporaal CNS`). Full dual-mode
ledger: [docs/convergence/phase4-final-verification.md](docs/convergence/phase4-final-verification.md).

| Dimension | Result (`javajive 1.1.0` — 0 `sourceRewrite` Text Patches) |
|---|---|
| 1 · Multi-wave JARs (Dual-Mode: Retained / Strict `Precision`) | **All 28 pure-Java JARs (12,881 units)**: **99.43% clean (`12,807 / 12,881`)** in retained mode (**18 / 28 at 100.0%**) and **94.76% clean (`13,263 / 13,997`)** in strict zero-retention `Precision` — **0 `javac` syntax errors and 0 `VerifyError` in both modes**. **Wave-3 untouched blind holdout** (`fastdoubleparser`, `commonmark`, `re2j`, `bcel`; 773 units): **100.0% (`773 / 773`) in both modes**. **Wave-1 pure-Java holdout** (8 JARs, 3,174 units): **99.37% (`3,154 / 3,174`)**, surpassing 106-patch `v1.0.0`'s 99.34% (`classgraph` & `aircompressor` 100.0%, `janino` 99.81%, `ecj` 99.24%). **Known-13**: **99.62% (`7,298 / 7,326`)**. **Wave-2**: **98.38%** retained / **99.56%** strict `Precision`. Pure-Kotlin `kotlinx-coroutines-1.8.1`: **70.24% (`609 / 867`)**, 0 syntax errors in both modes. |
| 2 · `javac` + `java -Xverify:all` & 11 Production APKs | **29 / 29 JARs verified under `java -Xverify:all` with 0 `VerifyError` / `ClassFormatError` / `IncompatibleClassChangeError`**. **11 production Android APKs (91,386 classes, DEX 035–039)**: **0 DEX stubs, 0 `VerifyError`, 0 `javac` syntax errors, 0 OOMs (`<4 GiB` soft heap cap)** in both modes; **84.5% (`77,231 / 91,386`)** zero-patch phantom-classpath lower bound (`Magisk` **96.1%**, unseen holdouts **88.3% / 85.6% / 83.6%**; **72.0%** in strict `Precision`). |
| 3 · 15-Lib Runtime Oracle + 200 Generative Fuzzers | **15 / 15 libraries byte-identical (`ALL IDENTICAL: true`)** under `-Xverify:all`, with **12 / 15 in `rebuilt-only` mode** (`aircompressor` upgraded to 100% `rebuilt-only`; 7 / 15 `rebuilt-only` in strict `Precision`). **Generative differential fuzzers (`FuzzFlesh` 100 reducible/irreducible/exception CFG programs + `Hephaestus` 100 generic/F-bound/`CAP#1`/SAM programs)**: **200 / 200 programs (`3,600` JVM executions) byte-identical in strict `Precision`** on an isolated classpath. |
| 4 · Single-core LOC proof, race & sealed CI gates | `core/code_analyser.go` `-3,179` LOC (`8,637 → 5,458`), `rewriter/rewrite_var.go` `-91.3%` (`3,209 → 278`), `dumper.go` `-6,443` LOC (`13,804 → 7,361`). `CGO_ENABLED=0 go build ./...`, `-tags javajive_full_jdk`, `go vet ./...`, `requiredci -check` & `-run contract|corpus|algorithm|dex`, and 22-package `go test -race` (`0` races): **all pass**. |

## Validation of v1.0.0 GA

Measured with the single final pure-Go `CGO_ENABLED=0` binary (`javajive 1.0.0`,
OpenJDK 21.0.2 + `android-34.jar`) across all four anti-overfitting dimensions.
Zero `JDEC_*` environment switches (`git grep JDEC_ -- '*.go'` is empty), zero
sample/class/package/method-specific rules, zero new `*_remaining.go` patches,
`classparser/rewrite_contract.go` untouched, and zero degradation to `Precision`
mode formal proofs (every unproved compatibility recovery stays gated on
`RetainUnprovedSource`, while the two JLS §14.15 / dominator-tree CFG fixes
strengthen both `Precision` and `Compatibility` modes). Release decision:
**v1.0.0 GA** — all release gates passed.

| Dimension | Result (final v1.0.0 binary) |
|---|---|
| 1 · Unseen holdouts (Wave-1, Wave-2, untouched Wave-3) | **Wave-3 untouched blind holdout** (4 new JARs: `fastdoubleparser`, `commonmark`, `re2j`, `bcel`; 773 units): **100.0% clean (773 / 773)**, 0 syntax errors, 0 verify errors. **Wave-2** (`jctools-core`, `hppc`, `snakeyaml-engine`; 1,608 units): **100.0% clean (1,608 / 1,608)** with optional OSGi annotations (**99.56%**, 1,601 / 1,608 without OSGi — all 7 are `package-info.java` `org.osgi.annotation.*`). **Wave-1** (8 pure-Java JARs, 3,174 units): **99.34% clean (3,153 / 3,174)** (`ejml-ddense` **100.0%**, `vavr` 93.2% → **97.1%**, `janino` **99.6%**, `ecj` **99.2%**); pure-Kotlin stress JAR `kotlinx-coroutines-core-jvm-1.8.1` reported separately at **70.7% (613 / 867)** (0 syntax errors, 333 / 0 verified). **3 unseen APKs (35,996 classes)**: **89.0% / 87.0% / 84.6%** phantom-classpath clean. |
| 2 · `javac` + `java -Xverify:all` | **Known-13 JARs (7,326 units): 99.86% clean (7,316 / 7,326)** — 9 / 13 at 100.0% (including `apfloat-1.10.1`), failing units 45 → **10**, error lines 99 → **13**, 0 syntax errors, 5 method stubs. **All 28 pure-Java JARs combined (12,881 units): 99.76% clean (12,850 / 12,881)** (99.70% without optional OSGi annotations on `jctools`), **20 / 28 at 100.0%**. **All 29 JARs (13,748 units): 0 syntax errors and 29 / 29 verified under `java -Xverify:all` with 0 VerifyError / ClassFormatError / IncompatibleClassChangeError**. **11 production APKs (91,386 classes, DEX 035–039): 0 DEX stubs, 0 VerifyError, 0 `javac` syntax errors**, 1,150 method stubs, **85.4% (78,052 / 91,386)** phantom-classpath clean lower bound (equal or higher on all 11 apps). |
| 3 · Differential runtime oracle (`-Xverify:all`) | **15 / 15 libraries byte-identical (`ALL IDENTICAL: true`)** between the original JAR and decompile → recompile classes (new: `hppc`, `snakeyaml-engine`, `re2j`, `commonmark`; `ejml-ddense` upgraded to rebuilt-only). **13 / 15 run in `rebuilt-only` mode (original library JAR completely excluded from classpath)**; only `jgrapht` (83 / 24) and `vavr` (96 / 26) use rebuilt-first fallback. |
| 4 · Sealed repository gates (idle CPU) | `CGO_ENABLED=0 go build ./...`, `go build -tags javajive_full_jdk ./...`, `go vet ./...`, `requiredci -check` and `-run contract|corpus|algorithm|dex` (DEX coverage 8,700 / 10,369 statements; sealed inventory updated to `classparser` 4,214 / `values` 296 / `rewriter` 285 tests), `./classparser/decompiler/...`, `./test/cross`, `./test/complexjar`, `./test/external`: **all pass**. |

- **Real silent CFG bugs caught by the oracle & fixed in both modes.**
  1. *Nested-switch labelled break (JLS §14.15)*: unseen `re2j-1.8` recompiled
     100% and passed `-Xverify:all`, yet hung at runtime in `Parser.parseInternal`
     because `externalSharedSwitchContinuation` claimed an outer switch merge
     despite a competing normal exit and `SwitchRewriter1` emitted an unlabeled
     `break;` inside an inner switch. Fixed generally via unique-exit proof
     (`len(counts) == 1`), labelled outer switches (`SWITCH_N:`), and label-aware
     completion/retargeting (`TestNestedSwitchLabelledBreakRoundtrip`).
  2. *Post-switch `while`-loop back-edge preservation*: the new `SWITCH_N:`
     label immediately exposed a pre-existing silent bug across 5 JARs (`asm`,
     `jgrapht`, `bcprov`, `janino`, `ecj`) where `SwitchRewriter1` rewrote a
     post-switch `while` loop's back-edge into a bare `break;` (compiling cleanly
     while truncating the loop to 1 iteration). Fixed via the dominator invariant
     `!(source == mergeNode || IsDominate(mergeNode, source))`
     (`TestPostSwitchWhileLoopPreservesBackEdge`).
- **General type-system & nestmate convergence.** Multi-alias `SlotWeb`
  F-bounded type-variable propagation; method-scope generic factory return,
  fluent builder field-store, and generic-array (`T[]` / `Constructor<T>[]`)
  bridging; enclosing `<init>` outer-parameter and `this` parameterization
  recovery; non-erasing inline lambda SAM instantiation and wildcard/bounded
  method-reference erasure; differential-slot overload disambiguation; JEP 181
  cross-file nestmate private access recovery; same-package guard on imported
  suffix LUB and `INEG` narrowing casts.
- **Honest scope & remaining boundaries.** 31 failing units (0.24%) remain across
  the 28 pure-Java JARs (`vavr` 11, `ecj` 6, `hipparchus` 4, 2 each in `jgrapht`,
  `bcprov`, `javaparser`, `janino`, `classgraph`). Pure-Kotlin `kotlinx-coroutines`
  is 70.7% due to Kotlin-only bytecode constructs with no Java spelling (JLS 3.8
  hyphenated inline-class names, JLS 8.1.5 dual supertypes) and 81 irreducible
  `invokeSuspend` stubs. Whole-APK source recompilation is bounded by R8
  minification and Kotlin erasure (85.4% phantom-classpath lower bound). The
  15-library runtime oracle provides strong deterministic evidence rather than an
  exhaustive formal proof for every library method; DEX 040/041 are covered by
  fixed corpus tests.

See [BENCHMARK.md](BENCHMARK.md) for all per-artifact tables.

## Validation of v0.15.0

Measured with the final pure-Go `CGO_ENABLED=0` binary (OpenJDK 21.0.2 +
`android-34.jar`), under four anti-overfitting dimensions. No fix names a class,
package, method or sample, adds a `JDEC_*` switch or a source-text rewrite; every
change is an invariant of the JVM/DEX specification, the CFG or the JLS type
system, and `Precision` mode proofs are unchanged (each new recovery is gated on
`RetainUnprovedSource`). Release decision: **v0.15.0, not v1.0.0 GA** — the
≥ 99.8% clean gate is not met.

| Dimension | Result (final v0.15.0 binary) |
|---|---|
| 1 · Unseen holdout (never used in tests or tuning) | **9 JARs, 4,041 units: 92.6% clean (3,741)**, 98.6% (3,131 / 3,174) without the pure-Kotlin kotlinx-coroutines stress JAR; ejml-ddense 81.8% → 98.6%, vavr 88.3% → 93.2%, aircompressor 92.0% → 100.0% (with its optional Hadoop dependency on the harness classpath; 92.8% without). **Untouched blind wave of 3 new JARs** (jctools-core, hppc, snakeyaml-engine; never decompiled during tuning): **1,608 units, 98.1% clean (1,578)**, 0 syntax errors, 0 verify errors. **3 unseen APKs (35,996 classes)**: 89.0% / 86.9% / 84.5% phantom-classpath clean. |
| 2 · `javac` + `java -Xverify:all` | Known **13 JARs, 7,326 units: 99.4% clean (7,281)**, 0 syntax errors, 5 method stubs. **All 25 JARs (12,975 units): 0 syntax errors and 0 VerifyError / ClassFormatError / IncompatibleClassChangeError** on every clean subset (25 / 25 verified). **11 APKs (91,386 classes, DEX 035–039): 0 VerifyError, 0 DEX stubs, 0 `javac` syntax errors**; Stage B method stubs 1,150 (known 8: 815, was 818). |
| 3 · Differential runtime oracle | **11 / 11 libraries byte-identical** between the original JAR and the decompile → recompile classes (new: ejml-ddense, vavr, aircompressor); 8 of 11 with the original library JAR removed from the classpath; jgrapht, ejml-ddense and vavr with the original JAR as a fallback (80 / 27, 25 / 1, 92 / 30 rebuilt / original classes). |
| 4 · Repository gates | `go build ./...`, `go build -tags javajive_full_jdk ./...`, `go vet ./...`, `requiredci -check` and `-run contract|corpus|algorithm|dex`, `./test/cross`, `./test/complexjar`, `./test/external`: all pass. |

- **Measurement correction.** v0.14.0 published kotlinx-coroutines as 866 / 867
  clean. One unparsable Kotlin elvis join (`LimitedDispatcher.java:38`) made
  `javac` stop in the parse phase, so the other 866 units were never
  type-attributed. v0.15.0 emits that file with 0 syntax errors, `javac` attributes
  all 867 units for the first time and the true rate is **70.4% (610 / 867)**. That
  is why the holdout total reads 92.6% instead of the published 97.6%; it is not a
  regression.
- **General fixes.** javac's synthetic `checkcast erasure(T)` is recognised as
  type-variable bookkeeping instead of a visible raw cast (JLS 4.6; it was dead
  code before because the erased bound was compared in descriptor form), including
  JDK producers such as `Class<T>.cast`; a wildcard-typed argument passed to an
  external `super(...)` keeps its unchecked conversion (JLS 8.8.7.1); Kotlin 1.9+
  enum `values()` clones through `Object[]` (JVMS 4.9.2); synthetic return-type-only
  overloads are not spelled in source (JLS 8.4.2); parameter generic types come from
  the method Signature; erased formals no longer up-cast inherited generic calls
  (JVMS 4.10.1.9); parameterized functional targets, forwarding lambdas and boxed
  method references on raw receivers (JLS 5.1.8); hybrid declaration / TYPE_USE
  annotations are emitted once; nested-member classes now receive the same retained
  recoveries as standalone classes.
- **Honest remaining boundaries.** The GA gate is not met (99.4% known, 98.6%
  non-Kotlin holdout, 98.1% blind wave; 99.0% over all 24 pure-Java JARs).
  kotlinx-coroutines is 70.4% with 81 irreducible `invokeSuspend` method stubs and
  constructs with no Java spelling (hyphenated inline-class members, JLS 3.8; raw
  and generic dual supertypes, JLS 8.1.5). Method-scope generic inference remains
  open for vavr (93.2%), hipparchus (97.6%), jgrapht (97.8%) and the hppc container
  capture pattern. Whole-APK recompilation is bounded by R8 minification and Kotlin
  erasure (phantom-classpath clean 73.4%–95.9% per app, 85.3% overall, a
  conservative lower bound). The runtime oracle is a deterministic workload, not a
  proof for every method.

See [BENCHMARK.md](BENCHMARK.md) for all per-artifact tables.

## Validation of v0.14.0

Measured with the final pure-Go `CGO_ENABLED=0` binary (OpenJDK 21.0.2 +
`android-34.jar`), under four anti-overfitting dimensions. No fix names a class,
package, method or sample; every change is an invariant of the JVM/DEX
specification, dominance/CFG analysis or the JLS type system, and `Precision`
mode proofs are unchanged. Release decision: **v0.14.0, not v1.0.0 GA** — the
boundaries below are still open.

| Dimension | Result (final v0.14.0 binary) |
|---|---|
| 1 · Unseen holdout (never used in tests or tuning) | **9 JARs, 4,041 units: 97.6% clean (3,943)**, v0.13.0 on identical dependencies 97.5% (3,940); method stubs 92 → 86; no unit regressed. **3 APKs (35,996 classes)** with the same file-level result as v0.13.0. |
| 2 · `javac` + `java -Xverify:all` | Known **13 JARs, 7,326 units: 99.2% clean (7,271)**, 0 syntax errors, 5 method stubs (25 in v0.13.0). Verification of every clean subset: **0 VerifyError / ClassFormatError / IncompatibleClassChangeError** on 20 of 22 JARs (janino and kotlinx-coroutines did not converge to a verifiable subset). **11 APKs (91,386 classes, DEX 035–039): 0 VerifyError, 0 DEX stubs, 0 `javac` syntax errors.** |
| 3 · Differential runtime oracle | **8 / 8 libraries byte-identical** between the original JAR and the decompile → recompile classes: xz, jheaps, RoaringBitmap, asm, apfloat, jts, sat4j with the original library JAR removed from the classpath; jgrapht with the original JAR as a fallback (80 rebuilt / 27 original classes). |
| 4 · Repository gates | `go build ./...`, `go build -tags javajive_full_jdk ./...`, `go vet ./...`, `requiredci -check` and `-run contract|corpus|algorithm|dex`, `./test/cross`, `./test/complexjar`, `./test/external`: all pass. |

- **What the oracle found.** `RunContainer.xor` in RoaringBitmap recompiled and
  verified but threw `ArrayIndexOutOfBoundsException` at runtime: two sibling
  inner loops sharing one outer-loop exit had lost their `break`. It is fixed in
  the CFG layer (a structured `if` now owns the loop break on its sole normal
  fall-through edge) with a regression test that fails without the fix.
- **Other general fixes.** Loop bodies never absorb strict dominators of their
  header; `super.m(...)` generic parameters resolve through non-generic
  subclasses; `strictfp` is dropped from constructors (JLS 8.8.3); lambda
  `-parameters` metadata for class files ≥ 52 and assignable non-final lambda
  formals (JLS 15.27.1); inherited member types shadow imports (JLS 6.4.1, 8.5);
  Java 11+ private interface nestmate bridges; R8-stripped `ACC_ENUM` restored on
  direct `java.lang.Enum` subclasses.
- **Honest remaining boundaries.** 84 Kotlin coroutine `invokeSuspend` state
  machine stubs (kotlinx-coroutines); static generic witnesses for poly method
  references and F-bounded matrix generics (vavr 88.3%, ejml-ddense 81.8%);
  definite-assignment/overload edges in compilers; whole-APK recompilation is
  bounded by R8 minification and Kotlin erasure — the constant-pool phantom
  classpath clean rate per APK is 73.5%–95.9% (85.3% over 91,386 classes) and is a
  conservative lower bound; the runtime oracle is a deterministic workload, not a
  proof for every method; v0.14.0 adds 3 fail-closed APK method stubs (815 → 818).

See [BENCHMARK.md](BENCHMARK.md) for all per-artifact tables.

## Validation of v0.13.0

Measured in pure-Go `CGO_ENABLED=0` builds after removing all legacy `JDEC_*`
environment switches and `internal/jdecenv` assembly (OpenJDK 21.0.2 +
`android-34.jar`):

- **13 open-source algorithmic, compiler, numerical, and crypto JARs (7,326 units)** —
  **99.1% unit-clean rate (`7,261 / 7,326`)**, **0 decompiler stubs**, and
  **0 `javac` syntax errors** across all 13 JARs. Eight libraries (`xz-1.9`,
  `jheaps-0.14`, `asm-9.7`, `asm-tree-9.7`, `asm-analysis-9.7`,
  `asm-commons-9.7`, `antlr4-runtime-4.13.1`, `RoaringBitmap-1.0.6`) recompiled
  **100.0%** in full and passed external `java -Xverify:all` with `0` errors;
  the remaining five (`bcprov-jdk18on` 99.9%, `apfloat` 99.4%,
  `javaparser-core` 98.0%, `jgrapht-core` 97.5%, `hipparchus-core` 96.0%) have
  `65` failing units concentrated in deep generic witness inference, enum
  overloads, and cross-package visibility.
- **8 real-world production Android APKs (55,390 classes across 12 DEX 035–039 entries)** —
  `dex2jar` Stage A translated `290,978` concrete DEX methods (`304,754` total)
  with **0 class shells**, **0 DEX method stubs**, and **0 JVM `VerifyError` /
  `ClassFormatError` / `IncompatibleClassChangeError`** (`55,286` verified
  `ok`, `104` `missing_dep` for optional vendor SDK extensions absent from
  `android-34.jar`). Stage B emitted `55,390 / 55,390` `.java` files (`0`
  whole-class stub files), structuring **99.72%** (`290,163 / 290,978`) of
  concrete method bodies with **0 `javac` syntax errors**.
- **Complex Java 8–21 & external container suites** — `7 / 7` suites in
  `./test/complexjar` and all WAR/AAR/EAR/APK/AAB/APKS/XAPK/APKM/DEX/JMOD/JImage
  evaluations in `./test/external` pass. See [BENCHMARK.md](BENCHMARK.md) for
  full per-artifact tables and honest failure-bucket breakdowns.

## Validation of v0.4.0

The complete **38-JAR differential audit reports zero recorded regressions** against
the fixed baseline: all 20 previously compile-clean JARs are retained and 26 now
compile in full. Baseline defects and 4 existing method stubs remain visible.
See the [per-JAR results and reproduction](docs/historical-jar-audit.md).

**250 isolated semantic round trips** record compilation, JVM verification, stubs
and runtime equality separately; original application classes are absent from rebuilt
classpaths. Manual extended workflows run the semantic and historical JDK audits;
required PR CI runs sealed pure-Go algorithm, race, coverage, and fixed-corpus gates.
These checks do not prove equivalence of every library
method. See the [implementation and remaining boundaries](docs/decompiler-semantic-audit.md).

## Historical benchmarks (v0.3.0)

The following figures were reported for v0.3.0 on 2026-09-05. They are not
current-version acceptance results or proof of behavioral equivalence.

Measured on 34 real-world jars (18,759 flattened units) via decompile → `javac --release 8`
recompile → repackage → JVM verify:

- **100% unit-clean rate** — **18,759 / 18,759** flattened units (`Outer$Inner.java`)
  recompile with **zero `javac` errors**, and **0 syntax errors** across all 34 jars (a CI-enforced
  hard assertion, so no type error can hide behind a lexer failure).
- **All 34 libraries fully round-trip** — decompile → recompile → repackage → external
  JVM `-Xverify:all` per-class verification passes end-to-end (codec is byte-identical to the
  original jar under a call differential). Locked in `provenClean`.
- **14 / 14 self-hosted algorithms** (MD5 · SHA-256 · CRC32 · quicksort · Base64 · HeapSort ·
  KMP · SwitchFSM · TryFinally · UnionFind · DiamondTryCatch · DiamondTryFinally · ForContinue ·
  ComputeIfAbsent) round-trip **byte-for-byte**.
- **#1 in a fair 3-way comparison** on the original 8-jar set — clean-unit rate **100%** vs
  Vineflower 1.10.1 (90.8%) and CFR 0.152 (79.8%); winning all 8 jars against both.

See [BENCHMARK.md](BENCHMARK.md) for the full methodology, per-jar tables and reproduction commands.

### Complex JAR corpus

A separate, CI-gated corpus exercises modern language targets rather than the
historical Java 8 libraries: Java 21 records/sealed types/pattern switches/switch
expressions, control-flow torture, Java 8 enum bodies, a 100-class scale JAR,
multi-release and modular JARs, and the packaged irreducible fixtures. Each case
is decompiled, tree-recompiled, verified with `java -Xverify:all`, and compared
against original runtime output. See
[test/complexjar/REPORT.md](test/complexjar/REPORT.md) for the inventory, fixed
defects and remaining boundaries.

## Install

```bash
# CLI
go install github.com/yaklang/javajive/cmd/javajive@latest

# Library
go get github.com/yaklang/javajive@latest
```

Or build from source:

```bash
git clone https://github.com/yaklang/javajive
cd javajive
go build -o javajive ./cmd/javajive
```

Requires Go 1.22+.

### Build tags (`javajive_full_jdk`)

By default, JavaJive embeds only the compact JDK invocation/hierarchy metadata
catalog (`classparser/jdk_metadata_catalog.json.zst`, ~132 KiB, covering JDK
8/9/11/16/17/21 method tables, generic signatures, exceptions, throwable
hierarchy, and reference supertypes) and **omits** the 7.7 MiB full JDK
constructor bytecode bundle (`jdk_constructor_code.bundle.zst`). This saves
~8.4 MiB of embedded binary/zip size in downstream consumers such as `yaklang`
while preserving full readability, type inference, and SSA/static-analysis
quality.

If you need strict offline `javac` round-trip constructor-capture and
annotation-retention proofs without supplying an external JDK declaration
resolver, opt in with the `javajive_full_jdk` build tag:

```bash
go build -tags javajive_full_jdk -o javajive ./cmd/javajive
go test -tags javajive_full_jdk ./classparser
```

Callers can inspect `javajive.HasEmbeddedJDKConstructorBundle()` (or
`javaclassparser.HasEmbeddedJDKConstructorBundle()`) at runtime. See
[classparser/jdk_metadata_catalog.md](classparser/jdk_metadata_catalog.md) for
details.

## CLI

```text
javajive <command> [arguments]

Commands:
  decompile   decompile .class files, Java archives, JDK runtime images, or Android containers into Java source
  dex2jar     convert DEX/APK/APKS/XAPK/APKM/AAB input to a deterministic JAR
  jimage2jar  convert a JDK runtime image (lib/modules, .jimage) to a JAR view
  inspect     read-only inventory and best-effort analysis of Java/Android artifacts
  classinfo   print the structure of a .class file (version, fields, methods)
  serial      Java serialization tools (subcommands: tojson, fromjson)
  version     print the version
  help        show help
```

Input is detected by content magic first, archive structure second, and the
filename extension last, so renamed artifacts keep working.

| Input | Handling |
| --- | --- |
| `.class`, directory | one class, or recursive `.class` decompilation |
| `.jar` / `.war` / `.ear` / `.zip` | Java archive; nested `.jar`/`.war`/`.ear`/`.par`/`.jmod`/`.zip` layers are decompiled in place |
| `.aar` | Android library archive; `classes.jar` and `libs/*.jar` are decompiled |
| `.par` | Java archive (extension fallback when the ZIP has no stronger marker) |
| `.jmod` | JDK module image; the four-byte `JM\x01\x00` prefix is stripped automatically |
| `.jimage` / `$JAVA_HOME/lib/modules` | JDK 9+ runtime image; converted to a package-layout JAR view. Uncompressed, zlib `zip`, and `compact-cp` resources are supported |
| `.dex` | raw DEX |
| `.apk` | root `classes.dex`, `classes2.dex`, ... multidex entries |
| `.apks` / `.xapk` / `.apkm` / `.apkx` | nested split APKs; `universal.apk` is preferred when present |
| `.aab` | Android App Bundle; every `<module>/dex/classes*.dex` is translated |

`--structured` separates `sources/`, `resources/`, and byte-exact `archives/`
for Java archives. Flat and structured exports apply the same request-scoped
cancellation, byte/entry, parser-work, output, and multi-release target policy;
an entry read/path/write failure is returned instead of silently leaving a
partial destination. Android containers always produce a translated source tree.

JImage inputs are converted to a package-layout JAR view: class resources are
exported at their package paths, while `module-info.class` and non-class
resources keep their module prefix. Uncompressed, zlib-compressed (`zip`), and
`compact-cp` (constant-pool string sharing) resources are supported, including
big-endian images. A full JDK image contains tens of thousands of classes, so
`inspect` or `JImageToJar` is a good first step.

### inspect

```bash
javajive inspect app.apk --format json
javajive inspect app.apks --format json
javajive inspect app.aab --format json
javajive inspect app.war --format json
javajive inspect java.base.jmod --format json
javajive inspect --format json /path/to/jdk/lib/modules

# Large applications: omit per-instruction disassembly and raw code units.
javajive inspect --disassembly=false --format json app.apk
```

`inspect` never translates input or writes a JAR. It reports the artifact hash
and format, a sorted archive inventory, canonical multidex provenance (including
nested APK and AAB module DEX entries), per-class and per-method inventory,
deterministic DEX disassembly, a per-class strict translation verdict, and
precise diagnostics for the first unsupported feature of each method. This keeps
real applications analyzable even when the strict translator cannot yet convert
them.

### decompile

```bash
# Single class: prints to stdout by default, or -o to write a file.
javajive decompile Foo.class
javajive decompile -o Foo.java Foo.class

# Archive: defaults to a "<input>.src" directory, or -o to choose one.
javajive decompile app.jar
javajive decompile -o ./app-src app.war

# Structured archive export: sources/, resources/, and preserved nested
# archives/ (WEB-INF/lib, EAR/lib, AAR classes.jar and fat-JAR libraries
# are decompiled in place).
javajive decompile --structured -o ./app-src app.war

# Archive classes are isolated: a malformed or future-version class becomes a
# diagnostic fallback .java entry while the remaining classes continue. The
# structured report marks each class complete, partial, or fallback and carries
# stub-method and diagnostic details.

# AAR and JMOD are ordinary archives once the container is identified.
javajive decompile -o ./aar-src library.aar
javajive decompile -o ./jmod-src java.base.jmod

# JDK runtime image: classes are exported at package paths; module-info.class
# and non-class resources keep their module prefix.
javajive decompile -o ./jdk-src /path/to/jdk/lib/modules

# DEX or Android container: run the native DEX-to-JAR pipeline and decompile
# the result. The default output directory is "<input>.src".
javajive decompile classes.dex
javajive decompile -o ./app-src app.apk
javajive decompile -o ./app-src app.apks
javajive decompile -o ./app-src app.xapk
javajive decompile -o ./app-src app.aab

# Full recovery: stub unsupported methods first, then emit traceable class
# shells for otherwise valid classes that still cannot be lowered.
javajive decompile --best-effort -o ./app-src app.apk

# Narrow recovery: only recognized method-local capability gaps become stubs.
javajive decompile --stub-methods-only -o ./app-src app.apk

# Directory: recursively decompile .class files (requires -o output dir).
javajive decompile -o ./src ./classes

# Class / directory mode and unproved R8/obfuscated source retention:
# compatibility (default) balances readability & recovery; precision enforces stricter proofs.
javajive decompile --mode precision Foo.class
javajive decompile --mode compatibility --retain-unproved -o ./src ./classes

# Very large generated methods: opt into a higher per-method analysis budget.
# Values above 1,000,000 also scale graph/scan caps.
javajive decompile -analysis-budget 2000000 Big.class
javajive decompile -analysis-budget 2000000 -o ./app-src app.jar
```

### dex2jar

```bash
javajive dex2jar -o classes.jar classes.dex
javajive dex2jar -o app.jar app.apk
javajive dex2jar -o app.jar app.apks
javajive dex2jar -o app.jar app.aab

# Full class-level recovery.
javajive dex2jar --best-effort -o app.jar app.apk

# Only recognized unsupported methods throw from a stub.
javajive dex2jar --stub-methods-only -o app.jar app.apk
```

### jimage2jar

```bash
# Convert a JDK 9+ runtime image to a package-layout JAR view without
# decompiling every class.
javajive jimage2jar -o jdk.jar /path/to/jdk/lib/modules
```

Input is detected by magic rather than the filename extension. Output is a
reproducible JAR. The default conversion is strict and transactional: it fails
on any unsupported or malformed class or method, and never emits a JAR for that
input. `--stub-methods-only` replaces only recognized method-local capability
gaps with verifier-safe `UnsupportedOperationException` stubs. `--best-effort`
includes those stubs and, when an otherwise valid class still cannot be lowered,
emits a fresh declaration-preserving class shell; reduced-metadata and minimal
shells are later fallback tiers. A minimal superclass/interface also causes its
dependents to become shells. Unsupported static initializers are replaced by a
throwing `<clinit>` rather than silently exposing null/zero values.

A degraded conversion succeeds with a nil API error and CLI exit code zero, and
is reported as `partial`; `complete` means no recorded degradation. Every
partial JAR contains deterministic `META-INF/javajive/diagnostics.json`.
Class-shell recovery also embeds a bounded, versioned `JavaJiveRecovery` class
attribute. Decompiling that class renders valid records as leading
`// javajive recovery: ...` comments. Diagnostics are field-, record-, and
payload-bounded; an explicit `diagnostics.truncated` record reports omitted
detail while summary counters retain the degradation total. Partial output is not a claim of semantic
equivalence. Malformed containers, whole-file validation failures, unknown
formats, resource limits, and internal failures still abort. All modes write a
same-directory temporary file before replacing the destination.

### Native DEX/APK support boundary

Native DEX translation is a **strict vertical slice**, not a general Android
application converter. The tested subset covers DEX 035, 037, 038, and 039
inputs whose `map_list` proves they carry no call-site, method-handle, or
hidden-API sections; annotations, debug metadata, and `SourceFile`; non-default
integer/string static constants; ordinary integer/reference control flow; fields
and invokes on object and array owners; safely paired `new-instance`/constructor
initialization; int, reference, boolean, byte, char, and short arrays including
`filled-new-array` and `fill-array-data` literals; `packed-switch` and
`sparse-switch`; `monitor-enter`/`monitor-exit`; register lifetime reuse within
one method; try/catch with `move-exception`, typed handlers, catch-all handlers,
and handlers that discard the caught exception; unreachable dead code; long,
float, and double values, including category-2 register pairs, wide constants,
conversions, comparisons, wide fields, and wide array elements; and interfaces
with static or default methods, emitted as Java 8 class files when their methods
are branch-free and handler-free. Generated class files are parser-tested and
JVM-verified, including executable branch, switch, field, invoke, constructor,
array, numeric, monitor, exception, and interface paths.
Assignability between reference types is proven through the application
hierarchy declared in the same DEX; a relation whose expected type is outside
the application is accepted, because the platform hierarchy the input was
verified against is not part of the DEX.

Still unsupported as translated bodies: `filled-new-array` of wide or floating
elements; DEX 038+ dynamic invokes and method constants; CompactDex; and APK
resources or native libraries. With `--stub-methods-only`, methods whose only
blocker is a recognized opcode/representation gap become explicit throwing
stubs. `--best-effort` additionally recovers class-local lowering and emission
failures through documented class shells. Container corruption, DEX
header/table/verifier errors, unsupported DEX versions or unparsed sections,
resource limits, and internal errors are never hidden by a shell.

Android container handling is structural:

- `.apk` input translates only canonically named `classes.dex`,
  `classes2.dex`, ... entries at the archive root.
- `.apks` / `.xapk` / `.apkm` / `.apkx` input walks nested `.apk` entries. A
  `universal.apk` is preferred when present; resource-only split APKs are
  skipped. Identical classes repeated across splits are collapsed, while
  conflicting definitions fail the conversion.
- `.aab` input translates every `<module>/dex/classes*.dex` entry across
  `base` and feature modules.

In strict mode all selected DEX files must succeed transactionally or no JAR is
produced. Recovery modes may emit a traceable partial JAR after container parsing
and whole-file validation succeed; use `inspect` for inputs that fail those
boundaries.

Container bounds default to 256 MB per DEX, 512 MB per archive/APK, 512 MB of
total DEX data, 128 DEX files, 512 nested APKs, and 2 GB of total nested APK
data. `DexOptions` fields raise these limits for larger bundles.

The container corpus under [`testdata/external`](testdata/external/README.md)
contains Tomcat WARs, bundletool APK/AAB/APKS bundles (including a 181-APK split
bundle), an AndroidX AAR, Androguard/Apktool/dex2jar fixtures, and synthetic
XAPK/APKM/EAR containers. These large real-world runs are explicit local
evaluations (`JAVAJIVE_EXTERNAL_EVAL=1`), not part of the default PR CI.
Ordinary CI keeps small synthetic container and no-panic regressions. Fuzz seed
corpora cover the classifier, JImage and compact-cp readers, `inspect`, and
Android container parsing.

### classinfo

```bash
javajive classinfo Foo.class
```

```text
class:      InvisibleAnnoSeed
super:      java/lang/Object
version:    61.0
access:     public
constants:  18

fields (0):

methods (2):
   <init>()V
   run()I
```

### serial

```bash
# Serialized binary -> JSON. (-hex: input is a hex string, -: read from stdin)
javajive serial tojson dump.bin
printf 'aced000574000568656c6c6f' | javajive serial tojson -hex -

# JSON -> serialized binary. (default prints hex; with -o writes raw bytes)
javajive serial fromjson dump.json -o out.bin
javajive serial fromjson dump.json          # prints hex
```

## Library

Use the unified facade package — one import covers all four capabilities:

```go
import (
    "os"

    "github.com/yaklang/javajive"
)

// Translate DEX/APK/APKS/XAPK/APKM/AAB bytes in memory.
jarBytes, report, err := javajive.DexToJar(dexOrContainerBytes, javajive.DexOptions{})
if err == nil {
    err = os.WriteFile("app.jar", jarBytes, 0o644)
    _ = report.Classes
}

// Translate a file and atomically write the JAR.
report, err = javajive.DexFileToJar("app.apk", "app.jar", javajive.DexOptions{})

// Translate through a private temporary JAR and decompile directly to source.
err = javajive.DecompileDEXFile("classes.dex", "app-src", javajive.DexOptions{})

// Decompile a single class (default or typed options), a Java archive, or a JDK runtime image.
src, err := javajive.Decompile(classBytes)
res, err := javajive.DecompileWithOptions(classBytes, javajive.DecompileOptions{
    Mode: javajive.Compatibility,
})
err = javajive.DecompileArchive("app.jar", "app-src")
err = javajive.DecompileArchive("/path/to/jdk/lib/modules", "jdk-src")

// Convert a JDK runtime image to a JAR view, or read one resource directly.
err = javajive.JImageToJar("/path/to/jdk/lib/modules", "jdk.jar")
image, err := javajive.OpenJImageFile("/path/to/jdk/lib/modules")
if err == nil {
    objectClass, readErr := image.Read("java.base/java/lang/Object.class")
    _ = objectClass
    _ = readErr
    _ = image.Close()
}

// Inspect class structure.
obj, err := javajive.ParseClass(classBytes)
_ = obj.GetClassName()

// Java serialization: binary -> JSON -> binary.
objs, _ := javajive.ParseSerialized(raw)          // or ParseSerializedHex(hexStr)
jsonBytes, _ := javajive.SerializedToJSON(objs...)
restored, _ := javajive.SerializedFromJSON(jsonBytes)
out := javajive.MarshalSerialized(restored...)
```

### Unified API

| Function | Purpose |
|---|---|
| `Decompile(classBytes) (string, error)` | Decompile one `.class`'s bytes |
| `DecompileWithOptions(classBytes, options) (DecompileResult, error)` | Decompile one `.class` with typed `DecompileOptions` (`Mode`, `RetainUnprovedSource`, `DisableRewriteScheduler`, `Trace`) |
| `DecompileFile(path) (string, error)` | Decompile one `.class` from disk |
| `DecompileWithResolver(classBytes, resolve)` | Decompile with a class-bytes resolver |
| `DecompileArchive(src, dst) error` | Decompile a Java archive or JDK runtime image into a directory |
| `DecompileArchiveWithAnalysisBudget(src, dst, budget) error` | Archive/JImage decompilation with an explicit per-method analysis budget |
| `DecompileArchiveWithOptions(src, dst, options) (ArchiveReport, error)` | Archive/JImage decompilation with structured/flat and budget options |
| `JImageToJar(src, dst) error` | Convert a JDK runtime image to a deterministic JAR view |
| `OpenJImageFile(path) (*JImageReader, error)` | Open a JDK runtime image for direct resource access |
| `ClassifyInput(data, name) ContainerKind` | Classify bytes by magic, archive structure, then extension |
| `ClassifyInputFile(path) (ContainerKind, error)` | Classify a file without loading the whole archive |
| `DexToJar(input, options) ([]byte, DexReport, error)` | Strict DEX/APK/APKS/XAPK/APKM/AAB conversion to a deterministic JAR |
| `DexToJarWithOptions(input, convertOptions) ([]byte, DexDetailedReport, error)` | Explicit strict or best-effort conversion with stub diagnostics |
| `DexFileToJar(src, dst, options) (DexReport, error)` | Strict file conversion using an atomic temporary JAR |
| `DexFileToJarWithOptions(src, dst, convertOptions) (DexDetailedReport, error)` | Policy-aware file conversion with atomic replacement |
| `DecompileDEXFile(src, dst, options) error` | Convert DEX/Android container through a private temporary JAR and decompile it |
| `DecompileDEXFileWithAnalysisBudget(src, dst, options, budget) error` | DEX/Android container conversion plus budgeted archive decompilation |
| `DecompileDEXFileWithPolicy(src, dst, convertOptions, budget) (DexDetailedReport, error)` | Policy-aware DEX/Android conversion and decompilation |
| `DecompileDEXFileWithArchiveOptions(src, dst, convertOptions, archiveOptions) (DexDetailedReport, error)` | Policy-aware DEX/Android conversion with explicit archive decompiler options |
| `ParseClass(classBytes) (*ClassObject, error)` | Parse one `.class`'s bytes |
| `ParseClassFile(path) (*ClassObject, error)` | Parse one `.class` from disk |
| `ParseSerialized(raw) ([]JavaSerializable, error)` | Parse a serialization stream |
| `ParseSerializedHex(hexStr) ([]JavaSerializable, error)` | Parse a hex-encoded stream |
| `MarshalSerialized(objs...) []byte` | Re-encode objects to the wire format |
| `MarshalSerializedHex(objs...) string` | Re-encode to hex |
| `SerializedToJSON(objs...) ([]byte, error)` | Convert objects to JSON |
| `SerializedFromJSON(raw) ([]JavaSerializable, error)` | Rebuild objects from JSON |

The sub-packages are also exported for advanced use:
`classparser`, `classparser/jarwar`, `dex2jar`, `serialization`.

## Differences from upstream yaklang

To stay portable and small, JavaJive makes a few deliberate trade-offs versus
yaklang. See [MIGRATE.md](MIGRATE.md) for the full mapping and migration guide.

| Area | yaklang (upstream) | JavaJive |
|---|---|---|
| Decompiler ANTLR safety net | re-validates dumped source via an ANTLR Java grammar; degrades members to stubs on failure | removed (heavy dependency); validation is a no-op, output is emitted directly |
| Support layer (`utils` / `codec` / `log` / `go-funk`) | shared monorepo packages | minimal self-contained re-implementations under `internal/` |
| `yso` gadget generator | included | not included |
| String literal charset recovery (`MatchMIMEType`) | optional GBK/GB18030 recovery | stubbed (no-op); behaviour unchanged for the vast majority of cases |

Third-party dependencies are confined to a small set of pure-Go libraries
(`gobwas/glob`, `go-viper/mapstructure`, `samber/lo`, `tidwall/gjson`,
`segmentio/ksuid`, `yeka/zip`, and a few `golang.org/x/*`).

## Testing

```bash
go test ./...                 # unit tests + JDK cross-tests (skipped if no JDK)
go test ./... -race           # data-race free (linux)
go test ./test/cross/ -v      # Java cross-tests only (needs javac/java on PATH)

# Explicit large/real-world evaluations (not part of default PR CI):
JAVAJIVE_EXTERNAL_EVAL=1 go test ./test/external
JAVAJIVE_JIMAGE_INTEGRATION=1 go test ./jimage ./test/external
```

The JDK cross-tests compile real Java artifacts at test time and verify them
against JavaJive; they `t.Skip` automatically when no JDK is present. The
[irreducible CFG corpus](test/cross/testdata/irreducible/README.md) additionally
pins generated classfiles, exact CFG topology, reviewed equivalent Java, rebuilt
JVM verification, and runtime equivalence. JavaJive emits deterministic state
machines for supported normal-edge, non-constructor regions; it does not claim
to recover the original source or identical bytecode. See
[HARNESS-WORKFLOW.md](HARNESS-WORKFLOW.md)
for how the harness and CI work.

## Project layout

```text
javajive.go      unified facade package (import "github.com/yaklang/javajive")
serialization/   Java serialization/deserialization (from yaklang common/yserx)
classparser/     class parser + decompiler (from yaklang common/javaclassparser)
dex2jar/         native DEX / APK / APKS / XAPK / APKM / AAB translator
jimage/          JDK 9+ modular runtime image (.jimage / lib/modules) reader
cmd/javajive/    CLI entry point
internal/        trimmed self-contained support layer (log / codec / funk / utils / filesys / ...)
test/cross/      JDK-backed cross-tests (javac/java)
test/complexjar/ modern Java 8-21 & irreducible CFG end-to-end corpus
test/external/   WAR / AAR / EAR / APK / AAB / JMOD / JImage evaluations
site/            static landing page deployed to GitHub Pages
```

## License

[MIT](LICENSE) © 2026 VillanCh. JavaJive is derived from
[yaklang](https://github.com/yaklang/yaklang).
