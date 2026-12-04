# Phase 0 Baseline: Bare-Core `Precision` Ablation & 106-Rule Telemetry Heatmap

> **Generated**: 2026-12-04 (JavaJive Pure Architectural Streamlining — Phase 0)
> **Binary**: `CGO_ENABLED=0` pure-Go `javajive` (`C:/Users/V/.gemini/antigravity/brain/6fe56da8-106e-4b0f-b829-d907e08eeb19/scratch/javajive_p0.exe`)
> **Compiler / Verifier**: OpenJDK 21.0.2 (`javac` + `java -Xverify:all`) + `android-34.jar`

## 0. Raw Evidence & Log Paths

All numbers in this document come directly from real execution logs without estimation:

- **25-JAR 3-Mode Ablation Logs & JSON**:
  - `Precision`: `C:/Users/V/.gemini/antigravity/brain/6fe56da8-106e-4b0f-b829-d907e08eeb19/scratch/logs/phase0/jars25_precision.txt` (`.json`)
  - `Precision + RetainUnprovedSource`: `C:/Users/V/.gemini/antigravity/brain/6fe56da8-106e-4b0f-b829-d907e08eeb19/scratch/logs/phase0/jars25_precision-retained.txt` (`.json`)
  - `Compatibility`: `C:/Users/V/.gemini/antigravity/brain/6fe56da8-106e-4b0f-b829-d907e08eeb19/scratch/logs/phase0/jars25_compatibility.txt` (`.json`)
- **11-APK Stage A + 3-Mode Ablation Logs & JSON**:
  - Stage A (`dex2jar` + `VerifyJar -Xverify:all` + `phantom.jar`): `C:/Users/V/.gemini/antigravity/brain/6fe56da8-106e-4b0f-b829-d907e08eeb19/scratch/logs/phase0/apks11_stagea.txt`
  - `Precision`: `C:/Users/V/.gemini/antigravity/brain/6fe56da8-106e-4b0f-b829-d907e08eeb19/scratch/logs/phase0/apks11_precision.txt` (`.json`)
  - `Precision + RetainUnprovedSource`: `C:/Users/V/.gemini/antigravity/brain/6fe56da8-106e-4b0f-b829-d907e08eeb19/scratch/logs/phase0/apks11_precision-retained.txt` (`.json`)
  - `Compatibility`: `C:/Users/V/.gemini/antigravity/brain/6fe56da8-106e-4b0f-b829-d907e08eeb19/scratch/logs/phase0/apks11_compatibility.txt` (`.json`)
- **11-Library Differential Runtime Oracle (`java -Xverify:all`)**:
  - `Precision`: `C:/Users/V/.gemini/antigravity/brain/6fe56da8-106e-4b0f-b829-d907e08eeb19/scratch/logs/phase0/diffrun11_precision.txt` (`.json`)
  - `Precision + RetainUnprovedSource`: `C:/Users/V/.gemini/antigravity/brain/6fe56da8-106e-4b0f-b829-d907e08eeb19/scratch/logs/phase0/diffrun11_precision-retained.txt` (`.json`)
  - `Compatibility`: `C:/Users/V/.gemini/antigravity/brain/6fe56da8-106e-4b0f-b829-d907e08eeb19/scratch/logs/phase0/diffrun11_compatibility.txt` (`.json`)
- **106 `sourceRewrite` + `hardjar_shape.go` Sub-Rule Telemetry (105,477 classes)**:
  - `C:/Users/V/.gemini/antigravity/brain/6fe56da8-106e-4b0f-b829-d907e08eeb19/scratch/logs/phase0/telemetry_106_rules.txt` (`.json`)
- **`codex` (`gpt-6.2-sol`) Root-Cause Clustering Report**:
  - `C:/Users/V/.gemini/antigravity/brain/6fe56da8-106e-4b0f-b829-d907e08eeb19/scratch/logs/phase0/codex_jars25_rootcause_cluster.md`

---

## 1. Three-Mode Ablation Design & Honest Accounting

To strictly separate **IR/AST proof relaxations** from **legacy text/regex patches**, every benchmark target was evaluated under three exact policies:

1. **`Precision` (0 text patches, `RetainUnprovedSource=false`)**: Pure proved core. All 106 `sourceRewrite` rules and `hardjar_shape.go` are bypassed; unproved ABI/source certificates fail closed.
2. **`Precision + RetainUnprovedSource` (0 text patches, `RetainUnprovedSource=true`)**: Retains readable IR/AST bodies when javac ABI certificates (e.g. stripped R8 metadata, unproved enclosing scopes) cannot close, while still executing **0 text/regex patches** (`sourceRewrite` returns input unchanged).
3. **`Compatibility` (`Mode=Compatibility, RetainUnprovedSource=true`)**: Historical v1.0.0 GA baseline with all 106 `sourceRewrite` registrations and `hardjar_shape.go` enabled.

