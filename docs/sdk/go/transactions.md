# Transactions

**edbe 0.1.10 (Alpha)**

## Implicit: one call, one transaction

Without a transaction, every `Execute`, `Query`, `Put`, `Insert`, `Get` and `Delete` call is
its own transaction. The same applies to `edbe.QueryAs[T](db, ...)`. Pass `tx` instead
of `db` to read inside a transaction. A write is durable (per `Mode`) when the call returns. A `Query` that
returns rows from a write (`PUT`, `INSERT`, `UPDATE`, `DELETE FROM`) commits before you see
the rows.

```go
db.Put("users:m00001", map[string]any{"name": "M00001"})   // nil: committed
db.Insert("events", map[string]any{"kind": "login"})       // 01a1d6d5-6df6-7000-b492-383ffcf873d3, nil: committed
```

## Explicit: several statements, one commit

`Begin(true)` starts a write transaction. End it on every path: `defer tx.Rollback()` right
after `Begin` does that, and after a successful `Commit` the deferred `Rollback` only returns
`DB_ERR_TX_STATE`, which nothing reads.

```go
func addOrders(db *edbe.DB) (int64, error) {
	tx, err := db.Begin(true)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	_, err = tx.Insert("orders", map[string]any{"user": "m00001", "total": 10})
	// 01a1d6d5-6df6-7001-acb9-d7a7d112ec81, nil
	if err != nil {
		return 0, err
	}
	_, err = tx.Insert("orders", map[string]any{"user": "m00001", "total": 25})
	// 01a1d6d5-6df6-7002-b5da-fdda015e870a, nil
	if err != nil {
		return 0, err
	}
	type Summary struct{ Total int64 }
	rows, err := edbe.QueryAs[Summary](tx, "SELECT SUM(total) AS total FROM orders WHERE user = ?", "m00001")
	// [{35}], nil
	if err != nil {
		return 0, err
	}
	return rows[0].Total, tx.Commit()
}

addOrders(db)   // 35, nil
```

Inside a transaction:

- Your own writes are visible to your own reads immediately.
- Nothing is visible to other transactions, handles or processes until `Commit`.
- A failed statement does not end the transaction, and changes nothing: a refused write, a
  delete that a reference holds back and a multi-row `UPDATE` that fails on one record all
  leave the data as it was. You decide: fix and continue, or `Rollback`.

  ```go
  tx, _ := db.Begin(true)
  tx.Put("authors:b2", map[string]any{"name": "B2"})    // nil
  tx.Execute("INSERT INTO users (id, doc) VALUES (?, ?)", "m00001", map[string]any{})
  // DB_ERR_EXISTS: record users:m00001 exists already
  tx.Put("authors:c1", map[string]any{"name": "C1"})    // nil
  tx.Commit()                                           // nil
  db.Query("SELECT id FROM authors ORDER BY id")        // [map[id:b2] map[id:c1]], nil
  ```

- A statement that fails half-way through a write (the disk, memory, or a limit such as the
  document size) leaves only `Rollback`; `Commit` then returns the reason and ends the
  transaction, writing nothing:

  ```go
  tx, _ := db.Begin(true)
  tx.Put("big:1", map[string]any{"s": strings.Repeat("x", 17<<20)})
  // DB_ERR_LIMIT: the document is larger than a document may be (max_document_bytes is 16777216)
  tx.Put("small:1", map[string]any{})   // nil
  tx.Commit()
  // DB_ERR_TX_STATE: a statement failed half-way; the transaction can only be rolled back
  db.Get("small:1")                     // nil, nil
  ```

- `Rollback` discards every write, and any ids generated from an `ID INTEGER` counter are
  handed out again next time. UUIDs are never reused.
- After `Commit` or `Rollback`, every method of the `Tx` returns
  `DB_ERR_TX_STATE: the transaction has ended`, and so does every statement prepared on it
  with `tx.Prepare`.
- A `Tx` belongs to the goroutine that began it: `Begin` locks that goroutine to its OS thread
  until `Commit` or `Rollback` (the engine itself has let a transaction move between threads
  since ABI 1.10; this SDK still keeps it on one). Do not hand a `Tx` to another goroutine. A transaction that is never ended keeps the goroutine
  locked and, for a write, the writer slot taken; `Close` returns `DB_ERR_BUSY` meanwhile.

## SQL-level transactions

The same in SQL, for scripts and the CLI:

```go
db.Execute("BEGIN; PUT a:1 {}; PUT b:1 {}; COMMIT;")                // nil
db.Execute("BEGIN;")                                                // nil
db.Query(`INSERT INTO invoices (doc) VALUES ({"total":1});`)        // [map[id:7]], nil  (invoices is ID INTEGER, next id 7)
db.Execute("ROLLBACK;")                                             // nil: invoices:7 is gone
db.Insert("invoices", map[string]any{"total": 2})                   // 7, nil
```

