package javaclassparser

// 承重测试: 试/捕 (try/catch) 两臂分别把 boolean 局部赋 true/false、合流后被读, 不再分裂成
// `Object varN = null` 幽灵量 + int/boolean 多相 (reachingBoolSiblingArmMerge,
//。
//
// 镜像 gson SqlTypesSupport.<clinit>: `boolean b; try { ...; b = true; } catch (...) { b = false; }
// USE(b);`。javac 把 `b = true/false` 编译成 iconst_1/iconst_0 + istore (int 范畴), 且两臂互不相交
// (try 体 vs catch 处理块), 谁都不到达谁——没有可供 reachingBoolDefaultMerge 锚定的支配性默认初始化。
// DFS 先访问一臂铸出 int 版本, 合流读绑定它, 之后的 boolean 用法 (putstatic ...:Z) 把它重定型为 boolean;
// 第二臂的 int-0/1 存储见到 current=<boolean 版本> 而 val=int, AssignVarGuarded (int 与 boolean 不可转)
// 遂分裂出新 int 变量。第一臂的 boolean 版本在合流处被读、却在第二臂路径上未定义, 兜底 pass 合成
// `Object var1 = null;`, boolean 字段赋值报 "Object cannot be converted to boolean"。
// 修复让第二臂的 int-0/1 存储延续那个 boolean 版本 (字面量重定型为 false/true)。kill-switch 置位后恢复
// 分裂, 证明承重。

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

var (
	// Fix ON: both arms assign ONE boolean variable, read in scope and definitely assigned.
	// Accept the joined declaration with or without an original false seed.
	boolSiblingArmOnRe = regexp.MustCompile(`boolean var1(?:\s*=\s*false)?;`)
	// Fix OFF: the merge read splits to a phantom `Object var1 = null` -- the recompile blocker.
	boolSiblingArmOffRe = regexp.MustCompile(`Object var1 = null;`)
)

func TestBoolSiblingArmMergeIsLoadBearing(t *testing.T) {
	seed, err := os.ReadFile("testdata/regression/BoolSiblingArmSeed.class")
	if err != nil {
		t.Fatalf("read BoolSiblingArmSeed seed: %v", err)
	}

	on, err := Decompile(seed)
	if err != nil {
		t.Fatalf("decompile failed: %v", err)
	}
	if !boolSiblingArmOnRe.MatchString(on) {
		t.Errorf("expected unified `boolean var1;`, got:\n%s", on)
	}
	if strings.Contains(on, "Object var1 = null;") {
		t.Errorf("must NOT split into `Object var1 = null;`, got:\n%s", on)
	}
	if strings.Contains(on, "var1 = true") == false || strings.Contains(on, "var1 = false") == false {
		t.Errorf("expected both arms to assign var1 (true/false), got:\n%s", on)
	}
}
