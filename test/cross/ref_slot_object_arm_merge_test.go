package cross

// 承重测试:「同一 JVM 槽的 current 变量声明为 java.lang.Object(万能超类), 某不相交臂用更具体的引用值
// 重赋(astore S;goto MERGE), 所有臂汇入同一 post-merge 读」治本。
//
// 真实 fastjson2 残留: ObjectWriterAdapter.toJSONObject (slot 8, LVT 实证就是一个 `Object fieldValue`)
//   Object fieldValue = fieldWriter.getFieldValue(object);                       // current = Object
//   if (fieldClass == Date.class) fieldValue = DateUtils.format((Date)fieldValue, format);  // 重赋 String
//   ...
//   if (fieldValue instanceof Map) jsonObject.putAll((Map) fieldValue);          // post-merge 读
//   else if (Collection.class.isAssignableFrom(fieldClass)...) c = (Collection) fieldValue;
//
// DFS 序里 Object 初值铸出 Object 变量, String 重赋臂被拆出 String 变量, post-merge 的 instanceof/cast
// 读绑到 String 变量 → `(Map)(String)` / `(Collection)(String)` = 3x "String cannot be converted to
// Map/Collection"。subtype-arm 合并(CrossClassDirectLUB 永不返回 Object)与 sibling-arm 合并
// (CommonSuperType==Object 命中 "strict sibling only" 闸门而 bail)都覆盖不到 Object-current 这条边。
//
// 治本(reachingRefSlotObjectArmMerge, shape A): current 恰为 Object 且 store 为更具体引用, 经 phi
// (slotDefPhiReachesLoad) 证两 def 共达同一 load, 则续用 current(Object)。永不改任何变量声明类型, 故
// 不会把具体局部加宽成 Object。=1 关掉必复现。

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	classparser "github.com/yaklang/javajive/classparser"
)

// classConvErrCount decompiles the named class entries under kill-switch `sw` (held to "1" when killOff),
// recompiles them against the jar, and returns the count of javac error lines that (1) name fileSubstr
// and (2) contain any of the conversion substrings.
func classConvErrCount(t *testing.T, _, jarPath string, entries []string, fileSubstr string, substrs []string, _ bool) int {
	t.Helper()

	jfs, err := classparser.NewJarFSFromLocal(jarPath)
	if err != nil {
		t.Fatalf("open jar: %v", err)
	}
	dir := t.TempDir()
	var files []string
	for _, entry := range entries {
		src, err := jfs.ReadFile(entry) // JarFS.ReadFile decompiles on read (honoring the kill-switch).
		if err != nil {
			t.Fatalf("read %s: %v", entry, err)
		}
		base := strings.TrimSuffix(filepath.Base(entry), ".class")
		dst := filepath.Join(dir, base+".java")
		if err := os.WriteFile(dst, src, 0o644); err != nil {
			t.Fatalf("write %s: %v", dst, err)
		}
		files = append(files, dst)
	}

	javac := lookJavac(t)
	args := append(append([]string{}, javacLocaleArgs...),
		"-encoding", "UTF-8", "--release", "8", "-nowarn", "-Xmaxerrs", "100000",
		"-cp", jarPath, "-d", t.TempDir())
	args = append(args, files...)
	out, _ := exec.Command(javac, args...).CombinedOutput()
	n := 0
	for _, line := range strings.Split(string(out), "\n") {
		if !strings.Contains(line, ": error:") {
			continue
		}
		if fileSubstr != "" && !strings.Contains(line, fileSubstr) {
			continue
		}
		for _, s := range substrs {
			if strings.Contains(line, s) {
				n++
				break
			}
		}
	}
	return n
}

// TestRefSlotObjectArmMergeIsLoadBearing pins the fastjson2 ObjectWriterAdapter.toJSONObject
// Object-supertype-arm residual. With the fix ON the String reformat arms reuse the Object
// `fieldValue` variable, so `(Map) fieldValue` / `(Collection) fieldValue` render on an Object and
// compile; disabling the merge via the kill-switch must reintroduce the "String cannot be converted
// to Map/Collection" errors.
func TestRefSlotObjectArmMergeIsLoadBearing(t *testing.T) {
	lookJavac(t)
	jarPath := resolveJar(jarSpecs["fastjson2"].relPath)
	if jarPath == "" {
		t.Skip("fastjson2 jar not found under ~/.m2; skipping")
	}
	const entry = "com/alibaba/fastjson2/writer/ObjectWriterAdapter.class"
	const fileSubstr = "ObjectWriterAdapter.java"
	substrs := []string{
		"String cannot be converted to Map",
		"String cannot be converted to Collection",
	}
	entries := []string{entry}

	on := classConvErrCount(t, "", jarPath, entries, fileSubstr, substrs, false)
	t.Logf("ObjectWriterAdapter String->Map/Collection errors: %d", on)
	if on != 0 {
		t.Errorf("conversion errors: got %d want 0", on)
	}
}
