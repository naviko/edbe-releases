# Rust SDK

**edbe 0.1.9 (Alpha)**

The `edbe` crate carries the engine for Linux (x64, ARM64) and macOS (Intel, Apple silicon)
and links it into your program. Nothing but your own Rust is compiled.

## Install

In `Cargo.toml`:

```toml
[dependencies]
edbe = { git = "https://github.com/naviko/edbe-releases", tag = "v0.1.9" }
```

Or download `edbe-rust-0.1.9.tar.gz` from the releases, unpack it, and use the folder:

```toml
[dependencies]
edbe = { path = "edbe-rust-0.1.9" }
```

Requirements: Rust 2021 edition, 64-bit Linux or macOS. The crate has no dependencies.

## Open a database

```rust
use edbe::{Database, Mode, Options, Value};

let db = Database::open("app.edbe")?;                          // file, created if missing
let mem = Database::open(":memory:")?;                         // lives only in this process
let fast = Database::open_with("app.edbe", Mode::Fast, false)?; // Default, Durable or Fast; read-only
let quick = Database::open_with_options("app.edbe", &Options { busy_timeout_ms: 1000, ..Default::default() })?;
```

The modes are described in [storage and durability](../../storage.md#durability-modes);
[`Options`](api.md#databaseopen_with_optionspath-options) has the other open options. A
`Database` may be shared between threads; it is closed when dropped.

## A first program

```rust
use edbe::{Database, Value};

fn main() -> edbe::Result<()> {
    let db = Database::open("app.edbe")?;

    // Explicit ids: the address collection:id, created or replaced.
    db.put("users:morgan", r#"{"name":"Morgan","city":"Miami","age":31}"#)?;   // ()

    // Generated ids: INSERT returns the new record's id as a row. An ID INTEGER collection
    // counts up; the default is a UUIDv7. A reference to a record stores the bare id.
    db.execute("CREATE COLLECTION projects ID INTEGER;", &[])?;   // ()
    db.query("INSERT INTO projects (doc) VALUES (?)", &[Value::Json(r#"{"name":"Docs","owner":"morgan"}"#)])?;
    // [{"id":1}]

    // Queries return their rows, each value as what the record holds; ? binds the parameters
    // in order. query_as returns each row as a type of yours, a tuple or one value.
    db.query("SELECT name, age FROM users WHERE city = ?", &["Miami".into()])?;
    // [{"name":"Morgan","age":31}]
    db.query_as::<(String, i64)>("SELECT name, age FROM users WHERE city = ?", &["Miami".into()])?;
    // [("Morgan", 31)]

    // PUT and INSERT statements return the record's id as a row.
    db.query(r#"PUT users:ana {"name":"Ana","city":"Miami"};"#, &[])?;
    // [{"id":"ana"}]

    // Relations are edges between addresses; a traversal follows them.
    db.query("LINK users:morgan ->owns-> ?", &["projects:1".into()])?;   // []
    db.query("SELECT name FROM users:morgan->owns", &[])?;
    // [{"name":"Docs"}]

    // get takes the address and returns the record as GET does, with its id; None when absent.
    db.get("projects:1")?;   // Some({"id":1,"name":"Docs","owner":"morgan"})
    db.get("projects:2")?;   // None

    // Lookups on id take the bare id, so a reference field joins directly.
    db.query("SELECT p.name FROM projects p JOIN users u ON u.id = p.owner WHERE u.id = ?", &["morgan".into()])?;
    // [{"p.name":"Docs"}]

    // Several writes, one commit. A transaction dropped without commit rolls back,
    // so a ? that returns early leaves nothing behind.
    let tx = db.begin(true)?;
    tx.query("UPDATE users SET age = age + 1 WHERE id = ?", &["morgan".into()])?;   // [{"affected":1}]
    tx.query("INSERT INTO events (doc) VALUES (?)", &[Value::Json(r#"{"kind":"birthday","user":"morgan"}"#)])?;
    // [{"id":"01a1d6d0-2324-7000-8951-cba4f8261913"}]
    tx.commit()?;   // ()

    db.get("users:morgan")?;
    // Some({"id":"morgan","age":32,"city":"Miami","name":"Morgan"})
    Ok(())
}   // db is dropped here, which closes it
```

## Records and queries

Documents go in as JSON text (`put` stores anything else as bytes). Rows come back as
[`Row`](api.md#row)s: the values of a row by column name or position, each as what the record
holds, read from the engine's own row with no JSON in between. Examples show a row as `{:?}`
prints it, the JSON of one object.

```rust
db.put("users:ada", r#"{"name":"Ada","city":"Oslo","age":36}"#)?;   // ()
db.get("users:ada")?;      // Some({"id":"ada","age":36,"city":"Oslo","name":"Ada"})
db.get("users:nobody")?;   // None

let rows = db.query("SELECT name, age FROM users WHERE city = ?", &["Oslo".into()])?;   // [{"name":"Ada","age":36}]
rows[0].get::<String>("name")?;        // "Ada"
rows[0].get::<i64>("age")?;            // 36
rows[0].get::<Option<String>>("nick")?;   // None: the row has no such column
db.query("SELECT COUNT(*) AS n FROM users WHERE age > ?", &[Value::Int(30)])?;   // [{"n":1}]

db.execute("CREATE COLLECTION invoices ID INTEGER START 100;", &[])?;   // ()
db.query("INSERT INTO invoices (doc) VALUES (?)", &[Value::Json(r#"{"total":10}"#)])?;   // [{"id":100}]
db.execute("UPDATE invoices SET total = ? WHERE id = ?", &[Value::Int(12), 100.into()])?;   // ()
db.get("invoices:100")?;   // Some({"id":100,"total":12})

db.delete("users:ada")?;   // ()
```

`query_as` and `get_as` return each row as a type you name: a struct filled by column name
(`edbe::from_row!` lists its fields), a tuple filled from the columns in order, or one value
from the first column. `query_json` and `get_json` return the engine's JSON text instead, for
a caller that hands it on.

```rust
#[derive(Debug)]
struct User { id: String, name: String, age: Option<i64> }
edbe::from_row!(User { id, name, age });

db.put("users:ada", r#"{"name":"Ada","city":"Oslo","age":36}"#)?;   // ()
db.put("users:bo", r#"{"name":"Bo","city":"Oslo"}"#)?;              // ()
db.query_as::<User>("SELECT * FROM users ORDER BY id", &[])?;
// [User { id: "ada", name: "Ada", age: Some(36) }, User { id: "bo", name: "Bo", age: None }]
db.query_as::<(String, Option<i64>)>("SELECT name, age FROM users ORDER BY id", &[])?;   // [("Ada", Some(36)), ("Bo", None)]
db.query_as::<String>("SELECT name FROM users ORDER BY id", &[])?;                       // ["Ada", "Bo"]
db.query_as::<i64>("SELECT COUNT(*) FROM users", &[])?;                                  // [2]
db.get_as::<User>("users:bo")?;                                     // Some(User { id: "bo", name: "Bo", age: None })
db.query_json("SELECT name, age FROM users ORDER BY id", &[])?;     // "[{\"name\":\"Ada\",\"age\":36},{\"name\":\"Bo\",\"age\":null}]"
```

A result too large to keep is read row by row, in the memory of one row: `rows` on a prepared
statement, each row's text lent until the next one ([Rows](api.md#rows)).

```rust
let all = db.prepare("SELECT name, age FROM users ORDER BY id")?;
let mut rows = all.rows(&[])?;
while let Some(row) = rows.next()? {
    let name: &str = row.text("name")?;          // "Ada", then "Bo"
    let age: Option<i64> = row.get("age")?;      // Some(36), then None
}
```

`?` binds `&[Value]` in order: `Null`, `Bool`, `Int`, `UInt`, `Float`, `Text`, `Bytes`, and
`Json` for a document. `bool`, integers, `f64`, `&str` and `Option` convert with `.into()`.
`execute` discards the rows; with no parameters (`&[]`) it runs a script of several statements.

A statement run many times is prepared once; `run_many` runs it for a whole batch of
parameter lists, a JSON array of arrays, in one call, and returns the rows of every run as JSON
text:

```rust
let ins = db.prepare("INSERT INTO invoices (doc) VALUES (?)")?;
ins.query(&[Value::Json(r#"{"total":20}"#)])?;              // [{"id":101}]
ins.get_as::<i64>(&[Value::Json(r#"{"total":25}"#)])?;      // Some(102): the first column of the first row
ins.run_many(r#"[[{"total":30}],[{"total":40}]]"#)?;        // "[{\"id\":103},{\"id\":104}]"
```

## Transactions

```rust
let tx = db.begin(true)?;                                  // true: a write transaction
tx.put("users:cy", r#"{"name":"Cy","city":"Oslo"}"#)?;    // ()
tx.commit()?;                                              // (); rollback() discards
```

A transaction dropped without `commit` is rolled back. It stays on the thread that began it.
`begin_as` begins one acting for an end user, under a label and a principal that the
[permissions](../../permissions.md) apply to that transaction only:

```rust
db.execute("GRANT SELECT ON users TO app WHERE id = @principal.id;", &[])?;   // ()
let tx = db.begin_as(false, Some("app"), Some("users:cy"))?;
tx.query("SELECT name FROM users", &[])?;                  // [{"name":"Cy"}]
```

## Errors

Every call returns `edbe::Result<T>`; the error is an `edbe::Error`:

```rust
let err = db.query("SELECT FROM", &[]).unwrap_err();
err.name      // "DB_ERR_SYNTAX"
err.kind()    // Status::Syntax
err.message   // "unexpected keyword"
err.pos       // 7, the byte offset in the statement
```

A value that does not fit the type asked for is an error too, naming the column and what it
holds:

```rust
db.query_as::<i64>("SELECT name FROM users", &[])
// Err(Error { status: -3, name: "DB_ERR_INVALID_ARG", message: "column name holds text, not a whole number that fits i64", pos: -1 })
```

## Version

```rust
edbe::version()       // "0.1.9"
edbe::abi_version()   // (1, 12)
```

## Next

- [API reference](api.md) for every method.
- [Transactions](transactions.md) before writing anything concurrent.
- [Errors](errors.md) for every status and how to handle it.
- [Examples](examples.md) for whole programs.
