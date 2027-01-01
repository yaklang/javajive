/* =============================================================================
   charts.js — Nature-Publication-Grade Vector SVG Figures & Booktabs Tables
   Single source of truth for all verified JavaJive v1.4.4 & historical data.
   Zero external dependencies; theme-aware (CSS variables) & bilingual (EN/ZH).
   ============================================================================= */
(function () {
  "use strict";

  // ---------------------------------------------------------------------------
  // 1. Verified Benchmark Datasets (verbatim from BENCHMARK.md & v1.4.4 ledger)
  // ---------------------------------------------------------------------------
  const JARS_V1 = [
    // Known-13 (7,303 / 7,326 = 99.69% in v1.2–v1.4 GA zero-patch; 98.72% in pure precision)
    { name: "xz-1.9", java: "Java 8", wave: "known", clean: 116, total: 116, p0: 100.0, prec: 100.0, v100: 100.0, errLines: 0, stubs: 0, verOk: 116, verErr: 0 },
    { name: "jheaps-0.14", java: "Java 8", wave: "known", clean: 88, total: 88, p0: 100.0, prec: 100.0, v100: 100.0, errLines: 0, stubs: 0, verOk: 88, verErr: 0 },
    { name: "asm-9.7", java: "Java 8", wave: "known", clean: 38, total: 38, p0: 100.0, prec: 100.0, v100: 100.0, errLines: 0, stubs: 0, verOk: 38, verErr: 0 },
    { name: "asm-tree-9.7", java: "Java 8", wave: "known", clean: 38, total: 38, p0: 100.0, prec: 100.0, v100: 100.0, errLines: 0, stubs: 0, verOk: 38, verErr: 0 },
    { name: "asm-analysis-9.7", java: "Java 8", wave: "known", clean: 14, total: 14, p0: 100.0, prec: 100.0, v100: 100.0, errLines: 0, stubs: 0, verOk: 14, verErr: 0 },
    { name: "asm-commons-9.7", java: "Java 8", wave: "known", clean: 27, total: 27, p0: 100.0, prec: 100.0, v100: 100.0, errLines: 0, stubs: 0, verOk: 27, verErr: 0 },
    { name: "antlr4-runtime-4.13.1", java: "Java 8", wave: "known", clean: 215, total: 215, p0: 100.0, prec: 100.0, v100: 100.0, errLines: 0, stubs: 0, verOk: 215, verErr: 0 },
    { name: "RoaringBitmap-1.0.6", java: "Java 8", wave: "known", clean: 174, total: 174, p0: 100.0, prec: 100.0, v100: 100.0, errLines: 0, stubs: 0, verOk: 174, verErr: 0 },
    { name: "bcprov-jdk18on-1.78.1", java: "Java 8", wave: "known", clean: 4244, total: 4245, p0: 99.93, prec: 99.48, v100: 99.98, errLines: 1, stubs: 0, verOk: 4243, verErr: 0 },
    { name: "apfloat-1.10.1", java: "Java 8", wave: "known", clean: 339, total: 340, p0: 99.41, prec: 98.54, v100: 99.71, errLines: 1, stubs: 0, verOk: 336, verErr: 0 },
    { name: "javaparser-core-3.25.10", java: "Java 8", wave: "known", clean: 662, total: 666, p0: 52.25, prec: 95.35, v100: 99.40, errLines: 6, stubs: 5, verOk: 655, verErr: 0 },
    { name: "hipparchus-core-3.1", java: "Java 8", wave: "known", clean: 670, total: 676, p0: 99.56, prec: 97.34, v100: 99.11, errLines: 6, stubs: 1, verOk: 641, verErr: 0 },
    { name: "jgrapht-core-1.5.2", java: "Java 11", wave: "known", clean: 678, total: 689, p0: 98.40, prec: 96.23, v100: 98.40, errLines: 15, stubs: 1, verOk: 525, verErr: 0 },
    // Wave-1 Holdout (8 pure Java = 3,155 / 3,174 = 99.40% + 1 pure Kotlin; 98.02% pure precision)
    { name: "ejml-ddense-0.43.1", java: "Java 11", wave: "w1", clean: 148, total: 148, p0: 100.0, prec: 97.97, v100: 100.0, errLines: 0, stubs: 0, verOk: 148, verErr: 0 },
    { name: "jts-core-1.19.0", java: "Java 8", wave: "w1", clean: 662, total: 662, p0: 100.0, prec: 100.0, v100: 100.0, errLines: 0, stubs: 0, verOk: 662, verErr: 0 },
    { name: "sat4j-core-2.3.6", java: "Java 7", wave: "w1", clean: 277, total: 277, p0: 100.0, prec: 100.0, v100: 100.0, errLines: 0, stubs: 0, verOk: 277, verErr: 0 },
    { name: "aircompressor-2.0.2", java: "Java 8", wave: "w1", clean: 125, total: 125, p0: 91.20, prec: 99.20, v100: 100.0, errLines: 0, stubs: 0, verOk: 125, verErr: 0 },
    { name: "classgraph-4.8.174", java: "Java 7", wave: "w1", clean: 266, total: 266, p0: 99.62, prec: 99.62, v100: 100.0, errLines: 0, stubs: 0, verOk: 266, verErr: 0 },
    { name: "janino-3.1.12", java: "Java 7", wave: "w1", clean: 518, total: 519, p0: 99.81, prec: 97.11, v100: 99.81, errLines: 1, stubs: 2, verOk: 108, verErr: 0 },
    { name: "ecj-3.38.0", java: "Java 17", wave: "w1", clean: 788, total: 793, p0: 70.11, prec: 97.48, v100: 99.37, errLines: 6, stubs: 17, verOk: 607, verErr: 0 },
    { name: "vavr-0.10.4", java: "Java 8", wave: "w1", clean: 371, total: 384, p0: 95.05, prec: 94.01, v100: 96.61, errLines: 21, stubs: 0, verOk: 117, verErr: 0 },
    { name: "kotlinx-coroutines-1.8.1", java: "Kotlin", wave: "kotlin", clean: 608, total: 867, p0: 67.47, prec: 43.25, v100: 70.13, errLines: 530, stubs: 123, verOk: 326, verErr: 0 },
    // Wave-2 (3 JARs, 1,607 / 1,608 = 99.94% retained; 98.63% in pure precision)
    { name: "jctools-core-4.0.5", java: "Java 6", wave: "w2", clean: 351, total: 351, p0: 100.0, prec: 100.0, v100: 100.0, errLines: 0, stubs: 0, verOk: 351, verErr: 0 },
    { name: "snakeyaml-engine-2.8", java: "Java 8", wave: "w2", clean: 217, total: 217, p0: 100.0, prec: 100.0, v100: 100.0, errLines: 0, stubs: 0, verOk: 217, verErr: 0 },
    { name: "hppc-0.10.0", java: "Java 11", wave: "w2", clean: 1039, total: 1040, p0: 100.0, prec: 97.88, v100: 99.90, errLines: 1, stubs: 0, verOk: 1032, verErr: 0 },
    // Wave-3 Untouched Blind Holdout (4 JARs, 780 / 780 = 100.0% incl. Java 11-21 MR units in BOTH modes)
    { name: "fastdoubleparser-2.0.1", java: "Java 8/MR", wave: "w3", clean: 96, total: 96, p0: 100.0, prec: 100.0, v100: 100.0, errLines: 0, stubs: 0, verOk: 86, verErr: 0 },
    { name: "commonmark-0.24.0", java: "Java 11", wave: "w3", clean: 185, total: 185, p0: 100.0, prec: 100.0, v100: 100.0, errLines: 0, stubs: 0, verOk: 176, verErr: 0 },
    { name: "re2j-1.8", java: "Java 6", wave: "w3", clean: 47, total: 47, p0: 100.0, prec: 100.0, v100: 100.0, errLines: 0, stubs: 0, verOk: 47, verErr: 0 },
    { name: "bcel-6.10.0", java: "Java 8", wave: "w3", clean: 452, total: 452, p0: 100.0, prec: 100.0, v100: 100.0, errLines: 0, stubs: 3, verOk: 444, verErr: 0 }
  ];

  // Three-way comparison (8 JARs, outer-class unmasked metric)
  const HEAD_TO_HEAD = [
    { name: "commons-codec", classes: 106, outer: 72, jjDef: 0, jjPct: 100.0, vfDef: 2, vfOuter: 72, vfPct: 97.2, cfrDef: 10, cfrOuter: 72, cfrPct: 86.1 },
    { name: "gson", classes: 195, outer: 73, jjDef: 0, jjPct: 100.0, vfDef: 16, vfOuter: 74, vfPct: 78.4, cfrDef: 24, cfrOuter: 73, cfrPct: 67.1 },
    { name: "commons-lang3", classes: 345, outer: 198, jjDef: 0, jjPct: 100.0, vfDef: 6, vfOuter: 198, vfPct: 97.0, cfrDef: 46, cfrOuter: 198, cfrPct: 76.8 },
    { name: "jsoup", classes: 238, outer: 51, jjDef: 0, jjPct: 100.0, vfDef: 2, vfOuter: 51, vfPct: 96.1, cfrDef: 5, cfrOuter: 51, cfrPct: 90.2 },
    { name: "snakeyaml", classes: 231, outer: 122, jjDef: 0, jjPct: 100.0, vfDef: 2, vfOuter: 121, vfPct: 98.3, cfrDef: 10, cfrOuter: 123, cfrPct: 91.9 },
    { name: "spring-core", classes: 978, outer: 649, jjDef: 0, jjPct: 100.0, vfDef: 74, vfOuter: 649, vfPct: 88.6, cfrDef: 117, cfrOuter: 649, cfrPct: 82.0 },
    { name: "fastjson2", classes: 681, outer: 529, jjDef: 0, jjPct: 100.0, vfDef: 40, vfOuter: 529, vfPct: 92.4, cfrDef: 90, cfrOuter: 530, cfrPct: 83.0 },
    { name: "guava", classes: 1892, outer: 558, jjDef: 0, jjPct: 100.0, vfDef: 66, vfOuter: 558, vfPct: 88.2, cfrDef: 154, cfrOuter: 558, cfrPct: 72.4 },
    { name: "TOTAL", classes: 4666, outer: 2252, jjDef: 0, jjPct: 100.0, vfDef: 208, vfOuter: 2252, vfPct: 90.8, cfrDef: 456, cfrOuter: 2254, cfrPct: 79.8, isTotal: true }
  ];

  // 15-library differential runtime oracle
  const RUNTIME_ORACLE = [
    { name: "snakeyaml-engine-2.8", wave: "w2", lines: 13, bytes: 1370, rebuilt: 178, orig: 0, work: "YAML 1.2 load/dump, anchors/aliases, error boundaries" },
    { name: "jts-core-1.19.0", wave: "w1", lines: 19, bytes: 920, rebuilt: 169, orig: 0, work: "Double-double, polygon overlay, buffer, Delaunay/Voronoi, STRtree" },
    { name: "commonmark-0.24.0", wave: "w3", lines: 65, bytes: 1298, rebuilt: 149, orig: 0, work: "CommonMark AST parser + HTML renderer, inline escapes" },
    { name: "vavr-0.10.4", wave: "w1", lines: 54, bytes: 2210, rebuilt: 95, orig: 27, work: "Persistent collections, Try/Option/Either, curried & memoized fns" },
    { name: "sat4j-core-2.3.6", wave: "w1", lines: 46, bytes: 1809, rebuilt: 93, orig: 0, work: "Random 3-SAT, pigeonhole UNSAT, assumptions" },
    { name: "xz-1.9", wave: "known", lines: 57, bytes: 6697, rebuilt: 88, orig: 0, work: "XZ/LZMA2 filter chains, corrupt streams, memory limits" },
    { name: "apfloat-1.10.1", wave: "known", lines: 26, bytes: 2542, rebuilt: 87, orig: 0, work: "Arbitrary-precision int/rational/complex, domain errors" },
    { name: "jgrapht-core-1.5.2", wave: "known", lines: 31, bytes: 1501, rebuilt: 77, orig: 30, work: "Dijkstra/Bellman-Ford, max-flow, SCC, PageRank, MST" },
    { name: "asm-9.7 (+tree, analysis)", wave: "known", lines: 25, bytes: 1482, rebuilt: 66, orig: 0, work: "Class generation, tree round-trip, frame computation, verify failure" },
    { name: "aircompressor-2.0.2", wave: "w1", lines: 376, bytes: 27884, rebuilt: 56, orig: 0, work: "LZ4/Snappy/LZO/Zstd round-trips, corrupt/truncated streams" },
    { name: "jheaps-0.14", wave: "known", lines: 41, bytes: 2592, rebuilt: 41, orig: 0, work: "Seeded heap families: insert, decrease-key, extract order" },
    { name: "hppc-0.10.0", wave: "w2", lines: 9, bytes: 493, rebuilt: 36, orig: 0, work: "IntArrayList, IntObjectHashMap, LongHashSet, ScatterMap (rebuilt-only)" },
    { name: "re2j-1.8", wave: "w3", lines: 18, bytes: 666, rebuilt: 36, orig: 0, work: "Regex compilation, Perl escapes, capture groups, replaceAll", bugCaught: true },
    { name: "RoaringBitmap-1.0.6", wave: "known", lines: 82, bytes: 6518, rebuilt: 27, orig: 0, work: "Bitmap and/or/xor/andNot/flip/rank/select, serialization", bugCaught: true },
    { name: "ejml-ddense-0.43.1", wave: "w1", lines: 75, bytes: 2607, rebuilt: 26, orig: 0, work: "Dense multiply, LU/QR/Cholesky, SVD, solve, index bounds" }
  ];

  // 11 Production Android APKs (91,386 classes)
  const APKS = [
    { name: "Magisk-v31.1.apk", dex: "2 (037)", classes: 4803, stubs: 102, pct: 96.7, unseen: false },
    { name: "PdfViewer-33.apk", dex: "1 (038)", classes: 3092, stubs: 49, pct: 89.9, unseen: false },
    { name: "KeePassDX-4.5.9-libre.apk", dex: "3 (035)", classes: 18278, stubs: 362, pct: 88.1, unseen: true },
    { name: "mihon-v0.21.3-foss.apk", dex: "3 (038)", classes: 18505, stubs: 334, pct: 87.2, unseen: false },
    { name: "NewPipe_v0.29.3.apk", dex: "3 (035)", classes: 11501, stubs: 186, pct: 87.0, unseen: true },
    { name: "florisboard-0.5.2-stable.apk", dex: "1 (038)", classes: 6217, stubs: 121, pct: 84.5, unseen: true },
    { name: "Seal-1.13.1-arm64.apk", dex: "1 (035)", classes: 6124, stubs: 136, pct: 81.9, unseen: false },
    { name: "aegis-v3.4.3.apk", dex: "2 (035)", classes: 4405, stubs: 72, pct: 81.1, unseen: false },
    { name: "Camera-94.apk", dex: "1 (039)", classes: 2622, stubs: 64, pct: 80.5, unseen: false },
    { name: "gallery-foss-1.14.3.apk", dex: "1 (038)", classes: 7237, stubs: 119, pct: 75.7, unseen: false },
    { name: "breezy-weather-v6.2.2.apk", dex: "1 (035)", classes: 8602, stubs: 155, pct: 73.2, unseen: false }
  ];

  // Single-thread throughput (darwin/arm64, 8 JARs)
  const THROUGHPUT = [
    { name: "gson", classes: 195, sec: 0.57, cps: 339 },
    { name: "guava", classes: 1892, sec: 5.66, cps: 334 },
    { name: "jsoup", classes: 238, sec: 0.88, cps: 270 },
    { name: "spring-core", classes: 978, sec: 4.00, cps: 244 },
    { name: "snakeyaml", classes: 231, sec: 0.97, cps: 237 },
    { name: "commons-lang3", classes: 345, sec: 1.99, cps: 173 },
    { name: "commons-codec", classes: 106, sec: 0.78, cps: 136 },
    { name: "fastjson2", classes: 681, sec: 25.64, cps: 27, outlier: true }
  ];

  // Representative v1.3–v1.4.4 Unseen Differential Runtime Oracles (+145 unseen -> 160/160 Combined IDENTICAL=true)
  const V13_ORACLES = [
    { name: "8 New v1.4.4 APKs (SafeHabits / prempoddar-oaf / AutoTools / DCScanner +4)", wave: "apk", scope: "8 new R23–R30 GitHub multi-DEX APKs DEX→JAR→Java E2E (incl. 19-cls RFC 7932 Brotli, POI, codecs)", out: "26 APK E2E exact", mode: "rebuilt-only" },
    { name: "kanzi / jbbp / dampcake-bencode / nayuki-flac / twitter-hpack (+18)", wave: "r30", scope: "23 new R23–R30 GitHub libs: ANS/BWT/ROLZ/FLAC/HPACK codecs, bit-stream DSL, Bencode, DFA, JavaEWAH", out: "23 full libs exact", mode: "rebuilt-only" },
    { name: "10 v1.4.3 APKs (nissanconnect / Quickoffice / Shosetsu / YTDLnis +6)", wave: "apk", scope: "10 R13–R22 GitHub production APKs DEX→JAR→Java E2E (incl. RFC 1320 Md4, TOTP)", out: "10 APK E2E exact", mode: "rebuilt-only" },
    { name: "bifurcan / concurrent-trees / nanohttpd / dyn4j / streamex (+42)", wave: "r22", scope: "47 R13–R22 GitHub libs: persistent graphs, radix trees, HTTP server, 2D physics, XZ/LZMA/Brotli, CBOR, J21 patterns", out: "47 full libs exact", mode: "rebuilt-only" },
    { name: "SD Maid SE & AdAway APKs (DEX→Java E2E)", wave: "apk", scope: "2 v1.4.1 GitHub production APKs (16,935 cls) DEX→JAR→Java E2E", out: "2 APK E2E exact", mode: "rebuilt-only" },
    { name: "dev-mccue-json / luaj-core / yamlbeans / json-java", wave: "r11", scope: "Java 21 Records & SwitchBootstraps, Lua 5.2 VM, YAML 1.1, JSON", out: "4 full libs exact", mode: "rebuilt-only" },
    { name: "automaton / ed25519 / qr-code-gen / parsii / exp4j / jchardet (+4)", wave: "r12", scope: "10 v1.4.1 R12 GitHub libs: NFA→DFA, Curve25519, GF(256) ECC, SemVer, Mustache", out: "10 full libs exact", mode: "rebuilt-only" },
    { name: "univocity-parsers-2.9.1", wave: "r10", scope: "All 273 cls: CSV/TSV/FixedWidth + @Parsed beans (caught P0 \"null\" bug)", out: "273/273 · 183 B", mode: "rebuilt-only" },
    { name: "HdrHistogram-2.2.2 & eddsa-0.3.0 & failsafe-3.3.2", wave: "r10", scope: "Histograms, Ed25519 RFC 8032, RetryPolicy/CircuitBreaker, JavaPoet, TagSoup", out: "5 full libs exact", mode: "rebuilt-only" },
    { name: "PipePipe / Podverse / Fossify / Tasks / Markor / OpenCamera", wave: "apk", scope: "6 v1.4.0 production R8/Kotlin Android APKs DEX→JAR→Java E2E", out: "6 APK E2E exact", mode: "rebuilt-only" },
    { name: "google-java-format-2.0.0 & jenetics & zip4j", wave: "r9", scope: "Java 21 SwitchBootstraps AST formatter + genetic engine + ZIP codec", out: "3 full libs exact", mode: "rebuilt-only" },
    { name: "joni-2.2.12 & lucene-queries-10.6.1", wave: "r8", scope: "Oniguruma regex bytecode VM + Lucene query tree (caught 5 P0 bugs)", out: "822/822 javac 100%", mode: "rebuilt-only" },
    { name: "oro-2.0.8 & fastcsv-4.4.1 & EvalEx-3.8.0", wave: "r6", scope: "Perl5 regex, streaming CSV, expression evaluator (caught 3 P0 bugs)", out: "3 full libs exact", mode: "rebuilt-only" },
    { name: "rhino-1.7.15 & h2-2.3.232", wave: "w2", scope: "JS-to-JVM bytecode compiler + embedded SQL DB (DDL/DML/txn)", out: "v1.3 +10 unseen", mode: "hybrid" },
    { name: "bcprov-1.79 / snakeyaml / jackson-core / commons-*", wave: "w3", scope: "SHA-256, AES-128, YAML, JSON, Math3, Compress, Codec, Imaging, Text", out: "12 libs bit-exact", mode: "rebuilt-only" }
  ];

  // Head-to-Head A/B Performance & Streaming Memory Breakthroughs (v1.3–v1.4.4, same host)
  const V13_SPEEDUPS = [
    { name: "jsqlparser-5.4 (Stage B)", kind: "decompile", classes: 1581, base: 14.12, opt: 2.04, speedup: 6.92, alloc: "-80.7% total allocs (UTF-8 & parser fast paths)", note: "Zero-alloc ASCII UTF-8 & parser hot-path rewrite (diff -rq == 0)" },
    { name: "zio-streams_3 (Stage B)", kind: "decompile", classes: 1842, base: 42.19, opt: 6.16, speedup: 6.85, alloc: "-82.6% / -9.47 GB allocs (Scala 3)", note: "SSA/expression/rewriter hot paths + CSR graph (diff -rq == 0)" },
    { name: "FairEmail (Stage A)", kind: "dex2jar", classes: 20688, base: 92.84, opt: 14.29, speedup: 6.50, alloc: "127.5 → 31.0 GB (-75.7%, -96.6 GB)", note: "assignWebs 60×, references >60×, stackmap 12×" },
    { name: "jruby-core-9.4.9.0", kind: "decompile", classes: 9256, base: 140.89, opt: 43.99, speedup: 3.20, alloc: "225.2 → 81.1 GB (-64.0%, -144.1 GB)", note: "Lock-free opcode/lambda caches (decodeOpcodes 30.6×)" },
    { name: "tasks (Stage A)", kind: "dex2jar", classes: 11881, base: 26.32, opt: 8.26, speedup: 3.19, alloc: "Bitset slab + worklist solvers", note: "assignWebs + solveCategories + refineConstants" },
    { name: "InnerTune (Stage A)", kind: "dex2jar", classes: 10306, base: 13.97, opt: 4.50, speedup: 3.10, alloc: "Bitset slab + worklist solvers", note: "O(1) instrBlock + dense referenceState" },
    { name: "StreetComplete (Stage A)", kind: "dex2jar", classes: 11447, base: 23.55, opt: 8.29, speedup: 2.84, alloc: "42.1 → 28.7 GB (protoSig -13.9 GB)", note: "Lazy O(1) r8FileIndex + hasRawInitInvoke filter" },
    { name: "jooq-3.19.15 (Stage B)", kind: "decompile", classes: 2857, base: 24.62, opt: 11.98, speedup: 2.06, alloc: "JarFS Clock eviction + Euler-tour CFG", note: "Cached invocation/generic sigs + Clock cache (2.08×)" },
    { name: "myexpenses 11-DEX (Stage A)", kind: "dex2jar", classes: 34904, base: 27.92, opt: 16.41, speedup: 1.70, alloc: "Stage A Peak RSS 966.8→436.0 MB (-54.9%) · Allocs -78.9%", note: "Streaming ReaderAt + disk spool + slabs + arenas (cmp == 0)" }
  ];

  // 200-Cycle Single-Process Production Soak Checkpoints (21 APKs up to 338.6 MB + 16 JARs, 27m37s)
  const SOAK_200 = [
    { cycle: 0, heap: 10.9, inuse: 13.6, label: "Base" },
    { cycle: 20, heap: 13.7, inuse: 84.9, label: "Seq 20" },
    { cycle: 40, heap: 14.0, inuse: 85.9, label: "Seq 40" },
    { cycle: 60, heap: 14.4, inuse: 86.8, label: "Seq 60" },
    { cycle: 80, heap: 14.7, inuse: 87.5, label: "Seq 80" },
    { cycle: 100, heap: 14.7, inuse: 87.8, label: "Seq 100" },
    { cycle: 120, heap: 14.8, inuse: 87.9, label: "Seq 120" },
    { cycle: 200, heap: 14.8, inuse: 89.2, label: "+80 Conc" }
  ];

  // Representative Production APKs across 174 Verified Apps (v1.2–v1.4.4, 0 VerifyError, 0 syntax err)
  const V13_PROD_APKS = [
    { name: "com.safehabits.app_100.apk (v1.4.4 R30 E2E)", wave: "v144", size: "54.8 MB", dex: 4, classes: 29001, verify: "0 VerifyErr", highlight: "v1.4.4 R30 CP slab -21.1% time / -18.5% RSS + 19-cls Brotli APK E2E PASS" },
    { name: "org.opensource.pdfreader_18.apk (13 DEX)", wave: "v144", size: "54.2 MB", dex: 13, classes: 27141, verify: "0 VerifyErr", highlight: "v1.4.4 R30 13-DEX Compose/PDF app — Stage B -16.5%, 0 VerifyError, 0 synErr" },
    { name: "nextcloud-files-gplay-350010090.apk", wave: "w1", size: "147.2 MB", dex: 7, classes: 58432, verify: "0 VerifyErr", highlight: "v1.2 crashed 0.6s → 22.08s exit=0" },
    { name: "Home Assistant (app-full-release.apk)", wave: "w3", size: "85.5 MB", dex: 9, classes: 54589, verify: "2 → 0", highlight: "+56 API 34 Throwable superclasses; 22.16s" },
    { name: "jellyfin-android-v2.7.3-libre-debug.apk", wave: "w2", size: "32.9 MB", dex: 21, classes: 43758, verify: "45 → 0", highlight: "Float↔Int/Double↔Long bit-cast + Bits32 zero-web" },
    { name: "Molly-v8.37.3-2.apk", wave: "v14", size: "68.4 MB", dex: 8, classes: 40260, verify: "0 VerifyErr", highlight: "v1.4 long-tail: Signal fork, 0 VerifyError, 0 synErr" },
    { name: "nissanconnect-6.apk (v1.4.3 R20 E2E)", wave: "v143", size: "19.3 MB", dex: 4, classes: 37119, verify: "0 VerifyErr", highlight: "v1.4.3 R20 37K-class production APK + E2E Oracle PASS" },
    { name: "org.totschnig.myexpenses_896.apk", wave: "v14", size: "36.0 MB", dex: 11, classes: 34904, verify: "0 VerifyErr", highlight: "Stage A RSS 966.8→436.0 MB (-54.9%), allocs -78.9%, 1.70×" },
    { name: "VLC-Android-3.7.1-arm.apk (v1.4.3 R14)", wave: "v143", size: "66.4 MB", dex: 6, classes: 33187, verify: "0 VerifyErr", highlight: "v1.4.3 R14 6-DEX Kotlin/media app — 0 VerifyError, 0 synErr" },
    { name: "TF-BETA-THERMATK-v10.14.3.apk", wave: "v14", size: "52.1 MB", dex: 6, classes: 32710, verify: "0 VerifyErr", highlight: "Telegram FOSS fork — 0 VerifyError, 0 synErr" },
    { name: "ShosetsuPreview_r2417.apk (19 DEX E2E)", wave: "v143", size: "26.4 MB", dex: 19, classes: 30399, verify: "0 VerifyErr", highlight: "v1.4.3 R16 19-DEX Kotlin/Compose + 13-cls APK E2E Oracle PASS" },
    { name: "Element X (202611010.apk)", wave: "w2", size: "338.6 MB", dex: 4, classes: 27108, verify: "0 VerifyErr", highlight: "Largest APK (338.6 MB); 0 syntax errors" },
    { name: "smarttube_stable.apk (v1.4.1 Stage B)", wave: "v141", size: "34.0 MB", dex: 3, classes: 23404, verify: "0 VerifyErr", highlight: "Stage B RSS 2,073.4→637.8 MB (-69.2% / -1.40 GiB)" },
    { name: "Saikou.apk (18 DEX)", wave: "v141", size: "45.6 MB", dex: 18, classes: 22624, verify: "0 VerifyErr", highlight: "v1.4.1 R12 18-DEX Kotlin/OkHttp — 0 VerifyError, 0 synErr" },
    { name: "TwidereX.apk (v1.4.1 Stage B)", wave: "v141", size: "7.4 MB", dex: 3, classes: 16661, verify: "0 VerifyErr", highlight: "Stage B RSS 1,793.4→507.6 MB (-71.7%), live -75.8%, 1.11×" },
    { name: "com.podverse.fdroid_105004.apk", wave: "v14", size: "28.9 MB", dex: 4, classes: 20948, verify: "0 VerifyErr", highlight: "APK E2E Runtime Oracle PASS (86 Kotlin classes)" },
    { name: "FairEmail (Wave-4 production APK)", wave: "w3", size: "37.4 MB", dex: 4, classes: 20688, verify: "0 VerifyErr", highlight: "Stage A 92.84s → 14.29s (6.50×, -96.6 GB)" },
    { name: "SD Maid SE & AdAway (v1.4.1 E2E)", wave: "v141", size: "26.1 MB", dex: 3, classes: 16935, verify: "0 VerifyErr", highlight: "2 APK E2E Runtime Oracles PASS" },
    { name: "Quickoffice_6.5.1.12.apk (v1.4.3 R22 E2E)", wave: "v143", size: "14.2 MB", dex: 1, classes: 7916, verify: "0 VerifyErr", highlight: "v1.4.3 R22 APK E2E Oracle PASS (18th APK E2E total)" },
    { name: "termux-app_v0.118.3+github-debug.apk", wave: "w2", size: "33.5 MB", dex: 29, classes: 8160, verify: "0 VerifyErr", highlight: "29 DEX entries — 0 VerifyError, 0 syntax err" }
  ];

  // Representative Production JARs & Containers across 446 Verified JARs + 3 AARs + JImage
  const V13_PROD_JARS = [
    { name: "kanzi / jbbp / dampcake-bencode / nayuki-flac (+26)", wave: "v144", files: "5,415", stubs: "0", syn: "0", highlight: "v1.4.4 R28–R30: 3 consecutive 0-stub JAR rounds + 100% Java 21 javac + oracles" },
    { name: "leiningen-2.13.1-standalone.jar (Clojure)", wave: "v141", files: "10,965", stubs: "25", syn: "0", highlight: "v1.4.1 R11 Clojure AOT uberjar — 10,965 files, 0 syntax err" },
    { name: "jruby-core-9.4.9.0.jar", wave: "w3", files: "9,256", stubs: "2", syn: "0", highlight: "2 → 0 panics; 140.89s → 43.99s (3.20×, -144.1 GB)" },
    { name: "plantuml-1.2026.10.jar", wave: "v141", files: "7,949", stubs: "0", syn: "0", highlight: "v1.4.1 R11 Java 8–21 diagramming engine — 7,949 files, 0 synErr" },
    { name: "hibernate-core-6.6.3.Final.jar", wave: "w2", files: "6,899", stubs: "17", syn: "0", highlight: "28.38s; enterprise ORM bytecode, 0 syntax err" },
    { name: "byte-buddy-1.15.11.jar (MR-JAR)", wave: "w1", files: "5,795", stubs: "13", syn: "0", highlight: ">240s hang → 22.32s (heap-weighted JarFS cache)" },
    { name: "proguard-7.10.0 / fernflower / tla2tools", wave: "v143", files: "10,823", stubs: "105", syn: "0", highlight: "v1.4.3 R17–18 bytecode optimizer, decompiler & TLA+ — 0 synErr" },
    { name: "calcite-core-1.38.0.jar", wave: "w3", files: "4,343", stubs: "0", syn: "0", highlight: "95.38s → 52.23s (1.83×); SQL planner, 0 stubs" },
    { name: "kafka-clients-3.9.0.jar", wave: "w2", files: "3,842", stubs: "0 (was 7)", syn: "0", highlight: "Static lambda widening → 3,842 / 3,842 (0 stubs)" },
    { name: "jooq-3.19.15.jar", wave: "w3", files: "2,857", stubs: "0", syn: "0", highlight: "24.62s → 11.98s (2.06×); heavy generics, 0 stubs" },
    { name: "zio-streams_3-2.1.14.jar (Scala 3)", wave: "v14", files: "1,842", stubs: "24", syn: "0", highlight: "Stage B 6.85× faster (-82.6% / -9.47 GB allocs)" },
    { name: "jsqlparser-5.4.jar", wave: "v14", files: "1,581", stubs: "0", syn: "0", highlight: "Stage B 6.92× faster (-80.7% allocs), 0 stubs" },
    { name: "bifurcan / nanohttpd / concurrent-trees (+44)", wave: "v143", files: "3,900+", stubs: "0", syn: "0", highlight: "v1.4.3 R13–R22 47 full-javac + rebuilt-only JAR oracles PASS" },
    { name: "detekt-2.0.21 (K2) / apktool / jd-gui", wave: "v141", files: "3,484", stubs: "16", syn: "0", highlight: "v1.4.1 R11 Kotlin K2 + R8 tools — 0 synErr" },
    { name: "dev-mccue-json (J21) / luaj / yamlbeans", wave: "v141", files: "433", stubs: "0", syn: "0", highlight: "v1.4.1 R11 full javac + 4 rebuilt-only oracles PASS" },
    { name: "automaton / ed25519 / qr-code-gen (+7)", wave: "v141", files: "489", stubs: "0", syn: "0", highlight: "v1.4.1 R12 10/10 full javac + rebuilt-only oracles PASS" },
    { name: "univocity-parsers-2.9.1.jar", wave: "v14", files: "273", stubs: "0", syn: "0", highlight: "273/273 full javac --release 21 + P0 \"null\" oracle PASS" },
    { name: "google-java-format-2.0.0.jar (J21)", wave: "v14", files: "148", stubs: "0", syn: "0", highlight: "Java 21 SwitchBootstraps + full javac + oracle PASS" },
    { name: "AARs (appcompat / material / compose-ui)", wave: "w1", files: "3,454", stubs: "0 / 0 / 55", syn: "0", highlight: "Up to 2.55× faster; 0 syntax errors" },
    { name: "JDK 21 lib/modules (jimage2jar)", wave: "w1", files: "27,974 cls", stubs: "—", syn: "0", highlight: "Extracted full JDK 21 JImage in 475 ms" }
  ];

  // 10 Native Go Fuzzers (11.7M Execs), Coverage Uplift & PR #44 Audit Hardening
  const V13_FUZZ_COV = [
    { pkg: "./serialization", target: "FuzzParseSerializedNeverPanics", execs: "4,772,739+", cov: "35.8% → 66.6% (+30.8pp)", note: "Typed-nil/OOM/cycle fixes + v1.3.1 WriteObjectLayout & lossless MUTF-8" },
    { pkg: "./jimage", target: "FuzzOpenBytes + FuzzDecompressCompactCP", execs: "3,346,699", cov: "Hardened", note: "0 crashes across 3.35M mutated JImage inputs" },
    { pkg: "./internal/inputkind", target: "FuzzDetectBytes", execs: "1,479,968", cov: "Hardened", note: "0 crashes on content-magic format classifier" },
    { pkg: "./inspect", target: "FuzzAnalyze", execs: "1,319,020", cov: "76.2% → 81.3% (+5.1pp)", note: "Panic-recovered StatusFailed forensic diagnostics" },
    { pkg: "./dex2jar/input", target: "FuzzParseApplication", execs: "238,423", cov: "87.7% → 90.8% (+3.1pp)", note: "Streaming ReaderAt + corrupt sibling DEX isolation" },
    { pkg: "./internal/zipx", target: "FuzzNewReaderMalformed", execs: "233,133", cov: "17.9% → 44.8% (+26.9pp)", note: "Fixed nil f.password() panic + 256 MiB ZipCrypto OOM cap" },
    { pkg: "./dex2jar", target: "FuzzDexToJarNeverPanics", execs: "178,139", cov: "84.22% (0 zero-cov)", note: "Disk spool + slab/arena overhaul; coverage baseline green" },
    { pkg: "./classparser/decompiler/*", target: "v1.4.0 Audit Hardening (PR #44)", execs: "MEM/REC/ALG/SEM", cov: "5/5 CI + -race", note: "JSR OOM ceiling, O(N) expr render, MaxASTDepth=512, DAG reject, min-heap try, dup2_x1" },
    { pkg: "./internal/utils", target: "CacheWithKey & javaClassTypeCache", execs: "MEM-10 bounded", cov: "-race verified", note: "Cloned/capped cache keys + bounded capacity & expired-entry sweep" },
    { pkg: "github.com/yaklang/javajive & cmd", target: "Facade + CLI + 200-Cycle Soak", execs: "200+50+30 soak", cov: "46.6%→78.1% / 55.9%→72.6%", note: "0 FD leaks, 0 goroutine leaks, 14.8 MiB flat post-GC heap" }
  ];

  // Historical v0.3.0 34-JAR archive (18,759 / 18,759)
  const HISTORICAL_34 = [
    ["commons-codec", 106], ["gson", 183], ["commons-lang3", 339], ["jsoup", 148], ["snakeyaml", 231],
    ["spring-core", 974], ["fastjson2", 681], ["guava", 1825], ["jackson-databind", 773], ["okhttp", 200],
    ["commons-collections4", 524], ["netty-handler", 356], ["log4j-core", 1184], ["protobuf-java", 672], ["asm", 38],
    ["joda-time", 247], ["commons-io", 346], ["commons-compress", 566], ["httpclient", 470], ["slf4j-api", 54],
    ["logback-core", 453], ["caffeine", 687], ["rxjava", 1653], ["javassist", 426], ["xstream", 498],
    ["commons-math3", 1280], ["HikariCP", 75], ["jedis", 748], ["junit", 346], ["assertj-core", 812],
    ["picocli", 216], ["commons-pool2", 80], ["zxing-core", 260], ["freemarker", 1308]
  ];

  // ---------------------------------------------------------------------------
  // 2. Bilingual Chart Strings & Helpers
  // ---------------------------------------------------------------------------
  const STR = {
    en: {
      waveKnown: "Known-13", waveW1: "Wave-1 Holdout", waveW2: "Wave-2", waveW3: "Wave-3 Blind", waveKotlin: "Kotlin Stress",
      cleanRate: "Unit-clean compilation rate (%)",
      defects: "Defective outer classes (count)",
      rebuiltCls: "Executed classes (rebuilt vs fallback)",
      apkLower: "Phantom-classpath javac clean lower bound (%)",
      cpsAxis: "Single-thread end-to-end throughput (classes / sec)",
      overall: "Overall", exclOutlier: "Excl. fastjson2 tail",
      unseenTag: "unseen", bugTag: "oracle bug caught",
      identical: "IDENTICAL", rebuiltOnly: "rebuilt-only", fallback: "fallback",
      stageA: "Stage A · DEX → JVM", stageB: "Stage B · Decompile", stageC: "Stage C · Phantom javac",
      p1TitleA: "Pure-Go Single-Core SSA Pipeline (CGO_ENABLED=0 · 0 Text Patches · v1.4.4)",
      p1TitleB: "Four-Pillar Industrial Verification (624 Artifacts · 2.73M+ Cls · 160 Oracles · CP Slab + RSS)",
      fig2PanelA: "Per-JAR unit-clean rate (v1.2→v1.4.4, 0 sourceRewrite, 0 syntax errors)",
      fig2PanelB: "Phase 0 bare core → v1.4.4 pure SSA gains (0 patches)",
      fig2PanelC: "Cohort summary (29 JARs · 13,755 units · 29/29 -Xverify:all)",
      fig3PanelA: "Clean outer-class rate (%, higher is better)",
      fig3PanelB: "Defective outer classes (count, lower is better)",
      fig4PanelA: "Core 15-library execution coverage under -Xverify:all (+145 unseen v1.3–v1.4.4 oracles incl. 26 APKs below)",
      fig5PanelA: "Per-APK phantom-classpath javac lower bound (11 apps · 91,386 classes)",
      fig5PanelB: "Three-stage pipeline integrity across 91,386 classes (+174 verified APKs in §6)",
      fig6IndPanelA: "Head-to-head pprof & memory breakthroughs: up to 6.92× faster · Stage B RSS -71.7%",
      fig6IndPanelB: "200-cycle soak (14.8 MiB flat) & Stage A (-54.9%) + Stage B (-71.7%) RSS overhaul",
      fig6PanelA: "End-to-end throughput: unzip + decompile + dump (darwin/arm64)",
      outlierNote: "1 oversized tail method (ObjectReaderBaseModule)",
      kotlinSep: "Pure-Kotlin stress JAR (JLS 3.8 / 8.1.5 + 123 invokeSuspend stubs; 0 syntax err)",
      tipClean: "Clean / Total", tipDelta: "Pure Precision / P0 → v1.4.4", tipVerify: "-Xverify:all", tipStubs: "Method stubs", tipErr: "Error lines",
      tipOuter: "Outer classes", tipJJ: "JavaJive", tipVF: "Vineflower 1.10.1", tipCFR: "CFR 0.152",
      tipRebuilt: "Rebuilt classes", tipOrig: "Original fallback", tipBytes: "Verified byte stream", tipMode: "Mode",
      tipDex: "DEX entries", tipCls: "Total classes", tipLower: "Phantom javac ≥", tipSplit: "Cohort",
      tipSec: "Elapsed time", tipCps: "Throughput"
    },
    zh: {
      waveKnown: "已知 13 库", waveW1: "Wave-1 盲测", waveW2: "Wave-2", waveW3: "Wave-3 全新盲测", waveKotlin: "Kotlin 压力库",
      cleanRate: "单元级干净重编译率 (%)",
      defects: "缺陷外层类数量（越低越好）",
      rebuiltCls: "执行加载类数（重编译 vs 原库回退）",
      apkLower: "幻影类路径 javac 干净率保守下界 (%)",
      cpsAxis: "单线程端到端吞吐（类 / 秒）",
      overall: "整体均值", exclOutlier: "剔除 fastjson2 尾类",
      unseenTag: "盲测", bugTag: "预言机捕获缺陷",
      identical: "逐字节一致", rebuiltOnly: "仅重编译", fallback: "原库回退",
      stageA: "Stage A · DEX → JVM", stageB: "Stage B · 反编译", stageC: "Stage C · 幻影重编译",
      p1TitleA: "纯 Go 单核科学 SSA 管线（CGO_ENABLED=0 · 0 文本补丁 · v1.4.4）",
      p1TitleB: "工业级验证体系（624 构件 · 273 万+ 类 · 160 预言机 · 常量池 Slab + RSS）",
      fig2PanelA: "逐 JAR 单元级干净率（v1.2→v1.4.4，0 sourceRewrite，0 语法错）",
      fig2PanelB: "Phase 0 裸核 → v1.4.4 纯 SSA 算法跃升（0 补丁）",
      fig2PanelC: "各波次汇总（29 JAR · 13,755 单元 · 29/29 通过 -Xverify:all）",
      fig3PanelA: "外层类干净率对比（%，越高越好）",
      fig3PanelB: "缺陷外层类数量对比（越低越好）",
      fig4PanelA: "核心 15 库 -Xverify:all 运行覆盖率（下表另附 v1.3–v1.4.4 新增 145 组预言机含 26 APK）",
      fig5PanelA: "逐 APK 幻影类路径重编译保守下界（11 应用 · 91,386 类）",
      fig5PanelB: "91,386 个类三阶段完整性漏斗（第 6 节另扩展至 174 款生产 APK）",
      fig6IndPanelA: "基于 pprof 与内存重构的同机 A/B（最高 6.92× · Stage B RSS -71.7%）",
      fig6IndPanelB: "200 轮长稳压测（14.8 MiB 恒定堆）与 Stage A (-54.9%) + Stage B (-71.7%) 内存重构",
      fig6PanelA: "端到端吞吐：解包 + 反编译 + 落盘（darwin/arm64）",
      outlierNote: "单个超大方法体尾类（ObjectReaderBaseModule）",
      kotlinSep: "纯 Kotlin 压力库（受限于无 Java 语法的 JLS 3.8 / 8.1.5 及 123 个桩；0 语法错）",
      tipClean: "干净 / 总数", tipDelta: "纯 Precision / P0 → v1.4.4", tipVerify: "-Xverify:all", tipStubs: "方法桩", tipErr: "错误行数",
      tipOuter: "外层类数", tipJJ: "JavaJive", tipVF: "Vineflower 1.10.1", tipCFR: "CFR 0.152",
      tipRebuilt: "重编译运行类", tipOrig: "原 JAR 回退类", tipBytes: "比对字节流", tipMode: "运行模式",
      tipDex: "DEX 条目", tipCls: "总类数", tipLower: "幻影 javac ≥", tipSplit: "数据集分组",
      tipSec: "耗时", tipCps: "吞吐速率"
    }
  };

  function lang() {
    return document.documentElement.getAttribute("data-lang") === "zh" ? "zh" : "en";
  }
  function t(k) {
    const l = lang();
    return (STR[l] && STR[l][k]) || STR.en[k] || k;
  }
  function fmtInt(n) {
    return Number(n).toLocaleString("en-US");
  }
  function cssVar(name) {
    return getComputedStyle(document.documentElement).getPropertyValue(name).trim();
  }
  function waveColor(wave) {
    switch (wave) {
      case "known":  return cssVar("--crimson");
      case "w1":     return cssVar("--cerulean");
      case "w2":     return cssVar("--indigo");
      case "w3":     return cssVar("--teal");
      case "kotlin": return cssVar("--ochre");
      default:       return cssVar("--slate");
    }
  }
  function waveLabel(wave) {
    switch (wave) {
      case "known":  return t("waveKnown");
      case "w1":     return t("waveW1");
      case "w2":     return t("waveW2");
      case "w3":     return t("waveW3");
      case "kotlin": return t("waveKotlin");
      default:       return wave;
    }
  }

  // Tooltip controller
  let tipEl = null;
  function ensureTip() {
    if (!tipEl) {
      tipEl = document.getElementById("chart-tooltip");
      if (!tipEl) {
        tipEl = document.createElement("div");
        tipEl.id = "chart-tooltip";
        tipEl.className = "chart-tooltip";
        document.body.appendChild(tipEl);
      }
    }
    return tipEl;
  }
  function showTip(evt, title, rows) {
    const el = ensureTip();
    let html = '<div class="tip-title">' + title + "</div>";
    for (const r of rows) {
      html += '<div class="tip-row"><span>' + r[0] + "</span><b>" + r[1] + "</b></div>";
    }
    el.innerHTML = html;
    el.classList.add("visible");
    moveTip(evt);
  }
  function moveTip(evt) {
    if (!tipEl) return;
    const pad = 14;
    const rect = tipEl.getBoundingClientRect();
    let x = evt.clientX + pad;
    let y = evt.clientY + pad;
    if (x + rect.width > window.innerWidth - 12) x = evt.clientX - rect.width - pad;
    if (y + rect.height > window.innerHeight - 12) y = evt.clientY - rect.height - pad;
    tipEl.style.left = Math.max(8, x) + "px";
    tipEl.style.top = Math.max(8, y) + "px";
  }
  function hideTip() {
    if (tipEl) tipEl.classList.remove("visible");
  }

  function bindInteractive(root, map) {
    root.querySelectorAll("[data-tip-id]").forEach(function (el) {
      const key = el.getAttribute("data-tip-id");
      const data = map[key];
      if (!data) return;
      el.addEventListener("mouseenter", function (e) { showTip(e, data.title, data.rows); });
      el.addEventListener("mousemove", moveTip);
      el.addEventListener("mouseleave", hideTip);
    });
  }

  // ---------------------------------------------------------------------------
  // 3. FIGURE 1: System Architecture & 4-Dimension Verification Schematic
  // ---------------------------------------------------------------------------
  function renderFig1() {
    const el = document.getElementById("fig-arch");
    if (!el) return;
    const isZh = lang() === "zh";
    const C = {
      ink: cssVar("--ink"), ink2: cssVar("--ink-2"), ink3: cssVar("--ink-3"),
      rule: cssVar("--rule-mid"), light: cssVar("--rule-light"),
      paper: cssVar("--paper-card"), alt: cssVar("--paper-alt"),
      crimson: cssVar("--crimson"), cSoft: cssVar("--crimson-soft"),
      blue: cssVar("--cerulean"), bSoft: cssVar("--cerulean-soft"),
      teal: cssVar("--teal"), tSoft: cssVar("--teal-soft"),
      ochre: cssVar("--ochre"), oSoft: cssVar("--ochre-soft")
    };

    const svg = `
<svg viewBox="0 0 1000 382" role="img" aria-label="JavaJive System Architecture and Verification Pipeline">
  <defs>
    <marker id="arr" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
      <path d="M 0 1.5 L 8.5 5 L 0 8.5 z" fill="${C.ink2}"/>
    </marker>
    <marker id="arr-red" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
      <path d="M 0 1.5 L 8.5 5 L 0 8.5 z" fill="${C.crimson}"/>
    </marker>
  </defs>

  <!-- Panel a -->
  <text x="4" y="16" class="svg-panel-label">a</text>
  <text x="24" y="16" class="svg-title">${t("p1TitleA")}</text>

  <!-- Input Containers -->
  <rect x="8" y="32" width="174" height="58" rx="3" fill="${C.alt}" stroke="${C.rule}" stroke-width="1"/>
  <text x="18" y="50" class="svg-axis-label">${isZh ? "JVM 制品容器" : "JVM Artifacts"}</text>
  <text x="18" y="65" class="svg-tick">.class · .jar · .war · .ear</text>
  <text x="18" y="79" class="svg-tick">.aar · .jmod · .jimage</text>

  <rect x="8" y="102" width="174" height="58" rx="3" fill="${C.alt}" stroke="${C.blue}" stroke-width="1"/>
  <text x="18" y="120" class="svg-axis-label" style="fill:${C.blue}">${isZh ? "Android 容器 (035–039)" : "Android (DEX 035–039)"}</text>
  <text x="18" y="135" class="svg-tick">.dex · .apk · .aab</text>
  <text x="18" y="149" class="svg-tick">.apks · .xapk · .apkm</text>

  <rect x="8" y="172" width="174" height="44" rx="3" fill="${C.alt}" stroke="${C.rule}" stroke-width="1"/>
  <text x="18" y="190" class="svg-axis-label">${isZh ? "Java 序列化流" : "Java ObjectStream"}</text>
  <text x="18" y="205" class="svg-tick">AC ED 00 05 ↔ JSON</text>

  <!-- Stage A: Native DEX Lowering & Container Decoders -->
  <rect x="216" y="32" width="190" height="58" rx="3" fill="${C.paper}" stroke="${C.rule}" stroke-width="1"/>
  <text x="226" y="50" class="svg-axis-label">${isZh ? "魔数分类 + JImage 读取" : "Magic Classifier & JImage"}</text>
  <text x="226" y="65" class="svg-tick">compact-cp · zip · nested</text>
  <text x="226" y="79" class="svg-tick">~132 KiB JDK 8–21 catalog</text>

  <rect x="216" y="102" width="190" height="58" rx="3" fill="${C.bSoft}" stroke="${C.blue}" stroke-width="1.2"/>
  <text x="226" y="120" class="svg-axis-label" style="fill:${C.blue}">${isZh ? "Stage A · 原生 DEX2JAR" : "Stage A · Native DEX2JAR"}</text>
  <text x="226" y="135" class="svg-tick">Poly-zero web splitting</text>
  <text x="226" y="149" class="svg-tick">StackMapTable · 0 VerifyErr</text>

  <!-- Stage B: Core Decompiler -->
  <rect x="442" y="32" width="314" height="128" rx="3" fill="${C.cSoft}" stroke="${C.crimson}" stroke-width="1.4"/>
  <text x="454" y="52" class="svg-axis-label" style="fill:${C.crimson}">${isZh ? "Stage B · 反编译与分析核（纯 Go）" : "Stage B · Pure-Go Decompiler Engine"}</text>
  <line x1="454" y1="59" x2="744" y2="59" stroke="${C.crimson}" stroke-opacity="0.28" stroke-width="1"/>

  <rect x="454" y="68" width="140" height="36" rx="2" fill="${C.paper}" stroke="${C.rule}" stroke-width="0.9"/>
  <text x="462" y="83" class="svg-val">ActiveSSA + Lower</text>
  <text x="462" y="96" class="svg-sub">Boissinot Out-of-SSA</text>

  <rect x="604" y="68" width="140" height="36" rx="2" fill="${C.paper}" stroke="${C.rule}" stroke-width="0.9"/>
  <text x="612" y="83" class="svg-val">${isZh ? "CNS 不可约控制流" : "Janssen-Corporaal CNS"}</text>
  <text x="612" y="96" class="svg-sub">exception-aware dispatch</text>

  <rect x="454" y="112" width="140" height="36" rx="2" fill="${C.paper}" stroke="${C.rule}" stroke-width="0.9"/>
  <text x="462" y="127" class="svg-val">${isZh ? "typesolve 泛型求解" : "Bellamy / JLS §18"}</text>
  <text x="462" y="140" class="svg-sub">multi-LUB · CAP#1 isolation</text>

  <rect x="604" y="112" width="140" height="36" rx="2" fill="${C.paper}" stroke="${C.rule}" stroke-width="0.9"/>
  <text x="612" y="127" class="svg-val">${isZh ? "零源码补丁双策略" : "0 Text-Patch Policy"}</text>
  <text x="612" y="140" class="svg-sub">Precision / Retained</text>

  <!-- Outputs -->
  <rect x="792" y="32" width="200" height="58" rx="3" fill="${C.tSoft}" stroke="${C.teal}" stroke-width="1.2"/>
  <text x="802" y="50" class="svg-axis-label" style="fill:${C.teal}">${isZh ? "可重编译 Java 源码树" : "Compilable Java Source"}</text>
  <text x="802" y="65" class="svg-tick">flat / --structured export</text>
  <text x="802" y="79" class="svg-tick">0 syntax err · traceable stubs</text>

  <rect x="792" y="102" width="200" height="58" rx="3" fill="${C.paper}" stroke="${C.rule}" stroke-width="1"/>
  <text x="802" y="120" class="svg-axis-label">${isZh ? "确定性 JAR & 诊断元数据" : "Deterministic JAR & Inspect"}</text>
  <text x="802" y="135" class="svg-tick">diagnostics.json · classinfo</text>
  <text x="802" y="149" class="svg-tick">request-scoped WorkBudget</text>

  <rect x="442" y="172" width="550" height="44" rx="3" fill="${C.paper}" stroke="${C.rule}" stroke-width="1"/>
  <text x="454" y="190" class="svg-axis-label">${isZh ? "字节级保真 ObjectStream 解析器与重组器" : "Byte-Fidelity Java Serialization Engine"}</text>
  <text x="454" y="205" class="svg-tick">ParseSerialized / Hex → SerializedToJSON → SerializedFromJSON → MarshalSerialized (lossless)</text>

  <!-- Arrows Panel a -->
  <line x1="182" y1="61" x2="214" y2="61" stroke="${C.ink2}" stroke-width="1.2" marker-end="url(#arr)"/>
  <line x1="182" y1="131" x2="214" y2="131" stroke="${C.ink2}" stroke-width="1.2" marker-end="url(#arr)"/>
  <line x1="406" y1="61" x2="440" y2="61" stroke="${C.crimson}" stroke-width="1.3" marker-end="url(#arr-red)"/>
  <line x1="406" y1="131" x2="440" y2="131" stroke="${C.crimson}" stroke-width="1.3" marker-end="url(#arr-red)"/>
  <line x1="756" y1="61" x2="790" y2="61" stroke="${C.ink2}" stroke-width="1.2" marker-end="url(#arr)"/>
  <line x1="756" y1="131" x2="790" y2="131" stroke="${C.ink2}" stroke-width="1.2" marker-end="url(#arr)"/>
  <line x1="182" y1="194" x2="440" y2="194" stroke="${C.ink2}" stroke-width="1.2" marker-end="url(#arr)"/>

  <!-- Divider -->
  <line x1="4" y1="236" x2="996" y2="236" stroke="${C.light}" stroke-width="1" stroke-dasharray="4 3"/>

  <!-- Panel b -->
  <text x="4" y="258" class="svg-panel-label">b</text>
  <text x="24" y="258" class="svg-title">${t("p1TitleB")}</text>

  <!-- 4 Verification Dimension Boxes -->
  <rect x="8" y="274" width="234" height="90" rx="3" fill="${C.paper}" stroke="${C.crimson}" stroke-width="1.1"/>
  <text x="18" y="294" class="svg-val" style="fill:${C.crimson}">D1 · ${isZh ? "446 个开源 JAR (30 轮)" : "446 Open-Source JARs"}</text>
  <text x="18" y="312" class="svg-tick">28 core = 99.67% (98.62% Prec)</text>
  <text x="18" y="328" class="svg-tick">446 JARs + 3 AARs + JImage</text>
  <text x="18" y="346" class="svg-sub">${isZh ? "Java 6–24 · 0 语法错 · 6.92×" : "Java 6–24 · 0 synErr · 6.92×"}</text>

  <rect x="258" y="274" width="234" height="90" rx="3" fill="${C.paper}" stroke="${C.blue}" stroke-width="1.1"/>
  <text x="268" y="294" class="svg-val" style="fill:${C.blue}">D2 · ${isZh ? "174 款生产 APK (2.73M+ 类)" : "174 Prod APKs (2.73M+ Cls)"}</text>
  <text x="268" y="312" class="svg-tick">624 artifacts · 2,733,277 cls</text>
  <text x="268" y="328" class="svg-tick">0 VerifyError · 0 ClassFormatErr</text>
  <text x="268" y="346" class="svg-sub">${isZh ? "Stage A -54.9% / Stage B -71.7% RSS" : "Stage A -54.9% / Stage B -71.7% RSS"}</text>

  <rect x="508" y="274" width="234" height="90" rx="3" fill="${C.paper}" stroke="${C.teal}" stroke-width="1.1"/>
  <text x="518" y="294" class="svg-val" style="fill:${C.teal}">D3 · ${isZh ? "160 预言机 + 11.7M Fuzz" : "160 Oracles + 11.7M Fuzz"}</text>
  <text x="518" y="312" class="svg-tick">134 JAR + 26 APK E2E (160 / 160)</text>
  <text x="518" y="328" class="svg-tick">200 gen + 10 Go fuzzers (11.7M)</text>
  <text x="518" y="346" class="svg-sub">${isZh ? "0 崩溃 · 160 / 160 逐字节一致" : "0 crashes · 160 / 160 byte-exact"}</text>

  <rect x="758" y="274" width="234" height="90" rx="3" fill="${C.paper}" stroke="${C.ochre}" stroke-width="1.1"/>
  <text x="768" y="294" class="svg-val" style="fill:${C.ochre}">D4 · ${isZh ? "审计加固 · 内联与长稳 CI" : "Hardening · Inline &amp; Soak CI"}</text>
  <text x="768" y="312" class="svg-tick">MEM/REC/ALG/SEM · 14.8 MiB flat</text>
  <text x="768" y="328" class="svg-tick">0 leaks · 0 sourceRewrite · -race</text>
  <text x="768" y="346" class="svg-sub">${isZh ? "零 JDEC_* · DEX 覆盖率 84.2%" : "Zero JDEC_* · 84.2% DEX cov"}</text>
</svg>`;
    el.innerHTML = svg;
  }

  // ---------------------------------------------------------------------------
  // 4. FIGURE 2: Multi-Wave JAR Recompilation (Panels a, b, c)
  // ---------------------------------------------------------------------------
  let fig2Wave = "all";
  let fig2Zoom = true;

  function renderFig2() {
    const el = document.getElementById("fig-jars");
    if (!el) return;

    const C = {
      ink: cssVar("--ink"), ink2: cssVar("--ink-2"), ink3: cssVar("--ink-3"),
      rule: cssVar("--rule-mid"), light: cssVar("--rule-light"), faint: cssVar("--rule-faint"),
      crimson: cssVar("--crimson"), blue: cssVar("--cerulean"), teal: cssVar("--teal"),
      indigo: cssVar("--indigo"), ochre: cssVar("--ochre"), slate: cssVar("--slate")
    };

    const filtered = JARS_V1.filter(function (d) {
      if (fig2Wave === "all") return true;
      if (fig2Wave === "w1") return d.wave === "w1" || d.wave === "kotlin";
      return d.wave === fig2Wave;
    });

    const pureJava = filtered.filter(function (d) { return d.wave !== "kotlin"; });
    const kotlinRows = filtered.filter(function (d) { return d.wave === "kotlin"; });

    // Panel a geometry
    const leftM = 178, rightM = 96, plotW = 470;
    const totalW = leftM + plotW + rightM; // 744 for left half? No, let's stack Panel a + Panel b cleanly or 2-column for large screens!
    // Even cleaner Nature layout: Full-width 960px SVG with Panel a (top-left, 560px) and Panel b (top-right, 380px) + Panel c (bottom summary strip)!
    // Wait: 28 rows in Panel a at 18px row height = 504px tall. Putting Panel b (12 improved JARs dumbbell) + Panel c (Wave Summary) side-by-side on the right makes an ICONIC Nature full-page multi-panel figure with zero wasted whitespace!

    const rowH = 19;
    const xMin = fig2Zoom ? 95 : 0;
    const xMax = 100;
    const pALeft = 178, pAWidth = 282;
    const pATop = 38;
    const pureH = pureJava.length * rowH;
    const kGap = kotlinRows.length > 0 ? 36 : 0;
    const kH = kotlinRows.length * 24;
    const pABottom = pATop + pureH + kGap + kH + 26;

    const scaleA = function (v) {
      const clamped = Math.max(xMin, Math.min(xMax, v));
      return pALeft + ((clamped - xMin) / (xMax - xMin)) * pAWidth;
    };
    const scaleFull = function (v) {
      return pALeft + (Math.max(0, Math.min(100, v)) / 100) * pAWidth;
    };

    const ticksA = fig2Zoom ? [95, 96, 97, 98, 99, 100] : [0, 25, 50, 75, 100];
    const tips = {};

    let sA = "";
    // Grid lines for pure Java
    for (const tk of ticksA) {
      const x = scaleA(tk);
      sA += `<line x1="${x.toFixed(1)}" y1="${pATop - 4}" x2="${x.toFixed(1)}" y2="${pATop + pureH + 4}" stroke="${tk === 100 ? C.rule : C.faint}" stroke-width="${tk === 100 ? 1 : 0.8}" ${tk === 100 ? 'stroke-dasharray="2 2"' : ""}/>`;
      sA += `<text x="${x.toFixed(1)}" y="${pATop + pureH + 17}" text-anchor="middle" class="svg-tick">${tk}%</text>`;
    }
    // Axis line
    sA += `<line x1="${pALeft}" y1="${pATop + pureH + 4}" x2="${pALeft + pAWidth}" y2="${pATop + pureH + 4}" stroke="${C.ink2}" stroke-width="1"/>`;
    sA += `<line x1="${pALeft}" y1="${pATop - 4}" x2="${pALeft}" y2="${pATop + pureH + 4}" stroke="${C.ink2}" stroke-width="1"/>`;

    // Pure-Java rows (lollipop + slim bar)
    pureJava.forEach(function (d, i) {
      const y = pATop + i * rowH + rowH / 2;
      const x1 = scaleA(d.v100);
      const col = waveColor(d.wave);
      const tipId = "f2a_" + i;
      tips[tipId] = {
        title: d.name + " (" + d.java + ")",
        rows: [
          [t("tipSplit"), waveLabel(d.wave)],
          [t("tipClean"), fmtInt(d.clean) + " / " + fmtInt(d.total) + " (" + d.v100.toFixed(2) + "%)"],
          [t("tipDelta"), "Prec " + d.prec.toFixed(2) + "% | P0 " + d.p0.toFixed(1) + "% → " + d.v100.toFixed(2) + "%"],
          [t("tipVerify"), fmtInt(d.verOk) + " ok / " + d.verErr + " err"],
          [t("tipStubs"), String(d.stubs)],
          [t("tipErr"), String(d.errLines)]
        ]
      };
      sA += `<g class="svg-interactive" data-tip-id="${tipId}">`;
      sA += `<rect class="hover-bg" x="4" y="${(y - rowH / 2).toFixed(1)}" width="576" height="${rowH.toFixed(1)}" fill="transparent"/>`;
      sA += `<text x="${pALeft - 8}" y="${(y + 3.5).toFixed(1)}" text-anchor="end" class="svg-row-label">${d.name}</text>`;
      sA += `<line x1="${pALeft}" y1="${y.toFixed(1)}" x2="${x1.toFixed(1)}" y2="${y.toFixed(1)}" stroke="${col}" stroke-width="3.2" stroke-opacity="0.32" stroke-linecap="round"/>`;
      sA += `<circle cx="${x1.toFixed(1)}" cy="${y.toFixed(1)}" r="${d.v100 >= 100 ? 4.0 : 3.7}" fill="${col}" stroke="${cssVar("--paper-card")}" stroke-width="1"/>`;
      const lbl = (d.v100 === 100 ? "100%" : d.v100.toFixed(1) + "%") + " " + d.clean + "/" + d.total;
      sA += `<text x="${(pALeft + pAWidth + 8).toFixed(1)}" y="${(y + 3.5).toFixed(1)}" class="svg-tick" style="fill:${d.v100 >= 100 ? C.ink : C.ink2};font-weight:${d.v100 >= 100 ? 600 : 400}">${lbl}</text>`;
      sA += `</g>`;
    });

    // Separate Kotlin subplot (0–100% scale so no misleading broken axis)
    if (kotlinRows.length > 0) {
      const ky = pATop + pureH + 34;
      sA += `<line x1="8" y1="${ky - 10}" x2="578" y2="${ky - 10}" stroke="${C.light}" stroke-dasharray="3 3" stroke-width="1"/>`;
      sA += `<text x="8" y="${ky + 2}" class="svg-sub" style="fill:${C.ochre};font-weight:600">${t("kotlinSep")} [0–100%]</text>`;
      const d = kotlinRows[0];
      const ry = ky + 21;
      const xk = scaleFull(d.v100);
      const tipId = "f2a_kotlin";
      tips[tipId] = {
        title: d.name + " (Kotlin)",
        rows: [
          [t("tipSplit"), waveLabel("kotlin")],
          [t("tipClean"), fmtInt(d.clean) + " / " + fmtInt(d.total) + " (" + d.v100.toFixed(2) + "%)"],
          [t("tipDelta"), "P0 " + d.p0.toFixed(1) + "% → " + d.v100.toFixed(2) + "%"],
          [t("tipVerify"), fmtInt(d.verOk) + " ok / 0 err"],
          [t("tipStubs"), String(d.stubs) + " (invokeSuspend)"]
        ]
      };
      sA += `<g class="svg-interactive" data-tip-id="${tipId}">`;
      sA += `<rect class="hover-bg" x="4" y="${ry - 10}" width="576" height="22" fill="transparent"/>`;
      sA += `<text x="${pALeft - 8}" y="${ry + 3.5}" text-anchor="end" class="svg-row-label">${d.name}</text>`;
      sA += `<rect x="${pALeft}" y="${ry - 4}" width="${pAWidth}" height="8" rx="1" fill="${C.faint}"/>`;
      sA += `<rect x="${pALeft}" y="${ry - 4}" width="${(xk - pALeft).toFixed(1)}" height="8" rx="1" fill="${C.ochre}" fill-opacity="0.78"/>`;
      sA += `<text x="${(pALeft + pAWidth + 8).toFixed(1)}" y="${ry + 3.5}" class="svg-tick" style="fill:${C.ochre};font-weight:600">70.1% 608/867</text>`;
      sA += `</g>`;
    }

    // Panel b: Phase 0 Bare Core -> v1.2.0 Pure SSA GA Convergence Dumbbell (right column)
    const improved = JARS_V1.filter(function (d) {
      return d.p0 !== null && d.v100 > d.p0;
    }).sort(function (a, b) {
      return (b.v100 - b.p0) - (a.v100 - a.p0);
    });

    const pBLeft = 716, pBWidth = 216, pBTop = 38, bRowH = 26;
    const scaleB = function (v) {
      return pBLeft + ((Math.max(50, Math.min(100, v)) - 50) / 50) * pBWidth;
    };
    const pBHeight = improved.length * bRowH;
    let sB = `<text x="600" y="16" class="svg-panel-label">b</text>`;
    sB += `<text x="618" y="16" class="svg-title">${t("fig2PanelB")}</text>`;
    for (const tk of [50, 60, 70, 80, 90, 100]) {
      const x = scaleB(tk);
      sB += `<line x1="${x.toFixed(1)}" y1="${pBTop - 4}" x2="${x.toFixed(1)}" y2="${pBTop + pBHeight + 4}" stroke="${tk === 100 ? C.rule : C.faint}" stroke-width="0.9"/>`;
      sB += `<text x="${x.toFixed(1)}" y="${pBTop + pBHeight + 17}" text-anchor="middle" class="svg-tick">${tk}%</text>`;
    }
    sB += `<line x1="${pBLeft}" y1="${pBTop + pBHeight + 4}" x2="${pBLeft + pBWidth}" y2="${pBTop + pBHeight + 4}" stroke="${C.ink2}" stroke-width="1"/>`;

    improved.forEach(function (d, i) {
      const y = pBTop + i * bRowH + bRowH / 2;
      const x0 = scaleB(d.p0);
      const x1 = scaleB(d.v100);
      const delta = (d.v100 - d.p0).toFixed(1);
      const col = waveColor(d.wave);
      const tipId = "f2b_" + i;
      tips[tipId] = {
        title: d.name,
        rows: [
          ["Phase 0 (0 patches)", d.p0.toFixed(2) + "%"],
          ["v1.4.4 (0 patches)", d.v100.toFixed(2) + "% (" + d.clean + "/" + d.total + ")"],
          ["Pure Precision", d.prec.toFixed(2) + "%"],
          ["Δ gain", "+" + delta + " pp"]
        ]
      };
      const shortName = d.name.replace(/-\d[\w.-]*$/, "");
      sB += `<g class="svg-interactive" data-tip-id="${tipId}">`;
      sB += `<rect class="hover-bg" x="600" y="${(y - bRowH / 2).toFixed(1)}" width="396" height="${bRowH}" fill="transparent"/>`;
      sB += `<text x="${pBLeft - 8}" y="${(y + 3.5).toFixed(1)}" text-anchor="end" class="svg-row-label">${shortName}</text>`;
      sB += `<line x1="${x0.toFixed(1)}" y1="${y.toFixed(1)}" x2="${x1.toFixed(1)}" y2="${y.toFixed(1)}" stroke="${col}" stroke-width="2.2"/>`;
      sB += `<circle cx="${x0.toFixed(1)}" cy="${y.toFixed(1)}" r="3.4" fill="${cssVar("--paper-card")}" stroke="${C.slate}" stroke-width="1.6"/>`;
      sB += `<circle cx="${x1.toFixed(1)}" cy="${y.toFixed(1)}" r="4.0" fill="${col}"/>`;
      sB += `<text x="${(pBLeft + pBWidth + 8).toFixed(1)}" y="${(y + 3.5).toFixed(1)}" class="svg-tick" style="fill:${C.teal};font-weight:700">+${delta}pp</text>`;
      sB += `</g>`;
    });

    // Panel c: Cohort Summary Strip (right column below Panel b)
    const pCTop = pBTop + pBHeight + 52;
    const cohorts = [
      { label: t("waveKnown") + " (13)", pct: 99.69, sub: "7,303 / 7,326", col: C.crimson },
      { label: t("waveW1") + " (8 Java)", pct: 99.40, sub: "3,155 / 3,174", col: C.blue },
      { label: t("waveW2") + " (3)", pct: 99.94, sub: "1,607 / 1,608 (hppc 99.9%)", col: C.indigo },
      { label: t("waveW3") + " (4)", pct: 100.0, sub: "780 / 780 (both modes)", col: C.teal },
      { label: (lang() === "zh" ? "全部纯 Java" : "All Pure-Java") + " (28)", pct: 99.67, sub: "12,845 / 12,888 (98.62% Prec)", col: C.ink }
    ];
    let sC = `<text x="600" y="${pCTop - 14}" class="svg-panel-label">c</text>`;
    sC += `<text x="618" y="${pCTop - 14}" class="svg-title">${t("fig2PanelC")}</text>`;
    const cRowH = 34;
    cohorts.forEach(function (c, i) {
      const y = pCTop + i * cRowH;
      sC += `<text x="604" y="${y + 11}" class="svg-axis-label">${c.label}</text>`;
      sC += `<text x="992" y="${y + 11}" text-anchor="end" class="svg-val" style="fill:${c.col}">${c.pct.toFixed(2)}%  <tspan class="svg-sub">(${c.sub})</tspan></text>`;
      sC += `<rect x="604" y="${y + 16}" width="388" height="6" rx="1" fill="${C.faint}"/>`;
      sC += `<rect x="604" y="${y + 16}" width="${Math.max(12, ((c.pct - 95) / 5) * 388).toFixed(1)}" height="6" rx="1" fill="${c.col}"/>`;
    });

    const svgH = Math.max(pABottom + 10, pCTop + cohorts.length * cRowH + 14);
    el.innerHTML = `<svg viewBox="0 0 1000 ${svgH}" role="img" aria-label="Multi-wave JAR recompilation benchmark">
      <text x="4" y="16" class="svg-panel-label">a</text>
      <text x="22" y="16" class="svg-title">${t("fig2PanelA")}</text>
      ${sA}
      <line x1="588" y1="8" x2="588" y2="${svgH - 8}" stroke="${C.light}" stroke-width="1"/>
      ${sB}
      ${sC}
    </svg>`;
    bindInteractive(el, tips);
  }

  // ---------------------------------------------------------------------------
  // 5. FIGURE 3: Head-to-Head vs Vineflower 1.10.1 & CFR 0.152
  // ---------------------------------------------------------------------------
  function renderFig3() {
    const el = document.getElementById("fig-h2h");
    if (!el) return;
    const C = {
      ink: cssVar("--ink"), ink2: cssVar("--ink-2"), ink3: cssVar("--ink-3"),
      rule: cssVar("--rule-mid"), light: cssVar("--rule-light"), faint: cssVar("--rule-faint"),
      crimson: cssVar("--crimson"), blue: cssVar("--cerulean"), slate: cssVar("--slate")
    };

    const rowH = 34;
    const topM = 40;
    const pALeft = 114, pAWidth = 350;
    const pBLeft = 566, pBWidth = 326;
    const h = topM + HEAD_TO_HEAD.length * rowH + 30;
    const tips = {};

    const scaleA = function (v) { return pALeft + (v / 100) * pAWidth; };
    const scaleB = function (v) { return pBLeft + (Math.min(v, 160) / 160) * pBWidth; };

    let out = "";
    // Panel a headers & grid
    out += `<text x="4" y="16" class="svg-panel-label">a</text>`;
    out += `<text x="22" y="16" class="svg-title">${t("fig3PanelA")}</text>`;
    for (const tk of [0, 25, 50, 75, 100]) {
      const x = scaleA(tk);
      out += `<line x1="${x.toFixed(1)}" y1="${topM - 4}" x2="${x.toFixed(1)}" y2="${h - 26}" stroke="${tk === 100 ? C.rule : C.faint}" stroke-width="0.9"/>`;
      out += `<text x="${x.toFixed(1)}" y="${h - 11}" text-anchor="middle" class="svg-tick">${tk}%</text>`;
    }
    out += `<line x1="${pALeft}" y1="${h - 26}" x2="${pALeft + pAWidth}" y2="${h - 26}" stroke="${C.ink2}" stroke-width="1"/>`;
    out += `<line x1="${pALeft}" y1="${topM - 4}" x2="${pALeft}" y2="${h - 26}" stroke="${C.ink2}" stroke-width="1"/>`;

    // Panel b headers & grid (per-JAR defects; TOTAL row noted separately)
    out += `<text x="524" y="16" class="svg-panel-label">b</text>`;
    out += `<text x="542" y="16" class="svg-title">${t("fig3PanelB")}</text>`;
    for (const tk of [0, 40, 80, 120, 160]) {
      const x = scaleB(tk);
      out += `<line x1="${x.toFixed(1)}" y1="${topM - 4}" x2="${x.toFixed(1)}" y2="${h - 26 - rowH}" stroke="${C.faint}" stroke-width="0.9"/>`;
      out += `<text x="${x.toFixed(1)}" y="${h - 11 - rowH}" text-anchor="middle" class="svg-tick">${tk}</text>`;
    }
    out += `<line x1="${pBLeft}" y1="${h - 26 - rowH}" x2="${pBLeft + pBWidth}" y2="${h - 26 - rowH}" stroke="${C.ink2}" stroke-width="1"/>`;
    out += `<line x1="${pBLeft}" y1="${topM - 4}" x2="${pBLeft}" y2="${h - 26 - rowH}" stroke="${C.ink2}" stroke-width="1"/>`;

    HEAD_TO_HEAD.forEach(function (d, i) {
      const y0 = topM + i * rowH;
      const tipId = "f3_" + i;
      tips[tipId] = {
        title: d.name + " (" + fmtInt(d.classes) + " classes)",
        rows: [
          [t("tipOuter"), fmtInt(d.outer)],
          [t("tipJJ"), d.jjDef + "/" + d.outer + " (" + d.jjPct.toFixed(1) + "%)"],
          [t("tipVF"), d.vfDef + "/" + d.vfOuter + " (" + d.vfPct.toFixed(1) + "%)"],
          [t("tipCFR"), d.cfrDef + "/" + d.cfrOuter + " (" + d.cfrPct.toFixed(1) + "%)"]
        ]
      };
      if (d.isTotal) {
        out += `<line x1="4" y1="${y0 - 2}" x2="994" y2="${y0 - 2}" stroke="${C.rule}" stroke-width="1.1"/>`;
      }
      out += `<g class="svg-interactive" data-tip-id="${tipId}">`;
      out += `<rect class="hover-bg" x="4" y="${y0}" width="990" height="${rowH - 2}" fill="transparent"/>`;
      out += `<text x="${pALeft - 8}" y="${y0 + 19}" text-anchor="end" class="svg-row-label" style="font-weight:${d.isTotal ? 700 : 500}">${d.name}</text>`;

      // Panel a: 3 slim grouped bars
      const bh = 7;
      out += `<rect x="${pALeft}" y="${y0 + 4}" width="${(scaleA(d.jjPct) - pALeft).toFixed(1)}" height="${bh}" fill="${C.crimson}"/>`;
      out += `<rect x="${pALeft}" y="${y0 + 12}" width="${(scaleA(d.vfPct) - pALeft).toFixed(1)}" height="${bh}" fill="${C.blue}" fill-opacity="0.85"/>`;
      out += `<rect x="${pALeft}" y="${y0 + 20}" width="${(scaleA(d.cfrPct) - pALeft).toFixed(1)}" height="${bh}" fill="${C.slate}" fill-opacity="0.72"/>`;
      out += `<text x="${(pALeft + pAWidth + 6).toFixed(1)}" y="${y0 + 11}" class="svg-tick" style="fill:${C.crimson};font-weight:700">${d.jjPct.toFixed(0)}%</text>`;
      out += `<text x="${(pALeft + pAWidth + 6).toFixed(1)}" y="${y0 + 20}" class="svg-tick" style="fill:${C.blue}">${d.vfPct.toFixed(1)}%</text>`;
      out += `<text x="${(pALeft + pAWidth + 6).toFixed(1)}" y="${y0 + 29}" class="svg-tick" style="fill:${C.slate}">${d.cfrPct.toFixed(1)}%</text>`;

      // Panel b: defect count bars (for individual JARs; summary callout for TOTAL)
      if (!d.isTotal) {
        out += `<circle cx="${pBLeft}" cy="${y0 + 8}" r="3.4" fill="${C.crimson}"/>`;
        out += `<rect x="${pBLeft}" y="${y0 + 13}" width="${Math.max(2, scaleB(d.vfDef) - pBLeft).toFixed(1)}" height="6.5" fill="${C.blue}" fill-opacity="0.85"/>`;
        out += `<rect x="${pBLeft}" y="${y0 + 21}" width="${Math.max(2, scaleB(d.cfrDef) - pBLeft).toFixed(1)}" height="6.5" fill="${C.slate}" fill-opacity="0.72"/>`;
        out += `<text x="${(scaleB(d.cfrDef) + 8).toFixed(1)}" y="${y0 + 26}" class="svg-tick">${d.jjDef} / ${d.vfDef} / ${d.cfrDef}</text>`;
      } else {
        out += `<rect x="${pBLeft}" y="${y0 + 5}" width="424" height="24" rx="2" fill="${cssVar("--paper-alt")}" stroke="${C.light}"/>`;
        out += `<text x="${pBLeft + 10}" y="${y0 + 21}" class="svg-val">TOTAL: <tspan fill="${C.crimson}">0</tspan> vs <tspan fill="${C.blue}">208</tspan> (Vineflower) vs <tspan fill="${C.slate}">456</tspan> (CFR)</text>`;
      }
      out += `</g>`;
    });

    el.innerHTML = `<svg viewBox="0 0 1000 ${h}" role="img" aria-label="Head to head comparison vs Vineflower and CFR">${out}</svg>`;
    bindInteractive(el, tips);
  }

  // ---------------------------------------------------------------------------
  // 6. FIGURE 4: 15-Library Differential Runtime Equivalence Oracle
  // ---------------------------------------------------------------------------
  function renderFig4() {
    const el = document.getElementById("fig-oracle");
    if (!el) return;
    const C = {
      ink: cssVar("--ink"), ink2: cssVar("--ink-2"), ink3: cssVar("--ink-3"),
      rule: cssVar("--rule-mid"), light: cssVar("--rule-light"), faint: cssVar("--rule-faint"),
      blue: cssVar("--cerulean"), teal: cssVar("--teal"), ochre: cssVar("--ochre"), crimson: cssVar("--crimson")
    };
    const rowH = 22.5;
    const topM = 36, leftM = 186, plotW = 460;
    const h = topM + RUNTIME_ORACLE.length * rowH + 32;
    const maxCls = 190;
    const scaleX = function (v) { return leftM + (v / maxCls) * plotW; };
    const tips = {};
    let out = `<text x="4" y="16" class="svg-panel-label">a</text>`;
    out += `<text x="22" y="16" class="svg-title">${t("fig4PanelA")}</text>`;

    for (const tk of [0, 50, 100, 150]) {
      const x = scaleX(tk);
      out += `<line x1="${x.toFixed(1)}" y1="${topM - 4}" x2="${x.toFixed(1)}" y2="${h - 28}" stroke="${C.faint}" stroke-width="0.9"/>`;
      out += `<text x="${x.toFixed(1)}" y="${h - 12}" text-anchor="middle" class="svg-tick">${tk}</text>`;
    }
    out += `<line x1="${leftM}" y1="${h - 28}" x2="${leftM + plotW}" y2="${h - 28}" stroke="${C.ink2}" stroke-width="1"/>`;
    out += `<line x1="${leftM}" y1="${topM - 4}" x2="${leftM}" y2="${h - 28}" stroke="${C.ink2}" stroke-width="1"/>`;

    RUNTIME_ORACLE.forEach(function (d, i) {
      const y = topM + i * rowH;
      const wReb = scaleX(d.rebuilt) - leftM;
      const wOrig = scaleX(d.rebuilt + d.orig) - scaleX(d.rebuilt);
      const tipId = "f4_" + i;
      tips[tipId] = {
        title: d.name,
        rows: [
          [t("tipSplit"), waveLabel(d.wave)],
          [t("tipRebuilt"), fmtInt(d.rebuilt)],
          [t("tipOrig"), fmtInt(d.orig)],
          [t("tipMode"), d.orig === 0 ? t("rebuiltOnly") : t("fallback")],
          [t("tipBytes"), d.lines + " lines / " + fmtInt(d.bytes) + " B"]
        ]
      };
      out += `<g class="svg-interactive" data-tip-id="${tipId}">`;
      out += `<rect class="hover-bg" x="4" y="${y}" width="992" height="${rowH}" fill="transparent"/>`;
      out += `<text x="${leftM - 8}" y="${y + 15}" text-anchor="end" class="svg-row-label">${d.name}</text>`;
      out += `<rect x="${leftM}" y="${y + 5}" width="${wReb.toFixed(1)}" height="12" rx="1.5" fill="${C.blue}"/>`;
      if (d.orig > 0) {
        out += `<rect x="${(leftM + wReb).toFixed(1)}" y="${y + 5}" width="${wOrig.toFixed(1)}" height="12" rx="1.5" fill="${C.ochre}"/>`;
      }
      const xEnd = leftM + wReb + wOrig + 8;
      const clsTxt = d.orig === 0 ? `${d.rebuilt} / 0` : `${d.rebuilt} / ${d.orig}`;
      out += `<text x="${xEnd.toFixed(1)}" y="${y + 15}" class="svg-tick">${clsTxt}  <tspan fill="${C.ink3}">(${fmtInt(d.bytes)} B)</tspan></text>`;
      // Status badge on right
      out += `<text x="990" y="${y + 15}" text-anchor="end" class="svg-tick" style="fill:${C.teal};font-weight:700">✓ ${t("identical")}</text>`;
      if (d.bugCaught) {
        out += `<rect x="768" y="${y + 3}" width="118" height="16" rx="2" fill="${cssVar("--crimson-soft")}" stroke="${C.crimson}" stroke-width="0.7"/>`;
        out += `<text x="827" y="${y + 14.5}" text-anchor="middle" class="svg-tick" style="fill:${C.crimson};font-size:9.2px;font-weight:700">${t("bugTag")}</text>`;
      }
      out += `</g>`;
    });

    el.innerHTML = `<svg viewBox="0 0 1000 ${h}" role="img" aria-label="15-library differential runtime equivalence oracle">${out}</svg>`;
    bindInteractive(el, tips);
  }

  // ---------------------------------------------------------------------------
  // 7. FIGURE 5: Production Android APKs (11 Apps, 91,386 Classes)
  // ---------------------------------------------------------------------------
  function renderFig5() {
    const el = document.getElementById("fig-apks");
    if (!el) return;
    const C = {
      ink: cssVar("--ink"), ink2: cssVar("--ink-2"), ink3: cssVar("--ink-3"),
      rule: cssVar("--rule-mid"), light: cssVar("--rule-light"), faint: cssVar("--rule-faint"),
      crimson: cssVar("--crimson"), blue: cssVar("--cerulean"), teal: cssVar("--teal"), ochre: cssVar("--ochre")
    };
    const rowH = 25, topM = 38, leftM = 186, plotW = 308;
    const h = topM + APKS.length * rowH + 34;
    const scaleX = function (v) { return leftM + ((Math.max(60, v) - 60) / 40) * plotW; };
    const tips = {};
    let out = `<text x="4" y="16" class="svg-panel-label">a</text>`;
    out += `<text x="22" y="16" class="svg-title">${t("fig5PanelA")}</text>`;

    for (const tk of [60, 70, 80, 90, 100]) {
      const x = scaleX(tk);
      out += `<line x1="${x.toFixed(1)}" y1="${topM - 4}" x2="${x.toFixed(1)}" y2="${h - 28}" stroke="${C.faint}" stroke-width="0.9"/>`;
      out += `<text x="${x.toFixed(1)}" y="${h - 12}" text-anchor="middle" class="svg-tick">${tk}%</text>`;
    }
    // Overall mean vertical dashed line (84.7%)
    const xMean = scaleX(84.7);
    out += `<line x1="${xMean.toFixed(1)}" y1="${topM - 6}" x2="${xMean.toFixed(1)}" y2="${h - 28}" stroke="${C.crimson}" stroke-width="1.2" stroke-dasharray="3 3"/>`;
    out += `<text x="${(xMean + 4).toFixed(1)}" y="${topM - 8}" class="svg-tick" style="fill:${C.crimson};font-weight:700">${t("overall")} 84.7%</text>`;
    out += `<line x1="${leftM}" y1="${h - 28}" x2="${leftM + plotW}" y2="${h - 28}" stroke="${C.ink2}" stroke-width="1"/>`;
    out += `<line x1="${leftM}" y1="${topM - 4}" x2="${leftM}" y2="${h - 28}" stroke="${C.ink2}" stroke-width="1"/>`;

    APKS.forEach(function (d, i) {
      const y = topM + i * rowH;
      const bw = scaleX(d.pct) - leftM;
      const col = d.unseen ? C.teal : C.blue;
      const tipId = "f5_" + i;
      tips[tipId] = {
        title: d.name,
        rows: [
          [t("tipSplit"), d.unseen ? t("unseenTag") : (lang() === "zh" ? "已知" : "Known")],
          [t("tipDex"), d.dex],
          [t("tipCls"), fmtInt(d.classes)],
          ["DEX stubs / VerifyError", "0 / 0"],
          [t("tipStubs"), fmtInt(d.stubs)],
          [t("tipLower"), d.pct.toFixed(1) + "%"]
        ]
      };
      out += `<g class="svg-interactive" data-tip-id="${tipId}">`;
      out += `<rect class="hover-bg" x="4" y="${y}" width="596" height="${rowH}" fill="transparent"/>`;
      out += `<text x="${leftM - 8}" y="${y + 16}" text-anchor="end" class="svg-row-label">${d.name.replace(/\.apk$/, "")}</text>`;
      out += `<rect x="${leftM}" y="${y + 6}" width="${bw.toFixed(1)}" height="12" rx="1.5" fill="${col}" fill-opacity="0.86"/>`;
      out += `<text x="${(leftM + bw + 6).toFixed(1)}" y="${y + 16}" class="svg-tick" style="fill:${col};font-weight:700">${d.pct.toFixed(1)}%</text>`;
      out += `<text x="598" y="${y + 16}" text-anchor="end" class="svg-sub">${fmtInt(d.classes)} cls</text>`;
      out += `</g>`;
    });

    // Panel b: 3-Stage Reliability Funnel (right side)
    const bx = 628, bw = 364;
    out += `<line x1="612" y1="8" x2="612" y2="${h - 8}" stroke="${C.light}" stroke-width="1"/>`;
    out += `<text x="${bx}" y="16" class="svg-panel-label">b</text>`;
    out += `<text x="${bx + 18}" y="16" class="svg-title">${t("fig5PanelB")}</text>`;

    const stages = [
      {
        title: t("stageA"), pct: 100, col: C.teal, bg: cssVar("--teal-soft"),
        m1: "91,386 / 91,386 (100.0%)",
        m2: lang() === "zh" ? "0 类壳 · 0 DEX 方法桩 · 0 JVM VerifyError" : "0 class shells · 0 DEX stubs · 0 JVM VerifyError"
      },
      {
        title: t("stageB"), pct: 100, col: C.blue, bg: cssVar("--cerulean-soft"),
        m1: "91,386 .java · 0 syntax errors · 0 OOM",
        m2: lang() === "zh" ? "0 回退 · COW SSA（NewPipe 1.28 GiB · 72.7s）" : "0 fallbacks · COW SSA (NewPipe 1.28 GiB · 72.7s)"
      },
      {
        title: t("stageC"), pct: 84.7, col: C.crimson, bg: cssVar("--crimson-soft"),
        m1: "77,384 / 91,386 (≥ 84.7% · 0 patches)",
        m2: lang() === "zh" ? "0 文本补丁幻影下界（Magisk 96.7% · 纯 Prec 73.8%）" : "Zero-patch phantom lower bound (Magisk 96.7% · Prec 73.8%)"
      }
    ];
    stages.forEach(function (st, i) {
      const sy = 44 + i * 96;
      out += `<rect x="${bx}" y="${sy}" width="${bw}" height="78" rx="3" fill="${st.bg}" stroke="${st.col}" stroke-width="1.1"/>`;
      out += `<text x="${bx + 12}" y="${sy + 20}" class="svg-axis-label" style="fill:${st.col}">${st.title}</text>`;
      out += `<text x="${bx + 12}" y="${sy + 40}" class="svg-val" style="font-size:12.5px">${st.m1}</text>`;
      out += `<text x="${bx + 12}" y="${sy + 57}" class="svg-sub">${st.m2}</text>`;
      out += `<rect x="${bx + 12}" y="${sy + 65}" width="${bw - 24}" height="5" rx="1" fill="${cssVar("--paper-card")}"/>`;
      out += `<rect x="${bx + 12}" y="${sy + 65}" width="${((st.pct / 100) * (bw - 24)).toFixed(1)}" height="5" rx="1" fill="${st.col}"/>`;
      if (i < 2) {
        out += `<text x="${bx + bw / 2}" y="${sy + 92}" text-anchor="middle" class="svg-tick">↓</text>`;
      }
    });

    el.innerHTML = `<svg viewBox="0 0 1000 ${h}" role="img" aria-label="Production Android APK evaluation across 91,386 classes">${out}</svg>`;
    bindInteractive(el, tips);
  }

  // ---------------------------------------------------------------------------
  // 7b. FIGURE 6 (v1.4.4): Head-to-Head pprof/Streaming Speedups & Soak
  // ---------------------------------------------------------------------------
  function renderFigIndustrial() {
    const el = document.getElementById("fig-industrial");
    if (!el) return;
    const isZh = lang() === "zh";
    const C = {
      ink: cssVar("--ink"), ink2: cssVar("--ink-2"), ink3: cssVar("--ink-3"),
      rule: cssVar("--rule-mid"), light: cssVar("--rule-light"), faint: cssVar("--rule-faint"),
      crimson: cssVar("--crimson"), blue: cssVar("--cerulean"), teal: cssVar("--teal"),
      ochre: cssVar("--ochre"), paper: cssVar("--paper-card"), alt: cssVar("--paper-alt")
    };

    const rowH = 30, topM = 40, leftM = 176, plotW = 286;
    const h = topM + V13_SPEEDUPS.length * rowH + 38;
    const maxSpd = 7.2;
    const scaleX = function (v) { return leftM + (Math.min(maxSpd, v) / maxSpd) * plotW; };
    const tips = {};

    let out = `<text x="4" y="16" class="svg-panel-label">a</text>`;
    out += `<text x="22" y="16" class="svg-title">${t("fig6IndPanelA")}</text>`;

    for (const tk of [1, 2, 3, 4, 5, 6, 7]) {
      const x = scaleX(tk);
      out += `<line x1="${x.toFixed(1)}" y1="${topM - 4}" x2="${x.toFixed(1)}" y2="${h - 28}" stroke="${tk === 1 ? C.rule : C.faint}" stroke-width="${tk === 1 ? 1.1 : 0.85}" ${tk === 1 ? 'stroke-dasharray="3 2"' : ""}/>`;
      out += `<text x="${x.toFixed(1)}" y="${h - 12}" text-anchor="middle" class="svg-tick">${tk}×</text>`;
    }
    out += `<line x1="${leftM}" y1="${h - 28}" x2="${leftM + plotW}" y2="${h - 28}" stroke="${C.ink2}" stroke-width="1"/>`;
    out += `<line x1="${leftM}" y1="${topM - 4}" x2="${leftM}" y2="${h - 28}" stroke="${C.ink2}" stroke-width="1"/>`;

    V13_SPEEDUPS.forEach(function (d, i) {
      const y = topM + i * rowH;
      const bw = scaleX(d.speedup) - leftM;
      const col = d.kind === "dex2jar" ? C.blue : C.crimson;
      const tipId = "f6ind_" + i;
      tips[tipId] = {
        title: d.name + " (" + fmtInt(d.classes) + " cls)",
        rows: [
          [isZh ? "基线 → v1.4.4" : "Baseline → v1.4.4", d.base.toFixed(2) + "s → " + d.opt.toFixed(2) + "s (" + d.speedup.toFixed(2) + "×)"],
          [isZh ? "内存分配 / 指标" : "Alloc / Metric", d.alloc],
          [isZh ? "核心优化" : "Key Optimization", d.note]
        ]
      };
      out += `<g class="svg-interactive" data-tip-id="${tipId}">`;
      out += `<rect class="hover-bg" x="4" y="${y}" width="584" height="${rowH}" fill="transparent"/>`;
      out += `<text x="${leftM - 8}" y="${y + 18}" text-anchor="end" class="svg-row-label">${d.name}</text>`;
      out += `<rect x="${leftM}" y="${y + 6}" width="${bw.toFixed(1)}" height="14" rx="1.5" fill="${col}" fill-opacity="0.86"/>`;
      out += `<text x="${(leftM + bw + 6).toFixed(1)}" y="${y + 17.5}" class="svg-tick" style="fill:${col};font-weight:700">${d.speedup.toFixed(2)}× <tspan fill="${C.ink3}" font-weight="400">(${d.base.toFixed(1)}s→${d.opt.toFixed(1)}s)</tspan></text>`;
      out += `</g>`;
    });

    // Panel b: 200-Cycle Single-Process Production Soak Curve (right side)
    const bx = 616;
    out += `<line x1="600" y1="8" x2="600" y2="${h - 8}" stroke="${C.light}" stroke-width="1"/>`;
    out += `<text x="${bx}" y="16" class="svg-panel-label">b</text>`;
    out += `<text x="${bx + 18}" y="16" class="svg-title">${t("fig6IndPanelB")}</text>`;

    const pLeft = 656, pTop = 44, pW = 330, pH = 148;
    const sX = function (c) { return pLeft + (c / 200) * pW; };
    const sY = function (mb) { return pTop + pH - (mb / 30) * pH; };

    // Shaded concurrent zone (cycles 120..200)
    const x120 = sX(120);
    out += `<rect x="${x120.toFixed(1)}" y="${pTop}" width="${(pLeft + pW - x120).toFixed(1)}" height="${pH}" fill="${cssVar("--teal-soft")}"/>`;
    out += `<text x="${((x120 + pLeft + pW) / 2).toFixed(1)}" y="${pTop + 14}" text-anchor="middle" class="svg-sub" style="fill:${C.teal};font-weight:600">${isZh ? "4 并发重压 (120→200)" : "4-Way Concurrent (120→200)"}</text>`;

    for (const tk of [0, 10, 20, 30]) {
      const y = sY(tk);
      out += `<line x1="${pLeft}" y1="${y.toFixed(1)}" x2="${pLeft + pW}" y2="${y.toFixed(1)}" stroke="${C.faint}" stroke-width="0.9"/>`;
      out += `<text x="${pLeft - 6}" y="${(y + 3.5).toFixed(1)}" text-anchor="end" class="svg-tick">${tk} MiB</text>`;
    }
    for (const cx of [0, 40, 80, 120, 160, 200]) {
      const x = sX(cx);
      out += `<text x="${x.toFixed(1)}" y="${pTop + pH + 15}" text-anchor="middle" class="svg-tick">${cx}</text>`;
    }
    out += `<line x1="${pLeft}" y1="${pTop + pH}" x2="${pLeft + pW}" y2="${pTop + pH}" stroke="${C.ink2}" stroke-width="1"/>`;
    out += `<line x1="${pLeft}" y1="${pTop}" x2="${pLeft}" y2="${pTop + pH}" stroke="${C.ink2}" stroke-width="1"/>`;

    // Area + line for SOAK_200 post-GC HeapAlloc
    const pts = SOAK_200.map(function (p) { return sX(p.cycle).toFixed(1) + "," + sY(p.heap).toFixed(1); });
    const areaPts = `${pLeft},${pTop + pH} ` + pts.join(" ") + ` ${sX(200).toFixed(1)},${pTop + pH}`;
    out += `<polygon points="${areaPts}" fill="${C.teal}" fill-opacity="0.14"/>`;
    out += `<polyline points="${pts.join(" ")}" fill="none" stroke="${C.teal}" stroke-width="2.2"/>`;

    SOAK_200.forEach(function (p, i) {
      const x = sX(p.cycle), y = sY(p.heap);
      const tipId = "f6soak_" + i;
      tips[tipId] = {
        title: (isZh ? "长稳检查点 · 第 " + p.cycle + " / 200 轮" : "Soak Checkpoint · Cycle " + p.cycle + " / 200"),
        rows: [
          ["Post-GC HeapAlloc", p.heap.toFixed(1) + " MiB"],
          ["Post-GC HeapInuse", p.inuse.toFixed(1) + " MiB"],
          [isZh ? "协程 / 临时泄漏 / 错误" : "Goroutines / Leaks / Err", "1 / 0 / 0"]
        ]
      };
      out += `<g class="svg-interactive" data-tip-id="${tipId}">`;
      out += `<circle cx="${x.toFixed(1)}" cy="${y.toFixed(1)}" r="4.2" fill="${C.teal}" stroke="${C.paper}" stroke-width="1.3"/>`;
      out += `</g>`;
    });
    out += `<text x="${(sX(200) - 4).toFixed(1)}" y="${(sY(14.8) - 9).toFixed(1)}" text-anchor="end" class="svg-tick" style="fill:${C.teal};font-weight:700">14.8 MiB (+0.0 MiB flat)</text>`;

    // Compact industrial telemetry cards below soak curve
    const cardY = pTop + pH + 30;
    const cards = [
      { title: isZh ? "Stage B 常量池 Slab + RSS 重构 (v1.4.4)" : "Stage B CP Slab + RSS Overhaul (v1.4.4)", val: isZh ? "对象分配 -48.1% · APK 提速 -21.9% · TwidereX RSS -71.7%" : "Heap objs -48.1% · APK time -21.9% · TwidereX RSS -71.7%", col: C.crimson },
      { title: isZh ? "Stage A 流式重构 (myexpenses 11-DEX)" : "Stage A Streaming Overhaul (11-DEX)", val: isZh ? "峰值 RSS -54.9% (436 MB) · 分配 -78.9% · cmp==0" : "Peak RSS -54.9% (436 MB) · Allocs -78.9% · cmp==0", col: C.blue }
    ];
    cards.forEach(function (c, i) {
      const cy = cardY + i * 48;
      out += `<rect x="${bx}" y="${cy}" width="374" height="40" rx="3" fill="${C.alt}" stroke="${c.col}" stroke-width="1"/>`;
      out += `<text x="${bx + 10}" y="${cy + 16}" class="svg-axis-label" style="fill:${c.col}">${c.title}</text>`;
      out += `<text x="${bx + 10}" y="${cy + 32}" class="svg-sub">${c.val}</text>`;
    });

    el.innerHTML = `<svg viewBox="0 0 1000 ${h}" role="img" aria-label="v1.4.4 pprof speedups, constantPoolArena slab, Stage A/B RSS overhaul, and 200-cycle production soak profile">${out}</svg>`;
    bindInteractive(el, tips);
  }

  // ---------------------------------------------------------------------------
  // 8. FIGURE 7: Single-Thread Decompilation Throughput
  // ---------------------------------------------------------------------------
  function renderFig6() {
    const el = document.getElementById("fig-throughput");
    if (!el) return;
    const C = {
      ink: cssVar("--ink"), ink2: cssVar("--ink-2"), ink3: cssVar("--ink-3"),
      rule: cssVar("--rule-mid"), light: cssVar("--rule-light"), faint: cssVar("--rule-faint"),
      crimson: cssVar("--crimson"), blue: cssVar("--cerulean"), ochre: cssVar("--ochre")
    };
    const leftM = 128, topM = 36, plotW = 650, rowH = 26;
    const h = topM + THROUGHPUT.length * rowH + 34;
    const scaleX = function (v) { return leftM + (v / 360) * plotW; };
    const tips = {};
    let out = `<text x="4" y="16" class="svg-panel-label">a</text>`;
    out += `<text x="22" y="16" class="svg-title">${t("fig6PanelA")}</text>`;

    for (const tk of [0, 100, 200, 300, 360]) {
      const x = scaleX(tk);
      out += `<line x1="${x.toFixed(1)}" y1="${topM - 4}" x2="${x.toFixed(1)}" y2="${h - 28}" stroke="${C.faint}" stroke-width="0.9"/>`;
      out += `<text x="${x.toFixed(1)}" y="${h - 12}" text-anchor="middle" class="svg-tick">${tk}</text>`;
    }
    const xOverall = scaleX(115);
    const xExcl = scaleX(268);
    out += `<line x1="${xOverall.toFixed(1)}" y1="${topM - 6}" x2="${xOverall.toFixed(1)}" y2="${h - 28}" stroke="${C.ochre}" stroke-width="1.2" stroke-dasharray="3 3"/>`;
    out += `<text x="${(xOverall + 4).toFixed(1)}" y="${topM - 8}" class="svg-tick" style="fill:${C.ochre};font-weight:700">${t("overall")}: 115 cls/s</text>`;
    out += `<line x1="${xExcl.toFixed(1)}" y1="${topM - 6}" x2="${xExcl.toFixed(1)}" y2="${h - 28}" stroke="${C.blue}" stroke-width="1.2" stroke-dasharray="3 3"/>`;
    out += `<text x="${(xExcl + 4).toFixed(1)}" y="${topM - 8}" class="svg-tick" style="fill:${C.blue};font-weight:700">${t("exclOutlier")}: ~268 cls/s</text>`;
    out += `<line x1="${leftM}" y1="${h - 28}" x2="${leftM + plotW}" y2="${h - 28}" stroke="${C.ink2}" stroke-width="1"/>`;
    out += `<line x1="${leftM}" y1="${topM - 4}" x2="${leftM}" y2="${h - 28}" stroke="${C.ink2}" stroke-width="1"/>`;

    THROUGHPUT.forEach(function (d, i) {
      const y = topM + i * rowH;
      const bw = scaleX(d.cps) - leftM;
      const col = d.outlier ? C.ochre : C.crimson;
      const tipId = "f6_" + i;
      tips[tipId] = {
        title: d.name,
        rows: [
          [t("tipCls"), fmtInt(d.classes)],
          [t("tipSec"), d.sec.toFixed(2) + " s"],
          [t("tipCps"), d.cps + " classes/s"]
        ]
      };
      out += `<g class="svg-interactive" data-tip-id="${tipId}">`;
      out += `<rect class="hover-bg" x="4" y="${y}" width="992" height="${rowH}" fill="transparent"/>`;
      out += `<text x="${leftM - 8}" y="${y + 17}" text-anchor="end" class="svg-row-label">${d.name}</text>`;
      out += `<rect x="${leftM}" y="${y + 6}" width="${bw.toFixed(1)}" height="13" rx="1.5" fill="${col}" fill-opacity="0.86"/>`;
      out += `<text x="${(leftM + bw + 8).toFixed(1)}" y="${y + 17}" class="svg-tick" style="fill:${col};font-weight:700">${d.cps} cls/s <tspan fill="${C.ink3}" font-weight="400">(${d.classes} cls · ${d.sec.toFixed(2)}s)${d.outlier ? " — " + t("outlierNote") : ""}</tspan></text>`;
      out += `</g>`;
    });

    el.innerHTML = `<svg viewBox="0 0 1000 ${h}" role="img" aria-label="Single-thread end-to-end decompile throughput">${out}</svg>`;
    bindInteractive(el, tips);
  }

  // ---------------------------------------------------------------------------
  // 9. Auto-rendered LaTeX booktabs Raw Data Tables
  // ---------------------------------------------------------------------------
  function renderTables() {
    const isZh = lang() === "zh";

    // Table 1: All 29 JARs (v1.2.0 GA Dual-Mode)
    const tJars = document.getElementById("tbl-jars-body");
    if (tJars) {
      let html = "";
      JARS_V1.forEach(function (d) {
        const cls = d.wave === "known" ? "wave-known" : d.wave === "w1" ? "wave-w1" : d.wave === "w2" ? "wave-w2" : d.wave === "w3" ? "wave-w3" : "wave-kotlin";
        html += `<tr>
          <td><code>${d.name}</code> <span class="wave-badge ${cls}">${waveLabel(d.wave)}</span></td>
          <td>${d.java}</td>
          <td class="num-col col-hi">${fmtInt(d.clean)} / ${fmtInt(d.total)}</td>
          <td class="num-col">${d.prec.toFixed(2)}%</td>
          <td class="num-col ${d.v100 === 100 ? "col-ok" : ""}">${d.v100.toFixed(2)}%</td>
          <td class="num-col">${d.errLines}</td>
          <td class="num-col">0</td>
          <td class="num-col">${d.stubs}</td>
          <td class="num-col col-ok">${fmtInt(d.verOk)} / 0</td>
        </tr>`;
      });
      html += `<tr class="row-subtotal">
        <td colspan="2">${isZh ? "28 个纯 Java JAR 合计" : "All 28 Pure-Java JARs"}</td>
        <td class="num-col col-hi">12,845 / 12,888</td>
        <td class="num-col">98.62%</td>
        <td class="num-col col-ok">99.67%</td>
        <td class="num-col">58</td>
        <td class="num-col">0</td>
        <td class="num-col">29</td>
        <td class="num-col col-ok">28 / 28 (0 err)</td>
      </tr>
      <tr class="row-total">
        <td colspan="2">${isZh ? "全部 29 个 JAR 合计（含纯 Kotlin）" : "All 29 JARs Total (incl. Kotlin)"}</td>
        <td class="num-col col-hi">13,453 / 13,755</td>
        <td class="num-col">95.39%</td>
        <td class="num-col">97.80%</td>
        <td class="num-col">588</td>
        <td class="num-col">0</td>
        <td class="num-col">152</td>
        <td class="num-col col-ok">29 / 29 (0 err)</td>
      </tr>`;
      tJars.innerHTML = html;
    }

    // Table 2: Head-to-Head vs CFR & Vineflower
    const tH2H = document.getElementById("tbl-h2h-body");
    if (tH2H) {
      tH2H.innerHTML = HEAD_TO_HEAD.map(function (d) {
        return `<tr class="${d.isTotal ? "row-total" : ""}">
          <td>${d.isTotal ? (isZh ? "合计" : "Total") : "<code>" + d.name + "</code> (" + fmtInt(d.classes) + ")"}</td>
          <td class="num-col col-hi">${d.jjDef}/${fmtInt(d.outer)} (${d.jjPct.toFixed(1)}%)</td>
          <td class="num-col">${d.vfDef}/${fmtInt(d.vfOuter)} (${d.vfPct.toFixed(1)}%)</td>
          <td class="num-col">${d.cfrDef}/${fmtInt(d.cfrOuter)} (${d.cfrPct.toFixed(1)}%)</td>
        </tr>`;
      }).join("");
    }

    // Table 3: 15-library Runtime Oracle
    const tOr = document.getElementById("tbl-oracle-body");
    if (tOr) {
      tOr.innerHTML = RUNTIME_ORACLE.map(function (d) {
        const mode = d.orig === 0 ? `<span class="col-ok">${t("rebuiltOnly")}</span>` : t("fallback");
        return `<tr>
          <td><code>${d.name}</code></td>
          <td>${d.work}</td>
          <td class="num-col">${d.lines} / ${fmtInt(d.bytes)}</td>
          <td class="num-col">${d.rebuilt} / ${d.orig}</td>
          <td>${mode}</td>
          <td class="num-col col-ok">✓ ${t("identical")}</td>
        </tr>`;
      }).join("");
    }

    // Table 4: 11 APKs
    const tApk = document.getElementById("tbl-apks-body");
    if (tApk) {
      let html = APKS.map(function (d) {
        return `<tr>
          <td><code>${d.name}</code>${d.unseen ? ' <span class="wave-badge wave-w3">' + t("unseenTag") + "</span>" : ""}</td>
          <td class="num-col">${d.dex}</td>
          <td class="num-col">${fmtInt(d.classes)}</td>
          <td class="num-col col-ok">0 / 0</td>
          <td class="num-col col-ok">0</td>
          <td class="num-col">${d.stubs}</td>
          <td class="num-col">0</td>
          <td class="num-col col-hi">${d.pct.toFixed(1)}%</td>
        </tr>`;
      }).join("");
      html += `<tr class="row-total">
        <td>${isZh ? "合计 (11 应用)" : "Total (11 APKs)"}</td>
        <td class="num-col">19 (035–039)</td>
        <td class="num-col">91,386</td>
        <td class="num-col col-ok">0 / 0</td>
        <td class="num-col col-ok">0</td>
        <td class="num-col">1,700</td>
        <td class="num-col">0</td>
        <td class="num-col col-hi">84.7%</td>
      </tr>`;
      tApk.innerHTML = html;
    }

    // Table 3b: v1.3–v1.4.4 Unseen Runtime Oracles (+145 unseen incl. 26 Android APK E2E -> 160 / 160 Combined)
    const tOr13 = document.getElementById("tbl-oracle-v13-body");
    if (tOr13) {
      let html = V13_ORACLES.map(function (d) {
        const cls = d.wave === "apk" ? "wave-known" : d.wave === "r22" || d.wave === "r12" || d.wave === "r11" || d.wave === "r10" || d.wave === "r9" ? "wave-w3" : d.wave === "r8" || d.wave === "r6" ? "wave-w2" : "wave-w1";
        const waveTxt = d.wave === "apk" ? "APK E2E" : d.wave === "r30" ? "v1.4.4 R23–30" : d.wave === "r22" ? "v1.4.3 R13–22" : d.wave === "r12" ? "v1.4.1 R12" : d.wave === "r11" ? "v1.4.1 R11" : d.wave === "r10" ? "v1.4 R10" : d.wave === "r9" ? "v1.4 R9" : d.wave === "r8" ? "v1.4 R8" : d.wave === "r6" ? "v1.4 R5–6" : d.wave === "w2" ? "v1.3 W2" : "v1.3–1.4";
        const modeHtml = d.mode === "rebuilt-only" ? `<span class="col-ok">${t("rebuiltOnly")}</span>` : t("fallback");
        return `<tr>
          <td><code>${d.name}</code> <span class="wave-badge ${cls}">${waveTxt}</span></td>
          <td>${d.scope}</td>
          <td class="num-col">${d.out}</td>
          <td>${modeHtml}</td>
          <td class="num-col col-ok">✓ ${t("identical")}</td>
        </tr>`;
      }).join("");
      html += `<tr class="row-total">
        <td colspan="2">${isZh ? "v1.3–v1.4.4 新增 145 组未见预言机含 26 款 APK 端到端（全仓累计 160 / 160）" : "+145 Unseen v1.3–v1.4.4 Oracles incl. 26 APK E2E (160 / 160 Combined)"}</td>
        <td class="num-col">160 / 160</td>
        <td>-Xverify:all -ea</td>
        <td class="num-col col-ok">✓ 100%</td>
      </tr>`;
      tOr13.innerHTML = html;
    }

    // Table 5a: 174 Production APKs Showcase (v1.2–v1.4.4)
    const tProdApk = document.getElementById("tbl-prod-apks-body");
    if (tProdApk) {
      let html = V13_PROD_APKS.map(function (d) {
        const cls = d.wave === "v144" || d.wave === "v143" || d.wave === "v141" || d.wave === "v14" ? "wave-known" : d.wave === "w1" ? "wave-w1" : d.wave === "w2" ? "wave-w2" : "wave-w3";
        const waveTxt = d.wave === "v144" ? "v1.4.4" : d.wave === "v143" ? "v1.4.3" : d.wave === "v141" ? "v1.4.1" : d.wave === "v14" ? "v1.4 LT" : d.wave === "w1" ? "Wave-1" : d.wave === "w2" ? "Wave-2" : "Wave-4";
        return `<tr>
          <td><code>${d.name}</code> <span class="wave-badge ${cls}">${waveTxt}</span></td>
          <td class="num-col">${d.size}</td>
          <td class="num-col">${d.dex}</td>
          <td class="num-col">${fmtInt(d.classes)}</td>
          <td class="num-col col-ok">${d.verify}</td>
          <td>${d.highlight}</td>
        </tr>`;
      }).join("");
      html += `<tr class="row-total">
        <td>${isZh ? "v1.4.4 全量 174 款真实生产 APK 台账合计（含其余 154 款应用）" : "All 174 Verified Production APKs in v1.4.4 Ledger (incl. 154 additional apps)"}</td>
        <td class="num-col">≤ 338.6 MB</td>
        <td class="num-col">≤ 29 DEX</td>
        <td class="num-col col-hi">1.85M+ cls</td>
        <td class="num-col col-ok">0 VerifyErr</td>
        <td>${isZh ? "174 / 174 默认 CLI exit=0 · 26 款 APK 端到端预言机全绿 · CP Slab -21.9% / RSS -71.7%" : "174 / 174 default CLI exit=0 · 26 APK E2E runtime oracles PASS · CP Slab -21.9% / RSS -71.7%"}</td>
      </tr>`;
      tProdApk.innerHTML = html;
    }

    // Table 5b: 446 JARs, 3 AARs & JDK 21 JImage Production Matrix (v1.4.4)
    const tProdJar = document.getElementById("tbl-prod-jars-body");
    if (tProdJar) {
      let html = V13_PROD_JARS.map(function (d) {
        const cls = d.wave === "v144" || d.wave === "v143" || d.wave === "v141" || d.wave === "v14" ? "wave-known" : d.wave === "w1" ? "wave-w1" : d.wave === "w2" ? "wave-w2" : "wave-w3";
        const waveTxt = d.wave === "v144" ? "v1.4.4" : d.wave === "v143" ? "v1.4.3" : d.wave === "v141" ? "v1.4.1" : d.wave === "v14" ? "v1.4 LT" : d.wave === "w1" ? "Wave-1" : d.wave === "w2" ? "Wave-2" : "Wave-4";
        return `<tr>
          <td><code>${d.name}</code> <span class="wave-badge ${cls}">${waveTxt}</span></td>
          <td class="num-col">${d.files}</td>
          <td class="num-col">${d.stubs}</td>
          <td class="num-col col-ok">${d.syn}</td>
          <td>${d.highlight}</td>
        </tr>`;
      }).join("");
      html += `<tr class="row-total">
        <td>${isZh ? "v1.4.4 全量台账：446 JAR + 174 APK + 3 AAR + JImage（624 构件 / 616 家族）" : "Full v1.4.4 Ledger: 446 JARs + 174 APKs + 3 AARs + JImage (624 artifacts / 616 families)"}</td>
        <td class="num-col col-hi">2,733,277</td>
        <td class="num-col">0 panics</td>
        <td class="num-col col-ok">0</td>
        <td>${isZh ? "2,733,277 类/文件零 panic、零 VerifyError、零 ClassFormatError、零语法错" : "2,733,277 verified classes/files · 0 panics · 0 VerifyError · 0 javac synErr"}</td>
      </tr>`;
      tProdJar.innerHTML = html;
    }

    // Table 6: 10 Native Go Fuzzers (11.7M Execs), Audit Hardening & Coverage Uplift
    const tFuzz = document.getElementById("tbl-fuzz-cov-body");
    if (tFuzz) {
      let html = V13_FUZZ_COV.map(function (d) {
        return `<tr>
          <td><code>${d.pkg}</code></td>
          <td><code>${d.target}</code></td>
          <td class="num-col col-hi">${d.execs}</td>
          <td class="num-col col-ok">${d.cov}</td>
          <td>${d.note}</td>
        </tr>`;
      }).join("");
      html += `<tr class="row-total">
        <td colspan="2">${isZh ? "合计：10 个原生 Go Fuzzers + PR #44 深度审计加固 + 覆盖率门禁" : "Total: 10 Native Go Fuzzers + PR #44 Audit Hardening + Coverage Gates"}</td>
        <td class="num-col col-hi">11.7M+ execs</td>
        <td class="num-col col-ok">0 crashes</td>
        <td>${isZh ? "5 项 GitHub Actions CI + -race 全绿 · 0 新增零覆盖函数" : "5/5 GitHub Actions CI + -race green · 0 new zero-covered funcs"}</td>
      </tr>`;
      tFuzz.innerHTML = html;
    }

    // Table 5: Historical 34 JARs (v0.3.0)
    const tHist = document.getElementById("tbl-hist-body");
    if (tHist) {
      let html = HISTORICAL_34.map(function (r) {
        return `<tr><td><code>${r[0]}</code></td><td class="num-col">${fmtInt(r[1])} / ${fmtInt(r[1])}</td><td class="num-col col-ok">100.0%</td><td class="num-col">0</td><td class="num-col">0</td><td class="num-col col-ok">YES</td></tr>`;
      }).join("");
      html += `<tr class="row-total"><td>${isZh ? "合计 (34 库)" : "Total (34 JARs)"}</td><td class="num-col">18,759 / 18,759</td><td class="num-col col-ok">100.0%</td><td class="num-col">0</td><td class="num-col">0</td><td class="num-col col-ok">34 / 34</td></tr>`;
      tHist.innerHTML = html;
    }
  }

  function renderAll() {
    renderFig1();
    renderFig2();
    renderFig3();
    renderFig4();
    renderFig5();
    renderFigIndustrial();
    renderFig6();
    renderTables();
  }

  function bindFigControls() {
    document.querySelectorAll("[data-fig2-wave]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        fig2Wave = btn.getAttribute("data-fig2-wave");
        document.querySelectorAll("[data-fig2-wave]").forEach(function (b) {
          b.setAttribute("aria-pressed", String(b === btn));
        });
        renderFig2();
      });
    });
    document.querySelectorAll("[data-fig2-scale]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        fig2Zoom = btn.getAttribute("data-fig2-scale") === "zoom";
        document.querySelectorAll("[data-fig2-scale]").forEach(function (b) {
          b.setAttribute("aria-pressed", String(b === btn));
        });
        renderFig2();
      });
    });
  }

  document.addEventListener("DOMContentLoaded", function () {
    bindFigControls();
    renderAll();

    // Re-render SVG charts whenever theme or language changes
    const obs = new MutationObserver(function () {
      renderAll();
    });
    obs.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["data-theme", "data-lang"]
    });
  });

  window.JavaJiveCharts = { renderAll: renderAll };
})();
