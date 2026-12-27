# Performance

**edbe 0.1.10 (Alpha)**

What to choose and declare to keep queries and writes fast. None of it changes what a query
returns.

## Choose the durability mode

The mode decides what a commit promises, and with it what a commit costs. Choose it when you
open the database ([storage](storage.md#durability-modes)).

| `mode` | A committed write survives | Cost of a commit |
| --- | --- | --- |
| `default` | a crash of your process or of the OS; on Linux also a power loss | a sync to disk per commit |
| `durable` | also a power loss on macOS | the same as `default` on Linux; more on macOS |
| `fast` | a crash of your process; a crash of the OS or a power loss may drop the most recent commits, never the file | no sync per commit: much less for many small commits |

```js
const events = new Database("events.edbe", { mode: "fast" });
```

Use `fast` for data you can afford to lose the last moments of: event ingestion, caches, job
queues. Keep `default` for everything else.

## Write in batches

A commit is the expensive part of a write. Group related writes into one transaction, and
bulk loads into transactions of about a thousand records:

```js
const rows = Array.from({ length: 2500 }, (_, n) => ({ n, kind: n % 3 === 0 ? "click" : "view" }));

for (let start = 0; start < rows.length; start += 1000) {
  db.transaction((tx) => {
    const put = tx.prepare("INSERT INTO events (doc) VALUES (?)");
    for (const row of rows.slice(start, start + 1000)) put.run([row]);
  });
}
db.query("SELECT COUNT(*) AS n FROM events");
// [ { n: 2500 } ]
```

- **Prepare statements you run often.** `prepare` parses the text once; each run only binds
  new values.
- **Keep write transactions short.** One write transaction runs at a time, so compute first
  and write last.
- **Several writers.** Writers waiting on the same handle get their turn in arrival order.
  In Default and Durable modes, the next writer can start while a previous commit waits for
  disk. Commits that overlap can share a sync. Holding an application lock through commit
  prevents those writers from sharing a sync.
- **Insert in id order when you can.** Generated ids (UUID and `ID INTEGER`) already arrive in
  order. A bulk load with ids in increasing order runs faster and leaves a smaller file than
  one in random order.

## Declare what you query

| You query by | Declare | Then these use it |
| --- | --- | --- |
| a record's id | nothing | `GET`, `WHERE id = ?`, `id IN (...)`, joins on an id, `ORDER BY id` with `LIMIT` |
| a field | `CREATE INDEX name ON collection(field)` | equality and range conditions, `LIKE 'prefix%'`, `ORDER BY field` with `LIMIT`, `COUNT(*)` with such a condition |
| several fields together | `CREATE INDEX name ON collection(a, b)` | conditions on `a`, or on `a` and `b`; `ORDER BY` on the leading fields |
| a reference to another record | `field REF collection` in the schema | conditions, joins and subqueries on the field, and `any(field, '=', ?)` on an array reference; no `CREATE INDEX` needed |
| words in text | `CREATE TEXT INDEX` | `match()` and `rank()` |
| similar spellings | `CREATE TEXT INDEX ... TRIGRAM` | `similar(field, ?) > c` |
| nearest vectors | `CREATE VECTOR INDEX`, with `LISTS` for large collections | `ORDER BY distance(...) LIMIT k` |

Joins and subqueries work on any field without an index. A join on a field without an index
may hold a quarter of `max_query_memory` (64 MB by default); past that it fails with
`DB_ERR_NO_INDEX` and names the field. Create an index on the joined field, or declare it as a
reference: the join then has no such bound, and a subquery tied to the outer row stays fast
([joins and indexes](relationships.md#joins-and-indexes)).

An index costs a little on every write to its collection. Create the ones your queries use,
and drop the ones they do not.

## Check a query

`EXPLAIN SELECT ...` returns how a statement would be answered, one row per step; an index the
statement takes is named in `detail`. `ANALYZE SELECT ...` runs it and adds the rows and the
time of each step. After a large import or deletion, run `ANALYZE;` so the choice between
indexes rests on current statistics.

```sql
PUT users:1 {"name":"M00001","city":"M-001"};         -- {"id":"1"}
PUT users:2 {"name":"A02","city":"T-001"};            -- {"id":"2"}
CREATE INDEX users_city ON users(city);               -- (no rows)

EXPLAIN SELECT name FROM users WHERE city = 'M-001';
-- {"depth":0,"operator":"Project","detail":"name","est_rows":1}
-- {"depth":1,"operator":"IndexScan","detail":"users_city (city = 'M-001')","est_rows":1}
```

## Read without holding things up

- **Readers never wait for writers**, and a read transaction sees one consistent snapshot.
- **End read transactions when you are done.** While one is open, space freed by later writes
  cannot be reused. In `fast` mode, the WAL also has to keep changes since the oldest
  snapshot. After readers move on, the database can reuse free pages. Closing the
  database leaves that space available for future writes. To return it to the
  filesystem, [compact the database](operations.md#reclaim-space).
- **Page by the last id** with `WHERE id > ? ORDER BY id LIMIT ?`: a page is found by its
  place, at the same cost at the end of a collection as at its start, for integer ids and
  text ids of any lengths. `OFFSET` steps over every record before the page.
  See [ordering and paging](query-language.md#select).
- **Run long reports off the main thread**: `queryAsync` in Node, `aquery` in Python,
  `QueryAsync` in .NET.

## Bound memory

`max_query_memory` (256 MB by default) controls query memory. `max_tx_memory`
(512 MB) controls dirty page buffers. Transaction bookkeeping, spill maps and
working buffers can take additional memory, especially for large batches. A query of any size reads its rows in constant
memory; an `ORDER BY`, `GROUP BY` or `DISTINCT` that does not fit continues on disk, in a
temporary file beside the database (slower: keep the limit above what your usual queries
sort or group). A write transaction on a file keeps an eighth of `max_tx_memory` (64 MB by
default) of the pages it changes in memory and writes the rest to disk before it commits (in
`default` and `durable` mode to their places in the database file, in `fast` mode to a
temporary file beside it, copied into the log at the commit), so its size is bounded by the
disk; in a `:memory:` database one past `max_tx_memory` fails with `DB_ERR_LIMIT` and changes
nothing. Lower them where many queries run at once on a small
machine; raise them for large one-off jobs. An `ORDER BY` over a large result is not refused
for its size. Python and C set them when opening the database ([limits](storage.md#limits)).

## Keep the file compact

Deleting records frees space inside the file for new data; the file itself does not shrink.
Write a compacted copy to shrink it ([operations](operations.md#reclaim-space)).

In `default` and `durable` mode a write keeps the old version of what it changes until it
commits, so a transaction that rewrites a large part of the database (an `UPDATE` of every
record) needs room for both versions: the first such rewrite can grow the file to about twice
its data, and later ones reuse that room. `fast` mode writes changes in place and needs no
second copy. The file grows ahead of need in steps; the unused part of the last step is given
back when the last handle on the file closes.
