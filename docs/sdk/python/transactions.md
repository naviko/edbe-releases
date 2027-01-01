# Transactions

**edbe 0.1.11 (Alpha)**

## Implicit: one call, one transaction

Without a transaction, every `execute`, `query`, `put`, `insert`, `get` and `delete` call is
its own transaction. A write is durable (per `mode`) when the call returns. A `query`
that returns rows from a write (`PUT`, `INSERT`, `UPDATE`, `DELETE FROM`) commits before you
see the rows.

```python
db.put("users:m00001", {"name": "M00001"})     # None: committed
db.insert("events", {"kind": "login"})         # "01a1cbc6-568e-7000-a028-e7db2e5b7fbe": committed
```

## Explicit: several statements, one commit

`begin()` as a context manager is the safe form: the block commits when it ends normally and
rolls back when an exception leaves it, which then propagates.

```python
with db.begin() as tx:
    tx.insert("orders", {"user": "m00001", "total": 10})     # "01a1cbc6-568f-7000-81e1-42c2a71f5864"
    tx.insert("orders", {"user": "m00001", "total": 25})     # "01a1cbc6-568f-7001-91e8-7c15fd8e7109"
    total = list(tx.query("SELECT SUM(total) AS t FROM orders WHERE user = ?", "m00001"))[0]["t"]
# total == 35
```

Driving it yourself: always end it. An abandoned write transaction holds the writer slot
until the process exits, and `close()` raises `DB_ERR_BUSY` while it is open.

```python
tx = db.begin()            # "write" by default
try:
    tx.execute('PUT users:m00001 {"name":"M00001"};')
    tx.commit()
except Exception:
    tx.rollback()
    raise
```

Inside a transaction:

- Your own writes are visible to your own reads immediately.
- Nothing is visible to other handles or processes until `commit()`.
- A failed statement does not end the transaction, and changes nothing: a refused write, a
  delete that a reference holds back and a multi-row `UPDATE` that fails on one record all
  leave the data as it was. You decide: fix and continue, or `rollback()`.
- `rollback()` discards every write, and any ids generated from an `ID INTEGER` counter are
  handed out again next time. UUIDs are never reused.
- A `Transaction` is used by one thread at a time, whichever it is; two threads must not call
  it at once.

## SQL-level transactions

The same in SQL, for scripts and the CLI:

```python
db.execute("BEGIN; PUT a:1 {}; PUT b:1 {}; COMMIT;")                 # None
db.execute("BEGIN;")                                                 # None
list(db.query('INSERT INTO invoices (doc) VALUES ({"total":1});'))   # [{"id": 7}]  (invoices is ID INTEGER, next id 7)
db.execute("ROLLBACK;")                                              # None: invoices:7 is gone
db.insert("invoices", {"total": 2})                                  # 7
```

A `BEGIN` left open on a handle keeps that handle's later `execute`, `query` and `insert`
calls inside it until `COMMIT` or `ROLLBACK`. `get` reads the committed data outside it, and
`put`, `delete` and `begin()` wait for it as for any other writer and raise `DB_ERR_BUSY`
after `busy_timeout_ms`. Prefer `begin()` in Python code.

## Read transactions and snapshots

`begin("read")` pins a snapshot: every query inside sees the database as it was at `begin`,
however many commits other writers make meanwhile. Writes inside it raise
`DB_ERR_READONLY`. End it with `rollback()` or `commit()`, which are equivalent for a read
transaction; the context manager does either.

```python
with db.begin("read") as r:
    count = list(r.query("SELECT COUNT(*) AS n FROM orders"))[0]["n"]
    total = list(r.query("SELECT SUM(total) AS t FROM orders"))[0]["t"]   # consistent with count
```

A `query` without arguments outside a transaction returns a streaming `Result` that holds its
snapshot while you iterate; exhaust or `close()` it promptly, as you would end a read
transaction.

## One writer at a time

Within a process and across processes, one write transaction runs at a time; the others wait
up to `busy_timeout_ms` (default 5 s) and then raise `DB_ERR_BUSY`. Opening another handle on
the same file also waits while a write transaction is open. Readers never wait and never
block a writer. Design for this:

- Keep write transactions short: compute first, write last.
- Batch bulk loads into transactions of about a thousand rows: one commit per batch instead
  of one per row.
- Do slow reporting in read transactions, or with `aquery` under asyncio, which runs on a
  worker thread while the event loop keeps going.

## Labels and principals inside transactions

`set_label` and `set_principal` on the `Database` apply to transactions started afterwards,
which is the usual pattern for a request handler: set both, run the request's work in one
transaction, clear both. A `Transaction` can also override them for itself, leaving the
handle's unchanged.

```python
def with_user(user_address, fn):           # the address, e.g. "users:m00001"
    db.set_label("app")
    db.set_principal(user_address)
    try:
        with db.begin() as tx:
            return fn(tx)
    finally:
        db.set_label(None)
        db.set_principal(None)

with db.begin("read") as tx:
    tx.set_label("app")                    # None
    tx.set_principal("users:a02")          # None
```

## Async

`aquery` / `aexecute` / `asubmit` are each one transaction of their own, off the event loop.
For one independent write, use `await db.aexecute(sql, *args)`. Wrapping it in
`atransaction` adds separate calls to a worker for begin and commit.
For several statements in one transaction off the loop, use `atransaction` (or `abegin`,
whose transaction you end yourself):

```python
async with db.atransaction() as tx:
    await tx.execute('PUT a:1 {"n":1}')                    # None
    await tx.execute('PUT b:1 {"n":2}')                    # None
    await tx.query("SELECT COUNT(*) AS n FROM a")          # [{"n": 1}]  sees its own writes
# committed here; had the block raised, nothing would be written
```

A script sent whole still works: `await db.aexecute('BEGIN; PUT a:1 {"n":1}; COMMIT;')`
returns `None`.

The async writes of one handle run one at a time, in the order they were made, and take
turns with its `begin()` transactions. A call that waits its turn holds no thread and raises
`DB_ERR_BUSY` after `busy_timeout_ms`. A read waits for no write's turn; behind a call that
runs long it waits about a millisecond, then runs on a thread of its own.
