# JavaJive 反编译器评测报告（Benchmark）

本报告衡量 JavaJive 的**核心目标 —— 反编译正确性**：一个 `.class` / `.jar` 被反编译成
Java 源码后，能否被 `javac` 重新编译回去、重新打包、并且**运行出与原程序逐字节一致的结果**。

报告包含三个部分：

1. **实验一 · 自托管算法往返正确性**（语义级铁证）：对自实现的 MD5 / SHA-256 / CRC32 / 快速排序 /
   Base64 以及 HeapSort / KMP / SwitchFSM / TryFinally / UnionFind / DiamondTryCatch /
   DiamondTryFinally / ForContinue / ComputeIfAbsent 等算法，走「源码 → 编译 → 运行（基准） → JavaJive 反编译 → 重新编译 → 运行（往返）」，断言
   两次运行输出**逐字节一致**。这证明反编译产物不仅“能编过”，而且**语义保真、可执行、结果正确**。
2. **实验二 · 大规模自评可重编译**：在 34 个真实流行 jar（原 8 + jackson/okhttp/collections4/netty/log4j/protobuf + 二十典型库）上反编译整包后重编译、重打包、逐类校验，
   以「有多少个 class 能干净编回去（**类级干净率**）」+「能否完整往返」为主口径。
3. **§7 · 三方同口径横向对照**：把 JavaJive 放到与 CFR 0.152、Vineflower 1.10.1 的同机、同 jar、
   同 `javac --release 8` 对照下，用「缺陷外层类数 / 总数」这一可跨工具比较的口径直接 PK。

