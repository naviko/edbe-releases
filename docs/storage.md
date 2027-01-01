# Storage, durability and concurrency

**edbe 0.1.11 (Alpha)**

## Files

To create a database, give edbe a path that does not exist. An existing zero-byte
file returns `DB_ERR_CORRUPT` even with `create_if_missing` enabled, since a
truncated database can look like an empty file. If you use a temporary file
helper, create a temporary directory and pass a new path inside it.

edbe keeps companion files next to the database:

| File | When | Purpose |
| --- | --- | --- |
| `app.edbe` | always | your data |
| `app.edbe.lock` | always | coordinates the processes using the file |
| `app.edbe.wal` | `fast` mode | the most recent commits, not yet moved into `app.edbe` |
| `app.edbe.journal` | `journal` option | a record of every commit, for replication and backup tooling ([operations](operations.md#change-capture-and-replication)) |

Never delete `app.edbe.wal`: in `fast` mode it holds committed data. Copy it together with
`app.edbe`, or see [backups](operations.md#back-up).

`":memory:"` opens a database that lives only in your process and is gone when you close it,
for tests and short-lived tools.

```js
const db = new Database("app.edbe");
const scratch = new Database(":memory:");
```

## File format and integrity

The engine checks page integrity when reading. A failed check can return
`DB_ERR_CORRUPT`. Recovery can select an earlier complete commit when the
newest commit is incomplete. A consistent rollback of the entire file can
go unnoticed. Keep [independent backups](operations.md#back-up).

## Durability modes

Choose what a commit promises when you open the database.

| `mode` | A committed write survives | Use it for |
| --- | --- | --- |
| `default` | a crash of your process or of the OS; on Linux also a power loss | most applications |
| `durable` | also a power loss on macOS. On Linux it promises and costs what `default` does | records you cannot re-create, on a Mac |
| `fast` | a crash of your process. A crash of the OS or a power loss may drop the most recent commits, never the file | high write rates: event ingestion, caches, jobs, edge devices |

```js
new Database("app.edbe", { mode: "fast" });         // Node and Bun
```

```python
Database("app.edbe", mode="durable")                 # Python
```

```csharp
new Database("app.edbe", new Options { Mode = Mode.Fast });   // .NET
```

`fast` makes many small commits much cheaper. A file opened in `fast` mode stays in it for
later opens, whatever mode they ask for; a [compacted copy](operations.md#reclaim-space) leaves
it. `app.edbe.wal` holds the most recent commits; they are moved into the main file as the log
reaches `wal_checkpoint_bytes` (16 MB by default), when the last connection closes, and on
`checkpoint()`. A read transaction held open for a long time keeps the log from shrinking
until it ends. End read transactions when you are done with them.

`fast` mode groups commits for checkpointing when the replication
journal is off. A tree link records the first transaction id of the group.
Updating the same page again in that group usually leaves its parent untouched.
Each commit remains individually visible and each WAL frame keeps its exact
transaction id. A checkpoint writes only complete groups, so a reader in the
middle of a group can keep that entire group in the WAL. Journaled writes
and writes straight to the main file use a separate version per commit.

## Open options

| Node | Python | .NET | Default | Meaning |
| --- | --- | --- | --- | --- |
| `mode` | `mode` | `Mode` | `default` | durability, above |
| `readOnly` | `read_only` | `ReadOnly` | off | refuse every write with `DB_ERR_READONLY` |
| `busyTimeoutMs` | `busy_timeout_ms` | `BusyTimeoutMs` | 5000 | how long a write waits for another process's writer before `DB_ERR_BUSY` |
| `pageSize` | `page_size` | `PageSize` | 4096 | page size of a new file: a power of two from 512 to 32768; an existing file keeps its own |
| `walCheckpointBytes` | `wal_checkpoint_bytes` | `WalCheckpointBytes` | 16 MB | `fast` mode: how large `app.edbe.wal` grows before its commits are moved into the main file |
| | `create_if_missing` | `CreateIfMissing` | on | create the file when it does not exist |
| | `exclusive` | `Exclusive` | off | refuse other processes the file; required for `journal` |
| | `max_document_bytes`, `max_query_memory`, `max_tx_memory` | | 1,000,000,000 bytes, 0, 0 | memory [limits](#limits) |

Python takes every field of the [C API's options](c-api.md#lifecycle) by name; see each SDK's
API reference.

A page size that is not a power of two from 512 to 32768 fails the open with
`DB_ERR_INVALID_ARG`:

```js
new Database("app.edbe", { pageSize: 8192 });       // a Database
new Database("app.edbe", { pageSize: 1000 });       // throws DB_ERR_INVALID_ARG: page_size must be a power of two from 512 to 32768
new Database("app.edbe", { pageSize: 65536 });      // throws DB_ERR_INVALID_ARG: page_size must be a power of two from 512 to 32768
```

The default suits most applications. A larger page admits longer indexed values (the values
one record has in one index may take a third of a page together) and longer record ids.

## Concurrency

- **Many readers, one writer.** Any number of processes and threads may read at the same time.
  One write transaction runs at a time; others wait their turn.
- **Readers never wait for writers.** A reader sees a consistent snapshot of the database, as
  of the moment its transaction started, for as long as the transaction lasts.
- **Across processes.** Several processes may open the same file. A writer in another process
  waits up to `busyTimeoutMs`, then fails with `DB_ERR_BUSY`; retry or report.
- **Within a process.** Open one `Database` per file and share it between threads; a
  transaction belongs to the thread that began it. Opening a second handle on the file waits
  while another handle holds a write transaction, and fails with `DB_ERR_BUSY` after
  `busyTimeoutMs`. In Node, `queryAsync` runs a query on a background thread without blocking
  the event loop.

Keep write transactions short: the writer slot is held until `commit()` or `rollback()`.

```js
// one consistent view across several queries
db.put("users:1", { name: "A01" });                          // undefined
db.put("users:2", { name: "B2" });                           // undefined
db.put("posts:1", { author: "1" });                          // undefined

const tx = db.begin("read");
tx.query("SELECT COUNT(*) AS n FROM users");                 // [ { n: 2 } ]
tx.query("SELECT COUNT(*) AS n FROM posts");                 // [ { n: 1 } ]
tx.commit();                                                 // undefined
```

## Limits

Set limits when opening the database. By default, a query or write transaction can
grow beyond its working memory budget. A nonzero `max_query_memory` or
`max_tx_memory` opts into the checks below. These settings do not bound total
process memory. Concurrent calls, transaction bookkeeping and working buffers
can all use additional RAM.

| Limit | Value | Option (Python) | Past it |
| --- | --- | --- | --- |
| page size | a power of two from 512 to 32768 | `page_size` | `DB_ERR_INVALID_ARG` at open |
| database file | 4,294,967,294 pages, the count SQLite allows: 16 TiB (17.6 TB) with the default 4 KB pages, 128 TiB with 32 KB pages | `page_size` | `DB_ERR_LIMIT` at the commit that would pass it: `the database file is full: a file holds at most 4294967294 pages of 4096 bytes` |
| record id | 1024 bytes (less with pages under 4096 bytes) | | `DB_ERR_INVALID_ARG` |
| generated `ID INTEGER` ids | up to 2^53-1 | | `DB_ERR_LIMIT` |
| document size | 1,000,000,000 bytes of input or encoded document | `max_document_bytes` | `DB_ERR_LIMIT` |
| memory per query | 0 (no hard limit) | `max_query_memory` | Sorts, grouping and distinct sets spill at 256 MiB by default. An explicit budget can return `DB_ERR_LIMIT` for operations that keep rows in memory, or `DB_ERR_NO_INDEX` for an automatic join index over a quarter of the budget. |
| memory per write transaction | 0 (no hard limit) | `max_tx_memory` | File-backed writes spill dirty pages after 64 MiB by default. A positive setting changes the spill threshold to one eighth of the setting, with a minimum of 64 pages. In `:memory:` a positive setting limits dirty pages and exceeding it returns `DB_ERR_LIMIT`. |
| statement text | 1,000,000,000 UTF-8 bytes | | `DB_ERR_LIMIT` |
| bound parameters per statement | 32,766 | | `DB_ERR_SYNTAX` when parsing SQL, `DB_ERR_LIMIT` for extra values passed to `db_submit` |
| declared fields per collection | 2,000 | | `DB_ERR_LIMIT` |
| WAL entry | 4,294,967,295 bytes including frame headers and metadata | | `DB_ERR_LIMIT` |
| journal payload | 64 MiB of application metadata per commit | | `DB_ERR_LIMIT` |
| concurrent snapshots | 0 (no per-handle limit) | `max_snapshots` | `DB_ERR_BUSY` at an explicit limit or when all 252 shared reader slots are occupied on a file using the shared reader table |
| nesting of an expression | 1,000 levels, and what the calling thread's stack has room for (8 KB a level) | | `DB_ERR_SYNTAX` |
| nesting of a value in a document | inside at most 128 arrays or objects, also after an `UPDATE` | | `DB_ERR_LIMIT` |
| sources joined in one query | 64 | | `DB_ERR_SYNTAX` |
| sources read by one statement | 256 | | `DB_ERR_SYNTAX` |
| queries nested inside queries | 64 levels | | `DB_ERR_SYNTAX` |
| cascade of one delete | 1,000 levels | | `DB_ERR_LIMIT` |
| text | valid UTF-8 | | `DB_ERR_SYNTAX` for a statement; `DB_ERR_INVALID_ARG` for a parameter, the id of a record being written, a label or a principal |

The filesystem and the process address space can impose lower limits.
A `:memory:` database holds at most 268,435,456 pages, or 1 TiB with 4 KB pages.

A process that cannot map all of a file does not open it: `DB_ERR_LIMIT`, `cannot open
<path>: this process cannot map all of the file (... bytes of it at most, in 256 segments), so
its newest commit cannot be read`, and the file is left as it is. A handle that is open while
another handle or process grows the file past what it can map gets the same status and
message from every read and write after that, in every commit mode, also for records it
could still have read from the write-ahead log. A page that cannot be mapped is never taken
for a damaged one.

### Many databases in one process

For many open databases, check the process limit on file descriptors and memory
mappings. Budget for companion files in each durability mode. Share a handle
across requests to the same database and close unused handles.

The [query language reference](query-language.md#limits) has the message of each statement
limit, and [schemas](schemas.md#a-delete-is-held-back-only-by-a-record-that-stays) what to do
about a cascade that is too large.

```python
db = Database("app.edbe", max_query_memory=64 << 20, max_document_bytes=1 << 20)
db.put("notes:1", {"body": "x" * (2 << 20)})
# raises EdbeError: DB_ERR_LIMIT: the document is larger than a document may be (max_document_bytes is 1048576)
```

edbe runs on Linux and macOS, 64-bit.
