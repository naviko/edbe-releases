# .NET SDK

**edbe 0.1.10 (Alpha)**

[Best practices · Save and load a game region](best-practices.md)

The .NET 8+ package includes the native engine for your platform and uses
`System.Text.Json` for documents and nested values.

| Page | Contents |
| --- | --- |
| this page | install, open a database, a first program |
| [API reference](api.md) | every member of `Database`, `Transaction`, `AsyncTransaction`, `Statement`, `Row`, `Reader` and `Values`, options, parameters, rows |
| [Transactions](transactions.md) | implicit and explicit transactions, snapshots, the single writer |
| [Errors](errors.md) | `EdbeException`, every status, handling patterns |
| [Examples](examples.md) | complete programs: task tracker, relations, search, permissions, bulk loading, async, references and subqueries |

The query language itself is documented in [query-language.md](../../query-language.md) and
generated ids in [record-ids.md](../../record-ids.md).

Every example in these pages shows the complete value a call returns. `Query` returns a
`List<Row>`, shown as JSON (what each row's `ToJson()` gives); `Query<T>` returns a `List<T>`
of a type of yours; `Insert` returns the new record's id
as a `RecordId` (it converts to `string`, and is a number in an `ID INTEGER` collection);
`Execute`, `Put` and `Delete` return nothing. Generated UUIDs differ on every run.

Two spellings of a record matter throughout: its **address** `collection:id` (`users:p82x5z`),
which is what `Get`, `Put`, `Delete`, `LINK`, traversals and `SetPrincipal` take, and its
**id** (`p82x5z`), which is what the `id` column of every row holds, what `Insert` returns and
what `WHERE id = ?` compares against.

## Install

Download the .NET package for your platform from
[edbe 0.1.10](https://github.com/naviko/edbe-releases/releases/tag/v0.1.10).
For example, on x64 Linux run these commands in the project directory.

```sh
tar xzf edbe-dotnet-0.1.10-linux_amd64.tar.gz
dotnet add package Edbe --source ./edbe-dotnet-0.1.10-linux_amd64
```

```csharp
using Edbe;
```

## Open a database

```csharp
using var db = new Database("app.edbe");                                     // file, created if missing
using var mem = new Database(":memory:");                                    // process-local
using var fast = new Database("app.edbe", new Options { Mode = Mode.Fast }); // cheaper commits; see storage.md
```

A database is one file plus a `.lock` sibling (and `.wal` in `Mode.Fast`). Many processes
may read it at once. One process at a time writes. `Dispose` (or `using`) finalizes
idle prepared statements and closes the handle. Dispose active readers and end
transactions first to avoid `DB_ERR_BUSY`.
Durability modes are described in [storage](../../storage.md#durability-modes).

## A first program

```csharp
using Edbe;

using var db = new Database("app.edbe");

// Explicit ids: the address collection:id, created or replaced.
db.Put("users:p82x5z", new { name = "M00001", city = "M-001", age = 31 });

// Generated ids: the engine picks a UUIDv7 unless the collection was declared otherwise.
// A reference to a record in a fixed collection stores the bare id.
string project = db.Insert("projects", new { name = "Docs", owner = "p82x5z" });
// project == "018f6e2a-7c3b-7d41-9a2e-4f1c8b7d2a10"

// Query returns rows: values by column name, as the types they are. Each ? binds one argument in order.
var rows = db.Query("SELECT name FROM users WHERE city = ?", "M-001");
// [ { "name": "M00001" } ]
string name = rows[0].Get<string>("name");    // "M00001"

// Query<T> fills a type of yours by column name: record User(string Id, string Name, string City, int Age);
List<User> users = db.Query<User>("SELECT * FROM users WHERE city = ?", "M-001");
// [ User { Id = p82x5z, Name = M00001, City = M-001, Age = 31 } ]

// PUT and INSERT return the record's id as a row.
db.Query("PUT users:a02 {\"name\":\"A02\",\"city\":\"M-001\"};");
// [ { "id": "a02" } ]

// Relations are edges; a traversal follows them. LINK takes addresses.
db.Execute("LINK users:p82x5z ->owns-> ?", $"projects:{project}");
db.Query("SELECT name FROM users:p82x5z->owns");
// [ { "name": "Docs" } ]

// Records come back with their id; null when absent. Get takes the address.
db.Get($"projects:{project}");
// { "id": "018f6e2a-7c3b-7d41-9a2e-4f1c8b7d2a10", "name": "Docs", "owner": "p82x5z" }

// Several writes, one commit. WHERE id = ? compares the bare id.
using (var tx = db.Begin())
{
    tx.Execute("UPDATE users SET age = age + 1 WHERE id = ?", "p82x5z");
    tx.Insert("events", new { kind = "birthday", user = "p82x5z" });   // "018f6e2a-7c3b-7d41-9a2e-4f1c8b7d2a11"
    tx.Commit();                       // without it, Dispose rolls back
}
db.Get("users:p82x5z");
// { "id": "p82x5z", "age": 32, "city": "M-001", "name": "M00001" }
```

`Get` and `SELECT *` list a record's fields in name order, after `id`.

## Typed reads and batch writes

[`Query<T>`](api.md#querytstring-sql-params-object-args) reads rows into a class, record,
struct or tuple of yours, and [`Query`](api.md#row) into rows read by column name; neither
writes or parses JSON for a number, a bool, text or bytes. Use
[`ExecuteReader`](api.md#reader) to read typed columns one row at a time without keeping
the rows, or `ExecuteScalar<T>` for a single value. Prepare a statement on a transaction
and use `ExecuteMany` for the affected count or `RunMany` for result rows
and generated IDs. See [bulk loading](examples.md#5-bulk-loading-and-consistent-reads).

## Choosing ids per collection

```csharp
db.Execute("CREATE COLLECTION invoices ID INTEGER START 100;");   // 100, 101, 102 ...
db.Execute("CREATE COLLECTION zones ID STRING;");             // ids you supply, never generated
db.Insert("invoices", new { total = 10 });      // 100  (a RecordId; the address is invoices:100)
db.Put("zones:z1", new { name = "Zone-F" });
db.Query("SELECT id, total FROM invoices");     // [ { "id": 100, "total": 10 } ]
```

An INTEGER id is a number everywhere: in rows, in the `RecordId` `Insert` returns, and in
`WHERE id = ?`, where the text `"100"` matches nothing.

Collections you never declare are created by their first write with UUID ids. INTEGER ids
count up to 2^53-1 (9007199254740991); generating one past that throws `DB_ERR_LIMIT`.
Details and the rules for explicit ids are in [record-ids.md](../../record-ids.md).

## Next

- [API reference](api.md) for every member.
- [Transactions](transactions.md) before writing anything concurrent.
- [Examples](examples.md) for whole programs.