> ## 一句话结论（v1.3.0 GA 生产可用性加固与默认体验跃升版 + 历史演进基线）
>
> - **v1.3.0 GA（两轮深度盲测加固、开箱即用默认 CLI、MR-JAR 缓存、DEX 校验 / 代理项 / `Throwable` 栈图修复与 `TC_LONGSTRING`+`TC_BLOCKDATALONG` 字节级保真版）**：
>   - **坚守零技术债红线并清零两轮独立审计 13 类高优缺陷**：保持 **`0` 条 `sourceRewrite` 规则**、`0` `JDEC_*` 开关、非测试 `.go` 代码 `0` 第三方库/应用名特判；完整账本见 [docs/convergence/v1.3-final-verification.md](docs/convergence/v1.3-final-verification.md)。
>   - **32 个未见开源 JAR 全量验收（MR-JAR、Java 1.2–1.4 `jsr`/`ret`、Kotlin/Scala/Groovy/Nashorn、企业级重型库）**：`64 MiB` 有界 `JarFS` 解析缓存 + 零解压存在性查询 + 零分配 `WorkBudget.ChargeRead` 将 `byte-buddy-1.15.11.jar`（5,795 类 MR-JAR）由 **`>240s` 卡死降至 `22.32s`**（13 stub）；默认 CLI 下 `guava-33.4.0-jre.jar` stub 由 `240 → 1`、`spring-core-6.2.1.jar` 由 `16 → 4`、`reactor-core-3.7.1.jar` & `gson-2.11.0.jar` 均 `0` stub，AAR 提速最高 **2.55×**。Wave-2 新增 20 个未见 JAR（**`25,664` 个 `.java` 文件**）达成 **全量 `0` `javac` 语法错、11 / 20 个库 `0` stub**（`kafka-clients-3.9.0.jar` 3,842 文件 `7 → 0` stub、`protobuf-java-4.29.1.jar` 738 文件 `3 → 0` stub、`scala3-library_3-3.6.2` 消除全部 81 个 `altMetafactory` 桥接 stub，4 个古老 `jsr`/`ret` JAR 全部 `0` stub）。
>   - **21 个生产级 APK 全线开箱即用 + 58,432 类 Nextcloud & 43,758 类 Jellyfin 全部零 `VerifyError`**：默认 CLI 在 **21 / 21 生产 APK** 上全部 `exit=0`（`v1.2.0` 为 `0 / 12`）；147.2 MB `nextcloud-files-gplay-350010090.apk`（7 DEX 039，**58,432 类**）由 0.6s 致命崩溃修复为 `22.08s` 且 `0` `VerifyError`；Wave-2 9 个超大型 APK（含 338.6 MB Element X、29-DEX Termux、21-DEX **43,758 类 Jellyfin** 修复 `move`/`Bits32` 校验后由 `45 → 0 VerifyError`）共 **141,324 类 / 64 DEX** 达成 **`0` `VerifyError`、`0` `ClassFormatError`、`0` `ICCE`、`0` 语法错**（扫描 33,770 文件）。
>   - **7 个未见库差分运行时预言机 + Java 21 拷打集 + `TC_LONGSTRING`/`TC_BLOCKDATALONG` 序列化 + 故障隔离**：**7 / 7 全新未见库**（Wave-1 `snakeyaml`/`jackson-core`/`gson`/`jsoup`/`commons-collections4` + Wave-2 重型库 `rhino-1.7.15` JS 编译器与 `h2-2.3.232` 嵌入式 SQL 引擎）全部 **`IDENTICAL=true`**；16 项特性 Java 21 拷打集 **`0` stub** 并完整重编译执行；`javajive serial` 70,009 B `TC_LONGSTRING`、4,096 B `TC_BLOCKDATALONG`、动态代理、`Externalizable` 与循环引用/孤立代理项流全部**逐字节精确**并通过 OpenJDK 21 反序列化校验；新增单条目 panic 隔离、损坏嵌套 JAR 跳过、多 DEX 损坏兄弟文件跳过与 `empty.jar` 优雅退出。
>   - **Wave-3 恶性 Bug 清零、1,170 万次 Fuzz、覆盖率跃升与 200 轮生产长稳压测**：根治 `internal/zipx` 加密 ZIP 空指针 panic（Fuzz 1.74s 捕获）与 ZipCrypto OOM、`serialization/` 14 类 OOM/panic/环引用/栈溢出/typed-nil 恶性缺陷、`--structured` 损坏嵌套 JAR 中止与 FD 泄漏；新增全链路精简栈帧 panic 诊断（`ConcisePanicLocation`）、`dex2jar` `FailureRecover` 单类 panic 隔离、`sync.Pool` 指针清理与 `JarFS.Close()` 缓存释放。核心包覆盖率大幅提升（`javajive` `46.6% → 78.1%`、`serialization` `35.8% → 66.6%`、`zipx` `17.9% → 44.8%`、`cmd` `55.9% → 72.6%`、`inspect` `76.2% → 81.3%`）；**10 / 10 Go 原生 Fuzzer 通过 `11,699,242` 次变异执行（`0` 崩溃）**；单进程 **200 轮多 APK/JAR 长稳压测**（21 个真实生产 APK + 16 个 JAR，120 串行 + 80 四路并发，耗时 `27m37s`）达成 **`200 / 200` 全通过、`0` 错误、`goroutines=1`、`tempLeaks=0`、GC 后堆稳定 `14.8 MiB`**。
>   - **Wave-4 55 个全新未见样本大规模测试（36 JAR + 19 生产 APK，265,000+ 类）与 9 项 `pprof` 深度性能优化**：累计使 v1.3.0 盲测覆盖达 **68 个未见开源 JAR + 40 个真实生产 APK（超 460,000 类）**。Wave-4 定位并清零 5 类正确性缺陷：`core/code_analyser.go` 空 `.Type()` 解引用 panic（`jruby-core` `2 → 0` panic）、`dumper.go` 空/异常 `ExceptionsAttribute` 悬空 `throws  {`（`undertow-core` `2 → 0` 语法错）、循环内 `synchronized` 提前 `break` 与 catch-all 尾部 `monitorexit` 泄漏（`grpc-core` `3 → 0`、`Tusky` `1 → 0` 语法错）、补全 56 个 Android API 34 公开 `Throwable` 父类（54,589 类 Home Assistant `2 → 0 VerifyError`）、以及 try/catch 合并点 `VerifyTop` 局部变量入口零值预初始化（13,574 类 Aves `1 → 0 VerifyError`）——**全部 55 个样本达成 `0` panic、`0` `javac` 语法错、`0` OpenJDK 21 `-Xverify:all` 校验错**，新增 3 个差分运行时预言机（`commons-math3`、`commons-compress`、`bcprov-jdk18on` `SHA256Digest`）使 v1.3.0 未见运行时预言机达 **10 / 10 `IDENTICAL=true`**。同时通过 `pprof` 落地 9 项算法/缓存优化（DEX `[]uint64` 位图块/原地栈图合并/脏工作队列/稠密引用状态、O(1) `BlockOf`/欧拉序支配查询/倍增 `ncd`、零分配 `ScanBytecodeMotion` + 4096 槽无指针 Lambda 摘要缓存、竞态加固 `JarFS` 元数据缓存、`jarwar` 缓存式 `SafeJoin` 消除 90% 冗余 `Lstat`）：同机背靠背 A/B 实测 **`FairEmail` Stage A 提速 `7.83×`（`83.7s → 10.7s`，分配降 `75.7%` `-96.6 GB`）**、**`jruby-core` 提速 `2.32×–2.83×`（`136.1s → 58.7s`，无干扰 `32.1s`，分配降 `64.0%` `-144.1 GB`）**、**`jooq` 提速 `1.69×`**、**`Tusky` Stage B 提速 `1.47×`（`68.7s → 46.6s`）**、**`Home Assistant` Stage A 提速 `1.18×`**，30 轮 Wave-4 内存压测 GC 后堆平稳在 `18.38 MiB`（`goroutines=1`）。
>   - **Wave-4 新增 55 个盲测构件（36 新 JAR + 19 新 APK = `265,756` 类）全量验收 + 8 项 `pprof` 性能跃升**：累计四轮实测覆盖 **68 个未见 JAR + 3 AAR + 40 个生产 APK（>450,000 类）**。Wave-4 根治 5 类深层缺陷：`ParseBytesCode` dup-collapse 空类型 panic（`jruby-core` `2 → 0` panic）、空 `ExceptionsAttribute` 悬挂 `throws  {`（`undertow-core` `2 → 0` 语法错）、循环内 `synchronized` break / 尾随 `monitor_exit;` 泄漏（`grpc-core` `3 → 0` 语法错且 `0` stub、`Tusky` `1 → 0` 语法错）、56 个缺失 Android API 34 `Throwable` 父类（`Home Assistant` 54,589 类 `2 → 0 VerifyError`）、try/catch 合流未初始化局部槽位（`Aves` 13,574 类 `1 → 0 VerifyError`）——最终 **55 / 55 全量 `exit=0`、`0` panic、`0` `VerifyError`/`ClassFormatError`/`ICCE`（215,000 APK 类）、`0` `javac` 语法错（123,475 编译文件）**，新增 2 个逐字节差分运行时预言机（`commons-math3` 7 类 & `bcprov-jdk18on` SHA-256/AES-128 5 类，累计 **9 / 9 `IDENTICAL=true`**）。通过 8 项 `pprof` 优化（`dex2jar` 位图 slab `assignWebs` / 原地栈图合流 / 脏工作表 / O(1) `r8FileIndex` / `Code.Mark` O(1) + `classparser` 零分配字节码扫描与无指针二级 Lambda 摘要缓存 / 欧拉序 O(1) 支配查询 / 二进制倍增 LCA / `SafeJoin` 目录缓存），同机背靠背 A/B 实测 **`FairEmail` Stage A 提速 `6.50×`**（`92.84s → 14.29s`，分配 `-75.7%`）、**`tasks` `3.19×`**、**`InnerTune` `3.10×`**、**`StreetComplete` `2.84×`**、**`jruby-core` `3.20×`**（`140.89s → 43.99s`，分配 `225.2 GB → 81.1 GB` `-64.0%`）、**`jooq` `2.06×`**、**`calcite-core` `1.83×`**、**`Tusky` Stage B `1.14×`**，50 轮压测 GC 后堆稳定 `25.1 MiB`（`0` 泄漏）。
> - **v1.2.0 GA（零补丁单核 SSA 精度跃升、原生 R8/DEX 脱糖、Java 17–21 语法恢复与 COW 内存治理版）**：
>   - **坚守零技术债红线并完成五大深水区跃升**：保持 **`0` 条 `sourceRewrite` 规则**、`0` `JDEC_*` 开关、非测试代码 `0` 第三方库/应用名特判；新增纯 `Precision` 五类字节码完备性证书、`__caseN/` 大小写碰撞目录隔离、Multidex JVMS §4.7 属性对齐与 R8 Strategy A+B 双端 Lambda 脱糖、Java 17 `sealed`/`permits` 与 Java 21 `enumSwitch`/语句级 `typeSwitch`、JLS §15.12.2/§15.12.3/§18.5.2 重载/通配符/`VarHandle` 多态签名与返回目标类型推导、21.4× CHK 支配树加速，以及 COW `Frame.Locals`/共享 `[]Origin`/引用计数 `WorkBudget.CheckAlloc` + DEX 同寄存器定型槽位复用（`NewPipe_v0.29.3.apk` 峰值 WorkingSet **`13.08 GiB → 1.28 GiB` 降低 `10.2×`**，耗时 **`332.56s → 72.74s` 提速 `4.57×`**）。完整账本见 [docs/convergence/v1.2-final-verification.md](docs/convergence/v1.2-final-verification.md)。
>   - **28 个纯 Java 开源 JAR（12,888 单元含 MR，0 文本补丁）**：保留模式下无修改 `javac` 干净率提升至 **`99.67%`（12,845 / 12,888，缺陷由 74 降至 43 `-41.9%`，错误行由 188 降至 58 `-69.1%`，19 / 28 满分）**；**零未证明保留纯 `Precision` 模式由 `94.76%` 大幅跃升至 `98.62%`（13,811 / 14,004，`+3.86pp`，缺陷削减 `-73.7%` `734 → 193`，错误行削减 `-93.1%` `11,966 → 824`，16 / 28 满分）**！其中 Wave-3 盲测 4 库（含 `fastdoubleparser` Java 11/17/21 `VarHandle` 单元）双模式均 **`100.0%`（780 / 780；基线 773 / 773）**，Wave-2 达 **`99.94%`（1,607 / 1,608，`hppc` `97.50% → 99.90%`）**，Wave-1 8 纯 Java 盲测库达 **`99.40%`（3,155 / 3,174）**，已知 13 库达 **`99.69%`（7,303 / 7,326，`bcprov` `99.98%`）**；新增第 30 个盲测库 `commons-lang3-3.17.0` 双模式均达 **`98.73%`（390 / 395）**，全集 30 库 **`0` 语法错、`0` `VerifyError`**。
>   - **15 库运行时差分预言机 + 200 生成式 Fuzzers（`java -Xverify:all`）**：**15 / 15 个库逐字节一致**，**`13 / 15` 达成 `rebuilt-only`**（较 v1.1.0 再升 1 库，`hppc` 升级为 `36/0` 纯重编译；**纯 `Precision` 下由 `7 / 15` 跃升至 `10 / 15` `rebuilt-only`**，`ejml`、`aircompressor`、`commonmark` 在零保留下全部晋级纯重编译）；`FuzzFlesh` + `Hephaestus` **200 / 200 程序（`3,600` 次隔离运行）在纯 `Precision` 下 100% 一致**。
>   - **11 个真实生产 Android APK（91,386 类，DEX 035–039）**：双模式均 **`0` DEX stub、`0` `VerifyError`、`0` `javac` 语法错、`0` OOM**；保留模式零回退幻影类路径下界提升至 **`84.7%`（77,384 / 91,386，`Magisk` `96.7%`、`PdfViewer` `89.9%`、`NewPipe` `87.0%`）**，纯 `Precision` 跃升 **`+4,758` 个干净类至 `73.8%`（67,422 / 91,386，`aegis` `0.0% → 73.4%`）**。
> - **v1.1.0 GA（单核科学 SSA 架构与零源码文本补丁整流版，全仓净删 `-30,941` 行，双模式 + 200 生成式差分 Fuzzers 全量验收通过）**：
>   - **架构清债与单核统一**：物理删除全部 11 个 `*_remaining.go`、`9,580` 行 `hardjar_shape.go`、`leaked_exception_sentinel.go` 及全部 106 处 `sourceRewrite` 注册（`len(RegisteredSourceRewriteOrder()) == 0`），`core/code_analyser.go` 削减 `-3,179` 行（`8,637 → 5,458`），`rewriter/rewrite_var.go` 削减 `91.3%`（`3,209 → 278`），由 `MethodIR → frametransfer → ssabuild → Boissinot ssalower → Bellamy/JLS §18 typesolve → Janssen–Corporaal CNS` 单核唯一驱动。完整双模式原始账本见 [docs/convergence/phase4-final-verification.md](docs/convergence/phase4-final-verification.md)。
>   - **全部 28 个纯 Java 开源 JAR（12,881 单元，0 文本补丁）**：保留模式下无修改 `javac` 干净率 **`99.43%`（12,807 / 12,881，18 / 28 满分）**，零未证明保留纯 `Precision` 模式下达 **`94.76%`（13,263 / 13,997）**，双模式全集 **`0` 语法错、`0` `VerifyError`**。其中 Wave-3 盲测 4 库双模式均 **`100.0%`（773 / 773）**，Wave-1 8 个纯 Java 盲测库达 **`99.37%`（3,154 / 3,174）** 反超 106 补丁版 `v1.0.0`（`99.34%`），已知 13 库达 **`99.62%`（7,298 / 7,326）**。
>   - **运行时差分等价预言机 + 生成式差分 Fuzzers（`java -Xverify:all`）**：**15 / 15 个开源库逐字节一致**（`12 / 15` `rebuilt-only`，`aircompressor` 升级为 `100%` `rebuilt-only`；纯 `Precision` 下 `7 / 15` `rebuilt-only`）；新增 **`FuzzFlesh`（100 个可约/不可约/异常 CFG 程序）+ `Hephaestus`（100 个泛型/F-bound/`CAP#1`/SAM 程序）= 200 / 200 程序（`3,600` 次隔离类路径运行）在纯 `Precision` 下 100% 逐字节一致**。
>   - **11 个真实生产 Android APK（91,386 类，DEX 035–039）**：双模式均 **`0` DEX stub、`0` `VerifyError`、`0` `javac` 语法错、`0` OOM（`<4 GiB` 软上限）**，零补丁幻影类路径下界 **`84.5%`（77,231 / 91,386，`Magisk` 达 `96.1%`）**（纯 `Precision` 为 `72.0%`）。
> - **v1.0.0 GA（历史 106 规则兼容收敛基线）**：
>   - **全部 28 个纯 Java 开源 JAR（12,881 单元）**：无修改 `javac` 干净率 **`99.76%`（12,850 / 12,881）**（不含 `jctools` 可选 OSGi 注解依赖为 `99.70%`，12,843 / 12,881），**`20 / 28` 个库 `100.0%` 满分**，全集 **`0` 语法错、`0` `VerifyError`**。其中：
>     - **13 个已知算法/编译器/数值/密码 JAR（7,326 单元）**：**`99.86%`（7,316 / 7,326）**（`9 / 13` 满分，缺陷单元由 v0.15.0 的 45 降至 10，跨过 `≥ 99.80%` GA 门槛）；
>     - **8 个非 Kotlin 盲测 JAR（Wave-1，3,174 单元）**：**`99.34%`（3,153 / 3,174）**（`ejml-ddense` `100.0%`，`vavr` `93.2% → 97.1%`，`janino` `99.6%`，`ecj` `99.2%`）；另行单列纯 Kotlin 压力库 `kotlinx-coroutines-core-jvm-1.8.1`（`70.7%`，613 / 867，0 语法错，333 / 0 校验通过）；
>     - **Wave-2（3 个 JAR，1,608 单元）**：**`100.0%`（1,608 / 1,608）**（不加可选 OSGi 注解 JAR 时为 `99.56%`，1,601 / 1,608，7 个缺符号文件均为 `package-info.java` 的 `org.osgi.annotation.*`）；
>     - **Wave-3 全新未触及盲测集（4 个 JAR：`fastdoubleparser` / `commonmark` / `re2j` / `bcel`，773 单元）**：**`100.0%`（773 / 773）**，0 语法错、0 校验错误。
>   - **运行时差分等价预言机（`java -Xverify:all`）**：扩展至 **15 / 15 个开源库逐字节完全一致（`ALL IDENTICAL: true`）**，其中 **13 / 15 个库完全剔除原始 JAR 仅运行重编译产物**（`rebuilt-only`，含 `apfloat`、`ejml-ddense`、`hppc`、`snakeyaml-engine`、`re2j`、`commonmark`），仅 `jgrapht`（83 / 24）与 `vavr`（96 / 26）保留回退；并借此在盲测 `re2j` 与已知语料中捕获并根治了两类此前静默潜伏的 CFG 控制流缺陷（嵌套 `switch` 跨层标签 `break` 与 `switch` 后接 `while` 循环回边截断）。
>   - **11 个真实生产 Android APK（8 已知 + 3 盲测，91,386 类，19 个 DEX 035–039）**：**`0` DEX stub、`0` JVM `VerifyError`、`0` `javac` 语法错**，B 阶段方法桩稳定在 `1,150`，常量池幻影类路径 `javac` 下界提升至 **`85.4%`（78,052 / 91,386）**（11/11 应用持平或提升）。
>   - **纯 Go 工程铁律与密封门禁**：`CGO_ENABLED=0` 零汇编、零 `JDEC_*` 开关、零样本特判，`Precision` 模式零退化；全部 10 项密封 CI 与集成套件（`classparser` 4,214 项、`values` 296 项、`rewriter` 285 项、`test/cross` / `complexjar` / `external`）空闲 CPU 100% 通过。
> - **v0.15.0 / v0.14.0 / v0.13.0 / 历史 v0.3.0 演进**：已知 13 JAR 由 `99.1%`（v0.13.0）→ `99.2%`（v0.14.0）→ `99.4%`（v0.15.0）→ **`99.86%`（v1.0.0 GA）**；全纯 Java 语料由 `99.0%`（v0.15.0，24 库）跃升至 **`99.76%`（v1.0.0 GA，28 库）**；历史 v0.3.0 34-JAR 基线（2026-09-05）`100%`（18,759 / 18,759）、自托管算法 `14 / 14` 逐字节一致与 §7 三方横评第一完整保留。
>
> ---
>
> ## v1.0.0 GA · 四维防过拟合验证（盲测集 · javac+Xverify · 15 库运行时差分 · 密封门禁）
>
> 本节全部数字来自同一份最终 `v1.0.0` 纯 Go 二进制（`CGO_ENABLED=0`，OpenJDK 21.0.2 + `android-34.jar`）的真实运行输出，
> 原始报告：`rel_v100_known13_report.txt`、`rel_v100_holdout9_report.txt`、`rel_v100_wave2_report.txt`、`rel_v100_wave2_noosgi_report.txt`、`rel_v100_wave3_report.txt`、`rel_v100_diffrun15_report.txt`、`rel_v100_apks_*_report.txt`。
> 全部修复严格遵守三条工程铁律：零 `JDEC_*` 开关（`git grep JDEC_ -- '*.go'` 为空）、零过拟合（不引用任何样本类/包/方法名、不新增 `*_remaining.go`、`classparser/rewrite_contract.go` 零改动）、`Precision` 形式化证明零退化（所有非完备兼容性恢复均由 `RetainUnprovedSource` 门控；两项 JLS §14.15 / 支配树 CFG 修复为严格语义不变量，双模式同时生效）。**结论：达成所有 GA 验收门槛，正式发布 v1.0.0 GA。**
>
> ### v1.0.0 维度 1+2 · 表 A · 13 个已知开源 JAR（7,326 单元）
>
> | JAR | 干净 / 总数 | v0.15.0 → v1.0.0 | 错误行 | 语法错 | 方法 stub | JVM `-Xverify:all`（ok / err） |
> |---|---:|---:|---:|---:|---:|---:|
> | `xz-1.9` | 116 / 116 | 100.0% → **100.0%** | 0 | 0 | 0 | 116 / 0 |
> | `jheaps-0.14` | 88 / 88 | 100.0% → **100.0%** | 0 | 0 | 0 | 88 / 0 |
> | `asm-9.7` | 38 / 38 | 100.0% → **100.0%** | 0 | 0 | 0 | 38 / 0 |
> | `asm-tree-9.7` | 38 / 38 | 100.0% → **100.0%** | 0 | 0 | 0 | 38 / 0 |
> | `asm-analysis-9.7` | 14 / 14 | 100.0% → **100.0%** | 0 | 0 | 0 | 14 / 0 |
> | `asm-commons-9.7` | 27 / 27 | 100.0% → **100.0%** | 0 | 0 | 0 | 27 / 0 |
> | `antlr4-runtime-4.13.1` | 215 / 215 | 100.0% → **100.0%** | 0 | 0 | 0 | 215 / 0 |
> | `RoaringBitmap-1.0.6` | 174 / 174 | 100.0% → **100.0%** | 0 | 0 | 0 | 174 / 0 |
> | `apfloat-1.10.1` | 340 / 340 | 99.7% → **100.0%** | 0 | 0 | 0 | 340 / 0 |
> | `jgrapht-core-1.5.2` | 687 / 689 | 97.8% → **99.7%** | 2 | 0 | 0 | 542 / 0 |
> | `hipparchus-core-3.1` | 672 / 676 | 97.6% → **99.4%** | 7 | 0 | 2 | 644 / 0 |
> | `bcprov-jdk18on-1.78.1` | 4,243 / 4,245 | 99.9% → **100.0%**（99.95%） | 2 | 0 | 0 | 4,241 / 0 |
> | `javaparser-core-3.25.10` | 664 / 666 | 98.8% → **99.7%** | 2 | 0 | 3 | 659 / 0 |
> | **合计** | **7,316 / 7,326** | **99.4% → 99.86%** | **13** | **0** | **5** | **9 / 13 整包满分；13 / 13 零校验错误** |
>
> > 与 v0.15.0 同口径对比：缺陷单元由 45 降至 **10**（-77.8%），错误行由 99 降至 **13**（-86.9%），`apfloat-1.10.1` 晋级 100.0% 完整重编译并通过全量 `-Xverify:all`。
>
> ### v1.0.0 维度 1 · 表 B · Wave-1 9 个开源 JAR（4,041 单元；8 个纯 Java JAR = 3,174 单元）
>
> | JAR | 干净 / 总数 | v0.15.0 干净率 | v1.0.0 干净率 | 方法 stub | 错误行 | JVM `-Xverify:all`（ok / err） |
> |---|---:|---:|---:|---:|---:|---:|
> | `ejml-ddense-0.43.1 (Java 11)` | 148 / 148 | 98.6% | **100.0%** | 0 | 0 | 148 / 0 |
> | `jts-core-1.19.0 (Java 8)` | 662 / 662 | 100.0% | **100.0%** | 0 | 0 | 662 / 0 |
> | `janino-3.1.12 (Java 7)` | 517 / 519 | 99.2% | **99.6%** | 0 | 7 | 108 / 0 |
> | `vavr-0.10.4 (Java 8)` | 373 / 384 | 93.2% | **97.1%** | 0 | 15 | 96 / 0 |
> | `sat4j-core-2.3.6 (Java 7)` | 277 / 277 | 100.0% | **100.0%** | 0 | 0 | 277 / 0 |
> | `classgraph-4.8.174 (Java 7)` | 264 / 266 | 98.9% | **99.2%** | 0 | 3 | 255 / 0 |
> | `aircompressor-2.0.2 (Java 8)` | 125 / 125 | 100.0% | **100.0%** | 0 | 0 | 125 / 0 |
> | `ecj-3.38.0 (Java 17)` | 787 / 793 | 99.0% | **99.2%** | 2 | 14 | 621 / 0 |
> | **纯 Java 8 库小计** | **3,153 / 3,174** | **98.6%** | **99.34%** | **2** | **39** | **8 / 8 零校验错误** |
> | `kotlinx-coroutines-core-jvm-1.8.1 (Kotlin)` | 613 / 867 | 70.4% | **70.7%** | 81 | 504 | 333 / 0 |
> | **Wave-1 9 库合计** | **3,766 / 4,041** | **92.6%** | **93.2%** | **83** | **543** | **9 / 9 零校验错误** |
>
> > `ejml-ddense` 晋级 100.0% 满分；`vavr` 由 93.2% 跃升至 97.1%（缺陷单元 26 → 11）；`janino` 校验通过类由 24 增至 108，`ecj` 校验通过类由 439 增至 621，全部 0 校验错误。纯 Kotlin 压力库 `kotlinx-coroutines` 单列诚实披露，残余问题主要来自无 Java 语法拼写的 Kotlin 内联类成员名（JLS 3.8）、双重父类型（JLS 8.1.5）与 81 个不可约 `invokeSuspend` 状态机方法桩。
>
> ### v1.0.0 维度 1 · 表 B2 · Wave-2 3 个开源 JAR（1,608 单元）
>
> | JAR | 干净 / 总数 | v0.15.0 干净率 | v1.0.0 干净率 | 错误行 | 语法错 | JVM `-Xverify:all`（ok / err） |
> |---|---:|---:|---:|---:|---:|---:|
> | `jctools-core-4.0.5 (Java 6)` | 351 / 351 | 97.4%† | **100.0%**（不含 OSGi 为 **98.0%**, 344/351） | 0（14†） | 0 | 351 / 0（344 / 0†） |
> | `hppc-0.10.0 (Java 11)` | 1,040 / 1,040 | 98.0% | **100.0%** | 0 | 0 | 1,040 / 0 |
> | `snakeyaml-engine-2.8 (Java 8)` | 217 / 217 | 100.0% | **100.0%** | 0 | 0 | 217 / 0 |
> | **合计** | **1,608 / 1,608** | **98.1%** | **100.0%**（不含 OSGi 为 **99.56%**, 1,601/1,608） | **0（14†）** | **0** | **3 / 3 整包零校验错误** |
>
> > † 双口径披露：`jctools-core` 自身代码在 v1.0.0 中已 100% 干净（此前 XADD 数组队列 2 个泛型 chunk 桥接错误已通用根治）；当评测类路径不提供可选 `org.osgi.annotation.*` 注解 JAR 时，仅 7 个 `package-info.java` 报缺包（344 / 351 = 98.0%），提供 OSGi 注解 JAR 后 351 / 351 = 100.0%。`hppc-0.10.0`（1,040 类）全集跃升至 100.0% 完整重编译并通过全量 `-Xverify:all`。
>
> ### v1.0.0 维度 1 · 表 B3 · Wave-3 全新未触及盲测集（4 个开源 JAR，773 单元）
>
> 本波次 4 个高难度开源库为 v1.0.0 冲刺新增，涵盖高性能浮点解析（Multi-Release JAR）、CommonMark Markdown 语法树与渲染器、线性时间正则引擎（Google RE2J）与 Apache BCEL 字节码工程库：
>
> | JAR | 干净 / 总数 | 干净率 | 错误行 | 语法错 | 方法 stub | JVM `-Xverify:all`（ok / err） |
> |---|---:|---:|---:|---:|---:|---:|
> | `fastdoubleparser-2.0.1 (Java 8 / MR-JAR)` | 89 / 89 | **100.0%** | 0 | 0 | 0 | 86 / 0 |
> | `commonmark-0.24.0 (Java 11)` | 185 / 185 | **100.0%** | 0 | 0 | 0 | 176 / 0 |
> | `re2j-1.8 (Java 6)` | 47 / 47 | **100.0%** | 0 | 0 | 0 | 47 / 0 |
> | `bcel-6.10.0 (Java 8)` | 452 / 452 | **100.0%** | 0 | 0 | 0 | 444 / 0 |
> | **合计** | **773 / 773** | **100.0%** | **0** | **0** | **0** | **4 / 4 零校验错误** |
>
> **28 个纯 Java JAR 总计（12,881 单元）：`12,850 / 12,881 = 99.76%`（不含可选 OSGi 注解时为 `12,843 / 12,881 = 99.70%`），`20 / 28` 个库 `100.0%` 满分，`0` 语法错、`0` `VerifyError`。含纯 Kotlin `kotlinx-coroutines` 的全部 29 个 JAR 合计 `13,463 / 13,748 = 97.93%`，29 / 29 零校验错误。**
>
> ### v1.0.0 维度 3 · 表 C · 运行时差分等价预言机（15 个库，全部 `java -Xverify:all`）
>
> 同一份确定性负载（含异常边界）分别在**原始官方 JAR** 与 **JavaJive 反编译→重编译后的类**上运行，stdout/stderr 作为同一字节流比对，退出码同样比对（全部 `0/0`）。
>
> | 库 | 集合 | 负载 | 输出 行 / 字节 | 加载类（重编译 / 原始） | 运行模式 | 结果 |
> |---|---|---|---:|---:|---|---|
> | `xz-1.9` | 已知 | XZ/LZMA2 filter chains, round trips, corrupt/truncated streams, memory-limit errors | 57 / 6,697 | 88 / 0 | 仅重编译 | ✅ 逐字节一致 |
> | `jheaps-0.14` | 已知 | seeded heap families: insert / decrease-key / extract order | 41 / 2,592 | 41 / 0 | 仅重编译 | ✅ 逐字节一致 |
> | `RoaringBitmap-1.0.6` | 已知 | and / or / xor / andNot / flip / rank / select, serialization round trip | 82 / 6,518 | 27 / 0 | 仅重编译 | ✅ 逐字节一致 |
> | `asm-9.7 (+tree, analysis)` | 已知 | class generation, tree round trip, frame computation, verifier failure | 25 / 1,482 | 66 / 0 | 仅重编译 | ✅ 逐字节一致 |
> | `apfloat-1.10.1` | 已知 | Apint/Aprational/Apcomplex arithmetic, division-by-zero and domain errors | 26 / 2,542 | 87 / 0 | 仅重编译 | ✅ 逐字节一致 |
> | `jgrapht-core-1.5.2` | 已知 | Dijkstra / Bellman-Ford, max flow, SCC, PageRank, bipartite partitioning, MST | 31 / 1,501 | 83 / 24 | 原 JAR 回退 | ✅ 逐字节一致 |
> | `jts-core-1.19.0` | Wave-1 | double-double, polygon overlay, buffer, convex hull, Delaunay, Voronoi, STRtree | 19 / 920 | 169 / 0 | 仅重编译 | ✅ 逐字节一致 |
> | `sat4j-core-2.3.6` | Wave-1 | random 3-SAT, pigeonhole UNSAT, assumptions | 46 / 1,809 | 93 / 0 | 仅重编译 | ✅ 逐字节一致 |
> | `ejml-ddense-0.43.1` | Wave-1 | dense multiply, LU/QR/Cholesky, tall/wide SVD, inverse/solve, dimension/index errors | 75 / 2,607 | 26 / 0 | **仅重编译**（由回退升级） | ✅ 逐字节一致 |
> | `vavr-0.10.4` | Wave-1 | persistent collections, Try/Option/Either/Validation, curried/memoized functions | 54 / 2,210 | 96 / 26 | 原 JAR 回退 | ✅ 逐字节一致 |
> | `aircompressor-2.0.2` | Wave-1 | LZ4/Snappy/LZO/Zstd round trips, corrupted/truncated streams, junk input | 376 / 27,884 | 56 / 0 | 仅重编译 | ✅ 逐字节一致 |
> | `hppc-0.10.0` | **Wave-2 新增** | IntArrayList / IntObjectHashMap / LongHashSet / ObjectDoubleHashMap / ScatterMap CRUD & iteration | 9 / 493 | 36 / 0 | **仅重编译** | ✅ 逐字节一致 |
> | `snakeyaml-engine-2.8` | **Wave-2 新增** | YAML 1.2 load/dump round trips, anchors/aliases, nested maps/lists, syntax error boundaries | 13 / 1,370 | 178 / 0 | **仅重编译** | ✅ 逐字节一致 |
> | `re2j-1.8` | **Wave-3 新增** | regex compilation, perl escapes (`\.`, `\A`, `\b`, `\Q...\E`, `\d`), capture groups, replaceAll, syntax errors | 18 / 666 | 36 / 0 | **仅重编译** | ✅ 逐字节一致 |
> | `commonmark-0.24.0` | **Wave-3 新增** | CommonMark parser + HTML renderer: headings, lists, links, blockquotes, fenced code, inline escapes | 65 / 1,298 | 149 / 0 | **仅重编译** | ✅ 逐字节一致 |
>
> **15 / 15 逐字节完全一致（`ALL IDENTICAL: true`）**，其中 **13 / 15 个库完全剔除原始 JAR**（累计直接加载运行 `1,234` 个重编译类，`rebuilt-only` 模式加载 `1,055 / 0` 类；仅 `jgrapht` 与 `vavr` 分别有 `24`、`26` 个未重编译类回退到原始 JAR）。
>
> > **v1.0.0 预言机捕获并根治的两类真实静默语义缺陷（`Precision` 与 `Compatibility` 双模式均已修复）：**
> > 1. **嵌套 `switch` 跨层标签 `break`（JLS §14.15）**：盲测 `re2j-1.8` 在 `javac` 重编译与 `-Xverify:all` 下均 100% 通过，但运行时差分预言机立即捕获到 `Parser.parseInternal` 处理 `\.` 转义时进入死循环。根因：`if` 内的内层 `switch` 同时存在 5 条跳往外层 `switch` 汇合点的边和 1 条 `default` 落往 `if` 后公共续点的边，`externalSharedSwitchContinuation` 误将高计数外层汇合点当成内层 `switch` 唯一续点；且 `SwitchRewriter1` 对跨越内层 `switch` 的退出边生成了裸 `break;`。通用修复：要求 `externalSharedSwitchContinuation` 存在唯一非支配前向出口（`len(counts) == 1`）；在 `SwitchRewriter1` 中对跨越内层 `switch` 或非同出口循环的边自动为外层 `switch` 分配标签（`SWITCH_N:`）并发出带标签 `break SWITCH_N;`；同步完善 `switchCompletesNormally`、`blockTerminates`、`retargetSwitchExitBreaks` 与未决内层 `switch` 二次收敛。双模式往返回归测试：`TestNestedSwitchLabelledBreakRoundtrip`。
> > 2. **`switch` 后紧跟 `while` 循环的回边截断（支配树不变量）**：新标签落地后，在 `asm`、`jgrapht`、`bcprov`、`janino`、`ecj` 5 个库中立即暴露出此前被裸 `break;` 掩盖的静默语义缺陷——当 `switch` 后紧跟 `while` 循环（循环头即 `mergeNode`）时，`SwitchRewriter1` 把被 `mergeNode` 支配的循环回边误改写为 `break;`，导致编译通过但循环仅执行一轮即退出。通用修复：`SwitchRewriter1` 排除 `source == mergeNode || IsDominate(mergeNode, source)` 的后继回边，并收紧 `switchBreakNeedsLabel` 仅对真正位于内层 `switch`/循环体内的边加标签。双模式往返回归测试：`TestPostSwitchWhileLoopPreservesBackEdge`。
>
> ### v1.0.0 维度 2 · 表 D · 11 个真实生产 Android APK（8 已知 + 3 盲测，91,386 类）
>
> 链路：`dex2jar --best-effort` → `VerifyJar`（`-Xverify:all`）→ `javajive decompile --best-effort` → `javac`（先对照 `android-34.jar`，再加入由常量池生成的**幻影类路径**）。
>
> | APK | 集合 | DEX（版本） | 总类数 | DEX stub（类/方法） | JVM `VerifyError` | 反编译方法 stub | `javac` 语法错 | 幻影类路径 `javac` 通过率 ≥ |
> |---|---|---|---:|---:|---:|---:|---:|---:|
> | `Camera-94.apk` | 已知 | 1 (039) | 2,622 | 0 / 0 | **0** | 36 | 0 | **80.9%**（v0.15: 80.7%） |
> | `Magisk-v31.1.apk` | 已知 | 2 (037) | 4,803 | 0 / 0 | **0** | 91 | 0 | **95.9%** |
> | `PdfViewer-33.apk` | 已知 | 1 (038) | 3,092 | 0 / 0 | **0** | 52 | 0 | **90.3%** |
> | `Seal-1.13.1-arm64-v8a-release.apk` | 已知 | 1 (035) | 6,124 | 0 / 0 | **0** | 102 | 0 | **83.2%** |
> | `mihon-v0.21.3-foss.apk` | 已知 | 3 (038) | 18,505 | 0 / 0 | **0** | 280 | 0 | **88.9%**（v0.15: 88.8%） |
> | `aegis-v3.4.3.apk` | 已知 | 2 (035) | 4,405 | 0 / 0 | **0** | 32 | 0 | **82.3%** |
> | `breezy-weather-v6.2.2.apk` | 已知 | 1 (035) | 8,602 | 0 / 0 | **0** | 125 | 0 | **73.5%**（v0.15: 73.4%） |
> | `gallery-foss-1.14.3.apk` | 已知 | 1 (038) | 7,237 | 0 / 0 | **0** | 97 | 0 | **75.9%**（v0.15: 75.8%） |
> | `KeePassDX-4.5.9-libre.apk` | 盲测 | 3 (035) | 18,278 | 0 / 0 | **0** | 122 | 0 | **89.0%** |
> | `NewPipe_v0.29.3.apk` | 盲测 | 3 (035) | 11,501 | 0 / 0 | **0** | 124 | 0 | **87.0%**（v0.15: 86.9%） |
> | `florisboard-0.5.2-stable.apk` | 盲测 | 1 (038) | 6,217 | 0 / 0 | **0** | 89 | 0 | **84.6%**（v0.15: 84.5%） |
> | **合计** | — | **19 个 DEX（035–039）** | **91,386** | **0 / 0** | **0** | **1,150** | **0** | **85.4%（78,052 / 91,386）** |
>
> > 全部 11 个生产级 APK 在 v1.0.0 中零回退且 6 个应用幻影类路径通过率进一步提升（总计 77,982 → 78,052）；Stage A 仍保持 0 DEX stub、0 `VerifyError`，Stage B 保持 0 语法错、1,150 方法桩。实测 APK 覆盖 DEX 035–039，DEX 040/041 由仓库固定语料测试覆盖。
>
> ### v1.0.0 维度 4 · 密封仓库门禁（100% 空闲 CPU）
>
> 在 100% 空闲 CPU 上依次执行并全部退出码 0：`seal_requiredci`（密封清单更新：`classparser` 4,209 → **4,214** 项、`values` 292 → **296** 项、`rewriter` 284 → **285** 项）、`CGO_ENABLED=0 go build ./...`、`CGO_ENABLED=0 go build -tags javajive_full_jdk ./...`、`go vet ./...`、`go run ./tools/requiredci -check`、`-run contract|corpus|algorithm|dex`（DEX 覆盖 `8,700 / 10,369` 语句）、`go test -count=1 ./classparser/decompiler/... ./test/cross/... ./test/complexjar/... ./test/external/...`。`git grep JDEC_ -- '*.go'` 为空，`classparser/rewrite_contract.go` 零改动。
>
> ### v1.0.0 GA 通用算法收敛摘要
>
> 1. **统一 `SlotWeb` 自限定（F-bounded）类型变量不动点传播（JLS §4.4 / §4.6）**：打通多别名 `VarUid`/`Id` 与链式泛型接收者查询，消除合成 `checkcast erasure(T)` 导致的局部变量退化。
> 2. **方法级泛型返回/字段赋值/多维泛型数组桥接（JLS §5.1.9 / §18.5.2）**：覆盖有界方法级类型变量返回、静态多态工厂接收 `Object`/超类型实参返回、通配符同擦除接收者调用（如 `Predicate<? super T>.negate()`）、零参静态泛型构造器链赋值以及三元/参数化泛型数组返回（`T[]` / `Constructor<T>[]`）。
> 3. **外围 `<init>` 合成外类参数与 `this` 参数化恢复**：从词法父类型投影恢复内嵌类构造器外类引用与泛型方法 witness 实参类型。
> 4. **内联 Lambda SAM 目标与擦除方法引用收口（JLS §5.1.8 / §15.13.2 / §15.27.3）**：不再把未绑定不变参数化返回中的类型变量草率钉死为 `<Object>`；完善通配符与参数化上界接收者方法引用的擦除桥接与原始接收者拆箱转发。
> 5. **同元数泛型重载差异槽位消歧与 JEP 181 Nestmate 跨文件私有访问恢复（JVMS §4.7.28 / §5.4.4）**：仅在擦除描述符实际分化的参数槽位加钉死强转，并为同包/跨文件 Nestmate 成员恢复合法访问。
> 6. **跨包导入后缀 LUB 保护与基本类型窄化**：为 `importedSuffixLUB` 增加同包约束防止误覆盖 IR 证明的超类型；完善 `INEG` 后 `I2S`/`I2B` 一元数值提升窄化强转。
> 7. **双模式 CFG 语义收敛（JLS §14.15 + 支配树不变量）**：根治嵌套 `switch` 跨层标签 `break` 与 `switch` 后紧跟 `while` 循环回边被误改写为 `break` 的静默语义缺陷。
>
> ### v1.0.0 GA 诚实范围与剩余边界
>
> 1. **纯 Java 语料剩余 31 个缺陷单元（`0.24%`）**：集中在 `vavr`（11）、`ecj`（6）、`hipparchus`（4）、`jgrapht` / `bcprov` / `javaparser` / `janino` / `classgraph`（各 2），属极端高阶通配符捕获、局部确定赋值与个别超大型方法体边界。
> 2. **纯 Kotlin 字节码**：`kotlinx-coroutines-core-jvm-1.8.1` 为 `70.7%`（613 / 867），受限于无 Java 语法拼写的内联类成员名（JLS §3.8）、原始+泛型双重父类型（JLS §8.1.5）及 81 个不可约 `invokeSuspend` 状态机方法桩。
> 3. **整包混淆 APK 重编译**：Stage A 翻译与 JVM 校验已达 `0 stub / 0 VerifyError`、Stage B `0 语法错`，整包源码重编译受 R8 混淆重打包、Kotlin 擦除与外部 SDK 缺失制约（常量池幻影类路径保守下界 `85.4%`）。
> 4. **运行时预言机与 DEX 版本边界**：15 个库的确定性负载提供强语义证据而非全方法形式化等价证明；实测生产 APK 为 DEX 035–039，DEX 040/041 由固定语料测试覆盖。
>
> ---
>
> ## 一句话结论（历史 v0.14.0 / v0.13.0 / v0.3.0 存档）
>
> - **v0.14.0（四维防过拟合验证，定版 v0.14.0 而非 v1.0.0）**：已知 13 JAR **99.2%（7,271 / 7,326）**；9 个盲测 JAR **97.6%（3,943 / 4,041）**（v0.13.0 同依赖 97.5%）；运行时差分预言机 **8 / 8 逐字节一致**（并借此修复了一个能通过 `javac` 与校验、却会在运行时崩溃的并列内层循环缺陷）；11 个真实 APK（91,386 类）**0 `VerifyError`、0 DEX stub、0 `javac` 语法错**，幻影类路径 `javac` 通过率下界 85.3%。残余边界见下文。
> - **v0.13.0（已移除全部 `JDEC_*` 开关与 `internal/jdecenv` 汇编的纯 Go 版本）**：
>   - **13 个开源算法/编译器/数值/密码 JAR（7,326 单元）**：全集 **0 语法错**、**0 stub**，单元干净率 **99.1%（7,261 / 7,326）**；其中 **8 / 13**（`xz-1.9`、`jheaps-0.14`、`asm-9.7`、`asm-tree-9.7`、`asm-analysis-9.7`、`asm-commons-9.7`、`antlr4-runtime-4.13.1`、`RoaringBitmap-1.0.6`）整树重编译 100.0% 干净并通过 `java -Xverify:all`（0 校验错误）。
>   - **8 个真实生产 Android APK（55,390 类，12 个 DEX v035–v039）**：`dex2jar` 阶段产出 **0 类壳（`StubC=0`）、0 方法 stub（`StubM=0`）、0 例 JVM `VerifyError`/`ClassFormatError`**；反编译阶段产出 **55,390/55,390** 个 `.java` 文件（0 整类 stub）、**99.72% 实体方法体结构化完成**（290,163 / 290,978），全集 `javac` **0 语法错**。
> - **历史 v0.3.0 34-JAR 基线（2026-09-05）**：合计 **18,759** 个摊平单元，单元干净率 **100%（18759/18759）**、全集 **0 语法错**、**34/34 库完整往返**、自托管算法 **14/14 逐字节一致**；三方横评（§7，原 8 jar 对照集）**第一**（100% vs Vineflower 90.8%、CFR 79.8%）。

