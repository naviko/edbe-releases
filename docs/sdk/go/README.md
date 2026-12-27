# Go SDK

**edbe 0.1.9 (Alpha)**

[Best practices · Store scores and load a typed leaderboard](best-practices.md)

The Go package carries the engine for Linux (x64, ARM64) and macOS (Intel, Apple silicon),
compiled: nothing of edbe is compiled when you build. How the engine is reached depends on
the build:

| Build | Engine | `edbe.Backend()` |
| --- | --- | --- |
| cgo on (Go's default where a C toolchain is installed) | the static library, linked into your program: one binary that loads and writes nothing at run time | `"static"` |
| `CGO_ENABLED=0`, or `-tags edbe_purego` | the shared library, loaded through purego; written to the user's cache directory at the first `Open`, or the file `EDBE_LIBRARY` names | `"purego"` |

The API is the same either way and covers the whole C ABI: documents and queries, streaming
rows, prepared statements, transactions with labels and principals, statistics and
maintenance, the commit journal and replicas, and the worker pool ([API](api.md)).

## Install

```sh
go get github.com/naviko/edbe-releases/go@v0.1.9
```

Or download `edbe-go-0.1.9.tar.gz` from the releases, unpack it, and point your module at it:

```sh
go mod edit -require=github.com/naviko/edbe-releases/go@v0.1.9 -replace=github.com/naviko/edbe-releases/go=./edbe-go-0.1.9
```

```go
import edbe "github.com/naviko/edbe-releases/go"
```

Requirements: Go 1.21+, 64-bit Linux or macOS.

## Open a database

```go
db, err := edbe.Open("app.edbe")                              // file, created if missing
mem, err := edbe.Open(":memory:")                             // lives only in this process
fast, err := edbe.Open("app.edbe", edbe.Options{Mode: "fast"}) // "default", "durable" or "fast"
defer db.Close()
```

The modes are described in [storage and durability](../../storage.md#durability-modes). A
`DB` may be used from many goroutines.

## A first program

Each comment shows every value the call returns, as `fmt` prints it (`%v`), with `nil` for a
nil error, map or slice. Generated UUIDs differ on every run.

```go
package main

import (
	"fmt"

	edbe "github.com/naviko/edbe-releases/go"
)

func main() {
	db, err := edbe.Open("app.edbe")
	if err != nil {
		panic(err)
	}
	defer db.Close()

	// Explicit ids: the address collection:id, created or replaced.
	db.Put("users:m00001", map[string]any{"name": "M00001", "city": "M-001", "age": 31}) // nil

	// Generated ids: the engine picks a UUIDv7 unless the collection was declared otherwise.
	// A reference to a record in a known collection stores the bare id.
	project, err := db.Insert("projects", map[string]any{"name": "Docs", "owner": "m00001"})
	// 01a1d6cd-fbc0-7000-84e3-8c36057e5508, nil

	// Use a struct when you know the fields. Each ? binds one argument in order.
	type Named struct{ Name string }
	edbe.QueryAs[Named](db, "SELECT name FROM users WHERE city = ?", "M-001")
	// [{M00001}], nil

	// PUT and INSERT statements return the record's id as a row.
	db.Query(`PUT users:a02 {"name":"A02","city":"M-001"};`)
	// [map[id:a02]], nil

	// Relations are edges between addresses; a traversal follows them.
	db.Execute("LINK users:m00001 ->owns-> ?", "projects:"+project.(string)) // nil
	edbe.QueryAs[Named](db, "SELECT name FROM users:m00001->owns")
	// [{Docs}], nil

	// Get takes the address and returns the record as a GET statement does: its id and fields.
	db.Get("projects:" + project.(string))
	// map[id:01a1d6cd-fbc0-7000-84e3-8c36057e5508 name:Docs owner:m00001], nil

	// Lookups on id take the bare id, so a reference field joins directly.
	edbe.QueryAs[Named](db, "SELECT p.name AS name FROM projects p JOIN users u ON u.id = p.owner WHERE u.id = ?", "m00001")
	// [{Docs}], nil

	// Several writes, one commit.
	tx, err := db.Begin(true)
	tx.Execute("UPDATE users SET age = age + 1 WHERE id = ?", "m00001")    // nil
	tx.Insert("events", map[string]any{"kind": "birthday", "user": "m00001"})
	// 01a1d6cd-fbc2-7000-af09-75dba9d1f881, nil
	tx.Commit() // nil

	fmt.Println(db.Get("users:m00001"))
	// map[age:32 city:M-001 id:m00001 name:M00001], nil
}
```

For dynamic fields, use `Query`. It returns `[]map[string]any`, and `fmt` prints
map keys in sorted order. A value is the type the record holds: whole numbers are `int64`
(`uint64` past its range), other numbers `float64`, bytes a `[]byte`, a nested object or
array a `map[string]any` or `[]any`.

## Typed queries

Use `edbe.QueryAs[T]` with a database or transaction to get a slice of structs.
It fills a field from the column of its name, by the same JSON tags as `Put` and `Insert`,
with no JSON in between: a row's values go into the fields as the types they are. A value
that does not fit its field (text for an `int`) is an `*edbe.ColumnError` naming the column.
A `T` that is not a struct, such as `string` or `int64`, is the first column.

```go
type User struct {
    ID   string `json:"id,omitempty"`
    Name string `json:"name"`
    Age  int    `json:"age"`
}

users, err := edbe.QueryAs[User](db,
    "SELECT id, name, age FROM users WHERE city = ?", "M-001")
if err != nil {
    return err
}
for _, user := range users {
    fmt.Println(user.ID, user.Name, user.Age)
}
```

## Records and queries

```go
db.Put("users:a01", map[string]any{"name": "A01", "city": "O-01"})   // nil
db.Put("users:b2", `{"name":"B2","city":"R-01"}`)                     // nil: JSON text works too

db.Get("users:a01")      // map[city:O-01 id:a01 name:A01], nil
db.Get("users:nobody")   // nil, nil

db.Query("SELECT * FROM users WHERE city = ?", "O-01")   // [map[city:O-01 id:a01 name:A01]], nil

db.Execute("CREATE COLLECTION invoices ID INTEGER START 100;")   // nil
db.Insert("invoices", map[string]any{"total": 10})              // 100, nil  (an int64)

db.Delete("users:b2")    // nil
```

`?` binds parameters in order: `nil`, `bool`, integers, floats, `string`, `[]byte`, and
anything `encoding/json` encodes (bound as a JSON document). In typed queries, choose field types that
match the selected values. `Execute` without
parameters runs a script of several statements.

A statement run many times is prepared once; `RunMany` runs it for a batch of parameter lists
in one call and one transaction:

```go
ins, err := db.Prepare("INSERT INTO invoices (doc) VALUES (?)")      // ins, nil
ins.RunMany([][]any{{map[string]any{"total": 20}}, {map[string]any{"total": 30}}})
// [map[id:101] map[id:102]], nil
ins.Close()                                                          // nil
```

## Transactions

```go
tx, err := db.Begin(true)                                          // true: a write transaction
tx.Put("users:c1", map[string]any{"name": "C1", "city": "O-01"})   // nil
edbe.QueryAs[struct{ N int64 }](tx, "SELECT COUNT(*) AS n FROM users WHERE city = ?", "O-01") // [{2}], nil
tx.Commit()                                                         // nil; Rollback() discards
```

A transaction belongs to the goroutine that began it until `Commit` or `Rollback`. A
transaction used after it ended returns `DB_ERR_TX_STATE`. `db.BeginAs(write, label,
principal)` begins one that runs under a label and acts for an end user
([permissions](api.md#labels-and-principals)).

## Errors

Every error from the engine is an `*edbe.Error`:

```go
_, err := db.Query("SELECT FROM")
var e *edbe.Error
errors.As(err, &e)                // true
e.Name                            // "DB_ERR_SYNTAX"
e.Status == edbe.StatusSyntax     // true
e.Message                         // "unexpected keyword"
e.Pos                             // 7: the byte offset in the SQL text
```

## Version

```go
edbe.Version()      // "0.1.9"
edbe.ABIVersion()   // 1, 12
```

## Next

- [API reference](api.md) for every function and method.
- [Transactions](transactions.md) before writing anything concurrent.
- [Errors](errors.md) for every status and how to handle it.
- [Examples](examples.md) for whole programs.
