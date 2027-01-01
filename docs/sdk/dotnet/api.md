# API reference

**edbe 0.1.11 (Alpha)**

```csharp
using Edbe;   // Database, Transaction, AsyncTransaction, Statement, Row, Reader, Values, ColumnType, RecordId, Options, Mode, Durability, EdbeException
```

Rows come three ways: as a class, record, struct or tuple of yours (`Query<T>`, `All<T>`,
`Get<T>`), as a [Row](#row) read by column name (`Query`, `All`, `Get`), or column by column
from a [Reader](#reader). In all three a number, a bool, text and bytes arrive as what they
are, with no JSON written or parsed. Documents go in as JSON text or as any object
`System.Text.Json` can serialise. A record's address is the string `collection:id`
(`"users:m00001"`): `Get`, `Put`, `Delete`, `SetPrincipal`, `LINK` and traversal starts take
it. The `id` column of a row is the record's own id (`"m00001"`; a number for an `ID INTEGER`
collection), which is also what `Insert` returns and what `WHERE id = ?` compares.

The examples on this page run in order on one database that starts with:

```csharp
using var db = new Database(":memory:");
db.Put("users:m00001", new { name = "M00001", city = "M-001", age = 31 });
db.Put("users:a02", new { name = "A02", city = "M-001", age = 27 });
```

## Database

### new Database(string path = ":memory:", Options? options = null)

Opens or creates the database file. `":memory:"` is process-local and discarded on dispose.

| `Options` field | Default | Meaning |
| --- | --- | --- |
| `PageSize` | 4096 | page size for a new file: a power of two from 512 to 32768 (anything else throws `DB_ERR_INVALID_ARG`); an existing file keeps its own |
| `Mode` | `Mode.Default` | what a commit promises. `Default`: survives a crash of your process or of the OS, on Linux also a power loss. `Durable`: also survives a power loss on macOS; on Linux the same as `Default`. `Fast`: survives a crash of your process and makes many small commits much cheaper; a crash of the OS or a power loss may drop the most recent commits, never the file. A file opened in `Fast` stays in it for later opens. See [storage and durability](../../storage.md#durability-modes) |
| `Durability`, `Wal` | `null` | low-level settings for testing; setting either one selects `Mode.Custom`. Use `Mode` instead |
| `WalCheckpointBytes` | `0` (16 MB) | `Mode.Fast`: how much recent work `app.edbe.wal` holds before it is moved into the main file |
| `EncryptionKey` | `null` (none) | `byte[]`: the key `encrypt()`, `decrypt()` and `ENCRYPTED` fields use ([encryption](../../encryption.md)) |
| `ReadOnly` | `false` | refuse writes with `DB_ERR_READONLY` |
| `CreateIfMissing` | `true` | create the file when it does not exist; otherwise a missing file throws `DB_ERR_IO` |
| `Exclusive` | `false` | refuse other processes |
| `Journal` / `Replica` | `false` | enable the commit journal with `Exclusive = true` or open a replica for journal replay |
| `MaxDocumentBytes`, `MaxQueryMemory`, `MaxTxMemory` | 1,000,000,000 bytes, 0, 0 | document size and optional [query and transaction memory limits](../../storage.md#limits) |
| `MaxTraversalDepth`, `MaxSnapshots` | engine defaults | traversal depth and simultaneous snapshots |
| `BusyTimeoutMs` | 5000 | how long a write waits for another writer before `DB_ERR_BUSY` |

```csharp
using var fast = new Database("app.edbe", new Options { Mode = Mode.Fast, BusyTimeoutMs = 10000 });
```

An open that fails throws `EdbeException` with the reason:

```csharp
new Database("/data/none/app.edbe");
// throws EdbeException: DB_ERR_IO: cannot create /data/none/app.edbe: No such file or directory
new Database(":memory:", new Options { PageSize = 1000 });
// throws EdbeException: DB_ERR_INVALID_ARG: page_size must be a power of two from 512 to 32768
```

### Execute(string sql, params object[] args)

Runs one or more statements and discards any rows. `args` bind to the `?` placeholders in
order.

```csharp
db.Execute("CREATE COLLECTION invoices ID INTEGER START 100;");
db.Execute("PUT users:old {\"name\":\"Old\"};");                 // the {"id"} row is discarded
db.Execute("UPDATE users SET age = ? WHERE id = ?", 32, "m00001");    // the bare id, not "users:m00001"
db.Execute("BEGIN; DELETE users:old; COMMIT;");                    // a script
```

### Query(string sql, params object[] args)

Runs the statements and returns the rows of the last row-producing one as a
`List<Row>` ([Row](#row)), empty when there are none. An `UPDATE` or a
`DELETE FROM` returns one row, `{ "affected": n }`: the number of records it changed.

```csharp
db.Query("SELECT name, age FROM users WHERE city = ? ORDER BY age DESC", "M-001");
// [ { "name": "M00001", "age": 32 }, { "name": "A02", "age": 27 } ]

db.Query("PUT projects {\"name\":\"Docs\"};");
// [ { "id": "018f6e2a-7c3b-7d41-9a2e-4f1c8b7d2a10" } ]

db.Query("UPDATE users SET age = 32 WHERE id = 'm00001';");
// [ { "affected": 1 } ]

db.Query("UPDATE users SET age = 32 WHERE id = 'nobody';");
// [ { "affected": 0 } ]

db.Query("GET users:m00001;");
// [ { "id": "m00001", "age": 32, "city": "M-001", "name": "M00001" } ]

db.Query("GET users:nobody;");
// []

db.Query("SELECT id, collection FROM users WHERE id = ?", "m00001");    // collection is a pseudo-column, not part of *
// [ { "id": "m00001", "collection": "users" } ]

db.Query("SELECT COUNT(*) AS n FROM users")[0].Get<long>("n");
// 2

db.Query("SELECT COUNT(*) FROM users");
// [ { "COUNT(*)": 2 } ]
```

Any statement of the [query language](../../query-language.md) goes through `Query`: joins,
subqueries, queries in `FROM` and `WITH`;
[example 6](examples.md#6-references-subqueries-and-queries-as-sources) runs them. A column is
named by its expression text unless aliased: `SELECT p.name FROM projects p ...` yields the
key `"p.name"`. `SELECT *` over a join names each column `alias.field` (`"t.title"`,
`"u.id"`); over one source the names are bare.

### Query&lt;T&gt;(string sql, params object[] args)

The same rows, each as a `T`.

```csharp
record User(string Id, string Name, string City, int Age);

db.Query<User>("SELECT * FROM users WHERE city = ? ORDER BY age DESC", "M-001");
// [ User { Id = m00001, Name = M00001, City = M-001, Age = 32 }, User { Id = a02, Name = A02, City = M-001, Age = 27 } ]

db.Query<string>("SELECT name FROM users ORDER BY name");                        // one value a row: the first column
// [ "A02", "M00001" ]

db.Query<(string Name, int Age)>("SELECT name, age FROM users ORDER BY name");   // a tuple: the columns in order
// [ ("A02", 27), ("M00001", 32) ]

db.Query<User>("SELECT id, name FROM users WHERE id = ?", "a02");                // no city or age column
// [ User { Id = a02, Name = A02, City = , Age = 0 } ]

db.Query<User>("SELECT id, name AS age FROM users");
// throws InvalidCastException: column 1 (age) holds a String, not a whole number that fits Int64
```

| `T` | How a row becomes one |
| --- | --- |
| a class, record or struct | filled by column name, as `System.Text.Json` fills one: the public constructor's parameters (the one marked `[JsonConstructor]`, else the one without parameters, else the one with the most), then the public properties that can be set. `[JsonPropertyName]` and `[JsonIgnore]` count; fields are not set |
| a tuple, `(string, int)` | the columns in order |
| one value: a number, `string`, `bool`, `RecordId`, `DateTime`, `Guid`, an enum, a `List<T>`, a `JsonElement` ... | the first column |
| `Row` | what `Query` returns |

The rules for a class, record or struct:

- A column goes to the member of its name; when there is none, to the member of its name
  whatever the case of the letters (`name` fills `Name`). A column with no member is skipped.
- A column that is `NULL`, or that the row does not have (a field the record lacks, a column
  the statement does not list), leaves the member as the class made it: `0`, `null`, or what
  its initializer set; a constructor parameter gets its default value. Declare the member
  `int?` to tell "no age" from `0`.
- A value that does not fit the member's type throws `InvalidCastException` naming the
  column: text for a number, `1.5` for an `int`, a number past the type's range. Whole
  numbers go into `long`, `int`, `ulong`, `double` and `float`; a number with a fraction
  goes into `double` and `float` only.
- A nested object or array is read into the member's own type (a class, a `List<string>`,
  a `Dictionary<string, T>`), with the same matching of names; a `JsonElement` member keeps
  it as it is. Text goes into a `DateTime`, `DateTimeOffset` or `Guid` member when it reads
  as one.
- The `id` column is a number in an `ID INTEGER` collection (`long`, `int`) and text
  otherwise (`string`); a `RecordId` member takes either.

For one value and for a tuple, a `NULL` is `null` for a type that can hold it (`string`,
`int?`) and an `InvalidCastException` for one that cannot.

### ExecuteReader(string sql, params object[] args)

Runs one statement and returns a [Reader](#reader) over its rows: each column is read by
its position as the type it is, with no JSON and nothing allocated for a row. Dispose the
reader when done. An implicit read snapshot ends when `Read()` returns false or
the reader is disposed, whichever comes first.

```csharp
using (var r = db.ExecuteReader("SELECT name, age FROM users WHERE city = ? ORDER BY age", "M-001"))
{
    while (r.Read())
    {
        string name = r.GetString(0);    // "A02", then "M00001"
        long age = r.GetInt64(1);        // 27, then 32
    }
}
```

### ExecuteScalar&lt;T&gt;(string sql, params object[] args)

The first column of the first row as `T`, or `default(T)` when there is no row.

```csharp
db.ExecuteScalar<long>("SELECT COUNT(*) FROM users");                    // 2
db.ExecuteScalar<string>("SELECT name FROM users WHERE id = ?", "a02");  // "A02"
db.ExecuteScalar<string>("SELECT name FROM users WHERE id = ?", "b2");   // null
db.ExecuteScalar<long?>("SELECT age FROM users WHERE id = ?", "b2");     // null
```

### Get(string address), Get&lt;T&gt;(string address)

The record as a [Row](#row) with its `id` and its top-level fields in name order, or `null`
when the address does not exist or a policy hides it. `Get<T>` returns it as a `T`, filled
as [`Query<T>`](#querytstring-sql-params-object-args) fills one, or `default(T)`.

```csharp
db.Get("users:m00001");          // { "id": "m00001", "age": 32, "city": "M-001", "name": "M00001" }
db.Get("users:nobody");          // null
db.Get<User>("users:m00001");    // User { Id = m00001, Name = M00001, City = M-001, Age = 32 }
db.Get<User>("users:nobody");    // null
```

### Put(string address, string json) / Put<T>(string address, T doc)

Stores the document at the address `collection:id`, creating or replacing the record.
`Query($"PUT {address} {json};")` does the same write and returns `[ { "id": "l01" } ]` for
`users:l01`.

```csharp
db.Put("users:l01", new { name = "L01", age = 40 });
db.Put("users:l01", "{\"name\":\"L01\",\"age\":41}");      // replaced
db.Get("users:l01");                                        // { "id": "l01", "age": 41, "name": "L01" }
```

JSON has no NaN and no infinity: such a number in a document is stored as `null`, and a
parameter bound to one is `NULL`.

```csharp
db.Put("readings:1", new { values = new[] { 1.0, double.NaN }, peak = double.PositiveInfinity });
db.Get("readings:1");                                          // { "id": "1", "peak": null, "values": [ 1, null ] }
db.Query("SELECT ? AS a, ? AS b FROM readings", double.NaN, 1.5);   // [ { "a": null, "b": 1.5 } ]
```

`Get`, `Put` and `Delete` pass the address, and `Put` the document, as values: the address is
taken literally, whatever it holds, and a document may be as large as the document limit.
JSON text that does not parse throws `DB_ERR_INVALID_ARG` (`a bound value is malformed: ...`),
and so does an address without a `:` (`malformed record key (expected collection:id)`). The
same calls as statements:

```csharp
db.Execute("PUT ? ?", "users:z02", new { name = "Z02" });     // any size up to the document limit
db.Query("GET ?", "users:z02");                              // [ { "id": "z02", "name": "Z02" } ]
db.Execute("DELETE ?", "users:z02");
```

### Insert(string collection, string json) / Insert<T>(string collection, T doc)

Inserts with a generated id in the collection's declared kind: a UUIDv7 unless the
collection was created `ID INTEGER`; `ID STRING` throws `DB_ERR_INVALID_ARG`. Returns the
record's id as a `RecordId`: text for a UUID collection, a number for an `ID INTEGER` one.
The address to read the record back is `$"{collection}:{id}"`. Text passed as `json` that is
not JSON is not refused: it is stored as a raw value (a row shows it as a hex string in the
column `value`).

`RecordId.Equals` and `GetHashCode()` use the id text. Compare the collection too when
storing ids from several collections in a dictionary.

A `RecordId` converts to `string` on its own and to `long` with a cast. Bound as a query
parameter or stored as a field of a document, it is what the collection's id is (a number or
text), so it compares with `id` and works as a reference without parsing.

| Member | Value |
| --- | --- |
| `Text` | the id as text: `"018f6e2a-..."`, `"100"` |
| `IsNumber` | `true` for an id of an `ID INTEGER` collection |
| `Number` | the id as a `long`; throws `InvalidOperationException` for a text id |
| `(string)id`, `$"{id}"`, `(long)id` | conversions; `==` compares the text |

```csharp
string id = db.Insert("projects", new { name = "Docs" });    // "018f6e2a-7c3b-7d41-9a2e-4f1c8b7d2a11"
db.Get($"projects:{id}");                                    // { "id": "018f6e2a-7c3b-7d41-9a2e-4f1c8b7d2a11", "name": "Docs" }

RecordId inv = db.Insert("invoices", new { total = 10 });    // 100   (invoices is ID INTEGER START 100)
inv.IsNumber;                                                // true
(long)inv;                                                   // 100
db.Get($"invoices:{inv}");                                   // { "id": 100, "total": 10 }
db.Query("SELECT total FROM invoices WHERE id = ?", inv);    // [ { "total": 10 } ]
db.Query("SELECT total FROM invoices WHERE id = ?", "100");  // []   (the id is a number, not text)
```

### Delete(string address)

Removes the record and its edges in both directions, and applies the `ON DELETE` rule of
every reference that names it. Throws `DB_ERR_NOT_FOUND` when the address does not exist and
`DB_ERR_CONSTRAINT` when a reference holds the record back
([references](../../schemas.md#on-delete)).

```csharp
db.Delete("users:l01");
db.Delete("users:l01");     // throws EdbeException: DB_ERR_NOT_FOUND: no record users:l01
```

### Prepare(string sql)

Returns a [Statement](#statement): the text is parsed once and run with new parameter values
each time. Dispose it when finished.

```csharp
using var byCity = db.Prepare("SELECT name FROM users WHERE city = ? ORDER BY name");
byCity.All("M-001");      // [ { "name": "A02" }, { "name": "M00001" } ]
byCity.Get("Nowhere");    // null
```

`Execute`, `Query`, `ExecuteReader` and `ExecuteScalar` with arguments also keep the
statements they parse (the 64 most recently used texts of a handle), so a loop that runs the
same text with new arguments pays the parse once. A `Database` may be used by several threads
at once; a `Statement` you prepared yourself is used by one thread at a time.

### Begin(bool write = true)

Starts a transaction and returns a [Transaction](#transaction); `Begin(false)` pins a
read snapshot and refuses writes. `Dispose` rolls back unless `Commit` was called.

### Labels and principals

| Member | Meaning |
| --- | --- |
| `SetLabel(string? label)` | restrict this handle to what `GRANT` gave the label; `null` restores the system principal |
| `GetLabel()` | the label, or `null` |
| `SetPrincipal(string? address)` | address (`"users:42"`) of the acting end user, visible to row-level policies as `@principal`; `@principal.id` is its id (`42`, typed like the collection's ids) and `@principal.collection` its collection (`"users"`), so a field storing a bare id compares as `owner = @principal.id` |
| `GetPrincipal()` | the principal's address, or `null` |

See [permissions](../../permissions.md) for `GRANT` and policies.

### Interrupt()

Cancels the statements running on this handle, from another thread: each throws
`DB_ERR_INTERRUPTED`, and an interrupted write rolls back. `Transaction.Interrupt()` cancels
one transaction's statement only.

### Async

| Member | Runs on | Meaning |
| --- | --- | --- |
| `QueryAsync(string sql, CancellationToken ct = default, params object[] args)` | the thread pool | the rows. Cancelling the token, before or while the statement runs, ends the task cancelled (`OperationCanceledException`); a running statement is interrupted, and an interrupted write rolls back |
| `QueryAsync<T>(string sql, CancellationToken ct = default, params object[] args)` | the thread pool | the rows as a type of yours, as `Query<T>` |
| `ExecuteAsync(string sql, CancellationToken ct = default, params object[] args)` | the thread pool | as `QueryAsync`, without rows |
| `BeginAsync(bool write = true, CancellationToken ct = default)` | the thread pool | an [AsyncTransaction](#asynctransaction): a transaction whose every step is a task. A write transaction begins once the handle's other async write transactions have ended, in the order they were begun, and one that waits holds no thread; after `BusyTimeoutMs` it fails with `DB_ERR_BUSY`. `BeginAsync(false)` begins at once, on a read snapshot. Cancelling the token ends the wait (`OperationCanceledException`) |
| `SubmitAsync(string sql, CancellationToken ct = default, params object[] args)` | the engine's own worker pool | the rows; cancelling the token cancels the job, which fails with `DB_ERR_INTERRUPTED`. A failed job's exception carries the engine's message and position |
| `PoolStart(uint threads = 0)` | | start the worker pool; `0` starts one worker per CPU core (at least 2). The first `SubmitAsync` starts it when you have not |
| `PoolStop()` | | stop the workers |
| `PoolStats()` | `Native.DbPoolStats` | `Workers`, `Queued`, `Running`, `Submitted`, `Completed`, `Cancelled` |

Pass arguments after the token: `db.QueryAsync("SELECT v FROM n WHERE id = ?", default, 5)`.

`QueryAsync` and `ExecuteAsync` are each one transaction of their own. For several statements
that stand or fall together, with other work of the program between them, begin an
[AsyncTransaction](#asynctransaction).

### Maintenance

| Member | Returns | Meaning |
| --- | --- | --- |
| `CheckIntegrity()` | `JsonDocument` | the structural report; it lists found problems in `problems` instead of throwing |
| `Compact(string destPath)` | | write a compacted copy |
| `Checkpoint()` | | `Mode.Fast`: move recent commits into the main file, so it can be copied on its own; does nothing in the other modes |
| `Database.AbiVersion()` | `(int Major, int Minor)` | static; `(1, 13)` |
| `Database.Version()` | `string` | static; the engine's version, `"0.1.11"` |
| `Dispose()` | | finalizes idle statements and closes the handle. An active call, live reader, running statement or open transaction can raise `DB_ERR_BUSY`. Release it and retry. The database stays usable, but statements already finalized stay closed |

```csharp
db.CheckIntegrity().RootElement;
// { "pages": 1, "leaves": 1, "entries": 11, "depth": 1, "overflow_values": 0, "index_entries": 0, "problems": [] }
```

### Change sets

`SetCommitHook(Action<ulong, List<Change>>? fn, bool deletedDocs = false)` calls
`fn(txid, changes)` once each commit is durable, on the committing thread; `null` removes it.
A `Change` is `Kind` (`"insert"`, `"update"`, `"delete"`, `"collection"` past 10,000 records in
one transaction, `"schema"`, `"grants"`, `"edges"`), `Collection`, `Id` (a `RecordId`) and `Doc`
(a delete's document, with `deletedDocs`); each record appears once, as the net difference.
`Database.JournalEntryChanges(byte[] entry, uint pageSize)` reads the same list from a journal
entry (`null` when it carries none). `fn` must not start a transaction on the handle.

```csharp
db.SetCommitHook((txid, changes) => Console.WriteLine($"{txid} {string.Join(", ", changes)}"));
db.Execute("PUT notes:a {\"t\":1};");
// 1 Change { Kind = insert, Collection = notes, Id = a, Doc =  }, Change { Kind = schema, Collection = , Id = , Doc =  }
```

### Statistics and replication

`db.Stats()` returns counters including `Queries` and `PageReads`.
`db.IndexSeeks(name)` counts seeks on one index. `db.StatsReset()` resets counters.

Open the primary with `Journal = true, Exclusive = true`. Keep the transaction ID
from `primary.SnapshotCopy(path)` and open that copy with `Replica = true`.

```csharp
foreach (var entry in Database.SplitJournal(primary.JournalRead(after)))
    after = replica.JournalApply(entry);
```

Repeat until the read is empty. Use `primary.JournalInfo().PageSize` as the second
argument to `Database.JournalEntryPayload(entry, pageSize)` and
`Database.JournalEntryChanges(entry, pageSize)`. Use `tx.SetPayload(bytes)` before
commit to attach binary data. `JournalSetTerm(term)` sets the term and
`JournalTruncate(after)` removes entries through the given transaction ID.

## Transaction

Returned by `Begin()`. See [transactions](transactions.md) for the model.

| Member | Returns | Notes |
| --- | --- | --- |
| `Execute(sql, args)` | | statements inside the transaction; rows discarded |
| `Query(sql, args)` | `List<Row>` | same shapes as `Database.Query`; a `PUT` or `INSERT` yields `[ { "id": ... } ]`, an `UPDATE` or `DELETE FROM` `[ { "affected": n } ]` |
| `Query<T>(sql, args)` | `List<T>` | the rows as a type of yours, as `Database.Query<T>` |
| `ExecuteReader(sql, args)` | [Reader](#reader) | the rows read column by column; sees the transaction's writes. Dispose it before the transaction's next statement of the same text and before `Commit` / `Rollback` |
| `ExecuteScalar<T>(sql, args)` | `T?` | the first column of the first row, or `default(T)` |
| `Prepare(sql)` | [Statement](#statement) | sees this transaction’s writes. Commit and rollback finalize idle statements |
| `Insert(collection, json)` / `Insert<T>(collection, doc)` | `RecordId` | generated id, same rules as `Database.Insert` |
| `SetLabel(label)` / `SetPrincipal(address)` | | override the handle's label or principal for this transaction |
| `Commit()` | | makes the writes visible, and durable per `Mode` |
| `Rollback()` | | discards every write and any INTEGER ids generated inside |
| `Dispose()` | | rolls back if not committed |
| `Interrupt()` | | cancels the statement running in this transaction (from another thread); the handle's other transactions go on. The statement throws `DB_ERR_INTERRUPTED` |

After `Commit` or `Rollback`, `Execute`, `Query`, `Insert`, `Prepare`, `SetLabel` and
`SetPrincipal` throw `DB_ERR_TX_STATE` (`the transaction has ended`), and so does a run of a
statement prepared on the transaction.

An `EdbeException` thrown by one of a transaction's statements carries that transaction's
own message: transactions running at the same time on one `Database` never read each
other's.

```csharp
using (var tx = db.Begin())
{
    tx.Execute("PUT users:k01 {\"name\":\"K01\"};");
    tx.Query("SELECT COUNT(*) AS n FROM users");      // [ { "n": 3 } ]  sees its own write
    tx.Commit();
}
```

## AsyncTransaction

Returned by `await db.BeginAsync()`. Every call returns a task and runs on the thread pool,
so the calling thread (a UI thread, a request's thread) is never blocked: not by the wait
for the writer, by a statement, or by the commit's sync. Each step may run on another pool
thread; the steps run one at a time, in the order they were called, awaited or not.

| Member | Returns | Notes |
| --- | --- | --- |
| `QueryAsync(string sql, CancellationToken ct = default, params object[] args)` | `Task<List<Row>>` | the rows, as `Transaction.Query`; sees the transaction's writes |
| `QueryAsync<T>(string sql, CancellationToken ct = default, params object[] args)` | `Task<List<T>>` | the rows as a type of yours, as `Database.Query<T>` |
| `ExecuteAsync(string sql, CancellationToken ct = default, params object[] args)` | `Task` | statements inside the transaction; rows discarded |
| `RunAsync<T>(Func<Transaction, T> work, CancellationToken ct = default)` | `Task<T>` | a step of your own: `work` gets the [Transaction](#transaction) on a pool thread, and the task gives what it returns. For what has no call here: `Prepare` and a statement run many times, `ExecuteMany`, `Insert`, `ExecuteReader`, `SetLabel`. Use the `Transaction` only inside `work` |
| `CommitAsync()` | `Task` | commit, after the steps called before it |
| `RollbackAsync()` | `Task` | roll back, after the steps called before it |
| `DisposeAsync()` | `ValueTask` | what `await using` calls: rolls back a transaction that was not committed |

A step that fails throws from its own task, with the transaction's own message, and leaves
the transaction open: go on, or roll back. Cancelling a step's token interrupts the statement
that step is running and no other: its task ends cancelled (`OperationCanceledException`),
what the statement wrote is undone, and the transaction stays open. After `CommitAsync` or
`RollbackAsync` a second one of either does nothing, and the other calls throw
`DB_ERR_TX_STATE` (`the transaction has ended`).

A write transaction holds the handle's writer from `BeginAsync` until it ends, whatever the
program awaits in between, so keep it short and always end it: `await using` does. Closing
the `Database` while one is open throws `DB_ERR_BUSY`. The async write transactions of one
handle wait for each other in `BeginAsync`, without a thread; a blocking `Begin()` or
`Execute` beside them waits in the engine as it always does.

```csharp
db.Execute("CREATE COLLECTION accounts ID INTEGER; INSERT INTO accounts (id, balance) VALUES (1, 100); INSERT INTO accounts (id, balance) VALUES (2, 0);");

await using (var tx = await db.BeginAsync())
{
    await tx.ExecuteAsync("UPDATE accounts SET balance = balance - ? WHERE id = ?", default, 30, 1);
    await tx.ExecuteAsync("UPDATE accounts SET balance = balance + ? WHERE id = ?", default, 30, 2);
    await tx.QueryAsync("SELECT id, balance FROM accounts ORDER BY id");
    // [ { "id": 1, "balance": 70 }, { "id": 2, "balance": 30 } ]   sees its own writes
    await tx.QueryAsync<long>("SELECT balance FROM accounts WHERE id = ?", default, 2);   // [ 30 ]
    await tx.CommitAsync();
}

await using (var tx = await db.BeginAsync())
{
    await tx.ExecuteAsync("UPDATE accounts SET balance = 0");
}                                                         // no CommitAsync: rolled back
db.Query("SELECT id, balance FROM accounts ORDER BY id");
// [ { "id": 1, "balance": 70 }, { "id": 2, "balance": 30 } ]

await using (var tx = await db.BeginAsync())
{
    await tx.RunAsync(t =>
    {
        using var ins = t.Prepare("INSERT INTO accounts (id, balance) VALUES (?, ?)");
        return ins.ExecuteMany(new[] { new object?[] { 3, 5 }, new object?[] { 4, 5 } });
    });                                                   // 2
    await tx.CommitAsync();
}

await using (var snapshot = await db.BeginAsync(write: false))
{
    await snapshot.QueryAsync<long>("SELECT COUNT(*) FROM accounts");   // [ 4 ]
}
```

## Statement

Returned by `Database.Prepare` and `Transaction.Prepare`. The text is parsed once; every run
binds `args` to its `?` placeholders in order (a placeholder left without a value is `NULL`),
executes to the end and resets the statement, so a failed run (a duplicate id, a constraint)
leaves it usable for the next one.

| Member | Returns | Notes |
| --- | --- | --- |
| `Run(params object[] args)` | `long` | execute, build no rows, and return the records the run wrote: 1 for an `INSERT`, a `PUT` or a `DELETE` by key, the count of an `UPDATE` or `DELETE FROM`, 0 for anything else |
| `AllNamed(args)`, `AllNamed<T>(args)` | `List<Row>`, `List<T>` | bind by name using a dictionary, with key `"city"` for `:city` |
| `All(params object[] args)` | `List<Row>` | every row; an empty list when there are none; a `PUT` or `INSERT` yields `[ { "id": ... } ]`, an `UPDATE` or `DELETE FROM` `[ { "affected": n } ]` |
| `All<T>(params object[] args)` | `List<T>` | every row as a type of yours, as [`Query<T>`](#querytstring-sql-params-object-args) |
| `Get(params object[] args)` | a `Row` or `null` | the first row |
| `Get<T>(params object[] args)` | `T?` | the first row as a type of yours; `default(T)` when there is none |
| `ExecuteReader(params object[] args)` | [Reader](#reader) | the rows read column by column as the types they are; until the reader is disposed the statement runs nothing else |
| `ExecuteScalar<T>(params object[] args)` | `T?` | the first column of the first row, or `default(T)` when there is no row |
| `ExecuteMany(IEnumerable<object?[]> rows)` | `long` | one run per list of arguments and no rows back: the records the runs wrote, counted as `Run` counts. The fast way to write many records: every value goes to the engine as the type it is, with no JSON text of the batch. Every list holds the same number of values |
| `ExecuteMany<T>(IEnumerable<T> items, Action<Values, T> write)` | `long` | the same for items of any type: `write` adds the values of one run with the typed `Add` calls of [Values](#values), so nothing is boxed or allocated for a value |
| `RunMany(IEnumerable<object?[]> rows)` | `List<Row>` | one run per list of arguments, in one call into the engine; the rows of every run, in order (the ids of a batch of inserts). The batch travels as JSON: when the rows are not needed, `ExecuteMany` writes it for less. A value is a number, a string, a `bool`, `null`, or an object or array (a document) |
| `SetLabel(string? label)` / `SetPrincipal(string? principal)` | | the label / principal this statement runs and reads its rows as, over its transaction's or handle's: `""` none (the system), `null` theirs again. The transaction's own are left as they are |
| `Dispose()` | | releases the statement; later runs throw `ObjectDisposedException` |

```csharp
var docs = new[] { new { size = 1 }, new { size = 2 } };
using (var tx = db.Begin())
using (var put = tx.Prepare("INSERT INTO items (id, doc) VALUES (?, ?)"))
using (var count = tx.Prepare("SELECT COUNT(*) AS n FROM items"))
{
    for (int i = 0; i < docs.Length; i++) put.Run(i.ToString(), docs[i]);    // the bare id; the address is items:<i>
    count.Get()!.Get<int>("n");                          // 2  sees its own writes
    tx.Commit();                                         // also releases the idle statements
}
```

A statement prepared on a `Database` is independent of transactions: each run is its own
implicit transaction, and a batch (`RunMany`, `ExecuteMany`) is one for all its runs. A syntax
error is thrown by `Prepare`.

`RunMany` runs the statement once for each list of arguments and crosses into the engine once:

```csharp
db.Execute("CREATE COLLECTION people ID INTEGER (name TEXT NOT NULL);");
using (var ins = db.Prepare("INSERT INTO people (id, doc) VALUES (?, ?)"))
{
    ins.RunMany(new[] {
        new object?[] { 1, new { name = "A01", gold = 10 } },
        new object?[] { 2, new { name = "B2", gold = 3 } },
    });                                                  // [ { "id": 1 }, { "id": 2 } ]
}
using (var spend = db.Prepare("UPDATE people SET gold = gold - ? WHERE id = ? AND gold >= ?"))
{
    spend.RunMany(new[] { new object?[] { 1, 1, 1 }, new object?[] { 99, 2, 99 } });
    // [ { "affected": 1 }, { "affected": 0 } ]
}
```

The run that fails ends the batch with its exception. On a `Database` a batch that writes is
one transaction, committed once, so nothing of a failed batch is kept. On a `Transaction`'s
statement (and under the handle's own `BEGIN`) the runs before the failed one stay in the
transaction, to be committed or rolled back with it.

```csharp
using (var ins = db.Prepare("INSERT INTO people (id, doc) VALUES (?, ?)"))
{
    ins.RunMany(new[] {
        new object?[] { 3, new { name = "C1" } },
        new object?[] { 4, new { gold = 1 } },               // no name: refused
    });
    // throws EdbeException: DB_ERR_CONSTRAINT: constraint: people.name must not be null
}
db.Query("SELECT id FROM people ORDER BY id");               // [ { "id": 1 }, { "id": 2 } ]   3 was not kept
```

`ExecuteMany` hands a batch of more than 16,384 runs (or 131,072 values, or 8 MB) to the
engine in parts. The parts are one transaction, as a smaller batch is: a failure in any part
keeps nothing of the batch.

`ExecuteMany` is the batch for a caller that needs no rows back. Write the statement with a
field list, so each value is one field and no JSON is made
([INSERT with a field list](../../query-language.md#insert-into-collection-field--values--)):

```csharp
db.Execute("CREATE COLLECTION things ID INTEGER;");
using (var tx = db.Begin())
using (var ins = tx.Prepare("INSERT INTO things (id, kind, hp, blob) VALUES (?, ?, ?, ?)"))
{
    ins.ExecuteMany(new[] {
        new object?[] { 1, "door", 10.5, new byte[] { 1, 2 } },
        new object?[] { 2, "key", null, null },             // a field given null is left out
    });                                                      // 2

    var more = new[] { (Id: 3L, Kind: "wolf", Hp: 30.0), (Id: 4L, Kind: "bat", Hp: 4.0) };
    ins.ExecuteMany(more, (v, m) => { v.Add(m.Id); v.Add(m.Kind); v.Add(m.Hp); v.AddNull(); });   // 2
    tx.Commit();
}
using (var hit = db.Prepare("UPDATE things SET hp = hp - ? WHERE kind = ?"))
{
    hit.ExecuteMany(new[] { new object?[] { 1, "wolf" }, new object?[] { 1, "nothing" } });   // 1
    hit.Run(2, "bat");                                                                       // 1
}
db.Get("things:2");    // { "id": 2, "kind": "key" }
```

## Row

One row of `Query`, `All`, `Get` and `RunMany`: its values by column name or position, each
as what the record holds. A whole number is a `long` (a `ulong` past its range), a number
with a fraction a `double`, then `bool`, `string`, `byte[]`, `null`, and a `JsonElement` for
an object or an array. The `id` column is the record's own id: a `long` in an `ID INTEGER`
collection, a `string` otherwise. Rows with the same columns share one list of names. A row
never changes once made and may be read from any thread. It keeps its values as the bytes
the engine gave, and a `string`, `byte[]` or `JsonElement` is made when it is read: read a
value once and keep it, not again in every pass of a loop. It is an
`IReadOnlyDictionary<string, object?>`, so LINQ and `foreach` work on it.

| Member | Returns | Notes |
| --- | --- | --- |
| `row[name]` | `object?` | the value; a column the row does not have throws `KeyNotFoundException` |
| `row[i]` | `object?` | the value at a position |
| `Get<T>(name)`, `Get<T>(i)` | `T` | the value as `long`, `int`, `ulong`, `double`, `float`, `bool`, `string`, `byte[]`, `RecordId`, `JsonElement`, `object`, or the nullable forms of the value types; any other `T` is read from the value's JSON, so a nested object becomes a class of yours, an array a `List<T>`, a date kept as text a `DateTime`. `NULL`, and a column the row does not have, is `null` for a `T` that can be `null` and an `InvalidCastException` for one that cannot; so is a value of another kind or a number that does not fit |
| `IsNull(name)` | `bool` | the column is `NULL`, or the row does not have it |
| `Count` | `int` | the number of columns |
| `ContainsKey(name)`, `TryGetValue(name, out value)` | `bool` | whether the row has the column |
| `Keys`, `Values` | | the column names and the values, in the row's order |
| `GetName(i)`, `GetColumnType(i)` | `string`, `ColumnType` | a column's name, and what it holds |
| `ToJson()`, `ToString()` | `string` | the row as the text of one JSON object |

```csharp
db.Put("staff:l01", new { name = "L01", age = 41, tags = new[] { "admin", "ops" }, address = new { city = "T-001", zip = "z0002" } });
db.Put("staff:k01", new { name = "K01", age = 29 });

var row = db.Query("SELECT id, name, age, tags, address, nick FROM staff WHERE id = ?", "l01")[0];
// { "id": "l01", "name": "L01", "age": 41, "tags": ["admin", "ops"], "address": { "city": "T-001", "zip": "z0002" }, "nick": null }

row["name"];                                   // "L01"   (a string)
row["age"];                                    // 41      (a long)
row.Get<int>("age");                           // 41
row.Get<double>("age");                        // 41
row.Get<int?>("nick");                         // null
row.IsNull("nick");                            // true
row.Get<List<string>>("tags");                 // [ "admin", "ops" ]
row.Get<Address>("address");                   // Address { City = T-001, Zip = z0002 }   (record Address(string City, string Zip))
row.Get<JsonElement>("tags").GetArrayLength(); // 2
row.Get<int>("name");
// throws InvalidCastException: column name holds a String, not a whole number that fits Int64
row["email"];
// throws KeyNotFoundException: the row has no column email (it has: id, name, age, tags, address, nick)
row.Get<string>("email");                      // null  (a column the row does not have reads as NULL)

db.Query("SELECT * FROM staff").Where(r => r.Get<int>("age") > 30).Select(r => r.Get<string>("name"));
// [ "L01" ]
```

LINQ over rows runs in your program, after the rows were read: a condition that can go
into the statement's `WHERE` lets the engine use an index and return fewer rows.

## Reader

Returned by `ExecuteReader` on a `Database`, a `Transaction` or a `Statement`. It reads the
rows forward, one at a time, from the engine's own row: no JSON is written or parsed and
nothing is allocated for a row. Columns are read by position, in the order the statement
lists them.

| Member | Returns | Notes |
| --- | --- | --- |
| `Read()` | `bool` | move to the next row; `false` when there is none |
| `FieldCount` | `int` | the columns of the current row |
| `GetColumnType(i)` | `ColumnType` | `Null`, `Boolean`, `Int64`, `UInt64`, `Double`, `String`, `Bytes` or `Json` (an object or an array) |
| `IsNull(i)` | `bool` | the column is `NULL`, or a field the record lacks |
| `GetInt64(i)`, `GetInt32(i)`, `GetUInt64(i)` | a whole number | a number with a fraction, or one out of the type's range, throws `InvalidCastException` |
| `GetDouble(i)` | `double` | any number |
| `GetBoolean(i)` | `bool` | |
| `GetString(i)` | `string` | text |
| `GetUtf8(i)` | `ReadOnlySpan<byte>` | the UTF-8 of a text column where the engine holds it, with no copy: valid until the next `Read` |
| `GetSpan(i)` | `ReadOnlySpan<byte>` | a bytes column (or a text column's UTF-8) where the engine holds it, with no copy: valid until the next `Read` |
| `GetBytes(i)` | `byte[]` | a copy of a bytes column |
| `GetId(i)` | `RecordId` | the `id` column: a number in an `ID INTEGER` collection, text otherwise |
| `GetJson(i)` | `string` | the column as JSON text, whatever it holds |
| `GetElement(i)` | `JsonElement` | the column as a `JsonElement` |
| `Get<T>(i)` | `T` | `long`, `int`, `ulong`, `double`, `float`, `bool`, `string`, `byte[]`, `RecordId`, `JsonElement`, `object`, and the nullable forms of the value types (`null` for `NULL`); any other `T` is read from the column's JSON, so a nested document becomes a class of yours |
| `GetValue(i)` | `object?` | the nearest .NET value: `long`, `ulong`, `double`, `bool`, `string`, `byte[]`, a `JsonElement` for an object or an array, or `null` |
| `GetName(i)`, `GetOrdinal(name)` | `string`, `int` | a column's name, and the position of a name (`-1` when the row has none) |
| `Dispose()` | | ends the run: the statement can run again, and a read snapshot is let go |

A getter that does not fit what the column holds throws `InvalidCastException`
(`column 1 (kind) holds a String, not a whole number that fits Int64`); a getter before
`Read()` returned `true` throws `InvalidOperationException`.

```csharp
using (var r = db.ExecuteReader("SELECT id, kind, hp, blob FROM things ORDER BY id"))
{
    r.Read();
    r.GetInt64(0);                 // 1
    r.GetString(1);                // "door"
    r.GetDouble(2);                // 10.5
    r.GetSpan(3).Length;           // 2   (the engine's memory, until the next Read)
    r.GetColumnType(3);            // Bytes
    r.Read();
    r.IsNull(2);                   // true   (things:2 has no hp)
    r.Get<double?>(2);             // null
    r.GetName(1);                  // "kind"
}
```

## Values

The values of a run, or of every run of a batch, written one after another into memory the
statement keeps and reuses from batch to batch: a number is 8 bytes, text is its UTF-8, bytes
are copied once, and nothing is allocated or pinned for a value. It is what the `write`
function of `ExecuteMany<T>` fills, with the same number of values for every item.

| Member | Writes |
| --- | --- |
| `AddNull()` | `NULL` |
| `Add(bool)`, `Add(long)`, `Add(ulong)`, `Add(double)` | the value as it is; a NaN or an infinity is `NULL` |
| `Add(string?)` | text; `null` is `NULL` |
| `AddUtf8(ReadOnlySpan<byte>)` | text you already hold as UTF-8 |
| `Add(ReadOnlySpan<byte>)`, `Add(byte[]?)` | bytes, stored as those bytes |
| `Add(RecordId)` | a number for an `ID INTEGER` id, text otherwise |
| `AddJson<T>(T doc)`, `AddJsonText(string)`, `AddJsonUtf8(ReadOnlySpan<byte>)` | a document: an object serialised with `System.Text.Json`, or JSON you already hold |
| `Add(object?)` | by the value's type, as the [parameters](#parameters) table says |

`Values` is also an `IBufferWriter<byte>`, so a serializer can write a value's bytes straight
into it.

## Parameters

For named parameters, pass a dictionary to `Statement.AllNamed`. Use the key
`"city"` for `:city`. Values in `args` bind to `?` placeholders in order. The first
`?` is `args[0]`. In a script,
each statement numbers its own placeholders from 1.

| .NET value | Bound as |
| --- | --- |
| `null` | `NULL` |
| `bool` | boolean |
| `int`, `long` | 64-bit integer |
| `ulong` | unsigned 64-bit integer |
| `double`, `float` | double; NaN and infinities are `NULL` |
| `string` | string; also ids (`WHERE id = ?` with `"m00001"`, `INSERT INTO users (id, doc) VALUES (?, ?)` with `"m00001"`) and addresses (`GET ?`, `PUT ? ?`, `DELETE ?`, `LINK ? ->t-> ?` with `"users:m00001"`, and the start of a traversal, `FROM ?->owns` or `FROM ?<-owns`) |
| `RecordId` | a 64-bit integer for an `ID INTEGER` id, else a string |
| `byte[]` | bytes; a row shows them as a hex string (`"0102"`) |
| any other object | a JSON document, serialised with `System.Text.Json`: `PUT coll ?`, `INSERT INTO coll (doc) VALUES (?)`, vector arguments to `distance()` |

A parameter is a value, never SQL text: it cannot name a collection or a field.

A lookup on `id` is typed by the collection. In an `ID INTEGER` collection `WHERE id = ?`
finds record 100 when bound with the number `100` or with the `RecordId` that `Insert`
returned, not with the text `"100"`. In a UUID or `ID STRING` collection the id is text:
`"m00001"` finds `users:m00001`; `"users:m00001"` and the number `7` find nothing.

## Rows and values

A value reaches .NET as what the record holds, in a [Row](#row), a type of yours and a
[Reader](#reader) alike: a whole number as a `long` (a `ulong` past its range), a number with
a fraction as a `double`, a `bool`, text as a `string`, bytes as a `byte[]`, and an object or
an array as a `JsonElement` or as the type you ask for. A number stored as `3.0` is a
`double`; `Get<int>` and `Get<long>` still read it, since it is whole. A selected field the
record lacks is `null`. The `id` column is the record's own id, never its address: text for
UUID and `ID STRING` collections, a number for `ID INTEGER` collections. The rows of
`RunMany` come back through JSON, where a number without a fraction is always a `long` and
bytes are a hex string. `SELECT *` returns `id` and the document's fields;
the record's collection is the pseudo-column `collection` (`SELECT id, collection FROM
users`), which `*` does not include. A document field named `id` is shadowed by the record
id in results and is reachable as `doc.id`.

## Native interop

`Edbe.Native` exposes low-level calls for hosts managing their own handles.
Use the [C API reference](../../c-api.md) for signatures, status codes, buffer
lifetimes and required cleanup. The P/Invoke functions use the same `db_*` names.
The managed wrappers above handle pinning, error translation and disposal.

| Managed type or call | Native contract |
| --- | --- |
| `DbOptions`, `db_options_init`, `db_open`, `db_close` | [Lifecycle and options](../../c-api.md#lifecycle). Initialize the struct before overriding fields. |
| `DbSlice`, `DbValue`, `db_bind`, `db_stmt_run` | [Values](../../c-api.md#value-types) and [prepared statements](../../c-api.md#prepared-statements). `db_bind` accepts a reference or pointer. `db_stmt_run` accepts an `IntPtr` or `DbValue*` array. Keep the pointed-to storage stable through the call. |
| `DbCompletion`, `DbPoolStats` | [Worker jobs](../../c-api.md#asynchronous-jobs). Root the delegate and context until completion and free the result. |
| `DbStats` | [Handle statistics](../../c-api.md#lifecycle) and [maintenance](../../c-api.md#maintenance). |
| `DbCommitFn`, `DbChange` | [Commit callbacks](../../c-api.md#change-sets). Keep the delegate rooted for as long as it can be called. Copy borrowed data before returning. |
| `DbJournalInfo` | [Journal and replication](../../c-api.md#commit-journal-and-replication). Copy returned entries before another journal operation. |

The low-level class omits `db_get`, `db_put`, `db_delete` and their `db_tx_*`
counterparts, `db_column`, `db_value_copy`, `db_value_free`, `db_json_get` and
`db_analyze`. Use the managed record methods, a reader, or `Execute("ANALYZE;")`
for those application tasks.
