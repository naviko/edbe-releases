# API reference

**edbe 0.1.11 (Alpha)**

```rust
use edbe::{Database, Transaction, Statement, Rows, RowRef, Row, Cell, FromRow, FromValue, Mode, Options, Value, Stats, Interrupter, Error, Status, Result};
```

Everything is in one crate. Documents go in as JSON text. Rows come back as [`Row`](#row)s,
each value as what the record holds, or as a type of yours ([`query_as`](#query_astsql-params));
they are read from the engine's own rows, so no JSON is written or parsed on the way.
`query_json` and `get_json` return the engine's JSON text instead. A record is addressed by a string
of the form `collection:id` (`get`, `put`, `delete`, `GET`, `PUT`, `LINK` and traversal starts
take one); its id on its own (`"m00001"`, `100`) is what the `id` column carries, what an
`INSERT` returns, and what `WHERE id = ?` compares against.

Examples show the value a call returns after `?`; a call written without `?` shows the whole
`Result`. Values are shown as Rust prints them with `{:?}`; a `Row` prints as the JSON of one
object, so a `Vec<Row>` reads `[{"name":"A02"}, {"name":"B2"}]`.

## Database

### Database::open(path)

Opens or creates the database file in the default mode. `":memory:"` lives only in this
process and is discarded when the `Database` is dropped.

### Database::open_with(path, mode, read_only)

Opens with a commit mode, and refusing writes when `read_only` is `true`.

| `Mode` | Meaning |
| --- | --- |
| `Mode::Default` | survives a crash of your process or of the OS, and on Linux also a power loss |
| `Mode::Durable` | also survives a power loss on macOS |
| `Mode::Fast` | survives a crash of your process and is much faster for many small commits; a crash of the OS or a power loss may drop the most recent commits, never the file |

See [storage and durability](../../storage.md#durability-modes). The other options keep their
defaults; [`open_with_options`](#databaseopen_with_optionspath-options) sets them.

```rust
let db = Database::open_with("app.edbe", Mode::Fast, false)?;
db.put("users:m00001", r#"{"name":"M00001"}"#)?;     // ()
drop(db);

let ro = Database::open_with("app.edbe", Mode::Default, true)?;
ro.get("users:m00001")?;                             // Some({"id":"m00001","name":"M00001"})
ro.put("users:a02", r#"{"name":"A02"}"#)
// Err(Error { status: -9, name: "DB_ERR_READONLY", message: "the database is open read-only", pos: 0 })
```

An open that fails returns the reason:

```rust
Database::open("/data/none/app.edbe")
// Err(Error { status: -10, name: "DB_ERR_IO", message: "cannot create /data/none/app.edbe: No such file or directory", pos: -1 })
```

A read-only open of a file that does not exist fails the same way (`cannot open ...`). The
`Database` is closed when dropped; a `Transaction` borrows it, so the compiler keeps it open
while one exists.

### Database::open_with_options(path, options)

Opens with every option of `Options`. `Options::default()` holds the engine's defaults, so
change only the fields you need:

```rust
Options::default()
// Options { mode: Default, read_only: false, create_if_missing: true, exclusive: false, busy_timeout_ms: 5000, max_document_bytes: 1000000000, max_query_memory: 0, max_tx_memory: 0, max_traversal_depth: 16, max_snapshots: 0, journal: false, wal_checkpoint_bytes: 16777216 }

let db = Database::open_with_options("app.edbe", &Options { busy_timeout_ms: 200, max_query_memory: 64 << 20, ..Default::default() })?;
db.query("SELECT COUNT(*) AS n FROM users", &[])?;   // [{"n":1}]

Database::open_with_options("none.edbe", &Options { create_if_missing: false, ..Default::default() })
// Err(Error { status: -10, name: "DB_ERR_IO", message: "cannot open none.edbe: No such file or directory", pos: -1 })
```

| Field | Default | Meaning |
| --- | --- | --- |
| `mode` | `Mode::Default` | the commit mode, as for `open_with` |
| `read_only` | `false` | refuse every write |
| `create_if_missing` | `true` | create the file when it does not exist |
| `exclusive` | `false` | refuse other processes while the handle is open (`DB_ERR_BUSY` for them) |
| `busy_timeout_ms` | `5000` | how long a writer waits for another one ([one writer at a time](transactions.md#one-writer-at-a-time)); `0` fails at once |
| `max_document_bytes` | 1,000,000,000 bytes | the largest document a write accepts (`DB_ERR_LIMIT` past it) |
| `max_query_memory` | 0 | optional memory limit for materialized results |
| `max_tx_memory` | 0 | optional dirty page limit in memory or spill setting on disk |
| `max_traversal_depth` | `16` | the most hops a traversal may take |
| `max_snapshots` | 0 | optional limit on read transactions open at once |
| `journal` | `false` | record every commit in `<path>.journal` for replicas and backups (a file opened `exclusive`; [replication](../../operations.md#change-capture-and-replication)) |
| `wal_checkpoint_bytes` | 16 MiB | in `Mode::Fast`, the length of log that starts a checkpoint |

The [open options](../../storage.md#open-options) and [limits](../../storage.md#limits) are
described there. A new file has 4096-byte pages.

### Database::open_with_key(path, options, key)

Opens with the key that `encrypt()`, `decrypt()` and fields declared `ENCRYPTED` use
([encryption](../../encryption.md)): any bytes, 32 random ones are a good key. It is read by
the open and never written to the file.

```rust
let db = Database::open_with_key(":memory:", &Options::default(), b"0123456789abcdef0123456789abcdef")?;
db.execute("CREATE COLLECTION people (name TEXT, token ENCRYPTED)", &[])?;
db.execute("PUT people:1 {\"name\":\"A01\",\"token\":\"demo-key-03\"}", &[])?;
let names: Vec<String> = db.query_as("SELECT name FROM people WHERE token = ?", &[Value::Text("demo-key-03")])?;
// ["A01"]
```

### execute(sql, params)

Runs `sql` and discards any rows. Returns `()`. With parameters it runs as `query` does; with
none (`&[]`) the text may be a script of several statements, and a `?` in it fails with
`DB_ERR_INVALID_ARG` (`not enough parameters bound`).

```rust
db.execute("CREATE COLLECTION invoices ID INTEGER;", &[])?;                              // ()
db.execute(r#"PUT users:m00001 {"name":"M00001","city":"M-001","age":31};"#, &[])?;     // () (the {"id"} row is discarded)
db.execute("BEGIN; DELETE users:old; DELETE users:older; COMMIT;", &[])?;                // (); a script
db.execute("UPDATE users SET age = ? WHERE id = ?", &[Value::Int(31), "m00001".into()])?;   // ()
db.execute("UPDATE users SET age = ? WHERE id = 'm00001';", &[])
// Err(Error { status: -3, name: "DB_ERR_INVALID_ARG", message: "not enough parameters bound", pos: 0 })
```

### query(sql, params)

Runs the statements, `?` bound to `params` in order ([parameters](#parameters)), and returns the
rows of the last one as a `Vec` of [`Row`](#row)s. Statements without rows (DDL, `DELETE` by
key, `LINK`) return an empty one; `PUT` and `INSERT` return one row holding the record's id;
`UPDATE` and `DELETE FROM` return one row, `{"affected":n}`: the number of records they
changed. The rows are collected before `query` returns.

```rust
db.put("users:a02", r#"{"name":"A02","city":"M-001","age":27}"#)?;   // ()
db.query("SELECT name, age FROM users WHERE city = ? ORDER BY age DESC", &["M-001".into()])?;
// [{"name":"M00001","age":31}, {"name":"A02","age":27}]

db.query(r#"PUT projects {"name":"Docs"};"#, &[])?;
// [{"id":"01a1d6d0-0e73-7000-b036-248e2aae245c"}]

db.query("UPDATE users SET age = ? WHERE id = ?", &[Value::Int(32), "m00001".into()])?;
// [{"affected":1}]

db.query("UPDATE users SET age = ? WHERE id = ?", &[Value::Int(32), "nobody".into()])?;
// [{"affected":0}]

db.query("GET users:m00001;", &[])?;
// [{"id":"m00001","age":32,"city":"M-001","name":"M00001"}]

db.query("GET users:nobody;", &[])?;
// []

db.query("SELECT id, collection, name FROM users WHERE id = ?", &["m00001".into()])?;
// [{"id":"m00001","collection":"users","name":"M00001"}]

db.query("SELECT COUNT(*) AS n FROM users", &[])?;
// [{"n":2}]

db.query("SELECT COUNT(*) FROM users", &[])?;
// [{"COUNT(*)":2}]

db.query("EXPLAIN SELECT name FROM users WHERE city = 'T-001';", &[])?;
// [{"depth":0,"operator":"Project","detail":"name","est_rows":1}, {"depth":1,"operator":"Filter","detail":"city = 'T-001'","est_rows":1}, {"depth":2,"operator":"CollectionScan","detail":"users","est_rows":2}]

db.query("PUT x:1 ?; PUT x:2 ?;", &[Value::Json(r#"{"a":1}"#)])?;
// [{"id":"2"}]   the last statement's rows; each statement binds the same parameters
```

Any statement of the [query language](../../query-language.md) goes through `query`: joins,
subqueries, queries in `FROM` and `WITH`; [example 7](examples.md#7-references-subqueries-and-queries-as-sources)
runs them. Column names are the expression text unless aliased: `SELECT p.name FROM projects p ...`
has the column `p.name`. `SELECT *` over one source keeps the bare field names; over a join it
names each column `alias.field`:

```rust
db.execute(r#"PUT authors:1 {"name":"A01","team":"core"}; PUT posts:3 {"author":"1","title":"Trees"};"#, &[])?;
db.query("SELECT * FROM posts p JOIN authors a ON a.id = p.author WHERE p.id = '3'", &[])?;
// [{"p.id":"3","p.author":"1","p.title":"Trees","a.id":"1","a.name":"A01","a.team":"core"}]
```

The `id` column is the record's own id, typed by the collection: text for UUID and
`ID STRING` collections, a number for `ID INTEGER` ones. `collection` is a pseudo-column with the
collection name; it is not part of `*`. A document field called `id` is shadowed by the record
id in results and is reachable as `doc.id`:

```rust
db.put("users:dup", r#"{"id":"inner","name":"Dup"}"#)?;                       // ()
db.query("SELECT id, doc.id, name FROM users WHERE name = 'Dup'", &[])?;
// [{"id":"dup","doc.id":"inner","name":"Dup"}]
```

### query_as::&lt;T&gt;(sql, params)

`query` with each row as a `T` ([`FromRow`](#fromrow)): a struct of yours filled by column
name, a tuple filled from the columns in order, or one value from the first column. The values
go from the engine's row straight into the `T`s.

```rust
#[derive(Debug)]
struct User { id: String, name: String, age: Option<i64> }
edbe::from_row!(User { id, name, age });

db.query_as::<User>("SELECT * FROM users WHERE city = ? ORDER BY age DESC", &["M-001".into()])?;
// [User { id: "m00001", name: "M00001", age: Some(32) }, User { id: "a02", name: "A02", age: Some(27) }]
db.query_as::<(String, i64)>("SELECT name, age FROM users WHERE city = ? ORDER BY age DESC", &["M-001".into()])?;
// [("M00001", 32), ("A02", 27)]
db.query_as::<String>("SELECT name FROM users WHERE city = ? ORDER BY name", &["M-001".into()])?;
// ["A02", "M00001"]
db.query_as::<i64>("SELECT COUNT(*) FROM users", &[])?;     // [3]
db.query_as::<i64>("SELECT name FROM users", &[])
// Err(Error { status: -3, name: "DB_ERR_INVALID_ARG", message: "column name holds text, not a whole number that fits i64", pos: -1 })
```

`Dup` has no `age` and no `city`, which is why `age` is an `Option`: [FromRow](#fromrow) has
the rules.

### query_json(sql, params)

`query` with the rows as the engine writes them, the text of one JSON array with an object per
row (`"[]"` for none): for a caller that hands the text on, to an HTTP response or a file.
Integers are exact in it up to 2^64 - 1, and bytes are hexadecimal text.

```rust
db.query_json("SELECT name, age FROM users WHERE city = ? ORDER BY age DESC", &["M-001".into()])?;
// "[{\"name\":\"M00001\",\"age\":32},{\"name\":\"A02\",\"age\":27}]"
db.query_json("GET users:nobody;", &[])?;   // "[]"
```

### get(key), get_as::&lt;T&gt;(key), get_json(key)

The record at the address `collection:id` as a [`Row`](#row), or `None` when the record does
not exist or a policy hides it. It runs `GET`, so the row holds the `id` and then the
document's fields in order of their names. `get_as` returns the record as a `T`, as `query_as`
does, and `get_json` as the JSON text of one object. A malformed address is
`DB_ERR_INVALID_ARG`.

```rust
db.get("users:m00001")?;    // Some({"id":"m00001","age":32,"city":"M-001","name":"M00001"})
db.get("users:nobody")?;    // None
db.get_as::<User>("users:m00001")?;   // Some(User { id: "m00001", name: "M00001", age: Some(32) })
db.get_as::<User>("users:nobody")?;   // None
db.get_json("users:m00001")?;         // Some("{\"id\":\"m00001\",\"age\":32,\"city\":\"M-001\",\"name\":\"M00001\"}")
db.get("m00001")
// Err(Error { status: -3, name: "DB_ERR_INVALID_ARG", message: "malformed record key (expected collection:id)", pos: 4 })
```

### put(key, doc)

Stores `doc` at the address `collection:id`, creating or replacing the record. Returns `()`.
`doc` is anything that is bytes (`&str`, `String`, `&[u8]`, `Vec<u8>`): JSON text is stored as
the document, and anything else as the bytes themselves, as the C API's `db_put` does; `get`
and queries give such a record's bytes as its column `value` (a `Cell::Bytes`, which a row
prints in hexadecimal). `query("PUT collection:id ?", ...)` returns `[{"id": id}]` for the same
write.

```rust
db.put("users:m00001", r#"{"name":"M00001","age":31}"#)?;                     // ()
db.put("users:m00001", r#"{"name":"M00001","age":32}"#)?;                     // ()  (replaced)
db.query("PUT users:a02 ?", &[Value::Json(r#"{"name":"A02"}"#)])?;           // [{"id":"a02"}]
db.put("notes:raw", "not json")?;                                             // ()
db.put("notes:bin", b"\x00\x01".as_slice())?;                                 // ()
db.get("notes:raw")?;                                                         // Some({"id":"raw","value":"6e6f74206a736f6e"})
db.get("notes:bin")?;                                                         // Some({"id":"bin","value":"0001"})
db.get_as::<(String, Vec<u8>)>("notes:bin")?;                                 // Some(("bin", [0, 1]))
db.put("m00001", "{}")
// Err(Error { status: -3, name: "DB_ERR_INVALID_ARG", message: "malformed record key (expected collection:id)", pos: 4 })
```

### Generated ids

There is no `insert` method: write the statement. `INSERT INTO c (doc) VALUES (?)` and
`PUT c ?` generate an id in the collection's declared kind, a UUIDv7 unless the collection was
created `ID INTEGER`; `ID STRING` refuses. Both return the new id as a row, text for UUID
collections and a number for `ID INTEGER` ones; a prepared statement's `get_as` reads it as a
value ([prepare](#preparesql)). `INSERT INTO c (id, doc) VALUES (?, ?)` names
the id and fails with `DB_ERR_EXISTS` when it is taken.

```rust
db.query("INSERT INTO projects (doc) VALUES (?)", &[Value::Json(r#"{"name":"Docs"}"#)])?;
// [{"id":"01a1d6d0-0e73-7001-b90c-2bccf6842421"}]
db.execute("CREATE COLLECTION bills ID INTEGER START 100; CREATE COLLECTION tags ID STRING;", &[])?;   // ()
db.query("INSERT INTO bills (doc) VALUES (?)", &[Value::Json(r#"{"total":10}"#)])?;            // [{"id":100}]
db.query("PUT bills ?", &[Value::Json(r#"{"total":20}"#)])?;                                     // [{"id":101}]
db.query("INSERT INTO bills (id, doc) VALUES (?, ?)", &[Value::Int(7), Value::Json(r#"{"total":7}"#)])?;   // [{"id":7}]
db.get("bills:100")?;                                                                            // Some({"id":100,"total":10})
db.query("INSERT INTO tags (doc) VALUES (?)", &[Value::Json("{}")])
// Err(Error { status: -3, name: "DB_ERR_INVALID_ARG", message: "collection tags has ID STRING: the id must be supplied", pos: 0 })
```

INTEGER ids are capped at 2^53 - 1 (9007199254740991); generating the next id past the cap
fails with `DB_ERR_LIMIT`. A refused insert uses up no id. See [record ids](../../record-ids.md).

### delete(key)

Removes the record at `collection:id` and its edges in both directions, and applies the
`ON DELETE` rule of every reference that names it. Returns `()`; `DB_ERR_NOT_FOUND` when the
record does not exist and `DB_ERR_CONSTRAINT` when a reference holds it back
([references](../../schemas.md#on-delete)).

```rust
db.delete("users:old")?;      // ()
db.delete("users:old")
// Err(Error { status: -1, name: "DB_ERR_NOT_FOUND", message: "no record users:old", pos: 0 })
```

### prepare(sql)

Parses `sql` once and returns a [Statement](#statement) to run any number of times. Each run
on a `Database` is its own transaction, as a `query` call is; `Transaction::prepare` makes one
whose runs belong to the transaction.

```rust
let ins = db.prepare("INSERT INTO bills (doc) VALUES (?)")?;
ins.query(&[Value::Json(r#"{"total":30}"#)])?;              // [{"id":102}]
ins.get_as::<i64>(&[Value::Json(r#"{"total":35}"#)])?;      // Some(103): the first column of the first row
ins.execute(&[Value::Json(r#"{"total":40}"#)])?;            // ()
ins.run_many(r#"[[{"total":50}],[{"total":60}]]"#)?;        // "[{\"id\":105},{\"id\":106}]"
db.prepare("SELEC id FROM bills").map(|_| ())
// Err(Error { status: -4, name: "DB_ERR_SYNTAX", message: "unknown statement", pos: 0 })
```

### begin(write)

Starts a transaction and returns a [Transaction](#transaction): a write transaction when
`write` is `true`, a read transaction (one snapshot, writes refused) when `false`.

### begin_as(write, label, principal)

`begin` with the transaction's label and principal set: the [permissions](../../permissions.md)
of the label apply to every statement in it, and its row-level policies read the principal (the
address of the acting user's record, `"users:a02"`) as `@principal`. Both apply to that
transaction only; `None` keeps the handle's own, and `Some("")` clears it for the transaction.
The values are passed as they are, so a `'` in them needs no escaping.

```rust
db.execute("GRANT SELECT ON users TO app WHERE id = @principal.id;", &[])?;   // ()
let tx = db.begin_as(false, Some("app"), Some("users:a02"))?;
tx.query("SELECT name FROM users", &[])?;                                    // [{"name":"A02"}]
tx.get("users:m00001")?;                                                     // None: the policy hides it
tx.query("SELECT total FROM bills", &[])
// Err(Error { status: -17, name: "DB_ERR_DENIED", message: "label 'app' may not select from bills", pos: 0 })
tx.set_principal("users:m00001")?;                                           // ()
tx.query("SELECT name FROM users", &[])?;                                    // [{"name":"M00001"}]
tx.set_label("")?;                                                           // ()  no label: the system principal
tx.query("SELECT COUNT(*) AS n FROM users", &[])?;                           // [{"n":3}]
tx.commit()?;                                                                // ()
db.query("SELECT COUNT(*) AS n FROM users", &[])?;                           // [{"n":3}]
```

### set_label(label), set_principal(principal)

Set the label and principal of the handle: every later call on the `Database`, from any thread,
runs under them, until they are set again; `""` clears one. These are host calls and always
permitted. Under a label, the statements `GRANT`, `REVOKE`, `SET LABEL`, `SET PRINCIPAL` and
schema changes fail with `DB_ERR_DENIED`, so a statement cannot lift a label; `set_label("")`
can:

```rust
let h = Database::open(":memory:")?;
h.execute(r#"GRANT SELECT ON users TO app; PUT users:a02 {"name":"A02"};"#, &[])?;   // ()
h.set_label("app")?;                                                               // ()
h.query("SELECT name FROM users", &[])?;                                           // [{"name":"A02"}]
h.execute("CREATE COLLECTION z;", &[])
// Err(Error { status: -17, name: "DB_ERR_DENIED", message: "CREATE COLLECTION requires the system principal (label 'app' is set)", pos: 0 })
h.execute("SET LABEL NONE;", &[])
// Err(Error { status: -17, name: "DB_ERR_DENIED", message: "SET LABEL / SET PRINCIPAL is not allowed under a label", pos: 0 })
h.set_label("")?;                                                                  // ()
h.execute("CREATE COLLECTION z;", &[])?;                                           // ()
```

A server acting for many users on one `Database` sets them per transaction with `begin_as`
rather than on the handle, which every thread shares.

### set_commit_hook(hook, deleted_docs) / clear_commit_hook()

`set_commit_hook` calls `hook(txid, changes)` once each commit made through this handle is
durable, on the thread that committed, in place of any hook set before; `clear_commit_hook`
removes it. Both return `()`. The hook is a `Fn(u64, &[Change]) + Send + Sync + 'static`.
`changes` lists each record the commit inserted, updated or deleted, once, as the net
difference, then one entry each when the schema, the grants or the edges changed. A record
inserted and deleted in the same commit is not listed, and a rolled-back transaction calls
nothing. Past 10,000 records a transaction lists one `ChangeKind::Collection` entry per
collection instead.

| `Change` field | Type | Meaning |
| --- | --- | --- |
| `kind` | `ChangeKind` | `Insert`, `Update`, `Delete`, `Collection`, `Schema`, `Grants` or `Edges` |
| `collection` | `String` | empty for `Schema`, `Grants` and `Edges` |
| `id` | `String` | the bare id as text; empty but for `Insert`, `Update` and `Delete` |
| `integer_id` | `bool` | the id is a number (an `ID INTEGER` collection) |
| `doc` | `Option<String>` | a delete's document as JSON text, with `deleted_docs`; `None` otherwise |

The hook must not start a transaction on the handle. A panic in it is caught and dropped: the
commit is already made.

```rust
let db = Database::open(":memory:")?;
db.execute("CREATE COLLECTION items ID INTEGER;", &[])?;                              // ()
db.set_commit_hook(|txid, changes| println!("{txid} {changes:?}"), true)?;            // ()
db.execute(r#"BEGIN; INSERT INTO items (doc) VALUES ({"n":1}); UPDATE items SET n = 5; COMMIT;"#, &[])?;
// 2 [Change { kind: Insert, collection: "items", id: "1", integer_id: true, doc: None }]
db.delete("items:1")?;
// 3 [Change { kind: Delete, collection: "items", id: "1", integer_id: true, doc: Some("{\"n\":5}") }]
db.clear_commit_hook()?;                                                              // ()
```

### Diagnostics and versions

| Call | Returns | Meaning |
| --- | --- | --- |
| `query("EXPLAIN SELECT ...", ..)` | `Vec<Row>` | how the statement would be answered ([diagnostics](../../query-language.md#diagnostics)) |
| `query("ANALYZE SELECT ...", ..)` | `Vec<Row>` | the same after running it, with `actual_rows` and `ns` |
| `execute("ANALYZE;", &[])` | `()` | refresh the statistics the choice between indexes relies on |
| `edbe::version()` | `String` | the engine's version, `"0.1.11"` |
| `edbe::abi_version()` | `(u32, u32)` | the C ABI version, `(1, 13)` |

### stats(), stats_reset(), index_seeks(index)

`stats()` returns a `Stats`: the engine's counters since the database was opened or
`stats_reset()`, and the state of its file now.

| Field of `Stats` (each a `u64`) | Counts |
| --- | --- |
| `page_reads`, `page_writes` | pages fetched by transactions, pages written by commits |
| `collection_scans`, `index_seeks` | scans of a whole collection, seeks in an index |
| `queries`, `query_ns_total` | statements run, and the time they took in nanoseconds |
| `tx_commits`, `tx_rollbacks`, `tx_ns_total` | transactions committed and rolled back, and the time write transactions took from their begin to their end, in nanoseconds |
| `pages_reclaimed` | free pages handed out again |
| `pages_free`, `file_bytes` | now: the free pages of the file, and its size |
| `active_readers`, `oldest_snapshot_tx` | now: the read transactions (snapshots) open, and the transaction id of the oldest (0 when none) |

`stats_reset()` sets the counters back to zero and returns `()`. `index_seeks(index)` returns
how many seeks one index served since the database was opened or `stats_reset()`: 0 for an
index no statement used, and for a name that is no index.

```rust
db.execute("CREATE COLLECTION events ID INTEGER; CREATE INDEX events_kind ON events(kind);", &[])?;   // ()
let kinds = ["click", "view", "view"];
let values: Vec<Value> = (0..3000).flat_map(|i| [Value::Int(i), Value::Text(kinds[i as usize % 3])]).collect();
db.prepare("INSERT INTO events (n, kind) VALUES (?, ?)")?.execute_many(&values, 2)?;                  // 3000
db.stats_reset();                                                                                     // ()
db.query_as::<i64>("SELECT COUNT(*) FROM events WHERE kind = ?", &["click".into()])?;                 // [1000]  (the index)
db.query_as::<i64>("SELECT COUNT(*) FROM events WHERE n < 10", &[])?;                                 // [10]    (a scan)
db.put("logs:1", r#"{"at":1}"#)?;                                                                     // ()
db.stats()?;
// Stats { page_reads: 87, page_writes: 5, collection_scans: 1, index_seeks: 1, queries: 3, query_ns_total: 94595, tx_commits: 1, tx_rollbacks: 0,
//         tx_ns_total: 44305, pages_reclaimed: 0, pages_free: 0, file_bytes: 188416, active_readers: 0, oldest_snapshot_tx: 0 }
db.index_seeks("events_kind");     // 1
db.index_seeks("no_such_index");   // 0
```

### interrupt()

Stops the statements running on the handle, in every transaction and on any thread: each ends
with `DB_ERR_INTERRUPTED` and its transaction stays open. Returns `()`. It is called from
another thread than the one waiting for the statement (`Database` is `Sync`: a thread of a
`std::thread::scope`, or an `Arc<Database>` in a watchdog). An interrupt that finds nothing
running is dropped: it stops no later statement. To stop one transaction's statement and no
other's, see [`interrupter`](#transaction).

```rust
let long = "SELECT COUNT(*) FROM events a JOIN events b ON a.kind = b.kind";   // five million pairs: 0.7 s
std::thread::scope(|scope| {
    // a watchdog: what still runs after 50 ms is stopped
    scope.spawn(|| { std::thread::sleep(std::time::Duration::from_millis(50)); db.interrupt() });   // ()
    db.query_as::<i64>(long, &[])
});
// Err(Error { status: -16, name: "DB_ERR_INTERRUPTED", message: "the statement was interrupted", pos: -1 })
db.query_as::<i64>("SELECT COUNT(*) FROM events", &[])?;   // [3000]: the handle goes on
```

### check()

Verifies the whole file (every page, record, index entry and reference) and returns the report
as JSON text, its `problems` empty. A file with problems is an error, `DB_ERR_CORRUPT`, whose
`message` is the report that lists them.

```rust
db.check()?;
// "{\"pages\":44,\"leaves\":43,\"entries\":6011,\"depth\":2,\"overflow_values\":0,\"index_entries\":3000,\"problems\":[]}"
damaged.check()                    // a file of these events with eight bytes of one page changed
// Err(Error { status: -11, name: "DB_ERR_CORRUPT", message: "{\"pages\":38,\"leaves\":37,\"entries\":4002,\"depth\":2,\"overflow_values\":0,\"index_entries\":1000,\"problems\":[\"tree structure: Corrupt\"]}", pos: -1 })
```

The report of a damaged file counts what `check` reached before the damage. Such a file may
still answer the queries that do not read the damaged page, and fails the others with
`DB_ERR_CORRUPT` (`the file is corrupt`); damage in a page the open itself reads refuses the
open.

### checkpoint()

In `Mode::Fast`, writes every page of the write-ahead log into the file and empties the log
(it is emptied only once no reader holds a snapshot). Commits do this by themselves every
`wal_checkpoint_bytes` of log; call it before the file is copied. Returns `()`; it does
nothing in the other modes.

```rust
// (a database opened with Mode::Fast)
std::fs::metadata("app.edbe.wal")?.len();   // 1048640
db.checkpoint()?;                           // ()
std::fs::metadata("app.edbe.wal")?.len();   // 64
```

### compact(dest)

Writes a compacted copy of the database, as it is at this moment, to a new file at `dest`: the
records without the free pages between them. Returns `()`. This database stays as it is and
may be written meanwhile; the copy is a database of its own.

```rust
db.execute("DELETE FROM events WHERE n >= 1000", &[])?;   // ()
db.stats()?.pages_free;                                   // 27
db.stats()?.file_bytes;                                   // 192512
db.compact("compact.edbe")?;                              // ()
let copy = Database::open("compact.edbe")?;
copy.query_as::<i64>("SELECT COUNT(*) FROM events", &[])?;   // [1000]
copy.stats()?.pages_free;                                 // 0
copy.stats()?.file_bytes;                                 // 73728
db.compact("/no/such/dir/x.edbe")
// Err(Error { status: -10, name: "DB_ERR_IO", message: "input/output error", pos: -1 })
```

Backups of a database that is being written are in [operations](../../operations.md); the
[command line](../../cli.md) has `--check` and `--compact OUT` too.

## Transaction

Returned by `begin()`. See [transactions](transactions.md) for the model.

| Method | Returns | Notes |
| --- | --- | --- |
| `execute(sql, params)` | `Result<()>` | statements inside the transaction; rows discarded |
| `query(sql, params)` | `Result<Vec<Row>>` | same rows as `Database::query`; a `PUT` or `INSERT` returns `[{"id": ...}]`, an `UPDATE` or `DELETE FROM` `[{"affected": n}]` |
| `query_as::<T>(sql, params)` | `Result<Vec<T>>` | each row as a `T` ([FromRow](#fromrow)) |
| `query_json(sql, params)` | `Result<String>` | the rows as the text of one JSON array |
| `prepare(sql)` | `Result<Statement>` | a [Statement](#statement) whose runs belong to the transaction; it cannot outlive it |
| `get(key)` / `get_as::<T>(key)` / `get_json(key)` | as on `Database` | inside the transaction, which sees its own writes |
| `put(key, doc)` / `delete(key)` | `Result<()>` | as on `Database`, inside the transaction |
| `set_label(label)` / `set_principal(principal)` | `Result<()>` | for this transaction only; `""` clears |
| `interrupter()` | `Interrupter` | what stops this transaction's statement from another thread: `stop.interrupt()` returns `()` |
| `commit(self)` | `Result<()>` | makes the writes visible, and durable per the mode |
| `rollback(self)` | `Result<()>` | discards every write and any INTEGER ids generated inside |
| dropped | | rolled back, as `rollback()` |

`commit` and `rollback` take the transaction by value, so the compiler refuses any use of it
afterwards. An `Error` from a transaction's method carries that transaction's own message:
transactions running at the same time on one `Database` never read each other's.
`Transaction` is not `Send`: it stays on the thread that began it.

`Database::interrupt` stops the statements of every transaction; an `Interrupter` stops the
statement of its transaction and no other's. It borrows the transaction, so it cannot outlive
it; it is `Copy`, `Send` and `Sync`, for a thread of a `std::thread::scope` around the
statement. The statement ends with `DB_ERR_INTERRUPTED` and the transaction stays open. An
interrupt that finds the transaction running nothing stays, and stops its next statement.

```rust
let tx = db.begin(false)?;
let stop = tx.interrupter();
std::thread::scope(|scope| {
    scope.spawn(move || { std::thread::sleep(std::time::Duration::from_millis(50)); stop.interrupt() });   // ()
    tx.query_as::<i64>("SELECT COUNT(*) FROM events a JOIN events b ON a.kind = b.kind JOIN events c ON c.kind = b.kind", &[])
});
// Err(Error { status: -16, name: "DB_ERR_INTERRUPTED", message: "the statement was interrupted", pos: -1 })
tx.query_as::<i64>("SELECT COUNT(*) FROM events", &[])?;        // [1000]: the transaction goes on
```

```rust
let tx = db.begin(true)?;
tx.execute(r#"PUT users:c1 {"name":"C1"};"#, &[])?;             // ()
tx.query("SELECT COUNT(*) AS n FROM users", &[])?;              // [{"n":4}]  sees its own write
tx.get("users:c1")?;                                            // Some({"id":"c1","name":"C1"})
tx.query_as::<String>("SELECT name FROM users WHERE id = ?", &["c1".into()])?;   // ["C1"]
tx.get_as::<User>("users:c1")?;                                 // Some(User { id: "c1", name: "C1", age: None })
tx.commit()?;                                                   // ()
```

## Statement

Returned by `prepare()` on a `Database` or a `Transaction`: the text is parsed once and run as
often as needed. It borrows what prepared it, so the compiler keeps a transaction's statement
from outliving the transaction (and from being used after `commit`); it is finalized when
dropped. Like a `Transaction`, it stays on the thread that prepared it.

| Method | Returns | Notes |
| --- | --- | --- |
| `query(params)` | `Result<Vec<Row>>` | one run, `?` bound to `params` in order; the rows as `Database::query` returns them |
| `query_as::<T>(params)` | `Result<Vec<T>>` | one run, each row as a `T` ([FromRow](#fromrow)) |
| `get(params)` | `Result<Option<Row>>` | one run, its first row or `None`; the rows after it are not read |
| `get_as::<T>(params)` | `Result<Option<T>>` | the same as a `T`: a record by its id, a count, the id an `INSERT` made |
| `rows(params)` | `Result<Rows>` | begins a run whose rows are read one by one where the engine holds them ([Rows](#rows)): nothing is collected |
| `query_json(params)` | `Result<String>` | one run, the rows as the text of one JSON array |
| `execute(params)` | `Result<()>` | one run, rows discarded |
| `run_many(params_json)` | `Result<String>` | one run per parameter list, in one call; the rows of every run in one JSON array |
| `execute_many(values, columns)` | `Result<u64>` | one run per row of `columns` values and no rows back: how many records the runs wrote. The engine reads each value where it lies in `values`, with no JSON of the batch |
| `set_label(label)` / `set_principal(principal)` | `Result<()>` | the label / principal this statement runs and reads its rows as, over its transaction's or handle's: `Some("")` none (the system), `None` theirs again. The transaction's own are left as they are |

A statement remembers the column names of its rows from one run to the next, so a run that
returns one row allocates the row's values and nothing for its names. But for `rows`, its rows
are read before the call returns. While its rows are being read (by a `FromRow` or `FromValue`
of yours, or through a `Rows` that has not reached its end) the statement runs nothing else:
a run gets `DB_ERR_INVALID_ARG` (`the statement is in use: its rows are being read`).

`run_many` takes the text of a JSON array of arrays, one array of values per run: a number,
text, `true`, `false` and `null` are bound as they are, an object or an array as a document
(as `Value::Json`). Each list must hold one value per placeholder. A batch that writes on a
statement of a `Database` is one transaction, committed once: a run that fails ends the call
with its error and nothing of the batch is kept. On a statement of a transaction the runs
before the failing one stay in that transaction, and are undone with it when it is rolled back.

```rust
ins.run_many(r#"[[{"total":70}],[]]"#)               // nothing of the batch is kept
// Err(Error { status: -3, name: "DB_ERR_INVALID_ARG", message: "parameter list 2 is not an array of the statement's 1 values", pos: -1 })
ins.run_many(r#"[[{"total":70}]]"#)?;                // "[{\"id\":107}]"
let by_total = db.prepare("SELECT id, total FROM bills WHERE total >= ? ORDER BY id")?;
by_total.query(&[50.into()])?;                       // [{"id":105,"total":50}, {"id":106,"total":60}, {"id":107,"total":70}]
by_total.query_as::<(i64, f64)>(&[60.into()])?;      // [(106, 60.0), (107, 70.0)]
by_total.get(&[60.into()])?;                         // Some({"id":106,"total":60})
by_total.get_as::<i64>(&[60.into()])?;               // Some(106)
by_total.get_as::<i64>(&[99.into()])?;               // None
by_total.query_json(&[70.into()])?;                  // "[{\"id\":107,\"total\":70}]"
by_total.run_many("[[60],[70]]")?;                   // "[{\"id\":106,\"total\":60},{\"id\":107,\"total\":70},{\"id\":107,\"total\":70}]"

let tx = db.begin(true)?;
let put = tx.prepare("PUT bills ?")?;
put.run_many(r#"[[{"total":1}],[{"total":2}]]"#)?;   // "[{\"id\":108},{\"id\":109}]"
drop(put);
tx.rollback()?;                                      // ()
db.query("SELECT COUNT(*) AS n FROM bills", &[])?;   // [{"n":9}]
```

`execute_many` is the batch for a caller that needs no rows back: `values` holds the rows one
after another, `columns` values each (at most one per placeholder), and the result is how many
records the runs wrote: one for each `INSERT`, `PUT` and `DELETE` by key, what an `UPDATE` or
`DELETE FROM` affected. Nothing is copied or turned into JSON; `Value::Bytes` is stored as
those bytes. Write the statement with a field list, so each value is one field
([INSERT with a field list](../../query-language.md#insert-into-collection-field--values--));
a field given `Value::Null` is left out. The batch is one transaction as `run_many`'s is: a
run that fails ends the call with its error and nothing of the batch is kept, and on a
statement of a transaction the runs before the failing one stay in that transaction.

```rust
db.execute("CREATE COLLECTION things ID INTEGER (kind TEXT NOT NULL);", &[])?;   // ()
let put = db.prepare("INSERT INTO things (id, kind, hp, blob) VALUES (?, ?, ?, ?)")?;
let rows = [
    Value::Int(1), Value::Text("door"), Value::Float(10.5), Value::Bytes(&[1, 2]),
    Value::Int(2), Value::Text("key"), Value::Null, Value::Null,
];
put.execute_many(&rows, 4)?;                         // 2
put.execute_many(&[Value::Int(3), Value::Text("wolf"), Value::Int(4), Value::Null], 2)
// Err(Error { status: -18, name: "DB_ERR_CONSTRAINT", message: "constraint: things.kind must not be null", pos: 0 })
db.query("SELECT * FROM things ORDER BY id", &[])?;  // things:3 is not kept
// [{"id":1,"blob":"0102","hp":10.5,"kind":"door"}, {"id":2,"kind":"key"}]
let hit = db.prepare("UPDATE things SET hp = ? WHERE kind = ?")?;
hit.execute_many(&[Value::Int(9), Value::Text("door"), Value::Int(9), Value::Text("nothing")], 2)?;   // 1
put.execute_many(&[Value::Int(9)], 2)
// Err(Error { status: -3, name: "DB_ERR_INVALID_ARG", message: "execute_many: the values are not whole rows of `columns` values", pos: -1 })
```

A batch on a `Database` commits once. Prepare on a `Transaction` to commit several
batches and other writes together ([example 5](examples.md#5-bulk-loading-and-consistent-reads)).

## Rows

`Statement::rows(params)` begins a run and returns a `Rows`: the rows read one by one where the
engine holds them. Use this iterator to process one row at a time without collecting a vector of rows.

`rows.next()` moves to the next row and returns `Result<Option<RowRef>>`: `Some(row)`, and
`None` after the last one, as often as it is asked. The row borrows the `Rows`, and so does
the text and the bytes read from it: the compiler lets them go before the next `next()`. The
run ends at its last row, at an error, or when the `Rows` is dropped; the statement can run
again then.

| Method of `RowRef` | Returns | Notes |
| --- | --- | --- |
| `get::<T>(column)` | `Result<T>` | the value as a `T` ([FromValue](#fromvalue)), by name or position, by the rules of `Row::get`; a `String` is a copy |
| `text(column)` | `Result<&str>` | the text of a column, the engine's own until the rows move on. An error for a column that holds anything else, `NULL` included (`is_null` tells; `get::<Option<String>>` reads either) |
| `bytes(column)` | `Result<&[u8]>` | the bytes of a column that holds bytes, lent as `text` is |
| `is_null(column)` | `bool` | the column is `NULL`, or the row does not have it |
| `len()` / `is_empty()` | `usize` / `bool` | the number of columns |
| `columns()` | `&[String]` | the column names, in the row's order: the same in every row of a statement that lists its columns, each record's own with `SELECT *` |
| `to_row()` | `Result<Row>` | the row copied into a [`Row`](#row) |

```rust
db.execute(r#"PUT animals:r01 {"name":"R01","kind":"dog","age":7}; PUT animals:t01 {"name":"T01","kind":"cat"}; PUT animals:z02 {"name":"Z0ë","kind":"cat","age":3};"#, &[])?;   // ()
let by_kind = db.prepare("SELECT id, name, age FROM animals WHERE kind = ? ORDER BY id")?;
let mut rows = by_kind.rows(&["cat".into()])?;
let mut seen = Vec::new();
while let Some(row) = rows.next()? {
    let name: &str = row.text("name")?;          // "T01", then "Z0ë": lent until the next row
    let age: Option<i64> = row.get(2)?;          // None, then Some(3)
    seen.push(format!("{name} {age:?}"));
}
seen;                                            // ["T01 None", "Z0ë Some(3)"]
rows.next()?.is_none();                          // true: the end, as often as asked
by_kind.query_as::<String>(&["dog".into()])?;    // ["r01"]: the statement runs again
drop(rows);

let mut rows = by_kind.rows(&["dog".into()])?;
let row = rows.next()?.unwrap();
row.get::<i64>("age")?;                          // 7
row.get::<String>(1)?;                           // "R01"
row.text(0)?;                                    // "r01"
row.text("age")
// Err(Error { status: -3, name: "DB_ERR_INVALID_ARG", message: "column age holds 7, not text", pos: -1 })
row.text("nick")
// Err(Error { status: -3, name: "DB_ERR_INVALID_ARG", message: "the row has no column nick (it has: id, name, age)", pos: -1 })
row.is_null("age");                              // false
row.is_null("nick");                             // true
row.len();                                       // 3
row.is_empty();                                  // false
row.columns();                                   // ["id", "name", "age"]
row.to_row()?;                                   // {"id":"r01","name":"R01","age":7}
by_kind.query(&["cat".into()])                   // its rows are not read to their end yet
// Err(Error { status: -3, name: "DB_ERR_INVALID_ARG", message: "the statement is in use: its rows are being read", pos: -1 })
rows.next()?.is_none();                          // true
drop(rows);

let blob = db.prepare("SELECT ? AS b FROM animals WHERE id = 'r01'")?;
blob.rows(&[Value::Bytes(&[1, 2])])?.next()?.unwrap().bytes("b")?;   // [1, 2]
blob.rows(&[Value::Int(1)])?.next()?.unwrap().bytes("b")
// Err(Error { status: -3, name: "DB_ERR_INVALID_ARG", message: "column b holds 1, not bytes", pos: -1 })
```

A `Rows` of a transaction's statement reads inside the transaction; like the statement, it
stays on its thread and cannot outlive what it borrows.

## Row

`ColumnIndex` is the sealed trait for selecting a column by zero-based position
(`usize`) or name (`&str`). Use either form with `get`, `is_null` and indexing.
An explicit projection keeps positions stable across documents.

One row of a result: its values by column name or position, each as what the record holds.
`query` returns a `Vec<Row>` and `get` an `Option<Row>`. Rows with the same columns share one
list of names, so a row costs its values. A `Row` is `Clone`, `PartialEq`, `Send` and `Sync`,
and `{}` and `{:?}` print it as the JSON of one object.

| Method | Returns | Notes |
| --- | --- | --- |
| `get::<T>(column)` | `Result<T>` | the value as a `T` ([FromValue](#fromvalue)), by name (`"age"`) or position (`0`). `NULL`, or a column the row does not have, is `None` for an `Option<T>` and an error for any other type; so is a value that does not fit |
| `row[column]` | `&Cell` | the value as the row holds it; panics when the row has no such column |
| `is_null(column)` | `bool` | the column is `NULL`, or the row does not have it |
| `len()` / `is_empty()` | `usize` / `bool` | the number of columns |
| `columns()` | `&[String]` | the column names, in the row's order |
| `iter()` | an iterator of `(&str, &Cell)` | the columns in order, each with its name |
| `to_json()` | `String` | the row as the text of one JSON object, as `query_json` writes it |

| `Cell` | Holds |
| --- | --- |
| `Null` | `NULL`: a JSON `null`, a field the record does not have |
| `Bool(bool)` | `true` or `false` |
| `Int(i64)` | a whole number, and the id of an `ID INTEGER` record |
| `UInt(u64)` | a whole number past `i64::MAX`; one that fits an `i64` is always `Int` |
| `Float(f64)` | a number with a fraction or an exponent |
| `Text(String)` | text, and the id of a UUID or `ID STRING` record |
| `Bytes(Vec<u8>)` | bytes: a record stored as bytes, a `Value::Bytes` parameter selected |
| `Json(String)` | an object or an array, as JSON text |

```rust
db.put("users:e03", r#"{"name":"E03","age":41,"score":9.5,"tags":["a","b"],"nick":null}"#)?;   // ()
let rows = db.query("SELECT id, name, age, score, tags, nick FROM users WHERE id = ?", &["e03".into()])?;
// [{"id":"e03","name":"E03","age":41,"score":9.5,"tags":["a","b"],"nick":null}]
let row = &rows[0];
row.get::<String>("name")?;             // "E03"
row.get::<i64>("age")?;                 // 41
row.get::<u8>(2)?;                      // 41  (by position)
row.get::<f64>("age")?;                 // 41.0
row.get::<f64>("score")?;               // 9.5
row.get::<Option<String>>("nick")?;     // None
row.get::<Option<String>>("email")?;    // None: the row has no such column
row.get::<Option<String>>("name")?;     // Some("E03")
row.get::<Cell>("tags")?;               // Json("[\"a\",\"b\"]")
row.get::<i64>("score")
// Err(Error { status: -3, name: "DB_ERR_INVALID_ARG", message: "column score holds 9.5, not a whole number that fits i64", pos: -1 })
row.get::<u8>("name")
// Err(Error { status: -3, name: "DB_ERR_INVALID_ARG", message: "column name holds text, not a whole number that fits u8", pos: -1 })
row.get::<String>("nick")
// Err(Error { status: -3, name: "DB_ERR_INVALID_ARG", message: "column nick holds NULL, not text", pos: -1 })
row.get::<String>("email")
// Err(Error { status: -3, name: "DB_ERR_INVALID_ARG", message: "the row has no column email (it has: id, name, age, score, tags, nick)", pos: -1 })
row["age"]                // Int(41)
row[0]                    // Text("e03")
row.is_null("nick")       // true
row.is_null("email")      // true
row.len()                 // 6
row.columns()             // ["id", "name", "age", "score", "tags", "nick"]
row.iter().map(|(name, cell)| format!("{name}: {cell:?}")).collect::<Vec<_>>()
// ["id: Text(\"e03\")", "name: Text(\"E03\")", "age: Int(41)", "score: Float(9.5)", "tags: Json(\"[\\\"a\\\",\\\"b\\\"]\")", "nick: Null"]
row.to_json()             // "{\"id\":\"e03\",\"name\":\"E03\",\"age\":41,\"score\":9.5,\"tags\":[\"a\",\"b\"],\"nick\":null}"
```

Selected columns keep the order of the select list; a document's own fields (from `get`, `GET`
or `*`) come in order of their names, so `SELECT *` gives each record its own columns:

```rust
db.execute(r#"PUT pets:1 {"name":"R01","legs":4}; PUT pets:2 {"name":"T00002","wings":2};"#, &[])?;   // ()
let pets = db.query("SELECT * FROM pets ORDER BY id", &[])?;
// [{"id":"1","legs":4,"name":"R01"}, {"id":"2","name":"T00002","wings":2}]
pets[0].columns()                         // ["id", "legs", "name"]
pets[1].columns()                         // ["id", "name", "wings"]
pets[1].get::<Option<i64>>("legs")?;      // None
db.query_as::<(String, Option<i64>)>("SELECT name, legs FROM pets ORDER BY id", &[])?;
// [("R01", Some(4)), ("T00002", None)]
```

The `id` column is the record's own id (`"m00001"`, `100`), never the address; `collection` is
a column on request. A `&Cell` converts into a `Value`, so what one row holds binds as a
parameter of the next statement:

```rust
let owner = &pets[0]["name"];                                                    // Text("R01")
db.query("SELECT id FROM pets WHERE name = ?", &[owner.into()])?;                // [{"id":"1"}]
```

## FromRow

What `query_as` and `get_as` make of a row: a `T` that is `FromRow`.

| `T` | Filled from |
| --- | --- |
| a struct named in `edbe::from_row!(Type { field, ... })` | the columns with its fields' names, whatever their order; a field `r#type` reads the column `type` |
| a tuple of up to 8 values | the columns in order |
| one value: `i64`, `String`, `Option<f64>`, `Cell`, any [FromValue](#fromvalue) | the first column |
| `HashMap<String, Cell>` | every column, by name |
| `Row` | every column: what `query` returns |

The rules are the same for a struct's field, a tuple's member and `Row::get`:

- A column with no field is skipped, and so are the columns past a tuple's last member.
- A column that is `NULL`, or that the row does not have, is `None` for an `Option<T>` and an
  error for any other type: write `Option<T>` for what a record may lack.
- A value that does not fit is an error that names the column and what it holds: text for a
  number, `1.5` for an `i32`, a number past the type's range.
- A whole number goes into every integer type that holds it, and into `f32` and `f64`. A
  number with a fraction goes into `f32` and `f64` only.
- The `id` column is a number in an `ID INTEGER` collection and text in every other: an
  integer field there, a `String` here.
- An object or an array is a `Cell` (`Cell::Json`, its JSON text), or a
  [FromValue](#fromvalue) of yours that reads the text.

```rust
#[derive(Debug)]
struct Bill { id: i64, total: f64, r#type: Option<String> }
edbe::from_row!(Bill { id, total, r#type });

db.execute("UPDATE bills SET type = 'big' WHERE total >= 60;", &[])?;                // ()
db.query_as::<Bill>("SELECT * FROM bills WHERE total >= ? ORDER BY id", &[50.into()])?;
// [Bill { id: 105, total: 50.0, type: None }, Bill { id: 106, total: 60.0, type: Some("big") }, Bill { id: 107, total: 70.0, type: Some("big") }]
db.get_as::<Bill>("bills:106")?;                 // Some(Bill { id: 106, total: 60.0, type: Some("big") })
db.query_as::<(i64, u8)>("SELECT id, total FROM bills WHERE id = ?", &[107.into()])?;   // [(107, 70)]
db.query_as::<Bill>("SELECT id, type FROM bills WHERE id = ?", &[107.into()])
// Err(Error { status: -3, name: "DB_ERR_INVALID_ARG", message: "the row has no column total (it has: id, type)", pos: -1 })
db.query_as::<Bill>("SELECT * FROM users WHERE id = ?", &["e03".into()])
// Err(Error { status: -3, name: "DB_ERR_INVALID_ARG", message: "column id holds text, not a whole number that fits i64", pos: -1 })
db.query_as::<(i64, u8)>("SELECT id, total * 10 FROM bills WHERE id = ?", &[107.into()])
// Err(Error { status: -3, name: "DB_ERR_INVALID_ARG", message: "column total * 10 holds 700, not a whole number that fits u8", pos: -1 })
db.query_as::<std::collections::HashMap<String, Cell>>("SELECT id, total FROM bills WHERE id = ?", &[107.into()])?[0]["total"]   // Int(70)
```

`from_row!` is a `macro_rules!` macro, not a derive: the crate has no dependencies and no
attributes. What it does not cover is written as the `impl` it would write, reading the row
with `get`: another column name, a default for a missing value, a value computed from two
columns.

```rust
#[derive(Debug)]
struct Person { name: String, age: i64 }
impl FromRow for Person {
    fn from_row(row: &edbe::RowRef<'_>) -> edbe::Result<Self> {
        Ok(Person { name: row.get("name")?, age: row.get::<Option<i64>>("age")?.unwrap_or(0) })
    }
}
db.query_as::<Person>("SELECT * FROM users WHERE id IN ('dup', 'e03') ORDER BY id", &[])?;
// [Person { name: "Dup", age: 0 }, Person { name: "E03", age: 41 }]
```

A `RowRef` is the row where the engine holds it, with `get`, `is_null`, `len`, `is_empty` and
`columns` as a `Row` has them, `text` and `bytes`, which lend the engine's own, and `to_row()`,
which copies it into a `Row`: [Rows](#rows) has the table.

## FromValue

What one value of a row becomes: the `T` of `Row::get`, of a tuple's member and of a struct's
field.

| `T` | Takes |
| --- | --- |
| `i8`, `i16`, `i32`, `i64`, `isize`, `u8`, `u16`, `u32`, `u64`, `usize` | a whole number in the type's range (also one the record holds as a float, `3.0`) |
| `f64`, `f32` | any number |
| `bool` | `true` or `false` |
| `String` | text |
| `Vec<u8>` | bytes |
| `Cell` | anything, as it is |
| `Option<T>` | `None` for `NULL`, else what `T` takes |

A type of yours takes part by implementing it: `from_value` is given the value where the engine
holds it (a [`Value`](#parameters), text and bytes borrowed) and returns `None` for one that
does not fit, and `WANTED` is what the error then says was wanted.

```rust
#[derive(Debug)]
enum Plan { Free, Paid }
impl FromValue for Plan {
    const WANTED: &'static str = "a plan (free or paid)";
    fn from_value(value: Value<'_>) -> Option<Self> {
        match value {
            Value::Text("free") => Some(Plan::Free),
            Value::Text("paid") => Some(Plan::Paid),
            _ => None,
        }
    }
}
db.execute(r#"PUT accounts:1 {"plan":"paid"}; PUT accounts:2 {"plan":"gold"}; PUT accounts:3 {};"#, &[])?;   // ()
db.query_as::<(String, Plan)>("SELECT id, plan FROM accounts WHERE id = '1'", &[])?;           // [("1", Paid)]
db.query_as::<(String, Option<Plan>)>("SELECT id, plan FROM accounts WHERE id = '3'", &[])?;   // [("3", None)]
db.query_as::<(String, Plan)>("SELECT id, plan FROM accounts WHERE id = '2'", &[])
// Err(Error { status: -3, name: "DB_ERR_INVALID_ARG", message: "column plan holds text, not a plan (free or paid)", pos: -1 })
```

An object or an array reaches `from_value` as `Value::Json`, its JSON text, for the JSON
reader of your choice.

## Parameters

`params` bind to the placeholders in order: the first `?` is `params[0]`. Fewer leave the rest
`NULL`; more fail with `DB_ERR_INVALID_ARG`. A `:name` placeholder takes the next position the
first time it appears. In a script, each statement numbers its own placeholders from 1.

```rust
db.query("SELECT ? AS a, ? AS b FROM users WHERE id = 'a02'", &["only".into()])?;
// [{"a":"only","b":null}]
db.query("SELECT ? AS a FROM users WHERE id = 'a02'", &["one".into(), "two".into()])
// Err(Error { status: -3, name: "DB_ERR_INVALID_ARG", message: "more values bound than the statement has placeholders", pos: -1 })
db.query("SELECT name FROM users WHERE id = :who", &["a02".into()])?;
// [{"name":"A02"}]
```

| `Value` | `From` | Bound as |
| --- | --- | --- |
| `Null` | `None` of an `Option<T>` | `NULL` |
| `Bool(bool)` | `bool` | boolean |
| `Int(i64)` | `i32`, `i64`, `u32` | 64-bit integer; also the id of an `ID INTEGER` record (`WHERE id = ?` with `100.into()`) |
| `UInt(u64)` | `u64` | unsigned 64-bit integer |
| `Float(f64)` | `f64` | double; NaN and infinities are `NULL` |
| `Text(&str)` | `&str`, `&String` | string; also bare ids (`WHERE id = ?` with `"m00001"`), addresses (`LINK ? ->t-> ?` with `"users:m00001"`) and the start of a traversal (`FROM ?->owns`) |
| `Bytes(&[u8])` | `&[u8]` | bytes; a row holds them as `Cell::Bytes` and prints them as hexadecimal text (`b"ab"` is `"6162"`) |
| `Json(&str)` | | a JSON document as text: `PUT coll ?`, `INSERT INTO coll (doc) VALUES (?)`, vector arguments to `distance()`; text that does not parse is `DB_ERR_INVALID_ARG` |

`Some(x)` binds as `x` would, and a `&Cell` of a [row](#row) as the value it holds. A parameter
is a value, never SQL text: it cannot name a collection or a field.

```rust
db.query("SELECT ? AS n, ? AS b, ? AS t FROM users WHERE id = 'a02'", &[None::<&str>.into(), true.into(), 2.5.into()])?;
// [{"n":null,"b":true,"t":2.5}]
db.query("SELECT ? AS a, ? AS b FROM users WHERE id = 'a02'", &[Value::Float(f64::NAN), Value::Float(1.5)])?;
// [{"a":null,"b":1.5}]
db.query("SELECT ? AS big, ? AS bytes FROM users WHERE id = 'a02'", &[u64::MAX.into(), Value::Bytes(b"ab")])?;
// [{"big":18446744073709551615,"bytes":"6162"}]
```

A comparison with `id` is typed by the collection. In an `ID INTEGER` collection `WHERE id = ?`
finds record 100 with the number `100` and nothing with the text `"100"`; in a UUID or
`ID STRING` collection the id compares exactly as a string (`"m00001"` matches,
`"users:m00001"` does not).

```rust
db.query("SELECT total FROM bills WHERE id = ?", &[100.into()])?;               // [{"total":10}]
db.query("SELECT total FROM bills WHERE id = ?", &["100".into()])?;             // []
db.query("SELECT name FROM users WHERE id = ?", &["m00001".into()])?;           // [{"name":"M00001"}]
db.query("SELECT name FROM users WHERE id = ?", &["users:m00001".into()])?;     // []
```

SQL text is passed to the engine as a C string: text holding a NUL byte fails with
`DB_ERR_INVALID_ARG` before reaching it. Keys and `Text` parameters are passed with their
length and may hold one.

```rust
db.query("SELECT 1 AS a\0", &[])
// Err(Error { status: -3, name: "DB_ERR_INVALID_ARG", message: "text holds a NUL byte", pos: -1 })
db.query("SELECT ? AS a FROM users WHERE id = 'a02'", &["a\0b".into()])?;
// [{"a":"a\u0000b"}]
```

## Threads

A `Database` is `Send` and `Sync`: share it between threads (`&db` in `std::thread::scope`, or
an `Arc<Database>`), and each call runs as its own statement. A `Transaction` stays on the
thread that began it. A `Row` goes to any thread. One write transaction runs at a time; see
[transactions](transactions.md#one-writer-at-a-time). [Example 6](examples.md#6-threads) shares
one handle between threads.

## Usage guidance

- Bind data values as parameters instead of building SQL with `format!`.
- Use an explicit transaction when several changes must succeed together, and keep write
  transactions short.
- Use a read transaction when several queries must observe one snapshot.
- Read rows as the types you use them as (`query_as`, `get_as`); keep `query_json` for JSON
  that is handed on as text.
- Read a large result that is not kept row by row (`Statement::rows`): it costs the memory of
  one row.
- Run a statement many times through `prepare`, and a batch of writes through `run_many` in a
  transaction.
- Keep labels on transactions (`begin_as`), not on a `Database` that serves many users.
