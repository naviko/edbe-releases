# API reference

**edbe 0.1.11 (Alpha)**

```go
import edbe "github.com/naviko/edbe-releases/go"
```

`Open` returns a `*DB`, `DB.Begin` a `*Tx`, and `Prepare` a `*Stmt`. Engine failures
return an `*Error`. For known fields, use `edbe.QueryAs[T]` on a database or
transaction to get `[]T`. For dynamic results, `Query` returns `[]map[string]any`.
Use `Rows` to read one row at a time. Either way a value arrives as the type it is
([rows and values](#rows-and-values)): no JSON is written and parsed for a row.

Documents can be Go values that `encoding/json` encodes as objects or JSON text.
A record is addressed by a string of the form `collection:id` (`Get`,
`Put`, `Delete` take one); its id on its own (`"m00001"`, `100`) is what the `id` column
carries, what `Insert` returns, and what `WHERE id = ?` compares against.

Each comment shows every value the call returns, as `fmt` prints it (`%v`), with `nil` for a
nil error, map or slice.

## DB

### Open(path string, options ...Options) (*DB, error)

Opens or creates the database file. `":memory:"` lives only in this process and is discarded
on close. The zero value of every `Options` field is the engine's default
([open options](../../storage.md#open-options)):

| Field | Zero value | Meaning |
| --- | --- | --- |
| `Mode` | `""`, the same as `"default"` | what a commit promises. `"default"`: survives a crash of your process or of the OS, and on Linux also a power loss. `"durable"`: also survives a power loss on macOS. `"fast"`: survives a crash of your process and is much faster for many small commits; a crash of the OS or a power loss may drop the most recent commits, never the file. `"custom"`: `Durability` and `WAL` as given. See [storage and durability](../../storage.md#durability-modes) |
| `Durability` | `""` (`"fsync"`) | `"custom"` only: `"full"`, `"fsync"`, `"relaxed"` or `"none"` |
| `WAL` | `false` | `"custom"` only: commit through the write-ahead log |
| `WALCheckpointBytes` | `0` (16 MB) | the log length that starts a checkpoint |
| `EncryptionKey` | `nil` (none) | `[]byte`: the key `encrypt()`, `decrypt()` and `ENCRYPTED` fields use ([encryption](../../encryption.md)) |
| `ReadOnly` | `false` | refuse writes with `DB_ERR_READONLY`; the file must exist |
| `NoCreate` | `false` | refuse a file that is not there |
| `Exclusive` | `false` | refuse other processes |
| `BusyTimeout` | `0` (5 s) | how long a writer waits for another; negative fails at once |
| `PageSize` | `0` (4096) | the page size of a new file |
| `MaxDocumentBytes`, `MaxQueryMemory`, `MaxTxMemory`, `MaxTraversalDepth`, `MaxSnapshots` | `0` | [Engine defaults](../../storage.md#limits) apply. Query and transaction memory limits are opt-in. |
| `Journal` | `false` | record every commit in `<path>.journal` with `Exclusive: true` ([journal](#journal-and-replicas)) |
| `Replica` | `false` | the file changes only through `JournalApply` |
| `Log` | `nil` | `func(level int, message string)`: the engine's log lines (0 error ... 3 debug), called on engine threads |

```go
db, err := edbe.Open("app.edbe", edbe.Options{Mode: "fast"})   // db, nil
```

An open that fails returns an `*Error` with the reason:

```go
edbe.Open("/data/none/app.edbe")
// nil, DB_ERR_IO: cannot create /data/none/app.edbe: No such file or directory
edbe.Open("missing.edbe", edbe.Options{ReadOnly: true})
// nil, DB_ERR_IO: cannot open missing.edbe: No such file or directory
edbe.Open(":memory:", edbe.Options{Mode: "turbo"})
// nil, DB_ERR_INVALID_ARG: unknown mode "turbo" (default, durable, fast or custom)
```

With cgo the engine is linked into the program. Without it the first `Open` loads the engine
library: the file `EDBE_LIBRARY` names, else the one embedded for this platform, written once
to the user's cache directory. When that fails, `Open` returns a plain `error`, not an
`*Error` ([errors](errors.md#statuses)). `edbe.Backend()` says which: `"static"` or
`"purego"`.

### Execute(sql string, params ...any) error

Runs statements and discards any rows. Without parameters the text may be a script of several
statements; with parameters they bind to the placeholders ([parameters](#parameters)).

```go
db.Execute("CREATE COLLECTION invoices ID INTEGER START 100;")          // nil
db.Execute(`PUT users:m00001 {"name":"M00001","city":"M-001","age":31};`) // nil (the id row is discarded)
db.Execute("UPDATE users SET age = ? WHERE id = ?", 32, "m00001")        // nil; id binds the bare id
db.Execute("BEGIN; PUT a:1 {}; PUT b:1 {}; COMMIT;")                    // nil; a script
```

### Query(sql string, params ...any) ([]map[string]any, error)

Runs the statements and returns every row of the last one. Statements without rows (DDL,
`DELETE` by key, `LINK`) give an empty slice; `PUT` and `INSERT` give one row holding the
record's id; `UPDATE` and `DELETE FROM` give one row, `affected`: the number of records they
changed. On an error the slice is nil.

A text is parsed the first time it is run. The `DB` keeps the statements of the texts it ran
last (64 of them, a transaction 8 of its own) and runs a text it has again with the new
values, so `Query`, `QueryJSON`, `edbe.QueryAs`, and `Execute` with parameters, cost what a
[prepared statement](#stmt) costs. `Close` releases them.

```go
db.Query("SELECT name, age FROM users WHERE city = ? ORDER BY age DESC", "M-001")
// [map[age:32 name:M00001] map[age:27 name:A02]], nil

db.Query(`PUT projects {"name":"Docs"};`)
// [map[id:01a1d6ce-7312-7000-8437-9cefb4542809]], nil

db.Query("UPDATE users SET age = 32 WHERE id = 'm00001'")
// [map[affected:1]], nil

db.Query("UPDATE users SET age = 32 WHERE id = 'nobody'")
// [map[affected:0]], nil

db.Query("GET users:m00001;")
// [map[age:32 city:M-001 id:m00001 name:M00001]], nil

db.Query("GET users:nobody;")
// [], nil

db.Query("SELECT id, collection, name FROM users WHERE id = ?", "m00001")
// [map[collection:users id:m00001 name:M00001]], nil

db.Query("SELECT COUNT(*) AS n FROM users")
// [map[n:2]], nil

db.Query("SELECT COUNT(*) FROM users")
// [map[COUNT(*):2]], nil

db.Query("PUT x:1 ?; SELECT a FROM x;", map[string]any{"a": 5})
// [map[a:5]], nil

db.Query("EXPLAIN SELECT name FROM users WHERE city = 'T-001';")
// [map[depth:0 detail:name est_rows:1 operator:Project]
//  map[depth:1 detail:city = 'T-001' est_rows:1 operator:Filter]
//  map[depth:2 detail:users est_rows:2 operator:CollectionScan]], nil
```

Any statement of the [query language](../../query-language.md) goes through `Query`: joins,
subqueries, queries in `FROM` and `WITH`; [example 7](examples.md#7-references-subqueries-and-queries-as-sources)
runs them. Column names are the expression text unless aliased: `SELECT p.name FROM projects p ...`
yields the key `p.name`. `SELECT *` over one source keeps the bare field names; over a join it
names each column `alias.field` (with the data of example 7):

```go
db.Query("SELECT * FROM posts p JOIN authors a ON a.id = p.author WHERE p.id = 3")
// [map[a.id:1 a.name:A01 a.team:core p.author:1 p.id:3 p.title:Trees p.words:1500]], nil
```

The `id` column is the record's own id, typed by the collection: a `string` for UUID and
`ID STRING` collections, an `int64` for `ID INTEGER` ones. `collection` is a
pseudo-column with the collection name; it is not part of `*`. A document field called `id`
is shadowed by the record id in results and is reachable as `doc.id`:

```go
db.Put("users:dup", map[string]any{"id": "inner", "name": "Dup"})   // nil
db.Query("SELECT id, doc.id, name FROM users WHERE name = 'Dup'")
// [map[doc.id:inner id:dup name:Dup]], nil
```

### edbe.QueryAs[T](q edbe.Querier, sql string, params ...any) ([]T, error)

Runs one statement on a `*edbe.DB` or a `*edbe.Tx` and returns each row as a `T`. The values
go from the engine's row into the `T` as the types they are: no map is made for a row and no
JSON is written or parsed. Parameters work as in `Query`.

```go
type Person struct {
	FullName string `json:"name"`
	Age      int    `json:"age"`
}

edbe.QueryAs[Person](tx, "SELECT name, age FROM users WHERE city = ? ORDER BY name", "M-001")
// [{A02 27} {M00001 32}], nil
```

| `T` | A row becomes |
| --- | --- |
| a struct, or a pointer to one | the struct, filled by column name |
| `map[string]any` | the row as `Query` returns it |
| any other type: `string`, `int64`, `float64`, `bool`, `[]byte`, `time.Time`, ... | its first column |

```go
edbe.QueryAs[string](db, "SELECT name FROM users ORDER BY name")   // [A02 M00001], nil
edbe.QueryAs[int64](db, "SELECT COUNT(*) FROM users")              // [2], nil
edbe.QueryAs[*Person](db, "SELECT name FROM users WHERE id = 'nobody'")   // [], nil
```

A column goes into the exported field of its name. A field's name is the one in its `json`
tag when it has one, so a type reads the columns that `Put` and `Insert` wrote its fields as;
`json:"-"` keeps a field out, and the fields of an embedded struct are the struct's own, as
for `encoding/json`. A field of exactly the column's name comes first, then one whose name
differs only in the case of its letters (`Name` takes the column `name`). In a join, give each
column a field's name with `AS`.

- A column with no field is skipped.
- A column that is `NULL`, or that the record does not have, leaves the field as it is in a
  new struct: the zero value, `nil` for a pointer. A pointer field tells `NULL` from zero.
  When `T` is the first column, a `NULL` there is the zero value of `T` too.
- A whole number (`3`, and `3.0`) goes into every integer type that holds it and into the
  floats; a number with a fraction into `float32` and `float64` only.
- Text goes into a `string`, and into a `time.Time` when it is RFC 3339; bytes go into a
  `[]byte`. The `id` column is text or a number as its collection has it.
- An object or an array is decoded by `encoding/json` into the field's own type: a struct, a
  slice, a map, `json.RawMessage`, `any`.
- A pointer field gets a new value. A type with `UnmarshalJSON` gets the value as JSON, one
  with `UnmarshalText` gets text.
- A field of type `any` holds the value as a map of `Query` would.

```go
type Address struct {
	Street string `json:"street"`
	City   string `json:"city"`
}
type Customer struct {
	ID      int64
	Name    string
	Joined  time.Time
	Address Address
	Tags    []string
	Balance float64
	Nick    *string
}

db.Execute("CREATE COLLECTION customers ID INTEGER;")   // nil
db.Insert("customers", map[string]any{"name": "K01", "joined": "2024-05-06T07:08:09Z", "balance": 12,
	"address": map[string]any{"street": "1 Main St", "city": "O-01"}, "tags": []string{"new", "eu"}})   // 1, nil
db.Insert("customers", map[string]any{"name": "L01", "nick": "L"})                                  // 2, nil

edbe.QueryAs[Customer](db, "SELECT * FROM customers ORDER BY id")
// [{1 K01 2024-05-06 07:08:09 +0000 UTC {1 Main St O-01} [new eu] 12 <nil>}
//  {2 L01 0001-01-01 00:00:00 +0000 UTC { } [] 0 0xc0000146e0}], nil     (the second Nick points at "L")
```

A value that does not fit the field's type is an `*edbe.ColumnError`, which names the column
and says what it holds. No rows are returned with it.

```go
edbe.QueryAs[Person](db, "SELECT name AS age FROM users")
// nil, edbe: column age holds text, which does not fit int
edbe.QueryAs[int8](db, "SELECT age * 10 FROM users")
// nil, edbe: column age * 10 holds 270, which does not fit int8
edbe.QueryAs[int](db, "SELECT age / 2.0 AS half FROM users WHERE id = 'a02'")
// nil, edbe: column half holds 13.5, which does not fit int
edbe.QueryAs[[]int](db, "SELECT tags FROM customers WHERE id = 1")
// nil, edbe: column tags holds an array, which does not fit []int: json: cannot unmarshal string into Go value of type int
```

```go
type ColumnError struct {
	Column string // the column's name: "age"
	Holds  string // what it holds: "text", "270", "13.5", "true", "bytes", "an object", "an array"
	Type   string // the Go type the value was to go into: "int"
	Err    error  // why, when encoding/json or the type's own unmarshaler refused it; errors.Unwrap gives it
}
```

No matches return an empty slice. An error returns a nil slice. For a result too large to
hold, use `Rows`. `edbe.StmtAs[T](stmt, params...)` is the same for a run of a
[prepared statement](#stmt).

### Get(key string) (map[string]any, error)

The record at the address `collection:id`, as a `GET` statement returns it: the `id` column
and every top-level field. A nil map when the record does not exist or a policy hides it. A
stored field called `id` is shadowed here too; read it with a query (`doc.id`, above).

```go
db.Get("users:m00001")   // map[age:32 city:M-001 id:m00001 name:M00001], nil
db.Get("users:nobody")   // nil, nil
db.Get("invoices:100")   // map[id:100 total:10], nil
db.Get("users:dup")      // map[id:dup name:Dup], nil
db.Get("m00001")         // nil, DB_ERR_INVALID_ARG: malformed record key (expected collection:id)
```

### Put(key string, doc any) error

Stores `doc` at the address `collection:id`, creating or replacing the record. `doc` is a map,
a struct, a slice, or JSON text as a `string`, `[]byte` or `json.RawMessage`; anything that
is not text is encoded with `encoding/json`. `Query("PUT collection:id ?", doc)` returns
`[map[id:...]]` for the same write.

```go
db.Put("users:m00001", map[string]any{"name": "M00001", "age": 31})   // nil
db.Put("users:m00001", `{"name":"M00001","age":32}`)                  // nil (replaced)

type User struct {
	Name string `json:"name"`
	Age  int    `json:"age"`
}
db.Put("users:s01", User{Name: "S01", Age: 40})   // nil
edbe.QueryAs[User](db, "SELECT name, age FROM users WHERE id = ?", "s01")
// [{S01 40}], nil
db.Get("users:s01")                               // map[age:40 id:s01 name:S01], nil
```

Text or bytes that are not JSON are stored as they are, as a bytes value, the way the C
`db_put` and the other bindings store them. Such a record has no fields; it reads back as one
column `value`, a `[]byte` of what was stored. JSON text that is not an object (`"42"`,
`"[1,2]"`) is stored as that value, also under `value`:

```go
db.Put("blobs:1", "not json")       // nil
db.Get("blobs:1")                   // map[id:1 value:[110 111 116 32 106 115 111 110]], nil
db.Put("blobs:2", []byte{0, 1})     // nil
db.Get("blobs:2")                   // map[id:2 value:[0 1]], nil
db.Put("blobs:4", "42")             // nil
db.Get("blobs:4")                   // map[id:4 value:42], nil
```

`Insert` takes documents only: text that is not JSON returns `DB_ERR_INVALID_ARG`.

`encoding/json` refuses NaN and infinities, so a document holding one is refused:
`db.Put("readings:2", map[string]any{"peak": math.Inf(1)})` returns
`DB_ERR_INVALID_ARG: parameter 2: json: unsupported value: +Inf`. A `float64` NaN bound
directly as a parameter is `NULL` ([parameters](#parameters)).

### Insert(collection string, doc any) (any, error)

Inserts `doc` with a generated id in the collection's declared kind: a UUIDv7 unless the
collection was created `ID INTEGER`. Returns the new record's id as the `id` column carries
it: a `string` for UUID collections, an `int64` for `ID INTEGER` ones.

```go
pid, err := db.Insert("projects", map[string]any{"name": "Docs"})
// 01a1d6ce-7313-7000-8fd4-6de4a5cdd3fe, nil  (a string)
db.Get("projects:" + pid.(string))
// map[id:01a1d6ce-7313-7000-8fd4-6de4a5cdd3fe name:Docs], nil

db.Execute("CREATE COLLECTION invoices ID INTEGER START 100;")   // nil
db.Insert("invoices", map[string]any{"total": 10})              // 100, nil  (an int64)
db.Insert("invoices", map[string]any{"total": 20})              // 101, nil

db.Insert("tags", map[string]any{"n": 1})        // tags was created ID STRING
// nil, DB_ERR_INVALID_ARG: collection tags has ID STRING: the id must be supplied
db.Insert("bad name", map[string]any{})
// nil, DB_ERR_INVALID_ARG: not a collection name: bad name
```

The address of an `ID INTEGER` record can be built with `%v`, and the id works as a parameter
as it is:

```go
b, _ := db.Insert("big", map[string]any{"n": 1})       // big is ID INTEGER START 1000000
fmt.Sprintf("big:%v", b)                               // "big:1000000"
db.Get(fmt.Sprintf("big:%v", b))                       // map[id:1000000 n:1], nil
db.Query("SELECT n FROM big WHERE id = ?", b)          // [map[n:1]], nil
```

INTEGER ids are capped at 2^53 - 1 (9007199254740991); generating the next id past the cap
returns `DB_ERR_LIMIT`. A refused insert uses up no id.

### Delete(key string) error

Removes the record at `collection:id` and its edges in both directions, and applies the
`ON DELETE` rule of every reference that names it. Returns `DB_ERR_NOT_FOUND` when the record
does not exist and `DB_ERR_CONSTRAINT` when a reference holds it back
([references](../../schemas.md#on-delete)).

```go
db.Delete("users:old")   // nil
db.Delete("users:old")   // DB_ERR_NOT_FOUND: no record users:old
```

### Begin(write bool) (*Tx, error)

Starts a transaction and returns a [Tx](#tx): a write transaction when `write` is true, else
a read transaction that pins a snapshot and refuses writes. The goroutine that calls `Begin`
stays on its OS thread until `Commit` or `Rollback`. See [transactions](transactions.md).

### BeginAs(write bool, label, principal string) (*Tx, error)

`Begin` with the transaction's label and principal set, in one call: what a server does for
each request. An empty `label` or `principal` keeps the handle's. See
[labels and principals](#labels-and-principals).

### Prepare(sql string) (*Stmt, error)

Parses a statement once and returns a [Stmt](#stmt) that runs it many times. A syntax error
is returned here.

### Labels and principals

A label restricts what statements may do to what it was granted; the principal is the record
key of the end user a transaction acts for, which row-level policies read as `@principal`
([permissions](../../permissions.md)):

| Call | Applies to |
| --- | --- |
| `db.BeginAs(write, label, principal)` | that transaction only; `""` keeps the handle's |
| `tx.SetLabel(label)` / `tx.SetPrincipal(principal)` | the rest of that transaction; `""` clears it for the transaction |
| `db.SetLabel(label)` / `db.SetPrincipal(principal)` | every later transaction and call on the `DB`, from every goroutine; `""` clears it |

```go
db.Execute("GRANT SELECT ON orders TO app WHERE user = @principal.id;")   // nil

tx, err := db.BeginAs(false, "app", "users:a02")   // tx, nil
tx.Query("SELECT user, total FROM orders")          // [map[total:5 user:a02]], nil  (the policy's rows)
tx.SetPrincipal("users:m00001")                     // nil
tx.Query("SELECT total FROM orders ORDER BY total") // [map[total:10] map[total:25]], nil
tx.SetLabel("")                                     // nil
tx.Query("SELECT COUNT(*) AS n FROM orders")        // [map[n:3]], nil  (no label: every row)
tx.Rollback()                                       // nil

db.SetLabel("app")                                  // nil
db.SetPrincipal("users:a02")                        // nil
db.Query("SELECT user, total FROM orders")          // [map[total:5 user:a02]], nil
db.Put("orders:4", map[string]any{"user": "a02", "total": 1})
// DB_ERR_DENIED: label 'app' may not insert into orders
db.SetLabel("")                                     // nil
db.SetPrincipal("")                                 // nil
db.Query("SELECT COUNT(*) AS n FROM orders")        // [map[n:3]], nil
```

A label or principal is a value, not SQL, so it needs no quoting; one that holds a NUL byte
returns `DB_ERR_INVALID_ARG: a label or principal cannot hold a NUL byte`. A `SET LABEL`
statement does the same from SQL; under a label it is refused, and only `db.SetLabel` clears
a label a statement set on the handle. The grants are plain SQL (`GRANT ...`, `REVOKE ...`).

`db.Label()`, `db.Principal()`, `tx.Label()` and `tx.Principal()` read them back.

### Raw values and keys

| Call | Returns | Notes |
| --- | --- | --- |
| `GetRaw(key)` | `[]byte, bool, error` | the stored value as JSON text; `false` when there is none |
| `PutRaw(key, value)` | `error` | stores the bytes as they are, through the key-value call |
| `InsertRaw(collection, json)` | `string, error` | `Insert` of JSON text; the new id as text |

A parameter of type `edbe.Key` binds as a record address (`collection:id`), where a `string`
binds as text.

### Rows

`Rows(sql, params...)` on a `DB`, `Tx` or `Stmt` reads the last statement's rows one at a time,
without holding them all:

```go
rows, err := db.Rows("SELECT name, age FROM users ORDER BY age")   // rows, nil
for rows.Next() {
	m, _ := rows.Map()        // map[age:27 name:A02], then map[age:32 name:M00001]
	v, _ := rows.Value(0)     // "A02", then "M00001"
}
rows.Err()                    // nil
rows.Columns()                // [name age]
rows.Close()                  // nil
```

`rows.Map()` is the row as `Query` returns one, and `rows.Columns()` the names of the row it
is at: with `SELECT *` each record's own. `rows.Value(i)` is one column as
[`Stmt.Column`](#stmt) gives it: an object or an array as its JSON text, a
`json.RawMessage`. `rows.JSON()` is the current row's JSON text. A `Stmt` is held by its
`Rows` until `Close`. `QueryJSON` returns the rows as one JSON array.

### Statistics and maintenance

| Call | Returns | Meaning |
| --- | --- | --- |
| `db.Stats()` | `Stats, error` | page reads and writes, scans, seeks, queries, commits, rollbacks, free pages, file size, readers, oldest snapshot |
| `db.StatsReset()` | | zero the counters |
| `db.IndexSeeks(index)` | `uint64` | seeks one index served |
| `db.Analyze()` | `error` | refresh the planner's statistics |
| `db.Check()` | `json.RawMessage, error` | the integrity report |
| `db.Compact(dest)` | `error` | write a compacted copy to `dest` |
| `db.Checkpoint()` | `error` | copy the write-ahead log into the file |
| `db.Interrupt()` / `tx.Interrupt()` | | stop the running statement with `DB_ERR_INTERRUPTED` |

### Journal and replicas

Open the writable primary file with `edbe.Options{Journal: true, Exclusive: true}`.
Seed the replica with `SnapshotCopy`, then open the copy with `Replica: true`
and apply entries in order.

| Call | Returns | Meaning |
| --- | --- | --- |
| `db.JournalInfo()` | `JournalInfo, error` | generation, first and last txid, term |
| `db.JournalRead(after, maxBytes)` | `[]byte, error` | whole entries after txid `after` |
| `edbe.SplitJournal(buf)` | `[][]byte` | the entries of a read |
| `edbe.JournalEntryTxid(entry)` | `txid, term uint64` | |
| `edbe.JournalEntryPayload(entry, pageSize)` | `[]byte, error` | the bytes `tx.SetPayload` attached |
| `edbe.JournalEntryChanges(entry, pageSize)` | `[]Change, error` | what the commit changed ([change sets](#change-sets)); `nil` when the entry carries none |
| `replica.JournalApply(entry)` | `uint64, error` | the applied txid |
| `db.JournalTruncate(keepAfter)` / `db.JournalSetTerm(term)` | `error` | |
| `db.SnapshotCopy(dest)` | `uint64, error` | a consistent copy and its txid |

### Change sets

`db.SetCommitHook(fn, deletedDocs)` calls `fn(txid, changes)` once each commit is durable, on
the committing goroutine; `nil` removes it. A `Change` is `Kind` (`"insert"`, `"update"`,
`"delete"`, `"collection"` past 10,000 records in one transaction, `"schema"`, `"grants"`,
`"edges"`), `Collection`, `ID` (the bare id as text), `IntegerID` (an `ID INTEGER` collection)
and `Doc` (a delete's document, with `deletedDocs`). Each record appears once, as the net
difference the commit made; `fn` must not start a transaction on the handle.

```go
db.SetCommitHook(func(txid uint64, changes []edbe.Change) {
	for _, c := range changes {
		fmt.Println(txid, c.Kind, c.Collection, c.ID, c.IntegerID, string(c.Doc))
	}
}, true)                                                     // nil
db.Execute(`CREATE COLLECTION items ID INTEGER;`)
// 1 schema   false
db.Execute(`BEGIN; INSERT INTO items (doc) VALUES ({"n":1}); DELETE items:1; INSERT INTO items (doc) VALUES ({"n":2}); COMMIT;`)
// 2 insert items 2 true                (items:1 came and went inside the commit)
db.Execute(`DELETE items:2`)
// 3 delete items 2 true {"n":2}
```

### Worker pool

`db.Submit(sql, params...)` runs a statement on the engine's threads and returns a `*Job`:
`job.Wait()` gives its rows, `job.WaitJSON()` the rows' JSON, `job.Done()` a channel closed at
the end, `db.Cancel(job.ID)` stops it. `PoolStart(threads)`, `PoolStop()` and `PoolStats()`
manage the pool; `Submit` starts it by itself. A job's rows reach Go as JSON, so `Wait`
decodes them from it ([rows and values](#rows-and-values)).

### Maintenance and version

| Call | Returns | Meaning |
| --- | --- | --- |
| `db.Execute("ANALYZE;")` | `nil` | refresh the statistics the choice between indexes relies on |
| `db.Query("EXPLAIN SELECT ...")` | rows | how a query would be answered ([diagnostics](../../query-language.md#diagnostics)) |
| `db.Query("SHOW COLLECTION invoices;")` | rows | `[map[definition:map[fields:[] id:map[kind:integer start:100] indexes:[] name:invoices strict:false]]]` |
| `db.Close()` | `error` | Finalizes idle prepared statements and closes the handle. Returns `nil` if already closed. An active call, transaction or reader can return `DB_ERR_BUSY`. Finish the work and retry. The database stays usable, but statements already finalized stay closed. Calls on a closed database return `DB_ERR_INVALID_ARG`. |
| `edbe.Version()` | `string` | the engine's version, `"0.1.11"` (`""` when the library cannot load) |
| `edbe.ABIVersion()` | `(major, minor int)` | the engine's C ABI version, `1, 13` |
| `edbe.Backend()` | `string` | `"static"` (linked with cgo) or `"purego"` |

## Tx

Returned by `Begin` and `BeginAs`. See [transactions](transactions.md) for the model.

| Method | Returns | Notes |
| --- | --- | --- |
| `Execute(sql, params...)` | `error` | statements inside the transaction; rows discarded; a script without parameters |
| `Query(sql, params...)` | `[]map[string]any, error` | same shapes as `DB.Query`; sees the transaction's own writes |
| `Get(key)` / `Put(key, doc)` / `Insert(collection, doc)` / `Delete(key)` | as on `DB` | inside the transaction |
| `Prepare(sql)` | `*Stmt, error` | a [statement](#stmt) that runs in the transaction; it is closed when the transaction ends |
| `SetLabel(label)` / `SetPrincipal(principal)` | `error` | for the rest of this transaction ([labels and principals](#labels-and-principals)) |
| `Rows`, `QueryJSON`, `GetRaw`, `PutRaw`, `InsertRaw`, `Interrupt` | as on `DB` | inside the transaction |
| `SetPayload(data)` | `error` | bytes the commit's journal entry carries |
| `Writable()` | `bool` | a write transaction |
| `Commit()` | `error` | makes the writes visible, and durable per `Mode`, and ends the transaction. A commit that fails returns the engine's reason and ends the transaction too |
| `Rollback()` | `error` | discards every write and any INTEGER ids generated inside, and ends the transaction |

After `Commit` or `Rollback`, every method returns
`DB_ERR_TX_STATE: the transaction has ended`, `Commit` and `Rollback` included, so
`defer tx.Rollback()` is safe after a `Commit`.

```go
tx, _ := db.Begin(true)
tx.Execute(`PUT users:c1 {"name":"C1"};`)               // nil
tx.Query("SELECT name FROM users WHERE id = 'c1'")      // [map[name:C1]], nil  (sees its own write)
db.Get("users:c1")                                      // nil, nil  (not committed yet)
tx.Commit()                                             // nil
tx.Rollback()                                           // DB_ERR_TX_STATE: the transaction has ended
```

## Stmt

Returned by `DB.Prepare` and `Tx.Prepare`: a statement parsed once and run many times. The
values bind to its placeholders as [parameters](#parameters) do.

| Method | Returns | Notes |
| --- | --- | --- |
| `Query(params...)` | `[]map[string]any, error` | one run; the rows as `DB.Query` returns them |
| `edbe.StmtAs[T](stmt, params...)` | `[]T, error` | one run; each row as a `T`, as [`edbe.QueryAs`](#edbequeryastq-edbequerier-sql-string-params-any-t-error) returns them |
| `Exec(params...)` | `error` | one run; rows discarded |
| `RunMany(rows [][]any)` | `[]map[string]any, error` | one run per list of parameters, in one call into the engine and, on a statement of a `DB`, one transaction; the rows of every run, in order, decoded from JSON |
| `ExecMany(rows [][]any)` | `int64, error` | one run per list of parameters and no rows back: how many records the runs wrote. One call into the engine and, on a statement of a `DB`, one transaction. The values go to the engine as the types they are, with no JSON of the batch |
| `QueryJSON(params...)` / `RunJSON(params...)` | `json.RawMessage` / `[]byte`, `error` | the rows as one JSON array; `RunJSON`'s bytes are the engine's, valid until the next call on the statement |
| `Rows(params...)` | `*Rows, error` | [rows](#rows) one at a time |
| `Bind(params...)`, `BindName(name, value)` | `error` | bind for `Step` |
| `Step()` | `bool, error` | the next row: `true` at a row, `false` at the end |
| `Columns()`, `Column(i)`, `ColumnField(i, path)`, `RowJSON()` | | the current row's names, a value, a field inside a value (`nil` when missing), its JSON |
| `Reset()` | `error` | back to the start, with nothing bound |
| `SetLabel(label)` / `SetPrincipal(principal)` | `error` | the label / principal this statement runs and reads its rows as, over its transaction's or handle's (`""` is none: the system); the transaction's own are left as they are |
| `ClearActor()` | `error` | the transaction's or handle's label and principal again |
| `Close()` | `error` | releases the statement; `nil` again on a closed one |

```go
ins, err := db.Prepare("INSERT INTO invoices (doc) VALUES (?)")   // ins, nil
ins.Query(map[string]any{"total": 30})                            // [map[id:102]], nil
ins.Exec(map[string]any{"total": 40})                             // nil
ins.RunMany([][]any{{map[string]any{"total": 50}}, {map[string]any{"total": 60}}})
// [map[id:104] map[id:105]], nil
ins.RunMany([][]any{{map[string]any{"total": 70}}, {map[string]any{"total": 80}, 1}})
// nil, DB_ERR_INVALID_ARG: parameter list 2 is not an array of the statement's 1 values
ins.Close()                                                       // nil
ins.Query(map[string]any{"total": 1})
// nil, DB_ERR_INVALID_ARG: the statement is closed

sel, _ := db.Prepare("SELECT id, total FROM invoices WHERE total >= ? ORDER BY id")
sel.Query(55)                   // [map[id:105 total:60]], nil
edbe.StmtAs[struct{ ID, Total int64 }](sel, 55)   // [{105 60}], nil
edbe.StmtAs[int64](sel, 55)                       // [105], nil  (the first column)
sel.RunMany([][]any{{80}, {30}})
// [map[id:102 total:30] map[id:103 total:40] map[id:104 total:50] map[id:105 total:60]], nil
```

Each list given to `RunMany` holds one value for each placeholder. The lists cross into the
engine as one JSON array, so a value is bound as `encoding/json` writes it: numbers, strings,
`true`, `false` and `nil` as they are, maps, structs and slices as documents (and a `[]byte` as
its base64 text, unlike a parameter of `Query`). On a statement of a `DB` a batch that writes
is one transaction, committed once: a run that fails ends the call with its error and nothing
of the batch is kept. In the example, the second list of the failed call has two values, so
the first list (`total` 70) was not inserted either. On a statement of a transaction, or
under the handle's `BEGIN`, the runs before the failing one stay in that transaction, which
goes on. The rows come back as one JSON array too ([rows and values](#rows-and-values)).

`ExecMany` is the batch for a caller that needs no rows back. It returns how many records the
runs wrote: one for each `INSERT`, `PUT` and `DELETE` by key, what an `UPDATE` or `DELETE FROM`
affected. A number, a string, a `bool` and a `[]byte` are handed to the engine as they are
(a `[]byte` is stored as those bytes); a map, struct or slice is still a document. A list
holds at most one value for each placeholder, and a missing one is `NULL`. Write the
statement with a field list, so each value is one field and no JSON is made
([INSERT with a field list](../../query-language.md#insert-into-collection-field--values--)).
The batch is one transaction as `RunMany`'s is, committed once:
on a statement of a `DB`, a run that fails ends the call with its error, nothing of the batch
is kept and the count is 0. On a statement of a transaction the runs before the failing one
stay in it, and the count returned with the error is theirs. The whole batch crosses into
the engine in one piece, so its values are in memory once more for the length of the call.

```go
db.Execute("CREATE COLLECTION things ID INTEGER (kind TEXT NOT NULL);")          // nil
put, err := db.Prepare("INSERT INTO things (id, kind, hp, blob) VALUES (?, ?, ?, ?)")   // put, nil
put.ExecMany([][]any{{1, "door", 10.5, []byte{1, 2}}, {2, "key"}})               // 2, nil
put.ExecMany([][]any{{3, "wolf"}, {4, nil}, {5, "bat"}})
// 0, DB_ERR_CONSTRAINT: constraint: things.kind must not be null     (things:3 is not kept)
db.Query("SELECT * FROM things ORDER BY id")
// [map[blob:[1 2] hp:10.5 id:1 kind:door] map[id:2 kind:key]], nil
hit, _ := db.Prepare("UPDATE things SET hp = ? WHERE kind = ?")
hit.ExecMany([][]any{{9, "door"}, {9, "nothing"}})                               // 1, nil

tx, _ := db.Begin(true)
add, _ := tx.Prepare("INSERT INTO things (id, kind) VALUES (?, ?)")
add.ExecMany([][]any{{3, "wolf"}, {4, nil}, {5, "bat"}})
// 1, DB_ERR_CONSTRAINT: constraint: things.kind must not be null     (things:3 is in the transaction)
tx.Query("SELECT id FROM things ORDER BY id")                 // [map[id:1] map[id:2] map[id:3]], nil
tx.Commit()                                                   // nil
```

A statement from `DB.Prepare` may be used from any goroutine, one call at a time, until
`Close` or the `DB`'s `Close`. A statement from `Tx.Prepare` runs in the transaction, belongs
to its goroutine and is closed when the transaction ends; after that every call returns
`DB_ERR_TX_STATE: the transaction has ended`.

## Error

`edbe.StatusOf(err error) int` looks through wrapped errors with `errors.As`. It
returns the engine status or zero for `nil` and other errors. `edbe.IsStatus(err error,
status int) bool` checks a nonzero status. For example, `edbe.IsStatus(err, edbe.StatusBusy)`
also works after `fmt.Errorf("save: %w", err)`. Check `err == nil` for success.
See [status names and retry guidance](errors.md).

```go
type Error struct {
	Status  int    // the engine's negative status: edbe.StatusInvalidArg, -3
	Name    string // "DB_ERR_INVALID_ARG"
	Message string // the engine's message, or the package's when the engine gives none
	Pos     int    // the byte offset in the SQL text the error points at, -1 when none
}
```

`err.Error()` is `"<Name>: <Message>"`. Every status has a constant (`edbe.StatusNotFound`,
`edbe.StatusConflict`, ...); the statuses and the handling patterns are in
[errors](errors.md).

## Parameters

Values passed after the SQL bind to the placeholders in order: the first `?` is the first
value. Fewer values leave the rest `NULL`; more return
`DB_ERR_INVALID_ARG: more values bound than the statement has placeholders`. In a script,
each statement numbers its own placeholders from 1, so every statement's first `?` takes the
first value:

```go
db.Execute("PUT x:1 ?; PUT x:2 ?;", map[string]any{"a": 1})   // nil
db.Query("SELECT id, a FROM x")                               // [map[a:1 id:1] map[a:1 id:2]], nil
```

| Go value | Bound as |
| --- | --- |
| `nil` | `NULL` |
| `bool` | boolean |
| `int`, `int8` ... `int64`, `uint8` ... `uint32` | 64-bit integer; also the id of an `ID INTEGER` record (`WHERE id = ?` with `100`) |
| `uint`, `uint64` | unsigned 64-bit integer |
| `float32`, `float64` | double; NaN and infinities are `NULL`; a whole `float64` is also an `ID INTEGER` id |
| `string` | string; also bare ids (`WHERE id = ?` with `"m00001"`), addresses (`LINK ? ->t-> ?` with `"users:m00001"`) and the start of a traversal (`FROM ?->owns`, `FROM ?<-owns`) |
| `[]byte` | bytes; a row holds them as a `[]byte` again |
| `json.RawMessage` | JSON text, bound as a document |
| anything else | encoded with `encoding/json` and bound as a document: maps, structs, slices (`PUT coll ?`, vector arguments to `distance()`) |

```go
db.Query("SELECT ? AS n, ? AS b, ? AS f, ? AS s, ? AS j FROM readings", nil, true, 1.5, "x", []any{1, "a"})
// [map[b:true f:1.5 j:[1 a] n:<nil> s:x]], nil
db.Query("SELECT ? AS a, ? AS b FROM readings", math.NaN(), 1.5)
// [map[a:<nil> b:1.5]], nil
db.Query("SELECT ? AS a FROM readings", struct{ X int `json:"x"` }{3})
// [map[a:map[x:3]]], nil
db.Query("SELECT ? AS a FROM readings", 1, 2)
// nil, DB_ERR_INVALID_ARG: more values bound than the statement has placeholders
db.Query("SELECT ? AS a FROM readings", make(chan int))
// nil, DB_ERR_INVALID_ARG: parameter 1: json: unsupported type: chan int
```

A parameter is a value, never SQL text: it cannot name a collection or a field. A `:name`
placeholder is bound by position like a `?` (placeholders are numbered in order of first
appearance), since there is no call that binds by name:

```go
db.Query("SELECT name FROM users WHERE city = :city AND age > ?", "M-001", 30)
// [map[name:M00001]], nil
```

A comparison with `id` is typed by the collection. In an `ID INTEGER` collection `WHERE id = ?`
finds record 100 with the number `100` (or `100.0`) and nothing with the text `"100"`; in a
UUID or `ID STRING` collection the id compares exactly as a string (`"m00001"` matches,
`"users:m00001"` and the number `7` do not).

```go
db.Query("SELECT total FROM invoices WHERE id = ?", 100)             // [map[total:10]], nil
db.Query("SELECT total FROM invoices WHERE id = ?", "100")           // [], nil
db.Query("SELECT name FROM users WHERE id = ?", "m00001")            // [map[name:M00001]], nil
db.Query("SELECT name FROM users WHERE id = ?", "users:m00001")      // [], nil
```

## Rows and values

`Query`, `Get` and `Rows.Map` read a row's values out of the engine as the types they are;
nothing is written as JSON and parsed again. A map holds:

| The record holds | Go value |
| --- | --- |
| `NULL`, or the record has no such field | `nil` |
| `true`, `false` | `bool` |
| a whole number | `int64`; a `uint64` past the `int64` range |
| a number with a fraction, or stored as one (`1.5`, `2.0`, `1e20`) | `float64` |
| text | `string` |
| bytes | `[]byte` |
| an object, an array | `map[string]any`, `[]any`: what `encoding/json` makes of it, a number inside an `int64` when whole, a `uint64` past its range, else a `float64` |
| the `id` column | `string`, or `int64` in an `ID INTEGER` collection |

Integers keep every digit:

```go
db.Put("nums:1", map[string]any{"big": uint64(9007199254740993), "max": uint64(18446744073709551615),
	"f": 1.5, "whole": json.RawMessage("2.0"), "nested": map[string]any{"a": []any{1, 2.5}}})   // nil
db.Get("nums:1")
// map[big:9007199254740993 f:1.5 id:1 max:18446744073709551615 nested:map[a:[1 2.5]] whole:2], nil
// (big an int64, max a uint64, f, whole and 2.5 float64, 1 an int64)
db.Execute("UPDATE nums SET raw = ? WHERE id = '1'", []byte("ab"))   // nil
db.Query("SELECT raw FROM nums")                                     // [map[raw:[97 98]]], nil
```

A map has no order, so the order of the select list is not kept (`fmt` prints keys sorted).
The `id` column is the record's own id (`"m00001"`, `100`), never the address; `collection`
is available as a column on request.

Two calls get their rows from the engine as JSON and decode that: `Stmt.RunMany` and
`Job.Wait`. JSON has one kind of number and no bytes, so there a number without a fraction is
an `int64` however it was stored, and bytes are hexadecimal text:

```go
sel, _ := db.Prepare("SELECT whole, raw FROM nums WHERE f = ?")
sel.Query(1.5)                   // [map[raw:[97 98] whole:2]], nil    (whole a float64)
sel.RunMany([][]any{{1.5}})      // [map[raw:6162 whole:2]], nil       (whole an int64)
```

For structs, `edbe.QueryAs[T]` fills a `[]T` from the same values, by the names in the JSON
tags that `Put` and `Insert` write a type's fields under. For joins, use `AS` to give each
selected column a name that matches a field or tag. See the
[task tracker example](examples.md#1-a-task-tracker-collections-ids-crud).

## Usage guidance

- Bind data values as parameters instead of building SQL with string formatting: a text
  that is run again is not parsed again ([Query](#querysql-string-params-any-mapstringany-error)),
  and one with the values written into it is new every time.
- Prepare a statement you run many times, and load rows in batches with `RunMany`.
- Use `Begin(true)` when several changes must succeed together, and keep write transactions
  short.
- Use `Begin(false)` when several queries must observe one snapshot.
- End every transaction, and close the `DB` when finished.
