# Transactions

**edbe 0.1.10 (Alpha)**

## Implicit: one call, one transaction

Without a transaction, every `query`, `execute`, `put`, `get` and `delete` call is its own
transaction. A write is durable (per `mode`) when the call returns. A `query` that returns
rows from a write (`PUT`, `INSERT`, `UPDATE`, `DELETE FROM`) commits before you see the rows.

```odin
edbe.put(db, "users:m00001", `{"name":"M00001"}`)                          // .OK: committed
edbe.query(db, "INSERT INTO events (doc) VALUES (?)", edbe.JSON(`{"kind":"login"}`))
// `[{"id":"01a1d6d3-079e-7000-a3b8-5ba728129861"}]`, .OK: committed
```

## Explicit: several statements, one commit

`begin` starts a transaction, `tx_query`, `tx_query_as` and `tx_execute` run statements
inside it, and `commit(&tx)` or `rollback(&tx)` ends it. `tx_query` returns rows as JSON
text, `tx_query_as` as values of a type of yours ([`query_as`](api.md#query_asdb-t-sql-args-allocator--contextallocator---t-status)). Always end it: an abandoned write transaction holds
the writer slot until the process exits, and `close` returns `.ERR_BUSY` while it is open. A
deferred rollback covers every early return, and `or_return` passes on the first failure:

```odin
add_orders :: proc(db: edbe.DB) -> edbe.Status {
	tx: edbe.Tx
	edbe.begin(db, .Write, &tx) or_return
	defer edbe.rollback(&tx) // after commit: tx is nil and this does nothing

	edbe.tx_query(tx, "INSERT INTO orders (doc) VALUES (?)", edbe.JSON(`{"user":"m00001","total":10}`)) or_return
	edbe.tx_query(tx, "INSERT INTO orders (doc) VALUES (?)", edbe.JSON(`{"user":"m00001","total":25}`)) or_return

	return edbe.commit(&tx)
}

add_orders(db)                                                                 // .OK
edbe.query(db, "SELECT SUM(total) AS t FROM orders WHERE user = ?", "m00001")  // `[{"t":35}]`, .OK
```

`commit` and `rollback` end the transaction whatever they return and set `tx` to `nil`, so the
deferred `rollback` after a `commit` only returns `.ERR_TX_STATE`, which the `defer` drops. A
`Tx` that has ended is refused by every call with `.ERR_TX_STATE`, never used.

Inside a transaction:

- Your own writes are visible to your own reads immediately.
- Nothing is visible to other handles or processes until `commit`.
- A failed statement does not end the transaction, and changes nothing: a refused write, a
  delete that a reference holds back and a multi-row `UPDATE` that fails on one record all
  leave the data as it was. You decide: fix and continue, or `rollback`.
- `rollback` discards every write, and any ids generated from an `ID INTEGER` counter are
  handed out again next time. UUIDs are never reused.
- A `Tx` belongs to the thread that began it; do not hand it to another thread.

```odin
Order :: struct {
	id:    string,
	user:  string,
	total: int,
}

tx: edbe.Tx
edbe.begin(db, .Write, &tx)                                                    // .OK
edbe.tx_query(tx, `INSERT INTO orders (doc) VALUES ({"user":"m00001","total":5});`)
// `[{"id":"01a1d6d3-079f-7000-85fd-cffb71fb358f"}]`, .OK
edbe.tx_query(tx, "SELECT SUM(total) AS t FROM orders WHERE user = ?", "m00001")   // `[{"t":40}]`, .OK: its own write
edbe.tx_query_as(tx, int, "SELECT SUM(total) FROM orders WHERE user = ?", "m00001")   // [40], .OK: the same as a value
edbe.tx_query_as(tx, Order, "SELECT * FROM orders WHERE total < ?", 10, allocator = context.temp_allocator)
// [Order{id = "01a1d6d3-079f-7000-85fd-cffb71fb358f", user = "m00001", total = 5}], .OK
edbe.tx_query_as(tx, int, "SELECT user FROM orders WHERE total < ?", 10)
// nil, .ERR_INVALID_ARG; edbe.tx_errmsg(tx): `column 0 (user) holds the text "m00001", not a whole number that fits int`
edbe.tx_query(tx, `INSERT INTO users (id, doc) VALUES ('m00001', {});`)
// "", .ERR_EXISTS; edbe.tx_errmsg(tx): "record users:m00001 exists already"
edbe.tx_query(tx, "SELECT COUNT(*) AS n FROM orders")                          // `[{"n":3}]`, .OK: still open
edbe.commit(&tx)                                                               // .OK

edbe.begin(db, .Write, &tx)                                                    // .OK
edbe.tx_query(tx, `PUT users:a02 {"name":"A02"};`)                             // `[{"id":"a02"}]`, .OK
edbe.rollback(&tx)                                                             // .OK
edbe.get(db, "users:a02")                                                      // "", .OK
edbe.rollback(&tx)                                                             // .ERR_TX_STATE
edbe.tx_errmsg(tx)                                                             // "the transaction has ended: commit or rollback set it to nil"
```

## SQL-level transactions

The same in SQL, for scripts:

```odin
edbe.execute(db, "CREATE COLLECTION invoices ID INTEGER START 7;")          // .OK
edbe.execute(db, "BEGIN; PUT a:1 {}; PUT b:1 {}; COMMIT;")                 // .OK
edbe.execute(db, "BEGIN;")                                                 // .OK
edbe.query(db, `INSERT INTO invoices (doc) VALUES ({"total":1});`)         // `[{"id":7}]`, .OK
edbe.execute(db, "ROLLBACK;")                                              // .OK: invoices:7 is gone
edbe.query(db, "INSERT INTO invoices (doc) VALUES (?)", edbe.JSON(`{"total":2}`))   // `[{"id":7}]`, .OK
```

A `BEGIN` left open on a handle keeps that handle's later `query`, `execute`, `put`, `get` and
`delete` calls inside it until `COMMIT` or `ROLLBACK` (the helpers are statements too, so `get`
sees the open transaction's writes). Other handles wait for it as for any other writer and
return `.ERR_BUSY` after `busy_timeout_ms`. Prefer `begin` in Odin code.

## Read transactions and snapshots

`begin(db, .Read, &tx)` pins a snapshot: every query inside sees the database as it was at
`begin`, however many commits other writers make meanwhile. Writes inside it return
`.ERR_READONLY`. End it with `rollback` or `commit`, which are equivalent for a read
transaction.

```odin
r: edbe.Tx
edbe.begin(db, .Read, &r)                                   // .OK
edbe.tx_query(r, "SELECT COUNT(*) AS n FROM orders")        // `[{"n":3}]`, .OK

// meanwhile another handle commits a fourth order
edbe.query(other, `INSERT INTO orders (doc) VALUES ({"user":"a02","total":1});`)
// `[{"id":"01a1d6d3-0931-7000-afcd-60fbb98c2110"}]`, .OK

edbe.tx_query(r, "SELECT COUNT(*) AS n FROM orders")        // `[{"n":3}]`, .OK: the same snapshot
edbe.tx_query_as(r, int, "SELECT COUNT(*) FROM orders")     // [3], .OK
edbe.tx_query(r, "SELECT SUM(total) AS t FROM orders")      // `[{"t":40}]`, .OK: consistent with the count
edbe.tx_query(r, `PUT orders:x {};`)
// "", .ERR_READONLY; edbe.tx_errmsg(r): "write statement in a read transaction"
edbe.commit(&r)                                             // .OK
edbe.query(db, "SELECT COUNT(*) AS n FROM orders")          // `[{"n":4}]`, .OK
```

## One writer at a time

Within a process and across processes, one write transaction runs at a time; the others wait
up to `busy_timeout_ms` (default 5 s) and then return `.ERR_BUSY`, with no message. Readers
never wait and never block a writer. With `other` opened with `busy_timeout_ms = 200`
([options](api.md#options-options_init-and-open_raw)) while `db` holds a `BEGIN`:

```odin
edbe.put(other, "c:1", `{}`)                         // .ERR_BUSY after 200 ms
edbe.begin(other, .Write, &tx2)                      // .ERR_BUSY
edbe.begin(other, .Read, &tx2)                       // .OK: readers do not wait
edbe.tx_query(tx2, "SELECT COUNT(*) AS n FROM invoices")   // `[{"n":1}]`, .OK
edbe.rollback(&tx2)                                  // .OK
edbe.execute(db, "COMMIT;")                          // .OK
edbe.put(other, "c:1", `{}`)                         // .OK
```

Design for this:

- Keep write transactions short: compute first, write last.
- Batch bulk loads into transactions of about a thousand rows: one commit per batch instead
  of one per row ([example 5](examples.md#5-bulk-loading-and-consistent-reads)).
- Do slow reporting in read transactions, or on a thread of its own with its own transaction.

## Labels and principals inside transactions

`begin_as` starts a transaction under a label and a principal (`nil` keeps the handle's).
They apply to that transaction only and end with it, which is the usual pattern for a request
handler: one transaction per request, under the user's label and principal.
`tx_set_label` and `tx_set_principal` set them on a transaction already begun.

```odin
edbe.execute(db, "GRANT SELECT ON orders TO app WHERE user = @principal.id;")   // .OK

r: edbe.Tx
edbe.begin_as(db, .Read, "app", "users:a02", &r)                // .OK
edbe.tx_query(r, "SELECT user, total FROM orders")              // `[{"user":"a02","total":1}]`, .OK
edbe.tx_query_as(r, Order, "SELECT user, total FROM orders", allocator = context.temp_allocator)
// [Order{id = "", user = "a02", total = 1}], .OK
edbe.rollback(&r)                                               // .OK
edbe.query(db, "SELECT COUNT(*) AS n FROM orders")              // `[{"n":4}]`, .OK: the handle has no label
```

Inside a transaction under a label, the SQL statements `SET LABEL` and `SET PRINCIPAL` are
`.ERR_DENIED` (`SET LABEL / SET PRINCIPAL is not allowed under a label`). `set_label(db, ...)`
and `set_principal(db, ...)` put the whole handle under a label until they are called again
with `nil`:

```odin
edbe.set_label(db, "app")                                // .OK
edbe.set_principal(db, "users:m00001")                   // .OK
edbe.query(db, "SELECT user, total FROM orders")
// `[{"user":"m00001","total":10},{"user":"m00001","total":25},{"user":"m00001","total":5}]`, .OK
edbe.set_label(db, nil)                                  // .OK
edbe.set_principal(db, nil)                              // .OK
edbe.query(db, "SELECT COUNT(*) AS n FROM orders")       // `[{"n":4}]`, .OK
```

[Permissions](../../permissions.md) is the guide.
