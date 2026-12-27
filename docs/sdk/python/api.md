# API reference

**edbe 0.1.10 (Alpha)**

```python
from edbe import Database, Transaction, Statement, Result, EdbeError, File, FormatError
```

Everything is in one module. Rows are plain dicts, documents are dicts (or lists). A record
is addressed by a string of the form `collection:id` (`get`, `put`, `delete`, `set_principal`
take one); its id on its own (`"m00001"`, `100`) is what the `id` column carries, what `insert`
returns, and what `WHERE id = ?` compares against.

## File

Use [`File.create` and `File.open`](../../files.md) for a document or game save
that one program opens at a time. The file guide covers records, streams,
versions and `FormatError`. Pass the collection and id separately to
`file.records.get("users", "team8x")`. The database API below takes a single
address in `db.get("users:team8x")`.

## Database

### Database(path=":memory:", **options)

Opens or creates the database file. `":memory:"` is process-local and discarded on close.
Options are the fields of the C `DB_Options` struct, by name:

| Option | Default | Meaning |
| --- | --- | --- |
| `page_size` | 4096 | page size for a new file: a power of two from 512 to 32768 (anything else raises `DB_ERR_INVALID_ARG`); an existing file keeps its own |
| `mode` | `"default"` | what a commit promises. `"default"`: survives a crash of your process or of the OS, and on Linux also a power loss. `"durable"`: also survives a power loss on macOS. `"fast"`: survives a crash of your process and is much faster for many small commits; a crash of the OS or a power loss may drop the most recent commits, never the file. See [storage and durability](../../storage.md#durability-modes) |
| `durability`, `wal` | unset | low-level settings for testing; use `mode` instead |
| `wal_checkpoint_bytes` | 16 MB | `"fast"`: how much recent work `<path>.wal` holds before it is moved into the main file |
| `encryption_key` | none | `bytes` or `str`: the key `encrypt()`, `decrypt()` and `ENCRYPTED` fields use ([encryption](../../encryption.md)) |
| `read_only` | 0 | refuse writes with `DB_ERR_READONLY` |
| `create_if_missing` | 1 | create the file when it does not exist |
| `exclusive` | 0 | refuse other handles and processes (`DB_ERR_BUSY` at their open); required for `journal` |
| `busy_timeout_ms` | 5000 | how long a write waits for another writer before `DB_ERR_BUSY` |
| `max_document_bytes`, `max_query_memory`, `max_tx_memory` | 16 MB, 256 MB, 512 MB | the largest document, the memory one query may use and the memory one write transaction may use (on a file a transaction writes its pages past an eighth of it to disk instead); past one a call raises `DB_ERR_LIMIT` ([limits](../../storage.md#limits)) |
| `max_traversal_depth`, `max_snapshots` | 16, 1024 | the deepest traversal and the most snapshots open at once |
| `journal` | 0 | record every commit in `<path>.journal` (replication, backup tailing); needs `exclusive=1` |
| `replica` | 0 | the file changes only through `journal_apply`; writes fail with `DB_ERR_READONLY` |

```python
db = Database("app.edbe", mode="fast", busy_timeout_ms=10000)
```

An open that fails raises `EdbeError` with the reason:

```python
Database("/data/none/app.edbe")
# raises EdbeError: DB_ERR_IO: cannot create /data/none/app.edbe: No such file or directory
Database(":memory:", page_size=1000)
# raises EdbeError: DB_ERR_INVALID_ARG: page_size must be a power of two from 512 to 32768
```

### execute(sql, *args)

Runs one or more statements and discards any rows. Returns `None`. Extra arguments bind to the
placeholders ([parameters](#parameters)).

```python
db.execute("CREATE COLLECTION invoices ID INTEGER;")                   # None
db.execute('PUT users:m00001 {"name":"M00001"};')                      # None (the {"id"} row is discarded)
db.execute("UPDATE users SET age = ? WHERE id = ?", 32, "m00001")      # None; id binds the bare id
db.execute("BEGIN; DELETE users:old; DELETE users:older; COMMIT;")     # None; a script
```

### query(sql, *args)

Runs the statements and returns an iterator over the rows of the last one, each a dict.
Statements without rows (DDL, `DELETE` by key, `LINK`) give an empty iterator; `PUT` and
`INSERT` give one row holding the record's id; `UPDATE` and `DELETE FROM` give one row,
`{"affected": n}`: the number of records they changed. Without arguments the iterator is a
[Result](#result) streaming from the engine; with arguments the rows are collected first.

```python
list(db.query("SELECT name, age FROM users WHERE city = ? ORDER BY age DESC", "M-001"))
# [{"name": "M00001", "age": 31}, {"name": "A02", "age": 27}]

list(db.query('PUT projects {"name":"Docs"};'))
# [{"id": "01a1cbc4-0e4c-7000-bcbf-74faf1d84232"}]

list(db.query("UPDATE users SET age = 32 WHERE id = 'm00001'"))
# [{"affected": 1}]

list(db.query("UPDATE users SET age = 32 WHERE id = 'nobody'"))
# [{"affected": 0}]

list(db.query("GET users:m00001;"))
# [{"id": "m00001", "age": 32, "name": "M00001"}]

list(db.query("GET users:nobody;"))
# []

list(db.query("SELECT id, collection, name FROM users WHERE id = ?", "m00001"))
# [{"id": "m00001", "collection": "users", "name": "M00001"}]

list(db.query("SELECT COUNT(*) AS n FROM users"))
# [{"n": 2}]

list(db.query("SELECT COUNT(*) FROM users"))
# [{"COUNT(*)": 2}]

list(db.query("EXPLAIN SELECT name FROM users WHERE city = 'T-001';"))
# [{"depth": 0, "operator": "Project", "detail": "name", "est_rows": 1},
#  {"depth": 1, "operator": "Filter", "detail": "city = 'T-001'", "est_rows": 1},
#  {"depth": 2, "operator": "CollectionScan", "detail": "users", "est_rows": 2}]
```

Any statement of the [query language](../../query-language.md) goes through `query`: joins,
subqueries, queries in `FROM` and `WITH`; [example 7](examples.md#7-references-subqueries-and-queries-as-sources)
runs them. Column names are the expression text unless aliased: `SELECT p.name FROM projects p ...`
yields `{"p.name": ...}`. `SELECT *` over one source keeps the bare field names; over a join
it names each column `alias.field` (with the data of example 7):

```python
list(db.query("SELECT * FROM posts p JOIN authors a ON a.id = p.author WHERE p.id = 3"))
# [{"p.id": 3, "p.author": 1, "p.title": "Trees", "p.words": 1500, "a.id": 1, "a.name": "A01", "a.team": "core"}]
```

The `id` column is the record's own id, typed by the collection: a `str` for UUID and
`ID STRING` collections, an `int` for `ID INTEGER` ones. `collection` is a pseudo-column
with the collection name; it is not part of `*`. A document field called `id` is shadowed by
the record id in results and is reachable as `doc.id`:

```python
db.put("users:dup", {"id": "inner", "name": "Dup"})
list(db.query("SELECT id, doc.id, name FROM users WHERE name = 'Dup'"))
# [{"id": "dup", "doc.id": "inner", "name": "Dup"}]
```

### get(address)

The stored document at the address `collection:id`, or `None` when the record does not exist
or a policy hides it. Unlike a `GET` statement, the dict has no `id` field: it is the document
as stored. A malformed address raises `DB_ERR_INVALID_ARG`.

```python
db.get("users:m00001")    # {"age": 32, "name": "M00001"}
db.get("users:nobody")    # None
db.get("invoices:100")    # {"total": 10}
```

### put(address, doc)

Stores `doc` (a dict or list, or JSON text) at the address `collection:id`, creating or
replacing the record. Returns `None`. `query('PUT collection:id {...}')` returns
`[{"id": id}]` for the same write.

```python
db.put("users:m00001", {"name": "M00001", "age": 31})     # None
db.put("users:m00001", '{"name":"M00001","age":32}')      # None  (replaced)
list(db.query('PUT users:a02 {"name":"A02"};'))           # [{"id": "a02"}]
```

Text that is not JSON, and `bytes`, are stored as a bytes value, which reads back as
hexadecimal text:

```python
db.put("blobs:1", b"\x00\x01")    # None
db.get("blobs:1")                 # "0001"
```

JSON has no NaN and no infinity: such a number in a document is stored as `null`, and a
parameter bound to one is `NULL`.

```python
db.put("readings:1", {"values": [1, float("nan")], "peak": float("inf")})    # None
db.get("readings:1")                                                         # {"peak": None, "values": [1, None]}
list(db.query("SELECT ? AS a, ? AS b FROM readings", float("nan"), 1.5))     # [{"a": None, "b": 1.5}]
```

### insert(collection, doc)

Inserts `doc` with a generated id in the collection's declared kind: a UUIDv7 unless the
collection was created `ID INTEGER`; `ID STRING` raises `DB_ERR_INVALID_ARG`. Returns the
new record's id: a `str` for UUID collections, an `int` for `ID INTEGER` ones (the same value
the `id` column carries). Build the address with an f-string to read it back.

```python
pid = db.insert("projects", {"name": "Docs"})    # "01a1cbc4-0e4d-7000-b167-44ba45e115f5"
db.get(f"projects:{pid}")                        # {"name": "Docs"}
db.execute("CREATE COLLECTION invoices ID INTEGER START 100;")
db.insert("invoices", {"total": 10})             # 100
db.insert("invoices", {"total": 20})             # 101
```

INTEGER ids are capped at 2^53 - 1 (9007199254740991); generating the next id past the cap
raises `DB_ERR_LIMIT`. A refused insert uses up no id.

### delete(address)

Removes the record at `collection:id` and its edges in both directions, and applies the
`ON DELETE` rule of every reference that names it. Returns `None`; raises `DB_ERR_NOT_FOUND`
when the record does not exist and `DB_ERR_CONSTRAINT` when a reference holds it back
([references](../../schemas.md#on-delete)).

```python
db.delete("users:old")        # None
db.delete("users:old")        # raises EdbeError: DB_ERR_NOT_FOUND: no record users:old
```

### prepare(sql)

Returns a reusable [Statement](#statement): the text is parsed once, and each run takes new
parameter values. `db.close()` and leaving a `with Database(...)` block finalize the
statement automatically. Call `finalize()` to release it sooner.

```python
by_city = db.prepare("SELECT name FROM users WHERE city = ? ORDER BY name")
by_city.execute("M-001")      # [{"name": "A02"}, {"name": "M00001"}]
by_city.execute("Nowhere")    # []
by_city.finalize()            # None
```

`execute` and `query` with arguments keep the statements they prepare (up to 64 per handle,
by text), so a loop over the same text is parsed once without a `Statement`.

### begin(mode="write")

Starts a transaction and returns a [Transaction](#transaction); `"read"` pins a snapshot
and refuses writes. Use it as a context manager: the block commits on success and rolls back
when an exception leaves it.

### Labels and principals

| Method | Returns | Meaning |
| --- | --- | --- |
| `set_label(label)` | `None` | restrict this handle to what `GRANT` gave the label; `None` removes the label (full access) |
| `get_label()` | `str` or `None` | the current label |
| `set_principal(address)` | `None` | address (`"users:m00001"`) of the acting end user, visible to row-level policies as `@principal`; `@principal.id` is its bare id (`"m00001"`), `@principal.collection` its collection (`"users"`), and `@principal.field` reads the principal's document |
| `get_principal()` | `str` or `None` | the current principal |

Under a label, `get` returns `None` for a record a policy hides, and raises `DB_ERR_DENIED`
when the label has no `SELECT` on the collection.

### interrupt()

Cancels the statement running on this handle from another thread; it raises
`DB_ERR_INTERRUPTED` and an interrupted write rolls back.

### Maintenance

| Method | Returns | Meaning |
| --- | --- | --- |
| `stats_reset()` | `None` | reset database counters |
| `stats()` | dict | usage counters: `page_reads`, `page_writes`, `collection_scans`, `index_seeks`, `queries`, `query_ns_total`, `tx_commits`, `tx_rollbacks`, `tx_ns_total`, `pages_reclaimed`, `pages_free`, `file_bytes`, `active_readers`, `oldest_snapshot_tx` |
| `index_seeks(name)` | int | how often one index was used since open or `stats_reset()` |
| `analyze()` | `None` | refresh the statistics the choice between indexes relies on (`ANALYZE;`) |
| `check()` | dict | the structural report (`{"pages": 1, "leaves": 1, "entries": 23, "depth": 1, "overflow_values": 0, "index_entries": 0, "problems": []}`); problems found are listed, not raised |
| `compact(dest_path)` | `None` | write a compacted copy |
| `checkpoint()` | `None` | `"fast"`: move recent commits into the main file, so it can be copied on its own |
| `Database.abi_version()` | `(major, minor)` | static; `(1, 13)` |
| `Database.version()` | `str` | static; the engine's version string, `"0.1.10"` |
| `close()` | `None` | finalizes statements created by `db.prepare()`, then closes the database. The context manager does the same on exit |

Finish running calls, close results and end transactions before closing the database.
If `close()` raises `DB_ERR_BUSY`, the database stays usable. Statements already finalized
by the attempt stay finalized. Finish the remaining work and retry `close()`.

### Replication

For a database opened with `journal=1, exclusive=1` (primary) or `replica=1` (replica):

| Method | Returns | Meaning |
| --- | --- | --- |
| `journal_info()` | dict | `generation`, `base_txid`, `last_txid`, `bytes`, `term`, `entries`, `page_size` |
| `journal_read(after_txid, max_bytes=8 MiB)` | `bytes` | raw entries after a position; `b""` when up to date; `DB_ERR_NOT_FOUND` when the position predates the journal |
| `Database.split_journal(buf)` | list of `bytes` | one entry each |
| `journal_apply(entry)` | int | replica: apply one entry, returning its txid (`DB_ERR_CONFLICT` out of order, `DB_ERR_BUSY` retry, `DB_ERR_DENIED` stale term) |
| `journal_truncate(keep_after_txid)` | `None` | drop older entries |
| `journal_set_term(term)` | `None` | promotion fencing |
| `Database.journal_entry_payload(entry, page_size)` | `bytes` | the payload `Transaction.set_payload` stored with one entry |
| `Database.journal_entry_changes(entry, page_size)` | list of dicts | what the commit changed (below); `None` when the entry carries none |
| `snapshot_copy(dest_path)` | int | a physical copy at a consistent snapshot, returning its txid |

### Change sets

`set_commit_hook(fn, deleted_docs=False)` calls `fn(txid, changes)` once each commit is
durable, on the committing thread, journal or not; `None` removes it. `changes` lists each
record the commit inserted, updated or deleted, once, as the net difference
(`{"kind": "insert" | "update" | "delete", "collection", "id"}`, the id an `int` in an
`ID INTEGER` collection, plus `"doc"`, the removed document, on a delete with `deleted_docs`),
then `{"kind": "schema" | "grants" | "edges"}` when those changed. Past 10,000 records a
transaction lists `{"kind": "collection", "collection"}` once per collection instead. `fn`
must not start a transaction on the handle.

```python
db = Database()
db.set_commit_hook(lambda txid, changes: print(txid, changes), deleted_docs=True)   # None
db.execute('CREATE COLLECTION items ID INTEGER;')
# 1 [{'kind': 'schema'}]
db.execute('BEGIN; INSERT INTO items (doc) VALUES ({"n":1}); UPDATE items SET n = 5; COMMIT;')
# 2 [{'kind': 'insert', 'collection': 'items', 'id': 1}]
db.execute('DELETE items:1')
# 3 [{'kind': 'delete', 'collection': 'items', 'id': 1, 'doc': {'n': 5}}]
db.set_commit_hook(None)                                                             # None
```

### Async

| Method | Runs on | Meaning |
| --- | --- | --- |
| `submit(sql, callback, *args)` | the engine's worker pool | queues the script; `callback(rows_or_None, error_or_None)` runs on a worker thread (rows `None` for a statement without a result, such as DDL); returns the job id |
| `cancel(job_id)` | | interrupts a queued or running job; `True` when the job was found |
| `await asubmit(sql, *args)` | the engine's worker pool | the rows (or `None`); cancelling the awaiting task cancels the job |
| `await aquery(sql, *args)` / `await aexecute(sql, *args)` | a worker thread of the handle | the rows as a list / `None`; one transaction of its own; the event loop keeps running while the statement does; cancelling the task interrupts that statement (no other) and raises `CancelledError` |
| `await aexecute_many(sql, rows)` / `await aexecutemany(sql, rows)` | a worker thread of the handle | the statement once for each of `rows` in one transaction: the count of records written / the rows of every run. A run that fails raises its error and nothing of the batch is kept |
| `await ainsert(collection, doc)` | a worker thread of the handle | the new record's id |
| `await abegin(mode="write")` / `async with atransaction(mode="write") as tx` | an executor thread per step | an [`AsyncTransaction`](#asynctransaction); the block form commits when it ends and rolls back when it raises |
| `async for row in aiterate(sql, *args, batch_size=1000)` | an executor thread per batch | the rows of a query, a batch in memory at a time, on one snapshot; leaving the loop early ends it |
| `await acheck()` / `acheckpoint()` / `acompact(path)` / `asnapshot_copy(path)` | an executor thread | what `check`, `checkpoint`, `compact` and `snapshot_copy` return |
| `await aclose()` | an executor thread | `close()` once this event loop's async calls under way have ended |
| `pool_start(threads=0)` / `pool_stop()` / `pool_stats()` | | the pool is started by the first `submit` (`threads=0`: the engine's default, 4); `pool_stats()` is `{"workers", "queued", "running", "submitted", "completed", "cancelled"}` |

The `a...` calls each run in a transaction of their own, so a failure carries that call's own
message whatever else the handle is running, under the label and principal the handle had
when the call was made. Calls made at the same moment share one worker thread, which runs
them one after another, oldest first (a thread for each is slower in Python: they take turns
at the interpreter lock); once a call has run for a millisecond the calls behind it get
another thread, so a long query holds up no short one. The worker threads are the handle's
own, started by its first async call: they wait between calls, end after a minute without
one and when the handle is closed (waking one of them and answering the event loop directly
costs less than a job of the loop's executor, which the steps of an `AsyncTransaction`, the
batches of `aiterate` and the maintenance calls still are). The writes of one
handle run one at a time in the order they were made: one that waits its turn (for another
async write, an `AsyncTransaction`, or a `begin()` transaction of the handle) holds no
thread, and raises `DB_ERR_BUSY` after `busy_timeout_ms`. `interrupt()` cancels
every async call the handle is running. A script that opens its own transaction
(`BEGIN; ...; COMMIT;`) runs as it stands, on the handle.

While a thread holds a write transaction of a handle (from `begin()`, or an
`AsyncTransaction` of that thread's event loop), a write on the handle itself from that
thread (`db.execute`, `db.put`, `db.insert`, `db.delete`, a second `db.begin()`) raises
`DB_ERR_BUSY` at once: it could only wait for the transaction it is called beside. Write
through the transaction. Other threads wait their turn as before.

## AsyncTransaction

Returned by `await db.abegin()` and by `async with db.atransaction() as tx`. Every method is
awaited; steps run one after another, each on an executor thread.

| Method | Returns | Notes |
| --- | --- | --- |
| `await execute(sql, *args)` | `None` | |
| `await query(sql, *args)` | list of row dicts | sees the transaction's own writes |
| `await executemany(sql, rows)` / `await execute_many(sql, rows)` | the rows of every run / the count of records written | |
| `await get(key)` / `put(key, doc)` / `insert(collection, doc)` / `delete(key)` | as on `Transaction` | |
| `await set_label(label)` / `set_principal(address)` / `set_payload(data)` | `None` | as on `Transaction` |
| `await commit()` / `await rollback()` | `None` | a second one does nothing |
| `interrupt()` | `None` (not awaited) | cancels the running step, which raises `DB_ERR_INTERRUPTED`; the transaction stays open |

A step that fails leaves the transaction open. A write transaction holds the handle's writer
until it ends. `close()` raises `DB_ERR_BUSY` while one is open.

```python
async with db.atransaction() as tx:
    await tx.execute("PUT accounts:a ?", {"balance": 50})        # None
    await tx.query("SELECT COUNT(*) AS n FROM accounts")          # [{"n": 1}]
# committed here; had the block raised, nothing would be written
```

## Transaction

Returned by `begin()`. See [transactions](transactions.md) for the model.

| Method | Returns | Notes |
| --- | --- | --- |
| `execute(sql, *args)` | `None` | statements inside the transaction; rows discarded |
| `query(sql, *args)` | iterator of dicts | same shapes as `Database.query`; a `PUT` or `INSERT` yields `[{"id": ...}]`, an `UPDATE` or `DELETE FROM` `[{"affected": n}]` |
| `executemany(sql, rows)` | list of dicts | the statement run once for each sequence of arguments in `rows`, in one call; the rows of every run |
| `prepare(sql)` | [Statement](#statement) | runs inside this transaction and sees its writes. Commit and rollback finalize it automatically |
| `get(address)` / `put(address, doc)` / `insert(collection, doc)` / `delete(address)` | as on `Database` | inside the transaction; `insert` returns the bare id (`str`, or `int` for `ID INTEGER`) |
| `set_label(label)` / `set_principal(address)` | `None` | override the handle's label or principal for this transaction |
| `set_payload(data)` | `None` | opaque bytes stored with the commit's journal entry |
| `commit()` | `None` | makes the writes visible, and durable per `mode` |
| `rollback()` | `None` | discards every write and any INTEGER ids generated inside |
| `interrupt()` | `None` | cancels the statement running in this transaction (from another thread); the handle's other transactions go on. The statement raises `DB_ERR_INTERRUPTED` |

An `EdbeError` raised by a transaction's method, or by one of its statements or results,
carries that transaction's own message: transactions running at the same time on one
`Database` never read each other's. After `commit()` or `rollback()`, another `commit()`,
`rollback()` or `interrupt()` does nothing; every other method of the transaction, a run of a
statement prepared on it and a read of a `Result` it returned raise `DB_ERR_TX_STATE`.

```python
with db.begin() as tx:
    tx.execute('PUT users:m00001 {"name":"M00001"};')     # None
    list(tx.query("SELECT COUNT(*) AS n FROM users"))     # [{"n": 1}]  sees its own write
# committed here; an exception inside the block rolls back and propagates
```

## Statement

Returned by `Database.prepare` and `Transaction.prepare`. The text is parsed once.
Using a finalized statement raises `DB_ERR_INVALID_ARG`. If its transaction has ended,
the error is `DB_ERR_TX_STATE`.

| Method | Returns | Notes |
| --- | --- | --- |
| `bind(index, value)` | the statement | bind the placeholder at a 1-based position (`?` and distinct `:name` placeholders in one count, in order of first appearance); chainable |
| `bind_name(name, value)` | the statement | bind a `:name` placeholder, named without the colon (`bind_name("city", "M-001")`); chainable |
| `execute(*args)` | list of dicts | reset, bind the arguments in order, run to the end and return every row |
| `execute_many(rows)` | int | run once for each of the equal-width parameter lists in `rows`, the values given to the engine as the types they are (bytes included, no JSON), and return the count of the records written: one call into the engine, and the fastest way to write many records. On a `Database` the batch is one transaction; see below for a run that fails |
| `executemany(rows)` | list of dicts | run once for each sequence of arguments in `rows` and return the rows of every run, in order (the ids of a batch of inserts); the batch is one call into the engine and, on a `Database`, one transaction |
| iteration | dicts | after binding, `for row in st` steps through the rows; call `reset()` before iterating again |
| `reset()` | `None` | clear the bindings and the result, ready for the next run |
| `set_label(label)` / `set_principal(address)` | `None` | the label / principal this statement runs and reads its rows as, over its transaction's or handle's: `""` none (the system), `None` theirs again. The transaction's own are left as they are |
| `finalize()` | `None` | releases the statement early. Repeated calls do nothing. Garbage collection also releases it |

```python
docs = [{"n": 1}, {"n": 2}]
with db.begin() as tx:
    put = tx.prepare("INSERT INTO items (id, doc) VALUES (?, ?)")
    for i, doc in enumerate(docs):
        put.execute(str(i), doc)                             # [{"id": "0"}], then [{"id": "1"}]
    tx.prepare("SELECT COUNT(*) AS n FROM items").execute()  # [{"n": 2}]
    put.finalize()                                           # None

with db.begin() as tx:
    tx.executemany("INSERT INTO items (id, doc) VALUES (?, ?)",
                   [("a", {"n": 3}), ("b", {"n": 4})])       # [{"id": "a"}, {"id": "b"}]
```

`Database.executemany(sql, rows)` and `Transaction.executemany(sql, rows)` prepare the text
(or reuse the kept statement) and run it for the batch.

A batch that writes (`execute_many` or `executemany`) on a `Database`, or on a statement
prepared on one, is one transaction, committed once: a run that fails raises its error and
nothing of the batch is kept. Inside a transaction the batch commits with it, and a run that
fails raises its error and leaves the runs before it to the transaction, which the caller
commits or rolls back.

```python
db.execute("CREATE COLLECTION tags ID INTEGER; CREATE UNIQUE INDEX tags_name ON tags(name);")  # None
ins = db.prepare("INSERT INTO tags (name) VALUES (?)")
ins.execute_many([("red",), ("green",)])                # 2
ins.execute_many([("blue",), ("red",), ("grey",)])      # raises EdbeError: DB_ERR_CONFLICT: unique index violation: tags_name
list(db.query("SELECT COUNT(*) AS n FROM tags"))        # [{"n": 2}]: "blue" was not kept
ins.executemany([("blue",), ("grey",)])                 # [{"id": 3}, {"id": 4}]
with db.begin() as tx:
    st = tx.prepare("INSERT INTO tags (name) VALUES (?)")
    try:
        st.execute_many([("pink",), ("red",), ("black",)])
    except EdbeError:                                   # DB_ERR_CONFLICT, at "red"
        pass
    list(tx.query("SELECT COUNT(*) AS n FROM tags"))    # [{"n": 5}]: "pink" is in the transaction
```

`executemany` hands the batch to the engine as JSON, which carries no bytes: a batch with a
`bytes` value runs a statement at a time instead, still as one transaction on a `Database`.
`execute_many` takes bytes as they are.

A statement prepared on a `Database` is independent of transactions: each run is its own
implicit transaction, and a batch is one. One prepared on a `Transaction` runs inside it. A syntax error is raised
by `prepare`; a placeholder left unbound by a run is `NULL`. Binding a position past the
last placeholder, or a name the statement does not have, raises `DB_ERR_INVALID_ARG`.

## Result

The iterator returned by `query` without parameters reads rows in batches. The engine
releases the implicit snapshot when it reaches the end, even if Python still has rows
buffered. Exhaust or close the iterator before closing the database.

| Method | Meaning |
| --- | --- |
| iteration | one dict per row |
| `columns()` | the column names (`["name"]`) |
| `close()` | release the result early; also a context manager (`with db.query(...) as r:`) |

Exhausting the iterator (`list(...)`, a `for` loop that runs to the end) closes it.

## Parameters

Values passed as extra arguments bind to the placeholders in order: the first `?` is the
first argument. Fewer arguments leave the rest `NULL`; more raise `DB_ERR_INVALID_ARG`. In a
script, each statement numbers its own placeholders from 1, so every statement's first `?`
takes the first argument:

```python
db.execute("PUT x:1 ?; PUT x:2 ?;", {"a": 1})    # None: both records are {"a": 1}
db.execute("BEGIN; PUT x:3 ?; COMMIT;", {"a": 3}) # None
```

| Python value | Bound as |
| --- | --- |
| `None` | `NULL` |
| `bool` | boolean |
| `int` | typed parameters accept integers from -2^63 through 2^64 - 1. Larger or smaller values raise `OverflowError`. Bind an `ID INTEGER` key as an integer (`WHERE id = ?` with `100`) |
| `float` | double; NaN and infinities are `NULL` |
| `str` | string; also bare ids (`WHERE id = ?` with `"m00001"`; `INSERT INTO users (id, doc) VALUES (?, ?)` with `"m00001"`), addresses (`LINK ? ->t-> ?` with `"users:m00001"`) and the start of a traversal (`FROM ?->owns`, `FROM ?<-owns` with `"users:m00001"`) |
| `bytes` | bytes; a row shows them as hexadecimal text (`b"ab"` is `"6162"`) |
| `dict` or `list` | a JSON document: `PUT coll ?`, `INSERT INTO coll (doc) VALUES (?)`, vector arguments to `distance()` |

Any other type (a `tuple`, a `set`) raises `TypeError`. A parameter is a value, never SQL
text: it cannot name a collection or a field. `:name` placeholders are bound with
`Statement.bind_name`.

A comparison with `id` is typed by the collection. In an `ID INTEGER` collection `WHERE id = ?`
finds record 100 with the number `100` (or `100.0`) and nothing with the text `"100"`; in a
UUID or `ID STRING` collection the id compares exactly as a string (`"m00001"` matches,
`"users:m00001"` and the number `7` do not). A comparison with a value of the other type is
false, so `id != '100'` holds for every record of an `ID INTEGER` collection.

```python
list(db.query("SELECT total FROM invoices WHERE id = ?", 100))        # [{"total": 10}]
list(db.query("SELECT total FROM invoices WHERE id = ?", "100"))      # []
list(db.query("SELECT name FROM users WHERE id = ?", "m00001"))       # [{"name": "M00001"}]
list(db.query("SELECT name FROM users WHERE id = ?", "users:m00001")) # []
```

## Rows and values

Rows are the engine's JSON parsed with `json.loads`: integers and floats become `int` and
`float`, strings stay `str`, nested documents are dicts and lists, `NULL` is `None`. Selected
columns keep the order of the select list; a document's own fields (from `get`, `GET` or `*`)
come in order of their names. The `id` column is the record's own id (`"m00001"`, `100`),
never the address; `collection` is available as a column on request.

## Usage guidance

- Bind data values as parameters instead of building SQL with string interpolation.
- Use an explicit transaction when several changes must succeed together, and keep write
  transactions short.
- Use a read transaction when several queries must observe one snapshot.
- Close results and end transactions before closing the database. Closing finalizes idle statements.
