# Transactions

**edbe 0.1.11 (Alpha)**

## Implicit: one statement, one transaction

Without a transaction, every `Execute`, `Query`, `Put`, `Insert`, `Get` and `Delete` call is
its own transaction. A write is durable (per `Mode`) when the call returns. A `Query`
that returns rows from a write (`PUT`, `INSERT`, `UPDATE`, `DELETE FROM`) commits before you
see the rows.

```csharp
db.Put("users:m00001", new { name = "M00001" });     // committed
db.Insert("events", new { kind = "login" });         // committed; returns "018f6e2a-7c3b-7d41-9a2e-4f1c8b7d2a10"
```

## Explicit: several statements, one commit

`Begin()` returns a `Transaction` that rolls back on `Dispose` unless `Commit` was called,
so a `using` block is the safe form: if an exception leaves the block, nothing is written.

```csharp
long total;
using (var tx = db.Begin())
{
    tx.Insert("orders", new { user = "m00001", total = 10 });      // user holds the bare id of users:m00001
    tx.Insert("orders", new { user = "m00001", total = 25 });
    total = tx.Query("SELECT SUM(total) AS t FROM orders WHERE user = ?", "m00001")[0].Get<long>("t");
    tx.Commit();
}
// total == 35
```

Always end a transaction: an abandoned write transaction holds the writer slot until the
process exits.

Inside a transaction:

- Your own writes are visible to your own reads immediately.
- Nothing is visible to other handles or processes until `Commit()`.
- A failed statement does not end the transaction, and changes nothing: a refused write, a
  delete that a reference holds back and a multi-row `UPDATE` that fails on one record all
  leave the data as it was. You decide: fix and continue, or `Rollback()`.
- `Rollback()` discards every write, and any ids generated from an `ID INTEGER` counter are
  handed out again next time. UUIDs are never reused either way.
- A `Transaction` (and a `Statement` of it) is used by one thread at a time, whichever it is:
  an `await` between two calls may resume on another thread. Two threads must not call it at
  once.

## SQL-level transactions

The same thing in SQL, useful for scripts and the CLI:

```csharp
db.Execute("BEGIN; PUT a:1 {}; PUT b:1 {}; COMMIT;");
db.Execute("CREATE COLLECTION invoices ID INTEGER START 7;");
db.Execute("BEGIN;");
db.Query("INSERT INTO invoices (doc) VALUES ({\"total\":1});");   // [ { "id": 7 } ]
db.Execute("ROLLBACK;");                                          // invoices:7 is gone and id 7 will be handed out again
```

A `BEGIN` left open on a handle keeps later calls on it inside that transaction until
`COMMIT` or `ROLLBACK`; a `Begin()` meanwhile waits like any other writer and throws
`DB_ERR_BUSY`.

## Read transactions and snapshots

`Begin(false)` pins a snapshot: every query inside sees the database as it was at `Begin`,
however many commits are made meanwhile. Writes inside it fail with `DB_ERR_READONLY`. End
it with `Rollback()`, `Commit()` or `Dispose()`, which are equivalent for a read
transaction.

```csharp
using (var r = db.Begin(false))
{
    db.Insert("orders", new { user = "a02", total = 5 });      // committed, but not in r's snapshot
    r.Query("SELECT COUNT(*) AS n FROM orders");               // [ { "n": 2 } ]
    r.Query("SELECT SUM(total) AS t FROM orders");             // [ { "t": 35 } ]
}
db.Query("SELECT COUNT(*) AS n FROM orders");                  // [ { "n": 3 } ]
```

A `Query` outside a transaction collects its rows before returning, so its snapshot is
released by the time you get the list.

## One writer at a time

Within a process and across processes, one write transaction runs at a time; the others wait
up to `BusyTimeoutMs` (default 5 s) and then fail with `DB_ERR_BUSY`. Readers never wait and
never block a writer. Design for this:

- Keep write transactions short: compute first, write last.
- Batch bulk loads into transactions of about a thousand rows: one commit per batch instead
  of one per row.
- Do slow reporting in read transactions or with `QueryAsync`, which runs on the thread pool.

## Labels and principals inside transactions

`SetLabel` and `SetPrincipal` on the `Database` apply to transactions started afterwards,
which is the usual pattern for a request handler: set both, run the request's work in one
transaction, clear both. A `Transaction` can also override them for itself with its own
`SetLabel` / `SetPrincipal`.

```csharp
T WithUser<T>(string userAddress, Func<Transaction, T> fn)   // "users:m00001": the principal is an address
{
    db.SetLabel("app");
    db.SetPrincipal(userAddress);
    try
    {
        using var tx = db.Begin();
        var result = fn(tx);
        tx.Commit();
        return result;
    }
    finally { db.SetLabel(null); db.SetPrincipal(null); }
}

// with GRANT SELECT, UPDATE ON users TO app WHERE id = @principal.id
WithUser("users:m00001", tx => tx.Query("SELECT name FROM users"));   // [ { "name": "M00001" } ]
```

## Async

`QueryAsync`, `ExecuteAsync` and `SubmitAsync` run off the calling thread. For one
independent write, let `ExecuteAsync` handle the implicit transaction. This schedules
one task and avoids separate trips to the thread pool for begin and commit.

```csharp
await db.ExecuteAsync("INSERT INTO orders (item) VALUES (?)", default, "lamp");
```

For several statements that can run together, send one script with explicit transaction
boundaries.

```csharp
await db.ExecuteAsync("BEGIN; PUT a:1 {\"n\":1}; PUT b:1 {\"n\":2}; COMMIT;");
```

When the program has to look at one statement's rows before it writes the next, begin an
[AsyncTransaction](api.md#asynctransaction): `await db.BeginAsync()` gives a transaction
whose every step is a task on the thread pool, so no step blocks the thread that calls it.

```csharp
await using (var tx = await db.BeginAsync())
{
    var stock = await tx.QueryAsync<long>("SELECT stock FROM items WHERE id = ?", default, "lamp");   // [ 3 ]
    if (stock[0] > 0)
    {
        await tx.ExecuteAsync("UPDATE items SET stock = stock - 1 WHERE id = ?", default, "lamp");
        await tx.ExecuteAsync("INSERT INTO orders (item) VALUES (?)", default, "lamp");
        await tx.CommitAsync();
    }
}   // left without CommitAsync (nothing in stock, an exception), it is rolled back
```

Async write transactions of one handle take turns in `BeginAsync`, in the order they were
begun, and one that waits holds no thread; it fails with `DB_ERR_BUSY` after `BusyTimeoutMs`.
The writer is held until the transaction ends, across everything the program awaits in
between, so await nothing slow inside one.

For a short transaction with application logic and no asynchronous work, you can run
the entire synchronous transaction in one task. This keeps the read and both writes
atomic while scheduling only one worker.

```csharp
await Task.Run(() =>
{
    using var tx = db.Begin();
    if (tx.ExecuteScalar<long>("SELECT stock FROM items WHERE id = ?", "lamp") <= 0)
        return;
    tx.Execute("UPDATE items SET stock = stock - 1 WHERE id = ?", "lamp");
    tx.Execute("INSERT INTO orders (item) VALUES (?)", "lamp");
    tx.Commit();
});
```

Keep concurrency bounded with this approach. A synchronous `Begin()` occupies a worker
while it waits for the writer. Prefer `BeginAsync` when many callers may queue or you
need cancellation while waiting.
