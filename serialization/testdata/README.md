# C3P0 serialization fixtures

These three small, unmodified `transform_{raw_cmd,dnslog,jndi}_C3P0.ser`
files are ysoserial-for-woodpecker generated templates shipped by yaklang.
Copied from:

`/home/rookie/code/yaklang-worktrees/fix-5639/common/yso/resources/static/gadgets/`

They are parser-only regression inputs; tests never deserialize them in a JVM
or execute their payloads. Keep template parameters intact.

The inline superclass `com.mchange.v2.c3p0.impl.PoolBackedDataSourceBase`
has flags `0x03` and eight declared fields, but its custom writeObject data
starts with `77 02 00 01`, not default field values. Previously those four
bytes became the `numHelperThreads` integer and parsing failed on `pcs` at
offset 1018 of the 1029-byte raw_cmd fixture. Its next superclass-data slot,
`AbstractPoolBackedDataSource` (also `0x03`), contains the final short block.
The leaf `PoolBackedDataSource` has flags `0x02` and no fields or annotations.

Tests now select `AnnotationOnly` explicitly for the known
`PoolBackedDataSourceBase` descriptor (class name, UID 1, and eight-field layout).
The generic parser does not guess this from the first byte. See
[`../README.md`](../README.md) for the options API and compatibility contract.

## Benign JVM boundary fixtures

`write_object/ReviewStreams.java` generates six small, non-payload streams and
reads each back with `ObjectInputStream` before saving it. The checked-in files
were generated with OpenJDK 8. They cover custom writeObject with default integer
fields starting with `77`, `78`, and `7a`, a fieldless superclass, top-level
primitive block data, and an object followed by null. They require no JVM during
Go tests.

To regenerate without leaving `.class` files in the repository:

```sh
build=$(mktemp -d)
javac -d "$build" serialization/testdata/write_object/ReviewStreams.java
java -cp "$build" ReviewStreams serialization/testdata/write_object
```

These fixtures are intentionally distinct from the parser-only C3P0 payload
fixtures above. Never pass the C3P0 templates to `ObjectInputStream`.
