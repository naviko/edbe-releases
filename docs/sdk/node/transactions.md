# Transactions

**edbe 0.1.11 (Alpha)**

## Implicit: one statement, one transaction

Without a transaction, every `execute`, `query`, `put`, `insert`, `get` and `delete` call is
its own transaction. A write is durable (per `mode`) when the call returns. A `query`
that returns rows from a write (`PUT`, `INSERT`, `UPDATE`, `DELETE FROM`) commits before you
see the rows.

```js
db.put("users:m00001", { name: "M00001" });     // committed; undefined
db.insert("events", { kind: "login" });         // committed; "018f6e2a-7c3b-7d41-9a2e-4f1c8b7d2a10"
```

## Explicit: several statements, one commit

`transaction(fn)` is the safe form: it commits when `fn` returns and rolls back when it
throws, then rethrows. `fn` must be synchronous (no `await` inside).

```js
const total = db.transaction((tx) => {
  tx.insert("orders", { user: "m00001", total: 10 });    // `user` holds the user's id
  tx.insert("orders", { user: "m00001", total: 25 });
  return tx.query("SELECT SUM(total) AS t FROM orders WHERE user = ?", ["m00001"])[0].t;
});
// total === 35
```

`begin()` gives you the handle to drive yourself. Always end it; an abandoned write
transaction holds the writer slot until the process exits.

```js
const tx = db.begin();            // "write" by default
try {
  tx.execute('PUT users:m00001 {"name":"M00001"};');   // undefined
  tx.commit();                                         // undefined
} catch (e) {
  tx.rollback();
  throw e;
}
```

Inside a transaction:

- Your own writes are visible to your own reads immediately.
- Nothing is visible to other handles, to the `Database`'s own `query` / `get`, or to other
  processes until `commit()`.
- Write through `tx`. A write on the `Database` itself (`db.put`, `db.execute`, another
  `db.begin()`) waits for the open transaction, so on the same thread it waits
  `busyTimeoutMs` and throws `DB_ERR_BUSY`.
- A failed statement does not end the transaction, and changes nothing: a refused write, a
  delete that a reference holds back and a multi-row `UPDATE` that fails on one record all
  leave the data as it was. You decide: fix and continue, or `rollback()`.
- `rollback()` discards every write, and any ids generated from an `ID INTEGER` counter are
  handed out again next time. UUIDs are never reused either way.

## SQL-level transactions

The same thing in SQL, useful for scripts and the CLI:

```js
db.execute("BEGIN; PUT a:1 {}; PUT b:1 {}; COMMIT;");          // undefined
db.execute("BEGIN;");                                           // undefined
db.query('INSERT INTO invoices (doc) VALUES ({"total":1});');   // [ { id: 7 } ]   invoices is ID INTEGER, ids 1 to 6 taken
db.execute("ROLLBACK;");                                        // undefined; invoices:7 is gone and 7 is handed out again
```

A `BEGIN` left open on a handle keeps later `execute`, `query`, `get`, `put`, `insert` and
`delete` calls inside it until `COMMIT` or `ROLLBACK`; meanwhile `begin()`, `transaction()` and
`close()` throw `DB_ERR_BUSY`. A script that fails after its `BEGIN` stops at the failing
statement and leaves the transaction open, so catch the error and run `ROLLBACK`:

```js
try {
  db.execute("BEGIN; DELETE users:nobody; COMMIT;");
} catch (e) {
  e.message;                  // "DB_ERR_NOT_FOUND: no record users:nobody"
  db.execute("ROLLBACK;");    // undefined
}
```

## Read transactions and snapshots

`begin("read")` pins a snapshot: every query inside sees the database as it was at `begin`,
however many commits other writers make meanwhile. Writes inside it fail with
`DB_ERR_READONLY`. End it with `rollback()` or `commit()`, which are equivalent for a read
transaction.

```js
const r = db.begin("read");
const count = r.query("SELECT COUNT(*) AS n FROM orders")[0].n;   // 2
db.insert("orders", { user: "a02", total: 5 });                    // commits outside the snapshot
const sum = r.query("SELECT SUM(total) AS t FROM orders")[0].t;   // 35: the new order is not seen
r.rollback();                                                      // undefined
```

A `query` outside a transaction reads one snapshot too; it is released by the time you get
the array.

## One writer at a time

Across handles and processes, one write transaction runs at a time; the others wait up to
`busyTimeoutMs` (default 5 s) and then fail with `DB_ERR_BUSY`. Readers never wait and never
block a writer. Design for this:

- Keep write transactions short: compute first, write last.
- Batch bulk loads into transactions of about a thousand rows: one commit per batch instead
  of one per row. A statement's `executeMany(rows)` on a `Database` is such a transaction.
- Do slow reporting in read transactions or with `queryAsync` on Node, which runs on a
  background thread and leaves the event loop free; read a large result with `iterate`.

## Labels and principals inside transactions

`setLabel` and `setPrincipal` on the `Database` apply to transactions started afterwards, not
to one already open. The usual pattern for a request handler: set both, run the request's
work in one transaction, clear both.

```js
// `user` is the end user's address, "users:m00001"; policies see it as @principal and its
// bare id "m00001" as @principal.id.
function withUser(user, fn) {
  db.setLabel("app");
  db.setPrincipal(user);
  try { return db.transaction(fn); } finally { db.setLabel(null); db.setPrincipal(null); }
}
```

## Async

Each `queryAsync` / `executeAsync` call is one transaction of its own, run on a background
thread with the Node-API addon. For several statements in one transaction off the event
loop, use `transactionAsync` (or `beginAsync`, whose transaction you end yourself):

```js
const n = await db.transactionAsync(async (tx) => {
  await tx.execute('PUT a:1 {"n":1};');                             // undefined
  await tx.execute('PUT b:1 {"n":2};');                             // undefined
  return (await tx.query("SELECT COUNT(*) AS n FROM a"))[0].n;      // sees its own writes
});
// n === 1; committed. Had the function thrown, nothing would be written.
```

A script sent whole still works: `await db.executeAsync('BEGIN; PUT a:1 {"n":1}; COMMIT;')`
resolves to `undefined`.

The writes of one handle run one at a time, in the order they were made: `executeAsync`
calls, async transactions and `begin()` transactions take turns. A call that waits its turn
holds no thread and rejects with `DB_ERR_BUSY` after `busyTimeoutMs`. Reads never wait.

While a write transaction of a handle is open, write through that transaction: a
synchronous `db.execute` write on the handle itself throws `DB_ERR_BUSY` at once.
