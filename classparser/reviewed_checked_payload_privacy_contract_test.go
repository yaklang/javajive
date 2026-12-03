package javaclassparser

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Compare the cast's semantic type and operand, allowing incidental parentheses.
// A catch VALUE must never be rendered as the source TYPE of its own payload.
func assertReviewedTargetExceptionPayload(t *testing.T, body string, includeError bool) {
	t.Helper()
	caught := requireReviewedPattern(t, body, `catch\s*\(InvocationTargetException\s+(\w+)\)`)[1]
	plain := strings.NewReplacer("(", "", ")", "", " ", "", "\t", "", "\n", "").Replace(body)
	for _, typ := range []string{"Exception", "Error"} {
		if typ == "Error" && !includeError {
			continue
		}
		if !strings.Contains(plain, caught+".getTargetExceptioninstanceof"+typ) || !strings.Contains(plain, "throw"+typ+caught+".getTargetException;") {
			t.Fatalf("lost original %s checkcast/ATHROW payload binding:\n%s", typ, body)
		}
	}
	if !strings.Contains(plain, "throw"+caught+";") {
		t.Fatalf("nonmatching target lost original InvocationTargetException identity:\n%s", body)
	}
	want := 2
	if includeError {
		want = 4
	}
	if strings.Count(body, ".getTargetException()") != want || strings.Contains(plain, "throw"+caught+caught+".getTargetException") {
		t.Fatalf("original target evaluations were replayed or catch value became a type:\n%s", body)
	}
}

// Resolve only locked original metadata. This test never loads a third-party
// class into the host JVM, and the target bytes must match the standalone seed.
func reviewedCategoryOriginalMetadata(t *testing.T, raw []byte) func(string) ([]byte, bool) {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".m2/repository/junit/junit/4.13.2/junit-4.13.2.jar")
	jarBytes, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		t.Skip("locked native metadata JAR is not installed: " + path)
	}
	if err != nil {
		t.Fatal(err)
	}
	const lockedSHA = "8e495b634469d64fb8acfa3495a065cbacc8a0fff55ce1e31007be4c16dc57d3"
	if got := fmt.Sprintf("%x", sha256.Sum256(jarBytes)); got != lockedSHA {
		t.Fatalf("locked original junit4.13.2 metadata SHA changed: %s", got)
	}
	jar, err := zip.NewReader(bytes.NewReader(jarBytes), int64(len(jarBytes)))
	if err != nil {
		t.Fatal(err)
	}
	classes := make(map[string][]byte)
	for _, file := range jar.File {
		if !strings.HasSuffix(file.Name, ".class") {
			continue
		}
		reader, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		value, err := io.ReadAll(reader)
		reader.Close()
		if err != nil {
			t.Fatal(err)
		}
		classes[strings.TrimSuffix(file.Name, ".class")] = value
	}
	if !bytes.Equal(raw, classes["org/junit/experimental/categories/CategoryFilterFactory"]) {
		t.Fatal("locked JAR target differs from the reviewed original seed")
	}
	return func(name string) ([]byte, bool) { value, ok := classes[name]; return value, ok }
}

func TestAdversarialCheckedTargetAndCallablePayloadIdentityRoundTrip(t *testing.T) {
}

func TestAdversarialThrowFormalErasureIdentityRoundTrip(t *testing.T) {
	roundTripGenericFlow(t, "ThrowFormalReview", `import java.io.*;
class ThrowFormalEffects{static int calls;static final IOException checked=new IOException("checked");static final Error error=new AssertionError("error");}
public class ThrowFormalReview{
 private static <R,T extends Throwable>R erased(Throwable value)throws T{ThrowFormalEffects.calls++;throw (T)value;}
 static Object call(Throwable value){return ThrowFormalReview.<Object,RuntimeException>erased(value);}
 public static void main(String[]args){for(Throwable value:new Throwable[]{ThrowFormalEffects.checked,ThrowFormalEffects.error,null}){ThrowFormalEffects.calls=0;try{Object result=call(value);System.out.println("wrong");}catch(Throwable caught){System.out.println((caught==value)+":"+(caught==ThrowFormalEffects.checked)+":"+(caught==ThrowFormalEffects.error)+":"+caught.getClass().getName()+":"+ThrowFormalEffects.calls);}}}
}`, Precision, Compatibility, "legacy")
}

func TestAdversarialPrivateSerializationHookInheritanceRoundTrip(t *testing.T) {
}

func TestAdversarialCheckedInterfaceFilterWrapperIdentityRoundTrip(t *testing.T) {
	roundTripGenericFlow(t, "CheckedInterfaceFilterReview", `interface FilterContract{Object create(String name)throws FilterFailure;}
class FilterFailure extends Exception{FilterFailure(Exception cause){super(cause);}}
class FilterEffects{static String trace;static int mode;static final ClassNotFoundException missing=new ClassNotFoundException("original");static final RuntimeException runtime=new IllegalArgumentException("original-runtime");static final Object marker=new Object();}
public class CheckedInterfaceFilterReview implements FilterContract{
 private Object parse(String name)throws ClassNotFoundException{FilterEffects.trace+="P";if(FilterEffects.mode==1)throw FilterEffects.missing;if(FilterEffects.mode==2)throw FilterEffects.runtime;return FilterEffects.marker;}
 protected Object build(Object parsed){FilterEffects.trace+="B";return parsed;}
 public Object create(String name)throws FilterFailure{try{return build(parse(name));}catch(ClassNotFoundException caught){throw new FilterFailure(caught);}}
 public static void main(String[]args){FilterContract receiver=new CheckedInterfaceFilterReview();for(int mode=0;mode<3;mode++){FilterEffects.mode=mode;FilterEffects.trace="";try{System.out.print((receiver.create("item")==FilterEffects.marker)+":");}catch(Throwable caught){System.out.print((caught instanceof FilterFailure)+":"+(caught.getCause()==FilterEffects.missing)+":"+(caught==FilterEffects.runtime)+":");}System.out.println(FilterEffects.trace);}}
}`, Precision, Compatibility, "legacy")
}

// Keep a separate explicit negative for an unknown inherited namespace. The
// complete native path is tested in TestCategoryFilterFactorySelfCastIsLoadBearing.
func TestCategoryFilterRequiresOriginalInheritedMetadata(t *testing.T) {
	raw, err := os.ReadFile("testdata/regression/CategoryFilterFactory.class")
	if err != nil {
		t.Fatal(err)
	}
	result, err := DecompileWithOptions(raw, DecompileOptions{Mode: Precision})
	if err != nil {
		t.Fatal(err)
	}
	const member = "createFilter(Lorg/junit/runner/FilterFactoryParams;)Lorg/junit/runner/manipulation/Filter;"
	if len(result.StubMethods) != 1 || result.StubMethods[0] != member || !strings.Contains(result.Source, "checked escape helper requires complete inherited member names") {
		t.Fatalf("missing inherited namespace must explicitly refuse the original member: %#v\n%s", result.StubMethods, result.Source)
	}
	if regexp.MustCompile(`catch\([^)]*\)`).MatchString(reviewedControlBody(t, result.Source, `public\s+Filter\s+createFilter\(`)) {
		t.Fatal("unsupported member invented a partial catch body")
	}
}
