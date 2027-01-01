# Transactions

**edbe 0.1.11 (Alpha)**

## Implicit: one call, one transaction

Without a transaction, every `execute`, `query`, `put`, `get` and `delete` call is its own
transaction, as are `query_as`, `get_as` and the `_json` forms. A write is durable (per the [mode](../../storage.md#durability-modes)) when the
call returns. A `query` that returns rows from a write (`PUT`, `INSERT`, `UPDATE`,
`DELETE FROM`) commits before you see the rows.

```rust
db.put("users:m00001", r#"{"name":"M00001"}"#)?;                                         // (): committed
db.query("INSERT INTO events (doc) VALUES (?)", &[Value::Json(r#"{"kind":"login"}"#)])?;
// [{"id":"01a1d6d0-971a-7000-8435-f5248c7581f9"}]: committed
```

## Explicit: several statements, one commit

`begin(true)` starts a write transaction; `commit()` ends it.

```rust
let tx = db.begin(true)?;
tx.query("INSERT INTO orders (doc) VALUES (?)", &[Value::Json(r#"{"user":"m00001","total":10}"#)])?;
// [{"id":"01a1d6d0-971a-7001-a11f-d74e35db6aed"}]
tx.query("INSERT INTO orders (doc) VALUES (?)", &[Value::Json(r#"{"user":"m00001","total":25}"#)])?;
// [{"id":"01a1d6d0-971a-7002-ac70-1a2aa98dba0d"}]
tx.query("SELECT SUM(total) AS t FROM orders WHERE user = ?", &["m00001".into()])?;
// [{"t":35}]
tx.query_as::<(String, f64)>("SELECT user, total FROM orders ORDER BY total", &[])?;
// [("m00001", 10.0), ("m00001", 25.0)]
tx.commit()?;   // ()
```

A transaction dropped without `commit()` is rolled back. So the safe form is a function that
ends with `commit()`: any `?` before it returns the error and drops the transaction, which
undoes every write it made.

```rust
fn add_pair(db: &Database, a: &str, b: &str) -> edbe::Result<()> {
    let tx = db.begin(true)?;
    tx.query("INSERT INTO users (id, doc) VALUES (?, ?)", &[a.into(), Value::Json("{}")])?;
    tx.query("INSERT INTO users (id, doc) VALUES (?, ?)", &[b.into(), Value::Json("{}")])?;
    tx.commit()
}

add_pair(&db, "c1", "m00001")
// Err(Error { status: -2, name: "DB_ERR_EXISTS", message: "record users:m00001 exists already", pos: 0 })
db.get("users:c1")?;   // None: users:c1 was rolled back with the transaction
```

Inside a transaction:

- Your own writes are visible to your own reads immediately.
- Nothing is visible to other handles or processes until `commit()`.
- A failed statement does not end the transaction, and changes nothing: a refused write, a
  delete that a reference holds back and a multi-row `UPDATE` that fails on one record all
  leave the data as it was. You decide: handle the error and continue, or return it.
- `rollback()` discards every write, and any ids generated from an `ID INTEGER` counter are
  handed out again next time. UUIDs are never reused.
- `commit()` and `rollback()` consume the transaction; the compiler refuses any later use.
- A `Transaction` is not `Send`: it stays on the thread that began it.

```rust
db.execute("CREATE COLLECTION invoices ID INTEGER START 7;", &[])?;                        // ()
let tx = db.begin(true)?;
tx.query("INSERT INTO invoices (doc) VALUES (?)", &[Value::Json(r#"{"total":1}"#)])?;     // [{"id":7}]
tx.rollback()?;                                                                            // ()
db.query("INSERT INTO invoices (doc) VALUES (?)", &[Value::Json(r#"{"total":2}"#)])?;     // [{"id":7}]
```

## SQL-level transactions

The same in SQL, for scripts:

```rust
db.execute("BEGIN; PUT a:1 {}; PUT b:1 {}; COMMIT;", &[])?;                                // ()
db.execute("BEGIN;", &[])?;                                                                // ()
db.query("INSERT INTO invoices (doc) VALUES (?)", &[Value::Json(r#"{"total":3}"#)])?;     // [{"id":8}]
db.get("invoices:8")?;                                                                     // Some({"id":8,"total":3})
db.execute("ROLLBACK;", &[])?;                                                             // ()
db.get("invoices:8")?;                                                                     // None
```

A `BEGIN` left open on a handle holds it: every later call on that `Database`, `get`, `put`
and `delete` included and from any thread, runs inside it until `COMMIT` or `ROLLBACK`, and
`begin()` on the same handle waits for it as for any other writer, then fails with
`DB_ERR_BUSY` after the busy timeout (5 s by default). Prefer `begin()` in Rust code; keep
`BEGIN ... COMMIT` within one `execute`.

## Read transactions and snapshots

`begin(false)` pins a snapshot: every query inside sees the database as it was at `begin`,
however many commits are made meanwhile, on this handle or any other. Writes inside it fail
with `DB_ERR_READONLY`. End it with `rollback()`, `commit()` or by dropping it; they are
equivalent for a read transaction.

```rust
let r = db.begin(false)?;
r.query("SELECT COUNT(*) AS n FROM orders", &[])?;                                          // [{"n":2}]
db.query("INSERT INTO orders (doc) VALUES (?)", &[Value::Json(r#"{"user":"a02","total":5}"#)])?;
// [{"id":"01a1d6d0-aaad-7000-95b2-2f8493839504"}]
r.query("SELECT COUNT(*) AS n FROM orders", &[])?;                                          // [{"n":2}]  still the snapshot
r.put("orders:x", "{}")
// Err(Error { status: -9, name: "DB_ERR_READONLY", message: "write statement in a read transaction", pos: 0 })
r.rollback()?;                                                                              // ()
db.query("SELECT COUNT(*) AS n FROM orders", &[])?;                                         // [{"n":3}]
```

## One writer at a time

Within a process and across processes, one write transaction runs at a time; the others wait
up to the busy timeout, 5 s unless `Options::busy_timeout_ms` says otherwise, and then fail
with `DB_ERR_BUSY`. Readers never wait and never block a writer. With a write transaction open
on one handle, other handles on the same file, `db2` opened with the defaults and `quick` with
`busy_timeout_ms: 100`:

```rust
db2.begin(true).map(|_| ())    // after 5 s: Err(Error { status: -8, name: "DB_ERR_BUSY", message: "the database is busy: another writer held it past the busy timeout", pos: -1 })
db2.put("x:1", "{}")           // after 5 s: Err(Error { status: -8, name: "DB_ERR_BUSY", message: "the database is busy: another writer held it past the busy timeout", pos: -1 })
quick.put("x:1", "{}")         // after 100 ms: Err(Error { status: -8, name: "DB_ERR_BUSY", message: "the database is busy: another writer held it past the busy timeout", pos: -1 })
```

The engine gives this error no message of its own; the text is the crate's.

Design for this:

- Keep write transactions short: compute first, write last.
- Write bulk loads in batches of about a thousand rows, each one `run_many` or
  `execute_many` call: a batch is one transaction, so one commit per batch instead of one
  per row ([example 5](examples.md#5-bulk-loading-and-consistent-reads)).
- Do slow reporting in read transactions, which hold no lock.

## Labels and principals inside transactions

A transaction is where a label and a principal belong: `begin_as` begins one with them, and
they apply to that transaction only. The handle has no label again once the transaction ends,
which is the usual pattern for a server handling many users on one `Database`.

```rust
db.execute("GRANT SELECT ON orders TO app WHERE user = @principal.id;", &[])?;   // ()
let tx = db.begin_as(false, Some("app"), Some("users:m00001"))?;
tx.query("SELECT total FROM orders ORDER BY total", &[])?;                   // [{"total":10}, {"total":25}]
tx.query_as::<i64>("SELECT total FROM orders ORDER BY total", &[])?;         // [10, 25]
tx.commit()?;                                                                // ()
db.query("SELECT COUNT(*) AS n FROM orders", &[])?;                          // [{"n":3}]
```

A transaction begun with `begin` takes them with `set_label` and `set_principal`:

```rust
let tx = db.begin(false)?;
tx.set_label("app")?;                                                        // ()
tx.set_principal("users:a02")?;                                              // ()
tx.query("SELECT total FROM orders ORDER BY total", &[])?;                   // [{"total":5}]
```

`Database::set_label` restricts the handle itself, for every thread, until it is set again
([labels and principals](api.md#set_labellabel-set_principalprincipal)).

## Prepared statements in a transaction

A statement prepared on a transaction runs inside it; the compiler keeps it from outliving
the transaction.

```rust
let tx = db.begin(true)?;
let ins = tx.prepare("INSERT INTO orders (doc) VALUES (?)")?;
ins.run_many(r#"[[{"user":"c1","total":3}],[{"user":"c1","total":4}]]"#)?;
// "[{\"id\":\"01a1d6e8-8872-7000-952c-78b872835383\"},{\"id\":\"01a1d6e8-8872-7001-88ac-4ac32d0e0694\"}]"
tx.query("SELECT SUM(total) AS t FROM orders WHERE user = ?", &["c1".into()])?;   // [{"t":7}]
let sum = tx.prepare("SELECT SUM(total) FROM orders WHERE user = ?")?;
sum.get_as::<i64>(&["c1".into()])?;                                          // Some(7)
sum.get_as::<Option<i64>>(&["nobody".into()])?;                              // Some(None): one row, its sum NULL
drop(sum);
drop(ins);
tx.commit()?;                                                                // ()
```

## Threads and async

There is no async API. Share one `Database` between threads and begin each transaction on the
thread that uses it ([example 6](examples.md#6-threads)); under an async runtime, run the calls
on a thread that may block, such as the runtime's blocking pool.
