# Getting started

**edbe 0.1.11 (Alpha)**

[Everyday database tasks](query-cookbook.md#everyday-database-tasks) · [Auto-increment and unique constraints](query-cookbook.md#auto-increment-and-unique-constraints) · [Field types and indexes](field-types.md)

## Install

Choose your [SDK](README.md#language-sdks) and download the matching package from
[edbe 0.1.11](https://github.com/naviko/edbe-releases/releases/tag/v0.1.11).
The engine is already compiled. Use `darwin_arm64` for Apple silicon,
`darwin_amd64` for Intel Macs, `linux_arm64` for ARM64 Linux or `linux_amd64` for x64 Linux.

The command-line examples use the `edbe` executable from the native archive on your
`PATH`. The [Node and Bun guide](sdk/node/README.md#install) covers the JavaScript examples.

## One file, many readers, one writer

A database is one file, such as `app.edbe`, opened directly by your application. There is no
server to run. Any number of processes and threads may read at the same time; one write
transaction runs at a time. Readers never wait for writers and see a consistent snapshot for
the life of their transaction. `":memory:"` opens a database that lives only in your process.

Choose what a commit promises when you open the file:

| `mode` | A committed write survives |
| --- | --- |
| `default` | a crash of your process or of the OS; on Linux also a power loss |
| `durable` | a power loss, on macOS too; on Linux it is the same as `default` |
| `fast` | a crash of your process; a crash of the OS or a power loss may drop the most recent commits, never the file. Much faster for many small commits |

```js
const db = new Database("app.edbe", { mode: "fast" });  // "default" when no mode is given
```

[Storage, durability and concurrency](storage.md) explains the modes, files and options.

## The data model

- A **collection** is a named set of records: `users`, `projects`. It is created by the first
  write into it, or explicitly with `CREATE COLLECTION`.
- A **record** is a JSON document stored at the address `collection:id`. The id is one you
  supply (`lhkj324f` in `users:lhkj324f`) or one the engine generates (a UUID such as
  `018f6e2a-...`, or a number in an `ID INTEGER` collection); query rows carry it in their `id`
  column. See [record ids](record-ids.md).
- A **document** is any JSON value, usually an object. Nested fields are addressed with dots
  and brackets: `address.city`, `tags[0]`.
- An **edge** links two records with a type: `LINK users:lhkj324f ->owns-> projects:1`. Traverse forward with `users:lhkj324f->owns` or backward with `projects:1<-owns`.
- An **index** speeds up filters and sorts on a field (`CREATE INDEX`, optionally unique), or
  enables [search](search.md): full text, similarity, or vectors. Joins and subqueries work
  on any field without one.
- A **schema** is optional: declare typed fields, required fields, defaults, checks, unique
  values and references per collection. See [schemas and constraints](schemas.md).

## First records from the CLI

```sh
edbe app.edbe 'PUT users:lhkj324f {"name":"M00001","city":"M-001","age":31};'
# {"id":"lhkj324f"}
edbe app.edbe 'PUT projects {"name":"Docs","owner":"lhkj324f"};'
# {"id":"018f6e2a-7c3b-7d41-9a2e-4f1c8b7d2a10"}
edbe app.edbe "SELECT name FROM users WHERE city = 'M-001';"
# {"name":"M00001"}
edbe app.edbe "SELECT p.name FROM projects p JOIN users u ON u.id = p.owner WHERE u.city = 'M-001';"
# {"p.name":"Docs"}
edbe app.edbe --check          # structural check, JSON report
# {"pages":1,"leaves":1,"entries":4,"depth":1,"overflow_values":0,"index_entries":0,"problems":[]}
```

Each argument is a script; the CLI prints the rows of the script's last statement, one JSON
object per line. The CLI takes no parameters: `?` placeholders are bound from the SDKs.

## First records from Node

```js
const { Database } = require("edbe");
const db = new Database("app.edbe");

db.put("users:lhkj324f", { name: "M00001", city: "M-001", age: 31 });   // returns undefined
const id = db.insert("projects", { name: "Docs", owner: "lhkj324f" });
// id === "018f6e2a-7c3b-7d41-9a2e-4f1c8b7d2a10"

const rows = db.query("SELECT name FROM users WHERE city = ?", ["M-001"]);
// rows === [ { name: "M00001" } ]

const project = db.get(`projects:${id}`);
// project === { id: "018f6e2a-7c3b-7d41-9a2e-4f1c8b7d2a10", name: "Docs", owner: "lhkj324f" }

db.execute(`LINK users:lhkj324f ->owns-> projects:${id};`);         // returns undefined
const owned = db.query("SELECT name FROM users:lhkj324f->owns");
// owned === [ { name: "Docs" } ]

db.close();
```

Every method and its exact return value is listed in the [Node and Bun SDK](sdk/node/api.md)
reference; the [Python](sdk/python/README.md) and [.NET](sdk/dotnet/README.md) SDKs have the
same shape.

## Transactions

Without `BEGIN`, each statement is its own transaction. Group statements with `BEGIN` ...
`COMMIT` / `ROLLBACK` in SQL, or with `db.transaction(fn)` / `db.begin()` in Node. A write
transaction holds the single writer slot until it ends, so keep them short. Reads inside a
transaction see one snapshot; reads outside see each commit as it lands.

```js
db.execute("CREATE COLLECTION invoices ID INTEGER START 100;");
const pair = db.transaction((tx) => {
  const a = tx.insert("invoices", { total: 10 });
  const b = tx.insert("invoices", { total: 20 });
  tx.execute("LINK ? ->pairs_with-> ?", [`invoices:${a}`, `invoices:${b}`]);
  return [a, b];
});
// pair === [ 100, 101 ]
```

If `fn` throws, the transaction rolls back and the error propagates; nothing it wrote is
visible, and any ids it generated from an INTEGER counter are handed out again.

## Where to go next

- [Schemas and constraints](schemas.md) to enforce the shape of your data, and for
  references between records with `ON DELETE` rules.
- [Relationships](relationships.md) for joins, references and graph edges.
- [Subqueries](query-language.md#subqueries) and
  [queries as sources](query-language.md#queries-as-sources) for `IN (SELECT ...)`, `EXISTS`,
  `FROM (SELECT ...)` and `WITH`.
- [Search](search.md) for full-text, similarity and vector search.
- [Permissions](permissions.md) to restrict what a connection may read and write.
- [Query language](query-language.md) for every statement and expression.
- [Record ids](record-ids.md) to choose UUID, INTEGER or STRING ids per collection.
- [Examples](sdk/node/examples.md) for complete programs.