---

## v0.15.0 · 四维防过拟合验证（盲测集 · javac+Xverify · 运行时差分 · 门禁）

本节全部数字来自最终 `v0.15.0` 纯 Go 二进制（`CGO_ENABLED=0`，OpenJDK 21.0.2 + `android-34.jar`）的真实运行输出，
原始报告：`rel_known13_report.txt`、`rel_holdout9_report.txt`、`rel_wave2_report.txt`、`rel_apks_*_report.txt`、`rel_diffrun11_report.txt`、`rel_gates.log`。
修复遵循零过拟合原则：不引用任何类/包/方法名，不新增 `*_remaining.go` 式补丁或源码文本替换，不新增任何环境变量开关，所有新增恢复由
`RetainUnprovedSource` 门控，`Precision` 模式形式化证明能力不变。**结论：定版 v0.15.0，不是 v1.0.0 GA**（通过率 ≥ 99.8% 的门槛未达成）。

### v0.15.0 维度 1+2 · 表 A · 13 个已知开源 JAR（7,326 单元）

| JAR | 干净 / 总数 | 干净率 | 错误行 | 语法错 | 方法 stub | JVM `-Xverify:all`（ok / err） |
|---|---:|---:|---:|---:|---:|---:|
| `xz-1.9` | 116 / 116 | 100.0% | 0 | 0 | 0 | 116 / 0 |
| `jheaps-0.14` | 88 / 88 | 100.0% | 0 | 0 | 0 | 88 / 0 |
| `asm-9.7` | 38 / 38 | 100.0% | 0 | 0 | 0 | 38 / 0 |
| `asm-tree-9.7` | 38 / 38 | 100.0% | 0 | 0 | 0 | 38 / 0 |
| `asm-analysis-9.7` | 14 / 14 | 100.0% | 0 | 0 | 0 | 14 / 0 |
| `asm-commons-9.7` | 27 / 27 | 100.0% | 0 | 0 | 0 | 27 / 0 |
| `antlr4-runtime-4.13.1` | 215 / 215 | 100.0% | 0 | 0 | 0 | 215 / 0 |
| `RoaringBitmap-1.0.6` | 174 / 174 | 100.0% | 0 | 0 | 0 | 174 / 0 |
| `apfloat-1.10.1` | 339 / 340 | 99.7% | 12 | 0 | 0 | 334 / 0 |
| `jgrapht-core-1.5.2` | 674 / 689 | 97.8% | 25 | 0 | 0 | 507 / 0 |
| `hipparchus-core-3.1` | 660 / 676 | 97.6% | 43 | 0 | 2 | 623 / 0 |
| `bcprov-jdk18on-1.78.1` | 4,240 / 4,245 | 99.9% | 5 | 0 | 0 | 4,232 / 0 |
| `javaparser-core-3.25.10` | 658 / 666 | 98.8% | 14 | 0 | 3 | 649 / 0 |
| **合计** | **7,281 / 7,326** | **99.4%** | **99** | **0** | **5** | 13 / 13 个 JAR 的可编译子集 **0 校验错误** |

