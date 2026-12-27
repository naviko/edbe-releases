# Backups and maintenance

**edbe 0.1.10 (Alpha)**

## Back up

| Method | While the application runs | How |
| --- | --- | --- |
| Compacted copy | yes | `edbe app.edbe --compact backup.edbe`, `compact(path)` in Python, Rust, C++ and Odin, `Compact(path)` in .NET and Go, `db_compact` in C |
| Snapshot copy | yes | `snapshot_copy(path)` in Python, `db_snapshot_copy` in C |
| File copy | no: close the database first | copy `app.edbe`; in `fast` mode also `app.edbe.wal` |

A compacted copy is a consistent copy of the database at one moment, written without unused
space. Writers keep working while it is made. The copy is a new file: a path that is there
already is refused, and a copy that fails leaves no file. It is the simplest online backup:

```sh
edbe app.edbe --compact backups/app-2026-11-05.edbe
```

```python
db.compact("backups/app-2026-11-05.edbe")      # None
```

A snapshot copy is an exact copy of the file at one moment, also taken while the database is
in use, and the starting point for a [replica](#change-capture-and-replication). It returns
the position (transaction id) it was taken at:

```python
db.snapshot_copy("backups/app.snapshot.edbe")  # 2
```

A backup is a normal database file: open it to restore or inspect it.

### Databases in `fast` mode

In `fast` mode the most recent commits live in `app.edbe.wal` until they are moved into the
main file. Compacted and snapshot copies include them. For a plain file copy, either call
`checkpoint()` first (or `edbe app.edbe --checkpoint`) and copy `app.edbe`, or copy both files
together.

```js
db.checkpoint();          // undefined; app.edbe now holds every commit
```

A read transaction still open elsewhere can hold commits back from a checkpoint until it ends.

## Check integrity

`check` verifies the whole database and reports problems. Run it after restoring a backup, on
a schedule, or in a health endpoint.

```sh
edbe app.edbe 'PUT users:1 {"name":"M00001"};' 'PUT users:2 {"name":"A02"};'
# {"id":"1"}
# {"id":"2"}
edbe app.edbe --check
# {"pages":1,"leaves":1,"entries":3,"depth":1,"overflow_values":0,"index_entries":0,"problems":[]}
```

```js
db.check().problems;      // []
```

An empty `problems` list means the database is sound; the other fields are sizes to quote in
a support request. The CLI exits with status 1 when problems are found; `db_check` in C
returns `DB_ERR_CORRUPT`.

`check` verifies the commit the database opened at. A newer commit whose header page does not
verify is one that did not finish, as after a crash in the middle of it, and the open goes
back to the commit before: the engine cannot tell that from a header page damaged later, so
such damage costs the last commit and `check` reports the file it opened as sound. SQLite
treats the end of its log the same way.

## Reclaim space

Deleting records frees space inside the file for new data, but the file does not shrink. To
shrink it, write a compacted copy and replace the original while the application is stopped:

```sh
edbe app.edbe --compact app.compact.edbe && mv app.compact.edbe app.edbe
```

A compacted copy is not in `fast` mode: it opens in the mode you ask for.

## Keep queries fast

Three things an operator does:

- **Refresh the statistics after large imports or deletions.** edbe chooses between the
  indexes of a collection from statistics about your data; `ANALYZE;` brings them up to date.
  It returns no rows.
- **Create the index a statement asks for.** A join on a field without an index works until
  the joined collection outgrows a quarter of `max_query_memory` (64 MB by default); the
  statement then fails with `DB_ERR_NO_INDEX` and names the field. `CREATE INDEX` on that
  field, or declaring it as a reference, lifts the bound
  ([relationships](relationships.md#joins-and-indexes)).
- **Check that a query takes the index you made for it.** `EXPLAIN SELECT ...` returns how a
  statement would be answered, one row per step, and the index it takes is named in `detail`;
  `ANALYZE SELECT ...` runs the statement and adds the rows and time of each step.

```sql
PUT users:1 {"name":"M00001","city":"M-001","age":31};      -- {"id":"1"}
PUT users:2 {"name":"A02","city":"T-001","age":27};         -- {"id":"2"}
CREATE INDEX users_city ON users(city);                     -- (no rows)
ANALYZE;                                                    -- (no rows)

EXPLAIN SELECT name FROM users WHERE city = 'M-001';
-- {"depth":0,"operator":"Project","detail":"name","est_rows":1}
-- {"depth":1,"operator":"IndexScan","detail":"users_city (city = 'M-001')","est_rows":1}
```

The [query language reference](query-language.md#diagnostics) describes the columns.

## Change capture and replication

Open a database with the `journal` option (and `exclusive`, which it requires) to record every
commit in `app.edbe.journal`. Your application can read the journal from any position and use
it to:

- keep read replicas on other machines up to date,
- stream continuous backups to object storage,
- feed change events into other systems.

A replica starts from a snapshot copy of the primary and then applies the journal entries
after the snapshot's position:

```python
primary = Database("app.edbe", journal=1, exclusive=1)
primary.put("users:1", {"name": "M00001"})        # None
txid = primary.snapshot_copy("replica.edbe")      # 1
primary.put("users:2", {"name": "A02"})           # None

tx = primary.begin("write")
tx.set_payload(b"users:3")                        # None: your own data, kept with the commit
tx.execute('PUT users:3 {"name":"C1"};')          # None
tx.commit()                                       # None

primary.journal_info()
# {'generation': '8d5ee21325eb4e549e23214d13bb2474', 'base_txid': 0, 'last_txid': 3,
#  'bytes': 21027, 'term': 0, 'entries': 3, 'page_size': 4096}

replica = Database("replica.edbe", replica=1)
page_size = primary.journal_info()["page_size"]
for entry in Database.split_journal(primary.journal_read(after_txid=txid)):
    txid = replica.journal_apply(entry)                # 2, then 3
    Database.journal_entry_payload(entry, page_size)   # b'', then b'users:3'
    Database.journal_entry_changes(entry, page_size)   # what the commit changed:
    # [{'kind': 'insert', 'collection': 'users', 'id': '2'}], then
    # [{'kind': 'insert', 'collection': 'users', 'id': '3'}]

list(replica.query("SELECT id, name FROM users ORDER BY id"))
# [{'id': '1', 'name': 'M00001'}, {'id': '2', 'name': 'A02'}, {'id': '3', 'name': 'C1'}]
replica.put("users:9", {})
# raises EdbeError: DB_ERR_READONLY: a replica is written only by applying its primary's journal
```

Continue reading from the last applied transaction ID until the read is empty.
Truncate with `journal_truncate(txid)` only after every consumer has applied entries
through that position. Start from a new snapshot if the journal generation changes or
a read returns `DB_ERR_NOT_FOUND` because that position has been truncated.

On replay, `DB_ERR_CONFLICT` can mean a duplicate, a missing entry, or a different
parent commit. If the sequence is correct and the histories diverged, take a new
snapshot from the current primary. Upgrade replicas first. Parent checks start
after the first journaled commit from the upgraded writer. Older entries lack
this check, so always reseed a former primary that accepted independent writes.

Retry `DB_ERR_BUSY` after the local reader releases its snapshot.
`DB_ERR_DENIED` indicates a stale term and `DB_ERR_CORRUPT` can indicate a bad checksum.

See the journal APIs for [C](c-api.md#commit-journal-and-replication),
[Go](sdk/go/api.md#journal-and-replicas), [C#](sdk/dotnet/api.md#statistics-and-replication),
[Node/Bun](sdk/node/api.md#statistics-compaction-and-replication),
[Python](sdk/python/api.md#replication) and [Elixir](sdk/elixir/api.md#commit-notifications-and-replication).

Each entry carries its commit's change set: the records inserted, updated and deleted, and
whether the schema, the grants or the edges changed ([change sets](c-api.md#change-sets)). A
consumer that only needs the events reads them there, with no pages to decode. Without a
journal, a commit hook delivers the same change set. Use `db_set_commit_hook` in C,
`set_commit_hook` in Python, Rust, Odin and C++, `setCommitHook` in Node.js and Bun,
or `SetCommitHook` in Go and .NET. In Elixir, `Edbe.set_commit_hook(db, self())`
sends the subscribing process an `{:edbe_commit, txid, changes}` message.

## Interrupt a long query

`interrupt()` stops the query running on a connection; it fails with `DB_ERR_INTERRUPTED`. In
Node and Python it also stops every async call the handle is running. One call alone is
stopped by its own handle: an `AbortSignal` passed to Node's `queryAsync`, the cancelled
task of Python's `aquery`, the token of .NET's `QueryAsync`. In Elixir, call
`Edbe.interrupt(db)` or `Edbe.interrupt(tx)` from another process.
