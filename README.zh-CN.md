<p align="center">
  <img src="assets/hero-zh.png" alt="JavaJive — 纯 Go Java 工具包：反编译、Class 解析、序列化" width="880">
</p>

# JavaJive

[![CI](https://github.com/yaklang/javajive/actions/workflows/ci.yml/badge.svg)](https://github.com/yaklang/javajive/actions/workflows/ci.yml)
[![Pages](https://github.com/yaklang/javajive/actions/workflows/deploy-pages.yml/badge.svg)](https://github.com/yaklang/javajive/actions/workflows/deploy-pages.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/yaklang/javajive.svg)](https://pkg.go.dev/github.com/yaklang/javajive)
[![License: MIT](https://img.shields.io/badge/license-MIT-E23B2E.svg)](LICENSE)

[English](README.md) | **简体中文** | [官网](https://javajive.yaklang.com/)

便携、**纯 Go** 的 Java 工具链——从 [yaklang](https://github.com/yaklang/yaklang)
抽取并裁剪而来，专注四件事：

- **反编译**：`.class`、Java 归档（`.jar` / `.war` / `.ear` / `.aar` / `.par` /
  `.jmod` / `.zip`）与 JDK 运行时镜像（`.jimage` / `$JAVA_HOME/lib/modules`）
  → 可读 Java 源码，包括 WAR/EAR/AAR 与 fat JAR 内的嵌套 JAR。
- **DEX 转换**：原生将 `.dex` / `.apk` / `.apks` / `.xapk` / `.apkm` / `.aab`
  转为确定性 `.jar`，或直接输出可读 Java 源码，无需调用外部 dex2jar 工具。
- **Class 解析**：解析 class 文件结构（常量池、字段、方法、版本、访问标志）。
- **序列化**：以字节级保真解析与重组 Java 序列化（ObjectStream）二进制，并可与 JSON 互转。

为便携与嵌入而设计：

- **纯 Go、单一二进制**：**无需 JDK、无 cgo、无 ANTLR 运行时**、零汇编（`CGO_ENABLED=0`）
  且无历史 `JDEC_*` 全局环境变量开关。可交叉编译到 linux / macOS / windows 的 amd64 与 arm64。
- **一个 import**：统一门面包 `javajive` 以类型化 `DecompileOptions` 聚合四类能力；子包仍可用于高级用法。
- **一流的命令行**：`decompile`、`dex2jar`、`jimage2jar`、`inspect`、`classinfo`、`serial`
  子命令，基于标准库实现。
- **与真实 JDK 交叉测试**：手动 extended oracle 用真实 JDK 编译 `.class` / `.jar` 与
  JDK 序列化字节并验证 JavaJive；required PR CI 保持纯 Go，只消费 SHA-256 固定的
  class/JAR/DEX/JImage 语料（见 [HARNESS-WORKFLOW.md](HARNESS-WORKFLOW.md)）。
- **收敛的依赖图**：`utils` / `codec` / `log` / `go-funk` 被重写为 `internal/` 下最小自包含实现。

## v1.4.4 验证（624 构件 / 273 万+ 类、160/160 预言机含 26 款 APK 端到端、JLS `super.<field>` / ECJ / 构造器恢复与常量池/字节码 Slab 提速）

使用纯 Go `CGO_ENABLED=0` 二进制（`javajive 1.4.4`，OpenJDK 21 + `android-36.jar`）实测，
严格保持**零事后源码文本补丁**（`len(RegisteredSourceRewriteOrder()) == 0`、0 `JDEC_*` 开关、0 `unsafe`、
非测试 `.go` 代码 0 第三方库/应用名特判）。`v1.4.4` 在 `v1.4.3` 基础上完成
**第 23–30 轮连续 8 轮纯 GitHub 长尾盲测收敛**（新增 +109 个全新生产构件 / +54.8 万类，横跨 Java 1.1 `jsr`/`ret` 至 Java 21、
ECJ、Kotlin K2 FIR 2.4、Scala 及 29 款多 DEX R8/Compose 生产 APK）、**JLS §15.11.2 `super.<field>` 隐藏字段与 ECJ/前 Java 6 `try-catch-finally` 恢复**、
**泛型类构造器静态打包辅助方法与顺序无关前向区域证明**，以及**纯 Go 常量池/指令单块 Slab 与 CSR 性能优化**（400 类 APK 堆对象分配直降 `-48.1%`，7.95 万类多 DEX APK 反编译提速 `-21.9%`）。
完整静态台账见 [docs/validation/tested-artifacts.json](docs/validation/tested-artifacts.json)。

| 维度 | 结果（`javajive 1.4.4` —— 默认 CLI，零源码补丁） |
|---|---|
| 1 · 624 个生产实测构件（`2,733,277` 类/文件） | 覆盖 **616 个独立生态家族**共 **624 个实测构件**（**174 款真实 Android APK [`237 万+` 类]**、**446 个 JAR**、**3 个 AAR**、**1 个 JDK 21 JImage**），累计 **`2,733,277` 验证类/文件**，**`0` panic**、**`0` `VerifyError`**、**`0` `ClassFormatError`**、**`0` `javac` 语法错**；近 3 轮（R28–R30 共 30 个全新 JAR / 5,415 类）连续达成 **`0` stub**，多 DEX APK 恢复率达 **99.67%**（R30 stub 率 `0.328%`），并完整保持 28 核心纯 Java JAR **99.67%** 零补丁基线（纯 `Precision` **98.62%**）。 |
| 2 · 160 / 160 运行时差分预言机（含 26 款 Android APK 端到端） | 全部 **160 / 160 组在 `java -Xverify:all -ea` 下逐字节完全一致（`IDENTICAL=true`）**——新增 **+31 组纯 GitHub v1.4.4 预言机**（**23 个独立重编译 JAR** 含 `kanzi`、`jbbp`、`dampcake-bencode`、`nayuki-flac`、`gorilla-tsc`、`twitter-hpack`、`brics-automaton`、`javaewah`、`paguro`、`super-csv`、`mug`、`jsonata-java`、`pragmatica-lite` + **8 款全新 Android APK 端到端预言机**：`DCScanner`、`bag`、`Madhumangal`、`SaveTools`、`AutoTools`、`create_pdf`、`prempoddar-oaf`、`SafeHabits` → **累计 26 款 APK 端到端**）。 |
| 3 · JLS `super.<field>`、ECJ/`jsr`、前向区域与泛型构造器加固 | 新增 `fieldbinding.SuperSelection` 证明跨包 `protected` 与同名隐藏父类字段 `super.<field>`；根治 ECJ 非终止 `catch(Throwable)` 共享 `finally`、嵌套 `try-catch` 清理与前 Java 6 `jsr` 捕获边界；补齐兄弟循环/类型化 `MiddleTryStart` 顺序无关前向区域、Pass 1 强制栈 Phi 与布尔汇合、泛型 `<T...>` 构造器打包辅助方法、2 MiB 内外部类准入对称及 `dex2jar` `invokespecial` 接收者强转。 |
| 4 · 纯 Go Slab/CSR/零 Map 性能优化与密封 CI | 类型化单块 `constantPoolArena` + 零分配 `unitsMatchDisplay`（**堆对象分配 `-48.1%` [`80.3M → 41.7M`]**，7.95 万类多 DEX APK 耗时 **`-21.9%`**，`safehabits` RSS **`-18.5%`**）、单块 `decodeOpcodes`（`-30.8%` 分配）、零 Map `MethodSigLookup`（`114 MB → 0`）、循环扁平 CSR 缓冲（`-4.9%` 至 `-46.6%` 分配）、`member_ledger` 预索引（超大类提速 `2.5×`）与 SSA/合并池化。5 项 GitHub Actions CI 门禁与 `-race` 全绿。 |

## v1.4.3 验证（515 构件 / 218 万类、129/129 预言机含 18 款 APK 端到端、Register-VM / Kotlin 恢复与 13–22 轮长尾收敛）

使用纯 Go `CGO_ENABLED=0` 二进制（`javajive 1.4.3`，OpenJDK 21 + `android-36.jar`）实测，
严格保持**零事后源码文本补丁**（`len(RegisteredSourceRewriteOrder()) == 0`、0 `JDEC_*` 开关、
非测试 `.go` 代码 0 第三方库/应用名特判）。`v1.4.3` 在 `v1.4.1`/`v1.4.2` 基础上完成
**第 13–22 轮连续 10 轮纯 GitHub 长尾盲测收敛**（新增 +136 个全新生产构件，横跨 Java 1.4–24、
Kotlin/Compose/R8、Scala、Clojure、Frege、ECJ/ANTLR 与 Java 21 模式 switch）、
**Register-VM / Kotlin 分配链、监视器与异常恢复**、**非静态内部类显式外部捕获 `static` 内联修复**（PR #51）、
**Java 14–21 泛型/方法引用与多 `catch` `try` 边界根因修复**，以及 **SSA / `JarFS` / `zipx` 逐字节一致性能优化**。
完整静态台账见 [docs/validation/tested-artifacts.json](docs/validation/tested-artifacts.json)。

| 维度 | 结果（`javajive 1.4.3` —— 默认 CLI，零源码补丁） |
|---|---|
| 1 · 515 个生产实测构件（`2,184,983` 类/文件） | 覆盖 **507 个独立生态家族**共 **515 个实测构件**（**145 款真实 Android APK [`185 万+` 类]**、**366 个 JAR**、**3 个 AAR**、**1 个 JDK 21 JImage**），累计 **`2,184,983` 验证类/文件**，**`0` panic**、**`0` `VerifyError`**、**`0` `ClassFormatError`**、**`0` `javac` 语法错**；完整保持 28 核心纯 Java JAR **99.67%** 零补丁基线（纯 `Precision` **98.62%**、Wave-3 盲测 **100.0%**）。 |
| 2 · 129 / 129 运行时差分预言机（含 18 款 Android APK 端到端） | 全部 **129 / 129 组在 `java -Xverify:all -ea` 下逐字节完全一致（`IDENTICAL=true`）**——新增 **+57 组纯 GitHub v1.4.3 预言机**（**47 个独立重编译 JAR** 含 `bifurcan`、`concurrent-trees`、`nanohttpd`、`dyn4j`、`streamex`、`xz-java`、`petitparser`、`brotli`、`commonmark`、`pngj`、`cbor-java`、`typesafe-config`、`big-math`、`pcollections`、`lzma-java`、`java-record-patterns` + **10 款全新 Android APK 端到端预言机**：`Dialer-FP4`、`EtchDroid`、`Solid Explorer`、`ShosetsuPreview`、`YTDLnis`、`XDA Labs`、`andOTP`、`nissanconnect`、`Noor`、`Quickoffice` → **累计 18 款 APK 端到端**）。 |
| 3 · Register-VM / Kotlin、控制流与 Java 14–21 泛型加固 | 恢复 Register-VM 分配链、`monitorenter`/`monitorexit` 监视器作用域与跨类 JDK 异常 LUB；根治 D8 外层 `try`/`catch` 倒置、多 `catch` 终端 `try` 边界与 `StringConcatFactory` `OriginPC`、`SourceGenericInvocationBound` 克隆桩、`IfRewriter` 出口丢失、`HideNext` break 重定向、JEP 441 常量 `typeSwitch` 标签、JSpecify `TYPE_USE` 桥接注解及 `InlineInnerClasses` 显式捕获 `static` 标记。 |
| 4 · 逐字节一致 SSA / 泛型 / I/O 提速与密封 CI | `destinationBindings` CSR/DSU 降分配 `-82.5%` / CPU `3.09×`、`registryForWithCounter` `LocalsGen` O(1) 去重 CPU `2.90×`、`signatureReferences`/`skipSigType` 泛型库提速 `1.30×`、`JarFS` 兄弟缓存解耦与 `zipx` `flate.Reader` 池化，完整保持 Stage B `-71.7%` / Stage A `-54.9%` 峰值 RSS 降幅。5 项 GitHub Actions CI 门禁与 `-race` 全绿。 |

## v1.4.1 验证（Stage B RSS 内存重构降峰 `69%–72%`、379 构件 / 160 万类、72/72 预言机、Java 22–24 与同单元内部类内联）

使用纯 Go `CGO_ENABLED=0` 二进制（`javajive 1.4.1`，OpenJDK 21 + `android-36.jar`）实测，
严格保持**零事后源码文本补丁**（`len(RegisteredSourceRewriteOrder()) == 0`、0 `JDEC_*` 开关、
非测试 `.go` 代码 0 第三方库/应用名特判）。`v1.4.1` 在 `v1.4.0 GA` 基础上落地 **Stage B RSS 内存与确定性重构**
（根治 `ssabuild.Build` `frontier.high` 滞留泄漏、默认切换确定性 RPO 最小堆工作表、SSA 管线分阶段释放、
`JarFS.parsedClasses` 真实堆权重计账、缺失类只读共享哨兵、`JarFS.Close()` 全量释放归档索引以及跨类构造签名导入泄漏修复）、
**第 11–12 轮纯 GitHub 长尾盲测收敛**（新增 +29 个生产构件，覆盖 Java 6–24、Kotlin/Compose/R8、Clojure AOT 与
Java 21 `SwitchBootstraps`/Records）、**`InlineInnerClasses` 同单元内部类内联与交叉异常表诊断**，以及
**Java 22–24 classfile（major 66–68）与独立 DEX 魔数检测支持**。完整静态台账见
[docs/validation/tested-artifacts.json](docs/validation/tested-artifacts.json)。

| 维度 | 结果（`javajive 1.4.1` —— 默认 CLI，零源码补丁） |
|---|---|
| 1 · 379 个生产实测构件（`1,604,659` 类/文件） | 覆盖 **371 个独立生态家族**共 **379 个实测构件**（**106 款真实 Android APK**、**269 个 JAR**、**3 个 AAR**、**1 个 JDK 21 JImage**），累计 **`1,604,659` 验证类/文件**，**`0` panic**、**`0` `VerifyError`**、**`0` `ClassFormatError`**、**`0` `javac` 语法错**；完整保持 28 核心纯 Java JAR **99.67%** 零补丁基线（纯 `Precision` **98.62%**、Wave-3 盲测 **100.0%**）。 |
| 2 · 72 / 72 运行时差分预言机（含 8 款 Android APK 端到端） | 全部 **72 / 72 组在 `java -Xverify:all -ea` 下逐字节完全一致（`IDENTICAL=true`）**——新增 **16 组纯 GitHub v1.4.1 预言机**（14 个独立重编译 JAR 含 `dev-mccue-json` Java 21 Records/`SwitchBootstraps`、`luaj-core`、`yamlbeans`、`json-java`、`automaton`、`ed25519`、`exp4j`、`jchardet`、`jcommander`、`jmustache`、`jsemver`、`minimal-json`、`parsii`、`qr-code-gen` + **2 款全新 Android APK 端到端预言机**：`SD Maid SE`、`AdAway` → **累计 8 款 APK 端到端**）。 |
| 3 · Stage B RSS 内存重构（峰值降 `69%–72%`，逐字节一致） | 40,209 个真实类同机 `CGO_ENABLED=0` CLI 实测（`diff -rq == 0`）：**`TwidereX.jar`**（16,661 类 / 30.9 MB）**峰值 RSS `1,793.41 → 507.63 MB`（`-71.7%` / `3.53×` 下降）**、活跃峰值堆 `701.1 → 169.6 MB`（`-75.8%`）、结束 GC 后堆 `83.1 → 19.8 MB`（`-76.2%`）、耗时 `171.24s → 154.60s`（`1.11×`）；**`smarttube.jar`**（23,481 类 / 67.2 MB）**峰值 RSS `2,073.44 → 637.75 MB`（`-69.2%` / `3.25×` 下降，省 `1.40 GiB`）**；233 局部变量单类峰值堆 **`571.6 → 108.5 MB`（`-81.0%`）**、总分配 `-90.7%`、提速 `2.5–3.3×`。 |
| 4 · Java 22–24 支持、`InlineInnerClasses` 与长尾缺陷清零 | 支持 Java 22–24 classfile（`major 66–68`）与独立 DEX 检测；新增 `DecompileOptions.InlineInnerClasses` 与交叉 `exception_table` 结构化诊断；根治 10 项 Round 11–12 P0/P1 缺陷（`aconst_null → "null"` 跨 4 款 APK 3,961 处静默错编、Java 14+ switch 表达式分支丢失、丢弃 `anewarray` 语法错、三目分支溢出、`for` 同步前缀、守卫/内部 `checkcast` 短路返回及跨类构造签名导入泄漏非确定性）。5 项 GitHub Actions CI 门禁与 `-race` 全绿。 |

## v1.4.0 GA 验证（Stage A 流式内存重构、148 万类长尾收敛、56/56 预言机与深度安全审计加固版）

使用纯 Go `CGO_ENABLED=0` 二进制（`javajive 1.4.0`，OpenJDK 21 + `android-36.jar`）实测，
严格保持**零事后源码文本补丁**（`len(RegisteredSourceRewriteOrder()) == 0`、0 `JDEC_*` 开关、
非测试 `.go` 代码 0 第三方库/应用名特判）。`v1.4.0 GA` 在 `v1.3.0`/`v1.3.1`（显式 `WriteObjectLayout`
与无损 JVM Modified UTF-8 序列化）基础上，完成 Stage A 流式磁盘缓冲与 Slab 池化内存架构重构、
**10 轮累计跨生态长尾盲测**（新增 +186 个未见生产构件，横跨 Java 6–21、Kotlin/Compose/R8、Scala 3、
Clojure、ECJ 与古老 `jsr`/`ret` 字节码）以及 **5 大类深度安全与算法审计加固**（`MEM-03`、`REC-05`、
`ALG-08`、`MEM-10`、`SEM-07`）。完整静态台账见
[docs/validation/tested-artifacts.json](docs/validation/tested-artifacts.json)。

| 维度 | 结果（`javajive 1.4.0` —— 默认 CLI，零源码补丁） |
|---|---|
| 1 · 350 个生产实测构件（`1,479,625` 类/文件） | 覆盖 **342 个独立生态家族**共 **350 个实测构件**（**98 款真实 Android APK**、**248 个 Maven JAR**、**3 个 AAR**、**1 个 JDK 21 JImage**），累计 **`1,479,625` 验证类/文件**，**`0` panic**、**`0` `VerifyError`**、**`0` `ClassFormatError`**、**`0` `javac` 语法错**；完整保持 28 核心纯 Java JAR **99.67%** 零补丁基线（纯 `Precision` **98.62%**、Wave-3 盲测 **100.0%**）。 |
| 2 · 56 / 56 运行时差分预言机（含 6 款 Android APK 端到端） | 全部 **56 / 56 组在 `java -Xverify:all -ea` 下逐字节完全一致（`IDENTICAL=true`）**——新增 **31 组未见 v1.4.0 预言机**（25 个纯重编译 JAR 含 `HdrHistogram`、`eddsa`、`univocity-parsers`、`javapoet`、`failsafe`、`tagsoup`、`google-java-format`、`jenetics`、`zip4j`、`joni`、`oro`、`fastcsv` + **6 款真实 Android APK 端到端 DEX→JAR→Java→独立重编译执行预言机**：`OpenCamera`、`Markor`、`Tasks`、`Fossify Contacts`、`Podverse`、`PipePipe`）；捕获并根治包括字符串字面量 `"null"` 误判（`IsNullLiteral`）在内的 9 项 P0 静默语义错编缺陷。 |
| 3 · Stage A 流式内存重构与最高 `6.92×` `pprof` 提速 | 在 11-DEX `myexpenses.apk`（36 MB / 34,904 类，2× 交替 A/B）实测：**峰值 RSS `966.80 → 436.01 MB`（`-54.9%`）**、**累计 `TotalAlloc` `10.35 → 2.18 GB`（`-78.9%`）**、**`Mallocs` `-84.6%`**、**耗时 `27.92s → 16.41s`（`1.70×`）**、**产物 JAR 逐字节完全一致（`cmp -s == 0`）**。Stage B 提速：**`jsqlparser-5.4` `6.92×`**（分配 `-80.7%`）、**`zio-streams_3` `6.85×`**（分配 `-82.6%` / `-9.47 GB`）、**`JarFS` Clock `2.08×`**、CSR SSA 与 Wave 2 降分配 `-25–31%`（`1.30–1.36×`，`diff -rq == 0`）。 |
| 4 · 深度安全与算法审计加固（`MEM-03`/`REC-05`/`ALG-08`/`MEM-10`/`SEM-07`） | `jsr_inline.go` 克隆前 16 位字节码与复制上限预检；默认安全 `MaxASTDepth = 512`、`RenderGuarded()` 取消守卫、泛型/数组签名递归深度封顶（`<= 256`/`<= 255`）与带 `WorkBudget` 计费的迭代显式栈 `ScanCoreInfo()`；`JavaExpression.String` 迭代 O(N) `strings.Builder` 渲染、`replaceVarChild` 全局替换计数、`AssertStatementsAcyclic` 展开树 DAG 精确拒绝与 `NodeRoute` `visited` 集合；`javaClassTypeCache` 键克隆截断与有界 `CacheWithKey`；最小堆 `crossingSingleSpanCoverage` 与 `OP_DUP2_X1` 逐元素引用计数。5 项 GitHub Actions CI 门禁与 `-race` 全绿。 |

## v1.3.0 GA 验证（生产可用性加固、开箱即用默认 CLI、MR-JAR 缓存与 DEX / Java 21 / 序列化缺陷清零版）

使用同一份最终纯 Go `CGO_ENABLED=0` 二进制（`javajive 1.3.0`，OpenJDK 21.0.2 +
`android-34.jar`）实测，严格保持**零事后源码文本补丁**（`len(RegisteredSourceRewriteOrder()) == 0`、
0 `JDEC_*` 开关、非测试 `.go` 文件 0 第三方库/应用名特判）。`v1.3.0 GA` 经过两轮独立盲测深度审计
（**32 个全新未见 Maven JAR**、**21 个真实生产 APK** 最高达 338.6 MB / 29 DEX / 58,432 类、**7 个未见库运行时差分预言机**），
系统性根治 13 类生产可用性、校验、序列化与反编译隐患：开箱即用的弹性默认 CLI（Android 容器默认开启
`DexFailureRecover`，归档默认采用 `Precision` + `RetainUnprovedSource`，新增 `--strict`
还原严格模式）、单条目 panic 隔离、损坏嵌套 JAR 与损坏多 DEX 兄弟文件跳过、空 JAR 优雅退出、
`64 MiB` 有界 MR-JAR 解析缓存与零分配 `WorkBudget.ChargeRead`、DEX 合法孤立 UTF-16 代理项字面量保真 +
多捕获 `Throwable` 栈图溯源 + 50 个 Android API 34 异常父类 + `move`/`move-wide` 浮点位转型与 `Bits32`-零值槽位修复、
`TC_LONGSTRING`（`0x7c`）与 `TC_BLOCKDATALONG`（`0x7a`）字节级精确序列化往返，以及多出口嵌套循环、
Java 21 带守卫嵌套多态 Record 模式解构、`LabeledBlockStatement` AST 遍历、反射/桥接 Lambda 误伤和
字符串字面量丢引号等反编译缺陷修复。完整实测账本见
[docs/convergence/v1.3-final-verification.md](docs/convergence/v1.3-final-verification.md)。

| 维度 | 结果（`javajive 1.3.0` —— 默认 CLI，零额外参数） |
|---|---|
| 1 · 32 个未见开源 JAR（两轮盲测、MR-JAR、老版本 `jsr`/`ret`、多语言 JVM） | **Wave-1（12 JAR + 3 AAR）**：`byte-buddy-1.15.11.jar`（5,795 类 MR-JAR）**由 >240s 卡死降至 `22.32s`**（13 stub）；`guava-33.4.0-jre.jar` **`2.78s`、`1` stub**（默认由 `240` 降至 `1`）；`spring-core-6.2.1.jar` **`2.10s`、`4` stub**（由 `16` 降至 `4`）；`reactor-core-3.7.1` / `gson-2.11.0` 均 **`0` stub**；AAR 最高提速 **2.55×**（`appcompat`/`material` 均 `0` stub）。**Wave-2（20 个全新 JAR，共 `25,664` 个 `.java` 文件）**：**全量 `25,664` 文件 `0` `javac` 语法错**，**11 / 20 个库 `0` stub**，含 `kafka-clients-3.9.0.jar`（`3,842 / 3,842`，`0` stub，原 7）、`protobuf-java-4.29.1.jar`（`738 / 738`，`0` stub，原 3）、`poi-5.3.0`、`pdfbox-3.0.3`、`jetty-server-12.0.15`、`netty-codec-http2`、`duckdb_jdbc-1.1.3`（69.5 MB）及全部 4 个 Java 1.2–1.4 `jsr`/`ret` 古老库（`axis-1.4`、`bcel-5.1`、`commons-httpclient-3.1`、`xercesImpl-2.6.2`）；`scala3-library_3-3.6.2` 消除全部 81 个 `altMetafactory` 桥接 stub（`149 → 112`）。 |
| 2 · 21 个生产级 APK（58,432 类 Nextcloud + Wave-2 9 个超大型 APK / 141,324 类） | **21 / 21 个真实生产 APK 默认 CLI 直接成功（`exit=0`）**（`v1.2.0` 为 `0 / 12`）。`nextcloud-files-gplay-350010090.apk`（147.2 MB，7 DEX 039，**58,432 类**，`359,101 / 376,829` 方法）：**由 0.6s 致命崩溃修复为 `22.08s`**，且 **`0` `VerifyError`、`0` `ClassFormatError`**。**Wave-2 9 个超大型 APK**（含 338.6 MB Element X、29-DEX Termux、21-DEX **43,758 类 Jellyfin** 由 `45 → 0 VerifyError`）：**141,324 类 / 64 DEX**，**`0` `VerifyError`、`0` `ClassFormatError`、`0` `ICCE`、`0` `javac` 语法错**（扫描 33,770 文件）。 |
| 3 · 7 个未见库运行时预言机、Java 21 拷打集与字节级精确序列化 | **7 / 7 全新未见库差分运行时预言机 `IDENTICAL=true`**（`-Xverify:all`，含 `snakeyaml-2.3`、`jackson-core-2.18.2`、`gson-2.11.0`、`jsoup-1.18.3`、`commons-collections4-4.4`，以及 Wave-2 重型库 `rhino-1.7.15` JS 字节码编译器 [`99.08%`] 与 `h2-2.3.232` 嵌入式 SQL 引擎 [`98.39%`]）。16 项特性 **Java 21 拷打集**：**`0` stub**（原 `3`），`--release 21 --enable-preview` 零错误重编译并完整运行。**`javajive serial`**：70,009 B `TC_LONGSTRING`（`70796B`）、4,096 B `TC_BLOCKDATALONG`（`8297B`）、`TC_PROXYCLASSDESC`（`180B`）、`Externalizable`（`63B`）及循环引用/原始数组/NaN/孤立代理项流（`70477B`）全部**逐字节完全一致**并通过 OpenJDK 21 反序列化校验。 |
| 4 · 故障隔离、千万级 Fuzz、200 轮长稳压测与密封门禁 | `empty.jar` 优雅退出（`exit=0`，`20ms`）；全链路接入精简栈帧定位（`ConcisePanicLocation`），`dex2jar`（`skip_class_panic` 单类隔离）、`jarwar`（平铺与 `--structured` 双模式）、`inspect` 与 CLI 均具备 panic 兜底与可追溯诊断；修复 `zipx` 加密 ZIP 空指针 panic 与 `serialization/` 14 类 OOM/环引用/栈溢出/typed-nil 恶性缺陷；完善 `sync.Pool` 指针清零与 `JarFS.Close()` 缓存释放。**10 / 10 Go 原生 Fuzzer 共 `11,699,242` 次变异零崩溃**；**200 轮多 APK/JAR 单进程长稳压测**（21 生产 APK + 16 JAR，120 串行 + 80 四路并发，耗时 `27m37s`）：**`200 / 200` 全通过、`0` 错、`goroutines=1`、`tempLeaks=0`、GC 后堆稳定 `14.8 MiB`**。核心包覆盖率大幅提升（`javajive` `78.1%`、`serialization` `66.6%`、`zipx` `44.8%`、`cmd` `72.6%`、`inspect` `81.3%`、`dex2jar/input` `90.8%`）。`CGO_ENABLED=0` 双构建、`go vet`、`requiredci` 四组门禁（新增 40 项单测/Fuzz）与 `-race` **全部通过**。 |
| 5 · Wave-4 新增 55 个盲测构件（`265,756` 类）与最高 `6.50×` `pprof` 提速 | **新增 36 个未见 Maven JAR（`50,756` `.java`）+ 19 个未见生产 APK（`215,000` 类）**（v1.3.0 四轮累计 **68 JAR + 3 AAR + 40 APK**，超 45 万类）：**`55 / 55` `exit=0`**、**`0` panic**（`jruby-core` `2 → 0`）、**`0` `VerifyError`/`ClassFormatError`/`ICCE`**（`Home Assistant` 54,589 类 `2 → 0`，`Aves` 13,574 类 `1 → 0`）、**`0` `javac` 语法错**（`123,475` 编译文件，`grpc-core` `3 → 0`、`undertow-core` `2 → 0`、`Tusky` `1 → 0`），并新增 **3 个逐字节差分运行时预言机**（`commons-math3`、`commons-compress` 与 `bcprov-jdk18on` SHA-256/AES-128，累计 **10 / 10 `IDENTICAL=true`**）。8 项 `pprof` 性能优化同机 A/B 实测：**`FairEmail` Stage A 提速 `6.50×`**（`92.84s → 14.29s`，分配 `-75.7%`）、**`tasks` `3.19×`**、**`InnerTune` `3.10×`**、**`StreetComplete` `2.84×`**（`protoSignature` `13.96 GB → <14 MB`）、**`jruby-core` `3.20×`**（`140.89s → 43.99s`，分配 `225.2 GB → 81.1 GB`）、**`jooq` `2.06×`**、**`calcite-core` `1.83×`**、**`Tusky` Stage B `1.14×`**；优化后 50 轮压测堆稳定 `25.1 MiB`（`0` 泄漏）。 |

## v1.2.0 GA 验证（纯算法深水区精度跃升、原生 R8/DEX 脱糖与 COW 内存治理版）

使用同一份最终纯 Go `CGO_ENABLED=0` 二进制（`javajive 1.2.0`，OpenJDK 21.0.2 +
`android-34.jar`），同时在**保留生产模式（`precision-retained`）**与**零未证明保留纯
`Precision` 模式（`RetainUnprovedSource=false`）**下完成全量实测，严格保持**零事后源码文本补丁**
（`len(RegisteredSourceRewriteOrder()) == 0`、0 `JDEC_*` 开关、非测试 `.go` 代码 0 第三方库/应用名特判）。
`v1.2.0 GA` 落地了纯 `Precision` 五类字节码完备性证书、`__caseN/` 大小写碰撞目录隔离、
Multidex JVMS §4.7 属性对齐、Strategy A+B 双端 R8 Lambda 脱糖、Java 17 `sealed`/`permits`
与 Java 21 `enumSwitch`/语句级 `typeSwitch`、JLS §15.12.2/§15.12.3/§18.5.2 重载/通配符/`VarHandle`
多态签名与返回目标类型推导、**21.4×** CHK 支配树加速，以及写时复制（COW）SSA/Frame 与 DEX 槽位复用治理。
完整双模式终验账本见 [docs/convergence/v1.2-final-verification.md](docs/convergence/v1.2-final-verification.md)。

| 维度 | 结果（`javajive 1.2.0` —— 0 条 `sourceRewrite` 文本补丁） |
|---|---|
| 1 · 多波次 JAR（保留模式 / 纯 `Precision` 双模式） | **28 个纯 Java JAR（12,888 单元含 MR）**：保留模式下 **99.67% 干净（`12,845 / 12,888`，缺陷 `-41.9%` `74 → 43`，错误行 `-69.1%` `188 → 58`，19 / 28 达 100.0%）**；零保留纯 `Precision` 下跃升至 **98.62% 干净（`13,811 / 14,004`，`+3.86pp`，缺陷 `-73.7%` `734 → 193`，错误行 `-93.1%` `11,966 → 824`，16 / 28 达 100.0%；`javaparser` `52.55% → 95.35%`、`ecj` `69.10% → 97.48%`、`ejml` `84.46% → 97.97%`、`aircompressor` `90.40% → 99.20%`）** —— **双模式全集 0 `javac` 语法错、0 `VerifyError`**。**Wave-3 全新盲测集**（含 `fastdoubleparser` Java 11–21 `VarHandle` MR 单元，780 单元 / 773 基线）：**双模式均 100.0%（`780 / 780`）**。**Wave-2**：**99.94%（`1,607 / 1,608`，`hppc` `97.50% → 99.90%`）**。**Wave-1 纯 Java 盲测集**：**99.40%（`3,155 / 3,174`）**。**已知 13 库**：**99.69%（`7,303 / 7,326`，`bcprov` `99.98%`）**。**第 30 个盲测库**（`commons-lang3-3.17.0`）：**双模式均 98.73%（`390 / 395`）**。纯 Kotlin `kotlinx-coroutines-1.8.1`：**70.13%（`608 / 867`）**，0 语法错。 |
| 2 · `javac` + `java -Xverify:all` 与 11 个生产 APK | **30 / 30 个 JAR 通过 `java -Xverify:all` 且 0 `VerifyError` / `ClassFormatError` / `IncompatibleClassChangeError`**。**11 个生产级 Android APK（91,386 类，DEX 035–039）**：双模式均 **0 DEX 桩、0 `VerifyError`、0 `javac` 语法错、0 OOM**；零补丁幻影类路径下界提升至 **84.7%（`77,384 / 91,386`，0 回退文件）**（`Magisk` **96.7%**、`PdfViewer` **89.9%**，3 个盲测应用 **88.1% / 87.0% / 84.5%**；纯 `Precision` 跃升 **`+4,758` 类至 73.8% [`67,422 / 91,386`]**，`aegis` `0.0% → 73.4%`）。 |
| 3 · 15 库运行时预言机 + 200 生成式 Fuzzers | **15 / 15 个库逐字节完全一致（`ALL IDENTICAL: true`）**，其中 **13 / 15 为 `rebuilt-only`**（`hppc-0.10.0` 升级为 `36/0` 纯重编译；纯 `Precision` 下跃升至 **10 / 15 `rebuilt-only`**，`ejml`、`aircompressor`、`commonmark` 全部晋级纯重编译）。**生成式差分 Fuzzers（`FuzzFlesh` + `Hephaestus`）**：纯 `Precision` 下 **200 / 200 程序（`3,600` 次执行）100% 逐字节一致**。 |
| 4 · 内存峰值治理、性能跃升与密封门禁 | 在 `NewPipe_v0.29.3.apk`（11,501 类）上，COW `Frame.Locals`、共享 `[]Origin`、引用计数 `WorkBudget.CheckAlloc`（单方法 `256 MiB` 硬上限）与 DEX 槽位复用将 CLI 峰值 WorkingSet 由 **13.08 GiB 压降至 1.28 GiB（降低 10.2×）**，总耗时由 **332.56s 降至 72.74s（提速 4.57×）**；CHK 支配树提速 **21.4×**。`CGO_ENABLED=0 go build ./...`、`-tags javajive_full_jdk`、`go vet ./...`、`requiredci -check` 与 4 组门禁（`9,595 / 11,455` DEX 语句）、22 包 `go test -race`（0 竞态）**全部通过**。 |

## v1.1.0 GA 验证（单核科学 SSA 架构与零文本补丁整流版）

使用同一份最终纯 Go `CGO_ENABLED=0` 二进制（`javajive 1.1.0`，OpenJDK 21.0.2 +
`android-34.jar`），同时在**保留生产模式（`precision-retained`）**与**零未证明保留纯
`Precision` 模式（`RetainUnprovedSource=false`）**下完成全量实测。`v1.1.0 GA`
彻底退役新旧双轨局部变量启发式并**清零 100% 事后源码文本/正则补丁**
（`len(RegisteredSourceRewriteOrder()) == 0`、0 个 `*_remaining.go`、0 `hardjar_shape.go`、
0 `JDEC_*` 哨兵、非测试 `.go` 文件 0 第三方库/方法名；**全仓 301 个文件净删 `-30,941` 行**：
`+16,862 / -47,803`），统一收敛至单核科学 SSA 管线（`MethodIR → frametransfer → ssabuild →
Boissinot ssalower → Bellamy/JLS §18 typesolve → Janssen–Corporaal CNS`）。完整双模式终验账本见
[docs/convergence/phase4-final-verification.md](docs/convergence/phase4-final-verification.md)。

| 维度 | 结果（`javajive 1.1.0` —— 0 条 `sourceRewrite` 文本补丁） |
|---|---|
| 1 · 多波次 JAR（保留模式 / 纯 `Precision` 双模式） | **28 个纯 Java JAR（12,881 单元）**：保留模式下 **99.43% 干净（`12,807 / 12,881`，18 / 28 达 100.0%）**，零保留纯 `Precision` 下 **94.76% 干净（`13,263 / 13,997`）** —— **双模式全集 0 `javac` 语法错、0 `VerifyError`**。**Wave-3 全新盲测集**（`fastdoubleparser`、`commonmark`、`re2j`、`bcel`，773 单元）：**双模式均 100.0%（`773 / 773`）**。**Wave-1 纯 Java 盲测集**（8 库，3,174 单元）：**99.37%（`3,154 / 3,174`）**，反超 106 补丁版 `v1.0.0` 的 99.34%（`classgraph` 与 `aircompressor` 100.0%、`janino` 99.81%、`ecj` 99.24%）。**已知 13 库**：**99.62%（`7,298 / 7,326`）**。**Wave-2**：保留 98.38% / 纯 `Precision` **99.56%**。纯 Kotlin `kotlinx-coroutines-1.8.1`：**70.24%（`609 / 867`）**，双模式均 0 语法错。 |
| 2 · `javac` + `java -Xverify:all` 与 11 个生产 APK | **29 / 29 个 JAR 通过 `java -Xverify:all` 且 0 `VerifyError` / `ClassFormatError` / `IncompatibleClassChangeError`**。**11 个生产级 Android APK（91,386 类，DEX 035–039）**：双模式均 **0 DEX 桩、0 `VerifyError`、0 `javac` 语法错、0 OOM（`<4 GiB` 软内存上限）**；零补丁幻影类路径下界 **84.5%（`77,231 / 91,386`）**（`Magisk` **96.1%**，3 个盲测应用 **88.3% / 85.6% / 83.6%**；纯 `Precision` 为 **72.0%**）。 |
| 3 · 15 库运行时预言机 + 200 生成式 Fuzzers | **15 / 15 个库逐字节完全一致（`ALL IDENTICAL: true`）**，其中 **12 / 15 为 `rebuilt-only`**（`aircompressor` 升级为 100% `rebuilt-only`；纯 `Precision` 下 7 / 15 `rebuilt-only`）。**生成式语义差分 Fuzzers（`FuzzFlesh` 100 个可约/不可约/异常 CFG 程序 + `Hephaestus` 100 个泛型/F-bound/`CAP#1`/SAM 程序）**：在纯 `Precision` 隔离类路径 + `-Xverify:all` 下 **200 / 200 程序（`3,600` 次执行）100% 逐字节一致**。 |
| 4 · 单核减债证据、并发竞态与密封门禁 | `core/code_analyser.go` `-3,179` 行（`8,637 → 5,458`），`rewriter/rewrite_var.go` `-91.3%`（`3,209 → 278`），`dumper.go` `-6,443` 行（`13,804 → 7,361`）。`CGO_ENABLED=0 go build ./...`、`-tags javajive_full_jdk`、`go vet ./...`、`requiredci -check` 与 `-run contract|corpus|algorithm|dex`、22 包 `go test -race`（0 竞态）**全部通过**。 |

## v1.0.0 GA 验证

使用同一份最终纯 Go `CGO_ENABLED=0` 二进制（`javajive 1.0.0`，OpenJDK 21.0.2 +
`android-34.jar`）完成四维防过拟合全量实测。严格遵循工程铁律：零 `JDEC_*` 开关
（`git grep JDEC_ -- '*.go'` 为空）、零样本/类名/包名/方法名特判、零新增
`*_remaining.go` 补丁、`classparser/rewrite_contract.go` 零改动，`Precision`
模式形式化证明零退化（所有非完备兼容性恢复均由 `RetainUnprovedSource` 门控；两项
JLS §14.15 与支配树 CFG 修复作为严格语义不变量在双模式同时生效）。版本结论：
**正式发布 v1.0.0 GA** —— 全部验收门槛达成。

| 维度 | 结果（最终 v1.0.0 二进制） |
|---|---|
| 1 · 盲测集（Wave-1 / Wave-2 / 全新 Wave-3） | **Wave-3 全新未触及盲测集**（4 个新增高难库：`fastdoubleparser`、`commonmark`、`re2j`、`bcel`，773 单元）：**100.0% 干净（773 / 773）**，0 语法错、0 校验错误。**Wave-2**（`jctools-core`、`hppc`、`snakeyaml-engine`，1,608 单元）：**100.0% 干净（1,608 / 1,608）**（不加可选 OSGi 注解 JAR 时为 **99.56%**，1,601 / 1,608，7 个缺符号文件均为 `package-info.java` 的 `org.osgi.annotation.*`）。**Wave-1**（8 个纯 Java JAR，3,174 单元）：**99.34% 干净（3,153 / 3,174）**（`ejml-ddense` **100.0%**、`vavr` 93.2% → **97.1%**、`janino` **99.6%**、`ecj` **99.2%**）；纯 Kotlin 压力库 `kotlinx-coroutines-core-jvm-1.8.1` 单列报告为 **70.7%（613 / 867）**（0 语法错，333 / 0 校验通过）。**3 个盲测 APK（35,996 类）**：幻影类路径通过率 **89.0% / 87.0% / 84.6%**。 |
| 2 · `javac` + `java -Xverify:all` | **13 个已知 JAR（7,326 单元）：99.86% 干净（7,316 / 7,326）** —— 9 / 13 整包 100.0%（含 `apfloat-1.10.1`），缺陷单元 45 → **10**，错误行 99 → **13**，0 语法错，5 个方法桩。**28 个纯 Java JAR 总计（12,881 单元）：99.76% 干净（12,850 / 12,881）**（不含 `jctools` 可选 OSGi 注解为 99.70%），**20 / 28 达 100.0%**。**全部 29 个 JAR（13,748 单元）：0 语法错，29 / 29 通过 `java -Xverify:all` 且 0 VerifyError / ClassFormatError / IncompatibleClassChangeError**。**11 个生产级 APK（91,386 类，DEX 035–039）：0 DEX 桩、0 VerifyError、0 `javac` 语法错**，1,150 个方法桩，幻影类路径通过率下界 **85.4%（78,052 / 91,386）**（全部 11 个应用持平或提升）。 |
| 3 · 运行时差分预言机（`-Xverify:all`） | **15 / 15 个库逐字节完全一致（`ALL IDENTICAL: true`）**（新增 `hppc`、`snakeyaml-engine`、`re2j`、`commonmark`；`ejml-ddense` 升级为纯重编译运行）。**13 / 15 个库彻底剔除原始 JAR（`rebuilt-only`）**；仅 `jgrapht`（83 / 24）与 `vavr`（96 / 26）保留重编译优先回退。 |
| 4 · 密封仓库门禁（空闲 CPU） | `CGO_ENABLED=0 go build ./...`、`go build -tags javajive_full_jdk ./...`、`go vet ./...`、`requiredci -check` 与 `-run contract|corpus|algorithm|dex`（DEX 覆盖 8,700 / 10,369 语句；密封清单更新至 `classparser` 4,214 / `values` 296 / `rewriter` 285 项测试）、`./classparser/decompiler/...`、`./test/cross`、`./test/complexjar`、`./test/external` **全部通过**。 |

- **预言机捕获并双模式根治的两类静默 CFG 语义缺陷。**
  1. *嵌套 `switch` 跨层标签 `break`（JLS §14.15）*：盲测 `re2j-1.8` 虽然 `javac` 100% 通过且零校验错，但在差分预言机中暴露 `Parser.parseInternal` 死循环；根因为 `externalSharedSwitchContinuation` 在存在竞争正常出口时误认外层汇合点，且 `SwitchRewriter1` 对跨越内层 `switch` 的边输出了裸 `break;`。已通过唯一出口证明（`len(counts) == 1`）、外层标签 `SWITCH_N:` 与标签感知的完成性/重定目标分析通用修复（`TestNestedSwitchLabelledBreakRoundtrip`）。
  2. *`switch` 后紧跟 `while` 循环回边保护*：新标签落地立即在 `asm`、`jgrapht`、`bcprov`、`janino`、`ecj` 5 个库中暴露出此前被裸 `break;` 掩盖的静默缺陷（将循环回边误改写为 `break;` 导致循环仅跑一轮）。已按支配树不变量 `!(source == mergeNode || IsDominate(mergeNode, source))` 彻底修复（`TestPostSwitchWhileLoopPreservesBackEdge`）。
- **通用类型系统与 Nestmate 收敛。** 多别名 `SlotWeb` 自限定（F-bounded）类型变量不动点传播；方法级多态工厂返回、流畅构造器字段赋值与泛型数组（`T[]` / `Constructor<T>[]`）桥接；内嵌类 `<init>` 合成外类参数与 `this` 参数化恢复；不草率钉死 `<Object>` 的内联 Lambda SAM 目标与通配符/有界接收者方法引用擦除；同元数泛型重载差异槽位消歧；JEP 181 跨文件 Nestmate 私有访问恢复；跨包导入后缀 LUB 保护与 `INEG` 窄化强转。
- **诚实边界。** 28 个纯 Java JAR 残余 31 个缺陷单元（0.24%：`vavr` 11、`ecj` 6、`hipparchus` 4、`jgrapht`/`bcprov`/`javaparser`/`janino`/`classgraph` 各 2）；纯 Kotlin `kotlinx-coroutines` 为 70.7%（受限于无 Java 拼写的内联类成员名 JLS 3.8、双重父类型 JLS 8.1.5 及 81 个不可约 `invokeSuspend` 桩）；整包 APK 重编译受 R8 混淆与 Kotlin 擦除制约（幻影类路径下界 85.4%）；15 库运行时预言机为强确定性证据而非全方法证明；DEX 040/041 由固定语料测试覆盖。

完整逐产物表格见 [BENCHMARK.md](BENCHMARK.md)。

## v0.15.0 验证

使用最终的纯 Go `CGO_ENABLED=0` 二进制（OpenJDK 21.0.2 + `android-34.jar`），按四个防过拟合维度实测。
所有修复都不引用任何类名、包名、方法名或样本形状，不新增 `JDEC_*` 开关或源码文本替换；每项改动都建立在
JVM/DEX 规范、CFG 分析或 JLS 类型系统的不变量上，`Precision` 模式证明能力不变（所有新增恢复均由
`RetainUnprovedSource` 门控）。版本结论：**定版 v0.15.0，而非 v1.0.0 GA** —— 通过率 ≥ 99.8% 的门槛未达成。

| 维度 | 结果（最终 v0.15.0 二进制） |
|---|---|
| 1 · 盲测集（从未用于测试或调优） | **9 个 JAR、4,041 个单元：92.6% 干净（3,741）**，剔除纯 Kotlin 的 kotlinx-coroutines 压力 JAR 后为 98.6%（3,131 / 3,174）；ejml-ddense 81.8% → 98.6%，vavr 88.3% → 93.2%，aircompressor 92.0% → 100.0%（评测类路径加入其可选 Hadoop 依赖；不加为 92.8%）。**全新盲测波次 3 个 JAR**（jctools-core、hppc、snakeyaml-engine，调优期间从未反编译）：**1,608 个单元，98.1% 干净（1,578）**，0 语法错，0 校验错误。**3 个盲测 APK（35,996 类）**幻影类路径通过率 89.0% / 86.9% / 84.5%。 |
| 2 · `javac` + `java -Xverify:all` | 已知 **13 个 JAR、7,326 个单元：99.4% 干净（7,281）**，0 语法错，5 个方法桩。**全部 25 个 JAR（12,975 个单元）：0 语法错，每个可编译子集 0 VerifyError / ClassFormatError / IncompatibleClassChangeError**（25 / 25 已校验）。**11 个 APK（91,386 类，DEX 035–039）：0 VerifyError、0 DEX 桩、0 `javac` 语法错**；B 阶段方法桩 1,150（已知 8 个为 815，此前为 818）。 |
| 3 · 运行时差分预言机 | **11 / 11 个库逐字节一致**（原始 JAR 对比“反编译→重编译”类；新增 ejml-ddense、vavr、aircompressor）；11 个中 8 个已把原始库 JAR 从类路径移除；jgrapht、ejml-ddense、vavr 以原始 JAR 为回退（重编译 / 原始类数分别为 80 / 27、25 / 1、92 / 30）。 |
| 4 · 仓库门禁 | `go build ./...`、`go build -tags javajive_full_jdk ./...`、`go vet ./...`、`requiredci -check` 与 `-run contract|corpus|algorithm|dex`、`./test/cross`、`./test/complexjar`、`./test/external` 全部通过。 |

- **测量口径修正。** v0.14.0 曾把 kotlinx-coroutines 报告为 866 / 867 干净：一处无法解析的 Kotlin elvis 汇合
  （`LimitedDispatcher.java:38`）使 `javac` 停在解析阶段，其余 866 个单元从未做类型归属检查。v0.15.0 对该文件输出
  0 个语法错误，`javac` 首次对全部 867 个单元做类型归属，真实通过率为 **70.4%（610 / 867）**。因此盲测总通过率
  由已发布的 97.6% 变为 92.6%，这不是回退。
- **通用修复。** javac 的合成 `checkcast erasure(T)` 被识别为类型变量记账而非可见的原始类型强转（JLS 4.6；此前因
  擦除上界以描述符形式比较而从未生效），涵盖 `Class<T>.cast` 等 JDK 生产者；通配符类型实参传给外部 `super(...)` 时保留
  非受检转换（JLS 8.8.7.1）；Kotlin 1.9+ 枚举 `values()` 经 `Object[]` 克隆（JVMS 4.9.2）；仅返回类型不同的合成重载
  不再写入源码（JLS 8.4.2）；参数泛型类型取自方法 Signature；擦除形参不再给继承的泛型调用补上转型
  （JVMS 4.10.1.9）；参数化函数式目标、转发 lambda 以及原始接收者上的装箱方法引用（JLS 5.1.8）；声明/TYPE_USE
  混合注解只输出一次；嵌套成员类现在与独立类一样获得保留模式恢复。
- **诚实的剩余边界。** GA 门槛未达成（已知 99.4%、非 Kotlin 盲测 98.6%、盲测波次 98.1%；24 个纯 Java JAR 合计
  99.0%）。kotlinx-coroutines 为 70.4%，含 81 个不可约 `invokeSuspend` 方法桩以及没有 Java 写法的构造（带连字符的
  内联类成员，JLS 3.8；原始类型 + 泛型双重父类型，JLS 8.1.5）。方法级泛型推断仍待收敛：vavr（93.2%）、
  hipparchus（97.6%）、jgrapht（97.8%）与 hppc 容器捕获模式。整包 APK 重编译受 R8 混淆与 Kotlin 擦除限制
  （每个应用幻影类路径通过率 73.4%–95.9%，整体 85.3%，为保守下界）。运行时预言机是确定性负载，不是对每个方法的证明。

完整逐产物表格见 [BENCHMARK.md](BENCHMARK.md)。

## v0.14.0 验证

使用最终的纯 Go `CGO_ENABLED=0` 二进制（OpenJDK 21.0.2 + `android-34.jar`），按四个防过拟合维度实测。
所有修复都不引用任何类名、包名、方法名或样本形状；每项改动都建立在 JVM/DEX 规范、支配树/CFG 分析或
JLS 类型系统的不变量上，`Precision` 模式证明能力不变。版本结论：**定版 v0.14.0，而非 v1.0.0 GA** ——
下列边界仍未收敛。

| 维度 | 结果（最终 v0.14.0 二进制） |
|---|---|
| 1 · 盲测集（从未用于测试或调优） | **9 个 JAR、4,041 个单元：97.6% 干净（3,943）**，相同依赖下 v0.13.0 为 97.5%（3,940）；方法桩 92 → 86；无单元回退。**3 个 APK（35,996 类）** 文件级结果与 v0.13.0 一致。 |
| 2 · `javac` + `java -Xverify:all` | 已知 **13 个 JAR、7,326 个单元：99.2% 干净（7,271）**，0 语法错，5 个方法桩（v0.13.0 为 25）。每个可编译子集的校验：22 个 JAR 中 20 个 **0 VerifyError / ClassFormatError / IncompatibleClassChangeError**（janino 与 kotlinx-coroutines 未收敛出可校验子集）。**11 个 APK（91,386 类，DEX 035–039）：0 VerifyError、0 DEX 桩、0 `javac` 语法错。** |
| 3 · 运行时差分预言机 | **8 / 8 个库逐字节一致**（原始 JAR 对比“反编译→重编译”类）：xz、jheaps、RoaringBitmap、asm、apfloat、jts、sat4j 均已把原始库 JAR 从类路径移除；jgrapht 以原始 JAR 为回退（重编译 80 个 / 原始 27 个类）。 |
| 4 · 仓库门禁 | `go build ./...`、`go build -tags javajive_full_jdk ./...`、`go vet ./...`、`requiredci -check` 与 `-run contract|corpus|algorithm|dex`、`./test/cross`、`./test/complexjar`、`./test/external` 全部通过。 |

- **预言机抓到的缺陷。** RoaringBitmap 的 `RunContainer.xor` 能通过重编译与校验，却在运行时抛出
  `ArrayIndexOutOfBoundsException`：共享同一外层循环出口的两个并列内层循环丢失了 `break`。已在 CFG 层
  修复（结构化 `if` 在其唯一的正常落空边上持有循环 `break`），并附带去掉修复即失败的回归测试。
- **其他通用修复。** 循环体不再吸收循环头的严格支配者；`super.m(...)` 的泛型形参可穿过非泛型子类解析；
  构造器不再输出 `strictfp`（JLS 8.8.3）；class 版本 ≥ 52 的 lambda `-parameters` 元数据与可赋值的非 final
  lambda 形参（JLS 15.27.1）；继承的成员类型遮蔽 import（JLS 6.4.1、8.5）；Java 11+ 接口私有方法的
  nestmate 桥接；R8 剥离的 `ACC_ENUM` 在直接继承 `java.lang.Enum` 的类上恢复。
- **诚实的剩余边界。** Kotlin 协程 `invokeSuspend` 状态机 84 个桩（kotlinx-coroutines）；多态方法引用的
  静态泛型见证与自限定矩阵泛型（vavr 88.3%、ejml-ddense 81.8%）；编译器中的确定赋值/重载边界；整包 APK 重编译
  受 R8 混淆与 Kotlin 擦除限制 —— 每个 APK 的常量池幻影类路径通过率为 73.5%–95.9%（91,386 类整体 85.3%），
  且为保守下界；运行时预言机是确定性负载，不是对每个方法的证明；v0.14.0 在 APK 上新增 3 个“失败即关闭”的
  方法桩（815 → 818）。

完整逐产物表格见 [BENCHMARK.md](BENCHMARK.md)。

## v0.13.0 验证

在彻底移除所有历史 `JDEC_*` 环境变量开关与 `internal/jdecenv` 汇编代码之后，于
`CGO_ENABLED=0` 纯 Go 构建 + OpenJDK 21.0.2 + `android-34.jar` 环境下完成实测：

- **13 个开源算法、编译器、数值计算与密码学 JAR（7,326 单元）**：全集 **0 语法错**、
  **0 反编译 stub**，单元级干净率达 **99.1%（7,261 / 7,326）**。其中 8 个库
  （`xz-1.9`、`jheaps-0.14`、`asm-9.7`、`asm-tree-9.7`、`asm-analysis-9.7`、
  `asm-commons-9.7`、`antlr4-runtime-4.13.1`、`RoaringBitmap-1.0.6`）整树重编译
  **100.0%** 干净并通过外部 `java -Xverify:all`（0 校验错误）；其余 5 个重泛型/数值/AST 库
  （`bcprov-jdk18on` 99.9%、`apfloat` 99.4%、`javaparser-core` 98.0%、`jgrapht-core`
  97.5%、`hipparchus-core` 96.0%）共有 65 个失败单元，集中在深层泛型 witness 推导、enum
  重载与跨包可见性边界。
- **8 个真实生产 Android APK（55,390 类，12 个 DEX 035–039 条目）**：`dex2jar`
  Stage A 共翻译 290,978 个实体 DEX 方法（总计 304,754），产出 **0 个类壳**、**0 个
  DEX 方法 stub**、**0 例 JVM `VerifyError` / `ClassFormatError`**（55,286 类校验
  `ok`，104 类因引用 `android-34.jar` 之外的扩展 SDK 而记 `missing_dep`）。Stage B 输出
  55,390 / 55,390 个 `.java` 文件（0 个整类 stub 文件），**99.72%**（290,163 / 290,978）
  实体方法完成结构化还原且 `javac` **0 语法错**。
- **复杂 Java 8–21 与外部容器套件**：`./test/complexjar` 全 7 项测试与 `./test/external`
  全量 WAR/AAR/EAR/APK/AAB/APKS/XAPK/APKM/DEX/JMOD/JImage 评测全部通过。完整逐包表格与
  失败分桶见 [BENCHMARK.md](BENCHMARK.md)。

## v0.4.0 验证

全部 **38 个历史 JAR 的固定基线差分未检出回归**：原本可完整编译的 20 个包全部保留，
当前 26 个包完整编译成功；基线既有缺陷和 4 个方法 stub 保持可见。
详见[逐包结果及复现方法](docs/historical-jar-audit.md)。

**250 项隔离语义往返**分别记录编译、JVM 校验、stub 与运行结果一致性，重建类路径不含
原始应用类。手动 extended workflow 运行 JDK 语义与历史审计；required PR CI 运行封闭的
纯 Go 算法、race、coverage 和固定语料门禁。这些检查不证明全部库方法行为等价；完整说明见
[实现与剩余边界](docs/decompiler-semantic-audit.md)。

## 历史评测（v0.3.0）

以下为 v0.3.0 在 2026-09-05 发布的历史数据，不作为当前版本的验收结果或行为等价证明。

在 34 个真实流行 jar（18,759 个摊平单元）上，走「反编译 → `javac --release 8` 重编译 → 重打包 → JVM 校验」：

- **单元级干净率 100%** —— **18,759 / 18,759** 个摊平单元（`Outer$Inner.java`）**零 `javac` 错误**可重编译，且全 34 jar **语法错为 0**
  （CI 硬断言把关，任何类型错都无法被词法错遮蔽）。
- **34 个库全部完整往返** —— 反编译 → 重编译 → 重打包 → 外部 JVM `-Xverify:all` 逐类校验全通过
  （codec 经调用差分与原始 jar 逐字节一致），锁进 `provenClean`。
- **14 / 14 自托管算法**（MD5 · SHA-256 · CRC32 · 快排 · Base64 · HeapSort · KMP · SwitchFSM ·
  TryFinally · UnionFind · DiamondTryCatch · DiamondTryFinally · ForContinue · ComputeIfAbsent）往返**逐字节一致**。
- **三方横评第一**（原 8 jar 对照集）—— 单元级干净率 **100%**，高于 Vineflower 1.10.1（90.8%）与 CFR 0.152（79.8%），8 个 jar 对两方全胜。

完整方法学、逐 jar 表格与复现命令见 [BENCHMARK.md](BENCHMARK.md)。

### 复杂 JAR 语料

另有一套 CI 强制的复杂 JAR 语料，覆盖历史 Java 8 库之外的语言目标：Java 21 的
record/sealed/模式 switch/switch 表达式、控制流压力样例、Java 8 enum 常量体、
100 个类的规模 JAR、多版本 JAR、模块化 JAR，以及打包后的非规约样例。每个用例都会
反编译、整树重编译、`java -Xverify:all` 校验，并与原始程序输出做行为对比。清单、
已修复缺陷与剩余边界见 [test/complexjar/REPORT.md](test/complexjar/REPORT.md)。

## 安装

```bash
# 命令行
go install github.com/yaklang/javajive/cmd/javajive@latest

# 作为库
go get github.com/yaklang/javajive@latest
```

或从源码构建：

```bash
git clone https://github.com/yaklang/javajive
cd javajive
go build -o javajive ./cmd/javajive
```

需要 Go 1.22+。

### 构建标签（`javajive_full_jdk`）

默认构建下，JavaJive 仅内嵌精简后的 JDK 元数据目录（`classparser/jdk_metadata_catalog.json.zst`，约 132 KiB，完整保留 JDK 8/9/11/16/17/21 的核心方法表、泛型签名、异常表、Throwable 继承树与引用类型继承树），**默认不内嵌** 7.7 MiB 的完整 JDK 字节码包（`jdk_constructor_code.bundle.zst`）。这可以为 `yaklang` 等下游集成方直接节省约 8.4 MiB 的二进制与压缩包体积，同时保持反编译可读性、类型推导与 SSA 静态分析质量。

如果需要在无外部 JDK 声明解析器的离线场景下启用严格的 `javac` 无损重编译构造捕获与注解保留证明，可通过 `javajive_full_jdk` 构建标签开启完整内嵌包：

```bash
go build -tags javajive_full_jdk -o javajive ./cmd/javajive
go test -tags javajive_full_jdk ./classparser
```

运行时可通过 `javajive.HasEmbeddedJDKConstructorBundle()`（或 `javaclassparser.HasEmbeddedJDKConstructorBundle()`）检查当前二进制是否包含完整 JDK 字节码包。更多细节见 [classparser/jdk_metadata_catalog.md](classparser/jdk_metadata_catalog.md)。

## 命令行

```text
javajive <command> [arguments]

Commands:
  decompile   反编译 .class、Java 归档、JDK 运行时镜像、DEX/APK/APKS/XAPK/APKM/AAB 或目录为 Java 源码
  dex2jar     将 DEX/APK/APKS/XAPK/APKM/AAB 转为确定性 JAR
  jimage2jar  将 JDK 运行时镜像（lib/modules、.jimage）转为 JAR 视图
  inspect     只读盘点 Java 归档与 Android 容器
  classinfo   打印 .class 文件结构（版本、字段、方法）
  serial      Java 序列化工具（子命令：tojson、fromjson）
  version     打印版本
  help        显示帮助
```

输入先按内容魔数识别，其次按归档结构，最后才回退到扩展名；因此改名后的文件仍可处理。

| 输入 | 处理方式 |
| --- | --- |
| `.class`、目录 | 单 class，或递归反编译目录中的 `.class` |
| `.jar` / `.war` / `.ear` / `.zip` | Java 归档；嵌套的 `.jar`/`.war`/`.ear`/`.par`/`.jmod`/`.zip` 会就地反编译 |
| `.aar` | Android 库归档；`classes.jar` 与 `libs/*.jar` 会反编译 |
| `.par` | Java 归档（ZIP 无更强标记时按扩展名回退） |
| `.jmod` | JDK 模块镜像；自动剥离 4 字节 `JM\x01\x00` 头 |
| `.jimage` / `$JAVA_HOME/lib/modules` | JDK 9+ 运行时镜像；转换为 package-layout 的 JAR 视图。支持未压缩、zlib `zip` 与 `compact-cp` 资源 |
| `.dex` | 裸 DEX |
| `.apk` | 根目录的 `classes.dex`、`classes2.dex`…… multidex 条目 |
| `.apks` / `.xapk` / `.apkm` / `.apkx` | 嵌套 split APK；存在 `universal.apk` 时优先使用 |
| `.aab` | Android App Bundle；翻译每个 `<module>/dex/classes*.dex` |

`--structured` 会把 Java 归档拆成 `sources/`、`resources/` 与逐字节保留的 `archives/`。
flat 与 structured 导出共享同一套请求级取消、字节/条目、parser work、输出和
multi-release target 策略；单个条目的读取、路径或写入失败会返回错误，不会留下部分
产物却报告成功。
Android 容器始终输出翻译后的源码树。

JImage 会先转换为 package-layout 的 JAR 视图：class 资源按 package 路径导出，
`module-info.class` 与非 class 资源保留模块前缀。支持未压缩、zlib（`zip`）与
`compact-cp`（常量池字符串共享）资源，也支持 big-endian 镜像。完整 JDK 镜像包含
数万个 class，建议先用 `inspect` 或 `JImageToJar`。

### decompile

```bash
# 单个 class：默认输出到 stdout，可用 -o 写文件
javajive decompile Foo.class
javajive decompile -o Foo.java Foo.class

# 归档：默认输出到 "<输入>.src" 目录，可用 -o 指定
javajive decompile app.jar
javajive decompile -o ./app-src app.war

# 结构化归档导出：sources/、resources/ 与保留原字节的 archives/
# （WEB-INF/lib、EAR/lib、AAR classes.jar 与 fat-JAR 依赖都会就地反编译）
javajive decompile --structured -o ./app-src app.war

# 归档内 class 相互隔离：畸形 class 或未来版本 class 会生成带诊断的 fallback
# .java 条目，其余 class 继续导出。structured 报告会标记每个 class 为
# complete / partial / fallback，并携带 stub 方法与诊断信息。

# AAR 与 JMOD 识别后按普通归档处理
javajive decompile -o ./aar-src library.aar
javajive decompile -o ./jmod-src java.base.jmod

# JDK 运行时镜像：class 按 package 路径导出；
# module-info.class 与非 class 资源保留模块前缀
javajive decompile -o ./jdk-src /path/to/jdk/lib/modules

# DEX 或 Android 容器：使用原生 DEX-to-JAR 流程，再反编译结果
# 默认输出目录为「<输入>.src」
javajive decompile classes.dex
javajive decompile -o ./app-src app.apk
javajive decompile -o ./app-src app.apks
javajive decompile -o ./app-src app.xapk
javajive decompile -o ./app-src app.aab

# 完整恢复：先 stub 不支持的方法，再为仍无法 lower 的有效 class 输出可追踪 shell。
javajive decompile --best-effort -o ./app-src app.apk

# 窄恢复：仅将已识别的方法级能力缺口替换为抛异常 stub。
javajive decompile --stub-methods-only -o ./app-src app.apk

# 目录：递归反编译其中的 .class（必须用 -o 指定输出目录）
javajive decompile -o ./src ./classes

# 单 class/目录的模式选择，以及在 R8/混淆 stripped 场景下保留未证明可读源码：
# compatibility（默认）兼顾可读性与恢复；precision 执行更严格的证明校验。
javajive decompile --mode precision Foo.class
javajive decompile --mode compatibility --retain-unproved -o ./src ./classes

# 超大生成方法：显式提高单方法分析预算。
# 大于 1,000,000 的取值同时按比例放大图/扫描上限。
javajive decompile -analysis-budget 2000000 Big.class
javajive decompile -analysis-budget 2000000 -o ./app-src app.jar
```

### dex2jar

```bash
javajive dex2jar -o classes.jar classes.dex
javajive dex2jar -o app.jar app.apk
javajive dex2jar -o app.jar app.apks
javajive dex2jar -o app.jar app.aab

# 完整 class 级恢复
javajive dex2jar --best-effort -o app.jar app.apk

# 仅 stub 已识别的不支持方法
javajive dex2jar --stub-methods-only -o app.jar app.apk
```

### jimage2jar

```bash
# 将 JDK 9+ 运行时镜像转换为 package-layout 的 JAR 视图，不反编译全部 class
javajive jimage2jar -o jdk.jar /path/to/jdk/lib/modules
```

输入类型按文件魔数而非扩展名识别，输出为可复现的 JAR。默认转换严格且事务性：
任一 class 或方法不受支持、或输入损坏时，整次转换失败且不产出 JAR。
`--stub-methods-only` 仅将已识别的方法级能力缺口替换为 verifier-safe 的
`UnsupportedOperationException` stub。`--best-effort` 在此基础上，对仍无法 lower
的有效 class 使用全新 builder 输出保留声明的 shell；必要时继续退化为精简元数据或
最小 shell。若 superclass/interface 只能生成最小 shell，其依赖 class 也会递归降级。
无法可信表示的静态初始化值会替换或合成抛异常 `<clinit>`，不会静默暴露 null/0。

部分成功返回 nil error、CLI 退出码为 0，状态为 `partial`；`complete` 表示没有降级。
部分 JAR 包含确定性的 `META-INF/javajive/diagnostics.json`；class 恢复还会写入受限、
版本化的 `JavaJiveRecovery` 属性，反编译后显示为开头的
`// javajive recovery: ...` 注释。诊断字段、记录数与总 payload 均有上限；若明细被
截断会保留显式 `diagnostics.truncated` 记录，而 summary 仍保留真实降级总数。部分产物不代表语义等价。容器损坏、whole-file
校验失败、未知格式、资源超限和内部错误仍然终止。所有模式都先写同目录临时文件，
再原子替换目标文件。

### 原生 DEX/APK 支持边界

原生 DEX 转换仍是**严格的垂直切片**，并非通用 Android 应用转换器。已测试范围覆盖
DEX 035、037、038、039 中 `map_list` 证明不含 call-site、method-handle 或
hidden-API 段的输入，包括 annotation、debug 元数据、`SourceFile`、普通
int/引用控制流、字段与 invoke、`new-instance`/构造器配对、数组与 filled-array
字面量、`packed-switch`/`sparse-switch`、monitor、try/catch、long/float/double
以及带 static/default 方法的接口。生成 class 会经过解析测试与 JVM 校验。

暂不支持作为方法体翻译：wide/float 元素的 `filled-new-array`；DEX 038+ 动态调用与
方法常量；CompactDex；APK 资源或原生库。使用 `--stub-methods-only` 时，仅因已识别
opcode/表示能力缺口而无法翻译的方法会变成显式抛异常 stub；`--best-effort` 还会用
带诊断的 class shell 恢复 class-local lowering/发射失败。容器损坏、DEX
header/table/verifier 错误、未支持版本或未解析 section、资源超限与内部错误永远
不会被 shell 掩盖。

Android 容器的处理规则：

- `.apk` 只翻译根目录规范命名的 `classes.dex`、`classes2.dex`……条目。
- `.apks` / `.xapk` / `.apkm` / `.apkx` 会遍历嵌套 `.apk`；存在 `universal.apk`
  时优先使用，无 DEX 的资源型 split 会跳过。跨 split 完全相同的 class 会合并，
  定义冲突则整个转换失败。
- `.aab` 会翻译 `base` 与各 feature 模块中的每个 `<module>/dex/classes*.dex`。

严格模式下，所有选中的 DEX 必须事务性地全部成功，否则不生成 JAR。恢复模式可在
容器解析与 whole-file 校验成功后生成可追踪的 partial JAR；跨越这些边界的输入可先用
`inspect` 分析。

容器默认上限：单个 DEX 256 MB、单个归档/APK 512 MB、DEX 总量 512 MB、128 个 DEX、
512 个嵌套 APK、嵌套 APK 总量 2 GB。更大的包可通过 `DexOptions` 字段提高上限。

[`testdata/external`](testdata/external/README.md) 下的真实样本包括 Tomcat WAR、
bundletool APK/AAB/APKS（含 181 个嵌套 APK 的 split 包）、AndroidX AAR、
Androguard/Apktool/dex2jar 样本，以及合成的 XAPK/APKM/EAR。这些真实世界大样本
测试属于显式本地评测（`JAVAJIVE_EXTERNAL_EVAL=1`），不进入默认 PR CI；普通 CI
只保留小型合成容器回归与 no-panic 检查。Fuzz 种子覆盖分类器、
JImage/compact-cp 读取、`inspect` 与 Android 容器解析。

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
# 序列化二进制 → JSON（-hex 表示输入是十六进制字符串，- 表示从 stdin 读取）
javajive serial tojson dump.bin
printf 'aced000574000568656c6c6f' | javajive serial tojson -hex -

# JSON → 序列化二进制（默认输出 hex；-o 写文件时输出原始字节）
javajive serial fromjson dump.json -o out.bin
javajive serial fromjson dump.json          # 打印 hex
```

## 作为库使用

推荐使用统一门面包，一个 import 即可覆盖四类能力：

```go
import (
    "os"

    "github.com/yaklang/javajive"
)

// 在内存中转换 DEX/APK/APKS/XAPK/APKM/AAB 字节
jarBytes, report, err := javajive.DexToJar(dexOrContainerBytes, javajive.DexOptions{})
if err == nil {
    err = os.WriteFile("app.jar", jarBytes, 0o644)
    _ = report.Classes
}

// 转换文件并原子写入 JAR
report, err = javajive.DexFileToJar("app.apk", "app.jar", javajive.DexOptions{})

// 经私有临时 JAR 转换，并直接反编译到源码目录
err = javajive.DecompileDEXFile("classes.dex", "app-src", javajive.DexOptions{})

// 反编译单个 class（默认或类型化选项）、Java 归档或 JDK 运行时镜像
src, err := javajive.Decompile(classBytes)
res, err := javajive.DecompileWithOptions(classBytes, javajive.DecompileOptions{
    Mode: javajive.Compatibility,
})
err = javajive.DecompileArchive("app.jar", "app-src")
err = javajive.DecompileArchive("/path/to/jdk/lib/modules", "jdk-src")

// 将 JDK 运行时镜像转换为 JAR 视图，或直接读取单个资源
err = javajive.JImageToJar("/path/to/jdk/lib/modules", "jdk.jar")
image, err := javajive.OpenJImageFile("/path/to/jdk/lib/modules")
if err == nil {
    objectClass, readErr := image.Read("java.base/java/lang/Object.class")
    _ = objectClass
    _ = readErr
    _ = image.Close()
}

// 解析 class 结构
obj, err := javajive.ParseClass(classBytes)
_ = obj.GetClassName()

// 序列化：二进制 → JSON → 二进制
objs, _ := javajive.ParseSerialized(raw)          // 或 ParseSerializedHex(hexStr)
jsonBytes, _ := javajive.SerializedToJSON(objs...)
restored, _ := javajive.SerializedFromJSON(jsonBytes)
out := javajive.MarshalSerialized(restored...)
```

### 统一接口

| 函数 | 作用 |
|---|---|
| `Decompile(classBytes) (string, error)` | 反编译单个 `.class` 字节 |
| `DecompileWithOptions(classBytes, options) (DecompileResult, error)` | 使用类型化 `DecompileOptions`（`Mode`、`RetainUnprovedSource`、`DisableRewriteScheduler`、`Trace`）反编译单个 `.class` |
| `DecompileFile(path) (string, error)` | 从磁盘反编译单个 `.class` |
| `DecompileWithResolver(classBytes, resolve)` | 带「类字节解析器」的反编译 |
| `DecompileArchive(src, dst) error` | 将 Java 归档或 JDK 运行时镜像反编译到目录 |
| `DecompileArchiveWithAnalysisBudget(src, dst, budget) error` | 带显式单方法分析预算的归档/JImage 反编译 |
| `DecompileArchiveWithOptions(src, dst, options) (ArchiveReport, error)` | 带结构化/扁平导出与预算选项的归档/JImage 反编译 |
| `JImageToJar(src, dst) error` | 将 JDK 运行时镜像转换为确定性 JAR 视图 |
| `OpenJImageFile(path) (*JImageReader, error)` | 打开 JDK 运行时镜像并直接读取资源 |
| `ClassifyInput(data, name) ContainerKind` | 按 magic、归档结构、扩展名分类输入 |
| `ClassifyInputFile(path) (ContainerKind, error)` | 不加载整个归档即可分类文件 |
| `DexToJar(input, options) ([]byte, DexReport, error)` | 严格转换 DEX/APK/APKS/XAPK/APKM/AAB 为确定性 JAR |
| `DexToJarWithOptions(input, convertOptions) ([]byte, DexDetailedReport, error)` | 显式 strict/best-effort 转换并返回 stub 诊断 |
| `DexFileToJar(src, dst, options) (DexReport, error)` | 严格转换文件并使用原子临时 JAR |
| `DexFileToJarWithOptions(src, dst, convertOptions) (DexDetailedReport, error)` | 带策略的文件转换与原子替换 |
| `DecompileDEXFile(src, dst, options) error` | 经私有临时 JAR 转换并反编译 DEX/Android 容器 |
| `DecompileDEXFileWithAnalysisBudget(src, dst, options, budget) error` | DEX/Android 容器转换并带预算反编译归档 |
| `DecompileDEXFileWithPolicy(src, dst, convertOptions, budget) (DexDetailedReport, error)` | 带策略的 DEX/Android 转换与反编译 |
| `DecompileDEXFileWithArchiveOptions(src, dst, convertOptions, archiveOptions) (DexDetailedReport, error)` | 带策略与显式归档反编译选项的 DEX/Android 转换与反编译 |
| `ParseClass(classBytes) (*ClassObject, error)` | 解析单个 `.class` 字节 |
| `ParseClassFile(path) (*ClassObject, error)` | 从磁盘解析单个 `.class` |
| `ParseSerialized(raw) ([]JavaSerializable, error)` | 解析序列化流 |
| `ParseSerializedHex(hexStr) ([]JavaSerializable, error)` | 解析十六进制编码的流 |
| `MarshalSerialized(objs...) []byte` | 将对象重新编码为线格式 |
| `MarshalSerializedHex(objs...) string` | 重新编码为十六进制 |
| `SerializedToJSON(objs...) ([]byte, error)` | 对象 → JSON |
| `SerializedFromJSON(raw) ([]JavaSerializable, error)` | JSON → 对象 |

也可直接使用子包（高级用法）：`classparser`、`classparser/jarwar`、`dex2jar`、`serialization`。

## 与上游 yaklang 的差异

为保持便携与精简，相对 yaklang 上游做了取舍。完整映射与迁移指南见
[MIGRATE.md](MIGRATE.md)。

| 方面 | yaklang（上游） | JavaJive |
|---|---|---|
| 反编译器 ANTLR 安全网 | 用 ANTLR Java 语法对生成源码二次校验，失败时把成员降级为桩 | 移除（重量级依赖）；校验改为 no-op，直接输出结果 |
| 支撑层（`utils`/`codec`/`log`/`go-funk`） | 共享 monorepo 包 | `internal/` 下最小自包含实现 |
| `yso` gadget 生成器 | 包含 | 不包含 |
| 字符串字面量字符集恢复（`MatchMIMEType`） | 可选 GBK/GB18030 恢复 | 降级为 no-op（绝大多数场景行为不变） |

第三方依赖被收敛到一小组纯 Go 库（`gobwas/glob`、`go-viper/mapstructure`、
`samber/lo`、`tidwall/gjson`、`segmentio/ksuid`、`yeka/zip` 及若干 `golang.org/x/*`）。

## 测试

```bash
go test ./...                 # 单元测试 + JDK 交叉测试（无 JDK 时自动跳过）
go test ./... -race           # 无数据竞争（linux）
go test ./test/cross/ -v      # 仅 Java 交叉测试（需 PATH 上有 javac/java）

# 显式真实大语料/JImage 集成评测（默认 PR CI 不跑）
JAVAJIVE_EXTERNAL_EVAL=1 go test ./test/external
JAVAJIVE_JIMAGE_INTEGRATION=1 go test ./jimage ./test/external
```

JDK 交叉测试会在测试时编译真实 Java 产物并用 JavaJive 验证；无 JDK 时自动 `t.Skip`。
[非规约 CFG 专题语料](test/cross/testdata/irreducible/README.md) 还会固定生成的 class、
精确 CFG 拓扑、人工审阅的等价 Java、重编译后的 JVM 验证及运行时等价性。对于受支持的
普通边、非构造器区域，JavaJive 会输出确定性的状态机；不承诺恢复原始源码或相同字节码。
harness 与 CI 的工作方式见 [HARNESS-WORKFLOW.md](HARNESS-WORKFLOW.md)。

## 包结构

```text
javajive.go      统一门面包（import "github.com/yaklang/javajive"）
serialization/   Java 序列化/反序列化（源自 yaklang common/yserx）
classparser/     class 解析与反编译器（源自 yaklang common/javaclassparser）
dex2jar/         原生 DEX / APK / APKS / XAPK / APKM / AAB 翻译器
jimage/          JDK 9+ 运行时镜像（.jimage / lib/modules）读取器
cmd/javajive/    命令行入口
internal/        裁剪后的自包含支撑层（log / codec / funk / utils / filesys / ...）
test/cross/      基于 JDK 的交叉测试（javac/java）
test/complexjar/ 现代 Java 8–21 与非规约 CFG 端到端语料测试
test/external/   WAR / AAR / EAR / APK / AAB / JMOD / JImage 真实容器评测
site/            部署到 GitHub Pages 的静态落地页
```

## 许可

[MIT](LICENSE) © 2026 VillanCh。JavaJive 衍生自
[yaklang](https://github.com/yaklang/yaklang)。
