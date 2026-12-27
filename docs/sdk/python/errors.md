# Errors

**edbe 0.1.10 (Alpha)**

Every engine failure raises `EdbeError`. Its string form is `"<STATUS>: <engine message>"`,
or just the status name when the engine gives no message (`"DB_ERR_BUSY"`). It has three
attributes:

| Attribute | Type | Example |
| --- | --- | --- |
| `name` | str | `"DB_ERR_NOT_FOUND"` |
| `status` | int | `-1` (the engine's negative status) |
| `pos` | int | byte offset of a syntax error in the statement, or of the start of the statement of a script that failed; else `-1` |

```python
from edbe import Database, EdbeError
try:
    db.insert("tags", {"n": 1})            # tags was created ID STRING
except EdbeError as e:
    e.name      # "DB_ERR_INVALID_ARG"
    e.status    # -3
    e.pos       # -1
    str(e)      # "DB_ERR_INVALID_ARG: collection tags has ID STRING: the id must be supplied"
```

Match on `name` or `status`, not on the message text; messages are for people.

## Statuses

| `name` | `status` | When |
| --- | --- | --- |
| `DB_ERR_NOT_FOUND` | -1 | `delete` or a `DELETE collection:id` statement of an absent record (`no record users:x`); a journal position older than the journal |
| `DB_ERR_EXISTS` | -2 | `INSERT` with an id that already exists; `CREATE COLLECTION` or `CREATE INDEX` of an existing name |
| `DB_ERR_INVALID_ARG` | -3 | malformed address, wrong id kind (non-decimal id in an `ID INTEGER` collection, generated id requested for `ID STRING`), a parameter used as a document that is not a dict, list or text, more arguments than placeholders, an unknown `:name`, a bad option (a `page_size` that is not a power of two from 512 to 32768, `journal` without `exclusive`, an unknown `mode` or `durability`), a subquery used as a value that returned more than one row, a `SUM` of integers past 64 bits |
| `DB_ERR_SYNTAX` | -4 | the SQL did not parse (`pos` is the byte offset), or is past a limit of the language: an expression nested more than 1,000 levels, more than 64 sources in one query's join, more than 256 in a statement, queries nested more than 64 deep |
| `DB_ERR_SCHEMA` | -5 | a statement names a collection that does not exist |
| `DB_ERR_NO_INDEX` | -6 | a join on a field without an index, over a collection too large to index in memory for one statement; create the index the message names |
| `DB_ERR_CONFLICT` | -7 | a unique index violation; a journal entry out of order |
| `DB_ERR_BUSY` | -8 | a writer timeout (an async write that waited `busy_timeout_ms` for its handle's writer too), a write on a handle from the thread that holds a write transaction of that handle (at once: write through the transaction), an exclusive handle blocking an open, or `close()` with an open transaction, open result or running statement |
| `DB_ERR_READONLY` | -9 | a write in a read transaction, on a `read_only` handle, or on a replica |
| `DB_ERR_IO` | -10 | the operating system refused a read or a write of the file; from an open, the message says which file and why (`cannot create /data/none/app.edbe: No such file or directory`) |
| `DB_ERR_CORRUPT` | -11 | the file failed validation |
| `DB_ERR_VERSION` | -12 | the file was written by an incompatible engine version |
| `DB_ERR_NOMEM` | -13 | allocation failed |
| `DB_ERR_LIMIT` | -14 | a document over the size limit, a value inside more than 128 containers (also an `UPDATE ... SET` that would nest one that deep), a query over the memory limit, a statement over 1 MiB, a delete that cascades past 64 levels or a million records, an exhausted `ID INTEGER` counter (the next generated id would pass 2^53 - 1, 9007199254740991) |
| `DB_ERR_TX_STATE` | -15 | a call that is not valid in the transaction's current state: `COMMIT` with no transaction open; a `Transaction` used, a statement prepared on it run or a `Result` of it read after its `commit()` or `rollback()` |
| `DB_ERR_INTERRUPTED` | -16 | cancelled by `interrupt()` or `cancel()` |
| `DB_ERR_DENIED` | -17 | the handle's label lacks the privilege, a policy rejected the row, or a system-only statement ran under a label |
| `DB_ERR_CONSTRAINT` | -18 | a collection's declared field rule refused the document (type, `NOT NULL`, `CHECK`, `STRICT`); a `REF` field names a record that does not exist; a delete that a reference holds back; an `ALTER COLLECTION` that existing records break. The message names the collection, field and rule |
| `DB_ERR_INTERNAL` | -99 | an engine bug: please report it with the statement |

A parameter of an unsupported Python type raises `TypeError` (not `EdbeError`).

## Patterns

**Optional record**: `get` returns `None` rather than raising, so no `try` is needed for
"does it exist".

**Insert-or-ignore** (`INSERT` takes the bare id, not the address):

```python
try:
    db.execute("INSERT INTO users (id, doc) VALUES (?, ?)", "m00001", {"name": "M00001"})
except EdbeError as e:
    if e.name != "DB_ERR_EXISTS":      # str(e): "DB_ERR_EXISTS: record users:m00001 exists already"
        raise
```

**Unique constraint as a business rule**:

```python
db.execute("CREATE UNIQUE INDEX ux_email ON users(email);")

def register(email):
    try:
        return db.insert("users", {"email": email})
    except EdbeError as e:
        if e.name == "DB_ERR_CONFLICT":    # str(e): "DB_ERR_CONFLICT: unique index violation: ux_email"
            return {"error": "email already registered"}
        raise

register("m00001@example.invalid")    # "01a1cbcd-bb06-7000-8af7-2e235c790691"
register("m00001@example.invalid")    # {"error": "email already registered"}
```

**A reference as a business rule**: a write that names a missing record, and a delete of a
record that is still in use, both raise `DB_ERR_CONSTRAINT` and change nothing.

```python
db.execute("CREATE COLLECTION tags ID STRING; CREATE COLLECTION posts ID INTEGER (tag REF tags);")
db.put("tags:howto", {"label": "How-to"})             # None
db.insert("posts", {"tag": "howto"})                  # 1
try:
    db.delete("tags:howto")
except EdbeError as e:
    e.name      # "DB_ERR_CONSTRAINT"
    str(e)      # "DB_ERR_CONSTRAINT: constraint: tags record howto is referenced by posts:1 (tag)"
```

**Retry on a busy writer** (another writer holds the file longer than the timeout):

```python
import time

def with_retry(fn, attempts=3):
    for i in range(attempts):
        try:
            return fn()
        except EdbeError as e:
            if e.name != "DB_ERR_BUSY" or i == attempts - 1:
                raise
            time.sleep(0.05 * (i + 1))
```

**Transactions and errors**: `with db.begin() as tx:` rolls back on any exception, so an
error from the engine inside the block leaves nothing behind. With a manual `begin()`, a
failed statement leaves the transaction open; call `rollback()` in your `except`.

**Cancellation**: a statement interrupted with `interrupt()` raises `DB_ERR_INTERRUPTED`; the
database is unaffected, and an interrupted write rolls back. Cancelling a task awaiting
`aquery`, `aexecute`, a step of an `AsyncTransaction` or `asubmit` interrupts that statement
(and no other) the same way, and the task raises `asyncio.CancelledError`.

**Syntax errors** carry the byte offset in `pos`:

```python
try:
    db.execute("SELECT name FRM users")
except EdbeError as e:
    str(e)      # "DB_ERR_SYNTAX: expected from"
    e.pos       # 12
```
