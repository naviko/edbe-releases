# Errors

**edbe 0.1.10 (Alpha)**

Every call returns an `edbe.Status`: `.OK` (0) on success (`.ROW` and `.DONE`, 1 and 2, are
the C API's stepping results), or a negative error. Three calls say more about a failure:

| Call | Returns | Example |
| --- | --- | --- |
| `edbe.status_str(st)` | the status's name | `"DB_ERR_INVALID_ARG"` |
| `edbe.errmsg(db)` | the message of the handle's last failed call; `""` when the failure had none (`.ERR_BUSY`) | `"collection tags has ID STRING: the id must be supplied"` |
| `edbe.errpos(db)` | byte offset of a syntax error in the text, or of the start of the statement of a script that failed; else -1 | `0` |

Inside a transaction, read `edbe.tx_errmsg(tx)` and `edbe.tx_errpos(tx)`: the handle's message
is shared by every thread using the handle. The message of a failed `commit` is on the handle.
A failed `open` returns no handle; `edbe.errmsg(nil)` says why. A call that succeeds leaves the
message as it was, so read it right after the failure.

```odin
edbe.execute(db, "CREATE COLLECTION tags ID STRING;")                       // .OK
rows, st := edbe.query(db, "INSERT INTO tags (doc) VALUES (?)", edbe.JSON(`{"n":1}`))
// rows == "", st == .ERR_INVALID_ARG
edbe.status_str(st)   // "DB_ERR_INVALID_ARG"
edbe.errmsg(db)       // "collection tags has ID STRING: the id must be supplied"
edbe.errpos(db)       // 0
```

Match on the status, not on the message text; messages are for people. `Status` is an enum
backed by `i32` with a name for every status of the table below, so it compares, switches
(`#partial switch`, since a switch on an enum must otherwise list every name) and works with
`or_return`, which passes on anything but `.OK`:

```odin
checked :: proc(db: edbe.DB) -> edbe.Status {
	edbe.put(db, "users:a01", `{"name":"A01"}`) or_return
	edbe.query(db, "INSERT INTO users (id, doc) VALUES ('a01', {})") or_return
	return .OK
}

st := checked(db)   // .ERR_EXISTS; edbe.errmsg(db): "record users:a01 exists already"
#partial switch st {
case .ERR_EXISTS: // taken
case .ERR_BUSY:   // retry
}
```

## Statuses

| Status | Value | When |
| --- | --- | --- |
| `.ERR_NOT_FOUND` | -1 | `delete` or a `DELETE collection:id` statement of an absent record (`no record users:x`) |
| `.ERR_EXISTS` | -2 | `INSERT` with an id that already exists; `CREATE COLLECTION` or `CREATE INDEX` of an existing name |
| `.ERR_INVALID_ARG` | -3 | malformed address, wrong id kind (non-decimal id in an `ID INTEGER` collection, generated id requested for `ID STRING`), an `edbe.JSON` argument that is not JSON, more arguments than placeholders, an argument of a type `query` does not bind, a column that does not fit the field of `query_as` or the `column_` read it goes to, a type `query_as` cannot read a row as, a bad option (a `page_size` that is not a power of two from 512 to 32768), a subquery used as a value that returned more than one row, a `SUM` of integers past 64 bits |
| `.ERR_SYNTAX` | -4 | the SQL did not parse (`errpos` is the byte offset), or is past a limit of the language: an expression nested more than 1,000 levels, more than 64 sources in one query's join, more than 256 in a statement, queries nested more than 64 deep |
| `.ERR_SCHEMA` | -5 | a statement names a collection that does not exist (`unknown collection: nothing`) |
| `.ERR_NO_INDEX` | -6 | a join on a field without an index, over a collection too large to index in memory for one statement; create the index the message names |
| `.ERR_CONFLICT` | -7 | a unique index violation |
| `.ERR_BUSY` | -8 | another writer kept the file past `busy_timeout_ms`; an open refused by an `exclusive` handle; `close` while a transaction is open |
| `.ERR_READONLY` | -9 | a write in a read transaction or on a `read_only` handle |
| `.ERR_IO` | -10 | the operating system refused a read or a write of the file; from an open, `errmsg(nil)` says which file and why (`cannot create /data/none/app.edbe: No such file or directory`) |
| `.ERR_CORRUPT` | -11 | the file failed validation |
| `.ERR_VERSION` | -12 | the file was written by an incompatible engine version |
| `.ERR_NOMEM` | -13 | allocation failed |
| `.ERR_LIMIT` | -14 | a document over the size limit, a value inside more than 128 containers, a query over the memory limit, a statement over 1 MiB, a delete that cascades past 64 levels or a million records, an exhausted `ID INTEGER` counter (the next generated id would pass 2^53 - 1, 9007199254740991) |
| `.ERR_TX_STATE` | -15 | a call that is not valid in the transaction's current state: `COMMIT` with no transaction open, any call given a `Tx` that `commit` or `rollback` ended (they set it to `nil`) |
| `.ERR_INTERRUPTED` | -16 | the statement was cancelled |
| `.ERR_DENIED` | -17 | the label lacks the privilege, a policy rejected the row, or a statement only an unlabelled handle may run (`GRANT`, `SET LABEL`) ran under a label |
| `.ERR_CONSTRAINT` | -18 | a collection's declared field rule refused the document (type, `NOT NULL`, `CHECK`, `STRICT`); a `REF` field names a record that does not exist; a delete that a reference holds back; an `ALTER COLLECTION` that existing records break. The message names the collection, field and rule |
| `.ERR_INTERNAL` | -99 | an engine bug: please report it with the statement |

`edbe.status_str(st)` is `"DB_"` and the name: `"DB_ERR_NOT_FOUND"`, ...

An argument of a type `query` and `tx_query` do not bind (`f16`, a struct, a map) returns
`.ERR_INVALID_ARG` before anything reaches the engine, with a message of its own (`errpos` -1).
So does a column whose value does not fit where it is read to (a field of `query_as`'s type,
a `column_` read): the message names the column and what it holds, and `query_as` returns no
rows. The next failure on the handle replaces it, as any failure's message:

```odin
edbe.query(db, "SELECT name FROM users WHERE id = ?", f16(1))   // "", .ERR_INVALID_ARG
edbe.errmsg(db)   // "argument 1 has type f16, which edbe does not bind (nil, bool, integers, floats, string, cstring, []u8, edbe.JSON)"
edbe.errpos(db)   // -1
edbe.query_as(db, int, "SELECT name FROM users WHERE id = ?", "m00001")   // nil, .ERR_INVALID_ARG
edbe.errmsg(db)   // `column 0 (name) holds the text "M00001", not a whole number that fits int`
edbe.query(db, "SELECT name FRM users")                         // "", .ERR_SYNTAX
edbe.errmsg(db)   // "expected from"
```

## Patterns

**Optional record**: `get` returns `""` with `.OK` when the record does not exist, so "does
it exist" needs no error handling.

**Insert-or-ignore** (`INSERT` takes the bare id, not the address):

```odin
_, st := edbe.query(db, "INSERT INTO users (id, doc) VALUES (?, ?)", "m00001", edbe.JSON(`{"name":"M00001"}`))
// "", .ERR_EXISTS when users:m00001 exists; edbe.errmsg(db): "record users:m00001 exists already"
if st != .OK && st != .ERR_EXISTS {
	// a real failure
}
```

**Unique constraint as a business rule**:

```odin
edbe.execute(db, "CREATE UNIQUE INDEX ux_email ON users(email);")   // .OK

register :: proc(db: edbe.DB, email: string) -> (id: string, ok: bool) {
	doc := fmt.tprintf(`{{"email":%q}}`, email)
	ids, st := edbe.query_as(db, string, "INSERT INTO users (doc) VALUES (?)", edbe.JSON(doc), allocator = context.temp_allocator)
	if st == .ERR_CONFLICT {return "email already registered", false}   // errmsg: "unique index violation: ux_email"
	if st != .OK {return string(edbe.errmsg(db)), false}
	return ids[0], true   // the row an INSERT returns, read as one value
}

register(db, "m00001@example.invalid")    // "01a1d6d3-decd-7000-b451-1bcb217e2ed1", true
register(db, "m00001@example.invalid")    // "email already registered", false
```

**A reference as a business rule**: a write that names a missing record, and a delete of a
record that is still in use, both return `.ERR_CONSTRAINT` and change nothing.

```odin
edbe.execute(db, "CREATE COLLECTION labels ID STRING; CREATE COLLECTION posts ID INTEGER (tag REF labels);")   // .OK
edbe.put(db, "labels:howto", `{"label":"How-to"}`)                               // .OK
edbe.query(db, "INSERT INTO posts (doc) VALUES (?)", edbe.JSON(`{"tag":"howto"}`))   // `[{"id":1}]`, .OK

edbe.delete(db, "labels:howto")
// .ERR_CONSTRAINT; edbe.errmsg(db): "constraint: labels record howto is referenced by posts:1 (tag)"
edbe.query(db, "INSERT INTO posts (doc) VALUES (?)", edbe.JSON(`{"tag":"nope"}`))
// "", .ERR_CONSTRAINT; edbe.errmsg(db): "constraint: posts.tag references labels:nope, which does not exist"
```

**Retry on a busy writer** (another writer holds the file longer than the timeout):

```odin
with_retry :: proc(db: edbe.DB, sql: string, args: ..any, attempts := 3) -> (rows: string, st: edbe.Status) {
	for i in 0 ..< attempts {
		rows, st = edbe.query(db, sql, ..args)
		if st != .ERR_BUSY {return}
		time.sleep(time.Duration(50 * (i + 1)) * time.Millisecond)
	}
	return
}

with_retry(db, "SELECT COUNT(*) AS n FROM posts")   // `[{"n":1}]`, .OK
```

**Transactions and errors**: a failed statement leaves the transaction open and changes
nothing; its message is `edbe.tx_errmsg(tx)`. End the transaction on every path, with the
deferred rollback of [transactions](transactions.md#explicit-several-statements-one-commit).

```odin
edbe.begin(db, .Write, &tx)                    // .OK
edbe.tx_query(tx, "DELETE users:nobody")       // "", .ERR_NOT_FOUND
edbe.tx_errmsg(tx)                             // "no record users:nobody"
edbe.tx_execute(tx, "SELEC;")                  // .ERR_SYNTAX; edbe.tx_errmsg(tx): "unknown statement"
edbe.rollback(&tx)                             // .OK
edbe.rollback(&tx)                             // .ERR_TX_STATE; edbe.tx_errmsg(tx): "the transaction has ended: commit or rollback set it to nil"
```

**Syntax errors** carry the byte offset in `errpos`, counted from the start of the text:

```odin
edbe.query(db, "SELECT name FRM users")                    // "", .ERR_SYNTAX
edbe.errmsg(db)                                            // "expected from"
edbe.errpos(db)                                            // 12
edbe.execute(db, "PUT a:1 {};\nSELECT name FRM users;")    // .ERR_SYNTAX
edbe.errpos(db)                                            // 24
```
