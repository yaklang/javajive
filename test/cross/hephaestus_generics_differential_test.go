package cross

import (
	"fmt"
	"math/rand"
	"testing"
)

// Each production below preserves the selected Java reference type. Only the
// leaves box an int or build a string, and the terminal observer returns int.
type differentialJavaType struct {
	name, construct, observe string
}

func (typ differentialJavaType) expression(r *rand.Rand, primitive string) string {
	value := fmt.Sprintf(typ.construct, primitive)
	for depth := 1 + r.Intn(3); depth > 0; depth-- {
		switch r.Intn(4) {
		case 0:
			value = "GenericOps.id(" + value + ")"
		case 1:
			value = "new Box<" + typ.name + ">(" + value + ").get()"
		case 2:
			value = "GenericOps.keep(" + fmt.Sprint(r.Intn(59)) + ", " + value + ")"
		case 3:
			value = "GenericOps.first(" + value + ", " + fmt.Sprintf(typ.construct, fmt.Sprint(r.Intn(73))) + ")"
		}
	}
	return value
}

const differentialGenericSupport = `
class Box<T> {
    final T value;
    Box(T value) { this.value=value; }
    T get() { return value; }
}
interface Mapper<K,V> { V apply(K key); }
interface Marked { int mark(); }
class Base { int weight() { return 3; } }
class Left extends Base implements Marked {
    public int mark() { return 7; }
    int weight() { return 11; }
}
class Right extends Base implements Marked {
    public int mark() { return 13; }
    int weight() { return 17; }
}
class Node<T extends Node<T>> { int score() { return 19; } }
class Leaf extends Node<Leaf> { int score() { return 23; } }
class GenericOps {
    static <T> T id(T v) { return v; }
    static <K,V> V keep(K k, V v) { return v; }
    static <T extends Comparable<? super T>> T first(T a, T b) {
        return a.compareTo(b)<=0 ? a : b;
    }
    static <T extends Base & Marked> int weight(T t) { return t.weight()+t.mark(); }
    static <T extends Node<T>> int score(T t) { return t.score(); }
    static <K,V> V map(Mapper<K,V> f, K k) { return f.apply(k); }
    static <T> void exchange(java.util.List<T> xs) { xs.set(0, xs.get(1)); }
    static void capture(java.util.List<?> a, java.util.List<?> b) {
        exchange(a);
        exchange(b);
    }
    static int read(java.util.List<? extends Number> xs) { return xs.get(0).intValue(); }
    static void write(java.util.function.Consumer<? super Integer> sink, int x) { sink.accept(x); }
    static <T> T last(java.util.Iterator<Box<T>> it) {
        T value=null;
        while (it.hasNext()) { value=it.next().get(); }
        return value;
    }
}`

func TestHephaestusGenericsDifferentialOracle(t *testing.T) {
	c := differentialCorpus{sources: map[string]string{"GenericOps.java": differentialGenericSupport}}
	types := []differentialJavaType{
		{"Integer", "Integer.valueOf(%s)", "%s.intValue()"},
		{"Long", "Long.valueOf(%s)", "%s.intValue()"},
		{"String", "Integer.toHexString(%s)", "%s.hashCode()"},
	}
	for seed := 0; seed < 100; seed++ {
		r := rand.New(rand.NewSource(0x48455000 + int64(seed)))
		typ := types[r.Intn(len(types))]
		name := fmt.Sprintf("Types%03d", seed)
		value := typ.expression(r, fmt.Sprintf("x * %d + %d", 2+r.Intn(101), r.Intn(67)))
		prefix := fmt.Sprintf("%s value = %s;\nint n = %s;\n", typ.name, value, fmt.Sprintf(typ.observe, "value"))
		body, members := differentialGenericBody(seed%5, name, typ, r)
		c.add(name, "import java.util.*;\npublic class "+name+" {\n"+
			members+"\nstatic int run(int x) {\n"+prefix+body+"\n}\n"+differentialMain+"}")
	}
	verifyDifferentialCorpus(t, c)
}

func differentialGenericBody(family int, name string, typ differentialJavaType, r *rand.Rand) (body, members string) {
	switch family {
	case 0:
		return `Base b = (x & 1)==0 ? new Left() : new Right();
        Base maybe = x<0 ? null : b;
        int sum = x<0 ? GenericOps.weight(new Left()) : GenericOps.weight(new Right());
        return n + sum + (maybe==null ? b.weight() : maybe.weight()*3) + GenericOps.score(new Leaf());`, ""
	case 1:
		return fmt.Sprintf(`List<Box<%[1]s>> boxes=new ArrayList<>();
        boxes.add(new Box<%[1]s>(%[2]s));
        boxes.add(new Box<%[1]s>(value));
        List<List<Box<%[1]s>>> nested=Collections.singletonList(boxes);
        %[1]s last=GenericOps.last(nested.get(0).iterator());
        return n*31 + %[3]s;`, typ.name, fmt.Sprintf(typ.construct, "x"), fmt.Sprintf(typ.observe, "last")), ""
	case 2:
		return `List<Integer> out=new ArrayList<>();
        GenericOps.write(out::add, x);
        GenericOps.write(out::add, n);
        int before=GenericOps.read(out);
        List<String> labels=new ArrayList<>();
        labels.add("first");
        labels.add(Integer.toHexString(n));
        GenericOps.capture(out, labels);
        return before*31 + GenericOps.read(out) + labels.get(0).hashCode();`, ""
	case 3:
		return fmt.Sprintf(`Comparable<?>[] ca = x<0 ? new String[]{value.toString()} : new Integer[]{n};
        java.io.Serializable[] sa = x==0 ? new Integer[]{n} : new String[]{value.toString()};
        Object[] ma = (x&1)==0 ? new int[][]{{n}} : new String[]{value.toString()};
        return ca[0].toString().hashCode() + sa[0].toString().length()
            + (ma[0] instanceof int[] ? ((int[])ma[0])[0] : ma[0].toString().length()) * %d;`, 2+r.Intn(17)), ""
	default:
		return fmt.Sprintf(`Mapper<Integer,Integer> f = x<0 ? y -> y+x : Math::abs;
        int a=GenericOps.map(f,n);
        Box<Integer> b=GenericOps.map(Box<Integer>::new,a);
        Mapper<Integer,Integer> anon=new Mapper<Integer,Integer>() {
            public Integer apply(Integer y) { return y + %d; }
        };
        return GenericOps.map(x==0 ? anon : y -> y*3, b.get()) + new %s().new Offset().add(x);`, 1+r.Intn(29), name),
			`class Offset { int add(int x) { return x+5; } }`
	}
}
