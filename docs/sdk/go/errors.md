# Errors

**edbe 0.1.10 (Alpha)**

`edbe.QueryAs[T]` returns query errors unchanged. If a column's value does not fit the
field it goes into, the call returns a nil slice and an `*edbe.ColumnError`, which names the
column, what it holds and the field's type
([QueryAs](api.md#edbequeryastq-edbequerier-sql-string-params-any-t-error)):

```go
_, err := edbe.QueryAs[struct{ Age int }](db, "SELECT name AS age FROM users")
var c *edbe.ColumnError
errors.As(err, &c)   // true
c.Column             // "age"
c.Holds              // "text"
c.Type               // "int"
err.Error()          // "edbe: column age holds text, which does not fit int"
```

Every engine failure is returned as an `*edbe.Error`. Its `Error()` string is
`"<Name>: <message>"`; where the engine gives no message, the package gives a short one of
its own (`"DB_ERR_BUSY: the database is busy"`). It has four fields:

| Field | Type | Example |
| --- | --- | --- |
| `Name` | `string` | `"DB_ERR_NOT_FOUND"` |
| `Status` | `int` | `-1`, `edbe.StatusNotFound` (the engine's negative status) |
| `Message` | `string` | `"no record users:x"` |
| `Pos` | `int` | the byte offset in the SQL text the error points at; `-1` when none |

```go
_, err := db.Insert("tags", map[string]any{"n": 1})   // tags was created ID STRING
var e *edbe.Error
errors.As(err, &e)                    // true
e.Name                                // "DB_ERR_INVALID_ARG"
e.Status                              // -3
e.Status == edbe.StatusInvalidArg     // true
e.Message                             // "collection tags has ID STRING: the id must be supplied"
err.Error()                           // "DB_ERR_INVALID_ARG: collection tags has ID STRING: the id must be supplied"
```

Match on `Status` (or `Name`) with `errors.As`, not on the message text; messages are for
people. `Pos` says where in the text: for a syntax error the place the parser stopped, for
another error of a statement in a script the start of that statement, so a caller learns
which statement failed:

```go
_, err = db.Query("SELECT name FRM users")              // nil, DB_ERR_SYNTAX: expected from
errors.As(err, &e)                                      // true
e.Pos                                                   // 12
err = db.Execute("PUT a:1 {}; DELETE users:old;")       // DB_ERR_NOT_FOUND: no record users:old
errors.As(err, &e)                                      // true
e.Pos                                                   // 12: the second statement
```

An error that comes from no SQL text of yours has `Pos` `-1`: a commit, a label, a call on a
closed `DB`, a parameter the package cannot encode, and `Get`, `Put`, `Delete` and `Insert`,
which write their statement themselves (`db.Delete("users:old")` is
`DB_ERR_NOT_FOUND: no record users:old` with `Pos` `-1`).

## Statuses

Each status has a constant: `edbe.StatusNotFound` is -1, and so on down the table
(`StatusOK`, `StatusRow` and `StatusDone`, 0 to 2, are the engine's statuses of success, which
no error carries).

| `Name` | Constant | `Status` | When |
| --- | --- | --- | --- |
| `DB_ERR_NOT_FOUND` | `StatusNotFound` | -1 | `Delete` or a `DELETE collection:id` statement of an absent record (`no record users:x`); `LINK` with an absent record, `UNLINK` of an absent edge, `DROP INDEX` of an absent index |
| `DB_ERR_EXISTS` | `StatusExists` | -2 | `INSERT` with an id that already exists; `CREATE COLLECTION` or `CREATE INDEX` of an existing name |
| `DB_ERR_INVALID_ARG` | `StatusInvalidArg` | -3 | malformed address, wrong id kind (non-decimal id in an `ID INTEGER` collection, `Insert` into an `ID STRING` collection), a collection name `Insert` cannot use, `Insert` text that is not JSON, a parameter `encoding/json` cannot encode (`parameter 1: json: unsupported type: chan int`), more parameters than placeholders (`more values bound than the statement has placeholders`), a `RunMany` list of the wrong length, a label or principal that is not valid UTF-8 or holds a NUL byte, an unknown `Mode`, a call on a closed `DB` or `Stmt`, a subquery used as a value that returned more than one row, a `SUM` of integers past 64 bits |
| `DB_ERR_SYNTAX` | `StatusSyntax` | -4 | the SQL did not parse, or is past a limit of the language: an expression nested more than 1,000 levels, more than 64 sources in one query's join, more than 256 in a statement, queries nested more than 64 deep |
| `DB_ERR_SCHEMA` | `StatusSchema` | -5 | a statement names a collection that does not exist (`unknown collection: nope`) |
| `DB_ERR_NO_INDEX` | `StatusNoIndex` | -6 | a join on a field without an index, over a collection too large to index in memory for one statement; create the index the message names |
| `DB_ERR_CONFLICT` | `StatusConflict` | -7 | a unique index violation (`unique index violation: ux_email`) |
| `DB_ERR_BUSY` | `StatusBusy` | -8 | another writer kept the file past 5 s (`the database is busy`); `Begin` while a SQL `BEGIN` is open on the handle; `Close` while a call, transaction or reader is active |
| `DB_ERR_READONLY` | `StatusReadOnly` | -9 | a write in a read transaction or on a `ReadOnly` handle (`the database is open read-only`) |
| `DB_ERR_IO` | `StatusIO` | -10 | the operating system refused a read or a write of the file; from `Open`, the message says which file and why (`cannot create /data/none/app.edbe: No such file or directory`) |
| `DB_ERR_CORRUPT` | `StatusCorrupt` | -11 | the file failed validation |
| `DB_ERR_VERSION` | `StatusVersion` | -12 | the file was written by an incompatible engine version |
| `DB_ERR_NOMEM` | `StatusNoMem` | -13 | allocation failed |
| `DB_ERR_LIMIT` | `StatusLimit` | -14 | a document over the size limit, a value inside more than 128 containers (also an `UPDATE ... SET` that would nest one that deep), a query over the memory limit, a statement over 1 MiB, a delete that cascades past 64 levels or a million records, an exhausted `ID INTEGER` counter (the next generated id would pass 2^53 - 1, 9007199254740991) |
| `DB_ERR_TX_STATE` | `StatusTxState` | -15 | `COMMIT;` with no transaction open; any method of a `Tx`, or of a `Stmt` it prepared, after its `Commit` or `Rollback` (`the transaction has ended`); `Commit` of a transaction in which a statement failed half-way (`a statement failed half-way; the transaction can only be rolled back`) |
| `DB_ERR_INTERRUPTED` | `StatusInterrupted` | -16 | a statement cancelled while it ran; the package has no call that cancels one |
| `DB_ERR_DENIED` | `StatusDenied` | -17 | the transaction's label lacks the privilege, a policy rejected the row, or `GRANT`, `REVOKE`, `SET LABEL` ran under a label |
| `DB_ERR_CONSTRAINT` | `StatusConstraint` | -18 | a collection's declared field rule refused the document (type, `NOT NULL`, `CHECK`, `STRICT`); a `REF` field names a record that does not exist; a delete that a reference holds back; an `ALTER COLLECTION` that existing records break. The message names the collection, field and rule |
| `DB_ERR_INTERNAL` | `StatusInternal` | -99 | an engine bug: please report it with the statement |

One failure is not an `*Error`: when the first `Open` cannot load the engine library, it
returns a plain `error`, and every later `Open` returns the same one:

```go
edbe.Open(":memory:")   // EDBE_LIBRARY=/opt/libedbe.so, a file that is not there
// nil, edbe: cannot load the engine library /opt/libedbe.so: /opt/libedbe.so: cannot open shared object file: No such file or directory
edbe.Open(":memory:")   // a package missing its shared library for this platform
// nil, edbe: this package holds no engine for linux/amd64
edbe.Version()          // "" in both cases
```

## Patterns

**Optional record**: `Get` returns a nil map and a nil error for a record that is not there,
so no error check is needed for "does it exist".

**Insert-or-ignore** (`INSERT` takes the bare id, not the address):

```go
err := db.Execute("INSERT INTO users (id, doc) VALUES (?, ?)", "m00001", map[string]any{"name": "M00001"})
// DB_ERR_EXISTS: record users:m00001 exists already
var e *edbe.Error
if err != nil && !(errors.As(err, &e) && e.Status == edbe.StatusExists) {
	return err
}
```

**Unique constraint as a business rule**:

```go
db.Execute("CREATE UNIQUE INDEX ux_email ON users(email);")   // nil

var errEmailTaken = errors.New("email already registered")

func register(db *edbe.DB, email string) (any, error) {
	id, err := db.Insert("users", map[string]any{"email": email})
	var e *edbe.Error
	if errors.As(err, &e) && e.Status == edbe.StatusConflict {   // DB_ERR_CONFLICT: unique index violation: ux_email
		return nil, errEmailTaken
	}
	return id, err
}

register(db, "m00001@example.invalid")   // 01a1d6d0-31cb-7000-b2c8-63c9b43ff79b, nil
register(db, "m00001@example.invalid")   // nil, email already registered
```

**A reference as a business rule**: a write that names a missing record, and a delete of a
record that is still in use, both return `DB_ERR_CONSTRAINT` and change nothing.

```go
db.Execute("CREATE COLLECTION tags ID STRING; CREATE COLLECTION posts ID INTEGER (tag REF tags);")   // nil
db.Put("tags:howto", map[string]any{"label": "How-to"})   // nil
db.Insert("posts", map[string]any{"tag": "howto"})        // 1, nil
err := db.Delete("tags:howto")
// DB_ERR_CONSTRAINT: constraint: tags record howto is referenced by posts:1 (tag)
var e *edbe.Error
errors.As(err, &e)   // true; e.Name is "DB_ERR_CONSTRAINT", e.Status -18 (edbe.StatusConstraint)
```

**Retry on a busy writer** (another writer holds the file longer than the 5 s wait):

```go
func withRetry(attempts int, fn func() error) error {
	for i := 0; ; i++ {
		err := fn()
		var e *edbe.Error
		if err == nil || !errors.As(err, &e) || e.Status != edbe.StatusBusy || i == attempts-1 {
			return err
		}
		time.Sleep(time.Duration(i+1) * 50 * time.Millisecond)
	}
}

withRetry(3, func() error { return db.Put("users:a02", map[string]any{"name": "A02"}) })   // nil
```

**Transactions and errors**: a failed statement leaves the transaction open. With
`defer tx.Rollback()` right after `Begin`, returning the error from your function rolls back
and leaves nothing behind ([transactions](transactions.md#explicit-several-statements-one-commit)).
A `Commit` that fails ends the transaction all the same and returns the engine's reason,
for instance `DB_ERR_TX_STATE: a statement failed half-way; the transaction can only be
rolled back` after a write that failed half-way.

**Syntax errors** carry the parser's message and where it stopped:

```go
err := db.Execute("SELECT name FRM users")   // DB_ERR_SYNTAX: expected from
var e *edbe.Error
errors.As(err, &e)                           // true
e.Pos                                        // 12
err = db.Execute("PUT a:1 {}; SELECT name FRM users;")
// DB_ERR_SYNTAX: expected from; e.Pos is 24, counted from the start of the script
```
