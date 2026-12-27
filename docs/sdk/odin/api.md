# API reference

**edbe 0.1.10 (Alpha)**

```odin
import edbe "edbe"
```

Everything is in one package, `edbe.odin`: the [C API](../../c-api.md) declared for Odin under
the names of `include/edbe.h` without the `db_` prefix, and a few helpers over it (`open`,
`close`, `query`, `query_as`, `rows`, `tx_query`, `run_many`, `put`, `get`, `insert`,
`delete`). Every call that can fail returns a `Status`, alone or last: `.OK` (0), or a
negative error such as `.ERR_NOT_FOUND` ([errors](errors.md)). Documents go in as JSON text.
The few C calls with no Odin form are [listed at the end](#c-calls-without-an-odin-form).

`Mode` selects `.Default`, `.Durable`, `.Fast` or `.Custom` at open.
`Tx_Mode` selects `.Read` or `.Write` at begin. In a [change set](../../c-api.md#change-sets),
`Change_Kind` distinguishes record events (`.Insert`, `.Update`, `.Delete`) from
`.Collection` (refresh the whole collection), `.Schema`, `.Grants` and `.Edges`.

Rows come three ways: as values of a type of yours ([`query_as`](#query_asdb-t-sql-args-allocator--contextallocator---t-status):
a struct filled by column name, or one value a row), column by column, whatever the columns
are ([`rows`](#rows-of-any-shape-rows-and-tx_rows) for a statement from its text, or a
prepared statement's `stmt_bind`; then [`rows_next`](#reading-rows-column-by-column) and the
`column_` procedures), or as the text of one JSON array (`query`). In the first two a number, a bool, text and bytes arrive
as what they are, with no JSON written or parsed. The comments show a typed row as
`fmt.println` prints it.

A record is addressed by a string of the form `collection:id` (`get`, `put`, `delete`, `GET`,
`PUT`, `LINK` and traversal starts take one); its id on its own (`"m00001"`, `100`) is what the
`id` column carries, what `INSERT` returns, and what `WHERE id = ?` compares against.

## Opening and closing

### open(path, mode = .Default, read_only = false) -> (DB, Status)

Opens or creates the database file. `":memory:"` lives only in this process and is discarded
on close. `mode` is what a commit promises: `.Default` survives a crash of your process or of
the OS, and on Linux also a power loss; `.Durable` also survives a power loss on macOS;
`.Fast` survives a crash of your process and is much faster for many small commits, while a
crash of the OS or a power loss may drop the most recent commits, never the file. See
[storage and durability](../../storage.md#durability-modes).

```odin
db, st := edbe.open("app.edbe")                         // a handle, .OK
fast, _ := edbe.open("app.edbe", .Fast)                 // a handle, .OK
ro, _ := edbe.open("app.edbe", read_only = true)        // a handle, .OK
edbe.put(ro, "users:x", `{}`)                           // .ERR_READONLY; edbe.errmsg(ro): "the database is open read-only"
```

A failed open returns a nil handle and the status; `edbe.errmsg(nil)` says why:

```odin
bad, st := edbe.open("/data/none/app.edbe")   // nil, .ERR_IO
edbe.status_str(st)                           // "DB_ERR_IO"
edbe.errmsg(nil)                              // "cannot create /data/none/app.edbe: No such file or directory"
```

### Options: options_init and open_raw

For any other setting, fill an `Options` with `options_init` (the defaults below) and open with
`open_raw`. The fields are those of the C `DB_Options` ([options](../../c-api.md#options)):

| Field | Default | Meaning |
| --- | --- | --- |
| `mode` | `.Default` | `.Default`, `.Durable`, `.Fast`; `.Custom` reads `durability` and `wal` instead, for testing |
| `page_size` | 4096 | page size for a new file: a power of two from 512 to 32768; an existing file keeps its own |
| `wal_checkpoint_bytes` | 16 MB | `.Fast`: how much recent work `<path>.wal` holds before it is moved into the main file |
| `encryption_key`, `encryption_key_len` | `nil`, 0 | the key `encrypt()`, `decrypt()` and `ENCRYPTED` fields use ([encryption](../../encryption.md)); `open` takes it as `encryption_key = key` |
| `read_only` | 0 | refuse writes with `DB_ERR_READONLY` |
| `create_if_missing` | 1 | create the file when it does not exist |
| `exclusive` | 0 | refuse other processes the file |
| `journal` | 0 | append every commit to `<path>.journal` for replicas and backups; needs `exclusive` ([journal and replicas](#journal-and-replicas)) |
| `replica` | 0 | the file is written only by `journal_apply`; every other write is `.ERR_READONLY` |
| `busy_timeout_ms` | 5000 | how long a write waits for another writer before `DB_ERR_BUSY` |
| `max_document_bytes`, `max_query_memory`, `max_tx_memory` | 16 MB, 256 MB, 512 MB | the largest document, the memory one query may use, the memory one write transaction may use ([limits](../../storage.md#limits)) |
| `max_traversal_depth`, `max_snapshots` | 16, 1024 | the deepest traversal and the most read transactions open at once |

```odin
o: edbe.Options
edbe.options_init(&o)
o.mode = .Fast
o.busy_timeout_ms = 10000
db: edbe.DB
edbe.open_raw("app.edbe", &o, &db)    // .OK

o.page_size = 1000
edbe.open_raw(":memory:", &o, &db)    // .ERR_INVALID_ARG
edbe.errmsg(nil)                      // "page_size must be a power of two from 512 to 32768"
```

### close(db) -> Status

Releases the handle. While a transaction or prepared statement is open, `close`
returns `.ERR_BUSY` and leaves the handle usable. Finalize statements and end
transactions before retrying.

```odin
tx: edbe.Tx
edbe.begin(db, .Write, &tx)   // .OK
edbe.close(db)                // .ERR_BUSY; edbe.errmsg(db): "close: a write transaction is still open"
edbe.rollback(&tx)            // .OK
edbe.close(db)                // .OK
```

A closed handle must not be passed to any call again.

## Statements

### query(db, sql, ..args, allocator = context.allocator) -> (string, Status)

Prepares `sql`, binds the extra arguments to its placeholders ([parameters](#parameters)),
runs it, and returns its rows as the text of one JSON array, allocated with `allocator` (free
it with `delete`, or pass `context.temp_allocator`). Statements without rows (DDL, `DELETE`
by key, `LINK`) give `` `[]` ``; `PUT` and `INSERT` give one row holding the record's id;
`UPDATE` and `DELETE FROM` give one row, `{"affected":n}`: the number of records they changed.
On an error the text is `""` and `edbe.errmsg(db)` says why.

```odin
edbe.query(db, "SELECT name, age FROM users WHERE city = ? ORDER BY age DESC", "M-001")
// `[{"name":"M00001","age":31},{"name":"A02","age":27}]`, .OK

edbe.query(db, `PUT projects {"name":"Docs"};`)
// `[{"id":"01a1d6d0-5707-7000-ab40-4c7c3de2158c"}]`, .OK

edbe.query(db, "UPDATE users SET age = 32 WHERE id = 'm00001'")
// `[{"affected":1}]`, .OK

edbe.query(db, "UPDATE users SET age = 32 WHERE id = 'nobody'")
// `[{"affected":0}]`, .OK

edbe.query(db, "GET users:m00001;")
// `[{"id":"m00001","age":32,"city":"M-001","name":"M00001"}]`, .OK

edbe.query(db, "GET users:nobody;")
// `[]`, .OK

edbe.query(db, "SELECT id, collection, name FROM users WHERE id = ?", "m00001")
// `[{"id":"m00001","collection":"users","name":"M00001"}]`, .OK

edbe.query(db, "SELECT COUNT(*) AS n FROM users")
// `[{"n":2}]`, .OK

edbe.query(db, "SELECT COUNT(*) FROM users")
// `[{"COUNT(*)":2}]`, .OK

edbe.query(db, "EXPLAIN SELECT name FROM users WHERE city = 'T-001';")
// `[{"depth":0,"operator":"Project","detail":"name","est_rows":1},{"depth":1,"operator":"Filter","detail":"city = 'T-001'","est_rows":1},{"depth":2,"operator":"CollectionScan","detail":"users","est_rows":2}]`, .OK
```

The text may hold several statements; the rows are those of the last one. Each statement
numbers its own placeholders from 1, so every statement's first `?` takes the first argument:

```odin
edbe.query(db, "PUT x:1 ?; PUT x:2 ?;", edbe.JSON(`{"a":1}`))   // `[{"id":"2"}]`, .OK
edbe.query(db, "SELECT id, a FROM x ORDER BY id")              // `[{"id":"1","a":1},{"id":"2","a":1}]`, .OK
edbe.query(db, "PUT x:3 {}; SELECT COUNT(*) AS n FROM x;")     // `[{"n":3}]`, .OK
```

Any statement of the [query language](../../query-language.md) goes through `query`: joins,
subqueries, queries in `FROM` and `WITH`; [example 6](examples.md#6-references-subqueries-and-queries-as-sources)
runs them. Column names are the expression text unless aliased (`SELECT p.name FROM projects p
...` yields `"p.name"`). `SELECT *` over one source keeps the bare field names; over a join it
names each column `alias.field`.

The `id` column is the record's own id, typed by the collection: a string for UUID and
`ID STRING` collections, a number for `ID INTEGER` ones. `collection` is a pseudo-column with
the collection name; it is not part of `*`. A document field called `id` is shadowed by the
record id in results and is reachable as `doc.id`:

```odin
edbe.put(db, "users:dup", `{"id":"inner","name":"Dup"}`)                    // .OK
edbe.query(db, "SELECT id, doc.id, name FROM users WHERE name = 'Dup'")
// `[{"id":"dup","doc.id":"inner","name":"Dup"}]`, .OK
```

### query_as(db, T, sql, ..args, allocator = context.allocator) -> ([]T, Status)

Runs `sql` as `query` does and returns its rows as values of the type `T`: a struct of yours
filled by column name, or one value a row. On an error the rows are `nil` and
`edbe.errmsg(db)` says why.

```odin
User :: struct {
	id:   string,
	name: string,
	city: string,
	age:  int,
}

users, st := edbe.query_as(db, User, "SELECT * FROM users WHERE city = ? ORDER BY age DESC", "M-001")
// [User{id = "m00001", name = "M00001", city = "M-001", age = 32}, User{id = "a02", name = "A02", city = "M-001", age = 27}], .OK
delete(users)   // the rows and their text: one allocation

edbe.query_as(db, string, "SELECT name FROM users WHERE city = ? ORDER BY name", "M-001")   // one value a row: the first column
// ["A02", "M00001"], .OK

edbe.query_as(db, int, "SELECT COUNT(*) FROM users")
// [3], .OK

edbe.query_as(db, User, "SELECT id, name FROM users WHERE id = ?", "a02")                    // no city or age column
// [User{id = "a02", name = "A02", city = "", age = 0}], .OK

edbe.query_as(db, User, "SELECT * FROM users WHERE city = ?", "Nowhere")
// nil, .OK

edbe.query_as(db, User, "SELECT id, name AS age FROM users WHERE id = ?", "a02")
// nil, .ERR_INVALID_ARG; edbe.errmsg(db): `column 1 (age) holds the text "A02", not a whole number that fits int`
```

| `T` | How a row becomes one |
| --- | --- |
| a struct | filled by column name |
| one value: an integer type, `f32`, `f64`, `bool`, `string`, `[]u8`, `edbe.JSON`, or a `Maybe` of one | the first column |

Any other `T` (an array, a map, a pointer) is `.ERR_INVALID_ARG` before the statement runs.

The rules for a struct:

- A column goes to the field of its name: the field's `json:"name"` tag when it has one,
  else the field's own name. When there is none, it goes to the field of its name whatever
  the case of the letters (`name` fills `Name`). A column with no field is skipped.
- A column that is `NULL`, or that the row does not have (a field the record lacks, a column
  the statement does not list), leaves the field zero: `0`, `""`, `false`, `nil`. Declare the
  field `Maybe(int)` to tell "no age" from `0`: it stays `nil`, and is set when there is a
  value.
- A value that does not fit the field's type is `.ERR_INVALID_ARG`, with a message naming
  the column and what it holds: text for a number, `1.5` for an `int`, a number past the
  type's range. Whole numbers go into every integer type that holds them (`i8` to `i64`,
  `u8` to `u64`, `int`, `uint`) and into `f32` and `f64`; a number with a fraction goes into
  `f32` and `f64` only. A bool goes into `bool`, text into `string`, bytes into `[]u8`.
- A nested object or array goes into a `string` field as its JSON text, which
  `core:encoding/json` reads into a type of yours. An `edbe.JSON` field takes any value as
  JSON text (`41`, `"L01"`, `{"city":"T-001"}`). [Rows and values](#rows-and-values) shows both.
- The `id` column is a number in an `ID INTEGER` collection (an integer field) and text
  otherwise (a `string` field).
- A field of any other type (an enum, an array, a nested struct) is left alone while no
  column comes for it; a value for it is `.ERR_INVALID_ARG`.

For one value, a `NULL` fits only a `Maybe`:

```odin
edbe.query_as(db, Maybe(int), "SELECT age FROM users ORDER BY id")   // users:dup has no age
// [27, nil, 32], .OK
edbe.query_as(db, int, "SELECT age FROM users ORDER BY id")
// nil, .ERR_INVALID_ARG; edbe.errmsg(db): "column 0 (age) holds NULL, not a whole number that fits int"
```

The rows, and the text and bytes their fields point to, are one allocation of `allocator`:
`delete(rows)` frees all of it (as does freeing an arena or `context.temp_allocator` they
were allocated from). A result of no rows is `nil` and allocates nothing.

### Rows of any shape: rows and tx_rows

`rows(db, sql, ..args) -> (Stmt, Status)` runs one statement from its text, the arguments
bound as `query` binds them ([parameters](#parameters)), to be read row by row: the form for
a query whose columns are not known when the program is written (a `SELECT *`, a statement
someone typed). `rows_next` moves through the rows; `column_count`, `column_name` and
`column_type` say what the current row holds, and the `column_` procedures read it
([all of them](#reading-rows-column-by-column)); `stmt_finalize` ends the read, at any row.
No JSON is written or parsed and nothing is allocated for a row.

```odin
edbe.put(db, "pets:1", `{"name":"R01","age":3,"tags":["a"]}`)       // .OK
edbe.put(db, "pets:2", `{"name":"T01","weight":4.5,"chip":null}`)   // .OK

pets, st := edbe.rows(db, "SELECT * FROM pets WHERE id >= ? ORDER BY id", "1")   // a statement, .OK
for edbe.rows_next(pets) == .ROW {                      // .ROW, .ROW, then .DONE
	for col in 0 ..< edbe.column_count(pets) {          // 4 columns, then 4
		name := edbe.column_name(pets, col)             // "id", "age", "name", "tags"; then "id", "chip", "name", "weight"
		#partial switch edbe.column_type(pets, col) {   // .String, .Int64, .String, .JSON; then .String, .Null, .String, .Float64
		case .Int64:
			n, _ := edbe.column_int(pets, col)          // 3, .OK
			fmt.print(name, "=", n, "")
		case .Float64:
			f, _ := edbe.column_f64(pets, col)          // 4.5, .OK
			fmt.print(name, "=", f, "")
		case .String:
			s, _ := edbe.column_string(pets, col)       // "1", .OK and "R01", .OK; then "2", .OK and "T01", .OK
			fmt.print(name, "=", s, "")
		case .Null:
			fmt.print(name, "is null ")
		case:
			json, _ := edbe.column_json(pets, col)      // `["a"]`, .OK
			fmt.print(name, "=", json, "")
		}
	}
	fmt.println()
}
// id = 1 age = 3 name = R01 tags = ["a"]
// id = 2 chip is null name = T01 weight = 4.5
edbe.stmt_finalize(pets)                                // .OK
```

The statement runs at the first `rows_next`, so a write that is never stepped writes
nothing; its row is the one `query` shows. What `rows` returns is a prepared statement:
`stmt_bind` runs it again with other arguments. When `rows` fails there is no statement
(`nil`) and nothing to finalize.

```odin
ins, _ := edbe.rows(db, "INSERT INTO pets (id, name) VALUES (?, ?)", "3", "I02")   // a statement, .OK
edbe.query(db, "SELECT COUNT(*) AS n FROM pets")    // `[{"n":2}]`, .OK: nothing ran yet
edbe.rows_next(ins)                                 // .ROW
edbe.column_name(ins, 0)                            // "id"
edbe.column_string(ins, 0)                          // "3", .OK
edbe.rows_next(ins)                                 // .DONE
edbe.stmt_finalize(ins)                             // .OK

edbe.rows(db, "SELECT name FRM pets")               // nil, .ERR_SYNTAX; edbe.errmsg(db): "expected from"; edbe.errpos(db): 12
edbe.rows(db, "SELECT name FROM pets WHERE id = ?", f16(1))   // nil, .ERR_INVALID_ARG
// edbe.errmsg(db): "argument 1 has type f16, which edbe does not bind (nil, bool, integers, floats, string, cstring, []u8, edbe.JSON)"
```

`tx_rows(tx, sql, ..args) -> (Stmt, Status)` is `rows` inside a transaction: it sees the
transaction's own writes, its message is `edbe.tx_errmsg(tx)`, and its statement is
finalized before the transaction ends.

```odin
edbe.begin(db, .Read, &tx)                                                                     // .OK
m-001, _ := edbe.tx_rows(tx, "SELECT name, age FROM users WHERE city = ? ORDER BY name", "M-001")   // a statement, .OK
for edbe.rows_next(m-001) == .ROW {                // .ROW, .ROW, then .DONE
	name, _ := edbe.column_string(m-001, 0)        // "A02", .OK; then "M00001", .OK
	age, _ := edbe.column_int(m-001, 1)            // 27, .OK; then 32, .OK
}
edbe.stmt_finalize(m-001)                          // .OK
edbe.rollback(&tx)                                 // .OK
edbe.tx_rows(tx, "SELECT name FROM users")         // nil, .ERR_TX_STATE
```

### execute(db, sql: cstring) -> Status

Runs one or more statements and discards any rows. It takes no arguments: bind values with
`query`. A string literal passes as a `cstring`; a string built at run time needs
`strings.clone_to_cstring`.

```odin
edbe.execute(db, "CREATE COLLECTION invoices ID INTEGER START 100;")                   // .OK
edbe.execute(db, `PUT users:old {"name":"Old"}; PUT users:older {"name":"Older"};`)    // .OK
edbe.execute(db, "BEGIN; DELETE users:old; DELETE users:older; COMMIT;")               // .OK; a script
```

## Records

### get(db, key, allocator = context.allocator) -> (string, Status)

The record at the address `collection:id` as JSON text, as the `GET` statement shows it: its
`id` and every top-level field. `""` with `.OK` when the record does not exist or a policy
hides it; `.ERR_DENIED` when a label has no `SELECT` on the collection. A malformed address
is `.ERR_INVALID_ARG`.

```odin
edbe.get(db, "users:m00001")    // `{"id":"m00001","age":32,"city":"M-001","name":"M00001"}`, .OK
edbe.get(db, "users:nobody")    // "", .OK
edbe.get(db, "invoices:100")    // `{"id":100,"total":10}`, .OK
edbe.get(db, "m00001")          // "", .ERR_INVALID_ARG; edbe.errmsg(db): "malformed record key (expected collection:id)"
```

### put(db, key, doc) -> Status

Stores `doc` at the address `collection:id`, creating or replacing the record, as the C
`db_put` does: JSON text is stored as a document, anything else as bytes, which `get` and
queries show as the hex text of a field `value`. `query(db, "PUT collection:id {...}")` returns
`` `[{"id":"..."}]` `` for the same write of a document.

```odin
edbe.put(db, "users:m00001", `{"name":"M00001","city":"M-001","age":32}`)    // .OK  (replaced)
edbe.put(db, "notes:1", "hello")                                             // .OK  (bytes)
edbe.get(db, "notes:1")                                                      // `{"id":"1","value":"68656c6c6f"}`, .OK
edbe.put(db, "m00001", `{}`)                                                 // .ERR_INVALID_ARG; edbe.errmsg(db): "malformed record key"
```

### insert(db, collection, doc, allocator = context.allocator) -> (string, Status)

Stores `doc` (JSON text) as a new record of `collection` under an id the engine makes, of the
collection's kind, and returns that id as text, allocated with `allocator`: a UUID, or the
next number of an `ID INTEGER` collection. An `ID STRING` collection makes no ids:
`.ERR_INVALID_ARG`.

```odin
edbe.execute(db, "CREATE COLLECTION tickets ID INTEGER; CREATE COLLECTION named ID STRING;")   // .OK
edbe.insert(db, "tickets", `{"title":"Leak"}`)    // "1", .OK
edbe.insert(db, "projects", `{"name":"Docs"}`)    // "01a2b164-7893-7001-a74d-963adfe3f0c6", .OK
edbe.get(db, "tickets:1")                         // `{"id":1,"title":"Leak"}`, .OK
edbe.insert(db, "named", `{}`)                    // "", .ERR_INVALID_ARG; edbe.errmsg(db): "collection named has ID STRING: the id must be supplied"
```

An `INSERT` statement (or a `PUT` of a collection name) returns the new id as a row, a string
in UUID collections and a number in `ID INTEGER` ones. `INSERT` with an explicit id takes the
bare id.

```odin
edbe.query(db, "INSERT INTO invoices (doc) VALUES (?)", edbe.JSON(`{"total":10}`))      // `[{"id":100}]`, .OK
edbe.query_as(db, int, "INSERT INTO invoices (doc) VALUES (?)", edbe.JSON(`{"total":20}`))   // [101], .OK: the id as a value
edbe.query(db, "INSERT INTO users (id, doc) VALUES (?, ?)", "b2", edbe.JSON(`{"name":"B2"}`))
// `[{"id":"b2"}]`, .OK
```

INTEGER ids are capped at 2^53 - 1 (9007199254740991); generating the next id past the cap is
`.ERR_LIMIT`. A refused insert uses up no id.

### delete(db, key) -> Status

Removes the record at `collection:id` and its edges in both directions, and applies the
`ON DELETE` rule of every reference that names it. `.ERR_NOT_FOUND` when the record does
not exist, `.ERR_CONSTRAINT` when a reference holds it back
([references](../../schemas.md#on-delete)).

```odin
edbe.delete(db, "users:old")    // .OK
edbe.delete(db, "users:old")    // .ERR_NOT_FOUND; edbe.errmsg(db): "no record users:old"
```

## Transactions

See [transactions](transactions.md) for the model.

| Procedure | Returns | Notes |
| --- | --- | --- |
| `begin(db, mode, &tx)` | `Status` | `.Write` takes the single writer slot (waits up to `busy_timeout_ms`); `.Read` pins a snapshot and refuses writes |
| `begin_as(db, mode, label, principal, &tx)` | `Status` | `begin` with the transaction's label and principal set (`cstring`s; `nil` keeps the handle's): one call per request ([labels](#labels-and-principals)) |
| `tx_query(tx, sql, ..args, allocator)` | `(string, Status)` | `query` inside the transaction: it sees the transaction's own writes; on an error `edbe.tx_errmsg(tx)` says why |
| `tx_query_as(tx, T, sql, ..args, allocator)` | `([]T, Status)` | [`query_as`](#query_asdb-t-sql-args-allocator--contextallocator---t-status) inside the transaction |
| `tx_execute(tx, sql: cstring)` | `Status` | `execute` inside the transaction |
| `tx_rows(tx, sql, ..args)` | `(Stmt, Status)` | [`rows`](#rows-of-any-shape-rows-and-tx_rows) inside the transaction |
| `tx_put(tx, key, doc)`, `tx_get(tx, key, allocator)`, `tx_delete(tx, key)`, `tx_insert(tx, collection, doc, allocator)` | as `put`, `get`, `delete`, `insert` | the [record calls](#records) inside the transaction |
| `tx_interrupt(tx)` | | from any thread: stops the statement running in the transaction ([interrupting](#interrupting-a-statement)) |
| `tx_set_payload(tx, data)` | `Status` | bytes kept with the commit's [journal](#journal-and-replicas) entry |
| `commit(&tx)` | `Status` | makes the writes visible, and durable per `mode`; the message of a failed commit is on the handle (`edbe.errmsg(db)`) |
| `rollback(&tx)` | `Status` | discards every write and any INTEGER ids generated inside |

`commit` and `rollback` end the transaction whatever they return and set `tx` to `nil`. Every
call given a nil `Tx` (`tx_query`, `tx_query_as`, `tx_rows`, `tx_execute`, `tx_prepare`,
`tx_put`, `tx_get`, `tx_delete`, `tx_insert`, `tx_set_payload`, `tx_set_label`,
`tx_set_principal`, a second `commit` or `rollback`) returns `.ERR_TX_STATE` and
`edbe.tx_errmsg(tx)` says so; `tx_interrupt` does nothing. Only the variable passed is
cleared: keep one `Tx` variable per transaction rather than copies of it.

```odin
tx: edbe.Tx
edbe.begin(db, .Write, &tx)                                   // .OK
edbe.tx_query(tx, `PUT users:c1 {"name":"C1"};`)              // `[{"id":"c1"}]`, .OK
edbe.tx_query(tx, "SELECT COUNT(*) AS n FROM users")          // `[{"n":5}]`, .OK  sees its own write
edbe.tx_query_as(tx, int, "SELECT COUNT(*) FROM users")       // [5], .OK
edbe.commit(&tx)                                              // .OK; tx is nil
edbe.commit(&tx)                                              // .ERR_TX_STATE
edbe.tx_query(tx, "SELECT COUNT(*) AS n FROM users")          // "", .ERR_TX_STATE
edbe.tx_errmsg(tx)                                            // "the transaction has ended: commit or rollback set it to nil"
```

Records in a transaction:

```odin
edbe.begin(db, .Write, &tx)                                   // .OK
edbe.tx_put(tx, "tickets:7", `{"title":"Door"}`)              // .OK
edbe.tx_get(tx, "tickets:7")                                  // `{"id":7,"title":"Door"}`, .OK
edbe.tx_insert(tx, "tickets", `{"title":"Lamp"}`)             // "8", .OK
edbe.tx_delete(tx, "tickets:7")                               // .OK
edbe.tx_get(tx, "tickets:7")                                  // "", .OK
edbe.tx_delete(tx, "tickets:7")                               // .ERR_NOT_FOUND; edbe.tx_errmsg(tx): "no record tickets:7"
edbe.commit(&tx)                                              // .OK
edbe.query(db, "SELECT id, title FROM tickets ORDER BY id")   // `[{"id":1,"title":"Leak"},{"id":8,"title":"Lamp"}]`, .OK
edbe.tx_put(tx, "tickets:9", `{}`)                            // .ERR_TX_STATE
```

## Prepared statements

`query`, `query_as` and their `tx_` forms prepare their text on every call. To parse a
statement once and run it many times, prepare it: `prepare` (or `tx_prepare` inside a
transaction), then for each run `stmt_query_as` (the rows as a type of yours),
[`stmt_bind` and `rows_next`](#reading-rows-column-by-column) (column by column) or the C
call `stmt_run` (JSON text), and `stmt_finalize` at the end. `stmt_run` binds an array of `Value`s
(`data`, `length`, `type`) from the first placeholder and returns the rows as a `Slice` of
JSON text, valid until the statement's next call. A string's `data` is its bytes; an
`.Int64`, `.Uint64`, `.Float64` or `.Bool` points to an `i64`, `u64`, `f64` or `u8`; `.JSON`
is JSON text ([value types](../../c-api.md#value-types)).

```odin
stmt: edbe.Stmt
edbe.prepare(db, "SELECT name FROM users WHERE city = ? ORDER BY name", &stmt)   // .OK

city := "M-001"
v := []edbe.Value{{raw_data(city), uint(len(city)), .String}}
out: edbe.Slice
edbe.stmt_run(stmt, raw_data(v), u32(len(v)), &out)   // .OK
string((cast([^]u8)out.data)[:out.length])            // `[{"name":"A02"},{"name":"M00001"}]`

city = "Nowhere"
v[0] = {raw_data(city), uint(len(city)), .String}
edbe.stmt_run(stmt, raw_data(v), u32(len(v)), &out)   // .OK
string((cast([^]u8)out.data)[:out.length])            // `[]`

edbe.stmt_finalize(stmt)                              // .OK
```

A syntax error is returned by `prepare` (`.ERR_SYNTAX`, with `edbe.errpos(db)`). A placeholder
left unbound by a run is `NULL`. A statement from `tx_prepare` belongs to its transaction:
finalize it before `commit` or `rollback`. [Example 5](examples.md#5-bulk-loading-and-consistent-reads)
loads records this way. The message of a failed run is on what the statement was prepared
on: `edbe.errmsg(db)`, or `edbe.tx_errmsg(tx)` after `tx_prepare`.

### stmt_query_as(stmt, T, ..args, allocator = context.allocator) -> ([]T, Status)

One run of a prepared statement with its rows as values of the type `T`, by the rules of
[`query_as`](#query_asdb-t-sql-args-allocator--contextallocator---t-status): the arguments
are bound in order as `query` binds them ([parameters](#parameters)), and the statement is
left reset, ready for its next run.

```odin
edbe.prepare(db, "SELECT name, age FROM users WHERE city = ? ORDER BY name", &stmt)   // .OK
edbe.stmt_query_as(stmt, User, "M-001")
// [User{id = "", name = "A02", city = "", age = 27}, User{id = "", name = "M00001", city = "", age = 32}], .OK
edbe.stmt_query_as(stmt, User, "Nowhere")     // nil, .OK
edbe.stmt_query_as(stmt, string, "M-001")     // ["A02", "M00001"], .OK
```

### Reading rows column by column

`stmt_bind` begins a run of a prepared statement and `rows_next` moves through its rows; the
`column_` procedures read the current row by position, from 0, each column as the type it
is. No JSON is written or parsed and nothing is allocated for a row.

```odin
edbe.stmt_bind(stmt, "M-001")                    // .OK
for edbe.rows_next(stmt) == .ROW {               // .ROW, .ROW, then .DONE
	name, _ := edbe.column_string(stmt, 0)       // "A02", .OK; then "M00001", .OK
	age, _ := edbe.column_int(stmt, 1)           // 27, .OK; then 32, .OK
}
edbe.stmt_finalize(stmt)                         // .OK
```

| Procedure | Returns | Notes |
| --- | --- | --- |
| `stmt_bind(stmt, ..args)` | `Status` | begins a run: resets the statement, which drops a run not read to its end, and binds the arguments in order as `query` binds them |
| `stmt_bind_name(stmt, name, arg)` | `Status` | after `stmt_bind`: binds one value to the placeholder `:name`, named without its colon (a `cstring`); a name the statement does not have is `.ERR_INVALID_ARG` |
| `rows_next(stmt)` | `Status` | moves to the next row: `.ROW`, `.DONE` after the last one, or an error |
| `stmt_reset(stmt)` | `Status` | ends a run before its last row: a read snapshot of its own is let go, as it is at `.DONE` |
| `column_count(stmt)` | `int` | the columns of the current row |
| `column_name(stmt, col)` | `string` | a column's name, valid until the next row; `""` when the row has no such column. A statement that lists its columns has the same ones in every row; `SELECT *` has each record's own |
| `column_type(stmt, col)` | `Value_Type` | `.Null` (also a column the row does not have), `.Bool`, `.Int64`, `.Uint64`, `.Float64`, `.String`, `.Bytes`, or `.JSON` for an object or an array |
| `column_is_null(stmt, col)` | `bool` | the column is `NULL`, a field the record lacks, or not in the row |
| `column_int(stmt, col)` | `(i64, Status)` | a whole number; one with a fraction, or past `i64`, is refused, not rounded |
| `column_f64(stmt, col)` | `(f64, Status)` | any number |
| `column_bool(stmt, col)` | `(bool, Status)` | |
| `column_string(stmt, col)` | `(string, Status)` | text where the engine holds it, with no copy: valid until the next row. The `id` of a record with a text id is text; in an `ID INTEGER` collection it is a number |
| `column_bytes(stmt, col)` | `([]u8, Status)` | bytes where the engine holds them, with no copy: valid until the next row |
| `column_json(stmt, col)` | `(string, Status)` | the column as JSON text, whatever it holds: an object or an array, or a single value. Valid until the next call on the statement |

A read that does not fit what the column holds returns the zero value and
`.ERR_INVALID_ARG`, with a message that names the column and what it holds; so does a read
of a column the row does not have, and a read with no current row. Copy a `string` or a
`[]u8` (`strings.clone`, `slice.clone`) to keep it past the row.

```odin
edbe.execute(db, "CREATE COLLECTION stock ID INTEGER;")                                               // .OK
edbe.query(db, "INSERT INTO stock (id, kind, hp, blob, open, parts) VALUES (?, ?, ?, ?, ?, ?)",
	1, "door", 1.5, []u8{0x00, 0xff}, true, edbe.JSON(`["hinge","lock"]`))                            // `[{"id":1}]`, .OK
edbe.query(db, "INSERT INTO stock (id, kind, hp) VALUES (?, ?, ?)", 2, "key", 2.5)                    // `[{"id":2}]`, .OK
edbe.prepare(db, "SELECT id, kind, hp, blob, open, parts FROM stock WHERE id >= ? ORDER BY id", &stmt)   // .OK

edbe.stmt_bind(stmt, 1)          // .OK
edbe.rows_next(stmt)             // .ROW
edbe.column_count(stmt)          // 6
edbe.column_name(stmt, 1)        // "kind"
edbe.column_int(stmt, 0)         // 1, .OK
edbe.column_string(stmt, 1)      // "door", .OK
edbe.column_f64(stmt, 2)         // 1.5, .OK
edbe.column_f64(stmt, 0)         // 1, .OK
edbe.column_bytes(stmt, 3)       // [0, 255], .OK
edbe.column_bool(stmt, 4)        // true, .OK
edbe.column_type(stmt, 5)        // .JSON
edbe.column_json(stmt, 5)        // `["hinge","lock"]`, .OK
edbe.column_json(stmt, 1)        // `"door"`, .OK
edbe.column_int(stmt, 1)         // 0, .ERR_INVALID_ARG; edbe.errmsg(db): `column 1 (kind) holds the text "door", not a whole number that fits i64`
edbe.column_int(stmt, 2)         // 0, .ERR_INVALID_ARG; edbe.errmsg(db): "column 2 (hp) holds 1.5, not a whole number that fits i64"

edbe.rows_next(stmt)             // .ROW
edbe.column_is_null(stmt, 3)     // true: stock:2 has no blob
edbe.column_bytes(stmt, 3)       // nil, .ERR_INVALID_ARG; edbe.errmsg(db): "column 3 (blob) holds NULL, not bytes"
edbe.column_string(stmt, 6)      // "", .ERR_INVALID_ARG; edbe.errmsg(db): "there is no row, or it has no column 6"
edbe.stmt_reset(stmt)            // .OK: the run ends here

edbe.stmt_bind(stmt, 2)          // .OK
edbe.rows_next(stmt)             // .ROW
edbe.column_string(stmt, 1)      // "key", .OK
edbe.rows_next(stmt)             // .DONE
edbe.stmt_finalize(stmt)         // .OK
```

Placeholders by name:

```odin
edbe.prepare(db, "SELECT name FROM users WHERE city = :city AND age > :age ORDER BY name", &stmt)   // .OK
edbe.stmt_bind(stmt)                           // .OK
edbe.stmt_bind_name(stmt, "city", "M-001")     // .OK
edbe.stmt_bind_name(stmt, "age", 30)           // .OK
edbe.rows_next(stmt)                           // .ROW
edbe.column_string(stmt, 0)                    // "M00001", .OK
edbe.rows_next(stmt)                           // .DONE
edbe.stmt_bind_name(stmt, "town", "M-001")     // .ERR_INVALID_ARG
edbe.stmt_finalize(stmt)                       // .OK
```

### stmt_run_values(stmt, values, column_count, out_affected) -> Status

The batch for a caller that needs no rows back: `values` holds the rows one after another,
`column_count` values each (at most one per placeholder), each a `Value` of the type it is.
No JSON is written or parsed and no rows are made; `out_affected` is how many records the
runs wrote (one for each `INSERT`, `PUT` and `DELETE` by key, what an `UPDATE` or
`DELETE FROM` affected). On a statement prepared on the handle the batch is one transaction,
committed once: a run that fails ends the call with its error, nothing of the batch is kept
and `out_affected` is 0. On a statement of a transaction (`tx_prepare`) the runs before the
failed one stay in the transaction, `out_affected` their count, for its `commit` or
`rollback` to keep or undo.
Values that are not whole rows (a count `column_count` does not divide, or values with a
`column_count` of 0) are refused with `.ERR_INVALID_ARG` before anything runs, with
`out_affected` 0 and no message.
Write the statement with a field list, so each value is one field
([INSERT with a field list](../../query-language.md#insert-into-collection-field--values--)).

```odin
edbe.execute(db, "CREATE COLLECTION things ID INTEGER;")                           // .OK
edbe.prepare(db, "INSERT INTO things (id, kind, hp) VALUES (?, ?, ?)", &stmt)      // .OK
ids := [2]i64{1, 2}
hp := [2]f64{1.5, 2.5}
kinds := [2]string{"door", "key"}
vals := [6]edbe.Value {
	{&ids[0], 8, .Int64}, {raw_data(kinds[0]), len(kinds[0]), .String}, {&hp[0], 8, .Float64},
	{&ids[1], 8, .Int64}, {raw_data(kinds[1]), len(kinds[1]), .String}, {&hp[1], 8, .Float64},
}
wrote: u64
edbe.stmt_run_values(stmt, vals[:], 3, &wrote)                                     // .OK; wrote == 2
ids = {3, 1}                                                                       // 3 is new, 1 is there
edbe.stmt_run_values(stmt, vals[:], 3, &wrote)                                     // .ERR_EXISTS; wrote == 0
// edbe.errmsg(db): "record things:1 exists already"
edbe.query(db, "SELECT id, kind, hp FROM things ORDER BY id")
// `[{"id":1,"kind":"door","hp":1.5},{"id":2,"kind":"key","hp":2.5}]`, .OK: nothing of the failed batch, things:3 neither

edbe.begin(db, .Write, &tx)                                                        // .OK
in_tx: edbe.Stmt
edbe.tx_prepare(tx, "INSERT INTO things (id, kind, hp) VALUES (?, ?, ?)", &in_tx)  // .OK
edbe.stmt_run_values(in_tx, vals[:], 3, &wrote)                                    // .ERR_EXISTS; wrote == 1
edbe.stmt_finalize(in_tx)                                                          // .OK
edbe.tx_query(tx, "SELECT id FROM things ORDER BY id")                             // `[{"id":1},{"id":2},{"id":3}]`, .OK: things:3 is in the transaction
edbe.rollback(&tx)                                                                 // .OK
edbe.stmt_finalize(stmt)                                                           // .OK
```

### run_many(stmt, params_json, allocator = context.allocator) -> (string, Status)

Runs a prepared statement once for each list of values in `params_json`, the text of a JSON
array of arrays, and returns the rows of every run, in order, as one JSON array: one call for a
batch (`stmt_run_many` in the C API). A number, text, `true`, `false` and `null` are bound as
they are, an object or an array as a document. A batch that writes is one transaction, as
with [`stmt_run_values`](#stmt_run_valuesstmt-values-column_count-out_affected---status): a
run that fails ends the call with its error and nothing of the batch is kept (on a statement
of a transaction the runs before it stay in the transaction).

```odin
edbe.prepare(db, "PUT ? ?", &stmt)                                                 // .OK
edbe.run_many(stmt, `[["tags:a",{"name":"Odin"}],["tags:b",{"name":"SQL"}]]`)      // `[{"id":"a"},{"id":"b"}]`, .OK
edbe.run_many(stmt, `[["tags:c",{"name":"C"}],["c",{}]]`)
// "", .ERR_INVALID_ARG; edbe.errmsg(db): "malformed record key (expected collection:id)"
edbe.stmt_finalize(stmt)                                                           // .OK
edbe.query(db, "SELECT id, name FROM tags ORDER BY id")
// `[{"id":"a","name":"Odin"},{"id":"b","name":"SQL"}]`, .OK: nothing of the failed batch, tags:c neither

edbe.prepare(db, "SELECT name FROM users WHERE city = ? ORDER BY name", &stmt)     // .OK
edbe.run_many(stmt, `[["M-001"],["O-01"],["Nowhere"]]`)                            // `[{"name":"A02"},{"name":"M00001"}]`, .OK
edbe.stmt_finalize(stmt)                                                           // .OK
```

## Parameters

The extra arguments of `query`, `query_as`, `rows`, their `tx_` forms, `stmt_query_as` and
`stmt_bind` bind to the placeholders in order: the first `?` is the first argument. Fewer arguments leave the rest `NULL`; more are `.ERR_INVALID_ARG`.
`:name` placeholders count with `?` in order of first appearance.

| Odin value | Bound as |
| --- | --- |
| `nil` | `NULL` |
| `bool` | boolean |
| `int`, `i8`, `i16`, `i32`, `i64`, `u8`, `u16`, `u32` | 64-bit integer; also the id of an `ID INTEGER` record (`WHERE id = ?` with `100`) |
| `u64`, `uint` | 64-bit unsigned integer |
| `f64`, `f32` | double; NaN and infinities are `NULL` |
| `string`, `cstring` | text; also bare ids (`WHERE id = ?` with `"m00001"`), addresses (`LINK ? ->t-> ?` with `"users:m00001"`) and the start of a traversal (`FROM ?->owns`); a nil `cstring` is `NULL` |
| `[]u8` | bytes, shown in rows as hex text |
| `edbe.JSON(text)` | a JSON document or value: `PUT coll ?`, `INSERT INTO coll (doc) VALUES (?)`, vector arguments to `distance()` |

Any other type (`f16`, a struct, a map) returns `.ERR_INVALID_ARG` without reaching the
engine, and `edbe.errmsg(db)` (`edbe.tx_errmsg(tx)` in a transaction) names the argument and
its type. A parameter is a value, never SQL text: it cannot name a collection or a field.

```odin
edbe.query(db, "SELECT ? AS a, ? AS b, ? AS c, ? AS d, ? AS e, ? AS f FROM invoices WHERE id = 100",
	nil, true, -7, 2.5, "text", u64(18446744073709551615))
// `[{"a":null,"b":true,"c":-7,"d":2.5,"e":"text","f":18446744073709551615}]`, .OK
edbe.query(db, "SELECT ? AS a, ? AS b, ? AS c, ? AS d FROM invoices WHERE id = 100", u8(1), i16(-2), u32(3), uint(4))
// `[{"a":1,"b":-2,"c":3,"d":4}]`, .OK
edbe.query(db, "SELECT ? AS a, ? AS b FROM invoices WHERE id = 100", cstring("text"), []u8{0x00, 0x01, 0xff})
// `[{"a":"text","b":"0001ff"}]`, .OK
edbe.query(db, "SELECT ? AS a FROM invoices WHERE id = 100", edbe.JSON(`{"tags":["a","b"]}`))
// `[{"a":{"tags":["a","b"]}}]`, .OK
edbe.query(db, "SELECT ? AS a, ? AS b FROM invoices WHERE id = 100", 1)      // `[{"a":1,"b":null}]`, .OK
edbe.query(db, "SELECT ? AS a FROM invoices WHERE id = 100", 1, 2)           // "", .ERR_INVALID_ARG
edbe.query(db, "SELECT ? AS a FROM invoices WHERE id = 100", f16(1))         // "", .ERR_INVALID_ARG
// edbe.errmsg(db): "argument 1 has type f16, which edbe does not bind (nil, bool, integers, floats, string, cstring, []u8, edbe.JSON)"
edbe.query(db, "SELECT :n AS a, ? AS b FROM invoices WHERE id = 100", 1, 2)  // `[{"a":1,"b":2}]`, .OK
edbe.query(db, "SELECT ? AS a, ? AS b FROM readings", math.nan_f64(), 1.5)   // `[{"a":null,"b":1.5}]`, .OK
```

A comparison with `id` is typed by the collection. In an `ID INTEGER` collection `WHERE id = ?`
finds record 100 with the number `100` (or `u32(100)`) and nothing with the text `"100"`; in a
UUID or `ID STRING` collection the id compares exactly as a string (`"m00001"` matches,
`"users:m00001"` does not).

```odin
edbe.query(db, "SELECT total FROM invoices WHERE id = ?", 100)            // `[{"total":10}]`, .OK
edbe.query(db, "SELECT total FROM invoices WHERE id = ?", u32(100))       // `[{"total":10}]`, .OK
edbe.query(db, "SELECT total FROM invoices WHERE id = ?", "100")          // `[]`, .OK
edbe.query(db, "SELECT name FROM users WHERE id = ?", "m00001")           // `[{"name":"M00001"}]`, .OK
edbe.query(db, "SELECT name FROM users WHERE id = ?", "users:m00001")     // `[]`, .OK
```

## Rows and values

| Form | From | What a row is |
| --- | --- | --- |
| a type of yours | [`query_as`](#query_asdb-t-sql-args-allocator--contextallocator---t-status), `tx_query_as`, `stmt_query_as` | a struct filled by column name, or one value; one allocation for the whole result |
| column by column | [`rows`, `tx_rows`](#rows-of-any-shape-rows-and-tx_rows) or `stmt_bind`, then [`rows_next`, `column_...`](#reading-rows-column-by-column) | the engine's own row, read in place, whatever its columns; nothing allocated |
| JSON text | `query`, `tx_query`, `get`, `run_many`, `stmt_run` | the text of one JSON array, for `core:encoding/json` or to hand on as it is |

What a column holds, and the field or read it fits:

| The record holds | `column_type` | Field of a struct | Read |
| --- | --- | --- | --- |
| a whole number | `.Int64` (`.Uint64` past its range) | every integer type that holds it, `f32`, `f64` | `column_int`, `column_f64` |
| a number with a fraction | `.Float64` | `f32`, `f64` | `column_f64` |
| `true`, `false` | `.Bool` | `bool` | `column_bool` |
| text, and a text id | `.String` | `string` | `column_string` |
| bytes | `.Bytes` | `[]u8` | `column_bytes` |
| an object or an array | `.JSON` | `string`: its JSON text | `column_json` |
| `null`, or no such field | `.Null` | left zero; a `Maybe` stays `nil` | `column_is_null` |
| anything | | `edbe.JSON`: its JSON text | `column_json` |

```odin
edbe.put(db, "staff:l01", `{"name":"L01","age":41,"tags":["admin","ops"],"address":{"city":"T-001","zip":"z0002"}}`)   // .OK
edbe.put(db, "staff:k01", `{"name":"K01","age":29.5,"nick":"K"}`)                                                       // .OK

Staff :: struct {
	id:      string,
	Name:    string,             // the column name, whatever the case of its letters
	years:   f64 `json:"age"`,   // the column age
	nick:    Maybe(string),      // nil for NULL and for a record without one
	tags:    string,             // an array or an object: its JSON text
	address: edbe.JSON,          // any value: its JSON text
}

staff, _ := edbe.query_as(db, Staff, "SELECT * FROM staff ORDER BY name")
// [Staff{id = "k01", Name = "K01", years = 29.5, nick = "K", tags = "", address = ""}, Staff{id = "l01", Name = "L01", years = 41, nick = nil, tags = "[\"admin\",\"ops\"]", address = "{\"city\":\"T-001\",\"zip\":\"z0002\"}"}], .OK

Address :: struct { city: string, zip: string }
address: Address
json.unmarshal_string(string(staff[1].address), &address)   // nil; address is Address{city = "T-001", zip = "z0002"}
tags: []string
json.unmarshal_string(staff[1].tags, &tags)                 // nil; tags is ["admin", "ops"]
delete(staff)

Sizes :: struct { a: u8, b: i16, c: f32, d: f64 }
edbe.query_as(db, Sizes, "SELECT ? AS a, ? AS b, ? AS c, ? AS d FROM invoices WHERE id = 100", 255, -2, 3, 2.5)
// [Sizes{a = 255, b = -2, c = 3, d = 2.5}], .OK
edbe.query_as(db, Sizes, "SELECT ? AS a FROM invoices WHERE id = 100", 256)
// nil, .ERR_INVALID_ARG; edbe.errmsg(db): "column 0 (a) holds 256, not a whole number that fits u8"
edbe.query_as(db, Sizes, "SELECT ? AS b FROM invoices WHERE id = 100", 2.5)
// nil, .ERR_INVALID_ARG; edbe.errmsg(db): "column 0 (b) holds 2.5, not a whole number that fits i16"

edbe.query_as(db, struct { id: int, total: int }, "SELECT * FROM invoices ORDER BY id")
// [{id = 100, total = 10}, {id = 101, total = 20}], .OK
edbe.query_as(db, struct { id: string }, "SELECT id FROM invoices")
// nil, .ERR_INVALID_ARG; edbe.errmsg(db): "column 0 (id) holds 100, not text"
```

Rows as JSON text: `core:encoding/json` reads them into structs or into a `json.Value`.
Selected columns keep the order of the select list; a document's own fields (from `get`, `GET`
or `*`) come in order of their names, after `id`. The text is allocated with the
`allocator` argument (the context allocator by default) and is the caller's.

```odin
rows, _ := edbe.query(db, "SELECT name, age FROM users WHERE city = ? ORDER BY age DESC", "M-001")
// `[{"name":"M00001","age":32},{"name":"A02","age":27}]`, .OK
defer delete(rows)

val, err := json.parse_string(rows)   // err is .None
val.(json.Array)[0].(json.Object)["name"]   // "M00001"

edbe.query(db, "SELECT COUNT(*) AS n FROM users", allocator = context.temp_allocator)      // `[{"n":5}]`, .OK
edbe.query_as(db, int, "SELECT COUNT(*) FROM users", allocator = context.temp_allocator)   // [5], .OK
```

## Diagnostics and version

| Procedure | Returns |
| --- | --- |
| `status_str(st)` | the status's name: `"DB_OK"`, `"DB_ERR_NOT_FOUND"`, ... (`"DB_"` and the `Status` name) |
| `errmsg(db)` / `errpos(db)` | the message of the handle's last failed call, and the byte offset of a syntax error (else -1); `errmsg(nil)` is why this thread's last `open` failed |
| `tx_errmsg(tx)` / `tx_errpos(tx)` | the same for the transaction's last failed call |
| `abi_version()` | `major << 16 \| minor`: `65549` (1.13) |
| `version()` | the engine's version string, `"0.1.10"` |

A failure the SDK finds itself (an argument it does not bind, a nil `Tx`, a column that does
not fit a field of `query_as` or a `column_` read) never reaches the engine; `errmsg` /
`tx_errmsg` report its message, with position -1, until the next failure on that handle or
transaction. The SDK does not know where a prepared statement was prepared, so its own
failure on one (`stmt_query_as`, `stmt_bind`, a `column_` read) is reported by `errmsg` of
any handle and `tx_errmsg` of any transaction on the calling thread until the next failure. The returned `cstring`s belong to the engine or the SDK; copy one
(`strings.clone_from_cstring`) to keep it past the next call on the handle.

```odin
edbe.query(db, "SELECT name FRM users")                  // "", .ERR_SYNTAX
edbe.errmsg(db)                                          // "expected from"
edbe.errpos(db)                                          // 12
edbe.begin(db, .Read, &tx)                               // .OK
edbe.tx_execute(tx, "SELECT name FRM users;")            // .ERR_SYNTAX
edbe.tx_errmsg(tx)                                       // "expected from"
edbe.tx_errpos(tx)                                       // 12
edbe.rollback(&tx)                                       // .OK
```

## Labels and principals

A label restricts what a handle or a transaction may do to its grants, and the principal is
the record row-level policies see as `@principal` ([permissions](../../permissions.md)). Both
take a `cstring`; `nil` or `""` clears them.

| Procedure | Returns | Notes |
| --- | --- | --- |
| `set_label(db, label)`, `set_principal(db, principal)` | `Status` | for every later call on the handle, until cleared |
| `get_label(db)`, `get_principal(db)` | `cstring` | the handle's own, `""` for none; valid until the next call on the handle |
| `tx_set_label(tx, label)`, `tx_set_principal(tx, principal)` | `Status` | for one transaction; they end with it |
| `begin_as(db, mode, label, principal, &tx)` | `Status` | `begin` and the two calls above in one; `nil` keeps the handle's |
| `stmt_set_label(stmt, label)`, `stmt_set_principal(stmt, principal)` | `Status` | for one prepared statement's runs, over its transaction's or handle's: `""` none (the system), `nil` theirs again; the transaction's own are left as they are |

```odin
edbe.execute(db, "GRANT SELECT ON users TO app WHERE id = @principal.id;")   // .OK

edbe.set_label(db, "app")                         // .OK
edbe.set_principal(db, "users:a02")               // .OK
edbe.get_label(db)                                // "app"
edbe.get_principal(db)                            // "users:a02"
edbe.query(db, "SELECT name FROM users")          // `[{"name":"A02"}]`, .OK
edbe.get(db, "users:m00001")                      // "", .OK: the policy hides it
edbe.put(db, "users:z01", `{}`)                   // .ERR_DENIED; edbe.errmsg(db): "label 'app' may not insert into users"
edbe.set_label(db, nil)                           // .OK
edbe.set_principal(db, nil)                       // .OK
edbe.get_label(db)                                // ""
edbe.query(db, "SELECT COUNT(*) AS n FROM users") // `[{"n":5}]`, .OK

edbe.begin_as(db, .Read, "app", "users:m00001", &tx)   // .OK
edbe.tx_query(tx, "SELECT name FROM users")            // `[{"name":"M00001"}]`, .OK
edbe.rollback(&tx)                                     // .OK

edbe.begin(db, .Read, &tx)                             // .OK
edbe.tx_set_label(tx, "app")                           // .OK
edbe.tx_set_principal(tx, "users:a02")                 // .OK
edbe.tx_query(tx, "SELECT name FROM users")            // `[{"name":"A02"}]`, .OK
edbe.rollback(&tx)                                     // .OK
```

Setting a label is a trusted call of the host: the SQL form (`SET LABEL 'app' PRINCIPAL
'users:a02';`) is refused under a label, but these calls are not.

## Interrupting a statement

`interrupt(db)` stops the statements running on the handle, in every transaction, and
`tx_interrupt(tx)` the one running in one transaction: each fails with `.ERR_INTERRUPTED`
and its transaction goes on. Both return nothing and are called from any thread, usually
another one than the statement's. With nothing running `interrupt` does nothing;
`tx_interrupt` then stops the transaction's next statement.

```odin
names, _ := edbe.rows(db, "SELECT name FROM users ORDER BY name")   // a statement, .OK
edbe.rows_next(names)                                    // .ROW
edbe.interrupt(db)
edbe.rows_next(names)                                    // .ERR_INTERRUPTED
edbe.stmt_finalize(names)                                // .OK
edbe.interrupt(db)                                       // nothing runs: nothing happens
edbe.query(db, "SELECT COUNT(*) AS n FROM users")        // `[{"n":5}]`, .OK

edbe.begin(db, .Read, &tx)                               // .OK
edbe.tx_interrupt(tx)
edbe.tx_query(tx, "SELECT COUNT(*) AS n FROM users")     // "", .ERR_INTERRUPTED
edbe.tx_query(tx, "SELECT COUNT(*) AS n FROM users")     // `[{"n":5}]`, .OK
edbe.rollback(&tx)                                       // .OK
```

## Statistics and maintenance

| Procedure | Returns | Notes |
| --- | --- | --- |
| `stats(db)` | `(Stats, Status)` | the handle's counters since it opened or `stats_reset`: `page_reads`, `page_writes`, `collection_scans`, `index_seeks`, `queries`, `query_ns_total`, `tx_commits`, `tx_rollbacks`, `tx_ns_total`, `pages_reclaimed`; and the file as it is now: `pages_free`, `file_bytes`, `active_readers`, `oldest_snapshot_tx` (all `u64`) |
| `stats_reset(db)` | | sets the counters to 0 |
| `index_seeks(db, index_name)` | `u64` | the seeks one index (a `cstring`) served since the handle opened or `stats_reset`, 0 for a name that is no index |
| `analyze(db)` | `Status` | refreshes the statistics the choice between indexes relies on, as `ANALYZE;` does |
| `check(db, allocator = context.allocator)` | `(string, Status)` | verifies the whole file; the report is JSON text, the caller's. A file with problems returns the report, its `problems` listed, with `.ERR_CORRUPT` |
| `compact(db, dest)` | `Status` | writes a compacted copy of the database as it is at this moment to a new file `dest`, while the database stays in use |
| `checkpoint(db)` | `Status` | `.Fast`: moves recent commits from `<path>.wal` into the main file, so the file can be copied on its own; `.OK` and nothing to do in the other modes |
| `snapshot_copy(db, dest)` | `(u64, Status)` | an exact copy of the file as it is at this moment, and that moment's txid: a backup, or the seed of a [replica](#journal-and-replicas) |

See [backups and maintenance](../../operations.md).

```odin
m, _ := edbe.open(":memory:")                                       // a handle, .OK
edbe.execute(m, `PUT users:m00001 {"name":"M00001","city":"M-001","age":32};
	PUT users:a02 {"name":"A02","city":"M-001","age":27}; CREATE INDEX users_city ON users(city);`)   // .OK

edbe.stats_reset(m)
edbe.query(m, "SELECT name FROM users WHERE city = ? ORDER BY name", "M-001")   // `[{"name":"A02"},{"name":"M00001"}]`, .OK
edbe.query(m, "SELECT COUNT(*) AS n FROM users WHERE age > 30")                 // `[{"n":1}]`, .OK
edbe.stats(m)
// Stats{page_reads = 5, page_writes = 0, collection_scans = 1, index_seeks = 1, queries = 2, query_ns_total = 43971, tx_commits = 0, tx_rollbacks = 0, tx_ns_total = 0, pages_reclaimed = 0, pages_free = 1, file_bytes = 16384, active_readers = 0, oldest_snapshot_tx = 0}, .OK
edbe.index_seeks(m, "users_city")       // 1
edbe.index_seeks(m, "users_age")        // 0: no such index

edbe.analyze(m)                         // .OK
edbe.check(m)
// `{"pages":1,"leaves":1,"entries":10,"depth":1,"overflow_values":0,"index_entries":2,"problems":[]}`, .OK

edbe.compact(m, "/tmp/copy.edbe")       // .OK
edbe.compact(m, "/none/copy.edbe")      // .ERR_IO
copy, _ := edbe.open("/tmp/copy.edbe", .Fast)                 // a handle, .OK
edbe.query(copy, "SELECT COUNT(*) AS n FROM users")           // `[{"n":2}]`, .OK
edbe.put(copy, "users:c1", `{"name":"C1"}`)                   // .OK
edbe.checkpoint(copy)                   // .OK: users:c1 is in /tmp/copy.edbe itself
edbe.checkpoint(m)                      // .OK: nothing to do
edbe.close(copy)                        // .OK
edbe.close(m)                           // .OK
```

## Journal and replicas

A handle opened with `journal` and `exclusive` set in its [`Options`](#options-options_init-and-open_raw)
appends every commit to `<path>.journal`. A replica is a `snapshot_copy` of that file opened
with `replica` set: it takes the journal's entries in order with `journal_apply` and refuses
every other write. The [operations guide](../../operations.md#change-capture-and-replication)
describes the flow between two machines.

| Procedure | Returns | Notes |
| --- | --- | --- |
| `journal_info(db)` | `(Journal_Info, Status)` | `generation` (16 bytes; another one when the journal restarted, and a replica then needs a new `snapshot_copy`), `base_txid` (entries start after it), `last_txid`, `bytes`, `term`, `entries`, `page_size`; `.ERR_INVALID_ARG` on a handle without a journal |
| `journal_read(db, after_txid, max_bytes)` | `([]u8, Status)` | whole entries with a txid past `after_txid`, one after another, each beginning with its length as a `u32`: at least one when there is one, about `max_bytes` of them; empty when up to date. `.ERR_NOT_FOUND`: `after_txid` is from before the journal begins, seed again with `snapshot_copy`. A view, valid until the next journal call on the handle |
| `journal_apply(db, entry)` | `(u64, Status)` | on a replica: applies one entry and returns its txid. `.ERR_CONFLICT`: not the next txid; `.ERR_BUSY`: a reader of the replica still uses what the entry replaces (retry); `.ERR_DENIED`: an entry of an older term; `.ERR_CORRUPT`: a bad checksum |
| `tx_set_payload(tx, data)` | `Status` | bytes of yours, at most 64 MiB, kept with the commit's entry |
| `journal_entry_payload(entry, page_size)` | `([]u8, Status)` | those bytes, a part of `entry`; empty for none. `page_size` is the journal's (`Journal_Info.page_size`) |
| `journal_entry_changes(entry, page_size, &changes)` | `Status` | the entry's [change set](#change-sets), a part of `entry` (both `Slice`s); `.ERR_NOT_FOUND` when it carries none |
| `journal_truncate(db, keep_after_txid)` | `Status` | drops the entries up to and including `keep_after_txid` |
| `journal_set_term(db, term)` | `Status` | a promotion: later entries carry `term`, and replicas refuse entries of an older one. `.ERR_CONFLICT` for a term below the journal's |

```odin
text :: proc(s: edbe.Slice) -> string {return string((cast([^]u8)s.data)[:s.length])}

o: edbe.Options
edbe.options_init(&o)
o.journal, o.exclusive = 1, 1
primary, replica: edbe.DB
edbe.open_raw("primary.edbe", &o, &primary)                 // .OK
edbe.put(primary, "notes:1", `{"n":1}`)                     // .OK
seed, _ := edbe.snapshot_copy(primary, "replica.edbe")      // 1, .OK

edbe.begin(primary, .Write, &tx)                            // .OK
edbe.tx_put(tx, "notes:2", `{"n":2}`)                       // .OK
event := "event 2"
edbe.tx_set_payload(tx, transmute([]u8)event)               // .OK
edbe.commit(&tx)                                            // .OK
edbe.delete(primary, "notes:1")                             // .OK
info, _ := edbe.journal_info(primary)
// Journal_Info{generation = [253, 38, 152, 73, 49, 159, 74, 20, 146, 253, 24, 128, 123, 237, 32, 118], base_txid = 0, last_txid = 3, bytes = 21027, term = 0, entries = 3, page_size = 4096, _ = 0}, .OK

o.journal, o.exclusive, o.replica = 0, 0, 1
edbe.open_raw("replica.edbe", &o, &replica)                 // .OK
edbe.query(replica, "SELECT id, n FROM notes ORDER BY id")  // `[{"id":"1","n":1}]`, .OK

entries, _ := edbe.journal_read(primary, seed, 1 << 20)     // 16,711 bytes: two entries, .OK
for len(entries) >= 4 {
	size := int((^u32le)(raw_data(entries))^)               // 8359, then 8352
	entry := entries[:size]
	entries = entries[size:]
	edbe.journal_entry_payload(entry, info.page_size)       // the bytes of "event 2", .OK; then empty, .OK
	changes: edbe.Slice
	edbe.journal_entry_changes({raw_data(entry), len(entry)}, info.page_size, &changes)   // .OK
	pos: uint
	ch: edbe.Change
	for edbe.changes_next(changes, &pos, &ch) == .OK {      // .OK, then .DONE
		fmt.println(ch.kind, text(ch.collection), text(ch.id))   // Insert notes 2; then Delete notes 1
	}
	edbe.journal_apply(replica, entry)                      // 2, .OK; then 3, .OK
}
edbe.query(replica, "SELECT id, n FROM notes ORDER BY id")  // `[{"id":"2","n":2}]`, .OK
edbe.put(replica, "notes:9", `{}`)                          // .ERR_READONLY; edbe.errmsg(replica): "a replica is written only by applying its primary's journal"
edbe.journal_read(primary, 3, 1 << 20)                      // [], .OK: up to date

edbe.journal_set_term(primary, 1)                           // .OK
edbe.journal_set_term(primary, 0)                           // .ERR_CONFLICT
edbe.journal_truncate(primary, 3)                           // .OK
edbe.journal_info(primary)
// Journal_Info{generation = [253, 38, 152, 73, 49, 159, 74, 20, 146, 253, 24, 128, 123, 237, 32, 118], base_txid = 3, last_txid = 3, bytes = 72, term = 1, entries = 0, page_size = 4096, _ = 0}, .OK
edbe.journal_read(primary, 1, 1 << 20)                      // [], .ERR_NOT_FOUND: the entries after 1 are gone
edbe.journal_info(replica)                                  // a zero Journal_Info, .ERR_INVALID_ARG: it keeps no journal
edbe.close(replica)                                         // .OK
edbe.close(primary)                                         // .OK
```

A journal without `exclusive` is refused by the open:

```odin
o.journal, o.exclusive, o.replica = 1, 0, 0
edbe.open_raw("primary.edbe", &o, &primary)   // .ERR_INVALID_ARG
edbe.errmsg(nil)   // "cannot open primary.edbe: the journal option needs an exclusive handle that may write (exclusive on, read_only off)"
```

## Change sets

`set_commit_hook(db, fn, ctx, flags)` calls `fn(ctx, txid, changes)` once each commit made
through the handle is durable, on the thread that committed; a `nil` `fn` removes it. `fn` is a
`Commit_Fn` (`proc "c" (ctx: rawptr, txid: u64, changes: Slice)`), and `changes` is valid
during the call: `changes_next(changes, &pos, &change)` walks it from `pos` 0, returning `.OK`
for each entry and `.DONE` at the end. With `CHANGES_DELETED_DOCS` in `flags` a delete carries
the document it removed. The set is the net difference per record, then one entry each when
the schema, the grants or the edges changed; a rolled-back transaction calls nothing.

| `Change` field | Meaning |
| --- | --- |
| `kind` | `.Insert`, `.Update`, `.Delete`, `.Collection` (past 10,000 records: the collection, not its records), `.Schema`, `.Grants` or `.Edges` |
| `flags` | `CHANGE_ID_INTEGER`: the id is a number |
| `collection` | empty for schema, grants and edges |
| `id` | the bare id as text |
| `doc` | a delete's document as JSON text, with `CHANGES_DELETED_DOCS` |

```odin
text :: proc(s: edbe.Slice) -> string {return string((cast([^]u8)s.data)[:s.length])}

on_commit :: proc "c" (ctx: rawptr, txid: u64, changes: edbe.Slice) {
	context = runtime.default_context()
	pos: uint
	ch: edbe.Change
	for edbe.changes_next(changes, &pos, &ch) == .OK {
		fmt.println(ch.kind, text(ch.collection), text(ch.id), text(ch.doc))
	}
}

edbe.set_commit_hook(db, on_commit, nil, edbe.CHANGES_DELETED_DOCS)   // .OK
edbe.put(db, "orders:3", `{"user":"c1"}`)                              // .OK
// Insert orders 3
edbe.delete(db, "orders:3")                                            // .OK
// Delete orders 3 {"user":"c1"}
edbe.set_commit_hook(db, nil, nil, 0)                                  // .OK
```

`journal_entry_changes(entry, page_size, &changes)` finds the same set in a
[journal](#journal-and-replicas) entry (`.ERR_NOT_FOUND`: the entry carries none).

## C calls without an Odin form

Not declared in `edbe.odin`, each with what does its work here:

| C calls | Instead |
| --- | --- |
| the worker pool: `db_pool_start`, `db_pool_stop`, `db_submit`, `db_cancel`, `db_pool_stats` | a thread of yours on the same handle (`core:thread`); `interrupt` and `tx_interrupt` stop its statement |
| results: `db_query`, `db_tx_query`, `db_result_next`, `db_result_rows_json`, `db_result_free`, `db_column`, `db_stmt_rows_json`, `db_stmt_row` | `rows` and `rows_next`, `query_as`, `query` |
| `db_get`, `db_delete`, `db_tx_get` | `get`, `delete` and `tx_get`, which run the `GET` and `DELETE` statements |
| values: `db_value_copy`, `db_value_free`, `db_value_to_json`, `db_json_get` | the `column_` procedures and `core:encoding/json` |

## Usage guidance

- Bind data values as parameters instead of building SQL with `fmt.tprintf`.
- Use an explicit transaction when several changes must succeed together, and keep write
  transactions short.
- Use a read transaction when several queries must observe one snapshot.
- Read rows as a type of yours with `query_as` unless the JSON text itself is what you need.
- Free the rows you keep, finalize statements, end every transaction, and close handles.