A `BEGIN` belongs to the handle, not to the goroutine: while it is open, every call on that
`DB` (`Execute`, `Query`, `Get`, `Put`, `Insert`, `Delete`) from every goroutine runs inside
it and sees its uncommitted writes, and `Begin` waits for it as for any other writer and
returns `DB_ERR_BUSY` after 5 s. A script that fails after its `BEGIN` leaves the transaction
open (`db.Execute("BEGIN; DELETE users:old; COMMIT;")` returns
`DB_ERR_NOT_FOUND: no record users:old`, and a `ROLLBACK;` is still needed). Use `Begin` in
Go code.

## Read transactions and snapshots

`Begin(false)` pins a snapshot: every query inside sees the database as it was at `Begin`,
however many commits other writers make meanwhile. Writes inside it return
`DB_ERR_READONLY`. End it with `Rollback` or `Commit`, which are equivalent for a read
transaction.

```go
r, _ := db.Begin(false)
db.Insert("orders", map[string]any{"user": "a02", "total": 5})   // 01a1d6d5-6df6-7003-8277-c464357e5e0f, nil
r.Query("SELECT COUNT(*) AS n FROM orders")                      // [map[n:2]], nil  (the snapshot)
db.Query("SELECT COUNT(*) AS n FROM orders")                     // [map[n:3]], nil
r.Put("orders:x", map[string]any{})                              // DB_ERR_READONLY: write statement in a read transaction
r.Rollback()                                                     // nil
```

## One writer at a time

Within a process and across processes, one write transaction runs at a time; the others wait
up to 5 s and then return `DB_ERR_BUSY`. Opening another handle on the same file also waits
while a write transaction is open. Readers never wait and never block a writer. Goroutines
that each `Begin(true)` on one `DB` take turns. Design for this:

- Keep write transactions short: compute first, write last.
- Batch bulk loads into transactions of about a thousand rows: one commit per batch instead
  of one per row, and with `tx.Prepare` and `RunMany` one call into the engine per batch
  ([example 5](examples.md#5-bulk-loading-and-consistent-reads)).
- Do slow reporting in read transactions or in plain `Query` calls, which never hold up a
  writer.

```go
w, _ := a.Begin(true)                            // a and b: two handles on one file
w.Put("a:1", map[string]any{})                   // nil
b.Put("a:2", map[string]any{})                   // DB_ERR_BUSY: the database is busy, after 5 s
w.Commit()                                       // nil
```

## Labels and principals inside transactions

`BeginAs` begins a transaction with its own label and principal, which apply to that
transaction only and end with it: the usual pattern for a request handler is begin as the
request's user, run the request's work, commit. The principal is a plain string, not SQL, so
it needs no quoting:

```go
func withUser(db *edbe.DB, user string, fn func(tx *edbe.Tx) error) error {   // user: "users:a02"
	tx, err := db.BeginAs(true, "app", user)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}
```

With `GRANT SELECT ON orders TO app WHERE user = @principal.id;`:

```go
type Order struct{ Total int64 }
var mine []Order
withUser(db, "users:m00001", func(tx *edbe.Tx) (err error) {
	mine, err = edbe.QueryAs[Order](tx, "SELECT total FROM orders ORDER BY total")
	return err
})                                                     // nil
fmt.Println(mine)                                      // [{10} {25}]

tx, _ := db.BeginAs(false, "app", "users:a02")
tx.Query("SELECT user, total FROM orders")             // [map[total:5 user:a02]], nil
tx.Execute("SET LABEL 'x';")                           // DB_ERR_DENIED: SET LABEL / SET PRINCIPAL is not allowed under a label
tx.SetLabel("")                                        // nil: your code may, a statement may not
tx.Query("SELECT COUNT(*) AS n FROM orders")           // [map[n:3]], nil
tx.Rollback()                                          // nil
db.Query("SELECT COUNT(*) AS n FROM orders")           // [map[n:3]], nil  (the handle has no label)
```

`db.SetLabel` and `db.SetPrincipal` set them on the handle instead, for every later
transaction and call from every goroutine, until they are set again or cleared with `""`
([labels and principals](api.md#labels-and-principals)). A `SET LABEL` statement run on the
`DB` outside a transaction does the same, and no statement can clear it; `db.SetLabel("")`
can.

## Goroutines

A `DB` may be used from many goroutines at once; each call outside a transaction is its own
implicit transaction. There is no asynchronous form of `Begin`: a unit of several statements
runs in one goroutine, from its `Begin` to its `Commit`. Start a goroutine per unit of work
([example 6](examples.md#6-goroutines)).
