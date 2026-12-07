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
