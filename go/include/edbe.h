/* edbe — Embedded Database Engine: stable C ABI (ABI 1.13)
 *
 * Every function returns DB_Status; results travel through out-parameters.
 * Non-negative codes are success states, negative codes are errors.
 * 1.1 adds db_insert / db_tx_insert (generated record ids).
 * 1.2: db_insert / db_tx_insert return the record's own id (not the "collection:id" address),
 *      matching the bare `id` column of query results; adds db_version.
 * 1.3: write-ahead log (DB_Options.wal, opt-in, and wal_checkpoint_bytes); adds db_checkpoint.
 * 1.4: DB_Options.mode (DB_MODE_DEFAULT / DURABLE / FAST), which sets durability and wal; the
 *      default commit level becomes one fsync (DB_DURABILITY_FSYNC), SQLite's default.
 * 1.5: DB_ERR_CONSTRAINT, returned when a collection's declared field schema (CREATE
 *      COLLECTION ... (fields), ALTER COLLECTION) rejects a document.
 * 1.9: a statement's own label and principal (db_stmt_set_label / db_stmt_set_principal); the
 *      change set of every commit (db_set_commit_hook, db_journal_entry_changes, db_changes_next).
 * 1.10: no new call. UPDATE and DELETE FROM return one row, {"affected": n}: the records the
 *      statement changed (db_step gives DB_ROW once; the write is done by then). A DB_Tx, and a
 *      DB_Stmt or DB_Result, may be used from any thread, by one thread at a time: each call may
 *      come from another thread than the one before. A DB_TYPE_BYTES parameter given as a
 *      statement's document (PUT ? ?) is stored as those bytes, whatever they spell.
 * 1.11: db_stmt_run_values: a statement run for a batch of typed values, which returns the
 *      count of the records it wrote and no rows.
 * 1.12: DB_Options.encryption_key: the key encrypt(), decrypt() and fields declared ENCRYPTED
 *      work with. db_stmt_row: a row's values and names in one call. A batch that writes
 *      (db_stmt_run_values, db_stmt_run_many) on a statement of a handle is one transaction,
 *      and db_stmt_batch_begin / db_stmt_batch_end make one of a batch run a piece at a time.
 * 1.13: files of one program. db_open_file: a file open in one place at a time, with nothing
 *      beside it. db_stream_*: bytes of any size that belong to a record, kept raw in the file
 *      and read and written in place. db_version_*: versions of a file kept side by side.
 *      db_file_usage. db_compact copies streams and versions.
 *
 * Threads. A DB may be used by several threads at once, each with its own transactions. A
 * DB_Tx, DB_Stmt or DB_Result is used by one thread at a time; which thread makes a call does
 * not matter (since 1.10; before, it had to be the one that created it). What a call hands
 * back "until the calling thread's next call" is to be copied before the caller moves on.
 */
#define EDBE_VERSION "0.1.11"
#ifndef EDBE_H
#define EDBE_H

#include <stdint.h>
#include <stddef.h>