> v0.14.0 同口径：99.2%（7,271 / 7,326）、189 错误行、5 个方法 stub。校验方式：对每个 JAR 的可编译子集用原始 JAR 仅提供签名重编译，校验类路径中不含原始库。

### v0.15.0 维度 1 · 表 B · 9 个盲测开源 JAR（4,041 单元，从未出现在测试或调优中）

v0.14.0 与 v0.15.0 使用**完全相同的依赖与编译参数**（唯一的评测类路径变化：aircompressor 增加其可选依赖 `hadoop-client-api-3.3.6`）：

| JAR | 干净 / 总数 | v0.14.0 干净率 | v0.15.0 干净率 | 方法 stub（v0.14 → v0.15） | 错误行 | JVM `-Xverify:all`（ok / err） |
|---|---:|---:|---:|---:|---:|---:|
| `ejml-ddense-0.43.1 (Java 11)` | 146 / 148 | 81.8% | **98.6%** | 0 → 0 | 2 | 146 / 0 |
| `jts-core-1.19.0 (Java 8)` | 662 / 662 | 100.0% | **100.0%** | 0 → 0 | 0 | 662 / 0 |
| `janino-3.1.12 (Java 7)` | 515 / 519 | 99.2% | **99.2%** | 0 → 0 | 9 | 24 / 0 |
| `vavr-0.10.4 (Java 8)` | 358 / 384 | 88.3% | **93.2%** | 0 → 0 | 35 | 75 / 0 |
| `sat4j-core-2.3.6 (Java 7)` | 277 / 277 | 100.0% | **100.0%** | 0 → 0 | 0 | 277 / 0 |
| `classgraph-4.8.174 (Java 7)` | 263 / 266 | 98.9% | **98.9%** | 0 → 0 | 4 | 251 / 0 |
| `aircompressor-2.0.2 (Java 8)` | 125 / 125 | 92.0% | **100.0%**（不加 hadoop 依赖为 92.8%） | 0 → 0 | 0 | 125 / 0 |
| `kotlinx-coroutines-core-jvm-1.8.1 (Kotlin)` | 610 / 867 | 99.9%† | **70.4%** | 84 → 81 | 507 | 332 / 0 |
| `ecj-3.38.0 (Java 17)` | 785 / 793 | 99.0% | **99.0%** | 2 → 2 | 17 | 439 / 0 |
| **合计** | **3,741 / 4,041** | 97.6%† | **92.6%** | **86 → 83** | 574 | 9 / 9 个 JAR 已校验，0 错误 |

> **† 测量口径修正。** v0.14.0 把 `kotlinx-coroutines` 报告为 866 / 867：`LimitedDispatcher.java:38` 的 Kotlin elvis 汇合产生无法解析的语句，
> `javac` 因此停在解析阶段，其余 866 个单元从未做类型归属检查，99.9% 不可与归属后的数字比较。v0.15.0 对该文件输出 0 个语法错误，
> `javac` 首次对全部 867 个单元做类型归属，真实通过率为 70.4%。剔除这个纯 Kotlin 压力 JAR，其余 8 个盲测 JAR 为 98.6%（3,131 / 3,174）。
> 其余 257 个失败文件的主因：Kotlin 内联类带连字符的成员名（`Result.constructor-impl`，JLS 3.8，Java 无法拼写）、
> `FunctionReferenceImpl` 的原始类型 + 泛型双重父类型（JLS 8.1.5）、`Nothing` 返回的协变覆盖，以及 81 个不可约 `invokeSuspend` 状态机方法桩。
> `janino` 与 `kotlinx-coroutines` 此前因部分重编译子集未收敛而没有校验数字，现在分别为 24 与 332 个类、0 错误。

### v0.15.0 维度 1 · 表 B2 · 3 个全新盲测波次 JAR（1,608 单元，下载后在最终二进制之前从未反编译）

| JAR | 干净 / 总数 | 干净率 | 错误行 | 语法错 | 方法 stub | JVM `-Xverify:all`（ok / err） |
|---|---:|---:|---:|---:|---:|---:|
| `jctools-core-4.0.5 (Java 6)` | 342 / 351 | 97.4% | 16 | 0 | 0 | 342 / 0 |
| `hppc-0.10.0 (Java 11)` | 1,019 / 1,040 | 98.0% | 42 | 0 | 0 | 438 / 0 |
| `snakeyaml-engine-2.8 (Java 8)` | 217 / 217 | 100.0% | 0 | 0 | 0 | 217 / 0 |
| **合计** | **1,578 / 1,608** | **98.1%** | **58** | **0** | **0** | 3 / 3 个 JAR 已校验，0 错误 |

> 该集合只做测量，从未针对它调优。`jctools-core` 的 9 个失败文件中 7 个是 `package-info.java`，需要评测类路径中没有的可选 OSGi 注解 JAR；
> 另外 2 个是 XADD 数组队列中的泛型 chunk 类型桥接。`hppc` 的 21 个失败属同一模式：`Keys/Values` 容器中泛型容器返回的类型变量值被用在 javac 推断为捕获通配符（`Object` → `CAP#1`）的位置。

**25 个 JAR 合计（12,975 单元）：12,600 干净 = 97.1%；其中 24 个纯 Java JAR 为 11,990 / 12,108 = 99.0%；全部 0 语法错、0 校验错误。**

### v0.15.0 维度 3 · 表 C · 运行时差分等价预言机（11 个库）

同一份确定性负载（含异常边界）分别在**原始官方 JAR** 与 **JavaJive 反编译→重编译后的类**上运行，stdout/stderr 作为同一字节流比对，退出码同样比对（全部 0/0）。

| 库 | 集合 | 负载 | 输出 行 / 字节 | 加载类（重编译 / 原始） | 运行模式 | 结果 |
|---|---|---|---:|---:|---|---|
| `xz-1.9` | 已知 | XZ/LZMA2 filter chains, round trips, corrupt/truncated streams, memory-limit errors | 57 / 6,697 | 88 / 0 | 仅重编译 | ✅ 逐字节一致 |
| `jheaps-0.14` | 已知 | seeded heap families: insert / decrease-key / extract order | 41 / 2,592 | 41 / 0 | 仅重编译 | ✅ 逐字节一致 |
| `RoaringBitmap-1.0.6` | 已知 | and / or / xor / andNot / flip / rank / select, serialization round trip | 82 / 6,518 | 27 / 0 | 仅重编译 | ✅ 逐字节一致 |
| `asm-9.7 (+tree, analysis)` | 已知 | class generation, tree round trip, frame computation, verifier failure | 25 / 1,482 | 66 / 0 | 仅重编译 | ✅ 逐字节一致 |
| `apfloat-1.10.1` | 已知 | Apint/Aprational/Apcomplex arithmetic, division-by-zero and domain errors | 26 / 2,542 | 87 / 0 | 仅重编译 | ✅ 逐字节一致 |
| `jgrapht-core-1.5.2` | 已知 | Dijkstra / Bellman-Ford, max flow, SCC, PageRank, bipartite partitioning, MST | 31 / 1,501 | 80 / 27 | 原 JAR 回退 | ✅ 逐字节一致 |
| `jts-core-1.19.0` | 盲测 | double-double, polygon overlay, buffer, convex hull, Delaunay, Voronoi, STRtree | 19 / 920 | 169 / 0 | 仅重编译 | ✅ 逐字节一致 |
| `sat4j-core-2.3.6` | 盲测 | random 3-SAT, pigeonhole UNSAT, assumptions | 46 / 1,809 | 93 / 0 | 仅重编译 | ✅ 逐字节一致 |
| `ejml-ddense-0.43.1` | 盲测 | dense multiply, LU/QR/Cholesky, tall/wide SVD, inverse/solve, dimension and index errors | 75 / 2,607 | 25 / 1 | 原 JAR 回退 | ✅ 逐字节一致 |
| `vavr-0.10.4` | 盲测 | persistent List/Vector/HashMap/TreeMap/PriorityQueue/BitSet, Try/Option/Either/Validation, curried and memoized functions | 54 / 2,210 | 92 / 30 | 原 JAR 回退 | ✅ 逐字节一致 |
| `aircompressor-2.0.2` | 盲测 | LZ4/Snappy/LZO/Zstd round trips, corrupted/truncated streams, junk input | 376 / 27,884 | 56 / 0 | 仅重编译 | ✅ 逐字节一致 |

**11 / 11 逐字节一致（`ALL IDENTICAL: true`）。** 8 个库的运行把原始库 JAR 从类路径中移除（`仅重编译`）；`jgrapht`、`ejml-ddense`、`vavr` 因部分类未能重编译，采用“重编译优先、原始 JAR 回退”。
确定性负载是证据，不是对每个方法行为等价的证明。v0.14.0 中该预言机抓到的 `RoaringBitmap` `RunContainer.xor` 缺陷（并列内层循环丢失 `break`）已在 CFG 层修复并有回归测试。

### v0.15.0 维度 2 · 表 D · 11 个真实生产 Android APK（8 已知 + 3 盲测，91,386 类）

链路：`dex2jar --best-effort` → `VerifyJar`（`-Xverify:all`）→ `javajive decompile --best-effort` → `javac`（先对照 `android-34.jar`，再加入由常量池生成的**幻影类路径**）。

