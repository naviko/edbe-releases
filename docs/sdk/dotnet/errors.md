# Errors

**edbe 0.1.11 (Alpha)**

Every failure throws `EdbeException`. Its `Message` is `"<STATUS>: <engine message>"`, or the
status name alone when the engine gives no message (`"DB_ERR_BUSY"`). Three properties:

| Property | Type | Example |
| --- | --- | --- |
| `Name` | string | `"DB_ERR_NOT_FOUND"` |
| `Status` | int | `-1` (the engine's negative status) |
| `Position` | int | byte offset in the SQL text where the error was found: the token of a syntax error, or the start of the statement that failed in a script; `-1` when there is none |

```csharp
db.Execute("CREATE COLLECTION tags ID STRING;");
try
{
    db.Insert("tags", new { n = 1 });
}
catch (EdbeException e)
{
    e.Name;       // "DB_ERR_INVALID_ARG"
    e.Status;     // -3
    e.Position;   // -1
    e.Message;    // "DB_ERR_INVALID_ARG: collection tags has ID STRING: the id must be supplied"
}

db.Query("SELECT name FROM users WHERE");
// throws EdbeException: DB_ERR_SYNTAX: expected expression   (Position 28)
```

Match on `Name` or `Status`, not on the message text; messages are for people. A disposed
`Statement` throws `ObjectDisposedException`, and `QueryAsync` / `ExecuteAsync` (a handle's
or an `AsyncTransaction`'s) whose token is cancelled, before or while the statement runs,
throw `OperationCanceledException`.

## Statuses

| `Name` | When |
| --- | --- |
| `DB_ERR_NOT_FOUND` | `Delete` of an absent address (`no record users:nobody`) |
| `DB_ERR_EXISTS` | `INSERT` of an existing id; `CREATE COLLECTION` or `CREATE INDEX` of an existing name |
| `DB_ERR_INVALID_ARG` | a malformed address given to `Get`, `Put` or `Delete` or bound as a parameter, JSON text given to `Put` that does not parse, wrong id kind (non-decimal id in an `ID INTEGER` collection, generated id requested for `ID STRING`), a parameter for a document that is not one (`PUT c ?` with a number), a bad option (a `PageSize` that is not a power of two from 512 to 32768), a subquery used as a value that returned more than one row, a `SUM` of integers past 64 bits (`integer overflow in SUM`) |
| `DB_ERR_SYNTAX` | the SQL did not parse (`Position` is the byte offset), including a malformed address or JSON written in the statement, or is past a limit of the language: an expression nested more than 1,000 levels, more than 64 sources in one query's join, more than 256 in a statement, queries nested more than 64 deep |
| `DB_ERR_SCHEMA` | a statement names a collection that does not exist |
| `DB_ERR_NO_INDEX` | a join on a field without an index, over a collection too large for the memory a query may use; create the index the message names |
| `DB_ERR_CONFLICT` | a unique index violation (`unique index violation: ux_email`) |
| `DB_ERR_BUSY` | a writer timeout or disposal while a reader, transaction or operation is active |
| `DB_ERR_READONLY` | a write in a read transaction or on a `ReadOnly` handle |
| `DB_ERR_IO` | the operating system refused a read or a write of the file; from an open, the message says which file and why (`cannot create /data/none/app.edbe: No such file or directory`; with `CreateIfMissing = false`, `cannot open ...`) |
| `DB_ERR_CORRUPT` | the file failed validation |
| `DB_ERR_VERSION` | the file was written by an incompatible engine version |
| `DB_ERR_NOMEM` | allocation failed |
| `DB_ERR_LIMIT` | a document over the configured size limit, a value nested inside more than 128 containers (also an `UPDATE` that would nest a document deeper), a query over an explicit memory limit, a statement over 1,000,000,000 bytes, a delete that cascades past 1,000 levels, an `ID INTEGER` counter past 2^53-1 (9007199254740991): the next generated id would exceed the cap |
| `DB_ERR_TX_STATE` | a call that is not valid in the transaction's current state: `COMMIT` with no transaction open; a call on a `Transaction` after its `Commit` or `Rollback` (`the transaction has ended`), or a run of a statement prepared on it |
| `DB_ERR_INTERRUPTED` | cancelled by `Interrupt()` or by the token of `SubmitAsync` |
| `DB_ERR_DENIED` | the handle's label lacks the privilege, a policy rejected the row, or a system-only statement ran under a label |
| `DB_ERR_CONSTRAINT` | a collection's declared field rule refused the document (type, `NOT NULL`, `CHECK`, `STRICT`); a `REF` field names a record that does not exist; a delete that a reference holds back; an `ALTER COLLECTION` that existing records break. The message names the collection, field and rule |
| `DB_ERR_INTERNAL` | an engine bug: please report it with the statement |

## Patterns

**Optional record**: `Get` returns `null` rather than throwing, so no `try` is needed for
"does it exist".

**Insert-or-ignore**:

```csharp
try
{
    db.Execute("INSERT INTO users (id, doc) VALUES (?, ?)", "m00001", new { name = "M00001" });   // the bare id, not "users:m00001"
}
catch (EdbeException e) when (e.Name == "DB_ERR_EXISTS") { }
// a second run throws, and is ignored: DB_ERR_EXISTS: record users:m00001 exists already
```

**Unique constraint as a business rule**:

```csharp
db.Execute("CREATE UNIQUE INDEX ux_email ON users(email);");
try
{
    db.Insert("users", new { email = "m00001@example.invalid" });
}
catch (EdbeException e) when (e.Name == "DB_ERR_CONFLICT")
{
    return Results.Conflict("email already registered");
}
// a second insert of the same email: DB_ERR_CONFLICT: unique index violation: ux_email
```

**A reference as a business rule**: a write that names a missing record, and a delete of a
record that is still in use, both throw `DB_ERR_CONSTRAINT` and change nothing.

```csharp
db.Execute("CREATE COLLECTION labels ID STRING; CREATE COLLECTION notes ID INTEGER (tag REF labels);");
db.Put("labels:howto", new { label = "How-to" });
db.Insert("notes", new { tag = "howto" });            // 1
try
{
    db.Insert("notes", new { tag = "nope" });
}
catch (EdbeException e) when (e.Name == "DB_ERR_CONSTRAINT")
{
    e.Message;   // "DB_ERR_CONSTRAINT: constraint: notes.tag references labels:nope, which does not exist"
}
try
{
    db.Delete("labels:howto");
}
catch (EdbeException e) when (e.Name == "DB_ERR_CONSTRAINT")
{
    e.Message;   // "DB_ERR_CONSTRAINT: constraint: labels record howto is referenced by notes:1 (tag)"
}
```

**Retry on a busy writer** (another process holds the lock longer than the timeout):

```csharp
async Task<T> WithRetry<T>(Func<T> fn, int attempts = 3)
{
    for (int i = 0; ; i++)
    {
        try { return fn(); }
        catch (EdbeException e) when (e.Name == "DB_ERR_BUSY" && i < attempts - 1)
        {
            await Task.Delay(50 * (i + 1));
        }
    }
}
```

**Transactions and errors**: a `using (var tx = db.Begin())` block rolls back on any
exception, so an error from the engine inside it leaves nothing behind. A failed statement
leaves the transaction open; without `using`, call `Rollback()` in your `catch`.

**Cancellation**: a statement interrupted with `Interrupt()`, `Transaction.Interrupt()` or
the token of `SubmitAsync` throws `DB_ERR_INTERRUPTED`; the database is unaffected, and an
interrupted write rolls back. Cancelling the token of `QueryAsync` or `ExecuteAsync`
interrupts the statement the same way, and the task ends cancelled
(`OperationCanceledException`).

**Syntax errors** carry the byte offset in `Position`. Test statements against `":memory:"`
in a unit test; the error is deterministic.
