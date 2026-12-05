package lower

import (
	"bytes"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	javaclassparser "github.com/yaklang/javajive/classparser"
	"github.com/yaklang/javajive/dex2jar/model"
)

func stageATestMethod(file *model.File, owner, name, result string, params []string, flags uint32, code *model.Code) model.EncodedMethod {
	proto := uint16(len(file.Protos))
	index := uint32(len(file.Methods))
	file.Protos = append(file.Protos, model.Proto{ReturnType: result, Parameters: params, ParameterTypes: make([]uint32, len(params))})
	id := model.MethodID{Class: owner, Name: name, ProtoIndex: proto}
	file.Methods = append(file.Methods, id)
	return model.EncodedMethod{MethodIndex: index, AccessFlags: flags, Method: id, Code: code}
}

func stageAVerifyJava(t *testing.T, classes map[string][]byte, source string) {
	t.Helper()
	if java, err := exec.LookPath("java"); err == nil {
		dir := t.TempDir()
		for name, raw := range classes {
			out := filepath.Join(dir, filepath.FromSlash(name+".class"))
			if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(out, raw, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		driver := filepath.Join(dir, "Driver.java")
		if err := os.WriteFile(driver, []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
		if output, err := exec.Command(java, "-Xverify:all", "-cp", dir, driver).CombinedOutput(); err != nil {
			t.Fatalf("java -Xverify:all: %v\n%s", err, output)
		}
	}
}

func TestBooleanAndByteArrayLowering(t *testing.T) {
	const owner = "Ldex/provenance/Arrays;"
	file := &model.File{Entry: "classes.dex"}
	class := &model.Class{Descriptor: owner, Superclass: "Ljava/lang/Object;", AccessFlags: dexPublic}
	add := func(name, result string, params []string, registers uint16, words ...uint16) {
		class.DirectMethods = append(class.DirectMethods, stageATestMethod(file, owner, name, result, params, dexPublic|dexStatic,
			&model.Code{RegistersSize: registers, InsSize: uint16(len(params)), Instructions: words}))
	}
	add("booleanErased", "Z", []string{"Ljava/lang/Object;"}, 3,
		0x1012, 0x0112, 0x004e, 0x0102, 0x0047, 0x0102, 0x000f)
	add("byteErased", "B", []string{"Ljava/lang/Object;"}, 3,
		0xf012, 0x0112, 0x004f, 0x0102, 0x0048, 0x0102, 0x000f)
	add("byteTyped", "B", []string{"[B"}, 3,
		0x0112, 0x0048, 0x0102, 0x000f)
	add("booleanNull", "Z", nil, 3,
		0x0212, 0x0112, 0x0047, 0x0102, 0x000f)
	add("booleanMerge", "Z", []string{"[Z", "[B", "Z"}, 6,
		0x0538, 4, 0x3007, 0x0228, 0x4007, // merge v3 ([Z) and v4 ([B) into v0
		0x0112, 0x1212, 0x024e, 0x0100, 0x0247, 0x0100, 0x020f)
	raw, err := Class(file, class)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := javaclassparser.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, cast string
		casts      int
		stores     bool
	}{
		{"booleanErased", "[Z", 2, true},
		{"byteErased", "[B", 2, true},
		{"byteTyped", "", 0, false},
		{"booleanNull", "[Z", 1, false},
		{"booleanMerge", "[Z", 2, true},
	} {
		code := findWave2MethodCode(t, raw, tc.name).Code
		if !bytes.Contains(code, []byte{0x33}) || bytes.Contains(code, []byte{0x54}) != tc.stores {
			t.Fatalf("%s: expected BALOAD and BASTORE=%v in %x", tc.name, tc.stores, code)
		}
		casts := 0
		for pos := 0; pos+2 < len(code); pos++ {
			if code[pos] != 0xc0 {
				continue
			}
			got := parsed.ConstantPoolManager.GetClassName(int(binary.BigEndian.Uint16(code[pos+1:])))
			if got != tc.cast || tc.cast == "" {
				t.Fatalf("%s: CHECKCAST %q, want %q", tc.name, got, tc.cast)
			}
			casts++
			pos += 2
		}
		if casts != tc.casts {
			t.Fatalf("%s: found %d CHECKCAST instructions, want %d", tc.name, casts, tc.casts)
		}
	}
	stageAVerifyJava(t, map[string][]byte{"dex/provenance/Arrays": raw}, `
import dex.provenance.Arrays;
class Driver {
    public static void main(String[] args) {
        boolean[] bools = new boolean[1];
        byte[] bytes = new byte[1];
        if (!Arrays.booleanErased(bools) || !bools[0]) throw new AssertionError();
        if (Arrays.byteErased(bytes) != -1 || Arrays.byteTyped(bytes) != -1) throw new AssertionError();
        if (!Arrays.booleanMerge(bools, bytes, true)) throw new AssertionError();
        try { Arrays.booleanMerge(bools, bytes, false); throw new AssertionError(); }
        catch (ClassCastException expected) {}
        try { Arrays.booleanNull(); throw new AssertionError(); }
        catch (NullPointerException expected) {}
    }
}`)
}

func TestStackMapCommonApplicationInterface(t *testing.T) {
	const root, shared, left, right = "Ldex/merge/Root;", "Ldex/merge/Shared;", "Ldex/merge/Left;", "Ldex/merge/Right;"
	const owner, object = "Ldex/merge/Merge;", "Ljava/lang/Object;"
	file := &model.File{Entry: "classes.dex"}
	run := stageATestMethod(file, shared, "run", "I", nil, dexPublic|dexAbstract, nil)
	marker := stageATestMethod(file, shared, "marker", "V", nil, dexPublic|dexStatic,
		&model.Code{Instructions: []uint16{0x000e}})
	hashCode := stageATestMethod(file, object, "hashCode", "I", nil, dexPublic, nil)
	choose := stageATestMethod(file, owner, "choose", "I", []string{left, right, "Z"}, dexPublic|dexStatic,
		&model.Code{RegistersSize: 4, InsSize: 3, OutsSize: 1, Instructions: []uint16{
			0x0071, uint16(marker.MethodIndex), 0, // static interface call selects Java 8 frames
			0x0338, 4, 0x1007, 0x0228, 0x2007,
			0x106e, uint16(hashCode.MethodIndex), 0, // Object.hashCode on the merged receiver
			0x1072, uint16(run.MethodIndex), 0, 0x000a, 0x000f,
		}})
	face := dexPublic | dexInterface | dexAbstract
	file.Classes = []model.Class{
		{Descriptor: root, Superclass: object, AccessFlags: face},
		{Descriptor: shared, Superclass: object, AccessFlags: face, Interfaces: []string{root},
			DirectMethods: []model.EncodedMethod{marker}, VirtualMethods: []model.EncodedMethod{run}},
		{Descriptor: left, Superclass: object, AccessFlags: face, Interfaces: []string{shared}},
		{Descriptor: right, Superclass: object, AccessFlags: face, Interfaces: []string{shared}},
		{Descriptor: owner, Superclass: object, AccessFlags: dexPublic, DirectMethods: []model.EncodedMethod{choose}},
	}
	index := classHierarchy(file)
	index["Ldex/merge/A;"] = &model.Class{Superclass: object, Interfaces: []string{shared}}
	index["Ldex/merge/B;"] = &model.Class{Superclass: object, Interfaces: []string{shared}}
	index["Ldex/merge/C;"] = &model.Class{Superclass: object, Interfaces: []string{shared, left, right}}
	index["Ldex/merge/D;"] = &model.Class{Superclass: object, Interfaces: []string{left, right}}
	index["Ldex/merge/E;"] = &model.Class{Superclass: "Ldex/merge/A;", Interfaces: []string{shared}}
	index["Ldex/merge/F;"] = &model.Class{Superclass: "Ldex/merge/A;", Interfaces: []string{shared}}
	l := &methodLowerer{hierarchy: index}
	if !l.isVerifySubtype("dex/merge/Left", "dex/merge/Shared") {
		t.Fatal("Left must be assignable to a Shared handler slot")
	}
	for _, pair := range []struct{ first, second, want string }{
		{"dex/merge/Left", "dex/merge/Right", "dex/merge/Shared"},
		{"dex/merge/A", "dex/merge/B", "dex/merge/Shared"},
		{"dex/merge/C", "dex/merge/D", "java/lang/Object"},
		{"dex/merge/E", "dex/merge/F", "dex/merge/A"},
		{"dex/merge/Left", "outside/Unknown", "java/lang/Object"},
		{"java/io/FileReader", "java/io/PipedReader", "java/io/Reader"},
		{"java/nio/channels/FileChannel", "java/nio/channels/SocketChannel", "java/nio/channels/spi/AbstractInterruptibleChannel"},
		{"java/net/SocketException", "java/net/ProtocolException", "java/io/IOException"},
		{"java/security/cert/CertificateExpiredException", "java/security/cert/CertificateParsingException", "java/security/cert/CertificateException"},
		{"javax/crypto/AEADBadTagException", "javax/crypto/BadPaddingException", "javax/crypto/BadPaddingException"},
		{"java/util/concurrent/ScheduledThreadPoolExecutor", "java/util/concurrent/ForkJoinPool", "java/util/concurrent/AbstractExecutorService"},
		{"java/util/zip/ZipInputStream", "java/util/zip/InflaterInputStream", "java/util/zip/InflaterInputStream"},
		{"java/lang/reflect/Method", "java/lang/reflect/Constructor", "java/lang/reflect/Executable"},
		{"java/text/DecimalFormat", "java/text/ChoiceFormat", "java/text/NumberFormat"},
		{"android/app/job/JobService", "android/app/IntentService", "android/app/Service"},
		{"android/database/MatrixCursor", "android/database/MergeCursor", "android/database/AbstractCursor"},
		{"android/graphics/drawable/NinePatchDrawable", "android/graphics/drawable/BitmapDrawable", "android/graphics/drawable/Drawable"},
		{"android/media/MediaRouter$RouteGroup", "android/media/MediaRouter$UserRouteInfo", "android/media/MediaRouter$RouteInfo"},
		{"android/preference/CheckBoxPreference", "android/preference/SwitchPreference", "android/preference/TwoStatePreference"},
		{"android/view/animation/AlphaAnimation", "android/view/animation/ScaleAnimation", "android/view/animation/Animation"},
		{"android/widget/SearchView", "android/widget/RadioGroup", "android/widget/LinearLayout"},
	} {
		if got := l.commonVerifyClass(pair.first, pair.second); got != pair.want {
			t.Errorf("LCA(%s, %s) = %s, want %s", pair.first, pair.second, got, pair.want)
		}
	}
	classes := make(map[string][]byte)
	for i := range file.Classes {
		c := &file.Classes[i]
		raw, err := Class(file, c)
		if err != nil {
			t.Fatal(err)
		}
		classes[c.Descriptor[1:len(c.Descriptor)-1]] = raw
	}
	raw := classes["dex/merge/Merge"]
	parsed, err := javaclassparser.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.MajorVersion != 52 {
		t.Fatalf("major version = %d, want 52", parsed.MajorVersion)
	}
	sharedInFrame := false
	for _, attribute := range findWave2MethodCode(t, raw, "choose").Attributes {
		if table, ok := attribute.(*javaclassparser.UnparsedAttribute); ok && table.Name == "StackMapTable" {
			for i, constant := range parsed.ConstantPool {
				if c, ok := constant.(*javaclassparser.ConstantClassInfo); ok &&
					parsed.ConstantPoolManager.GetUtf8(int(c.NameIndex)).Value == "dex/merge/Shared" {
					sharedInFrame = bytes.Contains(table.Info, []byte{7, byte((i + 1) >> 8), byte(i + 1)})
				}
			}
		}
	}
	if !sharedInFrame {
		t.Fatal("Shared verifier type missing from StackMapTable")
	}
	stageAVerifyJava(t, classes, `
import dex.merge.*;
class Driver {
    static class L implements Left { public int run() { return 1; } }
    static class R implements Right { public int run() { return 2; } }
    public static void main(String[] args) {
        if (Merge.choose(new L(), new R(), true) != 1) throw new AssertionError();
        if (Merge.choose(new L(), new R(), false) != 2) throw new AssertionError();
    }
}`)
}
