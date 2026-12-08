# Java serialization parsing

Existing entry points (`ParseJavaSerialized`, `ParseJavaSerializedFromReader`,
`ParseSingleJavaSerializedFromReader`, and `ParseMultiJavaSerializedEx`) read
serializable class slots as descriptor fields followed by custom data when the
class flags advertise it. They do not infer annotations from trailing bytes.
Top-level block data remains top-level content.

## Classes that omit defaultWriteObject

Java's wire format does not identify whether a custom `writeObject` called
`defaultWriteObject`. For example, `77 02 00 01` can be either an integer field
value or a block-data element. Successful parsing or byte-identical roundtripping
cannot resolve that ambiguity.

Use an explicit class-specific layout for known implementations:

```go
options := yserx.ParseOptions{
    WriteObjectLayout: func(d *yserx.JavaClassDetails) yserx.WriteObjectLayout {
        if d.ClassName == "com.example.CustomOnly" &&
            bytes.Equal(d.SerialVersion, []byte{0, 0, 0, 0, 0, 0, 0, 1}) {
            // This known implementation does not call defaultWriteObject.
            return yserx.AnnotationOnly
        }
        return yserx.DefaultFieldsThenAnnotation
    },
}
objects, err := yserx.ParseJavaSerializedWithOptions(raw, options)
```

Here `yserx` is the package name of `github.com/yaklang/javajive/serialization`.
For version-sensitive implementations, also check the descriptor field layout.
Treat descriptors passed to the callback as read-only.

- Zero options preserve the default-fields-first behavior.
- The callback applies only to `SC_SERIALIZABLE | SC_WRITE_METHOD` slots,
  including superclass slots, nested objects, and referenced class descriptors.
- `AnnotationOnly` accepts any supported custom content, not just block-first
  data. Explicit end markers are retained.
- `SC_EXTERNALIZABLE | SC_BLOCKDATA` continues to read custom data directly;
  it does not invoke the callback.
- Invalid layout values return an error.
- Neither layout supports `defaultWriteObject` interleaved with custom data.
  Such implementations require additional class-specific parsing; the parser
  does not guess or silently fall back to a different layout.

For streaming input, optional debug output, callbacks, or a limited element count:

```go
objects, err := yserx.ParseMultiJavaSerializedWithOptions(
    reader, io.Discard, 1, options,
)
```

The reader must start at the serialization header. Use `n = -1` to read all
content. Limited parsing does not read ahead past the returned elements. This is
not a resumable decoder: calling it again expects another stream header, not a
continuation using the preceding stream's handle table.

For compatibility, an advertised annotation that reaches EOF before any content
tag still receives the historical omitted-empty end marker. EOF inside an
element, or after content without a terminator, is rejected.

## C3P0 fixtures and compatibility

The C3P0 fixtures under `testdata/` need `AnnotationOnly` for their known
`com.mchange.v2.c3p0.impl.PoolBackedDataSourceBase` implementation. The tests use
an explicit class-name, UID, and field-layout policy (`c3p0FixtureOptions` in
`object_annotation_test.go`). No gadget-specific class names or policies are
built into the parser. Callers parsing these templates must opt into the layout;
the original no-options APIs do not automatically detect it.

```sh
go test ./serialization
go test -race ./serialization
JAVAJIVE_GADGET_TESTDATA=/path/to/yaklang/common/yso/resources/static/gadgets \
    go test ./serialization -run TestShippedAnnotationTemplates -count=1
```

Tests assert field values, class-slot ownership, top-level boundaries, and reader
position in addition to byte-identical roundtrips. Benign JVM-generated fixtures
and their generator are in `testdata/write_object/`.