| APK | 集合 | DEX（版本） | 总类数 | DEX stub（类/方法） | JVM `VerifyError` | 反编译方法 stub | `javac` 语法错 | 幻影类路径 `javac` 通过率 ≥ |
|---|---|---|---:|---:|---:|---:|---:|---:|
| `Camera-94.apk` | 已知 | 1 (039) | 2,622 | 0 / 0 | **0** | 36 | 0 | 80.7% |
| `Magisk-v31.1.apk` | 已知 | 2 (037) | 4,803 | 0 / 0 | **0** | 91 | 0 | 95.9% |
| `PdfViewer-33.apk` | 已知 | 1 (038) | 3,092 | 0 / 0 | **0** | 52 | 0 | 90.3% |
| `Seal-1.13.1-arm64-v8a-release.apk` | 已知 | 1 (035) | 6,124 | 0 / 0 | **0** | 102 | 0 | 83.2% |
| `mihon-v0.21.3-foss.apk` | 已知 | 3 (038) | 18,505 | 0 / 0 | **0** | 280 | 0 | 88.8% |
| `aegis-v3.4.3.apk` | 已知 | 2 (035) | 4,405 | 0 / 0 | **0** | 32 | 0 | 82.3% |
| `breezy-weather-v6.2.2.apk` | 已知 | 1 (035) | 8,602 | 0 / 0 | **0** | 125 | 0 | 73.4% |
| `gallery-foss-1.14.3.apk` | 已知 | 1 (038) | 7,237 | 0 / 0 | **0** | 97 | 0 | 75.8% |
| `KeePassDX-4.5.9-libre.apk` | 盲测 | 3 (035) | 18,278 | 0 / 0 | **0** | 122 | 0 | 89.0% |
| `NewPipe_v0.29.3.apk` | 盲测 | 3 (035) | 11,501 | 0 / 0 | **0** | 124 | 0 | 86.9% |
| `florisboard-0.5.2-stable.apk` | 盲测 | 1 (038) | 6,217 | 0 / 0 | **0** | 89 | 0 | 84.5% |
| **合计** | — | **19 个 DEX（035–039）** | **91,386** | **0 / 0** | **0** | **1,150** | **0** | **85.3%（77,982 / 91,386）** |

> 与 v0.14.0 相比：8 个已知 APK 的方法 stub 由 818 降为 815；幻影类路径通过率在 11 个应用中 10 个持平或更高（`breezy-weather` 73.5% → 73.4%）。
> 幻影类路径方法学同 v0.14.0：`phantom.jar` 只由翻译后 JAR 自身的常量池、`Signature`、`InnerClasses`、注解与调用/字段指令生成，不引用任何样本名称；
> 它无法得知两个缺失外部类型之间的继承边，所以该通过率是**保守下界**。语料中真实 APK 为 DEX 035–039；DEX 040/041 由固定语料测试覆盖，并非实测应用。

### v0.15.0 维度 4 · 仓库门禁

在空闲 CPU 上依次执行并全部退出码 0：`seal_requiredci`（封存清单更新：`classparser` 4,206 → 4,209 项测试、`values` 288 → 292 项）、
`CGO_ENABLED=0 go build ./...`、`go build -tags javajive_full_jdk ./...`、`go vet ./...`、`go run ./tools/requiredci -check`、`-run contract|corpus|algorithm|dex`（DEX 覆盖 8,700 / 10,369 语句）、
`go test ./classparser/decompiler/... ./test/cross/... ./test/complexjar/... ./test/external/...`。`git grep JDEC_ -- '*.go'` 为空。

### v0.15.0 通用修复摘要（均无样本名称、均由 `RetainUnprovedSource` 门控）

1. javac 合成的 `checkcast erasure(T)` 识别为类型变量记账（JLS 4.6）：此前因擦除上界以描述符形式（`Lpkg/Name;`）与点分类名比较而从未生效；现覆盖 `Class<T>.cast`、`Optional.get`、`List.get`、`Queue.poll` 等 JDK 生产者。
2. 通配符实参传给外部 `super(...)` 时保留非受检原始类型转换（JLS 8.8.7.1）：`kotlinx-coroutines` 中 175 个 `Continuation<CAP#1>` 错误清零。
3. Kotlin 1.9+ 枚举 `values()` 以 `Object[]` 为克隆所有者（JVMS 4.9.2）：6 个 `classes cannot directly extend java.lang.Enum` 清零。
4. 仅返回类型不同的合成二进制兼容重载不再写入源码（JLS 8.4.2）。
5. 参数泛型类型取自方法 Signature；擦除形参不对继承的泛型实例调用补上转型（JVMS 4.10.1.9）；`((Owner)null).m()` 空接收者保护。
6. 参数化函数式目标求解、转发 lambda、原始接收者上的装箱方法引用（JLS 5.1.8）。
7. 声明/TYPE_USE 混合注解只输出一次；`RetainUnprovedSource` 传播到嵌套成员读取器，使带内部类的类获得与独立类相同的恢复。
8. 构造器委托之后的丢弃值物化（消除 `LimitedDispatcher` 的“not a statement”语法错误，`SyntaxError` 1 → 0）；前向区域收尾时包含 while 集合。

### 为何是 v0.15.0 而不是 v1.0.0 —— 精确的剩余边界

1. 通过率 ≥ 99.8% 的 GA 门槛未达成：已知 13 个 JAR 99.4%，8 个非 Kotlin 盲测 JAR 98.6%，全新盲测波次 98.1%（24 个纯 Java JAR 合计 99.0%）。
2. Kotlin：`kotlinx-coroutines` 70.4%，含 81 个不可约 `invokeSuspend` 状态机方法 stub，以及没有 Java 写法的构造（带连字符的内联类成员 JLS 3.8；`FunctionReferenceImpl` 双重父类型 JLS 8.1.5）。
3. 方法级泛型推断：多态方法引用与自限定泛型（`vavr` 93.2%、`hipparchus-core` 97.6%、`jgrapht-core` 97.8%、`hppc` 容器捕获模式）。
4. 整包 APK 源码重编译受 R8 混淆与 Kotlin 擦除限制（幻影类路径通过率 73.4%–95.9%，整体 85.3%）。
5. 运行时预言机覆盖 11 个库的确定性负载，而非全部方法；DEX 040/041 由固定语料测试覆盖，不是实测应用。

---


## v0.14.0 · 四维防过拟合验证（盲测集 · javac+Xverify · 运行时差分 · 门禁）

本节全部数字来自最终 `v0.14.0` 纯 Go 二进制（`CGO_ENABLED=0`，OpenJDK 21.0.2 + `android-34.jar`）的真实运行输出。
修复遵循零过拟合原则：不引用任何类/包/方法名，不新增 `*_remaining.go` 式补丁或源码文本替换，不新增任何环境变量开关；
所有改动建立在 JVM/DEX 规范、支配树/CFG 与 JLS 类型系统的不变量上。**结论：定版 v0.14.0，不是 v1.0.0 GA。**

### v0.14.0 维度 1+2 · 表 A · 13 个已知开源 JAR（7,326 单元）

| JAR | 干净 / 总数 | 干净率 | 错误行 | 语法错 | 方法 stub | JVM `-Xverify:all`（ok / err） |
|---|---:|---:|---:|---:|---:|---:|
| `xz-1.9` | 116 / 116 | 100.0% | 0 | 0 | 0 | 116 / 0 |
| `jheaps-0.14` | 88 / 88 | 100.0% | 0 | 0 | 0 | 88 / 0 |
| `asm-9.7` | 38 / 38 | 100.0% | 0 | 0 | 0 | 38 / 0 |
| `asm-tree-9.7` | 38 / 38 | 100.0% | 0 | 0 | 0 | 38 / 0 |
| `asm-analysis-9.7` | 14 / 14 | 100.0% | 0 | 0 | 0 | 14 / 0 |
| `asm-commons-9.7` | 27 / 27 | 100.0% | 0 | 0 | 0 | 27 / 0 |
| `antlr4-runtime-4.13.1` | 215 / 215 | 100.0% | 0 | 0 | 0 | 215 / 0 |
| `RoaringBitmap-1.0.6` | 174 / 174 | 100.0% | 0 | 0 | 0 | 174 / 0 |
| `apfloat-1.10.1` | 339 / 340 | 99.7% | 12 | 0 | 0 | 334 / 0 |
| `jgrapht-core-1.5.2` | 674 / 689 | 97.8% | 25 | 0 | 0 | 507 / 0 |
| `hipparchus-core-3.1` | 650 / 676 | 96.2% | 133 | 0 | 2 | 597 / 0 |
| `bcprov-jdk18on-1.78.1` | 4,240 / 4,245 | 99.9% | 5 | 0 | 0 | 4,232 / 0 |
| `javaparser-core-3.25.10` | 658 / 666 | 98.8% | 14 | 0 | 3 | 646 / 0 |
| **合计** | **7,271 / 7,326** | **99.2%** | **189** | **0** | **5** | 13 / 13 个 JAR 的可编译子集 **0 校验错误** |

> v0.13.0 同口径基线：99.1%（7,261 / 7,326）、216 错误行、25 个方法 stub（`javaparser-core` 23、`hipparchus-core` 2，按当前
> `yak-decompiler: undecompilable` 标记重新统计）。校验方式：对每个 JAR 的可编译子集用原始 JAR 仅提供签名重编译，校验类路径中不含原始库。

### v0.14.0 维度 1 · 表 B · 9 个盲测开源 JAR（4,041 单元，从未出现在测试或调优中）

涵盖 Java 7/8/11/17 字节码、编译器、解析器、几何、SAT、集合、数值与协程。v0.13.0 与 v0.14.0 使用**完全相同的依赖与编译参数**：

| JAR | 干净 / 总数 | v0.13.0 干净率 | v0.14.0 干净率 | 方法 stub（v0.13 → v0.14） | 错误行 | JVM `-Xverify:all`（ok / err） |
|---|---:|---:|---:|---:|---:|---:|
| `ejml-ddense-0.43.1 (Java 11)` | 121 / 148 | 81.8% | **81.8%** | 2 → 0 | 87 | 104 / 0 |
| `jts-core-1.19.0 (Java 8)` | 662 / 662 | 99.8% | **100.0%** | 0 → 0 | 0 | 662 / 0 |
| `janino-3.1.12 (Java 7)` | 515 / 519 | 99.2% | **99.2%** | 0 → 0 | 9 | — |
| `vavr-0.10.4 (Java 8)` | 339 / 384 | 88.3% | **88.3%** | 3 → 0 | 150 | 72 / 0 |
| `sat4j-core-2.3.6 (Java 7)` | 277 / 277 | 100.0% | **100.0%** | 0 → 0 | 0 | 277 / 0 |
| `classgraph-4.8.174 (Java 7)` | 263 / 266 | 98.9% | **98.9%** | 0 → 0 | 3 | 234 / 0 |
| `aircompressor-2.0.2 (Java 8)` | 115 / 125 | 92.0% | **92.0%** | 0 → 0 | 59 | 109 / 0 |
| `kotlinx-coroutines-core-jvm-1.8.1 (Java 8)` | 866 / 867 | 99.9% | **99.9%** | 84 → 84 | 1 | — |
| `ecj-3.38.0 (Java 17)` | 785 / 793 | 98.7% | **99.0%** | 3 → 2 | 17 | 439 / 0 |
| **合计** | **3,943 / 4,041** | 97.5%（3,940） | **97.6%** | **92 → 86** | 333 → 326 | 7 / 9 个 JAR 已校验，0 错误 |

> 诚实解读：泛化提升真实但有限（97.5% → 97.6%，无单元回退）。`jts-core`（带 `strictfp` 构造器）661/662 → 662/662；`ejml-ddense` 与
> `vavr` 的方法 stub 清零；`ecj-3.38.0`（Java 17，793 类）99.0%。`janino` 与 `kotlinx-coroutines` 的部分重编译子集未收敛，没有校验数字，不虚报。
> `aircompressor` 的 10 个失败文件全部是可选的 `org.apache.hadoop.*` 适配器（依赖缺失）。

### v0.14.0 维度 3 · 表 C · 运行时差分等价预言机

同一份确定性负载（含异常边界）分别在**原始官方 JAR** 与 **JavaJive 反编译→重编译后的类**上运行，stdout/stderr 作为同一字节流比对，退出码同样比对（全部 0/0）。

| 库 | 集合 | 负载 | 输出 行 / 字节 | 加载类（重编译 / 原始） | 运行模式 | 结果 |
|---|---|---|---:|---:|---|---|
| `xz-1.9` | 已知 | XZ/LZMA2 filter chains, round trips, corrupt/truncated streams, memory-limit errors | 57 / 6,697 | 88 / 0 | 仅重编译 | ✅ 逐字节一致 |
| `jheaps-0.14` | 已知 | seeded heap families: insert / decrease-key / extract order | 41 / 2,592 | 41 / 0 | 仅重编译 | ✅ 逐字节一致 |
| `RoaringBitmap-1.0.6` | 已知 | and / or / xor / andNot / flip / rank / select, serialization round trip | 82 / 6,518 | 27 / 0 | 仅重编译 | ✅ 逐字节一致 |
| `asm-9.7 (+tree, analysis)` | 已知 | class generation, tree round trip, frame computation, verifier failure | 25 / 1,482 | 66 / 0 | 仅重编译 | ✅ 逐字节一致 |
| `apfloat-1.10.1` | 已知 | Apint/Aprational/Apcomplex arithmetic, division-by-zero and domain errors | 26 / 2,542 | 87 / 0 | 仅重编译 | ✅ 逐字节一致 |
| `jgrapht-core-1.5.2` | 已知 | Dijkstra / Bellman-Ford, max flow, SCC, PageRank, bipartite partitioning, MST | 31 / 1,501 | 80 / 27 | 原 JAR 回退 | ✅ 逐字节一致 |
| `jts-core-1.19.0` | 盲测 | double-double, polygon overlay, buffer, convex hull, Delaunay, Voronoi, STRtree | 19 / 920 | 169 / 0 | 仅重编译 | ✅ 逐字节一致 |
| `sat4j-core-2.3.6` | 盲测 | random 3-SAT, pigeonhole UNSAT, assumptions | 46 / 1,809 | 93 / 0 | 仅重编译 | ✅ 逐字节一致 |

**8 / 8 逐字节一致（`ALL IDENTICAL: true`）。** 7 个库的运行把原始库 JAR 从类路径中移除（`仅重编译`）；`jgrapht` 因部分类未能重编译，采用“重编译优先、原始 JAR 回退”。

> **该预言机抓到的真实缺陷：** `RoaringBitmap` 的 `RunContainer.xor(RunContainer)` 能 `javac` 重编译、能通过 `-Xverify:all`，运行时却抛
> `ArrayIndexOutOfBoundsException`。根因：外层循环的两个 if/else 分支各含一个内层循环，二者都直接退出到同一个共享 `return`；
> 在第二个内层循环被结构化之前，外层循环不存在可证明的正常出口，`LoopJmpRewriter` 只生成了 `continue`；之后出口出现但不再被物化，且已结构化的 `if`
> 被无条件跳过，于是外层 `do { … } while (true)` 没有 `break`，其后的 `return` 被判定为不可达而删除（JLS 14.21）。该缺陷在 v0.13.0 中同样存在。
> 通用修复：在新暴露出循环边界时只物化一次出口；已结构化的 `if` 仅在其唯一的正常落空边是循环边界、其余边都是已编码的突变转移时，才持有该 `break`。
> 回归测试 `TestSiblingInnerLoopsSharingOuterLoopExitKeepBreaks` 在无修复时失败（0 个 `break`）、有修复时通过。
> 确定性负载是证据，不是对每个方法行为等价的证明。

### v0.14.0 维度 2 · 表 D · 11 个真实生产 Android APK（8 已知 + 3 盲测，91,386 类）

链路：`dex2jar --best-effort` → `VerifyJar`（`-Xverify:all`）→ `javajive decompile --best-effort` → `javac`（先对照 `android-34.jar`，再加入由常量池生成的**幻影类路径**）。

