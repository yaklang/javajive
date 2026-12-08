import java.io.*;
import java.nio.file.*;

public class ReviewStreams {
    static class Custom implements Serializable {
        private static final long serialVersionUID = 1L;
        int i;
        Custom(int i) { this.i = i; }
        private void writeObject(ObjectOutputStream out) throws IOException {
            out.defaultWriteObject();
        }
        private void readObject(ObjectInputStream in) throws IOException, ClassNotFoundException {
            in.defaultReadObject();
        }
    }
    static class Plain implements Serializable {
        private static final long serialVersionUID = 1L;
        int i = 1;
    }
    static class Base implements Serializable {
        private static final long serialVersionUID = 1L;
    }
    static class Child extends Base {
        private static final long serialVersionUID = 1L;
        int i = 0x77020001;
    }
    static void emit(String dir, String name, Object obj, int suffix) throws Exception {
        ByteArrayOutputStream bytes = new ByteArrayOutputStream();
        ObjectOutputStream out = new ObjectOutputStream(bytes);
        out.writeObject(obj);
        if (suffix == 1) out.writeInt(42);
        if (suffix == 2) out.writeObject(null);
        out.close();
        byte[] raw = bytes.toByteArray();
        ObjectInputStream in = new ObjectInputStream(new ByteArrayInputStream(raw));
        in.readObject();
        if (suffix == 1 && in.readInt() != 42) throw new AssertionError();
        if (suffix == 2 && in.readObject() != null) throw new AssertionError();
        Files.write(Paths.get(dir, name + ".ser"), raw);
        System.out.println(name + ": JVM read OK");
    }
    public static void main(String[] args) throws Exception {
        emit(args[0], "default77", new Custom(0x77020001), 0);
        emit(args[0], "default78", new Custom(0x78000001), 0);
        emit(args[0], "default7a", new Custom(0x7a000001), 0);
        emit(args[0], "topblock", new Plain(), 1);
        emit(args[0], "inheritance", new Child(), 0);
        emit(args[0], "single", new Plain(), 2);
    }
}
