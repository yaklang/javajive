package javaclassparser_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	classparser "github.com/yaklang/javajive/classparser"
)

func TestGenericCursorThroughErasedLocal(t *testing.T) {
	const source = `
import java.util.Collections;
import java.util.Iterator;

public class GenericCursorRoundTrip<V> {
    final CursorOwner<V> owner;
    final Iterable<CursorCell<V>> sequence;
    GenericCursorRoundTrip(V value) {
        owner = new CursorOwner<V>(value);
        sequence = owner;
    }

    public <T extends CursorSink<? super V>> T feed(T sink) {
        Iterator<CursorCell<V>> cells = owner.iterator();
        while (cells.hasNext()) {
            sink.apply(cells.next().value);
        }
        return sink;
    }

    public <T extends CursorSink<? super V>> T feedSequence(T sink) {
        Iterator<CursorCell<V>> cells = sequence.iterator();
        while (cells.hasNext()) {
            sink.apply(cells.next().value);
        }
        return sink;
    }

    public static void main(String[] args) {
        GenericCursorRoundTrip<String> demo = new GenericCursorRoundTrip<String>("value");
        demo.feed(new PrintingCursorSink());
        demo.feedSequence(new PrintingCursorSink());
    }
}

interface CursorSink<V> { void apply(V value); }
class PrintingCursorSink implements CursorSink<Object> {
    public void apply(Object value) { System.out.println(value); }
}
class CursorCell<V> {
    final V value;
    CursorCell(V value) { this.value = value; }
}
class CursorOwner<V> implements Iterable<CursorCell<V>> {
    final V value;
    CursorOwner(V value) { this.value = value; }
    public Iterator<CursorCell<V>> iterator() {
        return Collections.singleton(new CursorCell<V>(value)).iterator();
    }
}`
	verifyGenericBoundary(t, "GenericCursorRoundTrip", source, func(t *testing.T, rendered string) {
		if strings.Count(rendered, "(CursorCell<V>)") < 2 {
			t.Fatalf("the original checkcasts lost the cursor's instantiated type:\n%s", rendered)
		}
	}, classparser.Precision, classparser.Compatibility, "legacy")
}

func TestFactoryReturnBridgeUsesInvariantInput(t *testing.T) {
	const source = `
import java.util.Comparator;

public class GenericReturnConflict<A> {
    final Comparator<A> order;
    GenericReturnConflict(Comparator<A> order) { this.order = order; }

    <S extends A> ReturnCell<S> make() {
        return (ReturnCell<S>) (ReturnCell) ReturnCell.make(order);
    }

    ReturnCell<CharSequence> infer(String value) {
        return ReturnCell.fromValue(value);
    }

    public static void main(String[] args) {
        GenericReturnConflict<String> demo = new GenericReturnConflict<String>(Comparator.naturalOrder());
        System.out.println(demo.make().order != null);
        System.out.println(demo.infer("value").order == null);
    }
}

class ReturnCell<S> {
    final Comparator<S> order;
    ReturnCell(Comparator<S> order) { this.order = order; }
    static <T> ReturnCell<T> make(Comparator<T> order) { return new ReturnCell<T>(order); }
    static <T> ReturnCell<T> fromValue(T value) { return new ReturnCell<T>(null); }
}`
	verifyGenericBoundary(t, "GenericReturnConflict", source, func(t *testing.T, rendered string) {
		if !strings.Contains(rendered, "(ReturnCell<S>) (ReturnCell)") {
			t.Fatalf("invariant argument lost its unchecked return conversion:\n%s", rendered)
		}
	}, classparser.Precision, classparser.Compatibility)
}

func verifyGenericBoundary(t *testing.T, main, source string, check func(*testing.T, string), modes ...classparser.DecompileMode) {
	t.Helper()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("javac is required")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("java is required")
	}
	writeSource := func(t *testing.T, dir, src string) string {
		t.Helper()
		path := filepath.Join(dir, main+".java")
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for _, debug := range []string{"-g", "-g:none"} {
		original := t.TempDir()
		runGenericJava(t, javac, "-proc:none", "--release", "8", debug, "-d", original, writeSource(t, original, source))
		want := runGenericJava(t, java, "-cp", original, main)
		resolve := func(name string) ([]byte, bool) {
			data, err := os.ReadFile(filepath.Join(original, filepath.FromSlash(name)+".class"))
			return data, err == nil
		}
		data, ok := resolve(main)
		if !ok {
			t.Fatal("missing original class")
		}
		for _, mode := range modes {
			t.Run(debug+"/"+string(mode), func(t *testing.T) {
				var rendered string
				var err error
				if mode == "legacy" {
					rendered, err = classparser.DecompileWithResolver(data, resolve)
				} else {
					result, decompileErr := classparser.DecompileWithOptions(data, classparser.DecompileOptions{
						Mode: mode, TargetSourceVersion: 8, Resolve: resolve,
					})
					rendered, err = result.Source, decompileErr
				}
				if err != nil {
					t.Fatal(err)
				}
				check(t, rendered)
				candidate := t.TempDir()
				path := writeSource(t, candidate, rendered)
				output, err := exec.Command(javac, "-proc:none", "--release", "8", "-cp", original, "-d", candidate, path).CombinedOutput()
				if err != nil {
					t.Fatalf("rendered source failed to compile: %v\n%s\n%s", err, output, rendered)
				}
				classpath := candidate + string(os.PathListSeparator) + original
				if got := runGenericJava(t, java, "-cp", classpath, main); got != want {
					t.Fatalf("output = %q, want %q", got, want)
				}
			})
		}
	}
}

func runGenericJava(t *testing.T, tool string, args ...string) string {
	t.Helper()
	output, err := exec.Command(tool, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", tool, err, output)
	}
	return string(output)
}
