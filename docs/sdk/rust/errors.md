# Errors

**edbe 0.1.9 (Alpha)**

Every call returns `edbe::Result<T>`, and every failure is an `edbe::Error`:

| Field | Type | Example |
| --- | --- | --- |
| `name` | `String` | `"DB_ERR_NOT_FOUND"` |
| `status` | `i32` | `-1` (the engine's negative status) |
| `message` | `String` | `"no record users:x"`; when the engine gives none, a short one from the crate (`"the database is busy: another writer held it past the busy timeout"`) |
| `pos` | `i32` | the byte offset in the statement text the engine noted: where a syntax error is, or where the failing statement of a script starts; `-1` when none |

`e.kind()` gives the status as an `edbe::Status`, the enum of every code in `edbe.h`
(`Status::NotFound`, `Status::Busy`, ...; `Status::Busy as i32` is `-8`, `Status::from_code(-8)`
is `Some(Status::Busy)`, `Status::Busy.name()` is `"DB_ERR_BUSY"`). Its `Display` form is
`"<STATUS>: <message>"`. It implements `std::error::Error`, so `?` turns it into a
`Box<dyn std::error::Error>` too.

```rust
use edbe::{Database, Status, Value};

db.execute("CREATE COLLECTION countries ID STRING;", &[])?;   // ()
let e = db.query("INSERT INTO countries (doc) VALUES (?)", &[Value::Json(r#"{"n":1}"#)]).unwrap_err();
e.name          // "DB_ERR_INVALID_ARG"
e.status        // -3
e.kind()        // Status::InvalidArg
e.message       // "collection countries has ID STRING: the id must be supplied"
e.pos           // 0
e.to_string()   // "DB_ERR_INVALID_ARG: collection countries has ID STRING: the id must be supplied"
e               // Error { status: -3, name: "DB_ERR_INVALID_ARG", message: "collection countries has ID STRING: the id must be supplied", pos: 0 }
```

Match on `kind()` (or `name` / `status`), not on the message text; messages are for people.

## Statuses

| `name` | `status` | `Status` | When |
| --- | --- | --- | --- |
| `DB_ERR_NOT_FOUND` | -1 | `NotFound` | `delete` or a `DELETE collection:id` statement of an absent record (`no record users:x`); `LINK` with an absent record, `UNLINK` of an absent edge, `DROP INDEX` of an absent index |
| `DB_ERR_EXISTS` | -2 | `Exists` | `INSERT` with an id that already exists; `CREATE COLLECTION` or `CREATE INDEX` of an existing name |
| `DB_ERR_INVALID_ARG` | -3 | `InvalidArg` | malformed address, wrong id kind (non-decimal id in an `ID INTEGER` collection, generated id requested for `ID STRING`), a `Json` parameter that does not parse, more parameters than placeholders, a `?` in a statement run without parameters, a `run_many` parameter list that is not an array of one value per placeholder, a subquery used as a value that returned more than one row, a `SUM` of integers past 64 bits; from this crate, a row's value that does not fit the type asked for (`column age holds text, not a whole number that fits i64`), a statement run again while its rows are being read, SQL text holding a NUL byte (`text holds a NUL byte`) or an engine library that does not match the crate |
| `DB_ERR_SYNTAX` | -4 | `Syntax` | the SQL did not parse, or is past a limit of the language: an expression nested more than 1,000 levels, more than 64 sources in one query's join, more than 256 in a statement, queries nested more than 64 deep |
| `DB_ERR_SCHEMA` | -5 | `Schema` | a statement names a collection that does not exist (`unknown collection: nosuch`) |
| `DB_ERR_NO_INDEX` | -6 | `NoIndex` | a join on a field without an index, over a collection too large to index in memory for one statement; create the index the message names |
| `DB_ERR_CONFLICT` | -7 | `Conflict` | a unique index violation |
| `DB_ERR_BUSY` | -8 | `Busy` | another writer kept the file past the busy timeout (5 s by default, `Options::busy_timeout_ms`); an open refused by a handle opened `exclusive` elsewhere |
| `DB_ERR_READONLY` | -9 | `ReadOnly` | a write in a read transaction or on a handle opened `read_only` |
| `DB_ERR_IO` | -10 | `Io` | the operating system refused a read or a write of the file; from an open, the message says which file and why (`cannot create /data/none/app.edbe: No such file or directory`) |
| `DB_ERR_CORRUPT` | -11 | `Corrupt` | the file failed validation; from `Database::check`, the `message` is the report that lists the problems |
| `DB_ERR_VERSION` | -12 | `Version` | the file was written by an incompatible engine version |
| `DB_ERR_NOMEM` | -13 | `NoMem` | allocation failed |
| `DB_ERR_LIMIT` | -14 | `Limit` | a document over the size limit (`Options::max_document_bytes`), a value inside more than 128 containers, a query over the memory limit, a statement over 1 MiB, a delete that cascades past 64 levels or a million records, an exhausted `ID INTEGER` counter (the next generated id would pass 2^53 - 1) |
| `DB_ERR_TX_STATE` | -15 | `TxState` | `COMMIT` with no transaction open (`no transaction open`), or after a failure that left the transaction unusable: roll it back |
| `DB_ERR_INTERRUPTED` | -16 | `Interrupted` | a statement stopped by `Database::interrupt` or a transaction's `Interrupter`; the transaction stays open |
| `DB_ERR_DENIED` | -17 | `Denied` | the label lacks the privilege, a policy rejected the row, or a system-only statement (`GRANT`, `SET LABEL`, schema changes) ran under a label |
| `DB_ERR_CONSTRAINT` | -18 | `Constraint` | a collection's declared field rule refused the document (type, `NOT NULL`, `CHECK`, `STRICT`); a `REF` field names a record that does not exist; a delete that a reference holds back; an `ALTER COLLECTION` that existing records break. The message names the collection, field and rule |
| `DB_ERR_INTERNAL` | -99 | `Internal` | an engine bug: please report it with the statement. `kind()` also reads a code this crate does not know (from a newer engine) as `Internal`; `status` keeps its number |

`Status` also has the success codes `Ok` (0), `Row` (1) and `Done` (2), which no `Error`
carries.

## Patterns

**Optional record**: `get` returns `Ok(None)` rather than an error, so "does it exist" needs
no error handling.

**A value that does not fit**: `query_as`, `get_as` and `Row::get` return `DB_ERR_INVALID_ARG`
when a column does not hold what the type asks for, naming the column and what it holds; `pos`
is `-1`, since nothing is wrong with the statement. An `Option<T>` takes a `NULL` or a missing
column as `None`, so only a value of another kind is an error for it.

```rust
db.put("countries:no", r#"{"name":"Norway","population":"5.6 million"}"#)?;                // ()
db.query_as::<(String, i64)>("SELECT name, population FROM countries", &[])
// Err(Error { status: -3, name: "DB_ERR_INVALID_ARG", message: "column population holds text, not a whole number that fits i64", pos: -1 })
db.query_as::<(String, i64)>("SELECT name, area FROM countries", &[])
// Err(Error { status: -3, name: "DB_ERR_INVALID_ARG", message: "column area holds NULL, not a whole number that fits i64", pos: -1 })
db.query_as::<(String, Option<i64>)>("SELECT name, area FROM countries", &[])?;            // [("Norway", None)]
db.query("SELECT name, population FROM countries", &[])?[0].get::<Option<i64>>("population")
// Err(Error { status: -3, name: "DB_ERR_INVALID_ARG", message: "column population holds text, not a whole number that fits i64", pos: -1 })
```

**Insert-or-ignore** (`INSERT` takes the bare id, not the address):

```rust
match db.query("INSERT INTO users (id, doc) VALUES (?, ?)", &["morgan".into(), Value::Json(r#"{"name":"Morgan"}"#)]) {
    Ok(_) => {}
    Err(e) if e.kind() == Status::Exists => {}   // e.to_string(): "DB_ERR_EXISTS: record users:morgan exists already"
    Err(e) => return Err(e),
}
```

**Unique constraint as a business rule**:

```rust
db.execute("CREATE UNIQUE INDEX ux_email ON users(email);", &[])?;   // ()

/// The new user's id, or None when the email is taken.
fn register(db: &Database, doc: &str) -> edbe::Result<Option<String>> {
    match db.query_as::<String>("INSERT INTO users (doc) VALUES (?)", &[Value::Json(doc)]) {
        Ok(ids) => Ok(ids.into_iter().next()),
        Err(e) if e.kind() == Status::Conflict => Ok(None),   // e.to_string(): "DB_ERR_CONFLICT: unique index violation: ux_email"
        Err(e) => Err(e),
    }
}

register(&db, r#"{"email":"morgan@example.com"}"#)?;   // Some("01a1d6d5-30bb-7000-bc90-abccf447103c")
register(&db, r#"{"email":"morgan@example.com"}"#)?;   // None
```

**A reference as a business rule**: a write that names a missing record, and a delete of a
record that is still in use, both fail with `DB_ERR_CONSTRAINT` and change nothing.

```rust
db.execute("CREATE COLLECTION tags ID STRING; CREATE COLLECTION posts ID INTEGER (tag REF tags);", &[])?;   // ()
db.put("tags:howto", r#"{"label":"How-to"}"#)?;                                                          // ()
db.query("INSERT INTO posts (doc) VALUES (?)", &[Value::Json(r#"{"tag":"howto"}"#)])?;                  // [{"id":1}]
db.delete("tags:howto")
// Err(Error { status: -18, name: "DB_ERR_CONSTRAINT", message: "constraint: tags record howto is referenced by posts:1 (tag)", pos: 0 })
db.query("INSERT INTO posts (doc) VALUES (?)", &[Value::Json(r#"{"tag":"none"}"#)])
// Err(Error { status: -18, name: "DB_ERR_CONSTRAINT", message: "constraint: posts.tag references tags:none, which does not exist", pos: 0 })
```

**Retry on a busy writer** (another writer holds the file longer than the timeout; a shorter
`Options::busy_timeout_ms` hands the wait to code like this):

```rust
use std::time::Duration;

fn with_retry<T>(mut f: impl FnMut() -> edbe::Result<T>) -> edbe::Result<T> {
    let mut attempt = 0;
    loop {
        match f() {
            Err(e) if e.kind() == Status::Busy && attempt < 2 => {
                attempt += 1;
                std::thread::sleep(Duration::from_millis(50 * attempt));
            }
            other => return other,
        }
    }
}

with_retry(|| db.put("users:ana", r#"{"name":"Ana"}"#))?;   // ()
```

**Transactions and errors**: a `Transaction` dropped without `commit()` rolls back, so
returning an engine error with `?` from inside a transaction leaves nothing behind
([transactions](transactions.md#explicit-several-statements-one-commit)). A failed statement
on its own leaves the transaction open; continue or return.

**Syntax errors** say what the parser expected, and `pos` says where, as a byte offset into
the text; for another error in a script, `pos` is where the failing statement starts. A
`COMMIT` with nothing to commit is a state error:

```rust
db.execute("SELECT name FRM users", &[])
// Err(Error { status: -4, name: "DB_ERR_SYNTAX", message: "expected from", pos: 12 })
db.execute("PUT a:1 {}; DELETE a:2;", &[])
// Err(Error { status: -1, name: "DB_ERR_NOT_FOUND", message: "no record a:2", pos: 12 })
db.execute("COMMIT;", &[])
// Err(Error { status: -15, name: "DB_ERR_TX_STATE", message: "no transaction open", pos: 0 })
```
