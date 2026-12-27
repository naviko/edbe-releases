# Node and Bun SDK

**edbe 0.1.9 (Alpha)**

The JavaScript package runs on Node and Bun. Both load the Node-API addon.
Bun can also use the shared library through [`bun:ffi`](api.md#bun).

| Page | Contents |
| --- | --- |
| this page | install, open a database, a first program |
| [API reference](api.md) | every method of `Database` and `Transaction`, options, parameters, rows |
| [Transactions](transactions.md) | implicit and explicit transactions, snapshots, the single writer |
| [Errors](errors.md) | the error object, every status, handling patterns |
| [Examples](examples.md) | complete programs: task tracker, relations, search, permissions, bulk loading, references and subqueries |

The query language itself is documented in [query-language.md](../../query-language.md) and
generated ids in [record-ids.md](../../record-ids.md).

Every example in these pages shows the complete value a call returns. `query` always returns
an array of row objects, even for one row; `insert` returns the generated id (a string, or a
number for an `ID INTEGER` collection); `execute`, `put` and `delete` return `undefined`.

Two spellings of a record run through these pages. Its *address* is `collection:id`
(`users:morgan`, `invoices:100`) and is what `get`, `put`, `delete`, `GET`, `PUT`, `DELETE`,
`LINK`, traversal starts and `setPrincipal` take. Its *id* is the part after the colon
(`"morgan"`, `100`) and is what the `id` column carries, what `insert` returns, and what
`WHERE id = ?` compares against.

## Install

Download the Node package for your platform from
[edbe 0.1.9](https://github.com/naviko/edbe-releases/releases/tag/v0.1.9).
Use Node 20+ or Bun 1.1+. For example, on x64 Linux run

```sh
npm install ./edbe-node-0.1.9-linux_amd64.tar.gz
```

With Bun, use `bun add` with the same archive. The package includes the addon and
shared library. Set `EDBE_BACKEND=ffi` to use Bun's FFI backend explicitly.

```js
const { Database } = require("edbe");
```

## Open a database

```js
const db = new Database("app.edbe");                      // file, created if missing
const mem = new Database(":memory:");                      // process-local
const fast = new Database("app.edbe", { mode: "fast" });   // faster commits; see storage and durability
```

A database is one file plus a `.lock` sibling (and `.wal` in `fast` mode). Many processes may
read it at once. One write transaction runs at a time. End transactions and await
pending operations before `db.close()`. Closing finalizes idle prepared statements.

## A first program

```js
const { Database } = require("edbe");
const db = new Database("app.edbe");

// Explicit ids: the address collection:id, created or replaced.
db.put("users:morgan", { name: "Morgan", city: "Miami", age: 31 });    // undefined

// Generated ids: the engine picks a UUIDv7 unless the collection was declared otherwise.
// A reference to a record in a known collection stores the bare id.
const project = db.insert("projects", { name: "Docs", owner: "morgan" });
// project === "018f6e2a-7c3b-7d41-9a2e-4f1c8b7d2a10"

// Queries return arrays of plain objects; ? binds parameters in order.
db.query("SELECT name FROM users WHERE city = ?", ["Miami"]);
// [ { name: "Morgan" } ]

// PUT and INSERT return the record's id as a row.
db.query('PUT users:ana {"name":"Ana","city":"Miami"};');
// [ { id: "ana" } ]

// Edges link addresses; a traversal follows them.
db.execute("LINK users:morgan ->owns-> ?", [`projects:${project}`]);   // undefined
db.query("SELECT name FROM users:morgan->owns");
// [ { name: "Docs" } ]

// Records come back with their id; the address is built from the collection and the id.
db.get(`projects:${project}`);
// { id: "018f6e2a-7c3b-7d41-9a2e-4f1c8b7d2a10", name: "Docs", owner: "morgan" }

// A reference field joins on the id column.
db.query("SELECT p.name, u.name AS owner FROM projects p JOIN users u ON u.id = p.owner");
// [ { "p.name": "Docs", owner: "Morgan" } ]

// Several writes, one commit. WHERE id = ? takes the id, not the address.
db.transaction((tx) => {
  tx.execute("UPDATE users SET age = age + 1 WHERE id = ?", ["morgan"]);
  tx.insert("events", { kind: "birthday", user: "morgan" });
});                                                                       // undefined
db.get("users:morgan");
// { id: "morgan", age: 32, city: "Miami", name: "Morgan" }

db.close();
```

## Batch writes

Prepare a statement and call `executeMany(rows)` for the count of the records
written or `runMany(rows)` for result rows and generated IDs. On a `Database`
the batch is one transaction, committed once: when a run fails, nothing of the
batch is kept. Prepared on a transaction the batch is part of it, and commit
and rollback finalize the transaction's statements.
See [bulk loading](examples.md#5-bulk-loading-and-consistent-reads).

## Choosing ids per collection

```js
db.execute("CREATE COLLECTION invoices ID INTEGER START 100;");   // 100, 101, 102 ...
db.execute("CREATE COLLECTION countries ID STRING;");             // ids you supply, never generated
db.insert("invoices", { total: 10 });                 // 100  (a number)
db.put("countries:fr", { name: "France" });           // undefined
db.query("SELECT id, total FROM invoices");           // [ { id: 100, total: 10 } ]
db.query("SELECT id, collection FROM countries");     // [ { id: "fr", collection: "countries" } ]
```

In an `ID INTEGER` collection the id is a number everywhere: in rows, from `insert`, and in
`WHERE id = ?`, which takes the number `100` (the text `"100"` finds nothing). Integer ids stop
at 2^53 - 1 (9007199254740991), so JavaScript numbers hold them exactly. Collections you never
declare are created by their first write with UUID ids. Details and the rules for explicit
ids are in [record-ids.md](../../record-ids.md).

## Next

- [API reference](api.md) for every method.
- [Transactions](transactions.md) before writing anything concurrent.
- [Examples](examples.md) for whole programs.
