# API reference

**edbe 0.1.10 (Alpha)**

Everything is in namespace `edbe`, in `edbe.hpp`. A call that fails throws `edbe::Error`
(`code`: the `DB_ERR_*` status; `what()`: the status name and the message). Examples show the
complete value a call returns: a row as the JSON of one object, `(void)` for a call that
returns nothing.

- [Database](#database)
- [Transaction](#transaction)
- [Statement](#statement)
- [Row and Reader](#row-and-reader)
- [Batches](#batches)
- [Labels and principals](#labels-and-principals)
- [Statistics and maintenance](#statistics-and-maintenance)
- Rows, readers and the rules of `get<T>`: [the C++ header](../../c-api.md#the-c-header)

## Database

| Call | Returns | Notes |
| --- | --- | --- |
| `Database(path = ":memory:", options = nullptr)` | | open; `options` is a `DB_Options` filled by `db_options_init` and then changed |
| `Database(path, mode)` | | open in `DB_MODE_DEFAULT`, `DB_MODE_DURABLE` or `DB_MODE_FAST` |
| `Database(path, encryption_key, mode = DB_MODE_DEFAULT)` | | open with the key of [encrypted fields](../../encryption.md) |
| `execute(sql)` | `void` | run a script, rows discarded |
| `query(sql)`, `query<T>(sql)`, `query(sql, fn)` | `std::vector<Row>`, `std::vector<T>`, a `std::vector` of what `fn` returns | the rows of the last statement that has any ([rows](../../c-api.md#the-c-header)) |
| `query_json(sql)` | `std::vector<std::string>` | each row as the JSON text of one object |
| `reader(sql)` | `Reader` | the rows one at a time |
| `get(key)`, `get<T>(key)` | `std::optional<Row>`, `std::optional<T>` | the record at `collection:id`; `std::nullopt` when there is none |
| `put(key, json)` | `void` | create or replace the record at `collection:id` |
| `insert(collection, json)` | `std::string` | insert with a generated id; the id as text (`"42"`, `"018f6e2a-..."`) |
| `erase(key)` | `void` | delete the record; `DB_ERR_NOT_FOUND` when there is none |
| `prepare(sql)` | `Statement` | parse once, run many times ([Statement](#statement)) |
| `begin(mode = DB_TX_WRITE)` | `Transaction` | `DB_TX_READ`: one snapshot, writes refused |
| `begin_as(label, principal, mode = DB_TX_WRITE)` | `Transaction` | a transaction under a label and principal of its own ([labels](#labels-and-principals)) |
| `transaction(fn, mode = DB_TX_WRITE)` | what `fn(Transaction&)` returns | begin, call `fn`, commit; rolled back when `fn` throws |
| `set_label(label)`, `set_principal(principal)` | `void` | what the handle runs under ([labels](#labels-and-principals)) |
| `label()`, `principal()` | `std::string` | the handle's label and principal, `""` when none |
| `stats()` | `DB_Stats` | the engine's counters ([statistics](#statistics-and-maintenance)) |
| `stats_reset()` | `void` | zero the counters |
| `index_seeks(index_name)` | `uint64_t` | the seeks one index has served |
| `check_integrity()` | `std::string` | the integrity report, JSON text |
| `checkpoint()` | `void` | `DB_MODE_FAST`: move the write-ahead log into the file |
| `compact(dest_path)` | `void` | write a compacted copy to a new file |
| `interrupt()` | `void` | cancel the statements running on the handle, from another thread; they throw `DB_ERR_INTERRUPTED` |
| `set_commit_hook(fn, deleted_docs = false)` | `void` | call `fn(txid, changes)` after every commit ([change sets](../../c-api.md#change-sets)) |
| `query_async(sql)`, `execute_async(sql)` | `std::future<std::vector<Row>>`, `std::future<void>` | the call on a thread of its own |
| `query_async(sql, done)` | `void` | `done(rows, error)` on a thread of its own; `error` is null on success |
| `Database::version()` | `const char*` | the engine's version, `"0.1.10"` |
| `handle()` | `DB*` | the C handle, for a call of the [C API](../../c-api.md) the header does not wrap |

```cpp
edbe::Database db("app.edbe");
db.put("users:a02", R"({"name":"A02"})");                    // (void)
db.transaction([](edbe::Transaction& tx) {
    tx.execute(R"(PUT users:b2 {"name":"B2"};)");
    return tx.query<int64_t>("SELECT COUNT(*) FROM users")[0];
});                                                           // 2
db.erase("users:b2");                                         // (void)
db.erase("users:b2");
// throws edbe::Error: DB_ERR_NOT_FOUND: no record users:b2
```

## Transaction

A transaction is rolled back when it is destroyed without `commit()`. Its statements and
readers are destroyed before it ends.

| Call | Returns | Notes |
| --- | --- | --- |
| `execute(sql)` | `void` | run a script inside the transaction |
| `query(sql)`, `query<T>(sql)`, `query(sql, fn)`, `query_json(sql)`, `reader(sql)` | as on a `Database` | its own writes are among the rows |
| `insert(collection, json)` | `std::string` | the generated id as text |
| `prepare(sql)` | `Statement` | a statement that runs inside the transaction |
| `set_label(label)`, `set_principal(principal)` | `void` | for this transaction only ([labels](#labels-and-principals)) |
| `interrupt()` | `void` | cancel the statement running in this transaction, from another thread |
| `commit()`, `rollback()` | `void` | end it |

## Statement

A statement binds its arguments to the `?` placeholders in order: `nullptr`, `bool`, integers,
`double`, text, `edbe::Bytes`, and `edbe::Json{text}` for a document. Prepared on a
`Database` each run is its own transaction; prepared on a `Transaction` it runs inside it and
is destroyed before the transaction ends.

| Call | Returns | Notes |
| --- | --- | --- |
| `run(args...)` | `void` | one run, rows discarded |
| `all(args...)`, `all<T>(args...)` | `std::vector<Row>`, `std::vector<T>` | the rows of one run |
| `get(args...)`, `get<T>(args...)` | `std::optional<Row>`, `std::optional<T>` | the first row; `std::nullopt` when there is none |
| `map(fn, args...)` | a `std::vector` of what `fn` returns | each row through `fn(const Row&)` or `fn(Reader&)` |
| `all_json(args...)` | `std::vector<std::string>` | each row as the JSON text of one object |
| `reader(args...)` | `Reader` | the rows one at a time |
| `bind(index, value)` | `Statement&` | bind one value by its 1-based index, for a `run()` without arguments |
| `run_values(values, columns)`, `run_values(values, rows, columns)` | `uint64_t` | a batch of typed values; the count of what the runs wrote ([batches](#batches)) |
| `run_many(params_json)` | `std::string` | a batch from JSON; the rows of every run as the text of one JSON array ([batches](#batches)) |
| `set_label(label)`, `set_principal(principal)` | `void` | what this statement runs as ([labels](#labels-and-principals)) |
| `finalize()` | `void` | release it before it is destroyed |

## Row and Reader

- [`Row` members and conversions](../../c-api.md#owned-rows) cover indexing,
  `get<T>`, `size`, `columns`, `has`, `is_null` and `to_json`. Test `has(name)`
  to distinguish a missing field from a present null.
- [`Reader` members and lifetimes](../../c-api.md#forward-only-readers) cover
  `next`, `close`, `name`, `size`, `value`, `is_null`, `get<T>`, `row`, `as<T>`
  and `to_json`. A `std::string_view` or `DB_Value` borrows the current row.
  Copy it before moving the cursor or closing the reader.
- `all<T>()`, `map(fn)` and `all_json()` call `next()` first. If you have already
  stepped to a row, consume that row separately. In `map`, return owned values
  from `fn(Reader&)` or `fn(const Row&)`.

## Batches

A batch runs one statement for many rows of values in one call. Prepared on a `Database`, a
batch that writes is **one transaction, committed once**: a run that fails throws, and
nothing of the batch is kept. Prepared on a `Transaction`, the runs before the failing one
stay in that transaction, to be committed or rolled back with it.

### run_values(values, columns)

The batch for a caller that needs no rows back. `values` holds the rows one after another,
`columns` values each (at most one per placeholder), as the engine's `DB_Value`
(`{data, length, type}`): the engine reads each value where it lies, with no JSON of the
batch. It returns how many records the runs wrote: one for each `INSERT`, `PUT` and `DELETE`
by key, what an `UPDATE` or `DELETE FROM` affected. `run_values(values, rows, columns)` takes
a pointer and the number of rows instead of a vector.

```cpp
edbe::Database db;
db.execute("CREATE COLLECTION things ID INTEGER (kind TEXT UNIQUE);");            // (void)
edbe::Statement put = db.prepare("INSERT INTO things (id, kind, hp) VALUES (?, ?, ?)");
int64_t ids[] = {1, 2, 3, 4};
double hp[] = {10.5, 2.0};
std::vector<DB_Value> rows = {
    {&ids[0], 8, DB_TYPE_INT64}, {"door", 4, DB_TYPE_STRING}, {&hp[0], 8, DB_TYPE_FLOAT64},
    {&ids[1], 8, DB_TYPE_INT64}, {"key", 3, DB_TYPE_STRING}, {nullptr, 0, DB_TYPE_NULL},
};
put.run_values(rows, 3);                                // 2

std::vector<DB_Value> more = {
    {&ids[2], 8, DB_TYPE_INT64}, {"rope", 4, DB_TYPE_STRING}, {&hp[1], 8, DB_TYPE_FLOAT64},
    {&ids[3], 8, DB_TYPE_INT64}, {"door", 4, DB_TYPE_STRING}, {&hp[1], 8, DB_TYPE_FLOAT64},
};
put.run_values(more, 3);                                // the second run fails: things:3 is not kept either
// throws edbe::Error: DB_ERR_CONFLICT: unique index violation: things_kind_key
db.query("SELECT * FROM things ORDER BY id");
// [ {"id":1,"hp":10.5,"kind":"door"}, {"id":2,"kind":"key"} ]

put.run_values(std::vector<DB_Value>(rows.begin(), rows.begin() + 4), 3);
// throws edbe::Error: DB_ERR_INVALID_ARG: run_values: 4 values are not whole rows of 3
put.run_values(std::vector<DB_Value>{}, 3);             // 0
```

A field given a `DB_TYPE_NULL` value is left out of the record, as `things:2` has no `hp`.

### run_many(params_json)

The batch that returns rows, which is how a batch of inserts gets its generated ids back.
`params_json` is the text of a JSON array of arrays, one array of values per run: a number,
text, `true`, `false` and `null` are bound as they are, an object or an array as a document.
Each list holds one value per placeholder. It returns the rows of every run, in order, as
the text of one JSON array; `"[]"` when no run has a row.

```cpp
edbe::Statement add = db.prepare("INSERT INTO things (kind) VALUES (?)");
add.run_many(R"([["rope"],["lamp"]])");                 // "[{\"id\":3},{\"id\":4}]"
add.run_many("[]");                                     // "[]"

add.run_many(R"([["sign"],["door"]])");                 // the second run fails: "sign" is not kept either
// throws edbe::Error: DB_ERR_CONFLICT: unique index violation: things_kind_key
add.run_many(R"([["sign"],[]])");
// throws edbe::Error: DB_ERR_INVALID_ARG: parameter list 2 is not an array of the statement's 1 values
add.run_many("sign");
// throws edbe::Error: DB_ERR_INVALID_ARG: the parameter lists are not JSON
db.query<std::string>("SELECT kind FROM things ORDER BY id");
// [ "door", "key", "rope", "lamp" ]

db.prepare("SELECT id, kind FROM things WHERE kind = ?").run_many(R"([["key"],["none"],["door"]])");
// "[{\"id\":2,\"kind\":\"key\"},{\"id\":1,\"kind\":\"door\"}]"
db.prepare("UPDATE things SET hp = ? WHERE kind = ?").run_many(R"([[5,"key"],[6,"none"]])");
// "[{\"affected\":1},{\"affected\":0}]"
db.prepare("PUT ? ?").run_many(R"([["notes:a",{"text":"hi","tags":["x"]}],["notes:b",{"text":"yo"}]])");
// "[{\"id\":\"a\"},{\"id\":\"b\"}]"
db.query("SELECT * FROM notes ORDER BY id");
// [ {"id":"a","tags":["x"],"text":"hi"}, {"id":"b","text":"yo"} ]
```

In a transaction the runs before a failing one stay in it:

```cpp
edbe::Transaction tx = db.begin();
{
    edbe::Statement in = tx.prepare("INSERT INTO things (kind) VALUES (?)");
    in.run_many(R"([["sign"],["door"]])");
    // throws edbe::Error: DB_ERR_CONFLICT: unique index violation: things_kind_key
    tx.query<std::string>("SELECT kind FROM things ORDER BY id");
    // [ "door", "key", "rope", "lamp", "sign" ]
}
tx.rollback();                                          // (void)
db.query<std::string>("SELECT kind FROM things ORDER BY id");
// [ "door", "key", "rope", "lamp" ]
```

## Labels and principals

A label names a role that grants give privileges to, and a principal is the record of the
user a call acts for, which row-level policies read as `@principal`
([permissions](../../permissions.md)). A handle without a label has full access. Setting
either is a call of the host, always permitted; a statement cannot set them under a label.
Both are UTF-8 text.

| Call | Applies to |
| --- | --- |
| `db.set_label(label)`, `db.set_principal(principal)` | every later statement and transaction on the handle, on every thread; `nullptr` or `""` clears it |
| `db.label()`, `db.principal()` | the handle's own, `""` when none |
| `db.begin_as(label, principal, mode = DB_TX_WRITE)` | the transaction it returns; `nullptr` keeps the handle's, `""` is none |
| `tx.set_label(label)`, `tx.set_principal(principal)` | that transaction from then on; `nullptr` or `""` is none, whatever the handle's |
| `stmt.set_label(label)`, `stmt.set_principal(principal)` | the runs of that statement and the reading of their rows; `""` is none, `nullptr` its transaction's or handle's again |

```cpp
edbe::Database db;
db.execute("CREATE COLLECTION notes ID INTEGER;");                                              // (void)
db.execute(R"(PUT notes:1 {"owner":"a01","text":"plan"}; PUT notes:2 {"owner":"b2","text":"list"};)");   // (void)
db.execute("GRANT SELECT, INSERT ON notes TO app WHERE owner = @principal.id;");               // (void)
db.label();                                             // ""
db.principal();                                         // ""

db.set_label("app");                                    // (void)
db.set_principal("users:a01");                          // (void)
db.label();                                             // "app"
db.principal();                                         // "users:a01"
db.query("SELECT id, text FROM notes ORDER BY id");     // [ {"id":1,"text":"plan"} ]
db.query(R"(PUT notes {"owner":"a01","text":"more"};)");   // [ {"id":3} ]
db.execute(R"(PUT notes {"owner":"b2","text":"not mine"};)");
// throws edbe::Error: DB_ERR_DENIED: row-level policy denies insert into notes
db.execute("DELETE notes:1;");
// throws edbe::Error: DB_ERR_DENIED: label 'app' may not delete from notes
db.execute("SET LABEL admin;");
// throws edbe::Error: DB_ERR_DENIED: SET LABEL / SET PRINCIPAL is not allowed under a label
db.set_label("\xff");
// throws edbe::Error: DB_ERR_INVALID_ARG: a label or principal must be valid UTF-8
```

A transaction begins as the handle is and may be set apart; the handle's own stay as they
are:

```cpp
edbe::Transaction tx = db.begin(DB_TX_READ);
tx.set_principal("users:b2");                           // (void)
tx.query("SELECT id, text FROM notes ORDER BY id");     // [ {"id":2,"text":"list"} ]
tx.set_label("");                                       // (void): no label, the system
tx.query("SELECT id, text FROM notes ORDER BY id");
// [ {"id":1,"text":"plan"}, {"id":2,"text":"list"}, {"id":3,"text":"more"} ]
tx.set_label("reports");                                // (void)
tx.query("SELECT id FROM notes");
// throws edbe::Error: DB_ERR_DENIED: label 'reports' may not select from notes
tx.rollback();                                          // (void)
db.label();                                             // "app"

db.set_label(nullptr);                                  // (void)
db.set_principal(nullptr);                              // (void)
db.label();                                             // ""
db.query("SELECT id, text FROM notes ORDER BY id");
// [ {"id":1,"text":"plan"}, {"id":2,"text":"list"}, {"id":3,"text":"more"} ]
```

A server that handles many users on one handle leaves the handle without a label and begins
each request's transaction with `begin_as`, one call for what `begin`, `set_label` and
`set_principal` do. Transactions of different users may run at the same time on different
threads; none sees another's label or principal.

```cpp
edbe::Transaction as_bo = db.begin_as("app", "users:b2");
as_bo.query("SELECT id, text FROM notes ORDER BY id");     // [ {"id":2,"text":"list"} ]
as_bo.query(R"(PUT notes {"owner":"b2","text":"mine"};)");   // [ {"id":4} ]
as_bo.commit();                                         // (void)
db.label();                                             // ""
```

A statement's own label and principal let a host read as the system inside a user's
transaction and leave the transaction's own as they are:

```cpp
db.set_label("app");                                    // (void)
db.set_principal("users:a01");                          // (void)
edbe::Statement count = db.prepare("SELECT COUNT(*) FROM notes");
count.get<int64_t>();                                   // 2: a01's notes
count.set_label("");                                    // (void)
count.get<int64_t>();                                   // 4: as the system
count.set_label(nullptr);                               // (void): the handle's label again
count.set_principal("users:b2");                        // (void)
count.get<int64_t>();                                   // 2: b2's notes
```

## Statistics and maintenance

### stats(), stats_reset(), index_seeks(index_name)

`stats()` returns the engine's `DB_Stats`. Its counters count from the open or the last
`stats_reset()`; the last five fields say what is so now.

| Field | Counts |
| --- | --- |
| `page_reads`, `page_writes` | pages read and written |
| `collection_scans`, `index_seeks` | scans of a whole collection, and seeks into any index |
| `queries`, `query_ns_total` | statements run (each run of a batch is one), and their time in nanoseconds |
| `tx_commits`, `tx_rollbacks`, `tx_ns_total` | write transactions committed and rolled back, and their time in nanoseconds |
| `pages_reclaimed` | free pages used again |
| `pages_free`, `file_bytes` | free pages in the file and the file's size, now |
| `active_readers`, `oldest_snapshot_tx` | open snapshots now, and the commit the oldest one reads at (0 when there is none) |

`index_seeks(index_name)` is the number of seeks one index has served since the database was
opened or the last `stats_reset()`, 0 for a name no index has: an index that stays at 0 under the application's queries
is not used.

```cpp
edbe::Database db("app.edbe");
db.execute("CREATE COLLECTION items ID INTEGER; CREATE INDEX items_n ON items(n);");   // (void)
std::vector<int64_t> n(1000);
std::vector<DB_Value> values;
for (int i = 0; i < 1000; i++) { n[i] = i; values.push_back({&n[i], 8, DB_TYPE_INT64}); }
db.prepare("INSERT INTO items (n) VALUES (?)").run_values(values, 1);                  // 1000
db.execute("DELETE FROM items WHERE n >= 10;");                                        // (void)

db.stats_reset();                                                    // (void)
db.query<int64_t>("SELECT id FROM items WHERE n = 7");               // [ 8 ]: through the index
db.query<int64_t>("SELECT COUNT(*) FROM items WHERE n + 0 = 7");     // [ 1 ]: a scan
DB_Stats s = db.stats();
// s.page_reads 9, s.page_writes 0, s.collection_scans 1, s.index_seeks 1,
// s.queries 2, s.query_ns_total 8129 (the time: it differs on every run),
// s.tx_commits 0, s.tx_rollbacks 0, s.tx_ns_total 0, s.pages_reclaimed 0,
// s.pages_free 15, s.file_bytes 90112, s.active_readers 0, s.oldest_snapshot_tx 0
db.index_seeks("items_n");                                           // 2: the DELETE's and the SELECT's
db.index_seeks("no_such_index");                                     // 0

edbe::Transaction reader = db.begin(DB_TX_READ);
db.stats().active_readers;                                           // 1
db.stats().oldest_snapshot_tx;                                       // 4
reader.rollback();                                                   // (void)
```

### check_integrity()

Verifies the whole file and returns the report as JSON text; `problems` lists what it found.

```cpp
db.check_integrity();
// "{\"pages\":4,\"leaves\":3,\"entries\":25,\"depth\":2,\"overflow_values\":0,\"index_entries\":10,\"problems\":[]}"
```

### compact(dest_path)

Writes a copy of the database without its unused space to a new file, as the database is at
that moment. The database stays open and unchanged, and writers keep working while the copy
is made. The copy is an ordinary database file with no write-ahead log: it opens in the mode
it is opened with. It is the simplest [backup](../../operations.md#back-up), and how a file
that has grown is shrunk.

```cpp
db.compact("backups/app-2026-11-05.edbe");                           // (void)
db.compact("no/such/folder/app.edbe");
// throws edbe::Error: DB_ERR_IO

edbe::Database copy("backups/app-2026-11-05.edbe");
copy.query<int64_t>("SELECT COUNT(*) FROM items");                   // [ 10 ]
copy.stats().file_bytes;                                             // 12288
db.stats().file_bytes;                                               // 90112
```

### checkpoint()

In `DB_MODE_FAST` commits go to the write-ahead log `<path>.wal` and reach the file at
checkpoints, which the engine runs by itself. `checkpoint()` runs one now: every logged page
is written into the file and the log emptied, once no reader holds a snapshot. In the other
modes there is nothing to do.

```cpp
edbe::Database fast("app.edbe", DB_MODE_FAST);
fast.put("users:a02", R"({"name":"A02"})");                          // (void)
fast.checkpoint();                                                   // (void)
```