**Zero-Masking Accounting**: Comment-only fallback files (`// decompile dump failed for ...`, `// decompile fallback for ...`) compile with 0 errors under `javac` as empty compilation units; our Phase 0 harness explicitly counts `TotalDefect = union(JavacFailFiles, FallbackFiles)` so refused classes never inflate clean rates.

---

## 2. 25 Open-Source JARs — Three-Column Ablation

### 2.1 Cohort Summary

> Cell format: `Clean / Units (Clean%) | Defect (JavacFail+Fallback) | ErrLines | Syn | StubM | VerifyOK/Fail`
> *(Note: In pure `Precision`, Multi-Release `META-INF/versions/<N>` directories retain un-underscored numeric segments, adding 1,116 MR versioned units across `bcprov` (+1,112), `apfloat` (+3), and `RoaringBitmap` (+1).)*

| Cohort | `Precision` (0 Text Patches) | `Precision + RetainUnprovedSource` (0 Text Patches) | `Compatibility` (v1.0.0 Baseline) |
|---|---|---|---|
| **Known-13** | 8,037 / 8,442 (**95.20%**) \| 405 (398+7) \| 6,535 \| 0 \| 543 \| 5,892/0 | 6,989 / 7,326 (**95.40%**) \| 337 (328+9) \| 5,842 \| 0 \| 454 \| 6,603/0 | 7,316 / 7,326 (**99.86%**) \| 10 (10+0) \| 13 \| 0 \| 5 \| 7,136/0 |
| **Wave-1 (8 Pure-Java Blind)** | 2,846 / 3,174 (**89.67%**) \| 328 (325+3) \| 5,496 \| 0 \| 436 \| 1,530/0 | 2,905 / 3,174 (**91.52%**) \| 269 (264+5) \| 5,413 \| 0 \| 19 \| 1,696/0 | 3,153 / 3,174 (**99.34%**) \| 21 (21+0) \| 39 \| 0 \| 2 \| 2,292/0 |
| **Wave-1 (`kotlinx-coroutines`)** | 791 / 867 (**91.23%**) \| 76 (1+75) \| 1 \| 1 \| 296 \| 191/0 | 585 / 867 (**67.47%**) \| 282 (282+0) \| 666 \| 0 \| 81 \| 290/0 | 613 / 867 (**70.70%**) \| 254 (254+0) \| 504 \| 0 \| 81 \| 333/0 |
| **Wave-2 (3 New Blind JARs)** | 1,606 / 1,608 (**99.88%**) \| 2 (2+0) \| 8 \| 0 \| 320 \| 1,606/0 | 1,608 / 1,608 (**100.00%**) \| 0 (0+0) \| 0 \| 0 \| 0 \| 1,608/0 | 1,608 / 1,608 (**100.00%**) \| 0 (0+0) \| 0 \| 0 \| 0 \| 1,608/0 |
| **24 Pure-Java JARs Total** | 12,489 / 13,224 (**94.44%**) \| 735 (725+10) \| 12,039 \| **0** \| 1,299 \| 9,028/**0** | 11,502 / 12,108 (**95.00%**) \| 606 (592+14) \| 11,255 \| **0** \| 473 \| 9,907/**0** | 12,077 / 12,108 (**99.74%**) \| 31 (31+0) \| 52 \| **0** \| 7 \| 11,036/**0** |
| **All 25 JARs Total** | 13,280 / 14,091 (**94.24%**) \| 811 (726+85) \| 12,040 \| 1 \| 1,595 \| 9,219/**0** | 12,087 / 12,975 (**93.16%**) \| 888 (874+14) \| 11,921 \| **0** \| 554 \| 10,197/**0** | 12,690 / 12,975 (**97.80%**) \| 285 (285+0) \| 556 \| **0** \| 88 \| 11,369/**0** |

### 2.2 Per-JAR Breakdown (All 25 JARs)

| Set | JAR | `Precision` (Clean/Units, %, Defect, StubM) | `Precision + RetainUnproved` (Clean/Units, %, Defect, StubM) | `Compatibility` (Clean/Units, %, Defect, StubM) |
|---|---|---|---|---|
| Known | `xz-1.9` | 116/116 (**100.00%**), def=0, stub=0 | 116/116 (**100.00%**), def=0, stub=0 | 116/116 (**100.00%**), def=0, stub=0 |
| Known | `jheaps-0.14` | 88/88 (**100.00%**), def=0, stub=0 | 88/88 (**100.00%**), def=0, stub=0 | 88/88 (**100.00%**), def=0, stub=0 |
| Known | `asm-9.7` | 38/38 (**100.00%**), def=0, stub=0 | 38/38 (**100.00%**), def=0, stub=0 | 38/38 (**100.00%**), def=0, stub=0 |
| Known | `asm-tree-9.7` | 38/38 (**100.00%**), def=0, stub=0 | 38/38 (**100.00%**), def=0, stub=0 | 38/38 (**100.00%**), def=0, stub=0 |
| Known | `asm-analysis-9.7` | 14/14 (**100.00%**), def=0, stub=0 | 14/14 (**100.00%**), def=0, stub=0 | 14/14 (**100.00%**), def=0, stub=0 |
| Known | `asm-commons-9.7` | 27/27 (**100.00%**), def=0, stub=1 | 27/27 (**100.00%**), def=0, stub=0 | 27/27 (**100.00%**), def=0, stub=0 |
| Known | `antlr4-runtime-4.13.1` | 215/215 (**100.00%**), def=0, stub=1 | 215/215 (**100.00%**), def=0, stub=0 | 215/215 (**100.00%**), def=0, stub=0 |
| Known | `RoaringBitmap-1.0.6` | 175/175 (**100.00%**), def=0, stub=0 | 174/174 (**100.00%**), def=0, stub=0 | 174/174 (**100.00%**), def=0, stub=0 |
| Known | `apfloat-1.10.1` | 338/343 (**98.54%**), def=5, stub=3 | 338/340 (**99.41%**), def=2 (1+1), stub=0 | 340/340 (**100.00%**), def=0, stub=0 |
| Known | `jgrapht-core-1.5.2` | 664/689 (**96.37%**), def=25, stub=39 | 678/689 (**98.40%**), def=11 (10+1), stub=0 | 687/689 (**99.71%**), def=2, stub=0 |
| Known | `hipparchus-core-3.1` | 651/676 (**96.30%**), def=25, stub=6 | **673/676 (99.56%)**, def=3, stub=2 | 672/676 (99.41%), def=4, stub=2 |
| Known | `bcprov-jdk18on-1.78.1` | 5326/5357 (**99.42%**), def=31, stub=36 | 4242/4245 (**99.93%**), def=3, stub=0 | 4243/4245 (**99.95%**), def=2, stub=0 |
| Known | `javaparser-core-3.25.10` | 347/666 (**52.10%**), def=319 (312+7), stub=457 | 348/666 (**52.25%**), def=318 (311+7), stub=452 | 664/666 (**99.70%**), def=2, stub=3 |
| Wave-1 | `ejml-ddense-0.43.1` | 125/148 (**84.46%**), def=23, stub=2 | 148/148 (**100.00%**), def=0, stub=2 | 148/148 (**100.00%**), def=0, stub=0 |
| Wave-1 | `jts-core-1.19.0` | 662/662 (**100.00%**), def=0, stub=0 | 662/662 (**100.00%**), def=0, stub=0 | 662/662 (**100.00%**), def=0, stub=0 |
| Wave-1 | `janino-3.1.12` | 503/519 (**96.92%**), def=16, stub=32 | **518/519 (99.81%)**, def=1, stub=0 | 517/519 (99.61%), def=2, stub=0 |
| Wave-1 | `vavr-0.10.4` | 359/384 (**93.49%**), def=25, stub=338 | 365/384 (**95.05%**), def=19 (17+2), stub=3 | 373/384 (**97.14%**), def=11, stub=0 |
| Wave-1 | `sat4j-core-2.3.6` | 277/277 (**100.00%**), def=0, stub=1 | 277/277 (**100.00%**), def=0, stub=0 | 277/277 (**100.00%**), def=0, stub=0 |
| Wave-1 | `classgraph-4.8.174` | 263/266 (**98.87%**), def=3, stub=11 | **265/266 (99.62%)**, def=1, stub=0 | 264/266 (99.25%), def=2, stub=0 |
| Wave-1 | `aircompressor-2.0.2` | 113/125 (**90.40%**), def=12 (11+1), stub=11 | 114/125 (**91.20%**), def=11 (10+1), stub=11 | 125/125 (**100.00%**), def=0, stub=0 |
| Wave-1 | `kotlinx-coroutines-1.8.1` | 791/867 (**91.23%**), def=76 (1+75), syn=1, stub=296 | 585/867 (**67.47%**), def=282, syn=0, stub=81 | 613/867 (**70.70%**), def=254, syn=0, stub=81 |
| Wave-1 | `ecj-3.38.0` | 544/793 (**68.60%**), def=249 (247+2), stub=41 | 556/793 (**70.11%**), def=237 (235+2), stub=3 | 787/793 (**99.24%**), def=6, stub=2 |
| Wave-2 | `jctools-core-4.0.5` | 349/351 (**99.43%**), def=2, stub=0 | 351/351 (**100.00%**), def=0, stub=0 | 351/351 (**100.00%**), def=0, stub=0 |
| Wave-2 | `hppc-0.10.0` | 1040/1040 (**100.00%**), def=0, stub=320 | 1040/1040 (**100.00%**), def=0, stub=0 | 1040/1040 (**100.00%**), def=0, stub=0 |
| Wave-2 | `snakeyaml-engine-2.8` | 217/217 (**100.00%**), def=0, stub=0 | 217/217 (**100.00%**), def=0, stub=0 | 217/217 (**100.00%**), def=0, stub=0 |

### 2.3 Key Diagnostic Findings from the 25-JAR Ablation

1. **95.1% of the pure-Java gap between `Compatibility` and `Precision + RetainUnprovedSource` (547 of 575 units) is NOT caused by text patches**:
   - In `javaparser-core` (-316 units) and `ecj-3.38.0` (-231 units), foundational root types (`Node`, `Expression`, `Problem` in `javaparser`; `ReferenceBinding`, `CharDeduplication` in `ECJ`; plus `BlockCompressor` in `aircompressor`, `WeightCombiner` in `jgrapht`, `Tuple0`/`BitSet$Builder` in `vavr`, `IncompleteGammaHelper$ContinuedFraction` in `apfloat`) were rejected as comment-only fallbacks by `dumper.go:2554` (`lambda implementation source identities are unproved`), `lambda_parameter_metadata.go:171-178`, and `dumper.go:5923`, which gated ABI-exact `lambda$N` synthetic numbering on `c.options.Mode != Precision`. Missing `Node.java` and `ReferenceBinding.java` alone cascaded into >5,800 downstream `cannot find symbol` errors!
2. **Legacy text patches actively regress three JARs**:
   - Without a single text patch, `Precision + RetainUnprovedSource` **beats** `Compatibility` on `hipparchus-core` (`673` vs `672`, broken by `math3_remaining.go`), `janino` (`518` vs `517`, broken by `hardjar_shape.go` local widening), and `classgraph` (`265` vs `264`, broken by `fixTryCatchExceptionPlacement`).
3. **True algorithmic gaps exposed when text patches are disabled**:
   - **Phase 2 (Out-of-SSA / Local Lifetime & Definite Assignment)**: `addMissingGeneratedLocalDecls` / `initBlankDollarTypeLocal` / `fixLambdaLoopCapture` mask undeclared or split-lifetime `varN` locals (`bcprov` `PKIXCertPathReviewer`, `janino` `UnitCompiler`, `kotlinx-coroutines` 121 undeclared local errors).
   - **Phase 3A (Bellamy / JLS §18 Bidirectional Type & Generic/Wildcard Inference)**: `wrapObjectTypeVarArgs`, `wrapTernaryAssignElseCast`, `wrapTernaryThisVsNewReturn` mask `Object -> T` / `CAP#1` / ternary LUB mismatches in `jgrapht`, `vavr`, `hipparchus`.
   - **Phase 3B (Controlled Node Splitting & Exception-Aware Irreducible CFG)**: `kotlinx-coroutines` 81 `invokeSuspend` stubs and `ecj` 6 `break outside switch or loop` errors.
   - **Single syntax error in pure `Precision`**: `kotlinx-coroutines` `LimitedDispatcher.java:37` (`(var1 instanceof Delay) ? (var3) : (null);` discarded ternary expression after `super(...)` when `RetainUnprovedSource=false`).

---

## 3. 11 Production Android APKs (91,386 Classes, 19 DEX 035–039)

Stage A (`dex2jar` + `VerifyJar -Xverify:all`) is deterministic and mode-independent: **91,386 classes, `0` DEX class stubs, `0` DEX method stubs, `0` JVM `VerifyError`s**.

| Set | APK | Classes | `Precision` (StubM / Fallbk / PhClean% / Syn) | `Precision + RetainUnproved` (StubM / Fallbk / PhClean% / Syn) | `Compatibility` (StubM / Fallbk / PhClean% / Syn) |
|---|---|---:|---|---|---|
| Known | `Camera-94.apk` | 2,622 | 336 / 26 / **70.7%** / 0 | 42 / 0 / **79.9%** / 0 | 36 / 0 / **80.9%** / 0 |
| Known | `Magisk-v31.1.apk` | 4,803 | 576 / 121 / **58.8%** / 0 | 92 / 0 / **95.9%** / 0 | 91 / 0 / **95.9%** / 0 |
| Known | `PdfViewer-33.apk` | 3,092 | 399 / 22 / **81.7%** / 0 | 53 / 0 / **89.7%** / 0 | 52 / 0 / **90.3%** / 0 |
| Known | `Seal-1.13.1-arm64-v8a-release.apk` | 6,124 | 1,706 / 32 / **65.0%** / 0 | 113 / 0 / **82.7%** / 0 | 102 / 0 / **83.2%** / 0 |
| Known | `mihon-v0.21.3-foss.apk` | 18,505 | 2,813 / 489 / **76.0%** / 0 | 306 / 0 / **87.3%** / 0 | 280 / 0 / **88.9%** / 0 |
| Known | `aegis-v3.4.3.apk` | 4,405 | 0 / 0 / **0.0%**† / 0 | 50 / 0 / **80.7%** / 0 | 32 / 0 / **82.3%** / 0 |
| Known | `breezy-weather-v6.2.2.apk` | 8,602 | 1,520 / 178 / **59.7%** / 0 | 166 / 0 / **72.9%** / 0 | 125 / 0 / **73.5%** / 0 |
| Known | `gallery-foss-1.14.3.apk` | 7,237 | 1,168 / 51 / **69.7%** / 0 | 113 / 0 / **75.3%** / 0 | 97 / 0 / **75.9%** / 0 |
| Blind | `KeePassDX-4.5.9-libre.apk` | 18,278 | 4,284 / 366 / **76.9%** / 0 | 171 / 0 / **88.4%** / 0 | 122 / 0 / **89.0%** / 0 |
| Blind | `NewPipe_v0.29.3.apk` | 11,501 | 1,654 / 68 / **75.4%** / 0 | 141 / 0 / **86.4%** / 0 | 124 / 0 / **87.0%** / 0 |
| Blind | `florisboard-0.5.2-stable.apk` | 6,217 | 844 / 90 / **73.1%** / 0 | 112 / 0 / **84.3%** / 0 | 89 / 0 / **84.6%** / 0 |
| **ALL** | **TOTAL (11 APKs)** | **91,386** | **15,300 / 1,443 / 72.1% (62,695/86,981) / 0** | **1,359 / 0 / 84.6% (77,311/91,386) / 0** | **1,150 / 0 / 85.4% (78,052/91,386) / 0** |

> † In pure `Precision` (`RetainUnprovedSource=false`), `aegis-v3.4.3.apk` fails closed at archive open (`AllowCaseFoldCollisions=false`) because R8 obfuscation creates case-colliding class names (`a/A.class` vs `a/a.class`) on case-insensitive Windows filesystems. Across all emitted APK units in all 3 modes, **`javac` syntax errors = `0`** and **`VerifyError` = `0`**. Removing all 17,800 lines of text patches (`Precision + RetainUnprovedSource` vs `Compatibility`) changes 91,386-class APK clean rate by only **0.8%** (`84.6%` vs `85.4%`)!

---

## 4. 11-Library Differential Runtime Oracle (`java -Xverify:all`)

Original library JARs are removed from the runtime classpath in `rebuilt-only` mode; fallback mode (`rebuilt + orig`) is tested only when `rebuilt-only` fails due to uncompiled classes.

| Library | Set | `Precision` (Mode / Loaded Rebuilt:Orig / Result) | `Precision + RetainUnproved` (Mode / Loaded Rebuilt:Orig / Result) | `Compatibility` (Mode / Loaded Rebuilt:Orig / Result) |
|---|---|---|---|---|
| `xz-1.9` | Known | `rebuilt-only` (88:0) ✅ | `rebuilt-only` (88:0) ✅ | `rebuilt-only` (88:0) ✅ |
| `jheaps-0.14` | Known | `rebuilt-only` (41:0) ✅ | `rebuilt-only` (41:0) ✅ | `rebuilt-only` (41:0) ✅ |
| `RoaringBitmap-1.0.6` | Known | `rebuilt-only` (27:0) ✅ | `rebuilt-only` (27:0) ✅ | `rebuilt-only` (27:0) ✅ |
| `asm-9.7 (+tree,analysis)` | Known | `rebuilt-only` (66:0) ✅ | `rebuilt-only` (66:0) ✅ | `rebuilt-only` (66:0) ✅ |
| `apfloat-1.10.1` | Known | `fallback` (85:2) ✅ | `rebuilt-only` (87:0) ✅ | `rebuilt-only` (87:0) ✅ |
| `jgrapht-core-1.5.2` | Known | `fallback` (47:60) ✅ | `fallback` (83:24) ✅ | `fallback` (83:24) ✅ |
| `jts-core-1.19.0` | Wave-1 | `rebuilt-only` (169:0) ✅ | `rebuilt-only` (169:0) ✅ | `rebuilt-only` (169:0) ✅ |
| `sat4j-core-2.3.6` | Wave-1 | `rebuilt-only` (89:0) ❌ (`stubM=1` hit, exit=1) | `rebuilt-only` (93:0) ✅ | `rebuilt-only` (93:0) ✅ |
| `ejml-ddense-0.43.1` | Wave-1 | `fallback` (22:4) ✅ | `rebuilt-only` (26:0) ✅ | `rebuilt-only` (26:0) ✅ |
| `vavr-0.10.4` | Wave-1 | `fallback` (80:42) ✅ | `fallback` (92:30) ✅ | `fallback` (96:26) ✅ |
| `aircompressor-2.0.2` | Wave-1 | `fallback` (49:7) ✅ | `fallback` (49:7) ✅ | `rebuilt-only` (56:0) ✅ |
| **Summary** | **11 Libs** | **5/11 `rebuilt-only` \| 10/11 identical** | **8/11 `rebuilt-only` \| 11/11 identical** | **9/11 `rebuilt-only` \| 11/11 identical** |

---

## 5. 106 `sourceRewrite` & `hardjar_shape.go` Sub-Rule Real Heatmap (105,477 Classes)

Scanned across **14,091 JAR classes (25 JARs) + 91,386 APK classes (11 APKs) = 105,477 classes** with `EnableRecoveryEvidence=true` (`0` truncated classes):

- **`sourceRewrite` Registrations**: `106` call sites (`100` unique `phase:rule` pairs) → **`78 / 100` unique rules (`83 / 106` call sites) have `0` hits!**
- **`hardjar_shape.go` Sub-Rules**: `107` registered steps (`106` unique names; `wrapObjectTypeVarArgs` was registered twice at positions #21 and #29) → **`84 / 107` steps have `0` hits!**

### 5.1 All 22 Active `sourceRewrite` Rules (Out of 100 Unique)

| Order | Phase | Rule | JAR Hits | APK Hits | Total Hits | Target Architectural Replacement |
|---:|---|---|---:|---:|---:|---|
| 78 | `class_source` | `fixHardjarShapes` | 417 | 2,416 | **2,833** | Phase 1B dismantle → Phase 2 + Phase 3A |
| 3 | `method_source` | `addMissingGeneratedLocalDecls` | 33 | 505 | **538** | Phase 2 (Boissinot Out-of-SSA local emission) |
| 4 | `class_source` | `fixLambdaLoopCapture` | 415 | 0 | **415** | Phase 2 (SSA live-range splitting for loop captures) |
| 87 | `class_source` | `fixThrowObjectAsThrowable` | 0 | 315 | **315** | Phase 3A (ATHROW `Throwable` upper-bound constraint) |
| 76 | `class_source` | `fixKotlinEnumEntries` | 6 | 306 | **312** | Core IR enum `<clinit>` / Kotlin `EnumEntries` modeling |
| 75 | `class_source` | `fixEnumClinitIllegalNew` | 2 | 287 | **289** | Core IR enum constant initialization |
| 1 | `method_source` | `hoistSameTypeEscapedLocals` | 46 | 14 | **60** | Phase 2 (SSA dominance-frontier declaration placement) |
| 14 | `class_source` | `fixAlreadyCaughtDuplicateCatch` | 4 | 56 | **60** | Phase 2/3B (ExceptionPlan handler deduplication) |
| 69 | `class_source` | `fixMath3RemainingReconstructs` | 20 | 29 | **49** | Wave 1A delete (`math3_remaining.go` — regresses `hipparchus`!) |
| 5 | `class_source` | `removeUnreachableSwitchBreak` | 3 | 26 | **29** | Phase 3B (Switch terminator reachability) |
| 56 | `class_source` | `fixOrig14RemainderReconstructs` | 0 | 25 | **25** | Wave 1A delete (`orig14_remaining.go`) |
| 83 | `class_source` | `fixObjectUsedAsInt` | 0 | 25 | **25** | Phase 2 + Phase 3A (SSA slot split + primitive constraint) |
| 7 | `class_source` | `fixThrowTypeVarCast` | 0 | 8 | **8** | Phase 3A (Method `throws T` generic bound cast) |
| 80 | `class_source` | `fixBooleanZeroLiteral` | 0 | 6 | **6** | Phase 3A (Bellamy `boolean/int` constraint solver) |
| 9 | `class_source` | `fixTryCatchExceptionPlacement` | 1 | 0 | **1** | Delete (actively broke `ClassGraph` `FileUtils.java`!) |
| 11 | `class_source` | `wrapReflectionCallInSwitchCase` | 0 | 1 | **1** | Delete (unproved checked-exception wrap) |
| 21 | `class_source` | `fixClassMapEntryPutCasts` | 1 | 0 | **1** | Wave 1A delete (Spring-specific patch) |
| 32 | `class_source` | `fixDupThrowableCatchFinally` | 0 | 1 | **1** | Phase 2 (`ExceptionPlan` handler coverage) |
| 65 | `class_source` | `fixCommonsIoRemainingReconstructs` | 0 | 1 | **1** | Wave 1A delete (`commons_io_remaining.go`) |
| 68 | `class_source` | `fixRxjavaRemainingReconstructs` | 0 | 1 | **1** | Wave 1A delete (`rxjava_remaining.go`) |
| 73 | `class_source` | `fixCtorNPECheckBeforeThis` | 0 | 1 | **1** | Constructor prefix IR proof |
| 74 | `class_source` | `fixCtorDelegationArgumentSpills` | 0 | 1 | **1** | Phase 2 (SSA single-use expression folding before `this`/`super`) |

### 5.2 All 78 Zero-Hit `sourceRewrite` Rules (Immediate Wave 1A Deletion Candidates)

`hoistCastGuardedEscapedLocals`, `fixTryBreakReturn`, `fixLoopCatchThrow`, `wrapUncaughtThrowingCall`, `wrapFieldInitializerReflection`, `wrapUncaughtGetConstructor`, `fixShadowFieldSuperAssign`, `fixImmutableBuilderWitness`, `fixSelectMethodsAmbiguous`, `fixAsMapFunctionRawCast`, `fixThrowClassCastDropsThrowable`, `fixReplaceAllListStreamCast`, `fixVisitAnnotationConsumerCast`, `fixGetUninterruptiblyGetInTry`, `fixDrainUninterruptiblyPollInTry`, `fixTransposeCellFunctionCast`, `fixPreferringStringsAsListCast`, `fixSyncLazyNavigableReturn`, `fixCatchingFutureFinally`, `fixAbstractServiceFinally`, `fixSyncHelperCasReturn`, `fixRescheduleUnlockFinally`, `fixAppEngineCNFECatch`, `fixRateLimiterTryAcquireReturn`, `fixConvertClassValuesObjectArray`, `fixToAnnotationArrayFinisher`, `fixDataBufferLambdaCast`, `fixLinkedWithNextRawCast`, `fixJacksonFeatureUpcast`, `fixAnnotatedAndMetadataLambda`, `fixJacksonRemainingReconstructs`, `fixCloseResourceThrows`, `fixTransmitterEmptySync`, `fixExchangeFinderEmptySync`, `fixRealConnectionConnect`, `fixConnectionPoolCleanup`, `fixHttp2NewStream`, `fixHttp2StreamEmptySync`, `fixEmptySyncMissingReturn`, `fixSkipAsciiWhitespaceContinue`, `fixDiskLruIteratorHasNext`, `fixPublicSuffixDatabase`, `fixCollections4RemainingReconstructs`, `fixNettyRemainingReconstructs`, `fixLog4jRemainingReconstructs`, `fixProtobufRemainingReconstructs`, `fixJedisRemainingReconstructs`, `fixLogbackRemainingReconstructs`, `fixHikaricpRemainingReconstructs`, `fixPool2RemainingReconstructs`, `fixPicocliRemainingReconstructs`, `fixHttpclientRemainingReconstructs`, `fixJavassistRemainingReconstructs`, `fixCompressRemainingReconstructs`, `fixCaffeineRemainingReconstructs`, `fixAssertjRemainingReconstructs`, `fixZxingRemainingReconstructs`, `fixEnumNoArgCtorThisAfterLocals`, `fixBareNestedImports`, `fixBoolUsedAsArithOperand`, `fixIntCmpBoolMaterializedLiteral`, `fixBoundedStreamWiden`, `fixIntUsedAsInstanceof`, `fixXstreamRemainingReconstructs`, `fixFreemarkerRemainingReconstructs`, `fixClassDollarForwardRef`, `fixThrowInitCauseCast`, `fixMutinyPublisherCast`, `fixSpringMethodRefCasts`, `fixFluxCreateDataBufferWitness`, `fixUrlResourceURISyntax`, `fixPercNSMECatch`, `fixFutureAdapterReturn`, `fixLeakedExceptionSentinel`, `fixIdentSelfCast`, `wrapThrowTargetException`, `fixIdentAsTypeDecl`, `fixObjectInitCastType`.

### 5.3 All 22 Active Unique `hardjar_shape.go` Sub-Rules (Out of 106 Unique / 107 Rows)

| Order | Sub-Rule | JAR Hits | APK Hits | Total Hits | Target Architectural Replacement |
|---:|---|---:|---:|---:|---|
| 89 | `initBlankDollarTypeLocal` | 120 | 2,002 | **2,122** | Phase 2 (Boissinot Out-of-SSA definite assignment / Phi) |
| 21, 29 | `wrapObjectTypeVarArgs` *(dup x2)* | 130 | 55 | **185** | Phase 3A (Bellamy / JLS §18 generic argument constraint) |
| 91 | `dropUnusedSyntheticThisLocal` | 1 | 160 | **161** | Phase 2 (SSA dead-def elimination) |
| 27 | `wrapTernaryAssignElseCast` | 148 | 0 | **148** | Phase 3A (Poly-expression ternary target typing) |
| 3 | `fixCatchObjectAsThrowable` | 0 | 80 | **80** | Phase 2/3A (Exception handler `Throwable` upper bound) |
| 8 | `fixDeadObjectFieldAssign` | 0 | 58 | **58** | Phase 2/3A (Field store target type vs slot reuse) |
| 30 | `unwrapCollectionNewCtor` | 11 | 45 | **56** | Phase 3A (Constructor generic diamond / raw overload selection) |
| 12 | `fixEnumAssignedStaticField` | 0 | 25 | **25** | Phase 2/3A (Static field type propagation) |
| 61 | `wrapTernaryThisVsNewReturn` | 14 | 0 | **14** | Phase 3A (Ternary return LUB / target typing) |
| 76 | `wrapCallableSubmitIdent` | 0 | 8 | **8** | Phase 3A (`Callable`/`Runnable` overload disambiguation) |
| 42 | `retypeListUsedAsString` | 0 | 7 | **7** | Phase 2 (SSA live-range split eliminating `List`/`String` slot mix) |
| 55 | `rewriteClassLocalCmpZero` | 0 | 7 | **7** | Phase 2 (SSA live-range split eliminating `Class`/`int` slot mix) |
| 75 | `wrapClassForNameAsRawClass` | 2 | 1 | **3** | Phase 3A (`Class<?>` wildcard capture bound) |
| 94 | `fillEmptySynchronizedBlock` | 0 | 3 | **3** | Phase 2 (`monitorenter`/`monitorexit` region structuring) |
| 56 | `wrapTypeVarReturnRawCast` | 0 | 2 | **2** | Phase 3A (Generic return bound cast) |
| 74 | `wrapGetClassAsRawClassArg` | 0 | 2 | **2** | Phase 3A (`Object.getClass()` `Class<? extends T>` capture) |
| 2 | `fixSelfInitDupDecl` | 0 | 1 | **1** | Phase 2 (SSA eliminates duplicate local declarations) |
| 20 | `wrapStmtObjectMethodAssign` | 0 | 1 | **1** | Phase 3A (Generic return target cast) |
| 36 | `retypeSelfWrapToMethodReturn` | 1 | 0 | **1** | Delete (regresses `Janino`!) |
| 37 | `wrapAccessDollarLambdaArg` | 1 | 0 | **1** | Phase 3A (Synthetic accessor lambda parameter typing) |
| 41 | `fixLambdaParamFromCallee` | 1 | 0 | **1** | Phase 3A (SAM lambda formal inference) |
| 48 | `fixBlankFinalTryCatchAssign` | 0 | 1 | **1** | Phase 2 (`final` field definite-assignment in try/catch) |

All remaining **84** `hardjar_shape.go` sub-rules (including all 11 `mockito.*` sub-rules) recorded **0 hits** across all 105,477 classes.
