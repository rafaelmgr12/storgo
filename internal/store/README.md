# Local object store

`ObjectStore` stores immutable objects addressed by their SHA-256 content
digest. It is a local Go API; the existing P2P server does not use it yet.

```go
s := store.NewObjectStore("./data")
id, err := s.Put(strings.NewReader("hello"))
if err != nil {
    return err
}
r, err := s.Get(id)
if err != nil {
    return err
}
defer r.Close()
if _, err := io.Copy(os.Stdout, r); err != nil {
    return err
}
if err := s.Verify(id); err != nil {
    return err
}
```

`Put` and `Verify` stream data. `Get` does not verify content automatically;
call `Verify` when required. Use `errors.Is` to check `ErrInvalidObjectID`,
`ErrObjectNotFound`, and `ErrIntegrity`. A failed `Put` may already have
published the object if a later directory sync or temporary-file cleanup fails.

Publication uses hard links and syncs the object file and its directory
ancestors. It requires filesystem and operating system support for hard links
and directory sync; unsupported operations return an error. The CI exercises
Linux and macOS, not every filesystem or hardware configuration. Sync calls do
not guarantee survival under faulty hardware or filesystems. Abrupt termination
may leave temporary files. Call `Cleanup` only when no process is writing to
the same root; it must not run concurrently with `Put`.

Legacy key-addressed data is not migrated. Server integration needs an explicit
mapping of existing keys to content IDs and a migration and replication design.