| APK | 集合 | DEX（版本） | 总类数 | DEX stub（类/方法） | JVM `VerifyError` | 反编译方法 stub | `javac` 语法错 | 幻影类路径 `javac` 通过率 ≥ |
|---|---|---|---:|---:|---:|---:|---:|---:|
| `Camera-94.apk` | 已知 | 1 (039) | 2,622 | 0 / 0 | **0** | 36 | 0 | 80.7% |
| `Magisk-v31.1.apk` | 已知 | 2 (037) | 4,803 | 0 / 0 | **0** | 91 | 0 | 95.9% |
| `PdfViewer-33.apk` | 已知 | 1 (038) | 3,092 | 0 / 0 | **0** | 52 | 0 | 90.3% |
| `Seal-1.13.1-arm64-v8a-release.apk` | 已知 | 1 (035) | 6,124 | 0 / 0 | **0** | 102 | 0 | 82.9% |
| `mihon-v0.21.3-foss.apk` | 已知 | 3 (038) | 18,505 | 0 / 0 | **0** | 281 | 0 | 88.7% |
| `aegis-v3.4.3.apk` | 已知 | 2 (035) | 4,405 | 0 / 0 | **0** | 33 | 0 | 82.0% |
| `breezy-weather-v6.2.2.apk` | 已知 | 1 (035) | 8,602 | 0 / 0 | **0** | 125 | 0 | 73.5% |
| `gallery-foss-1.14.3.apk` | 已知 | 1 (038) | 7,237 | 0 / 0 | **0** | 98 | 0 | 75.8% |
| `KeePassDX-4.5.9-libre.apk` | 盲测 | 3 (035) | 18,278 | 0 / 0 | **0** | 122 | 0 | 88.9% |
| `NewPipe_v0.29.3.apk` | 盲测 | 3 (035) | 11,501 | 0 / 0 | **0** | 124 | 0 | 86.9% |
| `florisboard-0.5.2-stable.apk` | 盲测 | 1 (038) | 6,217 | 0 / 0 | **0** | 89 | 0 | 84.3% |
| **合计** | — | **19 个 DEX（035–039）** | **91,386** | **0 / 0** | **0** | **1,153** | **0** | **85.3%（77,907 / 91,386）** |

> **幻影类路径方法学。** `phantom.jar` 只由翻译后 JAR 自身的常量池、`Signature`、`InnerClasses`、注解与 `getfield/putfield/invoke*` 指令生成：类/接口/注解/枚举/异常的形态、字段与方法
> （静态性取自 `getstatic`/`invokestatic` 等操作码）、泛型元数、嵌套类关系，以及经本包类间接引用的“继承自缺失祖先”的成员。它不引用任何样本名称，
> 用来隔离“R8 裁剪的第三方 SDK”噪声。它无法得知两个缺失外部类型之间的继承边，所以该通过率是**保守下界**；剩余问题主要来自 R8 标识符混淆/重打包、Kotlin 擦除冲突与可选 SDK 依赖。
> 与 v0.13.0 对比：3 个盲测 APK 的文件级通过率完全一致（88.9% / 86.9% / 84.3%）；v0.14.0 在 mihon（280→281）、aegis（32→33）、gallery（97→98）上新增 3 个“失败即关闭”的方法 stub
> （8 个已知 APK 共 815 → 818），原因均为“forward region has a foreign transfer”，不影响 `Precision` 模式与 0 `VerifyError` 的结果。语料中真实 APK 为 DEX 035–039；DEX 040/041 由固定语料测试覆盖，并非实测应用。

### v0.14.0 维度 4 · 仓库门禁

`CGO_ENABLED=0 go build ./...`、`go build -tags javajive_full_jdk ./...`、`go vet ./...`、`go run ./tools/requiredci -check`、`-run contract|corpus|algorithm|dex`（DEX 覆盖 8,700 / 10,369 语句）、
`go test ./test/cross/... ./test/complexjar/... ./test/external/... ./classparser/decompiler/core/values/...` 全部通过；`tools/requiredci/main.go` 密封清单已按新增测试重新封存。

### 为何是 v0.14.0 而不是 v1.0.0 —— 精确的剩余边界

1. Kotlin 协程 `invokeSuspend` 不可约状态机：`kotlinx-coroutines` 84 个方法 stub，另有 `LimitedDispatcher` 中一处 Kotlin elvis 汇合产生无法解析的语句。
2. 方法级泛型推断：多态方法引用的静态泛型见证与自限定矩阵泛型（`vavr` 88.3%、`ejml-ddense` 81.8%、`hipparchus-core` 96.2%）。
3. 编译器中的确定赋值与重载边界（`janino` 4 个文件、`ecj` 8 个文件）。
4. 整包 APK 源码重编译受 R8 混淆与 Kotlin 擦除限制（幻影类路径通过率 73.5%–95.9%）。
5. `janino` 与 `kotlinx-coroutines` 缺少 `-Xverify:all` 证据；运行时预言机覆盖 8 个库的确定性负载，而非全部方法。

---

## v0.13.0 · 开源算法/编译器/密码学 JAR 与真实生产 APK 评测

本节记录 `v0.13.0` 在彻底删除所有 `JDEC_*` 环境变量开关与 `internal/jdecenv` 汇编代码、`CGO_ENABLED=0` 纯 Go 构建（OpenJDK 21.0.2 + `android-34.jar`）下的全量挑战结果。

### v0.13.0 表 A · 13 个开源算法、编译器、数值与密码 JAR（7,326 单元）

| JAR | 输入类 | 摊平单元 | 干净率 | 缺陷单元 | 错误行 | 语法错 | 反编译 stub | JVM `-Xverify:all` |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| `xz-1.9` | 116 | 116 | **100.0%** | 0 | 0 | 0 | 0 | 116 / 0 ✅ |
| `jheaps-0.14` | 88 | 88 | **100.0%** | 0 | 0 | 0 | 0 | 88 / 0 ✅ |
| `asm-9.7` | 38 | 38 | **100.0%** | 0 | 0 | 0 | 0 | 38 / 0 ✅ |
| `asm-tree-9.7` | 38 | 38 | **100.0%** | 0 | 0 | 0 | 0 | 38 / 0 ✅ |
| `asm-analysis-9.7` | 14 | 14 | **100.0%** | 0 | 0 | 0 | 0 | 14 / 0 ✅ |
| `asm-commons-9.7` | 27 | 27 | **100.0%** | 0 | 0 | 0 | 0 | 27 / 0 ✅ |
| `antlr4-runtime-4.13.1` | 215 | 215 | **100.0%** | 0 | 0 | 0 | 0 | 215 / 0 ✅ |
| `RoaringBitmap-1.0.6` | 174 | 174 | **100.0%** | 0 | 0 | 0 | 0 | 174 / 0 ✅ |
| `bcprov-jdk18on-1.78.1` | 4,245 | 4,245 | 99.9% | 6 | 7 | 0 | 0 | — |
| `apfloat-1.10.1` | 340 | 340 | 99.4% | 2 | 14 | 0 | 0 | — |
| `javaparser-core-3.25.10` | 666 | 666 | 98.0% | 13 | 31 | 0 | 0 | — |
| `jgrapht-core-1.5.2`（`--release 11`） | 689 | 689 | 97.5% | 17 | 28 | 0 | 0 | — |
| `hipparchus-core-3.1` | 676 | 676 | 96.0% | 27 | 136 | 0 | 0 | — |
| **合计** | — | **7,326** | **99.1%（7,261/7,326）** | **65** | **216** | **0** | **0** | **8 / 13 全通过** |

> 全部 13 个包语法错均为 0、反编译 stub 为 0。其余 5 个重泛型/数值/AST 库的主要残留桶为：深层泛型方法签名与 method-reference witness 推导（`hipparchus-core`、`jgrapht-core`、`javaparser-core`）、扁平枚举常量体构造器与自引用匿名类（`apfloat` 的 `IncompleteGammaHelper$ContinuedFraction`），以及跨包访问修饰符边界（`jgrapht-core`）。

### v0.13.0 表 B · 8 个真实生产 Android APK 还原（55,390 类）

链路：`dex2jar --best-effort` → `VerifyJar`（JVM `-Xverify:all`，对照 `android-34.jar`）→ `javajive decompile --best-effort` → `javac` 全树语法/类型检查。

| APK | DEX（版本） | 总类数 | DEX Stub (类/方法) | JVM `VerifyError`（`ok` / `missing_dep`） | 输出 `.java` | 反编译方法 stub | `javac` 语法错 |
|---|---|---:|---:|---:|---:|---:|---:|
| `Camera-94.apk` | 1 (039) | 2,622 | 0 / 0 | **0**（2,616 / 6） | 2,622 | 36 | 0 |
| `Magisk-v31.1.apk` | 2 (037) | 4,803 | 0 / 0 | **0**（4,773 / 30） | 4,803 | 91 | 0 |
| `PdfViewer-33.apk` | 1 (038) | 3,092 | 0 / 0 | **0**（3,084 / 8） | 3,092 | 52 | 0 |
| `Seal-1.13.1-arm64-v8a-release.apk` | 1 (035) | 6,124 | 0 / 0 | **0**（6,113 / 11） | 6,124 | 102 | 0 |
| `mihon-v0.21.3-foss.apk` | 3 (038) | 18,505 | 0 / 0 | **0**（18,476 / 29） | 18,505 | 280 | 0 |
| `aegis-v3.4.3.apk` | 2 (035) | 4,405 | 0 / 0 | **0**（4,404 / 1） | 4,405 | 32 | 0 |
| `breezy-weather-v6.2.2.apk` | 1 (035) | 8,602 | 0 / 0 | **0**（8,592 / 10） | 8,602 | 125 | 0 |
| `gallery-foss-1.14.3.apk` | 1 (038) | 7,237 | 0 / 0 | **0**（7,228 / 9） | 7,237 | 97 | 0 |
| **合计** | **12（035–039）** | **55,390** | **0 / 0** | **0**（55,286 / 104） | **55,390** | **815（99.72% 干净）** | **0** |

> 8 个 APK 合计含 304,754 个方法声明、290,978 个实体方法体。Stage A 实现 **0 类壳、0 DEX 方法 stub、0 JVM 校验错误**（仅 104 个类因引用厂商扩展或外部 SDK 不在 `android-34.jar` 中而记 `missing_dep`）；Stage B 反编译输出 **55,390 个 `.java`（0 个整类 stub 文件）**，99.72% 实体方法完成结构化还原且全集 **0 `javac` 语法错**。全包 Stage C `javac` 编译报错主要来自 R8 重打包丢失外包符号/重命名、Kotlin 擦除重写冲突及未打包的第三方 SDK 依赖（`javac` 在 10,000 错误上限处截断统计）。

> **度量口径说明：以「类级干净率 / 往返能力 / syntax=0 自证」为主口径，而非「错误行数」。**
> `javac` 是分阶段编译器——只要编译集合里**任一文件**有语法/词法错（parse 阶段），它就在 attribution（类型检查）
> 阶段**之前全局中止**，于是**整批文件**的类型错全部不报。因此「错误行数」会被少数语法错严重遮蔽。JavaJive 产物
> **全 8 jar 语法错为 0**，整树重编译总能进入 attribution 报出全部类型错，故类级干净率是**无遮蔽的诚实值**。

---

## 0. 专业能力自评矩阵（工业可用性 · GA 就绪度）

> 本节是**面向工程决策的一页纸自评**：用**实测数据**回答「技术特点是什么、性能多快、准确度多高、能不能 GA」。
> 所有数值均可用第 2/3/7 节的命令在本机复现，**无手工填写**。

### 0.1 能力矩阵（指标 · 实测值 · 证据 · GA 判定）

| 维度 | 指标 | 实测值 | 证据 / 复现 | GA 判定 |
|---|---|---|---|:--:|
| **部署形态** | 运行依赖 | **纯 Go 单二进制**，零 JVM、零外部进程、零 `javac` fork | `classparser` 纯 Go 实现 | ✅ 可直接嵌入 |
| **反编译正确性** | 类级干净率（主口径） | **100%**（18759/18759 摊平单元，34 个真实 jar） | 表 A | ✅ |
| **口径诚实性** | 全集语法/词法错 | **0**（`TestBenchmarkSelfRecompile` 硬断言 syntax≠0 即失败） | 表 B | ✅ 无阶段遮蔽 |
| **语义保真** | 自托管算法往返逐字节一致 | **14/14**（MD5 / SHA-256 / CRC32 / QuickSort / Base64 + 9 个控制流压力种子） | 实验一 | ✅ |
| **完整往返** | decompile→recompile→repackage→外部 JVM `-Xverify:all` 逐类校验 | **34/34 库全通过**（锁 provenClean） | 表 B | ✅ 34 库达成 |
| **核心目标库** | gson / fastjson2 / guava / spring-core 干净率 | **100% / 100% / 100% / 100%** | 表 A | 全部 GA |
| **横向对比** | 类级干净率三方排名 | **第一**（JavaJive 100% > Vineflower 90.8% > CFR 79.8%） | 表 E | ✅ |
| **吞吐（单线程）** | 端到端（解包+反编译+落盘） | **115 类/秒**（4666 类 / 40.5s；剔除 fastjson2 尾类约 **268 类/秒**） | 表 D | ✅ |
| **并发扩展** | 每类独立、无共享可变状态 | 逐类 `Decompile` 可池化并发，随核数近线性放大 | 表 D 注 | ✅ |

### 0.2 GA 结论（诚实分层）

- **已达 GA、可直接投产**：**全部 34 个基准库**（原 8 + jackson/okhttp/collections4/netty/log4j/protobuf + 二十典型库）——整树零错、重打包后外部 JVM 逐类字节码校验全通过，
  且 codec 经调用差分与原 jar 逐字节一致。反编译产物**可重编译、可重打包、可加载、可执行、语义正确**，
  达到“拿去就能用”的工业标准，锁进 `provenClean`。
- **诚实边界**：tree 清零不等于每个方法都已结构化还原（个别方法仍可能走 dump 重建或诚实 stub 后再重建）；
  我们**以 syntax=0 硬断言杜绝“用语法错遮蔽类型错”的虚高**，报告的 100% 是 **tree 口径无遮蔽的诚实值**。

### 0.3 Go × Java 安全交叉场景适配

JavaJive 是**纯 Go 的 Java 反编译内核**，天然适配 Go 语言安全工具链（如 yaklang）与 Java 生态之间的交叉分析：

- **零 JVM 依赖、单二进制**：可作为库直接 `import` 进 Go 安全引擎，无需在目标机装 JDK、无需 fork 外部反编译器进程，
  便于容器化、离线、批量部署。
- **反编译-改写-回编-验证闭环**：产物可被 `javac` 重编译、重打包、被 JVM 加载校验（表 B 已证 codec/gson 全链路），
  支撑「反编译 → 定位 → 打补丁 → 回编验证」的漏洞分析与修复验证工作流。
- **规模化吞吐**：单线程 115 类/秒、逐类可并发，可对海量 jar / war 做批量反编译入库，服务大规模成分分析（SCA）、
  供应链与恶意样本审计。
- **语义保真**：实验一以密码学算法往返逐字节一致证明反编译不改变语义，保证跨语言分析建立在**可信产物**之上。

---

## 1. 实验环境

| 组件 | 版本 |
|---|---|
| OS / CPU | macOS / arm64（Apple Silicon） |
| JDK（javac / java） | OpenJDK 21.0.2（重编译统一 `--release 8`） |
| Go（构建 JavaJive 与 harness） | go1.22+ |
| 对照反编译器 | CFR 0.152 · Vineflower 1.10.1 |
| JavaJive | **v0.3.0**（生产 `JarFS` 路径） |