#ifdef __cplusplus
extern "C" {
#endif

typedef struct DB        DB;
typedef struct DB_Tx     DB_Tx;
typedef struct DB_Stmt   DB_Stmt;
typedef struct DB_Stream DB_Stream;
typedef struct DB_Result DB_Result;
typedef int32_t          DB_Status;

typedef struct {
    const void *data;
    size_t      length;
} DB_Slice;

typedef struct {
    const void *data;
    size_t      length;
    uint32_t    type;      /* DB_Type */
} DB_Value;

typedef enum {
    DB_TYPE_NULL    = 0,
    DB_TYPE_BOOL    = 1,   /* data: uint8_t */
    DB_TYPE_INT64   = 2,   /* data: int64_t */
    DB_TYPE_UINT64  = 3,   /* data: uint64_t */
    DB_TYPE_FLOAT64 = 4,   /* data: double */
    DB_TYPE_STRING  = 5,   /* data: UTF-8, not NUL-terminated */
    DB_TYPE_BYTES   = 6,   /* data: raw bytes */
    DB_TYPE_JSON    = 7,   /* data: BJSON value (or JSON text when passed in) */
    DB_TYPE_KEY     = 8    /* data: UTF-8 record key, e.g. "users:1" */
} DB_Type;

enum {
    DB_OK               =  0,
    DB_ROW              =  1,
    DB_DONE             =  2,
    DB_ERR_NOT_FOUND    = -1,
    DB_ERR_EXISTS       = -2,
    DB_ERR_INVALID_ARG  = -3,
    DB_ERR_SYNTAX       = -4,
    DB_ERR_SCHEMA       = -5,
    DB_ERR_NO_INDEX     = -6,
    DB_ERR_CONFLICT     = -7,
    DB_ERR_BUSY         = -8,
    DB_ERR_READONLY     = -9,
    DB_ERR_IO           = -10,
    DB_ERR_CORRUPT      = -11,
    DB_ERR_VERSION      = -12,
    DB_ERR_NOMEM        = -13,
    DB_ERR_LIMIT        = -14,
    DB_ERR_TX_STATE     = -15,
    DB_ERR_INTERRUPTED  = -16,
    DB_ERR_DENIED       = -17,  /* the handle's label lacks the privilege */
    DB_ERR_CONSTRAINT   = -18,  /* a declared field constraint (type, NOT NULL, CHECK, a reference) rejected the document; since ABI 1.5 */
    DB_ERR_INTERNAL     = -99
};

/* FULL: data pages and the meta page are each flushed through to the drive (F_FULLFSYNC on
 * macOS). FSYNC: the same two sync points with fsync() only, which on macOS leaves the data in
 * the drive's cache: the level SQLite uses by default (since ABI 1.1). RELAXED: one sync, after
 * the meta page. NONE: no sync. */
typedef enum { DB_DURABILITY_FULL = 0, DB_DURABILITY_RELAXED = 1, DB_DURABILITY_NONE = 2, DB_DURABILITY_FSYNC = 3 } DB_Durability;

/* What a commit promises. The engine maps a mode to a durability level and to whether the
 * write-ahead log is used, so an application picks one of three words:
 *   DB_MODE_DEFAULT  survives a process or OS crash: one fsync per commit, straight into the file
 *                    (what SQLite's default gives; on Linux and Windows fsync reaches the drive,
 *                    so it is also DURABLE there)
 *   DB_MODE_DURABLE  survives power loss: the drive's barrier per commit (F_FULLFSYNC on macOS)
 *   DB_MODE_FAST     no sync per commit: the write-ahead log, synced at checkpoints; a power
 *                    loss drops at most the commits since the last checkpoint, never the file
 *   DB_MODE_CUSTOM   durability and wal below as given (how a struct from before ABI 1.4 is read) */
typedef enum { DB_MODE_CUSTOM = 0, DB_MODE_DEFAULT = 1, DB_MODE_DURABLE = 2, DB_MODE_FAST = 3 } DB_Mode;
typedef enum { DB_TX_READ = 0, DB_TX_WRITE = 1 } DB_Tx_Mode;

typedef struct {
    uint32_t      struct_size;        /* sizeof(DB_Options); versioning guard */
    uint32_t      page_size;          /* 0 = default 4096 */
    int32_t       durability;         /* DB_Durability */
    uint8_t       read_only;
    uint8_t       create_if_missing;  /* default 1 */
    uint8_t       exclusive;          /* refuse other processes */
    uint8_t       _pad;
    uint32_t      busy_timeout_ms;    /* wait for the writer slot; 0 = fail at once */
    uint64_t      max_document_bytes; /* 0 = default (1,000,000,000 bytes) */
    uint64_t      max_query_memory;   /* 0 = no hard limit, spill budget 256 MiB */
    uint64_t      max_tx_memory;      /* 0 = no hard limit, file writes spill after 64 MiB */
    uint32_t      max_traversal_depth;
    uint32_t      max_snapshots;      /* 0 = no per-handle limit */
    uint64_t      reserved0;          /* must be 0 */
    void        *(*alloc)(void *ctx, size_t size, size_t align);
    void         (*free)(void *ctx, void *ptr);
    void         *alloc_ctx;
    void         (*log)(void *ctx, int level, const char *msg);
    void         *log_ctx;
    uint8_t       journal;            /* record every commit in <path>.journal (file mode, exclusive open) */
    uint8_t       replica;            /* the file changes only through db_journal_apply; write txs fail with DB_ERR_READONLY */
    uint8_t       _pad2[6];
    uint64_t      reserved1;          /* must be 0 */
    /* ABI 1.3 */
    uint8_t       wal;                /* write-ahead log (DB_MODE_CUSTOM only): commits append to <path>.wal and sync it once;
                                         checkpoints update the file. The log is a property of the file: an open asking for it
                                         switches the file to it for good (compact into a new file to leave it). */
    uint8_t       _pad3[7];
    uint64_t      wal_checkpoint_bytes; /* log length that triggers a checkpoint; 0 = default (16 MB) */
    /* ABI 1.4 */
    uint8_t       mode;               /* DB_Mode; db_options_init sets DB_MODE_DEFAULT. Unless DB_MODE_CUSTOM it overrides
                                         durability and wal. */
    uint8_t       _pad4[7];
    /* ABI 1.12 */
    const void   *encryption_key;     /* the key that encrypt(), decrypt() and ENCRYPTED fields use; NULL: none. Any
                                         bytes, at most 4096 (32 random ones are a good key: nothing makes a short
                                         password slow to guess). db_open reads it and keeps no copy of these bytes;
                                         the key is never written to the file, its log or its journal. Without it
                                         everything else reads and writes as always, an encrypted value is read as
                                         its stored text, and encrypting is refused (DB_ERR_INVALID_ARG); a value
                                         another key encrypted is refused with DB_ERR_DENIED. */
    uint64_t      encryption_key_len;
} DB_Options;

typedef struct {
    uint8_t  generation[16];          /* changes when the journal restarts; a replica then needs a fresh snapshot copy */
    uint64_t base_txid;               /* entries start at base_txid + 1 */
    uint64_t last_txid;               /* == base_txid when empty */
    uint64_t bytes;
    uint64_t term;                    /* writer term (fencing), see db_journal_set_term */
    uint64_t entries;
    uint32_t page_size;
    uint32_t _pad;
} DB_Journal_Info;

typedef struct {
    uint64_t page_reads, page_writes;
    uint64_t collection_scans, index_seeks;
    uint64_t queries, query_ns_total;
    uint64_t tx_commits, tx_rollbacks, tx_ns_total;
    uint64_t pages_reclaimed, pages_free, file_bytes;
    uint64_t active_readers, oldest_snapshot_tx;
} DB_Stats;

/* Lifecycle */
void      db_options_init(DB_Options *o);
DB_Status db_open(const char *path, const DB_Options *options, DB **out_db);   /* path NULL or ":memory:" = in-memory */
/* DB_ERR_BUSY leaves the handle usable. Free results, finalize statements and end transactions before closing. */
DB_Status db_close(DB *db);
uint32_t  db_abi_version(void);                 /* major << 16 | minor */
const char *db_version(void);                   /* engine version, e.g. "0.1.11" (EDBE_VERSION of the matching header) */
const char *db_errmsg(const DB *db);            /* last error on this handle (any thread); db NULL: why the calling thread's last db_open failed */
int32_t   db_errpos(const DB *db);              /* byte offset of a syntax error, or -1 */
/* The last error raised by a call on this transaction (or on a statement or result of it):
 * what a host that runs transactions concurrently on one handle must read, since db_errmsg
 * is overwritten by every thread. Valid until the transaction ends; the message of a failed
 * db_commit is on the handle only. Since ABI 1.6. */
const char *db_tx_errmsg(const DB_Tx *tx);
int32_t   db_tx_errpos(const DB_Tx *tx);
const char *db_status_str(DB_Status s);
void      db_interrupt(DB *db);                 /* cancel the statement running on the handle (every transaction) */
void      db_tx_interrupt(DB_Tx *tx);           /* cancel the statement running on this transaction only; since ABI 1.6 */

/* Labels (permissions): a handle without a label is the system principal. Grants are managed
 * with GRANT / REVOKE statements (system only). Setting a label is a host-level, trusted call. */
DB_Status   db_set_label   (DB *db, const char *label);    /* NULL or "" clears it */
const char *db_get_label   (DB *db);
DB_Status   db_tx_set_label(DB_Tx *tx, const char *label);  /* overrides the handle label for one transaction */
/* Principal: record key ("users:42") of the acting end user. Row-level policies (GRANT ... WHERE)
 * see it as @principal and read its record through @principal.<field>. NULL or "" clears it. */
DB_Status   db_set_principal   (DB *db, const char *principal);
const char *db_get_principal   (DB *db);
DB_Status   db_tx_set_principal(DB_Tx *tx, const char *principal);
DB_Status db_stats(DB *db, DB_Stats *out);
uint64_t  db_index_seeks(DB *db, const char *index_name);   /* seeks served by one index since open/reset */
void      db_stats_reset(DB *db);

/* Key-value (implicit transactions)
 * db_get, db_insert, db_value_to_json and db_check share one output buffer per calling thread.
 * Copy the result before the thread exits or calls any of the four again on any handle. */
DB_Status db_get   (DB *db, DB_Slice key, DB_Value *out_value);
DB_Status db_put   (DB *db, DB_Slice key, DB_Slice value);        /* JSON text, BJSON, or raw bytes */
DB_Status db_delete(DB *db, DB_Slice key);
/* Insert with a generated id in the collection's declared kind (CREATE COLLECTION ... ID UUID |
 * ID INTEGER | ID STRING; UUID when the collection does not exist yet). out_key receives the
 * record's id as text ("018f6e2a-...", "42"; the address is "<collection>:<id>") in the thread's
 * output buffer. A collection declared ID STRING refuses (DB_ERR_INVALID_ARG): its ids
 * must be supplied through db_put. Since ABI 1.1; returns the bare id since 1.2. */
DB_Status db_insert(DB *db, DB_Slice collection, DB_Slice value, DB_Slice *out_key);

/* Queries */
DB_Status db_execute(DB *db, const char *sql);
DB_Status db_query  (DB *db, const char *sql, DB_Result **out_result);

/* Prepared statements (bind indices are 1-based) */
DB_Status db_prepare      (DB *db, const char *sql, DB_Stmt **out_stmt);
DB_Status db_bind         (DB_Stmt *stmt, uint32_t index, const DB_Value *value);
DB_Status db_bind_name    (DB_Stmt *stmt, const char *name, const DB_Value *value);
DB_Status db_step         (DB_Stmt *stmt);              /* DB_ROW, DB_DONE, or an error */
DB_Status db_column       (DB_Stmt *stmt, uint32_t col, DB_Value *out_value);
DB_Result *db_stmt_result (DB_Stmt *stmt);              /* the live result after db_step (may be NULL) */
/* Run to the end and return every row as one JSON array ("[]" for none), valid until reset or
 * finalize: one call for a whole result. Since ABI 1.7. */
DB_Status db_stmt_rows_json(DB_Stmt *stmt, DB_Slice *out_json);
/* One run in one call: reset, bind `count` values in order from the first placeholder (the rest
 * stay NULL), run to the end and return every row as one JSON array, valid until the statement's
 * next call. Since ABI 1.8. */
DB_Status db_stmt_run     (DB_Stmt *stmt, const DB_Value *values, uint32_t count, DB_Slice *out_json);
/* A row in one call, for a caller that pays for each call into the engine: with step not 0 the
 * statement is stepped first (db_step), and that status returned when it is not DB_ROW.
 * *out_count (may be NULL) is the row's column count. When the row has at most `room` columns,
 * values[i] and names[i] (either array may be NULL) are column i as db_result_value and
 * db_result_column_name give them, valid as long as the row is; with more columns nothing is
 * written: make room and call again with step 0. Since ABI 1.12. */
DB_Status db_stmt_row     (DB_Stmt *stmt, int step, DB_Value *values, const char **names, uint32_t room, uint32_t *out_count);
/* Run the statement once for each list of parameter values in params_json, the text of a JSON
 * array of arrays ([[1,{"name":"Ann"}],[2,{"name":"Bob"}]]: a number, text, true, false and null
 * are bound as they are, an object or an array as a document), and return the rows of every run,
 * in order, as one JSON array, valid until the statement's next call. One call for what a loop of
 * db_bind, db_step and db_stmt_reset does. A batch that writes, on a statement prepared on the
 * handle, is one transaction, committed once: a run that fails ends the call with its error and
 * nothing of the batch is kept. On a statement of a transaction, or under the handle's BEGIN,
 * the runs before the failing one stay in that transaction. The statement is left as after
 * db_stmt_reset, with no value bound, however the call ends. Since ABI 1.8; one transaction
 * since 1.12. */
DB_Status db_stmt_run_many(DB_Stmt *stmt, DB_Slice params_json, DB_Slice *out_json);
/* The batch for a caller that reads no rows: run the statement once for each of row_count rows
 * of column_count values (values[row * column_count + column], bound in order from the first
 * placeholder, the rest NULL, as db_stmt_run binds them; each of db_bind's types as it is: no
 * JSON text of the batch, and nothing is built to be returned).
 * *out_affected (may be NULL) is the records the runs wrote: one for an INSERT, a PUT or a DELETE
 * by key, an UPDATE's or DELETE FROM's own count, summed. The batch is one transaction as
 * db_stmt_run_many's is: a run that fails ends the call with its error, nothing of the batch
 * kept and *out_affected 0; on a statement of a transaction, or under the handle's BEGIN, the
 * runs before the failing one stay in it and *out_affected is their count. The statement is
 * left as after db_stmt_reset, with no value bound, however the call ends: refused for its
 * arguments too, as db_stmt_run_many is. Since ABI 1.11; one transaction since 1.12. */
DB_Status db_stmt_run_values(DB_Stmt *stmt, const DB_Value *values, uint32_t row_count, uint32_t column_count, uint64_t *out_affected);
/* A batch the caller runs a piece at a time: values that no batch call carries with rows
 * returned (bytes), or more runs than the caller hands over in one call. From
 * db_stmt_batch_begin to db_stmt_batch_end every run of the statement (db_step, db_stmt_run,
 * a batch call) is part of one transaction, where one batch call's runs would be: a statement
 * that writes, prepared on a handle with no BEGIN open. Elsewhere the two calls change
 * nothing. db_stmt_batch_end resets the statement and commits, or with keep 0 rolls back; a
 * statement finalized inside a batch keeps nothing of it. Since ABI 1.12. */
DB_Status db_stmt_batch_begin(DB_Stmt *stmt);
DB_Status db_stmt_batch_end  (DB_Stmt *stmt, int keep);
DB_Status db_stmt_reset   (DB_Stmt *stmt);
DB_Status db_stmt_finalize(DB_Stmt *stmt);
/* The label and principal a statement runs as, over its transaction's or handle's: NULL runs it
 * as they do again, "" as none (the system). They hold for the statement's runs and the reading
 * of their rows and leave the transaction's own as they are: a host reads as the system inside
 * a user's transaction with a statement of its own, and nothing needs restoring after it.
 * Host-level, trusted calls (SQL cannot set them). Since ABI 1.9. */
DB_Status db_stmt_set_label    (DB_Stmt *stmt, const char *label);
DB_Status db_stmt_set_principal(DB_Stmt *stmt, const char *principal);

/* Transactions */
DB_Status db_begin     (DB *db, DB_Tx_Mode mode, DB_Tx **out_tx);
/* db_begin with the transaction's label and principal set (NULL keeps the handle's): one call
 * instead of three per request. Since ABI 1.7. */
DB_Status db_begin_as  (DB *db, DB_Tx_Mode mode, const char *label, const char *principal, DB_Tx **out_tx);
DB_Status db_tx_execute(DB_Tx *tx, const char *sql);
DB_Status db_tx_query  (DB_Tx *tx, const char *sql, DB_Result **out_result);
DB_Status db_tx_get    (DB_Tx *tx, DB_Slice key, DB_Value *out_value);  /* valid for the transaction */
DB_Status db_tx_put    (DB_Tx *tx, DB_Slice key, DB_Slice value);
DB_Status db_tx_delete (DB_Tx *tx, DB_Slice key);
DB_Status db_tx_insert (DB_Tx *tx, DB_Slice collection, DB_Slice value, DB_Slice *out_key);  /* bare id, valid for the transaction; since ABI 1.1 */
DB_Status db_tx_prepare(DB_Tx *tx, const char *sql, DB_Stmt **out_stmt);
DB_Status db_commit    (DB_Tx *tx);                     /* releases the handle */
DB_Status db_rollback  (DB_Tx *tx);                     /* releases the handle */

/* Results */
DB_Status   db_result_next        (DB_Result *r);       /* DB_ROW or DB_DONE */
uint32_t    db_result_column_count(DB_Result *r);
const char *db_result_column_name (DB_Result *r, uint32_t col);
DB_Status   db_result_value       (DB_Result *r, uint32_t col, DB_Value *out);   /* valid until next/free */
DB_Status   db_result_row_json    (DB_Result *r, DB_Slice *out_json);            /* row as a JSON object */
/* The next rows, at most max_rows, as one JSON array (valid until the next call on the result):
 * DB_ROW with at least one row, DB_DONE with "[]" at the end. A result read inside a transaction
 * its caller may write in returns one row per call. Since ABI 1.8. */
DB_Status   db_result_rows_json   (DB_Result *r, uint32_t max_rows, DB_Slice *out_json);
DB_Status   db_result_free        (DB_Result *r);

/* Values */
DB_Status db_value_copy   (const DB_Value *src, DB_Value *out_owned);
void      db_value_free   (DB_Value *owned);
DB_Status db_value_to_json(DB *db, const DB_Value *v, DB_Slice *out_text);  /* thread's output buffer, see db_get */
DB_Status db_json_get     (const DB_Value *doc, const char *path, DB_Value *out);  /* nested field by dot path */

/* Asynchronous jobs: the engine's own worker pool, identical semantics in every binding.
 * The completion runs on a worker thread. `result` is NULL for scripts without rows; when
 * non-NULL the callback owns it: iterate it there (db_result_next/row_json) and free it. */
typedef void (*DB_Completion)(void *ctx, DB_Status status, DB_Result *result);
typedef struct { uint32_t workers, queued, running; uint64_t submitted, completed, cancelled; } DB_Pool_Stats;

DB_Status db_pool_start(DB *db, uint32_t threads);      /* 0 = one worker per core (min 2); auto-started by db_submit */
DB_Status db_pool_stop (DB *db);                        /* cancels queued jobs, waits for running ones; db_close does this */
DB_Status db_submit    (DB *db, const char *sql, const DB_Value *params, uint32_t nparams,
                        DB_Completion done, void *ctx, uint64_t *out_job);
DB_Status db_cancel    (DB *db, uint64_t job);          /* queued: completes with DB_ERR_INTERRUPTED; running: interrupted */
DB_Status db_pool_stats(DB *db, DB_Pool_Stats *out);

/* Maintenance */
DB_Status db_analyze(DB *db);
DB_Status db_check  (DB *db, DB_Slice *out_report);     /* JSON report, in the thread's output buffer (see db_get);
                                                           DB_ERR_CORRUPT if problems were found */
DB_Status db_compact(DB *db, const char *dest_path);    /* the records into a new file: DB_ERR_EXISTS when dest_path is there
                                                           already; a copy that fails leaves no file */
DB_Status db_checkpoint(DB *db);                        /* WAL mode: write every logged page into the file and empty the log
                                                           (emptied only once no reader holds a snapshot). Since ABI 1.3. */

/* ---- Files of one program: one file, streams, versions (ABI 1.13) ----
 *
 * db_open_file opens a database as a program's own file, the way a document is opened: it is
 * open in one place at a time (DB_ERR_BUSY at once when it is open elsewhere, by db_open too),
 * the lock is on the file itself, and no file is made beside it. `version`: the version of the
 * file to open (db_version_list); 0, its default one. The options are db_open's; streams and
 * versions need commits straight to the file (DB_MODE_DEFAULT or DB_MODE_DURABLE). */
DB_Status db_open_file(const char *path, const DB_Options *options, uint64_t version, DB **out_db);

/* The file's pages, those of them that are free (to be used again, or dropped by
 * db_compact), and the size of a page. Any out-parameter may be NULL. */
DB_Status db_file_usage(DB *db, uint64_t *out_pages, uint64_t *out_free_pages, uint32_t *out_page_size);

/* Streams. A stream is bytes of any size that belong to a record: the record `key`
 * ("collection:id") has any number of them, each under a name (the empty name for its only or
 * main one). The bytes are kept raw in the file, outside the records' tree: reading and
 * writing them costs what reading and writing a file does, and inserting or removing in the
 * middle moves no byte. A stream changes with its transaction, like a record: readers see it
 * as last committed, a rollback or a crash leaves it as it was, and a record's delete takes
 * its streams along. A write transaction changes streams; the record must be there.
 *
 * A DB_Stream is good until db_stream_close or the end of its transaction, whichever is first.
 * db_stream_read, db_stream_view, db_stream_size and db_stream_put may be called from any
 * number of threads at once; every other call on the transaction or its streams is made by
 * one thread at a time, while none of those four runs (a read may fetch a part of a long
 * stream's map from the transaction). To write one stream from several threads:
 * db_stream_prepare the range (or db_stream_reserve and db_stream_append the room) on one,
 * then db_stream_put from all. A stream's name is UTF-8 with no zero byte. */
DB_Status db_stream_open    (DB_Tx *tx, DB_Slice key, DB_Slice name, DB_Stream **out_stream);
DB_Status db_stream_close   (DB_Stream *stream);
DB_Status db_stream_size    (DB_Stream *stream, uint64_t *out_size);
DB_Status db_stream_read    (DB_Stream *stream, uint64_t offset, void *buffer, size_t length,
                             size_t *out_read);             /* fewer than `length` at the stream's end */
DB_Status db_stream_view    (DB_Stream *stream, uint64_t offset, DB_Slice *out_view,
                             uint64_t *out_hole);           /* the bytes where the file is mapped, with no copy: as many as lie
                                                               in one piece from `offset`; or out_hole zeros that were never
                                                               written and are nowhere; both empty at the end. Readable until
                                                               db_close, the stream's bytes until the transaction ends. */
DB_Status db_stream_write   (DB_Stream *stream, uint64_t offset, DB_Slice data);  /* the stream grows to hold it; a gap is zeros */
DB_Status db_stream_append  (DB_Stream *stream, DB_Slice data, uint64_t *out_offset);
DB_Status db_stream_prepare (DB_Stream *stream, uint64_t offset, uint64_t length); /* a place for these bytes that db_stream_put
                                                               may write; what they hold until then is not defined */
DB_Status db_stream_put     (DB_Stream *stream, uint64_t offset, DB_Slice data,
                             int32_t *out_written);         /* writes bytes this transaction wrote or prepared before, and
                                                               changes nothing else; *out_written 0 and nothing done when
                                                               some of them are not */
DB_Status db_stream_insert  (DB_Stream *stream, uint64_t offset, DB_Slice data);  /* what was at `offset` and after moves up */
DB_Status db_stream_remove  (DB_Stream *stream, uint64_t offset, uint64_t length); /* what came after moves down */
DB_Status db_stream_truncate(DB_Stream *stream, uint64_t size);                   /* longer: zeros that take no space */
DB_Status db_stream_reserve (DB_Stream *stream, uint64_t size);                   /* room to reach `size` by appending, in one piece */
DB_Status db_stream_delete  (DB_Tx *tx, DB_Slice key, DB_Slice name);             /* DB_ERR_NOT_FOUND when there is none */
DB_Status db_stream_list    (DB_Tx *tx, DB_Slice key, DB_Slice *out_json);        /* [{"name":"","size":1024}, ...] in the thread's
                                                                                     output buffer (see db_get) */

/* Versions. A file holds any number of versions of itself, each a whole state of its records
 * and streams; a handle is on one of them (db_open_file's `version`). A version made from
 * another shares everything the two have in common, so it costs what differs. A version that
 * another was made from is frozen: writes to it are refused with DB_ERR_READONLY. A file no
 * version was made in has one, number 1, "main".
 *
 * db_version_create makes a version from the one the transaction is on and the transaction
 * goes on in the new one: what it has changed and not committed belongs to the new version,
 * and the one it was on stays as last committed. One per transaction; after the commit the
 * handle is on the new version. db_version_delete frees what only that version held; the
 * default version and the one that is open cannot be deleted. The JSON is in the thread's
 * output buffer (see db_get):
 *   db_version_list:    [{"number":1,"name":"main","parent":0,"created":1798329600000,
 *                         "default":true,"frozen":false,"current":true}, ...]
 *   db_version_changes: [{"collection":"c","id":"x","change":"added"|"removed"|"changed"}, ...]
 *                       from version `from` to version `to`, with "stream":"name" when it is a
 *                       stream of the record that differs; 0 names the version the transaction
 *                       is on as the transaction has it now, a number a version as committed. */
DB_Status db_version_list       (DB_Tx *tx, DB_Slice *out_json);
DB_Status db_version_create     (DB_Tx *tx, DB_Slice name, uint64_t *out_number);
DB_Status db_version_delete     (DB_Tx *tx, uint64_t number);
DB_Status db_version_rename     (DB_Tx *tx, uint64_t number, DB_Slice name);
DB_Status db_version_set_default(DB_Tx *tx, uint64_t number);
DB_Status db_version_changes    (DB_Tx *tx, uint64_t from, uint64_t to, DB_Slice *out_json);

/* Commit journal and replication (file mode). With options.journal every commit appends its
 * written pages and new meta to <path>.journal (not a write-ahead log: the data file stays
 * the source of truth). A replica opened with options.replica reproduces the file by applying
 * entries in order. Entry format: see docs; split a db_journal_read buffer by the leading
 * uint32 length of each entry. */
DB_Status db_tx_set_payload(DB_Tx *tx, DB_Slice data);                       /* opaque bytes stored with the commit's entry (<= 64 MiB) */
DB_Status db_journal_info(DB *db, DB_Journal_Info *out);                      /* DB_ERR_INVALID_ARG when no journal */
DB_Status db_journal_read(DB *db, uint64_t after_txid, size_t max_bytes, DB_Slice *out);
                                                                              /* whole entries with txid > after_txid (at least one, ~max_bytes); empty = up to date;
                                                                                 DB_ERR_NOT_FOUND = after_txid predates the journal, re-seed from db_snapshot_copy.
                                                                                 Valid until the next journal call on db. */
DB_Status db_journal_apply(DB *db, DB_Slice entry, uint64_t *out_txid);       /* replica: apply one entry. DB_ERR_CONFLICT = not the next txid,
                                                                                 DB_ERR_BUSY = a local reader still needs an overwritten page (retry),
                                                                                 DB_ERR_DENIED = stale term, DB_ERR_CORRUPT = bad checksum */
DB_Status db_journal_truncate(DB *db, uint64_t keep_after_txid);             /* drop entries <= keep_after_txid */
DB_Status db_journal_set_term(DB *db, uint64_t term);                        /* promotion: entries carry the new term; must not go backwards */
DB_Status db_journal_entry_payload(DB_Slice entry, uint32_t page_size, DB_Slice *out_payload);  /* payload of one entry (points into entry) */
DB_Status db_journal_entry_changes(DB_Slice entry, uint32_t page_size, DB_Slice *out_changes);  /* change set of one entry (points into entry);
                                                                                                    DB_ERR_NOT_FOUND = the entry carries none. Since ABI 1.9. */

/* Change sets. A write transaction notes every record it stores or deletes, and whether it
 * changed the schema, the grants or the edges, when the handle has a commit hook or a journal
 * (nothing is kept otherwise). The set is the difference the commit made, per record, in the
 * order the records were first written: a record inserted and changed is an INSERT, one inserted
 * and deleted again is not there. Past 10,000 records a transaction's set names each collection
 * once (DB_CHANGE_COLLECTION) instead. A rolled-back statement leaves nothing in it. Since ABI 1.9. */
enum {
    DB_CHANGE_INSERT     = 1,
    DB_CHANGE_UPDATE     = 2,
    DB_CHANGE_DELETE     = 3,
    DB_CHANGE_COLLECTION = 4,   /* the collection's records changed; which ones is not listed */
    DB_CHANGE_SCHEMA     = 5,   /* collections, fields or indexes */
    DB_CHANGE_GRANTS     = 6,   /* grants or policies */
    DB_CHANGE_EDGES      = 7    /* LINK / UNLINK, or the edges of a deleted record */
};
enum { DB_CHANGE_ID_INTEGER = 1 };        /* DB_Change.flags: the id is a number (an ID INTEGER collection) */
enum { DB_CHANGES_DELETED_DOCS = 1 };     /* db_set_commit_hook: a delete carries the document it removed */

typedef struct {
    uint32_t kind;                        /* DB_CHANGE_* */
    uint32_t flags;                       /* DB_CHANGE_ID_INTEGER */
    DB_Slice collection;                  /* empty for SCHEMA, GRANTS, EDGES */
    DB_Slice id;                          /* the bare id as text; empty but for INSERT, UPDATE, DELETE */
    DB_Slice doc;                         /* DELETE with DB_CHANGES_DELETED_DOCS: the document it removed, JSON text */
} DB_Change;

/* Called once a commit is durable, on the committing thread, with its change set (valid during
 * the call). fn NULL removes the hook; flags (DB_CHANGES_DELETED_DOCS) apply from the next
 * transaction on to every set the handle keeps, the journal's included. */
typedef void (*DB_Commit_Fn)(void *ctx, uint64_t txid, DB_Slice changes);
DB_Status db_set_commit_hook(DB *db, DB_Commit_Fn fn, void *ctx, uint32_t flags);
/* The entry of a change set at *pos (0 to start), pointing into changes; DB_DONE at the end. */
DB_Status db_changes_next(DB_Slice changes, size_t *pos, DB_Change *out);
DB_Status db_snapshot_copy(DB *db, const char *dest_path, uint64_t *out_txid); /* physical copy of the file at a snapshot: the seed of a replica */

#ifdef __cplusplus
}
#endif

#endif /* EDBE_H */
