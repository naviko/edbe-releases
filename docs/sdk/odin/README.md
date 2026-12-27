# Odin SDK

**edbe 0.1.9 (Alpha)**

[Best practices · Load the next scene from a graph](best-practices.md)

The Odin package `edbe` declares the engine's C API for Odin, with helpers, and links the
engine from the static library in its folder. Download the archive for your platform:
`edbe-odin-0.1.9-<platform>.tar.gz`, where `<platform>` is `linux_amd64`, `linux_arm64`,
`darwin_amd64` or `darwin_arm64`.

## Install

Unpack the archive and put its `edbe` folder (`edbe.odin` and `libedbe.a`) beside your
program, or anywhere a collection reaches:

```sh
tar xzf edbe-odin-0.1.9-<platform>.tar.gz
cp -R edbe-odin-0.1.9-<platform>/edbe ./edbe
```

```odin
import edbe "edbe"
```

## Open a database

```odin
db, st := edbe.open("app.edbe")         // file, created if missing; st is .OK
mem, _ := edbe.open(":memory:")         // lives only in this process
fast, _ := edbe.open("app.edbe", .Fast) // .Default, .Durable or .Fast
defer edbe.close(db)
```

The modes are described in [storage and durability](../../storage.md#durability-modes).

## A first program

Every comment shows the complete value the call returns, a typed row as `fmt.println` prints
it. Generated UUIDs differ on every run.

```odin
package main

import "core:fmt"
import edbe "edbe"

User :: struct {
	id:   string,
	name: string,
	city: string,
	age:  Maybe(int), // nil for a user without one
}

main :: proc() {
	db, _ := edbe.open("app.edbe")    // a handle, .OK
	defer edbe.close(db)              // .OK

	// Explicit ids: the address collection:id, created or replaced.
	edbe.put(db, "users:m00001", `{"name":"M00001","city":"M-001","age":31}`)   // .OK

	// Generated ids: INSERT returns the new record's id as a row, read here as one value.
	ids, _ := edbe.query_as(db, string, "INSERT INTO projects (doc) VALUES (?)", edbe.JSON(`{"name":"Docs","owner":"m00001"}`))
	// ["01a1d6cf-7bd4-7000-8397-92d705ba456b"], .OK
	defer delete(ids)
	project := ids[0]                 // "01a1d6cf-7bd4-7000-8397-92d705ba456b"

	// ? binds the extra arguments in order. Rows come as a struct of yours, filled by column name,
	users, _ := edbe.query_as(db, User, "SELECT * FROM users WHERE city = ?", "M-001")
	// [User{id = "m00001", name = "M00001", city = "M-001", age = 31}], .OK
	delete(users)                     // the rows and their text are one allocation

	// or as the text of one JSON array.
	edbe.query(db, "SELECT name FROM users WHERE city = ?", "M-001")   // `[{"name":"M00001"}]`, .OK

	// PUT and INSERT statements return the record's id as a row.
	edbe.query(db, `PUT users:a02 {"name":"A02","city":"M-001"};`)     // `[{"id":"a02"}]`, .OK

	// Relations are edges between addresses; a traversal follows them.
	edbe.query(db, "LINK users:m00001 ->owns-> ?", fmt.tprintf("projects:%s", project))   // `[]`, .OK
	edbe.query_as(db, string, "SELECT name FROM users:m00001->owns")                      // ["Docs"], .OK

	// get takes the address and returns the record as GET shows it, with its id.
	edbe.get(db, fmt.tprintf("projects:%s", project))
	// `{"id":"01a1d6cf-7bd4-7000-8397-92d705ba456b","name":"Docs","owner":"m00001"}`, .OK

	// Lookups on id take the bare id, so a reference field joins directly.
	edbe.query(db, "SELECT p.name FROM projects p JOIN users u ON u.id = p.owner WHERE u.id = ?", "m00001")
	// `[{"p.name":"Docs"}]`, .OK

	// Several writes, one commit.
	tx: edbe.Tx
	edbe.begin(db, .Write, &tx)                                                         // .OK
	edbe.tx_query(tx, "UPDATE users SET age = age + 1 WHERE id = ?", "m00001")         // `[{"affected":1}]`, .OK
	edbe.tx_query(tx, "INSERT INTO events (doc) VALUES (?)", edbe.JSON(`{"kind":"birthday","user":"m00001"}`))
	// `[{"id":"01a1d6cf-7bd5-7000-9d47-a65535009e01"}]`, .OK
	edbe.commit(&tx)                                                                    // .OK; tx is nil now

	edbe.query_as(db, User, "SELECT * FROM users ORDER BY name")
	// [User{id = "a02", name = "A02", city = "M-001", age = nil}, User{id = "m00001", name = "M00001", city = "M-001", age = 32}], .OK
}
```

## Records and queries

Documents go in as JSON text (`put` stores any other text as bytes). Rows come back as
values of a type of yours (`query_as`), column by column whatever the columns are (`rows`,
or a prepared statement, then `rows_next`), or as the text of one JSON array (`query`),
allocated with the context allocator.

```odin
edbe.put(db, "users:a01", `{"name":"A01","city":"O-01"}`)   // .OK
edbe.get(db, "users:a01")      // `{"id":"a01","city":"O-01","name":"A01"}`, .OK
edbe.get(db, "users:nobody")   // "", .OK

edbe.put(db, "notes:1", "hello")   // .OK: not JSON, so stored as bytes
edbe.get(db, "notes:1")            // `{"id":"1","value":"68656c6c6f"}`, .OK

edbe.query(db, "SELECT name FROM users WHERE city = ?", "O-01")   // `[{"name":"A01"}]`, .OK
```

`query_as` fills a struct by column name, or reads one value a row from the first column. A
number, a bool, text and bytes arrive as what they are, with no JSON written or parsed; a
column that is `NULL` or not there leaves its field zero (a `Maybe` field `nil`), and a value
that does not fit its field is an error that names the column. The rows and their text are
one allocation: `delete(rows)` frees all of it.

```odin
User :: struct {
	id:   string,
	name: string,
	city: string,
	age:  Maybe(int),
}

users, st := edbe.query_as(db, User, "SELECT * FROM users WHERE city = ?", "O-01")
// [User{id = "a01", name = "A01", city = "O-01", age = nil}], .OK
delete(users)

edbe.query_as(db, string, "SELECT name FROM users WHERE city = ?", "O-01")   // ["A01"], .OK
edbe.query_as(db, int, "SELECT COUNT(*) FROM users")                         // [1], .OK
edbe.query_as(db, int, "SELECT name FROM users")
// nil, .ERR_INVALID_ARG; edbe.errmsg(db): `column 0 (name) holds the text "A01", not a whole number that fits int`
```

A prepared statement reads its rows in place, each column as the type it is, with nothing
allocated for a row:

```odin
stmt: edbe.Stmt
edbe.prepare(db, "SELECT id, name FROM users WHERE city = ?", &stmt)   // .OK
edbe.stmt_bind(stmt, "O-01")                                           // .OK
for edbe.rows_next(stmt) == .ROW {                                     // .ROW, then .DONE
	id, _ := edbe.column_string(stmt, 0)                               // "a01", .OK
	name, _ := edbe.column_string(stmt, 1)                             // "A01", .OK
}
edbe.stmt_finalize(stmt)                                               // .OK
```

`rows` does the same for a statement from its text, and a row says what it holds: the form
for a query whose columns the program does not know.

```odin
all, _ := edbe.rows(db, "SELECT * FROM users WHERE city = ?", "O-01")   // a statement, .OK
for edbe.rows_next(all) == .ROW {                                       // .ROW, then .DONE
	for col in 0 ..< edbe.column_count(all) {                           // 3 columns
		name := edbe.column_name(all, col)                              // "id", "city", "name"
		kind := edbe.column_type(all, col)                              // .String, .String, .String
		json, _ := edbe.column_json(all, col)                           // `"a01"`, .OK; `"O-01"`, .OK; `"A01"`, .OK
	}
}
edbe.stmt_finalize(all)                                                 // .OK

edbe.delete(db, "users:a01")   // .OK
```

`?` binds arguments in order: `nil`, `bool`, every integer type, floats, `string`, `cstring`,
`[]u8` (bytes), and `edbe.JSON(text)` for a document. `edbe.execute(db, "...")` runs a script
of several statements.

## Transactions

```odin
tx: edbe.Tx
edbe.begin(db, .Write, &tx)                                             // .OK
edbe.tx_query(tx, `PUT users:c1 {"name":"C1","city":"O-01"};`)          // `[{"id":"c1"}]`, .OK
edbe.commit(&tx)                                                        // .OK; edbe.rollback(&tx) discards
edbe.commit(&tx)                                                        // .ERR_TX_STATE: tx is nil
```

`commit` and `rollback` take the `Tx` by address and set it to `nil`, so a second call, or a
`tx_query` on it, returns `.ERR_TX_STATE` instead of touching a finished transaction.

## Errors

A call returns an `edbe.Status`: `.OK` (0), or a negative error such as `.ERR_SYNTAX`.
`Status` is an enum, so `switch` and `or_return` work on it. `edbe.status_str(st)` names it
and `edbe.errmsg(db)` (`edbe.tx_errmsg(tx)` in a transaction) says why:

```odin
_, st := edbe.query(db, "SELECT FROM")   // "", .ERR_SYNTAX
edbe.status_str(st)   // "DB_ERR_SYNTAX"
edbe.errmsg(db)       // "unexpected keyword"
```

`edbe.odin` declares the [C API](../../c-api.md) functions it uses under the same names
without the `db_` prefix (`execute`, `prepare`, `stmt_run`, `begin`, `set_label`, ...);
`commit` and `rollback` take `&tx`. It also declares a procedure named `delete` (a record by
its address); in your own package `delete(rows)` is Odin's built-in.

## Version

```odin
edbe.version()   // "0.1.9"
```

## Next

- [API reference](api.md) for every procedure, parameters and rows.
- [Transactions](transactions.md) before writing anything concurrent.
- [Errors](errors.md) for every status and how to handle it.
- [Examples](examples.md) for whole programs.