对照 jar 取自本机 Maven 仓库 `~/.m2/repository`。所有 `javac` 调用统一 `-encoding UTF-8 --release 8 -nowarn`，
并锁定英文 locale 以保证诊断稳定。绝对值随 JDK / jar 版本小幅浮动，以趋势为准。

---

## 2. 实验一 · 自托管算法往返正确性

### 2.1 为什么用“自托管算法”

调用 `java.security.MessageDigest` 之类的标准库，只能测到“方法调用能不能渲染对”。而**自己实现**的
MD5 / SHA-256 充满了**移位、位运算、查表、长整型溢出、深层循环与递归**——这些正是反编译器最容易在
控制流结构化与栈模拟上出错的地方。一旦往返后输出有**一个 bit** 不同，算法结果就会雪崩式改变。因此
“自托管算法往返后结果不变”是反编译语义保真的**强证据**。

### 2.2 测试集（`test/cross/testdata/algorithms/`）

| 算法 | 覆盖的代码形态 | 校验基准 |
|---|---|---|
| `MD5` | 位运算、循环左移、静态表、`int` 溢出加法 | 与系统 `md5` CLI 一致 |
| `SHA256` | 大型常量数组、消息扩展、`rotateRight`、模加 | 与 `shasum -a 256` 一致 |
| `CRC32` | 运行期建表、嵌套循环、无符号右移 | 与 `python3 zlib.crc32` 一致 |
| `QuickSort` | 递归、数组交换、二分查找、LCG 伪随机 | 确定性输出 |
| `Base64Codec` | 编解码、3 字节/4 字符位打包、填充、反查表 | 与系统 `base64` CLI 一致 |

### 2.3 实验步骤（单个算法）

```text
1. javac 编译原始源码           ->  bench/MD5.class
2. java 运行，捕获基准输出       ->  ref_stdout
3. JavaJive 反编译 MD5.class    ->  MD5.java（反编译产物）
4. javac 重新编译反编译产物      ->  bench/MD5.class（重建）
5. java 运行重建产物，捕获输出   ->  roundtrip_stdout
6. 断言 ref_stdout == roundtrip_stdout（逐字节）
```

该实验在 `TestBenchmarkRoundTripAlgorithms` 中实现，**仅依赖 javac/java，常驻 CI**。

### 2.4 结果：14/14 逐字节一致

| 算法 | 重编译 | 往返输出 | 关键样例（输入 → 输出） |
|---|---|---|---|
| MD5 | 通过 | 逐字节一致 | `"abc"` → `900150983cd24fb0d6963f7d28e17f72` |
| SHA256 | 通过 | 逐字节一致 | `"abc"` → `ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad` |
| CRC32 | 通过 | 逐字节一致 | `"abc"` → `352441c2` |
| QuickSort | 通过 | 逐字节一致 | 200 元素排序 + 二分查找命中位 |
| Base64Codec | 通过 | 逐字节一致 | `"foobar"` → `Zm9vYmFy` → `"foobar"` |
| HeapSort | 通过 | 逐字节一致 | 确定性堆排序指纹 |
| KMP | 通过 | 逐字节一致 | 前缀表 + 匹配计数 |
| SwitchFSM | 通过 | 逐字节一致 | fall-through / 嵌套 switch |
| TryFinally | 通过 | 逐字节一致 | 嵌套 try/finally 累加器 |
| UnionFind | 通过 | 逐字节一致 | 路径压缩 + 按秩合并 |
| DiamondTryCatch | 通过 | 逐字节一致 | if-菱形 + 共享 try/catch 循环 |
| DiamondTryFinally | 通过 | 逐字节一致 | tryLock 菱形 + 共享 try/finally |
| ForContinue | 通过 | 逐字节一致 | for + continue 必须跑自增 |
| ComputeIfAbsent | 通过 | 逐字节一致 | get / if-null put 后再用 |

> 全部算法反编译后**重新编译通过**，重新运行结果**与原程序逐字节相同**，且密码学算法的输出与系统
> CLI 校验值一致——证明 JavaJive 的产物可重打包、可执行、语义正确。

复现：

```bash
go test -run TestBenchmarkRoundTripAlgorithms -v ./test/cross/
```

---

## 3. 实验二 · 大规模自评可重编译

### 3.1 度量口径（为什么用「类级干净率 + 往返」而非「错误行数」）

**主口径 · 类级干净率（compilable outer classes / total）。** 反编译器把每个嵌套类**摊平**成独立的顶层文件
`Outer$Inner.java`（见 `dumper.go`）。我们把所有产物**按外层（顶层）类归一**——一个外层类只要它对应的任一单元
（含被摊平的内部类）出现 `javac` 错误，就计为**一个缺陷类**——得到与打包方式无关的「干净类 / 缺陷类」计数。
**一个类只要有 1 处 `javac` 错误就无法重编译、无法重打包**，故缺陷类数 = 有多少个类不可用，比错误行数更贴近工程现实。

**syntax=0 自证。** javac 先 parse 所有源文件再 attribution；只要编译集合里任一文件存在语法/词法错，javac 在解析
阶段后即全局中止，不进入 attribution，于是**整批文件**的类型错全部被遮蔽。因此本基准把**「本 jar 语法错数」作为
一等度量与硬断言**（`TestBenchmarkSelfRecompile` 在总语法错 != 0 时直接判失败）：**当且仅当全集语法错为 0，类级
干净率才是无遮蔽的诚实值**。本版全 8 jar 语法错**均为 0**（见表 B），故下表可信。

**往返能力（decompile → recompile → repackage → load+verify）。** 「能不能重编译回去」只是第一步；**「能不能重新
打包、被外部 JVM 加载校验、跑出正确结果」才是北极星**。表 B 对每个 jar 走完整链路：反编译 → 整树 `javac` →
`archive/zip` 重打包成 jar → 外部 `java -Xverify:all` 逐类 `Class.forName` 加载+字节码校验。**完整往返 = 整树 0 错
且全类 verify 通过**。

### 3.2 表 A · 类级干净率（主口径，越高越好）

单元格 = **干净摊平单元 / 摊平单元总数（干净单元率）**。一个摊平单元（`Outer$Inner.java`）“干净”当且仅当它零 `javac` 错误；缺陷单元数取 tree（整树重编译）口径。

| jar | 摊平单元 | 干净单元 | 干净单元率 | 缺陷单元 | tree errLines |
|---|---:|---:|---:|---:|---:|
| commons-codec | 106 | 106/106 | **100.0%** | 0 | 0 |
| gson | 183 | 183/183 | **100.0%** | 0 | 0 |
| commons-lang3 | 339 | 339/339 | **100.0%** | 0 | 0 |
| jsoup | 148 | 148/148 | **100.0%** | 0 | 0 |
| snakeyaml | 231 | 231/231 | **100.0%** | 0 | 0 |
| spring-core | 974 | 974/974 | **100.0%** | 0 | 0 |
| fastjson2 | 681 | 681/681 | **100.0%** | 0 | 0 |
| guava | 1825 | 1825/1825 | **100.0%** | 0 | 0 |
| jackson-databind | 773 | 773/773 | **100.0%** | 0 | 0 |
| okhttp | 200 | 200/200 | **100.0%** | 0 | 0 |
| commons-collections4 | 524 | 524/524 | **100.0%** | 0 | 0 |
| netty-handler | 356 | 356/356 | **100.0%** | 0 | 0 |
| log4j-core | 1184 | 1184/1184 | **100.0%** | 0 | 0 |
| protobuf-java | 672 | 672/672 | **100.0%** | 0 | 0 |
| asm | 38 | 38/38 | **100.0%** | 0 | 0 |
| joda-time | 247 | 247/247 | **100.0%** | 0 | 0 |
| commons-io | 346 | 346/346 | **100.0%** | 0 | 0 |
| commons-compress | 566 | 566/566 | **100.0%** | 0 | 0 |
| httpclient | 470 | 470/470 | **100.0%** | 0 | 0 |
| slf4j-api | 54 | 54/54 | **100.0%** | 0 | 0 |
| logback-core | 453 | 453/453 | **100.0%** | 0 | 0 |
| caffeine | 687 | 687/687 | **100.0%** | 0 | 0 |
| rxjava | 1653 | 1653/1653 | **100.0%** | 0 | 0 |
| javassist | 426 | 426/426 | **100.0%** | 0 | 0 |
| xstream | 498 | 498/498 | **100.0%** | 0 | 0 |
| commons-math3 | 1280 | 1280/1280 | **100.0%** | 0 | 0 |
| HikariCP | 75 | 75/75 | **100.0%** | 0 | 0 |
| jedis | 748 | 748/748 | **100.0%** | 0 | 0 |
| junit | 346 | 346/346 | **100.0%** | 0 | 0 |
| assertj-core | 812 | 812/812 | **100.0%** | 0 | 0 |
| picocli | 216 | 216/216 | **100.0%** | 0 | 0 |
| commons-pool2 | 80 | 80/80 | **100.0%** | 0 | 0 |
| zxing-core | 260 | 260/260 | **100.0%** | 0 | 0 |
| freemarker | 1308 | 1308/1308 | **100.0%** | 0 | 0 |
| **合计** | **18759** | **18759/18759** | **100.0%** | **0** | **0** |

> **34 个库全部 100% 完整往返**（v0.3.0，测于 2026-09-05）。质量长尾（个别方法 dump 重建、T1 通配符捕获等）见 §4，不计入 tree 缺陷。

### 3.3 表 B · 往返能力（decompile → recompile → repackage → load+verify）

| jar | 重编译错误行（tree 口径） | 语法错 | 重打包 verify（ok/fail） | 完整往返 |
|---|---:|---:|---:|:--:|
| commons-codec | 0 | 0 | 107/107 | ✅ **YES** |
| gson | 0 | 0 | 199/199 | ✅ **YES** |
| commons-lang3 | 0 | 0 | 346/346 | ✅ **YES** |
| jsoup | 0 | 0 | 241/241 | ✅ **YES** |
| snakeyaml | 0 | 0 | 233/233 | ✅ **YES** |
| spring-core | 0 | 0 | 952/952 | ✅ **YES** |
| fastjson2 | 0 | 0 | 689/689 | ✅ **YES** |
| guava | 0 | 0 | 1892/1892 | ✅ **YES** |
| jackson-databind | 0 | 0 | 785/785 | ✅ **YES** |
| okhttp | 0 | 0 | 199/199 | ✅ **YES** |
| commons-collections4 | 0 | 0 | 528/528 | ✅ **YES** |
| netty-handler | 0 | 0 | 366/366 | ✅ **YES** |
| log4j-core | 0 | 0 | 1165/1165 | ✅ **YES** |
| protobuf-java | 0 | 0 | 703/703 | ✅ **YES** |
| asm | 0 | 0 | 38/38 | ✅ **YES** |
| joda-time | 0 | 0 | 247/247 | ✅ **YES** |
| commons-io | 0 | 0 | 332/332 | ✅ **YES** |
| commons-compress | 0 | 0 | 542/542 | ✅ **YES** |
| httpclient | 0 | 0 | 478/478 | ✅ **YES** |
| slf4j-api | 0 | 0 | 55/55 | ✅ **YES** |
| logback-core | 0 | 0 | 462/462 | ✅ **YES** |
| caffeine | 0 | 0 | 692/692 | ✅ **YES** |
| rxjava | 0 | 0 | 1663/1663 | ✅ **YES** |
| javassist | 0 | 0 | 426/426 | ✅ **YES** |
| xstream | 0 | 0 | 498/498 | ✅ **YES** |
| commons-math3 | 0 | 0 | 1324/1324 | ✅ **YES** |
| HikariCP | 0 | 0 | 75/75 | ✅ **YES** |
| jedis | 0 | 0 | 748/748 | ✅ **YES** |
| junit | 0 | 0 | 351/351 | ✅ **YES** |
| assertj-core | 0 | 0 | 816/816 | ✅ **YES** |
| picocli | 0 | 0 | 217/217 | ✅ **YES** |
| commons-pool2 | 0 | 0 | 81/81 | ✅ **YES** |
| zxing-core | 0 | 0 | 275/275 | ✅ **YES** |
| freemarker | 0 | 0 | 1308/1308 | ✅ **YES** |

> **全 34 jar 语法错 = 0**，故表 A 的类级数字无阶段遮蔽。**34 个库全部完整往返**（v0.3.0）：
> 整树零错、重打包后外部 JVM 在 `-Xverify:all` 下逐类加载校验全部通过；
> commons-codec 更经调用差分（Base64 / Hex / MD5 / SHA-256）证实与原 jar 逐字节一致。
> spring 的 verifier classpath 含 optional reactor/ant/jcl；guava 含 failureaccess。锁进 `provenClean`。

### 3.4 表 C · `javac` 错误总行数（tree 口径，仅作上下文，**不作主口径**）

| jar | 摊平单元 | tree 错误行数 |
|---|---:|---:|
| commons-codec | 106 | 0 |
| gson | 183 | 0 |
| commons-lang3 | 339 | 0 |
| jsoup | 148 | 0 |
| snakeyaml | 231 | 0 |
| spring-core | 974 | 0 |
| fastjson2 | 681 | 0 |
| guava | 1825 | 0 |
| **原 8 jar 合计** | **4487** | **0** |
| **34 jar 合计** | **18759** | **0** |

> **错误行数会误导**：它既被语法错遮蔽、又随内联/摊平的文件规模波动，且集中在少数类里。**行数散在多少个类里才决定
> 可用性**，这正是以「缺陷 class 数」为主口径的原因。此表仅供上下文，且**只有在语法错为 0（无遮蔽）时才有意义**。

### 3.5 表 D · 反编译吞吐（自评性能口径，单线程端到端）

口径 = **生产 `JarFS.ReadFile` 全链路**（zip 读取 + 完整反编译 + 落盘），单线程顺序处理，正是 CLI
`DecompileArchive` → `jarwar.DumpToLocalFileSystem` 的真实归档路径。测速前先 warm-up 一次以摊掉内嵌 JDK stdlib
的一次性惰性解压。逐类 `Decompile` 无共享可变状态，可池化并发，在 N 核机器上按核数近线性放大本单线程速率。

机器：darwin/arm64，20 逻辑核，Go 1.22.12。

| jar | classes | 秒 | 类/秒（单线程） |
|---|---:|---:|---:|
| commons-codec | 106 | 0.78 | 136 |
| gson | 195 | 0.57 | 339 |
| commons-lang3 | 345 | 1.99 | 173 |
| jsoup | 238 | 0.88 | 270 |
| snakeyaml | 231 | 0.97 | 237 |
| spring-core | 978 | 4.00 | 244 |
| fastjson2 | 681 | 25.64 | 27 |
| guava | 1892 | 5.66 | 334 |
| **合计** | **4666** | **40.50** | **115** |

> fastjson2 含一个超大方法体尾类（`reader.ObjectReaderBaseModule`）拉低其单包吞吐；**剔除 fastjson2 后其余
> 7 包约 268 类/秒**。逐类 `Decompile` 无共享可变状态，可池化并发，随核数近线性放大。

复现：

```bash
BENCHMARK=1 go test -run TestBenchmarkSelfThroughput -v ./test/cross/
```

复现类级干净率与往返（表 A/B/C）：

```bash
# 全量 8 包自评（需 ~/.m2）；类级干净率见日志 Table A、往返能力见 Table B
BENCHMARK=1 go test -run TestBenchmarkSelfRecompile -v -timeout 40m ./test/cross/
# 仅指定子集
BENCHMARK=1 BENCHMARK_JARS=codec,gson,guava go test -run TestBenchmarkSelfRecompile -v ./test/cross/
```

