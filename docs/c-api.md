# C API reference

**edbe 0.1.10 (Alpha)**

[Best practices · Import numeric samples in one call](sdk/c/best-practices.md)

The [native archive](https://github.com/naviko/edbe-releases/releases/tag/v0.1.10)
for your platform contains `edbe.h`, the stable ABI (1.13) used by every binding.
Link `libedbe.a` statically or `libedbe.so` / `libedbe.dylib` dynamically.

Conventions:

- Every call returns `DB_Status`: `DB_OK` (0), `DB_ROW` (1), `DB_DONE` (2), or a negative
  error. `db_status_str(s)` names it.
- `db_errmsg(db)` is the last message on the handle and `db_errpos(db)` the byte offset of a
  syntax error, or of the start of the statement of a script that failed (or -1). The handle's message is written by every thread: a host running
  transactions concurrently on one handle reads `db_tx_errmsg(tx)` / `db_tx_errpos(tx)`
  instead, the last error raised by a call on that transaction or on one of its statements or
  results, valid until the transaction ends (the message of a failed `db_commit` is on the
  handle only). A call that fails without a message of its own leaves `""` (and -1), never an
  earlier call's message; a call that succeeds leaves the message as it was. Read it right
  after the failure.
- Text is UTF-8: a statement that is not fails with `DB_ERR_SYNTAX`; a record key being
  written, a `DB_TYPE_STRING` / `DB_TYPE_KEY` value, a label, a principal or a document holding
  text that is not fails with `DB_ERR_INVALID_ARG`. Arbitrary bytes are `DB_TYPE_BYTES`.
- A `DB_TYPE_FLOAT64` value that is NaN or an infinity is read as `NULL` (JSON, which every
  row is written as, has neither).
- Strings and blobs go in as `DB_Slice { const void *data; size_t length; }` (no terminator
  needed) or as `const char *` where the header says so. Values come out as
  `DB_Value { data, length, type }`.
- The engine owns returned pointers and slices. The header documents each lifetime.
  Copy a value with `db_value_copy` if you need it longer and release the copy with
  `db_value_free`.
- `db_get`, `db_insert`, `db_value_to_json` and `db_check` share one output buffer per calling thread.
  Copy the result before that thread calls any of the four again on any handle or exits.
  The engine frees the buffer automatically at thread exit.
- A `DB` handle may be used from several threads at once, each with its own transactions. A
  `DB_Tx`, `DB_Stmt` or `DB_Result` is used by one thread at a time, and it does not matter
  which: each call may come from another thread than the one before, so a host whose tasks move
  between threads (the BEAM's schedulers, goroutines, a thread pool) needs no thread of its own
  per transaction. Two threads in one of them at the same time is undefined: a host that
  cannot rule it out guards each with a lock. What a call hands back "until the calling
  thread's next call" is copied before the caller can move. (Before ABI 1.10 a transaction
  had to stay on the thread that began it.) The job pool (`db_submit`) is the other way to use
  several threads.

## Statuses

| Status | Value | Meaning |
| --- | --- | --- |
| `DB_ERR_NOT_FOUND` | -1 | record, field, index or journal position absent |
| `DB_ERR_EXISTS` | -2 | insert on an existing key, create of an existing collection or index |
| `DB_ERR_INVALID_ARG` | -3 | bad argument, malformed address, wrong id kind, a `DB_TYPE_JSON` value that is not JSON, a text value or document that is not UTF-8, the key of a record being written that is not UTF-8, an encoded document that is not one well-formed value, a `page_size` that is not a power of two from 512 to 32768, a value subquery that returned more than one row, a `SUM` of integers past 64 bits |
| `DB_ERR_SYNTAX` | -4 | the statement did not parse (`db_errpos`), is not UTF-8, has more than 999 parameters, nests an expression more than 1,000 levels deep or deeper than the calling thread's stack has room for, joins more than 64 sources in one query, reads more than 256 in all, or nests queries more than 64 deep |
| `DB_ERR_SCHEMA` | -5 | a statement names something the schema does not have, such as a collection that does not exist |
| `DB_ERR_NO_INDEX` | -6 | a join on a field without an index, over a collection too large for a quarter of `max_query_memory`; the message names the field to index |
| `DB_ERR_CONFLICT` | -7 | unique index violation; journal entry out of order |
| `DB_ERR_BUSY` | -8 | writer lock not obtained within `busy_timeout_ms`; more than `max_snapshots` open read transactions; on a replica, a local reader is still using what the entry replaces (retry) |
| `DB_ERR_READONLY` | -9 | write on a read transaction, a read-only handle or a replica |
| `DB_ERR_IO` | -10 | the file cannot be created, read or written |
| `DB_ERR_CORRUPT` | -11 | the file or a journal entry fails its checks; `db_check` found problems |
| `DB_ERR_VERSION` | -12 | the database format or index encoding is unsupported |
| `DB_ERR_NOMEM` | -13 | allocation failure |
| `DB_ERR_LIMIT` | -14 | a limit hit: document size, a value nested in more than 128 arrays or objects, query or transaction memory, statement length, more than 999 parameters given to `db_submit`, exhausted INTEGER counter, a cascading delete past 64 levels or a million records |
| `DB_ERR_TX_STATE` | -15 | call not valid in the transaction's state |
| `DB_ERR_INTERRUPTED` | -16 | cancelled by `db_interrupt`, `db_tx_interrupt` or `db_cancel` |
| `DB_ERR_DENIED` | -17 | permission or policy refused it |
| `DB_ERR_CONSTRAINT` | -18 | a declared field rule refused the document (type, NOT NULL, CHECK, STRICT); a reference names a record that does not exist; a delete or `DROP COLLECTION` that a reference holds back; an ALTER that existing records break |
| `DB_ERR_INTERNAL` | -99 | engine bug; please report |

The limits behind these statuses, with their values, are listed in
[storage](storage.md#limits) and the [query language reference](query-language.md#limits).

## Value types

`DB_Value.type` holds a `DB_Type`, one of `DB_TYPE_NULL`, `DB_TYPE_BOOL` (`uint8_t`), `DB_TYPE_INT64`,
`DB_TYPE_UINT64` (an integer past the signed 64-bit range), `DB_TYPE_FLOAT64`,
`DB_TYPE_STRING`, `DB_TYPE_BYTES`, `DB_TYPE_JSON` (a document or nested value, readable with
`db_json_get` or `db_value_to_json`; JSON text when passed in) and `DB_TYPE_KEY` (a record
address as text, `"users:1"`). The `id` column of results is the record's own id:
`DB_TYPE_STRING`, or `DB_TYPE_INT64` in an `ID INTEGER` collection.

## Lifecycle

| Function | Purpose |
| --- | --- |
| `db_options_init(DB_Options *o)` | fill the defaults below (`struct_size` is set for you) |
| `db_open(path, options, &db)` | open or create; `NULL` or `":memory:"` for in-memory; `options` may be `NULL` for the defaults. A failed open returns no handle: `db_errmsg(NULL)` says why, and the `log` callback, when set, receives the same message |
| `db_close(db)` | stop the pool, release the file and free the handle. Returns `DB_ERR_BUSY` and keeps the handle usable while a transaction, result or prepared statement is open. End transactions, free results and finalize statements before retrying |
| `db_abi_version()` | `major << 16 \| minor` (`0x1000D`) |
| `db_version()` | the engine version string, `"0.1.10"` (`EDBE_VERSION` in the matching header) |
| `db_errmsg(db)`, `db_errpos(db)`, `db_status_str(s)` | diagnostics on the handle |
| `db_errmsg(NULL)` | why the calling thread's last `db_open` failed, for example `cannot create /x/y.edbe: No such file or directory`; empty after an open that succeeded |
| `db_tx_errmsg(tx)`, `db_tx_errpos(tx)` | the last error raised by a call on this transaction (or on its statements and results) |
| `db_interrupt(db)` | cancel the statements running on the handle, in every transaction |
| `db_tx_interrupt(tx)` | cancel the statement running in this transaction only |
| `db_stats(db, &stats)`, `db_stats_reset(db)` | usage counters for monitoring, `DB_Stats`: `page_reads`, `page_writes`, `collection_scans`, `index_seeks`, `queries`, `query_ns_total`, `tx_commits`, `tx_rollbacks`, `tx_ns_total`, `pages_reclaimed`, `pages_free`, `file_bytes`, `active_readers`, `oldest_snapshot_tx` |
| `db_index_seeks(db, name)` | how often the named index was used since open or the last reset |

### Options

| `DB_Options` field | Default | Meaning |
| --- | --- | --- |
| `struct_size` | `sizeof(DB_Options)` | set by `db_options_init` |
| `page_size` | 4096 (0 also means 4096) | page size of a new file: a power of two from 512 to 32768, else `DB_ERR_INVALID_ARG`; an existing file keeps its own |
| `mode` (`DB_Mode`) | `DB_MODE_DEFAULT` | `DB_MODE_DEFAULT`: a commit survives a crash of the process or the OS, on Linux also a power loss. `DB_MODE_DURABLE`: also a power loss on macOS; on Linux the same as `DB_MODE_DEFAULT`. `DB_MODE_FAST`: survives a crash of the process; a crash of the OS or a power loss may drop the most recent commits, never the file; much cheaper for many small commits. `DB_MODE_CUSTOM`: `durability` and `wal` as given, for testing. See [storage](storage.md#durability-modes) |
| `durability` (`DB_Durability`), `wal` | `DB_DURABILITY_FSYNC`, 0 | read only with `DB_MODE_CUSTOM`: `DB_DURABILITY_FULL`, `DB_DURABILITY_FSYNC`, `DB_DURABILITY_RELAXED` or `DB_DURABILITY_NONE`, and whether commits go through `<path>.wal` |
| `wal_checkpoint_bytes` | 16 MB (0 also means 16 MB) | `DB_MODE_FAST`: how large `<path>.wal` grows before its commits are moved into the main file |
| `encryption_key`, `encryption_key_len` | `NULL`, 0 (none) | the key `encrypt()`, `decrypt()` and `ENCRYPTED` fields use: any bytes, at most 4096. `db_open` reads it and keeps no pointer to it (see [encryption](encryption.md)) |
| `read_only` | 0 | refuse every write with `DB_ERR_READONLY` |
| `create_if_missing` | 1 | create the file when it does not exist |
| `exclusive` | 0 | refuse other processes the file; required for `journal` |
| `busy_timeout_ms` | 5000 | how long a write waits for the writer slot before `DB_ERR_BUSY`; 0 fails at once |
| `max_document_bytes` | 16 MB | the largest document; past it `DB_ERR_LIMIT` |
| `max_query_memory` | 256 MB | the memory one query may hold; past it a sort, `GROUP BY` and `DISTINCT` continue on disk, a query in `JOIN` is `DB_ERR_LIMIT` |
| `max_tx_memory` | 512 MB | the memory one write transaction may hold. A file-backed database: past an eighth of it the transaction's changed pages are written to disk before the commit, and nothing is refused (in `DB_MODE_FAST` a commit holds at most 4 GB of pages); `:memory:`: past it `DB_ERR_LIMIT` |
| `max_traversal_depth` | 16 | the most hops a traversal follows |
| `max_snapshots` | 1024 | read transactions open at once on the handle; one more is `DB_ERR_BUSY` |
| `alloc`, `free`, `alloc_ctx` | `NULL` | a host allocator for the handle's memory |
| `log`, `log_ctx` | `NULL` | `log(ctx, level, msg)` receives the engine's messages |
| `journal` | 0 | record every commit in `<path>.journal` ([below](#commit-journal-and-replication)); a file database opened with `exclusive` |
| `replica` | 0 | the file changes only through `db_journal_apply`; write transactions fail with `DB_ERR_READONLY` |
| `reserved0`, `reserved1` | 0 | must be 0 |

A zero `max_*` field means its default.

## Permissions

| Function | Purpose |
| --- | --- |
| `db_set_label(db, label)` / `db_get_label(db)` | restrict the handle to a `GRANT` label; `NULL` or `""` clears |
| `db_tx_set_label(tx, label)` | override for one transaction |
| `db_set_principal(db, key)` / `db_get_principal(db)` / `db_tx_set_principal(tx, key)` | the acting end user, `@principal` in policies; `NULL` or `""` clears |

See [permissions](permissions.md).

## Key-value (one implicit transaction each)

| Function | Purpose |
| --- | --- |
| `db_get(db, key, &value)` | the document in the thread's output buffer, or `DB_ERR_NOT_FOUND` when absent |
| `db_put(db, key, value)` | create or replace; `value` is JSON text, an encoded document (`DB_TYPE_JSON` data from the engine) or raw bytes: text that does not parse as JSON is stored as bytes |
| `db_delete(db, key)` | remove with its edges; `DB_ERR_NOT_FOUND` (`no record users:9`) when absent |
| `db_insert(db, collection, value, &key)` | insert under a generated id. `key` receives the id as text (`"018f..."`, `"42"`) in the thread's output buffer. The address is `collection:id`. An `ID STRING` collection returns `DB_ERR_INVALID_ARG` |

## Queries

| Function | Purpose |
| --- | --- |
| `db_execute(db, sql)` | run a script, discard rows |
| `db_query(db, sql, &result)` | run a script, return the last row-producing statement's result; free it with `db_result_free`. A read statement keeps its snapshot open until its last row has been read (`DB_DONE`) or the result is freed; a `PUT`, `INSERT`, `UPDATE` or `DELETE FROM` commits before returning. An `UPDATE` or `DELETE FROM` returns one row, `{"affected": n}`: the number of records it changed |

### Prepared statements

| Function | Purpose |
| --- | --- |
| `db_prepare(db, sql, &stmt)` / `db_tx_prepare(tx, sql, &stmt)` | parse once |
| `db_bind(stmt, index, &value)` / `db_bind_name(stmt, name, &value)` | bind `?` (1-based) or `:name` |
| `db_step(stmt)` | `DB_ROW` with a row available, `DB_DONE` when finished, or an error. An `UPDATE` or `DELETE FROM` gives `DB_ROW` once, with its `{"affected": n}` row, then `DB_DONE`; outside a transaction the first step commits the write. Outside a transaction a read holds its snapshot, and with it the pages later commits replace, until `DB_DONE` or a reset: reset a statement you stop reading early |
| `db_column(stmt, col, &value)` | a column of the current row |
| `db_stmt_result(stmt)` | the live `DB_Result` after `db_step` (for `db_result_row_json`); may be `NULL` |
| `db_stmt_rows_json(stmt, &json)` | run to the end and return every row as one JSON array (`[]` for none), valid until reset or finalize |
| `db_stmt_run(stmt, values, count, &json)` | one run in one call: reset, bind `count` values in order from the first placeholder, run to the end and return every row as one JSON array, valid until the statement's next call |
| `db_stmt_row(stmt, step, values, names, room, &count)` | a row in one call (ABI 1.12), for a caller that pays for each call into the engine: with `step` not 0 the statement is stepped first, and that status returned when it is not `DB_ROW`. `count` (may be `NULL`) is the row's column count. When the row has at most `room` columns, `values[i]` and `names[i]` (either array may be `NULL`) are column `i` as `db_result_value` and `db_result_column_name` give them, valid as long as the row is; with more columns nothing is written: make room and call again with `step` 0 |
| `db_stmt_run_many(stmt, params_json, &json)` | run the statement once for each list of values in `params_json`, a JSON array of arrays such as `[[1,{"name":"A03"}],[2,{"name":"B03"}]]` (an object or an array is bound as a document), and return the rows of every run as one JSON array, valid until the statement's next call. A batch that writes, on a statement prepared on the handle, is one transaction, committed once (since ABI 1.12): a run that fails ends the call with its error and nothing of the batch is kept. On a statement of a transaction, or under the handle's `BEGIN`, the runs before the failing one stay in that transaction. The statement is left as after `db_stmt_reset`, with no value bound, however the call ends |
| `db_stmt_run_values(stmt, values, row_count, column_count, &affected)` | the batch for a caller that reads no rows (ABI 1.11): run the statement once for each of `row_count` rows of `column_count` values, `values[row * column_count + column]`, bound in order from the first placeholder, each of `db_bind`'s types as it is (a `DB_TYPE_BYTES` value is stored as those bytes). No JSON is written or parsed and no rows are built. `affected` (may be `NULL`) is the records the runs wrote: one for an `INSERT`, a `PUT` or a `DELETE` by key, the count of an `UPDATE` or `DELETE FROM`. The batch is one transaction as `db_stmt_run_many`'s is: a run that fails ends the call with its error, nothing of the batch is kept and `affected` is 0; on a statement of a transaction, or under the handle's `BEGIN`, the runs before the failing one stay in it and `affected` is their count. The statement is left as after `db_stmt_reset`, with no value bound, however the call ends, refused for its arguments included |
| `db_stmt_batch_begin(stmt)`, `db_stmt_batch_end(stmt, keep)` | a batch the caller runs a piece at a time (ABI 1.12): values no batch call carries with rows returned, or more runs than one call is given. Between the two calls every run of the statement (`db_step`, `db_stmt_run`, a batch call) is part of one transaction, where one batch call's runs would be: a statement that writes, prepared on a handle with no `BEGIN` open; elsewhere the two calls change nothing. `db_stmt_batch_end` resets the statement and commits, or with `keep` 0 rolls back. A statement finalized inside a batch keeps nothing of it |
| `db_stmt_reset(stmt)` | release the previous bindings and result for another run. The statement still needs `db_stmt_finalize` before closing the database |
| `db_stmt_finalize(stmt)` | free |
| `db_stmt_set_label(stmt, label)` / `db_stmt_set_principal(stmt, principal)` | the label / principal the statement runs and reads its rows as: `""` none (the system), `NULL` its transaction's or handle's again. The transaction's own are left as they are (ABI 1.9) |

A placeholder left unbound when the statement runs is `NULL`. A statement from
`db_tx_prepare` belongs to its transaction: finalize it before `db_commit` / `db_rollback`.

### Results

| Function | Purpose |
| --- | --- |
| `db_result_next(r)` | advance: `DB_ROW` or `DB_DONE` |
| `db_result_column_count(r)`, `db_result_column_name(r, col)` | shape of the current row (or the fixed columns before the first row) |
| `db_result_value(r, col, &value)` | a column, read where the row holds it (nothing is copied or allocated for a number, a string or bytes); valid until the next `next`/`free`, or the next write in the same transaction |
| `db_result_row_json(r, &json)` | the row as a JSON object |
| `db_result_rows_json(r, max_rows, &json)` | the next rows, at most `max_rows`, as one JSON array, valid until the next call on the result: `DB_ROW` with at least one row, `DB_DONE` with `[]` at the end. Inside a transaction that may write it returns one row per call |
| `db_result_free(r)` | free; ends an implicit read transaction |

### Values

| Function | Purpose |
| --- | --- |
| `db_value_copy(&src, &owned)` / `db_value_free(&owned)` | keep a value past its validity window |
| `db_value_to_json(db, &v, &text)` | any value as JSON text in the thread's output buffer |
| `db_json_get(&doc, "a.b[0]", &out)` | a nested field of a `DB_TYPE_JSON` value, as a `DB_TYPE_JSON` value, without decoding the rest; `DB_ERR_NOT_FOUND` when absent |

## Transactions

Choose a `DB_Tx_Mode` at begin. Use `DB_TX_READ` for a snapshot or `DB_TX_WRITE` for a unit of work that can change records.

| Function | Purpose |
| --- | --- |
| `db_begin(db, DB_TX_READ \| DB_TX_WRITE, &tx)` | start; a write transaction takes the single writer slot (waits `busy_timeout_ms`) |
| `db_begin_as(db, mode, label, principal, &tx)` | `db_begin` with the transaction's label and principal set (`NULL` keeps the handle's), in one call |
| `db_tx_execute(tx, sql)`, `db_tx_query(tx, sql, &result)` | statements inside it; free results before committing |
| `db_tx_get(tx, key, &out_value)`, `db_tx_put(tx, key, value)`, `db_tx_delete(tx, key)` | key-value inside it; `db_tx_get`'s value is valid for the transaction |
| `db_tx_insert(tx, collection, value, &key)` | generated id inside it; the id text is valid for the transaction |
| `db_tx_set_payload(tx, data)` | opaque bytes stored with the commit's journal entry (up to 64 MiB) |
| `db_commit(tx)` / `db_rollback(tx)` | end it; both release the handle |

## Asynchronous jobs

The `DB_Completion` callback has signature `void done(void *ctx, DB_Status status, DB_Result *result)`. Keep `ctx` alive until the callback returns.

| Function | Purpose |
| --- | --- |
| `db_pool_start(db, threads)` | start the worker pool (0 = one per core, at least 2); `db_submit` starts it on demand |
| `db_submit(db, sql, params, nparams, completion, ctx, &job)` | queue a script with bound parameters; `completion(ctx, status, result)` runs on a worker thread and owns `result` (NULL for scripts without rows; a `PUT`/`INSERT` job delivers its `{"id"}` row, an `UPDATE` / `DELETE FROM` job its `{"affected"}` row): iterate and free it there |
| `db_cancel(db, job)` | a queued job completes with `DB_ERR_INTERRUPTED`; a running one is interrupted |
| `db_pool_stats(db, &stats)` | `DB_Pool_Stats`: `workers`, `queued`, `running`, `submitted`, `completed`, `cancelled` |
| `db_pool_stop(db)` | cancel queued jobs, wait for running ones (`db_close` does this) |

## Maintenance

| Function | Purpose |
| --- | --- |
| `db_analyze(db)` | refresh the statistics the choice between indexes relies on (same as `ANALYZE;`) |
| `db_check(db, &report)` | integrity check; JSON report in the thread's output buffer, `DB_ERR_CORRUPT` when problems were found |
| `db_compact(db, dest_path)` | write a consistent, compacted copy into a new file while the database stays in use. `DB_ERR_EXISTS` when `dest_path` is there already; a copy that fails leaves no file |
| `db_checkpoint(db)` | `DB_MODE_FAST`: move recent commits into the main file, so it can be copied on its own; waits up to `busy_timeout_ms` for a running write transaction. `DB_OK` and nothing to do in the other modes |
| `db_snapshot_copy(db, dest_path, &txid)` | exact copy of the database at one moment, while it stays in use: the seed of a replica; `txid` receives its position |

See [backups and maintenance](operations.md).

## Files of one program: streams and versions

ABI 1.13. An application's own document file: see [A file format of your own](files.md).

| Function | Purpose |
| --- | --- |
| `db_open_file(path, options, version, &db)` | open `path` as one file with nothing beside it (no `.lock`), held by this handle alone: any other open of it is `DB_ERR_BUSY`. `version`: the version to open, 0 for the file's default |
| `db_file_usage(db, &pages, &free_pages, &page_size)` | the file's size in pages and how many of them nothing uses |
| `db_stream_open(tx, key, name, &stream)` | the stream `name` (`""`: the only or main one) of the record `collection:id`; one never written is empty. Good until `db_stream_close` or the end of the transaction |
| `db_stream_size(stream, &size)` | its size in bytes |
| `db_stream_read(stream, offset, buffer, length, &read)` | copy up to `length` bytes from `offset`; fewer at the end |
| `db_stream_view(stream, offset, &view, &hole)` | the bytes from `offset` where the file is mapped, with no copy, as far as they lie together; `hole`: that many zeros that were never written |
| `db_stream_write(stream, offset, data)` | write at `offset`; the stream grows to hold it |
| `db_stream_append(stream, data, &offset)` | write at the end; `offset` is where |
| `db_stream_prepare(stream, offset, length)`, `db_stream_put(stream, offset, data, &written)` | for several threads writing one stream: `prepare` makes the place (one thread), `put` copies bytes into a prepared place (any number of threads); `written` 0 when the place was not prepared |
| `db_stream_insert(stream, offset, data)`, `db_stream_remove(stream, offset, length)` | put bytes in or take them out in the middle; no byte moves in the file |
| `db_stream_truncate(stream, size)`, `db_stream_reserve(stream, size)` | set the size (longer: zeros that take no space); take room to grow to `size` in one piece |
| `db_stream_delete(tx, key, name)`, `db_stream_list(tx, key, &json)` | remove a record's stream (`DB_ERR_NOT_FOUND` when there is none); its streams as `[{"name":"pixels","size":4196}]` |
| `db_version_list(tx, &json)` | `[{"number":1,"name":"main","parent":0,"created":0,"default":true,"frozen":false,"current":true}]` |
| `db_version_create(tx, name, &number)` | the transaction's state becomes a new version made from the one it is on, and the transaction goes on in it; one per transaction |
| `db_version_changes(tx, from, to, &json)` | what differs between two versions (0: the transaction as it is): `[{"collection":"layers","id":"bg","change":"changed"}]`, a stream's entry with `"stream":"pixels"` |
| `db_version_rename(tx, number, name)`, `db_version_set_default(tx, number)`, `db_version_delete(tx, number)` | not the open version nor the default for `delete`; what only the deleted version held is free |

`db_stream_read`, `db_stream_view`, `db_stream_size` and `db_stream_put` may run on any
number of threads at once; every other call on the transaction is made by one thread at a
time, while none of those four runs. Streams and versions need a file opened in the default
commit mode, without the journal and without a label; a record's delete takes its streams
along. The JSON texts are in the calling thread's output buffer, good until its next call.

## Commit journal and replication

Open the primary with `exclusive = 1, journal = 1` (`journal` without `exclusive` is
`DB_ERR_INVALID_ARG`); every commit then appends to `<path>.journal`. A replica opens a
`db_snapshot_copy` of the primary with `replica = 1` and applies the entries after the
snapshot's txid.

| Function | Purpose |
| --- | --- |
| `db_journal_info(db, &info)` | `DB_Journal_Info`: `generation` (16 bytes; changes when the journal restarts, and a replica then needs a fresh snapshot copy), `base_txid` (entries start after it), `last_txid`, `bytes`, `term`, `entries`, `page_size`. `DB_ERR_INVALID_ARG` without a journal |
| `db_journal_read(db, after_txid, max_bytes, &out)` | whole entries with txid greater than `after_txid` (at least one, about `max_bytes`), each starting with its `uint32_t` length; empty when up to date; `DB_ERR_NOT_FOUND` when `after_txid` predates the journal (seed again from `db_snapshot_copy`). Valid until the next journal call on `db` |
| `db_journal_apply(db, entry, &txid)` | on a replica: apply one entry. `DB_ERR_CONFLICT` = not the next txid, `DB_ERR_BUSY` = a local reader is still using what the entry replaces (retry), `DB_ERR_DENIED` = stale term, `DB_ERR_CORRUPT` = bad checksum |
| `db_journal_entry_payload(entry, page_size, &payload)` | the payload stored with an entry (points into `entry`) |
| `db_journal_entry_changes(entry, page_size, &changes)` | the change set of an entry (below; points into `entry`); `DB_ERR_NOT_FOUND` when it carries none (ABI 1.9) |
| `db_journal_truncate(db, keep_after_txid)` | drop entries at or before a position |
| `db_journal_set_term(db, term)` | promotion fencing: entries carry the new term, replicas refuse older terms; the term must not go backwards |

The [operations guide](operations.md#change-capture-and-replication) shows the primary and
replica flow.

## Change sets

The `DB_Commit_Fn` callback has signature `void hook(void *ctx, uint64_t txid, DB_Slice changes)`. Copy any bytes needed after the callback returns.

A write transaction notes what its commit changes when the handle has a commit hook or a
journal (nothing is kept otherwise): each record inserted, updated or deleted, the net
difference per record in the order the records were first written (inserted then changed is an
insert, inserted then deleted is not there), then whether the schema, the grants or the edges
changed. Past 10,000 records a transaction's set names each collection once
(`DB_CHANGE_COLLECTION`) instead. A statement that was rolled back leaves nothing in it.
Since ABI 1.9.

| Function | Purpose |
| --- | --- |
| `db_set_commit_hook(db, fn, ctx, flags)` | `fn(ctx, txid, changes)` once each commit is durable, on the committing thread, the set valid during the call; `fn` `NULL` removes it. `flags` `DB_CHANGES_DELETED_DOCS`: a delete carries the document it removed (from the next transaction on, the journal's sets too) |
| `db_changes_next(changes, &pos, &change)` | the entry at `pos` (start at 0) as a `DB_Change`, pointing into `changes`: `DB_OK`, or `DB_DONE` at the end |

`DB_Change`: `kind` (`DB_CHANGE_INSERT`, `DB_CHANGE_UPDATE`, `DB_CHANGE_DELETE`, `DB_CHANGE_COLLECTION`,
`DB_CHANGE_SCHEMA`, `DB_CHANGE_GRANTS`, `DB_CHANGE_EDGES`), `flags` (`DB_CHANGE_ID_INTEGER`: the id is a number), `collection` (empty
for schema, grants and edges), `id` (the bare id as text) and `doc` (a delete's document, JSON
text, with `DB_CHANGES_DELETED_DOCS`).

```c
static void on_commit(void *ctx, uint64_t txid, DB_Slice changes) {
    size_t pos = 0; DB_Change c;
    while (db_changes_next(changes, &pos, &c) == DB_OK)
        printf("%llu %u %.*s %.*s\n", (unsigned long long)txid, c.kind,
               (int)c.collection.length, (const char *)c.collection.data, (int)c.id.length, (const char *)c.id.data);
}
db_set_commit_hook(db, on_commit, NULL, 0);
db_execute(db, "CREATE COLLECTION users; PUT users:1 {\"name\":\"A01\"};");
/* 1 5          (the schema changed)
   2 1 users 1  (users:1 inserted) */
```

In C++ (`edbe.hpp`), `Database::set_commit_hook(fn, deleted_docs = false)` takes a
`std::function<void(uint64_t txid, const std::vector<edbe::Change>&)>` and hands it each set
decoded: `Change` has `kind` (`"insert"`, `"update"`, `"delete"`, `"collection"`, `"schema"`,
`"grants"` or `"edges"`), `collection`, `id`, `integer_id` and `doc`, all but `integer_id`
strings. An empty function removes the hook; what the function throws is dropped.

```cpp
edbe::Database db;
db.set_commit_hook([](uint64_t txid, const std::vector<edbe::Change>& changes) {
    for (auto& c : changes) std::cout << txid << " " << c.kind << " " << c.collection << " " << c.id << "\n";
});
db.put("users:1", "{\"name\":\"A01\"}");
// 1 insert users 1
// 1 schema          (the write created the collection)
db.set_commit_hook(nullptr);
```

## The C++ header

[`edbe.hpp`](sdk/cpp/README.md) wraps this API in `edbe::Database`, `Transaction`, `Statement`,
`Reader` and `Row` (C++17, one header, no other dependency). A failed call throws
`edbe::Error`, whose `code` is the status and whose `what()` is the status name and the
message. Rows reach the program as values of their own types, read through
`db_result_value`: the engine writes no JSON for them and the program needs no JSON library
to read a number. The [C++ pages](sdk/cpp/README.md) have every call of the header.

| Call | Returns |
| --- | --- |
| `db.query(sql)`, `tx.query(sql)` | `std::vector<edbe::Row>`: the rows of the last statement that has any, empty when there are none |
| `db.query<T>(sql)`, `tx.query<T>(sql)` | `std::vector<T>`: a `std::tuple` or `std::pair` takes the columns in order, any other `T` is one value from the first column |
| `db.query(sql, fn)`, `tx.query(sql, fn)` | a `std::vector` of what `fn` returns for each row, for a struct of yours: `fn(const edbe::Row&)` reads the columns by name, `fn(edbe::Reader&)` by position without a `Row` being made |
| `db.get(key)`, `db.get<T>(key)` | `std::optional<edbe::Row>`, `std::optional<T>`: the record at `collection:id`, its `id` and its fields in name order; `std::nullopt` when there is none |
| `stmt.all(args...)`, `stmt.all<T>(args...)`, `stmt.map(fn, args...)` | the rows of one run of a prepared statement, as `query` gives them |
| `stmt.get(args...)`, `stmt.get<T>(args...)` | `std::optional<edbe::Row>`, `std::optional<T>`: the first row |
| `db.reader(sql)`, `tx.reader(sql)`, `stmt.reader(args...)` | an `edbe::Reader`: the rows one at a time |
| `db.query_json(sql)`, `tx.query_json(sql)`, `stmt.all_json(args...)` | `std::vector<std::string>`: each row as the JSON text of one object, to hand on as it is |
| `db.query_async(sql)` | `std::future<std::vector<edbe::Row>>` |

What a column holds is an `edbe::Value`, a `std::variant` of `std::monostate` (`NULL`),
`bool`, `int64_t` (a whole number; `uint64_t` past its range), `double` (a number with a
fraction), `std::string`, `edbe::Bytes` (a `std::vector<uint8_t>`) and `edbe::Json`, whose
`text` is the JSON text of a nested object or array. The `id` column is the record's own
id: a number in an `ID INTEGER` collection, text otherwise.

### Owned rows

An `edbe::Row` is the values of one row, copied out of the engine. Rows with the same
columns share one list of names; a statement that lists its columns has them in every row
(a field a record lacks is `NULL`), and `SELECT *` gives each row its record's own. A row
never changes once made and may be read from any thread.

| Member | Returns | Notes |
| --- | --- | --- |
| `row[name]`, `row[i]` | `const edbe::Value&` | the value; a column the row does not have throws `std::out_of_range` |
| `get<T>(name)`, `get<T>(i)` | `T` | the value as `bool`, an integer type, `double`, `float`, `std::string`, `std::string_view` (into the row), `edbe::Bytes`, `edbe::Json` (the JSON text of whatever the column holds) or a `std::optional` of one |
| `is_null(name)`, `is_null(i)` | `bool` | the column is `NULL`, or the row does not have it |
| `has(name)` | `bool` | whether the row has the column |
| `size()`, `columns()` | `size_t`, `const std::vector<std::string>&` | the number of columns, and their names in the row's order |
| `to_json()` | `std::string` | the row as the text of one JSON object |

The rules of `get<T>`, the same for a `Row`, a `Reader`, a tuple and a single value:

- A whole number goes into every integer type that holds it, and into `double` and
  `float`. A number with a fraction goes into `double` and `float` only.
- A value that does not fit throws `edbe::Error` (`DB_ERR_INVALID_ARG`) naming the column
  and what it holds: text for a number, `1.5` for an `int`, a number past the type's range,
  a number for text. Nothing is rounded, cut or read as another kind.
- `NULL`, and a column the row does not have, are `std::nullopt` for a `std::optional` and
  an `edbe::Error` for any other type.

```cpp
edbe::Database db;
db.execute("CREATE COLLECTION orders ID INTEGER;");
db.put("staff:l01", R"({"name":"L01","age":41,"tags":["admin","ops"],"rate":52.5})");
db.put("staff:k01", R"({"name":"K01","age":29})");
db.put("orders:7", R"({"total":120})");

db.query("SELECT id, name, age FROM staff ORDER BY name");
// [ { "id": "k01", "name": "K01", "age": 29 }, { "id": "l01", "name": "L01", "age": 41 } ]

db.query("SELECT * FROM staff ORDER BY id");                           // each row has its record's fields
// [ { "id": "k01", "age": 29, "name": "K01" }, { "id": "l01", "age": 41, "name": "L01", "rate": 52.5, "tags": ["admin","ops"] } ]

edbe::Row row = db.query("SELECT id, name, age, rate, tags, nick FROM staff WHERE id = 'l01'")[0];
// { "id": "l01", "name": "L01", "age": 41, "rate": 52.5, "tags": ["admin","ops"], "nick": null }

row["name"];                                    // "L01"    (a std::string)
row["age"];                                     // 41       (an int64_t)
row[3];                                         // 52.5     (a double)
row["nick"];                                    // NULL     (a std::monostate)
row.get<std::string>("name");                   // "L01"
row.get<int>("age");                            // 41
row.get<double>("age");                         // 41.0
row.get<edbe::Json>("tags").text;               // "[\"admin\",\"ops\"]"
row.get<std::optional<std::string>>("nick");    // std::nullopt
row.is_null("nick");                            // true
row.get<int>("rate");
// throws edbe::Error: DB_ERR_INVALID_ARG: column rate holds the number 52.5, not a whole number that fits int32
row.get<int>("name");
// throws edbe::Error: DB_ERR_INVALID_ARG: column name holds text, not a whole number that fits int32
row.get<std::string>("nick");
// throws edbe::Error: DB_ERR_INVALID_ARG: column nick holds NULL, not text
row["email"];
// throws std::out_of_range: the row has no column email (it has: id, name, age, rate, tags, nick)
row.get<std::string>("email");
// throws edbe::Error: DB_ERR_INVALID_ARG: the row has no column email to read as text
row.get<std::optional<std::string>>("email");   // std::nullopt
row.to_json();
// "{\"id\":\"l01\",\"name\":\"L01\",\"age\":41,\"rate\":52.5,\"tags\":[\"admin\",\"ops\"],\"nick\":null}"

db.query<std::tuple<std::string, int>>("SELECT name, age FROM staff ORDER BY name");   // a tuple: the columns in order
// [ ("K01", 29), ("L01", 41) ]
db.query<std::string>("SELECT name FROM staff ORDER BY name");                         // one value a row: the first column
// [ "K01", "L01" ]
db.query<std::optional<double>>("SELECT rate FROM staff ORDER BY name");
// [ std::nullopt, 52.5 ]
db.query<int64_t>("SELECT id FROM orders");                                            // ID INTEGER: the id is a number
// [ 7 ]
db.query<std::string>("SELECT id FROM staff ORDER BY id");                             // any other collection: text
// [ "k01", "l01" ]
db.query<int64_t>("SELECT id FROM staff");
// throws edbe::Error: DB_ERR_INVALID_ARG: column id holds text, not a whole number that fits int64

struct Person { std::string name; int age; };
db.query("SELECT * FROM staff ORDER BY name", [](const edbe::Row& r) { return Person{r.get<std::string>("name"), r.get<int>("age")}; });
// [ Person{"K01", 29}, Person{"L01", 41} ]    (a std::vector<Person>)
db.query("SELECT name, age FROM staff ORDER BY name", [](edbe::Reader& r) { return Person{r.get<std::string>(0), r.get<int>(1)}; });
// [ Person{"K01", 29}, Person{"L01", 41} ]

db.get("staff:k01");                            // { "id": "k01", "age": 29, "name": "K01" }
db.get("staff:nobody");                         // std::nullopt

edbe::Statement older = db.prepare("SELECT name, age FROM staff WHERE age > ? ORDER BY name");
older.all(30);                                  // [ { "name": "L01", "age": 41 } ]
older.get<std::string>(30);                     // "L01"
older.get(50);                                  // std::nullopt

db.query_json("SELECT name, age FROM staff ORDER BY name");
// [ "{\"name\":\"K01\",\"age\":29}", "{\"name\":\"L01\",\"age\":41}" ]

db.query("PUT orders {\"total\":5};");          // [ { "id": 8 } ]
db.query("UPDATE staff SET age = 30 WHERE id = 'k01';");
// [ { "affected": 1 } ]
```

### Forward-only readers

An `edbe::Reader` reads the rows of one run forward, one at a time, from the engine's own
row: no JSON, no `Row`, and nothing copied but what `get<T>` returns. It is what a large
result is read with, and what `query`, `all`, `get` and `map` are made of. The run ends
when `next()` returns false or the reader is destroyed; a statement outlives its reader and
runs nothing else while the reader is open, and a transaction's reader is destroyed before
the transaction ends.

| Member | Returns | Notes |
| --- | --- | --- |
| `next()` | `bool` | move to the next row; false when there is none |
| `get<T>(i)` | `T` | the column at a position, by the rules above; a `std::string_view` is the engine's own text, valid until the next row |
| `is_null(i)` | `bool` | the column is `NULL`, or the row does not have it |
| `size()`, `name(i)` | `size_t`, `std::string_view` | the columns of the current row and the name of one |
| `value(i, v)` | `bool` | the engine's own `DB_Value` of a column, valid until the next row; false when the row has no such column |
| `row()`, `as<T>()` | `edbe::Row`, `T` | the current row copied out, or as `query<T>` makes one |
| `to_json()` | `std::string` | the current row as the JSON text of one object |
| `all<T>()`, `map(fn)`, `all_json()` | `std::vector` | every row that is left |
| `close()` | | end the run before its last row |

```cpp
edbe::Reader r = older.reader(20);
while (r.next()) {
    std::string_view name = r.get<std::string_view>(0);    // "K01", then "L01"
    int64_t age = r.get<int64_t>(1);                        // 30, then 41
}
```
