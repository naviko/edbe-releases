# API reference

**edbe 0.1.9 (Alpha)**

```js
const { Database, Transaction, Statement, EdbeError } = require("edbe");
```

Every example shows the complete value a call returns. Engine errors are thrown as `EdbeError`
objects, a subclass of `Error`, with `code` and `status` ([errors](errors.md)).

## Database

### new Database(file = ":memory:", options = {})

Opens or creates the database file. `":memory:"` is process-local and discarded on close.

| Option | Default | Meaning |
| --- | --- | --- |
| `pageSize` | 4096 | page size for a new file: a power of two from 512 to 32768 (anything else throws `DB_ERR_INVALID_ARG` from the constructor); an existing file keeps its own |
| `mode` | `"default"` | what a commit promises. `"default"`: survives a crash of your process or of the OS, on Linux also a power loss. `"durable"`: also survives a power loss on macOS (on Linux the same as `"default"`). `"fast"`: survives a crash of your process and is much faster for many small commits; a crash of the OS or a power loss may drop the most recent commits, never the file. See [storage and durability](../../storage.md#durability-modes) |
| `readOnly` | `false` | refuse writes with `DB_ERR_READONLY` |
| `createIfMissing` | `true` | create a missing database |
| `exclusive` | `false` | refuse other handles and processes |
| `journal` / `replica` | `false` | record commits with `exclusive: true` or open a replica for replay |
| `maxDocumentBytes`, `maxQueryMemory`, `maxTxMemory` | engine defaults | byte limits per document, query and transaction |
| `maxTraversalDepth`, `maxSnapshots` | engine defaults | traversal depth and simultaneous snapshots |
| `busyTimeoutMs` | 5000 | how long a write waits for another writer before `DB_ERR_BUSY` |
| `walCheckpointBytes` | 16 MB | `"fast"`: how much recent work `app.edbe.wal` holds before it is moved into the main file |
| `encryptionKey` | none | a `Buffer`, `Uint8Array` or string: the key `encrypt()`, `decrypt()` and `ENCRYPTED` fields use ([encryption](../../encryption.md)) |
| `durability`, `wal` | | low-level settings for testing; use `mode` instead |

```js
const db = new Database("app.edbe", { mode: "fast", busyTimeoutMs: 10000 });
```

An open that fails throws with the reason:

```js
new Database("/data/none/app.edbe");
// throws EdbeError: DB_ERR_IO: cannot create /data/none/app.edbe: No such file or directory
```

### execute(sql, params?)

Runs one or more statements and discards any rows. Returns `undefined`. `params` are bound to
the placeholders in order.

```js
db.execute("CREATE COLLECTION invoices ID INTEGER;");
db.execute('PUT users:morgan {"name":"Morgan"};');                       // the {"id"} row is discarded
db.execute("UPDATE users SET age = ? WHERE id = ?", [32, "morgan"]);   // the id, not the address
db.execute("BEGIN; DELETE users:old; DELETE users:older; COMMIT;");   // a script
```

A script that fails after its `BEGIN` stops at the failing statement and leaves the
transaction open on the handle; run `ROLLBACK` ([SQL-level transactions](transactions.md#sql-level-transactions)).

### query(sql, params?)

Runs the statements and returns the rows of the last one as an array of plain objects, `[]`
when it returns none (a `DELETE` by key, a DDL statement, a query that matches nothing). An
`UPDATE` or a `DELETE FROM` returns one row, `{ affected: n }`: the number of records it
changed.

```js
db.query("SELECT name, age FROM users WHERE city = ? ORDER BY age DESC", ["Miami"]);
// [ { name: "Morgan", age: 32 }, { name: "Ana", age: 27 } ]

db.query('PUT projects {"name":"Docs"};');
// [ { id: "018f6e2a-7c3b-7d41-9a2e-4f1c8b7d2a10" } ]

db.query("UPDATE users SET age = 32 WHERE id = 'morgan';");
// [ { affected: 1 } ]

db.query("UPDATE users SET age = 32 WHERE id = 'nobody';");
// [ { affected: 0 } ]

db.query("GET users:morgan;");
// [ { id: "morgan", age: 32, city: "Miami", name: "Morgan" } ]

db.query("GET users:nobody;");
// []

db.query("SELECT id, collection FROM users WHERE id = ?", ["morgan"]);
// [ { id: "morgan", collection: "users" } ]

db.query("SELECT name, email FROM users WHERE id = ?", ["ana"]);
// [ { name: "Ana", email: null } ]            a field the record does not have is null

db.query("SELECT COUNT(*) AS n FROM users");
// [ { n: 2 } ]

db.query("EXPLAIN SELECT name FROM users WHERE city = 'Tampa';");
// [ { depth: 0, operator: "Project", detail: "name", est_rows: 1 },
//   { depth: 1, operator: "Filter", detail: "city = 'Tampa'", est_rows: 1 },
//   { depth: 2, operator: "CollectionScan", detail: "users", est_rows: 2 } ]
```

Any statement of the [query language](../../query-language.md) goes through `query`: joins,
subqueries, queries in `FROM` and `WITH`; [example 6](examples.md#6-references-subqueries-and-queries-as-sources)
runs them. A column is named after its expression text unless aliased: `SELECT p.name FROM
projects p ...` yields `{ "p.name": ... }`, and `COUNT(*)` without an alias yields
`{ "COUNT(*)": 2 }`. The `id` column is the record's own id (see [Rows and values](#rows-and-values)).

### get(address)

The record as an object with `id` and its top-level fields, or `null` when the address
(`collection:id`) does not exist or a policy hides it. `id` is the bare id: a string, or a
number in an `ID INTEGER` collection. A malformed address (no `:`) throws `DB_ERR_INVALID_ARG`.

```js
db.get("users:morgan");    // { id: "morgan", age: 32, city: "Miami", name: "Morgan" }
db.get("invoices:100");    // { id: 100, total: 10 }
db.get("users:nobody");    // null
```

### put(address, doc)

Creates or replaces the record at the address `collection:id`. `doc` is an object or the text
of a JSON document. Returns `undefined`. Replacing a record keeps its edges. In a collection
declared `ID INTEGER` the id must be a plain decimal (`DB_ERR_INVALID_ARG` otherwise). A
document that breaks a declared rule, or names a record that does not exist in a `REF` field,
throws `DB_ERR_CONSTRAINT`.

```js
db.put("users:morgan", { name: "Morgan", city: "Miami" });   // undefined
```

A document that is not an object (an array, a number) is stored and read back as
`{ id, value }`: `db.put("lists:1", [1, 2])` then `db.get("lists:1")` returns
`{ id: "1", value: [ 1, 2 ] }`. Given only a collection name, `put("projects", doc)` inserts
under a generated id and returns `undefined`; use `insert` to get the id. To see the id as a
row use `query('PUT address {...}')`, which returns `[ { id: "morgan" } ]` for the write above.

### insert(collection, doc)

Inserts `doc` under a generated id of the collection's kind and returns that id
(`string | number`): a UUIDv7 string by default; the next counter value, as a number, for a
collection created `ID INTEGER`; a collection created `ID STRING` throws
`DB_ERR_INVALID_ARG`. A collection that does not exist is created with UUID ids. It never
overwrites. The record's address is `` `${collection}:${id}` ``.

```js
const id = db.insert("projects", { name: "Docs" });   // "018f6e2a-7c3b-7d41-9a2e-4f1c8b7d2a10"
db.get(`projects:${id}`);                             // { id: "018f6e2a-7c3b-7d41-9a2e-4f1c8b7d2a10", name: "Docs" }
db.execute("CREATE COLLECTION invoices ID INTEGER START 100;");
db.insert("invoices", { total: 10 });                 // 100
db.insert("invoices", { total: 20 });                 // 101
```

Integer ids stop at 2^53 - 1 (9007199254740991), so they are exact as JavaScript numbers: the
next `insert` past that throws `DB_ERR_LIMIT`, and an explicit id above it throws
`DB_ERR_INVALID_ARG`. An insert that fails uses up no integer id.

### delete(address)

Removes the record at `collection:id` and its edges in both directions, and applies the
`ON DELETE` rule of every reference that names it. Returns `undefined`; throws
`DB_ERR_NOT_FOUND` when the address is absent and `DB_ERR_CONSTRAINT` when a reference holds
the record back ([references](../../schemas.md#on-delete)).

```js
db.delete("users:old");        // undefined
db.delete("users:old");        // throws EdbeError: DB_ERR_NOT_FOUND: no record users:old
```

### prepare(sql)

Returns a reusable [Statement](#statement): the text is parsed once, and each run takes new
parameter values. `db.close()` finalizes the statement automatically. Call `finalize()`
to release it sooner.

```js
const byCity = db.prepare("SELECT name FROM users WHERE city = ? ORDER BY name");
byCity.all(["Miami"]);      // [ { name: "Ana" }, { name: "Morgan" } ]
byCity.get(["Nowhere"]);    // null
byCity.finalize();          // undefined
```

`execute` and `query` with parameters keep up to 64 statements parsed per handle, so a loop
that runs the same text parses it once without `prepare`.

### begin(mode = "write")

Starts a transaction and returns a [`Transaction`](#transaction). `"write"` takes the single
writer slot; `"read"` pins a snapshot and refuses writes. End it with `commit()` or
`rollback()`. Throws `DB_ERR_BUSY` while a `BEGIN` run through `execute` or `query` is open on
the handle.

While a write transaction of a handle is open (from `begin()` or `beginAsync()`), a
synchronous write on the handle itself (`db.execute`, `db.put`, `db.insert`, `db.delete`, a
second `db.begin()`, a write statement prepared on the handle) throws `DB_ERR_BUSY` at once:
it could only wait for the transaction it is called beside. Write through the transaction.
Reads on the handle go on, on their own snapshot.

### transaction(fn, mode = "write")

Runs `fn(tx)` in a transaction: commits when `fn` returns, rolls back and rethrows when it
throws. Returns `fn`'s return value. `fn` must be synchronous: an `async` function returns at
its first `await`, the transaction commits there, and a later call on `tx` throws
`DB_ERR_TX_STATE`.

```js
const ids = db.transaction((tx) => {
  const a = tx.insert("invoices", { total: 10 });
  const b = tx.insert("invoices", { total: 20 });
  tx.execute("LINK ? ->follows-> ?", [`invoices:${a}`, `invoices:${b}`]);   // LINK takes addresses
  return [a, b];
});
// ids === [ 102, 103 ]
```

### queryAsync(sql, params?, options?) / executeAsync(sql, params?, options?)

Promise forms of `query` and `execute`. Each call is one transaction of its own. With the
Node-API addon it runs on a background thread and the event loop keeps turning; with Bun's
`bun:ffi` backend it runs before the promise is returned ([Bun](#bun)). A failure rejects the
promise with the same error object `query` throws, carrying that call's own message whatever
else the handle is running.

```js
const rows = await db.queryAsync("SELECT COUNT(*) AS n FROM users");
// rows === [ { n: 2 } ]
await db.executeAsync('PUT users:ana {"name":"Ana"};');   // resolves to undefined
```

- Reads run beside each other and beside a write, each on its own snapshot.
- Writes of one handle run one at a time, in the order they were made. One that waits (for
  another async write, an [`AsyncTransaction`](#asynctransaction) or a `begin()` transaction
  of the same handle) waits in the SDK and holds no thread; after `busyTimeoutMs` it rejects
  with `DB_ERR_BUSY`.
- The call runs under the label and principal the handle has when the call is made.
- `options.signal` (an `AbortSignal`) cancels that one call: its promise rejects with
  `DB_ERR_INTERRUPTED`, and a write changes nothing.

```js
const stop = new AbortController();
const report = db.queryAsync("SELECT kind, COUNT(*) AS n FROM events GROUP BY kind", [], { signal: stop.signal });
stop.abort();          // undefined
await report;          // rejects: EdbeError DB_ERR_INTERRUPTED
```

A script that opens its own transaction (`BEGIN; ...; COMMIT;`) runs as it stands, on the
handle. Async calls do not join a `BEGIN` left open on the handle by `execute`.

One awaited call is a trip to a background thread and back: about 35 µs for a read by id
that `query` answers in 3. Use `query` for a read by id and the promise forms for a query
that takes long, or for many calls at once (64 reads by id under way together take 6 µs
each).

### insertAsync(collection, doc, options?) / executeManyAsync(sql, rows, options?)

Promise forms of `insert` and of a statement's `executeMany`: one transaction for the whole
batch, committed once. When a run fails the promise rejects and nothing of the batch is kept.

```js
await db.insertAsync("invoices", { total: 10 });                                             // 104
await db.executeManyAsync("INSERT INTO invoices (total) VALUES (?)", [[20], [30], [40]]);    // 3
```

### beginAsync(mode = "write", options?) / transactionAsync(fn, mode = "write")

`beginAsync` resolves to an [`AsyncTransaction`](#asynctransaction): `"write"` once the
handle's writer is free, `"read"` at once. `transactionAsync` runs `fn(tx)` in one, commits
when its promise resolves and rolls back when it rejects; it resolves to what `fn` resolved
to.

```js
const total = await db.transactionAsync(async (tx) => {
  await tx.execute("UPDATE accounts SET balance = balance - ? WHERE id = ?", [50, "a"]);   // undefined
  await tx.execute("UPDATE accounts SET balance = balance + ? WHERE id = ?", [50, "b"]);   // undefined
  return (await tx.query("SELECT SUM(balance) AS total FROM accounts"))[0].total;
});
// total === 200
```

### iterate(sql, params?, options?)

The rows of a query as an async iterator, read in batches of at most `options.batchSize`
(1000) rows and about 1 MB of text. With the Node-API addon the next batch is read on a
background thread while the loop works on the one before, so a result of any size takes the
memory of two batches, and the event loop turns between batches. The query reads one
snapshot from its first row to its last. Leaving the loop early ends it.

```js
let n = 0;
for await (const row of db.iterate("SELECT id, total FROM invoices WHERE total > ?", [0])) {
  n += row.total;      // row: { id: 102, total: 10 }
}
```

Outside a loop, `next()` resolves to the next row and `return()` ends the query:

```js
const rows = db.iterate("SELECT id FROM invoices ORDER BY id");
await rows.next();      // { value: { id: 102 }, done: false }
await rows.return();    // { value: undefined, done: true }
await rows.next();      // { value: undefined, done: true }
```

`queryAsync` builds every row object at once on the event loop: fine for a page, a pause of
about 50 ms per 100,000 rows. Use `iterate` for results of that size.

### interrupt()

Cancels what this handle is running: the statement of a synchronous call (from another
thread) and every async call under way. Each fails with `DB_ERR_INTERRUPTED`; an interrupted
write changes nothing. Returns `undefined`.

### setLabel(label) / getLabel()

Restricts the handle to what `GRANT` gave `label`; `null` restores unrestricted access.
`getLabel()` returns the label or `null`. The label applies to later calls and to
transactions begun afterwards, not to one already open. See the
[permissions example](examples.md#4-multi-tenant-permissions).

### setPrincipal(address) / getPrincipal()

The address (`collection:id`) of the acting end user. Row-level policies see it as
`@principal` (the address itself), `@principal.id` (the bare id, typed like the collection's
ids: `"morgan"`, or `7` for `ID INTEGER`), `@principal.collection` (`"users"`) and
`@principal.<field>` (a field of that record, `@principal.org`). A reference field that
stores a user's id is compared with `@principal.id`. `null` clears it. `getPrincipal()`
returns the address or `null`.

```js
db.put("posts:1", { owner: "morgan", title: "Hello", public: false });   // undefined
db.put("posts:2", { owner: "ana", title: "Draft", public: false });      // undefined
db.execute("GRANT SELECT ON posts TO app WHERE owner = @principal.id OR public = true;");
db.setLabel("app");                      // undefined
db.setPrincipal("users:morgan");         // undefined
db.getPrincipal();                       // "users:morgan"
db.query("SELECT title FROM posts");     // [ { title: "Hello" } ]
db.get("posts:2");                       // null
db.setLabel(null);
db.setPrincipal(null);
```

### setCommitHook(fn, options?)

Calls `fn(txid, changes)` for every commit made through this handle; `null` removes it. `fn`
runs on the event loop, after the commit is durable, in the order of the commits, whether the
commit was made by a synchronous call or by `executeAsync`. `changes` lists each record the
commit inserted, updated or deleted, once, as the net difference
(`{ kind: "insert" | "update" | "delete", collection, id }`, the id a number in an
`ID INTEGER` collection, plus `doc`, the removed document, on a delete with
`{ deletedDocs: true }`), then `{ kind: "schema" | "grants" | "edges" }` when those changed.
A record inserted and deleted in the same commit is not listed, and a rolled-back transaction
calls nothing. Past 10,000 records a transaction lists `{ kind: "collection", collection }`
once per collection instead. Returns `undefined`.

The hook does not keep the process alive: a script that ends right after a commit may end
before `fn` is called. `close()` delivers what is still queued.

```js
const db = new Database();
db.execute("CREATE COLLECTION items ID INTEGER;");                              // undefined
db.setCommitHook((txid, changes) => console.log(txid, changes), { deletedDocs: true });   // undefined
db.execute('BEGIN; INSERT INTO items (doc) VALUES ({"n":1}); UPDATE items SET n = 5; COMMIT;');
// 2 [ { kind: 'insert', collection: 'items', id: 1 } ]
db.execute("DELETE items:1");
// 3 [ { kind: 'delete', collection: 'items', id: 1, doc: { n: 5 } } ]
db.setCommitHook(null);                                                         // undefined
```

### check()

Runs the structural check and returns the parsed report. A non-empty `problems` lists what is
wrong; `check()` returns the report rather than throwing.

```js
db.check();                // a new database holding two records
// { pages: 1, leaves: 1, entries: 3, depth: 1, overflow_values: 0, index_entries: 0, problems: [] }
```

### checkpoint()

`"fast"` mode: moves recent commits from `app.edbe.wal` into the main file, so the file can be
copied on its own. This also happens automatically as the log grows and when the last
connection closes. Waits for a running write transaction to finish. Returns `undefined` in
every mode.

### close()

Finalizes statements created by `db.prepare()`, then closes the database. Returns
`undefined`. A second call does nothing.

End open transactions (including SQL `BEGIN`) and await async calls first. An open
transaction, an async call under way or an open `iterate` loop makes it throw `DB_ERR_BUSY`.
The database stays usable. Statements already finalized by the attempt stay finalized.
Statements created by `tx.prepare()` remain usable until commit or rollback.

### closeAsync()

Waits for the async calls under way, then closes as `close()` does, with the closing itself
(in `"fast"` mode: the last checkpoint) off the event loop. Resolves to `undefined`. An
`AsyncTransaction` or `iterate` loop that is still open rejects it with `DB_ERR_BUSY`.

### checkAsync() / checkpointAsync() / compactAsync(path) / snapshotCopyAsync(path)

Promise forms of `check`, `checkpoint`, `compact` and `snapshotCopy`, which read or write
the whole file: off the event loop with the Node-API addon. They resolve to what the
synchronous forms return.

```js
(await db.checkAsync()).problems;               // []
await db.snapshotCopyAsync("backup.edbe");      // 7n  the txid of the copy
```

### Database.abiVersion()

Returns the C ABI version of the linked engine, currently `{ major: 1, minor: 12 }`.

### Database.version()

The engine's version string: `"0.1.9"`.

### Database.asyncBackend

`"thread-pool"` with the Node-API addon, or `"sync"` with Bun's `bun:ffi` backend.

### Database.backend

The backend the process loaded: `"node-api"` (the addon, on Node and on Bun when it is
built) or `"bun:ffi"`.

### Statistics, compaction and replication

`db.stats()` returns counters as `bigint` values. `db.indexSeeks(name)` counts
seeks on one index. `db.statsReset()` resets counters. `db.compact(path)` writes
a compact copy to a new file.

Open the primary with `{ journal: true, exclusive: true }`. Start a replica from
a snapshot and keep the last applied transaction ID for the next read.

```js
let after = primary.snapshotCopy(path);
const replica = new Database(path, { replica: true });
for (const entry of Database.splitJournal(primary.journalRead(after))) {
  after = replica.journalApply(entry);
}
```

Repeat the read until empty. Transaction IDs are `bigint` values. Entries and
payloads are buffers. Pass `primary.journalInfo().pageSize` as the second argument
to `Database.journalEntryPayload(entry, pageSize)` and
`Database.journalEntryChanges(entry, pageSize)`. Use `journalSetTerm(term)` to
set the term and `journalTruncate(after)` to remove entries through that ID.

## Transaction

Returned by `begin()` and passed to `transaction(fn)`. See [transactions](transactions.md)
for the model.

| Method | Returns | Notes |
| --- | --- | --- |
| `execute(sql, params?)` | `undefined` | statements inside the transaction; rows discarded |
| `query(sql, params?)` | array of row objects | same shapes as `Database.query`; a `PUT` or `INSERT` yields `[ { id } ]`, an `UPDATE` or `DELETE FROM` `[ { affected } ]` |
| `insert(collection, doc)` | the generated id (`string \| number`) | same rules as `Database.insert` |
| `prepare(sql)` | a [Statement](#statement) | runs inside this transaction and sees its writes; finalized at `commit` / `rollback` |
| `setLabel(label)` / `setPrincipal(address)` | `undefined` | override identity for this transaction |
| `setPayload(bytes)` | `undefined` | attach binary data to the journal entry before commit |
| `commit()` | `undefined` | makes the writes visible, and durable per `mode` |
| `rollback()` | `undefined` | discards every write and any `ID INTEGER` ids generated inside |
| `interrupt()` | `undefined` | cancels the statement running in this transaction; the statement throws `DB_ERR_INTERRUPTED` |

After `commit()` or `rollback()`, a second `commit()` / `rollback()` does nothing, and
`execute`, `query`, `insert` and `prepare` throw `DB_ERR_TX_STATE` (`the transaction has
ended`). An error from a transaction's method carries that
transaction's own message, even while other transactions run on the same `Database`.

```js
const tx = db.begin();
try {
  tx.execute('PUT users:morgan {"name":"Morgan"};');
  tx.query("SELECT COUNT(*) AS n FROM users");      // [ { n: 1 } ]  sees its own write
  tx.commit();
} catch (e) {
  tx.rollback();
  throw e;
}
```

## AsyncTransaction

Resolved by `beginAsync()` and passed to `transactionAsync(fn)`. Every method returns a
promise. Steps run one after another in the order they were called, awaited or not; with the
Node-API addon each runs on a background thread.

| Method | Resolves to | Notes |
| --- | --- | --- |
| `execute(sql, params?, options?)` | `undefined` | `options.signal` cancels the step |
| `query(sql, params?, options?)` | array of row objects | same shapes as `Database.query` |
| `insert(collection, doc)` | the generated id (`string \| number`) | |
| `executeMany(sql, rows, options?)` | the count of records written | one statement, a parameter list per run |
| `setLabel(label)` / `setPrincipal(address)` / `setPayload(bytes)` | `undefined` | as on `Transaction` |
| `commit()` | `undefined` | after the steps called so far |
| `rollback()` | `undefined` | after the steps called so far |
| `interrupt()` | `undefined` (not a promise) | cancels the running step, which rejects with `DB_ERR_INTERRUPTED`; the transaction stays open |

A step that fails rejects its own promise and leaves the transaction open. After `commit()`
or `rollback()` a second one does nothing and the other methods reject with
`DB_ERR_TX_STATE`. A write transaction holds the handle's writer until it ends: other async
writes of the handle wait for it, a synchronous write on the handle throws `DB_ERR_BUSY`.
`close()` throws `DB_ERR_BUSY` while one is open.

```js
const tx = await db.beginAsync();
await tx.execute('PUT users:morgan {"name":"Morgan"};');     // undefined
await tx.query("SELECT COUNT(*) AS n FROM users");            // [ { n: 1 } ]
await tx.commit();                                            // undefined
```

## Statement

Returned by `Database.prepare` and `Transaction.prepare`. Every run binds `params` to the
placeholders, executes to the end and resets the statement, so a failed run (a constraint, a
duplicate id) leaves it usable for the next one.

| Method | Returns | Notes |
| --- | --- | --- |
| `run(params?)` | `undefined` | execute and discard rows |
| `allNamed(params)` | row objects | bind by name, e.g. `{ city: "Miami" }` for `:city` |
| `runMany(rows)` | row objects | run each parameter list and return all rows in order: one batch (below). With `bigint` or `Buffer` parameters the SDK runs the lists one by one, still as one batch |
| `executeMany(rows)` | number | run equal-width parameter lists as typed values and return the count of the records written: one batch (below) |
| `all(params?)` | array of row objects | every row; `[]` when there are none; a `PUT` or `INSERT` yields `[ { id } ]`, an `UPDATE` or `DELETE FROM` `[ { affected } ]` |
| `get(params?)` | a row object or `null` | the first row |
| `setLabel(label)` / `setPrincipal(address)` | `undefined` | the label / principal this statement runs and reads its rows as, over its transaction's or handle's: `""` none (the system), `null` theirs again. The handle's own are left as they are |
| `finalize()` | `undefined` | releases the statement; later runs throw `EdbeError: statement is finalized` |

```js
const docs = [{ sku: "a" }, { sku: "b" }, { sku: "c" }];
db.transaction((tx) => {
  const put = tx.prepare("INSERT INTO items (id, doc) VALUES (?, ?)");   // the bare id, not items:0
  for (const [i, doc] of docs.entries()) put.run([String(i), doc]);     // undefined
  return tx.prepare("SELECT COUNT(*) AS n FROM items").get();           // sees its own writes
});
// { n: 3 }; the statements are finalized at the commit
```

```js
db.put("posts:1", { owner: "users:1", t: "a" });   // undefined
db.put("posts:2", { owner: "users:2", t: "b" });   // undefined
db.execute("GRANT SELECT ON posts TO app WHERE owner = @principal;");
db.setLabel("app"); db.setPrincipal("users:1");
const all = db.prepare("SELECT t FROM posts ORDER BY t");
all.setLabel("");                                     // undefined: this statement reads as the system
all.all();                                            // [ { t: "a" }, { t: "b" } ]
db.query("SELECT t FROM posts");                      // [ { t: "a" } ]  the handle is still "app"
```

A statement prepared on a `Database` runs each time in its own implicit transaction. A batch
(`executeMany`, `runMany`) is one such run: one transaction, committed once. When one of its
parameter lists fails, the call throws and nothing of the batch is kept.

```js
const add = db.prepare("INSERT INTO items (id, sku) VALUES (?, ?)");
add.executeMany([["1", "a"], ["2", "b"]]);       // 2
add.executeMany([["3", "c"], ["1", "again"]]);   // throws EdbeError: DB_ERR_EXISTS: record items:1 exists already
db.query("SELECT id FROM items ORDER BY id");    // [ { id: "1" }, { id: "2" } ]  nothing of the failed batch
add.runMany([["3", "c"], ["4", "d"]]);           // [ { id: "3" }, { id: "4" } ]
```

One prepared on a `Transaction` runs inside it and is finalized with it; a batch is part of
the transaction, where the runs before a failing one stay until it commits or rolls back,
as they do under a `BEGIN` on the handle. `prepare` throws
`DB_ERR_SYNTAX` for text that does not parse. A run with fewer parameters than placeholders
binds `NULL` to the rest; a run with more throws `DB_ERR_INVALID_ARG`.

A statement prepared on a `Database` also has the promise forms `allAsync(params?,
options?)`, `getAsync`, `runAsync` and `executeManyAsync(rows, options?)`: its text run as
`queryAsync` runs it, under the statement's own label and principal.

```js
const byCity = db.prepare("SELECT name FROM users WHERE city = ?");
await byCity.allAsync(["Miami"]);     // [ { name: "Morgan" } ]
await byCity.getAsync(["Nowhere"]);   // null
```

## Parameters

Use `db.prepare("SELECT name FROM users WHERE city = :city").allNamed({ city: "Miami" })`
to bind by name. With an array, values bind in order. The first `?` is `params[0]`. `:name`
placeholders bind by position too, numbered with the `?` placeholders in one count, in order
of first appearance; a repeated name takes the same value. In a script, each statement numbers its own placeholders from 1. `execute` and `query` with no `params` (or `[]`) on text that holds a
placeholder throw `DB_ERR_INVALID_ARG: not enough parameters bound`; with some `params`, the
placeholders past the end are `NULL`.

| JavaScript value | Bound as |
| --- | --- |
| `null`, `undefined` | `NULL` |
| boolean | boolean |
| integer number | 64-bit integer (`2.0` is the integer `2`) |
| other number | double; `NaN` and the infinities are `NULL` |
| `bigint` | 64-bit integer, exact from -2^63 to 2^64 - 1; one outside that range throws a `RangeError` (`parameter 1: BigInt 18446744073709551616 is out of range (-2^63 to 2^64 - 1)`) |
| string | string; also ids (`WHERE id = ?` with `"morgan"`, `INSERT INTO c (id, doc) VALUES (?, ?)`) and addresses where the statement takes one (`LINK ? ->t-> ?`, the start of a traversal `FROM ?->owns` or `FROM ?<-owns`) |
| `Buffer` | binary bytes |
| object or array | a JSON document, as `JSON.stringify` writes it: `PUT coll ?`, `INSERT INTO coll (doc) VALUES (?)`, vector arguments to `distance()`. A `Date` binds as its ISO text |

A parameter is a value, never SQL text: it cannot name a collection or a field.

A comparison with `id` is typed by the collection. In an `ID INTEGER` collection
`WHERE id = ?` finds record 100 when bound the number `100`, and nothing when bound the text
`"100"`; in a UUID or `ID STRING` collection the id is text (`"morgan"` matches,
`"users:morgan"` and the number `7` do not). The `id` value of
`INSERT INTO c (id, doc) VALUES (?, ?)` and an address may spell the id either way: `7` or
`"7"`.

## Rows and values

Rows are the engine's JSON parsed with `JSON.parse`: numbers become numbers (integers beyond
2^53 lose precision), strings stay strings, nested documents are objects and arrays, `NULL`
is `null`. A document's fields come back in name order, after `id`. `NaN` and the infinities
in a document you write are stored as `null`.

The `id` column is the record's own id, never its address: a string for UUID and `ID STRING`
collections (`"morgan"`, `"018f6e2a-7c3b-7d41-9a2e-4f1c8b7d2a10"`), a number for `ID INTEGER`
ones (`100`). The same value is what `insert` returns and what `PUT` / `INSERT` yield in their
`{ id }` row. `SELECT *` includes `id`; the pseudo-column `collection` (the collection name)
must be asked for by name. In a query, `id`, `key` (also the record's id) and `collection`
name the pseudo-columns, never a stored field of that name: read those as `doc.id`,
`doc.key`, `doc.collection`. In `SELECT *` the record id replaces a stored `id`.

```js
db.put("users:morgan", { name: "Morgan", id: "legacy-7" });          // undefined
db.query("SELECT * FROM users");                                     // [ { id: "morgan", name: "Morgan" } ]
db.query("SELECT id, collection, doc.id AS old FROM users");         // [ { id: "morgan", collection: "users", old: "legacy-7" } ]
```

`SELECT *` over a join, or several `alias.*`, names each column after its source:
`{ "u.id": ..., "u.name": ..., "p.id": ... }`. One source's `*` keeps bare names.

## Bun

Bun uses the Node-API addon when it is built; then the async calls run in the background
and `Database.asyncBackend` is `"thread-pool"`.

Without the addon, or with the environment variable `EDBE_BACKEND=ffi`, Bun calls the shared
library through `bun:ffi` (`Database.backend` is `"bun:ffi"`). There, `Database.asyncBackend`
is `"sync"`: every promise method (`queryAsync`, `beginAsync`, `iterate`, `checkAsync`, ...)
does its work before the promise is returned, so a long query blocks the event loop and
cannot be cancelled. Every method resolves to and returns the same values on both backends.

## Threads the async calls use

The async calls run on the runtime's own pool (libuv's: 4 threads unless
`UV_THREADPOOL_SIZE` says otherwise), which file and DNS calls share. A waiting write holds
none of them, so only calls that are running count: four long reports at once fill the
default pool until one ends. Raise `UV_THREADPOOL_SIZE` for more at a time.
