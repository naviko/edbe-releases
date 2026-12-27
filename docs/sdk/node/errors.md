# Errors

**edbe 0.1.10 (Alpha)**

Every engine failure throws an `EdbeError` (a subclass of `Error`) whose `message` is `"<STATUS>: <engine message>"`, or
just `"<STATUS>"` when the engine has no message, with these properties:

| Property | Type | Example |
| --- | --- | --- |
| `code` | string | `"DB_ERR_NOT_FOUND"` |
| `position` | number | byte offset of the SQL error, or `-1` when unavailable |
| `status` | number | `-1` (the engine's negative status) |

```js
try {
  db.insert("tags", { n: 1 });            // tags was created ID STRING
} catch (e) {
  e.code;      // "DB_ERR_INVALID_ARG"
  e.status;    // -3
  e.message;   // "DB_ERR_INVALID_ARG: collection tags has ID STRING: the id must be supplied"
}
```

A promise from an async call (`queryAsync`, `executeAsync`, a step of an `AsyncTransaction`,
...) rejects with the same kind of error, carrying that call's own message. Two errors
are not the engine's: `EdbeError: statement is finalized` (no `code`), thrown by a run of a
finalized statement, and a `RangeError` for a `BigInt` parameter outside -2^63 to 2^64 - 1.

Match on `code`, not on the message text; messages are for people.

## Statuses

| `code` | `status` | When |
| --- | --- | --- |
| `DB_ERR_NOT_FOUND` | -1 | `delete` of an absent address (`no record users:old`) |
| `DB_ERR_EXISTS` | -2 | `INSERT` of an id that already exists in the collection; `CREATE COLLECTION` or `CREATE INDEX` of an existing name |
| `DB_ERR_INVALID_ARG` | -3 | a malformed address in `get` / `delete` (`malformed record key (expected collection:id)`), wrong id kind (a non-decimal id in an `ID INTEGER` collection, a generated id for `ID STRING`), a document passed to `put` or `insert` or bound as a parameter that is not valid JSON, more parameters than placeholders, `execute` / `query` without parameters on text that has a placeholder, a bad option (a `pageSize` that is not a power of two from 512 to 32768, an unknown `mode` or `durability`), a `Database` used after `close()` (`the database is closed`), a subquery used as a value that returned more than one row, a `SUM` of integers past 64 bits |
| `DB_ERR_SYNTAX` | -4 | the SQL did not parse (`expected from`), or a limit of the language: an expression nested more than 1,000 levels, more than 64 sources in one query's join, more than 256 in a statement, queries nested more than 64 deep |
| `DB_ERR_SCHEMA` | -5 | a query, `UPDATE` or `DELETE FROM` names a collection that does not exist (`unknown collection: users`) |
| `DB_ERR_NO_INDEX` | -6 | a join on a field without an index, over a collection too large for the memory a query may use; create the index the message names |
| `DB_ERR_CONFLICT` | -7 | a unique index or `UNIQUE` field violation (`unique index violation: ux_email`) |
| `DB_ERR_BUSY` | -8 | a writer timeout (an async write that waited `busyTimeoutMs` for its handle's writer too), a synchronous write on a handle while a write transaction of that handle is open (at once: write through the transaction), `begin()` during a SQL `BEGIN`, or `close()` with an open transaction, running statement, async call under way or open `iterate` loop |
| `DB_ERR_READONLY` | -9 | a write in a read transaction or on a `readOnly` handle |
| `DB_ERR_IO` | -10 | the operating system refused a read or a write of the file; from an open, the message says which file and why (`cannot create /data/none/app.edbe: No such file or directory`) |
| `DB_ERR_CORRUPT` | -11 | the file failed validation. `check()` does not throw it: it returns the report with `problems` |
| `DB_ERR_VERSION` | -12 | the file was written by an incompatible engine version |
| `DB_ERR_NOMEM` | -13 | allocation failed |
| `DB_ERR_LIMIT` | -14 | a document over the size limit or nested more than 128 containers deep, a query over the memory limit, a statement over 1 MiB, a delete that cascades past 64 levels or a million records, an `ID INTEGER` counter past 2^53 - 1 (9007199254740991) |
| `DB_ERR_TX_STATE` | -15 | `COMMIT` / `ROLLBACK` with no transaction open, `BEGIN` with one already open on the handle, a call on a `Transaction` after its `commit()` or `rollback()` (`the transaction has ended`) |
| `DB_ERR_INTERRUPTED` | -16 | cancelled by `interrupt()` or by an async call's `signal` |
| `DB_ERR_DENIED` | -17 | the handle's label lacks the privilege, a policy rejected the row, or a system-only statement (such as `CREATE COLLECTION`) ran under a label |
| `DB_ERR_CONSTRAINT` | -18 | a collection's declared field rule refused the document (type, `NOT NULL`, `CHECK`, `STRICT`); a `REF` field names a record that does not exist; a delete that a reference holds back; dropping a collection a reference names; an `ALTER COLLECTION` that existing records break. The message names the collection, field and rule |
| `DB_ERR_INTERNAL` | -99 | an engine bug: please report it with the statement |

## Patterns

**Optional record**: `get` returns `null` rather than throwing, so no try/catch is needed for
"does it exist".

**Insert-or-ignore** (the `id` value is the bare id, `"m00001"`, not the address `users:m00001`):

```js
try {
  db.query("INSERT INTO users (id, doc) VALUES (?, ?)", ["m00001", { name: "M00001" }]);   // [ { id: "m00001" } ]
} catch (e) {
  if (e.code !== "DB_ERR_EXISTS") throw e;   // "DB_ERR_EXISTS: record users:m00001 exists already"
}
```

**Unique constraint as a business rule**:

```js
db.execute("CREATE UNIQUE INDEX ux_email ON users(email);");
try {
  db.insert("users", { email: "m00001@example.invalid" });
} catch (e) {
  if (e.code === "DB_ERR_CONFLICT") return { error: "email already registered" };   // "DB_ERR_CONFLICT: unique index violation: ux_email"
  throw e;
}
```

**A reference as a business rule**: a write that names a missing record, and a delete of a
record that is still in use, both fail with `DB_ERR_CONSTRAINT` and change nothing.

```js
db.execute("CREATE COLLECTION tags ID STRING; CREATE COLLECTION posts ID INTEGER (tag REF tags);");
db.put("tags:howto", { label: "How-to" });            // undefined
db.insert("posts", { tag: "howto" });                 // 1
try {
  db.delete("tags:howto");
} catch (e) {
  e.code;      // "DB_ERR_CONSTRAINT"
  e.message;   // "DB_ERR_CONSTRAINT: constraint: tags record howto is referenced by posts:1 (tag)"
}
```

**Retry on a busy writer** (another handle or process holds the lock longer than the timeout):

```js
async function withRetry(fn, attempts = 3) {
  for (let i = 0; ; i++) {
    try { return fn(); } catch (e) {
      if (e.code !== "DB_ERR_BUSY" || i === attempts - 1) throw e;
      await new Promise((r) => setTimeout(r, 50 * (i + 1)));
    }
  }
}
```

**Transactions and errors**: a failed statement changes nothing and leaves its transaction
open. `transaction(fn)` rolls back on any throw, so an engine error inside `fn` leaves nothing
behind. With a manual `begin()`, call `rollback()` in your catch; with a SQL `BEGIN`, run
`ROLLBACK` ([transactions](transactions.md#sql-level-transactions)).

**Cancellation**: a statement interrupted with `interrupt()` throws `DB_ERR_INTERRUPTED`; an
interrupted write changes nothing.

**Syntax errors** name what the parser expected (`DB_ERR_SYNTAX: expected from`). Test
statements against `":memory:"` in a unit test; the error is deterministic.
