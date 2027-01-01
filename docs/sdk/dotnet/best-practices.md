# C# and .NET best practices

**edbe 0.1.11 (Alpha)**

## Save and load a game region

Use a typed batch for independent entity inserts. Read only the columns needed to
populate the active region. Column ordinals follow the explicit projection.

```csharp
using System;
using Edbe;

using var db = new Database(":memory:");
db.Execute("CREATE COLLECTION entities ID INTEGER");
using (var save = db.Prepare("INSERT INTO entities (id, region, kind) VALUES (?, ?, ?)"))
{
    long count = save.ExecuteMany(new[] {
        new object?[] { 1L, "quay", "boat" },
        new object?[] { 2L, "hill", "oak" },
        new object?[] { 3L, "quay", "lamp" }
    });
    Console.WriteLine(count); // 3
}

using var reader = db.ExecuteReader(
    "SELECT id, kind FROM entities WHERE region = ? ORDER BY id", "quay");
while (reader.Read())
    Console.WriteLine($"{reader.GetInt64(0)} {reader.GetString(1)}");
// 1 boat
// 3 lamp
```

## Frame and request budgets

- Use `ExecuteScalar` for one aggregate, `ExecuteReader` for a hot loop, and `Query<T>`
  for a list of application objects. Check nullable columns before reading a concrete type.
  Copy borrowed UTF-8 bytes before advancing the reader if you need to keep them.
- Use `RunMany` when the caller needs returned ids. For an atomic save spanning several
  collections prepare statements on the transaction, dispose them and then commit.
  An `INSERT` rejects duplicate ids. Use `Put` for intentional full replacements.
- Dispose readers at the end of the load, before doing rendering or awaiting I/O.
  Dispose transactions and statements before the database.
- For a single independent write, use `await db.ExecuteAsync(sql, ct, ...)`.
  Use an [async transaction](transactions.md#async) when several steps must commit
  together and you need to await each step. Pass the request's `CancellationToken`.
  Keep the authenticated label and principal on the request's transaction and keep
  network calls outside the write transaction.

[Installation](README.md) · [API reference](api.md) · [All guides](../../README.md)