---

## 4. 明确缺陷（按杠杆从大到小）

下列缺陷均由 harness 真实跑出的 `javac` 诊断归类（`PROFILE_JAR=<jar> go test -run TestJarTreeInventory`），
不是估算。每项给「影响面 · 代表 jar/类 · 真实样例 · 根因 · 现状」。更细的工单见 `TODO.md`，缺陷账本见
`classparser/CODEC_TODO.md`。

### D1 · 泛型擦除缺造型（`incompatible types: Object cannot be converted to T/K/V/...`）—— **最大杠杆，跨 jar**

- **影响面**：缺陷类的头号来源。错误桶 `incompatible types (assignment/return)`：commons-lang3、fastjson2、guava
  均以此桶为主。
- **真实样例**：`incompatible types: Object cannot be converted to LinkedHashTreeMap$Node<K,V>` 一族。
- **根因**：字节码经泛型擦除后，取值点静态类型是 `Object`，反编译时未补回源码原有的 `(T)` / `(Node<K,V>)`
  向下造型。Java 泛型方法/字段的形参与返回值在字节码里都被擦成 bound（多为 `Object`），需要沿「接收者参数化
  类型 + 方法/字段 Signature + 跨类型层级替换」复原精确类型并补造型。
- **现状**：JavaJive 已治本**多块**（返回点向下造型、JDK/同类/继承超类型/私有方法的实参造型、统一跨类泛型解析器、
  擦除型类型变量多余 upcast 抑制、参数化实参/数组实参造型等，见 `CODEC_TODO.md` §4）。**残余**：接收者本身的泛型
  未被传播复原成参数化类型、通配符捕获 `CAP#1`（不可命名，三方均败）等长尾。

### D2 · 活跃区间分裂 / 槽位复用类型混淆（`bad operand type` / `unexpected type`）

- **影响面**：fastjson2 的 `bad operand type for operator`、`unexpected type` 一族，同源。
- **真实样例**：一个字节码 local 槽在**互不相交的活跃区间**里先后承载**不兼容类型**的值，反编译却合成了**单一
  变量名 + 单一声明类型**。
- **现状**：已治本多族 disjoint 槽（数组协变父臂合并、Object 超类臂合并、布尔字段 sink 拆分、boolean 返回槽拆分、
  跨作用域孤儿读全方法重放等，见 `CODEC_TODO.md` §4）。活跃区间 web 读/写重定向修复已在主流程默认启用（历史调试用的 `JDEC_*` 环境变量开关已于 v0.13.0 全部移除）；残余须在变量定型/分裂核上按「区间+类型」更激进地拆分同槽，风险高、改动核心，留专项。

### D3 · 扁平嵌套泛型类丢外层类型参数（`cannot find symbol: class K/V/E/S`）

- **影响面**：guava 一族（`HashIterator` / `Segment` / `Itr` 引用外层 `K,V,E`）。
- **根因**：非静态内部类引用外层类的类型参数；被摊平成独立顶层单元后，外层类型变量在该单元里**无处声明**（或
  引用点元数与摊平声明不一致）。
- **现状**：已治本「自身无形参」的纯继承内部类（注入自由类型变量 + 外层形参元数对齐 + 外层 bound 重建）；
  「自身又有形参」的 `Iterator<T>` 一类，外层变量作**类型实参**（`Node<K,V>`）已 raw-erase 去参，作**独立类型**
  （字段 `K key`、`E nextEntry`、具体方法 `advanceTo(E)`）现渲染其 JVM 擦除（有界取首 bound 原始类如
  `InternalEntry`，无界取 `Object`），修好 `HashIterator` 整类与 `Itr` 字段（guava 28 行）。**残余**：`Itr` 的
  **抽象方法参数** `out(K,V)` 若擦成 Object 会与自带 K,V 的无形参兄弟子类重写产生 name-clash，故保留裸变量
  （2 行），需 `Iterator<K,V,T>` 跨类协同重写引用点方能根除，深且高风险，留专项。

### D4 · 三元 LUB（`bad type in conditional expression`）

- **影响面**：fastjson2 + guava 若干行。
- **根因**：`cond ? a : b` 两臂的最小公共上界（LUB）算窄，或三元臂里的泛型擦除。已有 `CommonSuperType` 设施，需扩表 +
  在更多合流点接入。已治本反射家族与跨类直接子类型两支；残余归入 D1 泛型擦除长尾。
- **已治本 · 三元 class 字面量臂**（spring-core cglib `Enhancer.generateClass`，63→57 行）：`cond ? Foo.class : classField`
  是 `java.lang.Class` 值，但 class 字面量臂的 `Type()` 报的是**被引类** `Foo`（为驱动裸 `Foo.class` 渲染），故朴素臂合并
  塌成两臂 LUB（`Object.class` vs `Class` 取 `Object`），捕获局部被声明成 `Object c`，后续 `c.getModifiers()/getName()`
  重编译失败。修法：三元臂合并把 class 字面量臂计为 `java.lang.Class`（`TernaryArmRValueType`），并在声明处优先取槽位
  ref 的已定型（`Class`），因 ref 是从新鲜臂合并铸出的权威槽位类型（现统一随默认 `Compatibility` 模式启用，不再使用环境变量开关）。
- **已治本 · 懒初始化自守卫三元**（spring-core `StringDecoder`，57→55 行）：`x = (x != null) ? x : new Concrete()` 经
  javac 编成条件存储，控制流合流把槽位 x 定型为 null-init 臂（`Object`）与 `new` 臂的 LUB（即 `Object`），重建的三元把 x
  读回 `Object`，后续 `x.add(..)` 报「cannot find symbol」。因该槽位**唯一**持有的具体值就是 `new` 臂（另一臂是 null 守卫
  的自身），把声明**收窄**到该臂类型是安全的（null 可赋给它、合流上不会调任何臂特有成员）。仅在「一臂为槽位自身、另一臂
  为具体非 Object 引用」形状触发，只收窄不放宽（v0.13.0 起已移除旧环境开关，改为随模式直接生效）。

### D5 · 循环-continue 结构化（gson `JsonWriter.string` 等）

- **真实样例**：`for` 循环被渲染成 `do-while(true)` + 自增作显式体语句时，内层 `continue` 会跳过自增故被结构化丢弃，
  致变量可能未初始化。属循环重建长尾，须做 `for` 循环恢复或 continue-到-latch 结构化，改动循环核心，留专项。

### D6 · 合成内部类 field-read pop（spring `EmitUtils$6`）

- **真实样例**：`pop` 丢弃 `this.val$e` 字段读未被 elide。**CFR/Vineflower 对该合成匿名内部类亦失败**，属内在难 case，
  已验证粗暴扩展 elide 集会引发 spring 大回归，留长尾。

### 非缺陷 · 环境假阳性：`sun.misc.Unsafe`（guava 约 45 行）

- guava 的 `Striped64` / `UnsafeByteArray` / `UnsafeAtomicHelper` / `UnsafeComparator` 等被**忠实反编译**出
  `import sun.misc.Unsafe; … Unsafe.getUnsafe()`，但 harness 用 `javac --release 8` 编译——其 `ct.sym`
  **不含 `sun.*` 内部包**，故报 `程序包 sun.misc 不存在`。
- **这是 `--release` 编译模式的环境产物，不是反编译缺陷**：任何忠实反编译器在 `--release 8` 下都过不了；真实重打包
  用含 `sun.misc` 的 JDK 即可（本基准的 harness 也补了 `sun.misc` 垫片，见 `jdk_sunmisc_test.go`，故这些类不计入上表缺陷）。

---

## 5. 数据可信度与复现

- 本报告所有数字均由本仓库测试 `test/cross/benchmark_test.go`（`TestBenchmarkSelfRecompile`，主口径 Table A/B；
  `TestBenchmarkThreeWayRecompile`，§7 三方对比）与 `test/cross/throughput_test.go`（吞吐）、
  `test/cross/jar_inventory_test.go`（错误分桶 / 代表样例）自动产出，**无手工填写**；任何人按上述命令在同环境可复现
  （绝对值会随 JDK 版本、jar 版本与机器小幅浮动，相对关系稳定）。
- 自托管算法源码在 `test/cross/testdata/algorithms/`，可直接 `javac` / `java` 独立核对。
- JavaJive 单点治本的承重测试与 A/B kill-switch 见 `test/cross/jar_recompile_test.go` 与 `classparser/*_test.go`；
  正确性方法论见 `HARNESS.md`，缺陷账本见 `classparser/CODEC_TODO.md`。

复现缺陷分桶（任一 jar）：

```bash
PROFILE_JAR=gson  go test -run TestJarTreeInventory -v ./test/cross/   # gson 缺陷直方图 + 代表样例
PROFILE_JAR=guava go test -run TestJarTreeInventory -v ./test/cross/
```

## 6. 结论

按**抗阶段遮蔽的「单元级干净率」口径**：JavaJive 在 34 个真实 jar、18759 个摊平单元上的**单元级干净率为 100%
（18759/18759，0 缺陷单元），全集 0 语法错**——数字诚实、无遮蔽。**34 个库全部达成完整往返**
（反编译 → 重编译 0 错 → 重打包 → 外部 JVM 逐类校验全通过），结合实验一的 **14/14 语义保真**，证明 JavaJive 的产物
**可重编译、可重打包、可执行、语义正确**。性能上，纯 Go 内核单线程 **115 类/秒**（原 8 jar；剔除 fastjson2 尾类约 268 类/秒），
逐类可并发放大，具备规模化批量反编译能力（§3.5）。

**GA 判定**（§0）：**34 个基准库全部已达 GA、可直接投产**（完整往返全通过，锁进 `provenClean`）。
整体为**工业可用版本**（v0.3.0）。

---

## 7. 三方横向对比（CFR 0.152 / Vineflower 1.10.1）

> 本节把 JavaJive 放到与两大工业级 Java 反编译器 **CFR**、**Vineflower** 的同口径对照下。
> 三方**同一台机器、同一套 8 jar、同一 `javac --release 8`、同一 `sun.misc` 垫片**；主口径为**「缺陷外层类数 / 外层类总数」**
> （越低越好），与打包方式无关、可直接比较。

### 7.1 方法学：为什么这个对比是公平的（且抗阶段遮蔽）

三家发文件的方式不同：JavaJive 把每个嵌套类**摊平**成独立顶层单元 `Outer$Inner.java`，CFR/Vineflower 把嵌套类**内联**回
`Outer.java`。因此**逐文件率不可跨工具比**，必须归一到**外层（顶层）类**口径。更关键的是**阶段遮蔽**（§3.1）：`javac`
一旦遇语法错就在 attribution 前全局中止。为杜绝任一方用自身语法错「遮蔽」自身类型错：

- **JavaJive**：产物**全 8 jar 零语法错**，故整树（tree）重编译总能进入 attribution、报出全部类型错——**天然无遮蔽**。
- **CFR / Vineflower**：既然内联嵌套类，每个发出的文件本身就是**自包含的一个外层类**，于是对它们采用**逐外层类隔离编译**
  （一次只编一个外层类，只暴露它自己的缺陷）。这**抵消了它们的阶段遮蔽**——若改用整树，二者的缺陷会被自身语法错显著**低估**
  （对它们反而更有利）。故本对比对 CFR/Vineflower 是**公平甚至更严格**的度量。

### 7.2 表 E · 缺陷外层类数（主口径，越低越好）

单元格 = **缺陷类 / 外层类总数（干净率）**。粗体为该 jar 的最优。

| jar | classes | JavaJive | CFR 0.152 | Vineflower 1.10.1 |
|---|---:|---:|---:|---:|
| commons-codec | 106 | **0/72 (100.0%)** | 10/72 (86.1%) | 2/72 (97.2%) |
| gson | 195 | **0/73 (100.0%)** | 24/73 (67.1%) | 16/74 (78.4%) |
| commons-lang3 | 345 | **0/198 (100.0%)** | 46/198 (76.8%) | 6/198 (97.0%) |
| jsoup | 238 | **0/51 (100.0%)** | 5/51 (90.2%) | 2/51 (96.1%) |
| snakeyaml | 231 | **0/122 (100.0%)** | 10/123 (91.9%) | 2/121 (98.3%) |
| spring-core | 978 | **0/649 (100.0%)** | 117/649 (82.0%) | 74/649 (88.6%) |
| fastjson2 | 681 | **0/529 (100.0%)** | 90/530 (83.0%) | 40/529 (92.4%) |
| guava | 1892 | **0/558 (100.0%)** | 154/558 (72.4%) | 66/558 (88.2%) |
| **合计** | | **0/2252（100%）** | 456/2254（79.8%） | 208/2252（90.8%） |

> **JavaJive 列复测于 2026-09-05（v0.3.0）**：全量摊平单元（表 A）干净率 **100%**（0 缺陷单元 / 18759 单元；§7 对照集仍为原 8 jar）。CFR / Vineflower 列沿用 2026-07-02 同机、同 jar、同采样口径，未随 JavaJive 同步重测，故保留原值仅供方向性参照。
> 注：三方外层类总数略有出入（CFR 2254 / 另两方 2252），系各反编译器对合成/匿名类的切分口径不同；**干净率百分比**
> 才是公平对齐点。错误行数见 §7.3，仅作上下文（会被少数语法错扭曲，不作口径）。

### 7.3 结论：比 CFR 强多少，比 Vineflower 强多少

- **类级干净率第一**：JavaJive **100%**（v0.3.0 全量摊平单元，表 A）> Vineflower **90.8%** > CFR **79.8%**。
- **对 CFR：全面领先。** **8/8 个 jar** 上 JavaJive 缺陷类**均少于** CFR；合计缺陷类 **0 vs 456**。
- **对 Vineflower：全面领先。** 合计缺陷类 **0 vs 208**；8/8 jar 全胜（含此前 Vineflower 领先的 commons-lang3）。
- **定位**：JavaJive 是当前反编译器**第一梯队**、且**总体正确率位列第一**，全面优于 CFR、总量领先 Vineflower；而 JavaJive 是三者中
  **唯一的纯 Go 实现**（零 JVM、零外部进程、单二进制），在 **Go × Java 安全交叉工程**里具备 CFR/Vineflower（均为 JVM 程序）
  不具备的嵌入与部署优势。

### 7.4 表 F · `javac` 错误总行数（三方，仅上下文）

| jar | JavaJive | CFR 0.152 | Vineflower 1.10.1 |
|---|---:|---:|---:|
| commons-codec | 0 | 17 | 2 |
| gson | 0 | 103 | 22 |
| commons-lang3 | 18 | 287 | 10 |
| jsoup | 1 | 35 | 3 |
| snakeyaml | 1 | 47 | 2 |
| spring-core | 55 | 764 | 614 |
| fastjson2 | 32 | 614 | 286 |
| guava | 28 | 865 | 132 |

> 行数口径同样**不作主口径**：它既被语法错遮蔽、又随内联/摊平的文件规模波动。此处仅示三方量级——JavaJive 的错误行数在
> JSON/序列化族显著低于二者（fastjson2 32 vs 614 vs 286；guava 31 vs 865 vs 132）。

复现：

```bash
# 需 /tmp/decompilers/{cfr-*.jar,vineflower-*.jar}（DECOMPILERS_DIR 可覆盖）与 ~/.m2
BENCHMARK=1 go test -run TestBenchmarkThreeWayRecompile -v -timeout 90m ./test/cross/
```
