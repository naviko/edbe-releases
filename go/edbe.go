// Package edbe is the Go SDK of edbe, an embedded database: documents, relationships, search
// and permissions in one file. The package carries the compiled engine for each platform it
// supports, so `go get` is the whole installation; nothing of edbe is compiled.
//
//	db, err := edbe.Open("app.edbe")
//	defer db.Close()
//	db.Put("users:ada", map[string]any{"name": "Ada", "city": "Oslo"})
//	rows, err := db.Query("SELECT name FROM users WHERE city = ?", "Oslo")   // [map[name:Ada]]
//
// With cgo on (a C toolchain installed, Go's default then) the engine's static library is
// linked into the program: one binary that loads and writes nothing at run time. With
// CGO_ENABLED=0, or the build tag edbe_purego, the package is plain Go and loads the shared
// library it embeds (written once to the user's cache directory) or the one EDBE_LIBRARY
// names. Backend says which a program was built with.
//
// A DB may be used from many goroutines. A Tx belongs to the goroutine that began it, until
// Commit or Rollback, and so does every Stmt prepared on it and every Rows read from it: the
// goroutine stays on its OS thread meanwhile, as the engine requires.
package edbe

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

// The engine's statuses (DB_Status in edbe.h): Error.Status holds one of the negative ones.
const (
	StatusOK          = 0
	StatusRow         = 1
	StatusDone        = 2
	StatusNotFound    = -1
	StatusExists      = -2
	StatusInvalidArg  = -3
	StatusSyntax      = -4
	StatusSchema      = -5
	StatusNoIndex     = -6
	StatusConflict    = -7
	StatusBusy        = -8
	StatusReadOnly    = -9
	StatusIO          = -10
	StatusCorrupt     = -11
	StatusVersion     = -12
	StatusNoMem       = -13
	StatusLimit       = -14
	StatusTxState     = -15
	StatusInterrupted = -16
	StatusDenied      = -17
	StatusConstraint  = -18
	StatusInternal    = -99
)

// Each status's name, and the message an error carries when the engine gives none.
var statuses = map[int32][2]string{
	StatusOK:          {"DB_OK", ""},
	StatusRow:         {"DB_ROW", ""},
	StatusDone:        {"DB_DONE", ""},
	StatusNotFound:    {"DB_ERR_NOT_FOUND", "not found"},
	StatusExists:      {"DB_ERR_EXISTS", "exists already"},
	StatusInvalidArg:  {"DB_ERR_INVALID_ARG", "invalid argument"},
	StatusSyntax:      {"DB_ERR_SYNTAX", "syntax error"},
	StatusSchema:      {"DB_ERR_SCHEMA", "schema error"},
	StatusNoIndex:     {"DB_ERR_NO_INDEX", "no index for the query"},
	StatusConflict:    {"DB_ERR_CONFLICT", "conflict"},
	StatusBusy:        {"DB_ERR_BUSY", "the database is busy"},
	StatusReadOnly:    {"DB_ERR_READONLY", "read-only"},
	StatusIO:          {"DB_ERR_IO", "input/output error"},
	StatusCorrupt:     {"DB_ERR_CORRUPT", "the file is corrupt"},
	StatusVersion:     {"DB_ERR_VERSION", "incompatible engine version"},
	StatusNoMem:       {"DB_ERR_NOMEM", "out of memory"},
	StatusLimit:       {"DB_ERR_LIMIT", "a limit was exceeded"},
	StatusTxState:     {"DB_ERR_TX_STATE", "not possible in the transaction's state"},
	StatusInterrupted: {"DB_ERR_INTERRUPTED", "interrupted"},
	StatusDenied:      {"DB_ERR_DENIED", "permission denied"},
	StatusConstraint:  {"DB_ERR_CONSTRAINT", "a constraint refused the write"},
	StatusInternal:    {"DB_ERR_INTERNAL", "internal error"},
}

// Error is an engine error: its status (StatusConstraint, ...), the status's name
// (DB_ERR_CONSTRAINT, ...), its message and, for an error in SQL text, the byte offset it
// points at (-1 when none).
type Error struct {
	Status  int
	Name    string
	Message string
	Pos     int
}

func (e *Error) Error() string {
	if e.Message == "" {
		return e.Name
	}
	return e.Name + ": " + e.Message
}

// IsStatus reports whether err is an engine error with the given status.
func IsStatus(err error, status int) bool { return StatusOf(err) == status && status != 0 }

// StatusOf is the engine status of err, or 0 when err is not an engine error.
func StatusOf(err error) int {
	var e *Error
	if errors.As(err, &e) {
		return e.Status
	}
	return 0
}

// newError is the error of status st with the engine's message and position; a status the
// engine gave no message for gets the package's.
func newError(st int32, msg string, pos int32) *Error {
	s, ok := statuses[st]
	if !ok {
		s = [2]string{cStatusStr(st), ""}
	}
	if msg == "" {
		msg = s[1]
	}
	return &Error{Status: int(st), Name: s[0], Message: msg, Pos: int(pos)}
}

func errorOf(st int32, msg string) error { return newError(st, msg, -1) }

func dbClosed() error { return errorOf(StatusInvalidArg, "the database is closed") }

func txEnded() error { return errorOf(StatusTxState, "the transaction has ended") }

func checkOptionsSize() error {
	var o dbOptions
	cOptionsInit(&o)
	if uintptr(o.structSize) != unsafe.Sizeof(o) {
		return fmt.Errorf("edbe: the engine library's options are %d bytes, this package's %d: use the library of this package's release", o.structSize, unsafe.Sizeof(o))
	}
	return nil
}

// Options for Open. The zero value is the engine's defaults.
type Options struct {
	// Mode is what a commit promises: "default" (survives a process or OS crash: one fsync
	// per commit), "durable" (survives power loss: the drive's barrier per commit), "fast"
	// (the write-ahead log, no sync per commit; a power loss drops at most the commits since
	// the last checkpoint, never the file) or "custom" (Durability and WAL as given).
	Mode string
	// Durability is the "custom" mode's commit level: "full", "fsync", "relaxed" or "none"
	// ("" is the engine's default, "fsync").
	Durability string
	// WAL commits through the write-ahead log <path>.wal in "custom" mode. The log is a
	// property of the file: once switched on it stays on.
	WAL bool
	// WALCheckpointBytes is the log length that triggers a checkpoint; 0 = 16 MB.
	WALCheckpointBytes uint64
	ReadOnly           bool
	// NoCreate refuses to open a file that is not there.
	NoCreate bool
	// Exclusive refuses other processes.
	Exclusive bool
	// BusyTimeout is how long a writer waits for the writer slot: 0 is the engine's
	// default (5 s), a negative value fails at once.
	BusyTimeout time.Duration
	// PageSize is the page size of a new file; 0 = 4096.
	PageSize uint32
	// Limits; 0 = the engine's defaults.
	MaxDocumentBytes  uint64
	MaxQueryMemory    uint64
	MaxTxMemory       uint64
	MaxTraversalDepth uint32
	MaxSnapshots      uint32
	// Journal records every commit in <path>.journal for replicas and backups (file mode,
	// exclusive open). Replica makes the file change only through JournalApply.
	Journal bool
	Replica bool
	// Log receives the engine's log lines: level 0 error, 1 warning, 2 info, 3 debug. It is
	// called on engine threads.
	Log func(level int, message string)
}

// DB is an open database.
type DB struct {
	life  sync.RWMutex // shared by calls, exclusive to Close
	h     unsafe.Pointer
	mu    sync.Mutex
	stmts map[*Stmt]struct{} // prepared on the DB: finalized by Close
	// db_insert's and db_check's outputs belong to the handle until its next call, and
	// db_journal_read's until its next journal call: each call and its copy are one section
	bufMu, journalMu sync.Mutex
	logID            uintptr
	commitIDs        []uintptr // every hook set: a commit under way may still call an earlier one
}

// Tx is a transaction, from Begin or BeginAs.
type Tx struct {
	h                unsafe.Pointer
	db               *DB
	done             bool
	write            bool
	label, principal string
	stmts            []*Stmt // prepared on the transaction: finalized when it ends
}

// Stmt is a prepared statement, from Prepare. One from DB.Prepare may be used from any
// goroutine (one call at a time) until Close or the DB's Close; one from Tx.Prepare belongs to
// the transaction's goroutine and is closed when the transaction ends.
type Stmt struct {
	mu       sync.Mutex
	h        unsafe.Pointer
	db       *DB
	tx       *Tx // nil for a statement of the DB
	pin      runtime.Pinner
	stepping bool // a DB statement between its first Step and its end holds its thread
	// ExecMany's batch, kept between calls: every value's bytes in one buffer, one DB_Value each
	batchBuf  []byte
	batchVals []dbValue
	batchOffs []int
}

// Key is a record address ("users:ada") bound as a key value: what GET, PUT, DELETE and LINK
// take, and what a traversal starts from.
type Key string

// Backend is how the engine is reached: "static" (linked in through cgo) or "purego" (the
// shared library, loaded at run time).
func Backend() string { return backend }

// Version is the engine's version, e.g. "0.1.1".
func Version() string {
	if load() != nil {
		return ""
	}
	return cVersion()
}

// ABIVersion is the engine's C ABI version.
func ABIVersion() (major, minor int) {
	if load() != nil {
		return 0, 0
	}
	v := cABIVersion()
	return int(v >> 16), int(v & 0xffff)
}

var (
	logs   sync.Map // log id -> func(int, string)
	logSeq atomic.Uintptr
)

func goLog(ctx uintptr, level int32, msg string) {
	if f, ok := logs.Load(ctx); ok {
		f.(func(int, string))(int(level), msg)
	}
}

// Open opens or creates a database file; ":memory:" is a database that lives only in this
// process.
func Open(path string, options ...Options) (*DB, error) {
	if err := load(); err != nil {
		return nil, err
	}
	var o dbOptions
	cOptionsInit(&o)
	var opt Options
	if len(options) > 0 {
		opt = options[0]
	}
	switch opt.Mode {
	case "", "default":
		o.mode = 1
	case "durable":
		o.mode = 2
	case "fast":
		o.mode = 3
	case "custom":
		o.mode = 0
	default:
		return nil, errorOf(StatusInvalidArg, fmt.Sprintf("unknown mode %q (default, durable, fast or custom)", opt.Mode))
	}
	if opt.Mode != "custom" && (opt.Durability != "" || opt.WAL) {
		return nil, errorOf(StatusInvalidArg, "Durability and WAL are set only in mode \"custom\"")
	}
	switch opt.Durability {
	case "":
	case "full":
		o.durability = 0
	case "relaxed":
		o.durability = 1
	case "none":
		o.durability = 2
	case "fsync":
		o.durability = 3
	default:
		return nil, errorOf(StatusInvalidArg, fmt.Sprintf("unknown durability %q (full, fsync, relaxed or none)", opt.Durability))
	}
	flag := func(b bool) uint8 {
		if b {
			return 1
		}
		return 0
	}
	o.wal = flag(opt.WAL)
	o.readOnly = flag(opt.ReadOnly)
	o.createIfMissing = flag(!opt.NoCreate)
	o.exclusive = flag(opt.Exclusive)
	o.journal = flag(opt.Journal)
	o.replica = flag(opt.Replica)
	if opt.WALCheckpointBytes != 0 {
		o.walCheckpointBytes = opt.WALCheckpointBytes
	}
	switch {
	case opt.BusyTimeout < 0:
		o.busyTimeoutMs = 0
	case opt.BusyTimeout > 0:
		o.busyTimeoutMs = uint32(max(1, opt.BusyTimeout.Milliseconds()))
	}
	if opt.PageSize != 0 {
		o.pageSize = opt.PageSize
	}
	if opt.MaxDocumentBytes != 0 {
		o.maxDocumentBytes = opt.MaxDocumentBytes
	}
	if opt.MaxQueryMemory != 0 {
		o.maxQueryMemory = opt.MaxQueryMemory
	}
	if opt.MaxTxMemory != 0 {
		o.maxTxMemory = opt.MaxTxMemory
	}
	if opt.MaxTraversalDepth != 0 {
		o.maxTraversalDepth = opt.MaxTraversalDepth
	}
	if opt.MaxSnapshots != 0 {
		o.maxSnapshots = opt.MaxSnapshots
	}
	var logID uintptr
	if opt.Log != nil {
		logID = logSeq.Add(1)
		logs.Store(logID, opt.Log)
		cSetLog(&o, logID)
	}
	p := cstr(path)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var h unsafe.Pointer
	if st := cOpen(&p[0], &o, &h); st < 0 {
		if logID != 0 {
			logs.Delete(logID)
		}
		return nil, newError(st, cErrmsg(nil), -1)
	}
	return &DB{h: h, logID: logID}, nil
}

// enter pins the handle through the native call and any error or result copy.
// Never wait for Close here: a worker that Close drains can call back into Go.
func (db *DB) enter() error {
	if !db.life.TryRLock() {
		return errorOf(StatusBusy, "the database is closing")
	}
	if db.h == nil {
		db.life.RUnlock()
		return dbClosed()
	}
	return nil
}

// Close releases idle statements and the database. An active call, transaction
// or reader returns StatusBusy. The caller can retry once the work has ended.
func (db *DB) Close() error {
	if !db.life.TryLock() {
		return errorOf(StatusBusy, "the database is in use")
	}
	defer db.life.Unlock()
	if db.h == nil {
		return nil
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := db.closeStatements(); err != nil {
		return err
	}
	if st := cClose(db.h); st < 0 {
		return db.err(st)
	}
	db.h = nil
	if db.logID != 0 {
		logs.Delete(db.logID)
	}
	for _, id := range db.commitIDs {
		commits.Delete(id)
	}
	db.commitIDs = nil
	return nil
}

// A statement can hold its lock across a reader or inside a callback.
// Close must not wait on either, even when called from the same goroutine.
func (db *DB) closeStatements() error {
	db.mu.Lock()
	defer db.mu.Unlock()
	for s := range db.stmts {
		if !s.mu.TryLock() {
			return errorOf(StatusBusy, "a statement is in use")
		}
		if s.stepping {
			s.mu.Unlock()
			return errorOf(StatusBusy, "a statement is stepping")
		}
		s.finalizeLocked()
		s.mu.Unlock()
		delete(db.stmts, s)
	}
	return nil
}

// call runs fn on a locked thread with the handle, or says the database is closed.
func (db *DB) call(fn func(h unsafe.Pointer) int32) error {
	if err := db.enter(); err != nil {
		return err
	}
	defer db.life.RUnlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if st := fn(db.h); st < 0 {
		return db.err(st)
	}
	return nil
}

// Query runs one statement, `?` bound to params in order, and returns its rows.
func (db *DB) Query(sql string, params ...any) ([]map[string]any, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	return db.run(sql, params)
}

// JSONQuerier is the query operation QueryAs uses. Both *DB and *Tx implement it.
type JSONQuerier interface {
	QueryJSON(sql string, params ...any) (json.RawMessage, error)
}

// QueryAs decodes the result directly into a slice of T using encoding/json.
// For a struct, match the selected columns with field names or json tags.
// An empty result gives an empty slice. A query or decoding error gives a nil slice.
func QueryAs[T any](q JSONQuerier, sql string, params ...any) ([]T, error) {
	text, err := q.QueryJSON(sql, params...)
	if err != nil {
		return nil, err
	}
	rows := []T{}
	if len(text) > 0 {
		if err := json.Unmarshal(text, &rows); err != nil {
			return nil, err
		}
	}
	return rows, nil
}

// QueryJSON is Query returning the rows as the text of one JSON array.
func (db *DB) QueryJSON(sql string, params ...any) (json.RawMessage, error) {
	if err := db.enter(); err != nil {
		return nil, err
	}
	defer db.life.RUnlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	s, err := db.prepare(sql)
	if err != nil {
		return nil, err
	}
	defer cStmtFinalize(s)
	text, err := runStmt(s, params, db.last)
	return copyJSON(text), err
}

// Execute runs a statement with params, or a script of several statements without.
func (db *DB) Execute(sql string, params ...any) error {
	if len(params) == 0 {
		q := cstr(sql)
		return db.call(func(h unsafe.Pointer) int32 { return cExecute(h, &q[0]) })
	}
	_, err := db.Query(sql, params...)
	return err
}

// Rows runs one statement and reads its rows one at a time: for a result too large to hold.
// The goroutine stays on its thread until Close.
func (db *DB) Rows(sql string, params ...any) (*Rows, error) {
	if err := db.enter(); err != nil {
		return nil, err
	}
	defer db.life.RUnlock()
	runtime.LockOSThread()
	s, err := db.prepare(sql)
	runtime.UnlockOSThread()
	if err != nil {
		return nil, err
	}
	stmt := &Stmt{h: s, db: db}
	return stmt.rows(params, true)
}

// Put writes doc at the address key ("users:ada"), created or replaced. doc is anything
// encoding/json encodes, or JSON text as a string, []byte or json.RawMessage; text or bytes
// that are not JSON are stored as a bytes value.
func (db *DB) Put(key string, doc any) error {
	_, err := db.Query("PUT ? ?", key, putDoc(doc))
	return noPos(err)
}

// Get reads the record at key, with its id; nil when there is none.
func (db *DB) Get(key string) (map[string]any, error) { return first(db.Query("GET ?", key)) }

// Delete removes the record at key (StatusNotFound when there is none).
func (db *DB) Delete(key string) error {
	k := []byte(key)
	err := db.call(func(h unsafe.Pointer) int32 { return cDelete(h, sliceOf(k)) })
	runtime.KeepAlive(k)
	return noPos(err)
}

// GetRaw reads the document stored at key as JSON text, without a statement (and without
// the id Get adds). found is false when there is none.
func (db *DB) GetRaw(key string) (value []byte, found bool, err error) {
	if err := db.enter(); err != nil {
		return nil, false, err
	}
	defer db.life.RUnlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	k := []byte(key)
	var v dbValue
	st := cGet(db.h, sliceOf(k), &v)
	runtime.KeepAlive(k)
	if st == StatusNotFound {
		return nil, false, nil
	}
	if st < 0 {
		return nil, false, noPos(db.err(st))
	}
	return db.rawOf(&v)
}

// PutRaw stores a document, JSON text, at key without a statement.
func (db *DB) PutRaw(key string, value []byte) error {
	k := []byte(key)
	err := db.call(func(h unsafe.Pointer) int32 { return cPut(h, sliceOf(k), sliceOf(value)) })
	runtime.KeepAlive(k)
	runtime.KeepAlive(value)
	return noPos(err)
}

// Insert adds doc to collection with a generated id, and returns the id: a string, or an
// int64 in an ID INTEGER collection.
func (db *DB) Insert(collection string, doc any) (any, error) {
	if !ident.MatchString(collection) {
		return nil, errorOf(StatusInvalidArg, "not a collection name: "+collection)
	}
	row, err := first(db.Query("INSERT INTO "+collection+" (doc) VALUES (?)", asDoc(doc)))
	if err != nil || row == nil {
		return nil, err
	}
	return row["id"], nil
}

// InsertRaw adds a document (JSON text) to collection with a generated id, without a
// statement, and returns the id as text.
func (db *DB) InsertRaw(collection string, doc []byte) (string, error) {
	c := []byte(collection)
	var out dbSlice
	var id string
	db.bufMu.Lock()
	defer db.bufMu.Unlock()
	err := db.call(func(h unsafe.Pointer) int32 {
		st := cInsert(h, sliceOf(c), sliceOf(doc), &out)
		id = string(bytesOf(out))
		return st
	})
	runtime.KeepAlive(c)
	runtime.KeepAlive(doc)
	return id, noPos(err)
}

// SetLabel sets the label every later transaction on the handle runs under, for every
// goroutine; "" clears it. A trusted, host-level call: statements cannot change a label.
func (db *DB) SetLabel(label string) error { return db.setName(cSetLabel, label) }

// SetPrincipal sets the record key of the acting end user ("users:42") for every later
// transaction on the handle; row-level policies read it as @principal. "" clears it.
func (db *DB) SetPrincipal(principal string) error { return db.setName(cSetPrincipal, principal) }

// Label is the handle's label ("" when none).
func (db *DB) Label() string { return db.getName(cGetLabel) }

// Principal is the handle's principal ("" when none).
func (db *DB) Principal() string { return db.getName(cGetPrincipal) }

func (db *DB) getName(fn func(unsafe.Pointer) string) string {
	if err := db.enter(); err != nil {
		return ""
	}
	defer db.life.RUnlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	return fn(db.h)
}

func (db *DB) setName(fn func(unsafe.Pointer, *byte) int32, name string) error {
	p, err := cName(name)
	if err != nil {
		return err
	}
	err = db.call(func(h unsafe.Pointer) int32 { return fn(h, p) })
	runtime.KeepAlive(p)
	return err
}

// Begin starts a transaction, a write transaction when write is true. The goroutine stays on
// its thread until Commit or Rollback.
func (db *DB) Begin(write bool) (*Tx, error) { return db.begin(write, false, "", "") }

// BeginAs is Begin with the transaction's label and principal set: what a server does for
// each request. An empty label or principal keeps the handle's.
func (db *DB) BeginAs(write bool, label, principal string) (*Tx, error) {
	return db.begin(write, true, label, principal)
}

func (db *DB) begin(write, as bool, label, principal string) (*Tx, error) {
	var l, p *byte
	if as {
		var err error
		if l, err = cName(label); err != nil {
			return nil, err
		}
		if p, err = cName(principal); err != nil {
			return nil, err
		}
	}
	if err := db.enter(); err != nil {
		return nil, err
	}
	runtime.LockOSThread()
	mode := int32(0)
	if write {
		mode = 1
	}
	var h unsafe.Pointer
	var st int32
	if as {
		st = cBeginAs(db.h, mode, l, p, &h)
	} else {
		st = cBegin(db.h, mode, &h)
	}
	runtime.KeepAlive(l)
	runtime.KeepAlive(p)
	if st < 0 {
		err := db.err(st)
		db.life.RUnlock()
		runtime.UnlockOSThread()
		return nil, err
	}
	tx := &Tx{h: h, db: db, write: write}
	if as {
		tx.label, tx.principal = label, principal
	}
	return tx, nil
}

// Prepare parses a statement once for many runs (Stmt.Query, Exec, RunMany).
func (db *DB) Prepare(sql string) (*Stmt, error) {
	if err := db.enter(); err != nil {
		return nil, err
	}
	defer db.life.RUnlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	h, err := db.prepare(sql)
	if err != nil {
		return nil, err
	}
	s := &Stmt{h: h, db: db}
	db.mu.Lock()
	if db.stmts == nil {
		db.stmts = map[*Stmt]struct{}{}
	}
	db.stmts[s] = struct{}{}
	db.mu.Unlock()
	return s, nil
}

func (db *DB) prepare(sql string) (unsafe.Pointer, error) {
	q := cstr(sql)
	var h unsafe.Pointer
	if st := cPrepare(db.h, &q[0], &h); st < 0 {
		return nil, db.err(st)
	}
	return h, nil
}

// Interrupt makes the statement running on the handle, in any transaction, stop with
// StatusInterrupted. Safe from any goroutine.
func (db *DB) Interrupt() {
	if db.enter() == nil {
		cInterrupt(db.h)
		db.life.RUnlock()
	}
}

// Stats are the engine's counters since the handle opened or StatsReset.
type Stats struct {
	PageReads, PageWrites                uint64
	CollectionScans, IndexSeeks          uint64
	Queries, QueryNsTotal                uint64
	TxCommits, TxRollbacks, TxNsTotal    uint64
	PagesReclaimed, PagesFree, FileBytes uint64
	ActiveReaders, OldestSnapshotTx      uint64
}

// Stats reads the engine's counters.
func (db *DB) Stats() (Stats, error) {
	var s dbStats
	err := db.call(func(h unsafe.Pointer) int32 { return cStats(h, &s) })
	return Stats{
		PageReads: s.pageReads, PageWrites: s.pageWrites,
		CollectionScans: s.collectionScans, IndexSeeks: s.indexSeeks,
		Queries: s.queries, QueryNsTotal: s.queryNsTotal,
		TxCommits: s.txCommits, TxRollbacks: s.txRollbacks, TxNsTotal: s.txNsTotal,
		PagesReclaimed: s.pagesReclaimed, PagesFree: s.pagesFree, FileBytes: s.fileBytes,
		ActiveReaders: s.activeReaders, OldestSnapshotTx: s.oldestSnapshotTx,
	}, err
}

// StatsReset zeroes the counters.
func (db *DB) StatsReset() {
	db.call(func(h unsafe.Pointer) int32 { cStatsReset(h); return 0 })
}

// IndexSeeks is the number of seeks one index served since open or StatsReset.
func (db *DB) IndexSeeks(index string) uint64 {
	n := cstr(index)
	var seeks uint64
	db.call(func(h unsafe.Pointer) int32 { seeks = cIndexSeeks(h, &n[0]); return 0 })
	return seeks
}

// Analyze refreshes the planner's statistics.
func (db *DB) Analyze() error { return db.call(cAnalyze) }

// Check verifies the whole file and returns the JSON report; a file with problems returns
// the report together with a StatusCorrupt error.
func (db *DB) Check() (json.RawMessage, error) {
	var report json.RawMessage
	db.bufMu.Lock()
	defer db.bufMu.Unlock()
	err := db.call(func(h unsafe.Pointer) int32 {
		var out dbSlice
		st := cCheck(h, &out)
		report = copyJSON(bytesOf(out))
		return st
	})
	return report, err
}

// Compact writes a compacted copy of the database to dest, at a snapshot.
func (db *DB) Compact(dest string) error {
	d := cstr(dest)
	return db.call(func(h unsafe.Pointer) int32 { return cCompact(h, &d[0]) })
}

// Checkpoint writes every logged page into the file and empties the write-ahead log (once no
// reader holds a snapshot that needs it); nothing for a file without a log.
func (db *DB) Checkpoint() error { return db.call(cCheckpoint) }

// ---------------------------------------------------------------------------
// Journal and replication

// JournalInfo describes the commit journal.
type JournalInfo struct {
	Generation [16]byte // changes when the journal restarts: a replica then needs a new seed
	BaseTxid   uint64   // entries start at BaseTxid+1
	LastTxid   uint64   // BaseTxid when empty
	Bytes      uint64
	Term       uint64 // the writer's term (JournalSetTerm)
	Entries    uint64
	PageSize   uint32
}

// JournalInfo describes the handle's commit journal (StatusInvalidArg when it has none).
func (db *DB) JournalInfo() (JournalInfo, error) {
	var ji dbJournalInfo
	err := db.call(func(h unsafe.Pointer) int32 { return cJournalInfo(h, &ji) })
	return JournalInfo{Generation: ji.generation, BaseTxid: ji.baseTxid, LastTxid: ji.lastTxid,
		Bytes: ji.bytes, Term: ji.term, Entries: ji.entries, PageSize: ji.pageSize}, err
}

// JournalRead returns whole entries with a txid past after: at least one when there is one,
// about maxBytes. Empty means up to date; StatusNotFound means after predates the journal,
// and the reader needs a new seed (SnapshotCopy). SplitJournal splits the buffer.
func (db *DB) JournalRead(after uint64, maxBytes int) ([]byte, error) {
	var buf []byte
	db.journalMu.Lock()
	defer db.journalMu.Unlock()
	err := db.call(func(h unsafe.Pointer) int32 {
		var out dbSlice
		st := cJournalRead(h, after, uintptr(max(0, maxBytes)), &out)
		if st >= 0 && out.length > 0 {
			buf = append([]byte(nil), bytesOf(out)...)
		}
		return st
	})
	return buf, err
}

// JournalApply applies one entry to a replica and returns its txid. StatusConflict: not the
// next txid; StatusBusy: a local reader still needs a page the entry overwrites (retry);
// StatusDenied: a stale term; StatusCorrupt: a bad checksum.
func (db *DB) JournalApply(entry []byte) (uint64, error) {
	if len(entry) == 0 {
		return 0, errorOf(StatusInvalidArg, "an empty journal entry")
	}
	var txid uint64
	err := db.call(func(h unsafe.Pointer) int32 { return cJournalApply(h, sliceOf(entry), &txid) })
	runtime.KeepAlive(entry)
	return txid, err
}

// JournalTruncate drops the entries up to and including keepAfter.
func (db *DB) JournalTruncate(keepAfter uint64) error {
	return db.call(func(h unsafe.Pointer) int32 { return cJournalTruncate(h, keepAfter) })
}

// JournalSetTerm makes later entries carry a new writer term (a promotion); it must not go
// backwards.
func (db *DB) JournalSetTerm(term uint64) error {
	return db.call(func(h unsafe.Pointer) int32 { return cJournalSetTerm(h, term) })
}

// SnapshotCopy writes a copy of the file at a snapshot to dest and returns the snapshot's
// txid: the seed of a replica.
func (db *DB) SnapshotCopy(dest string) (uint64, error) {
	d := cstr(dest)
	var txid uint64
	err := db.call(func(h unsafe.Pointer) int32 { return cSnapshotCopy(h, &d[0], &txid) })
	return txid, err
}

// SplitJournal splits a JournalRead buffer into its entries.
func SplitJournal(buf []byte) [][]byte {
	var out [][]byte
	for len(buf) >= 4 {
		n := int(le32(buf))
		if n < 4 || n > len(buf) {
			break
		}
		out = append(out, buf[:n:n])
		buf = buf[n:]
	}
	return out
}

// JournalEntryTxid reads the txid and the writer's term of one entry.
func JournalEntryTxid(entry []byte) (txid, term uint64) {
	if len(entry) < 24 {
		return 0, 0
	}
	return le64(entry[8:]), le64(entry[16:])
}

// JournalEntryPayload is the payload a commit recorded with Tx.SetPayload, a part of entry
// (nil when none). pageSize is the journal's (JournalInfo.PageSize).
func JournalEntryPayload(entry []byte, pageSize uint32) ([]byte, error) {
	if err := load(); err != nil {
		return nil, err
	}
	if len(entry) == 0 {
		return nil, errorOf(StatusInvalidArg, "an empty journal entry")
	}
	var out dbSlice
	st := cJournalEntryPayload(sliceOf(entry), pageSize, &out)
	runtime.KeepAlive(entry)
	if st < 0 {
		return nil, errorOf(st, "")
	}
	if out.length == 0 {
		return nil, nil
	}
	off := uintptr(out.data) - uintptr(unsafe.Pointer(&entry[0]))
	return entry[off : off+out.length : off+out.length], nil
}

// Change is one entry of a commit's change set: a record inserted, updated or deleted, a
// collection whose records changed without being listed (past 10,000 records in one
// transaction), or the schema, the grants or the edges changed.
type Change struct {
	Kind       string          // "insert", "update", "delete", "collection", "schema", "grants" or "edges"
	Collection string          // "" for schema, grants and edges
	ID         string          // the bare id as text; "" but for insert, update and delete
	IntegerID  bool            // the id is a number (an ID INTEGER collection)
	Doc        json.RawMessage // a delete's document, with SetCommitHook(fn, true); else nil
}

var changeKinds = [...]string{1: "insert", 2: "update", 3: "delete", 4: "collection", 5: "schema", 6: "grants", 7: "edges"}

// decodeChanges copies a change set's entries into Go memory.
func decodeChanges(set dbSlice) ([]Change, error) {
	var out []Change
	var pos uintptr
	for {
		var c dbChange
		st := cChangesNext(set, &pos, &c)
		if st < 0 {
			return out, errorOf(st, "a damaged change set")
		}
		if st != StatusOK {
			return out, nil
		}
		ch := Change{
			Collection: string(bytesOf(c.collection)),
			ID:         string(bytesOf(c.id)),
			IntegerID:  c.flags&1 != 0,
		}
		if int(c.kind) < len(changeKinds) {
			ch.Kind = changeKinds[c.kind]
		}
		if c.doc.length > 0 {
			ch.Doc = json.RawMessage(append([]byte(nil), bytesOf(c.doc)...))
		}
		out = append(out, ch)
	}
}

// JournalEntryChanges is the change set a journal entry carries (nil when it carries none).
// pageSize is the journal's (JournalInfo.PageSize).
func JournalEntryChanges(entry []byte, pageSize uint32) ([]Change, error) {
	if err := load(); err != nil {
		return nil, err
	}
	if len(entry) == 0 {
		return nil, errorOf(StatusInvalidArg, "an empty journal entry")
	}
	var out dbSlice
	st := cJournalEntryChanges(sliceOf(entry), pageSize, &out)
	if st == StatusNotFound {
		return nil, nil
	}
	if st < 0 {
		return nil, errorOf(st, "")
	}
	changes, err := decodeChanges(out)
	runtime.KeepAlive(entry)
	return changes, err
}

var (
	commits   sync.Map // commit hook id -> func(uint64, []Change)
	commitSeq atomic.Uintptr
)

func goCommit(ctx uintptr, txid uint64, set dbSlice) {
	f, ok := commits.Load(ctx)
	if !ok {
		return
	}
	changes, _ := decodeChanges(set)
	f.(func(uint64, []Change))(txid, changes)
}

// SetCommitHook calls fn once each commit is durable, on the committing goroutine, with the
// commit's change set; nil removes it. deletedDocs makes a delete carry the document it
// removed, from the next transaction on (the journal's sets too). fn must not use the
// handle's transactions: the committing one has ended, but its goroutine is fn's.
func (db *DB) SetCommitHook(fn func(txid uint64, changes []Change), deletedDocs bool) error {
	var flags uint32
	if deletedDocs {
		flags = 1
	}
	var id uintptr
	if fn != nil {
		id = commitSeq.Add(1)
		commits.Store(id, fn)
	}
	err := db.call(func(h unsafe.Pointer) int32 {
		st := cSetCommitHook(h, id, flags)
		if st >= 0 && id != 0 {
			db.mu.Lock()
			db.commitIDs = append(db.commitIDs, id)
			db.mu.Unlock()
		}
		return st
	})
	if err != nil && id != 0 {
		commits.Delete(id)
	}
	return noPos(err)
}

func le32(b []byte) uint32 {
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
}

func le64(b []byte) uint64 { return uint64(le32(b)) | uint64(le32(b[4:]))<<32 }

// ---------------------------------------------------------------------------
// Worker pool

// PoolStats are the worker pool's counters.
type PoolStats struct {
	Workers, Queued, Running        uint32
	Submitted, Completed, Cancelled uint64
}

// PoolStart starts the engine's worker pool with threads workers (0: one per core, at least
// two). Submit starts it by itself.
func (db *DB) PoolStart(threads int) error {
	return db.call(func(h unsafe.Pointer) int32 { return cPoolStart(h, uint32(max(0, threads))) })
}

// PoolStop cancels the queued jobs and waits for the running ones; Close does this.
func (db *DB) PoolStop() error { return db.call(cPoolStop) }

// PoolStats reads the pool's counters.
func (db *DB) PoolStats() (PoolStats, error) {
	var ps dbPoolStats
	err := db.call(func(h unsafe.Pointer) int32 { return cPoolStats(h, &ps) })
	return PoolStats{Workers: ps.workers, Queued: ps.queued, Running: ps.running,
		Submitted: ps.submitted, Completed: ps.completed, Cancelled: ps.cancelled}, err
}

// Job is a statement running on the engine's worker pool, from Submit.
type Job struct {
	// ID names the job to Cancel.
	ID   uint64
	done chan struct{}
	rows []json.RawMessage
	err  error
}

var (
	jobs   sync.Map // ctx -> *Job
	jobSeq atomic.Uintptr
)

// Submit runs one statement with params on the engine's worker pool, in its own transaction,
// and returns at once.
func (db *DB) Submit(sql string, params ...any) (*Job, error) {
	j := &Job{done: make(chan struct{})}
	ctx := jobSeq.Add(1)
	values, pin, err := bindValues(params)
	defer pin.Unpin()
	if err != nil {
		return nil, err
	}
	var vp *dbValue
	if len(values) > 0 {
		vp = &values[0]
	}
	q := cstr(sql)
	jobs.Store(ctx, j)
	var id uint64
	if err := db.call(func(h unsafe.Pointer) int32 { return cSubmit(h, &q[0], vp, uint32(len(values)), ctx, &id) }); err != nil {
		jobs.Delete(ctx)
		return nil, err
	}
	j.ID = id
	return j, nil
}

// goJobDone receives a job's completion on an engine thread: it reads the rows and frees the
// result there, as the engine requires.
func goJobDone(ctx uintptr, status int32, result unsafe.Pointer) {
	v, ok := jobs.LoadAndDelete(ctx)
	if !ok {
		if result != nil {
			cResultFree(result)
		}
		return
	}
	j := v.(*Job)
	if result != nil {
		for status >= 0 {
			var out dbSlice
			st := cResultRowsJSON(result, 256, &out)
			if st < 0 {
				status = st
				break
			}
			var batch []json.RawMessage
			if err := json.Unmarshal(bytesOf(out), &batch); err != nil {
				j.err = errorOf(StatusInternal, "rows are not JSON: "+err.Error())
				break
			}
			j.rows = append(j.rows, batch...)
			if st == StatusDone {
				break
			}
		}
		cResultFree(result)
	}
	if status < 0 && j.err == nil {
		j.err = errorOf(status, "")
	}
	close(j.done)
}

// Done is closed when the job has finished.
func (j *Job) Done() <-chan struct{} { return j.done }

// Wait waits for the job and returns its rows.
func (j *Job) Wait() ([]map[string]any, error) {
	raw, err := j.WaitJSON()
	if err != nil {
		return nil, err
	}
	rows := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		m, err := decodeRow(r)
		if err != nil {
			return nil, err
		}
		rows = append(rows, m)
	}
	return rows, nil
}

// WaitJSON waits for the job and returns each row's JSON object.
func (j *Job) WaitJSON() ([]json.RawMessage, error) {
	<-j.done
	if j.err != nil {
		return nil, j.err
	}
	if j.rows == nil {
		return []json.RawMessage{}, nil
	}
	return j.rows, nil
}

// Cancel cancels a queued job (it finishes with StatusInterrupted) or interrupts a running
// one.
func (db *DB) Cancel(job uint64) error {
	return db.call(func(h unsafe.Pointer) int32 { return cCancel(h, job) })
}

// ---------------------------------------------------------------------------
// Transactions

// Query runs one statement in the transaction.
func (tx *Tx) Query(sql string, params ...any) ([]map[string]any, error) {
	if tx.done {
		return nil, txEnded()
	}
	return tx.run(sql, params)
}

// QueryJSON is Query returning the rows as the text of one JSON array.
func (tx *Tx) QueryJSON(sql string, params ...any) (json.RawMessage, error) {
	if tx.done {
		return nil, txEnded()
	}
	s, err := tx.prepare(sql)
	if err != nil {
		return nil, err
	}
	defer cStmtFinalize(s)
	text, err := runStmt(s, params, tx.last)
	return copyJSON(text), err
}

// Execute runs a statement with params, or a script without, in the transaction.
func (tx *Tx) Execute(sql string, params ...any) error {
	if tx.done {
		return txEnded()
	}
	if len(params) == 0 {
		q := cstr(sql)
		if st := cTxExecute(tx.h, &q[0]); st < 0 {
			return tx.err(st)
		}
		return nil
	}
	_, err := tx.run(sql, params)
	return err
}

// Rows runs one statement in the transaction and reads its rows one at a time.
func (tx *Tx) Rows(sql string, params ...any) (*Rows, error) {
	if tx.done {
		return nil, txEnded()
	}
	h, err := tx.prepare(sql)
	if err != nil {
		return nil, err
	}
	s := &Stmt{h: h, db: tx.db, tx: tx}
	return s.rows(params, true)
}

// Put, Get, Delete, GetRaw, PutRaw, Insert and InsertRaw as on DB, in the transaction.
func (tx *Tx) Put(key string, doc any) error {
	_, err := tx.Query("PUT ? ?", key, putDoc(doc))
	return noPos(err)
}

func (tx *Tx) Get(key string) (map[string]any, error) { return first(tx.Query("GET ?", key)) }

func (tx *Tx) Delete(key string) error {
	if tx.done {
		return txEnded()
	}
	k := []byte(key)
	st := cTxDelete(tx.h, sliceOf(k))
	runtime.KeepAlive(k)
	if st < 0 {
		return noPos(tx.err(st))
	}
	return nil
}

func (tx *Tx) GetRaw(key string) (value []byte, found bool, err error) {
	if tx.done {
		return nil, false, txEnded()
	}
	k := []byte(key)
	var v dbValue
	st := cTxGet(tx.h, sliceOf(k), &v)
	runtime.KeepAlive(k)
	if st == StatusNotFound {
		return nil, false, nil
	}
	if st < 0 {
		return nil, false, noPos(tx.err(st))
	}
	return tx.db.rawOf(&v)
}

func (tx *Tx) PutRaw(key string, value []byte) error {
	if tx.done {
		return txEnded()
	}
	k := []byte(key)
	st := cTxPut(tx.h, sliceOf(k), sliceOf(value))
	runtime.KeepAlive(k)
	runtime.KeepAlive(value)
	if st < 0 {
		return noPos(tx.err(st))
	}
	return nil
}

func (tx *Tx) Insert(collection string, doc any) (any, error) {
	if !ident.MatchString(collection) {
		return nil, errorOf(StatusInvalidArg, "not a collection name: "+collection)
	}
	row, err := first(tx.Query("INSERT INTO "+collection+" (doc) VALUES (?)", asDoc(doc)))
	if err != nil || row == nil {
		return nil, err
	}
	return row["id"], nil
}

func (tx *Tx) InsertRaw(collection string, doc []byte) (string, error) {
	if tx.done {
		return "", txEnded()
	}
	c := []byte(collection)
	var out dbSlice
	st := cTxInsert(tx.h, sliceOf(c), sliceOf(doc), &out)
	runtime.KeepAlive(c)
	runtime.KeepAlive(doc)
	if st < 0 {
		return "", noPos(tx.err(st))
	}
	return string(bytesOf(out)), nil
}

// SetLabel sets the label of this transaction only, over the handle's; "" clears it for the
// transaction.
func (tx *Tx) SetLabel(label string) error {
	if err := tx.setName(cTxSetLabel, label); err != nil {
		return err
	}
	tx.label = label
	return nil
}

// SetPrincipal sets the principal of this transaction only; "" clears it for the transaction.
func (tx *Tx) SetPrincipal(principal string) error {
	if err := tx.setName(cTxSetPrincipal, principal); err != nil {
		return err
	}
	tx.principal = principal
	return nil
}

// Label is the label set on this transaction by BeginAs or SetLabel ("" when none was).
func (tx *Tx) Label() string { return tx.label }

// Principal is the principal set on this transaction by BeginAs or SetPrincipal.
func (tx *Tx) Principal() string { return tx.principal }

// Writable reports whether this is a write transaction.
func (tx *Tx) Writable() bool { return tx.write }

func (tx *Tx) setName(fn func(unsafe.Pointer, *byte) int32, name string) error {
	if tx.done {
		return txEnded()
	}
	p, err := cName(name)
	if err != nil {
		return err
	}
	st := fn(tx.h, p)
	runtime.KeepAlive(p)
	if st < 0 {
		return tx.err(st)
	}
	return nil
}

// SetPayload records data (at most 64 MiB) with the commit's journal entry, for the readers
// of the journal (JournalEntryPayload); it replaces an earlier payload.
func (tx *Tx) SetPayload(data []byte) error {
	if tx.done {
		return txEnded()
	}
	st := cTxSetPayload(tx.h, sliceOf(data))
	runtime.KeepAlive(data)
	if st < 0 {
		return tx.err(st)
	}
	return nil
}

// Interrupt makes the statement running in this transaction stop with StatusInterrupted.
// Safe from any goroutine while the transaction is open.
func (tx *Tx) Interrupt() {
	if h := tx.h; h != nil && !tx.done {
		cTxInterrupt(h)
	}
}

// Prepare parses a statement for many runs in the transaction. Use it on the transaction's
// goroutine; it is closed when the transaction ends.
func (tx *Tx) Prepare(sql string) (*Stmt, error) {
	if tx.done {
		return nil, txEnded()
	}
	h, err := tx.prepare(sql)
	if err != nil {
		return nil, err
	}
	s := &Stmt{h: h, db: tx.db, tx: tx}
	tx.stmts = append(tx.stmts, s)
	return s, nil
}

func (tx *Tx) prepare(sql string) (unsafe.Pointer, error) {
	q := cstr(sql)
	var h unsafe.Pointer
	if st := cTxPrepare(tx.h, &q[0], &h); st < 0 {
		return nil, tx.err(st)
	}
	return h, nil
}

// Commit makes the transaction's writes durable and ends it.
func (tx *Tx) Commit() error { return tx.end(cCommit) }

// Rollback discards the transaction's writes and ends it.
func (tx *Tx) Rollback() error { return tx.end(cRollback) }

func (tx *Tx) end(fn func(unsafe.Pointer) int32) error {
	if tx.done {
		return txEnded()
	}
	for _, s := range tx.stmts {
		s.finalize()
	}
	tx.stmts = nil
	st := fn(tx.h)
	var err error
	if st < 0 {
		err = tx.db.err(st) // the transaction is gone: its message is on the handle
	}
	tx.done = true
	tx.h = nil
	tx.db.life.RUnlock()
	runtime.UnlockOSThread()
	return err
}

// ---------------------------------------------------------------------------
// Statements

// Query runs the statement once with params and returns its rows.
func (s *Stmt) Query(params ...any) ([]map[string]any, error) {
	text, err := s.QueryJSON(params...)
	if err != nil {
		return nil, err
	}
	return decodeRows(text)
}

// QueryJSON is Query returning the rows as the text of one JSON array.
func (s *Stmt) QueryJSON(params ...any) (json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.usable(); err != nil {
		return nil, err
	}
	if s.tx == nil {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
	}
	text, err := runStmt(s.h, params, s.last)
	return copyJSON(text), err
}

// RunJSON runs the statement once with params and returns its rows as the text of one JSON
// array, in the engine's memory: valid until the statement's next call, not copied. Use it
// on one goroutine.
func (s *Stmt) RunJSON(params ...any) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.usable(); err != nil {
		return nil, err
	}
	if s.tx == nil {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
	}
	return runStmt(s.h, params, s.last)
}

// Exec runs the statement once with params and discards its rows.
func (s *Stmt) Exec(params ...any) error {
	_, err := s.RunJSON(params...)
	return err
}

// RunMany runs the statement once for each list of parameters, in one call into the engine,
// and returns the rows of every run in order. Each list holds one value per placeholder; the
// lists are sent as JSON, so a value is what encoding/json makes of it (an object or array is
// bound as a document). A run that fails ends the call: on a DB the runs before it are
// committed, each by itself; in a transaction they are undone with it.
func (s *Stmt) RunMany(rows [][]any) ([]map[string]any, error) {
	if rows == nil {
		rows = [][]any{}
	}
	text, err := json.Marshal(rows)
	if err != nil {
		return nil, errorOf(StatusInvalidArg, "parameter lists: "+err.Error())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.usable(); err != nil {
		return nil, err
	}
	if s.tx == nil {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
	}
	var out dbSlice
	st := cStmtRunMany(s.h, sliceOf(text), &out)
	runtime.KeepAlive(text)
	if st < 0 {
		msg, pos := s.last()
		return nil, newError(st, msg, pos)
	}
	return decodeRows(bytesOf(out))
}

// ExecMany runs the statement once for each list of parameters and returns how many records
// the runs wrote: one for each INSERT, PUT and DELETE by key, what an UPDATE or DELETE FROM
// reports as affected. No rows are made and no JSON is written for the values: a number, text
// and []byte are handed to the engine as they are (a map, slice or struct is still bound as a
// document, through encoding/json). With `INSERT INTO c (a, b) VALUES (?, ?)` a record is
// written from its fields alone.
//
// Every list holds at most one value per placeholder. A run that fails ends the call, which
// then returns the count of the runs before it with the error: on a DB those are committed,
// each by itself; in a transaction they are undone with it.
func (s *Stmt) ExecMany(rows [][]any) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.usable(); err != nil {
		return 0, err
	}
	if s.tx == nil {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
	}
	const maxRows, maxBytes = 8192, 4 << 20
	var total int64
	for start := 0; start < len(rows); {
		// one batch: lists of one width, their values' bytes end to end in one buffer
		buf, offs := s.batchBuf[:0], s.batchOffs[:0]
		vals := s.batchVals[:0]
		width := len(rows[start])
		end := start
		for end < len(rows) && len(rows[end]) == width && end-start < maxRows && len(buf) < maxBytes {
			for i, p := range rows[end] {
				var typ byte
				var off, n int
				var err error
				if buf, off, n, typ, err = appendValue(buf, p); err != nil {
					s.batchBuf, s.batchOffs, s.batchVals = buf, offs, vals
					return total, errorOf(StatusInvalidArg, fmt.Sprintf("list %d, parameter %d: %v", end+1, i+1, err))
				}
				offs = append(offs, off)
				vals = append(vals, dbValue{length: uintptr(n), typ: uint32(typ)})
			}
			end++
		}
		buf = append(buf, 0) // (so a value of no bytes at the end still has an address)
		s.batchBuf, s.batchOffs, s.batchVals = buf, offs, vals
		var affected uint64
		var st int32
		if width == 0 {
			st = cStmtRunValues(s.h, nil, uint32(end-start), 0, &affected)
		} else {
			// the buffer no longer moves: the values point into it, and both are pinned for the call
			for i := range vals {
				if vals[i].typ != typeNull {
					vals[i].data = unsafe.Pointer(&buf[offs[i]])
				}
			}
			var pin runtime.Pinner
			pin.Pin(&buf[0])
			pin.Pin(&vals[0])
			st = cStmtRunValues(s.h, &vals[0], uint32(end-start), uint32(width), &affected)
			pin.Unpin()
			for i := range vals {
				vals[i].data = nil // (nothing the collector follows is left in the kept batch)
			}
		}
		total += int64(affected)
		if st < 0 {
			msg, pos := s.last()
			return total, newError(st, msg, pos)
		}
		start = end
	}
	return total, nil
}

// appendValue appends one parameter's bytes to buf (numbers on an 8-byte boundary) and says
// where they are and which DB_Type they have. What toValue encodes is the same value.
func appendValue(buf []byte, p any) (out []byte, off, n int, typ byte, err error) {
	le := func(buf []byte, u uint64, t byte) ([]byte, int, int, byte, error) {
		for len(buf)%8 != 0 {
			buf = append(buf, 0)
		}
		off := len(buf)
		return append(buf, byte(u), byte(u>>8), byte(u>>16), byte(u>>24), byte(u>>32), byte(u>>40), byte(u>>48), byte(u>>56)), off, 8, t, nil
	}
	switch x := p.(type) {
	case nil:
		return buf, 0, 0, typeNull, nil
	case bool:
		b := byte(0)
		if x {
			b = 1
		}
		return append(buf, b), len(buf), 1, typeBool, nil
	case int:
		return le(buf, uint64(int64(x)), typeInt64)
	case int32:
		return le(buf, uint64(int64(x)), typeInt64)
	case int64:
		return le(buf, uint64(x), typeInt64)
	case uint64:
		return le(buf, x, typeUint64)
	case float64:
		return le(buf, math.Float64bits(x), typeFloat64)
	case string:
		return append(buf, x...), len(buf), len(x), typeString, nil
	case []byte:
		return append(buf, x...), len(buf), len(x), typeBytes, nil
	}
	// every other type as toValue reads it
	b, err := toValue(p)
	if err != nil {
		return buf, 0, 0, 0, err
	}
	if len(b) == 0 {
		return buf, 0, 0, typeNull, nil
	}
	t := b[len(b)-1]
	if t == typeInt64 || t == typeUint64 || t == typeFloat64 {
		for len(buf)%8 != 0 {
			buf = append(buf, 0)
		}
	}
	return append(buf, b[:len(b)-1]...), len(buf), len(b) - 1, t, nil
}

// Rows runs the statement with params and reads its rows one at a time. The statement is
// taken until Close.
func (s *Stmt) Rows(params ...any) (*Rows, error) {
	s.mu.Lock()
	if err := s.usable(); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	r, err := s.rows(params, false)
	if err != nil {
		s.mu.Unlock()
	}
	return r, err
}

func (s *Stmt) rows(params []any, own bool) (*Rows, error) {
	s.endStep()
	if st := cStmtReset(s.h); st < 0 {
		err := s.errOf(st)
		if own {
			s.finalize()
		}
		return nil, err
	}
	if err := s.bind(params); err != nil {
		if own {
			s.finalize()
		}
		return nil, err
	}
	return &Rows{s: s, own: own}, nil
}

// The statement one step at a time, for a host that binds by name or reads columns as
// values: Bind or BindName, then Step until it returns false, reading Columns, Column,
// ColumnField or RowJSON at each row, then Reset to run it again. On a statement of the DB,
// the goroutine stays on its thread from the first Step to the last.

// Bind binds params to the placeholders in order, from the first.
func (s *Stmt) Bind(params ...any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.usable(); err != nil {
		return err
	}
	return s.bind(params)
}

func (s *Stmt) bind(params []any) error {
	s.pin.Unpin()
	for i, p := range params {
		v, err := s.valueOf(p, i+1)
		if err != nil {
			return err
		}
		if st := cBind(s.h, uint32(i+1), &v); st < 0 {
			return s.errOf(st)
		}
	}
	return nil
}

// BindName binds a named placeholder (`:name` or `@name` in the text; name without it).
func (s *Stmt) BindName(name string, value any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.usable(); err != nil {
		return err
	}
	v, err := s.valueOf(value, 0)
	if err != nil {
		return err
	}
	n := cstr(name)
	if st := cBindName(s.h, &n[0], &v); st < 0 {
		return s.errOf(st)
	}
	return nil
}

// valueOf encodes p as a DB_Value whose bytes stay pinned until the next Bind or Reset.
func (s *Stmt) valueOf(p any, index int) (dbValue, error) {
	b, err := toValue(p)
	if err != nil {
		if index > 0 {
			return dbValue{}, errorOf(StatusInvalidArg, fmt.Sprintf("parameter %d: %v", index, err))
		}
		return dbValue{}, errorOf(StatusInvalidArg, err.Error())
	}
	var v dbValue
	if len(b) == 0 {
		v.typ = typeNull
		return v, nil
	}
	s.pin.Pin(&b[0])
	v.data = unsafe.Pointer(&b[0])
	v.length = uintptr(len(b) - 1)
	v.typ = uint32(b[len(b)-1])
	return v, nil
}

// Step runs the statement to its next row: true at a row, false at the end or on an error.
func (s *Stmt) Step() (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.step()
}

func (s *Stmt) step() (bool, error) {
	if err := s.usable(); err != nil {
		return false, err
	}
	if s.tx == nil && !s.stepping {
		runtime.LockOSThread()
		s.stepping = true
	}
	st := cStep(s.h)
	if st == StatusRow {
		return true, nil
	}
	var err error
	if st < 0 {
		err = s.errOf(st)
	}
	s.endStep()
	return false, err
}

func (s *Stmt) endStep() {
	if s.stepping {
		s.stepping = false
		runtime.UnlockOSThread()
	}
}

// Columns are the names of the result's columns, after a Step.
func (s *Stmt) Columns() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.columns()
}

func (s *Stmt) columns() []string {
	if s.h == nil {
		return nil
	}
	r := cStmtResult(s.h)
	if r == nil {
		return nil
	}
	cols := make([]string, cResultColumnCount(r))
	for i := range cols {
		cols[i] = cResultColumnName(r, uint32(i))
	}
	return cols
}

// Column is one column of the current row: nil, bool, int64, uint64, float64, string,
// []byte, or json.RawMessage for a document or array.
func (s *Stmt) Column(col int) (any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.usable(); err != nil {
		return nil, err
	}
	var v dbValue
	if st := cColumn(s.h, uint32(col), &v); st < 0 {
		return nil, s.errOf(st)
	}
	return s.db.valueOut(&v)
}

// ColumnField is a field of a document column of the current row, by dot path ("a.b.0").
func (s *Stmt) ColumnField(col int, path string) (any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.usable(); err != nil {
		return nil, err
	}
	var doc, v dbValue
	if st := cColumn(s.h, uint32(col), &doc); st < 0 {
		return nil, s.errOf(st)
	}
	p := cstr(path)
	if st := cJSONGet(&doc, &p[0], &v); st < 0 {
		if st == StatusNotFound {
			return nil, nil
		}
		return nil, errorOf(st, "")
	}
	return s.db.valueOut(&v)
}

// RowJSON is the current row as a JSON object, in the engine's memory: valid until the next
// Step, Reset or Close.
func (s *Stmt) RowJSON() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rowJSON()
}

func (s *Stmt) rowJSON() ([]byte, error) {
	if err := s.usable(); err != nil {
		return nil, err
	}
	r := cStmtResult(s.h)
	if r == nil {
		return nil, errorOf(StatusTxState, "no current row")
	}
	var out dbSlice
	if st := cResultRowJSON(r, &out); st < 0 {
		return nil, s.errOf(st)
	}
	return bytesOf(out), nil
}

// Reset ends the statement's run so it can run again; the bindings are kept.
func (s *Stmt) Reset() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reset()
}

func (s *Stmt) reset() error {
	if s.h == nil {
		return nil
	}
	st := cStmtReset(s.h)
	s.endStep()
	if st < 0 {
		return s.errOf(st)
	}
	return nil
}

// SetLabel makes the statement run, and its rows read, under label instead of its
// transaction's or handle's; "" runs it as the system. A trusted, host-level call.
func (s *Stmt) SetLabel(label string) error { return s.setActor(cStmtSetLabel, label, true) }

// SetPrincipal makes the statement run with principal as @principal instead of its
// transaction's or handle's; "" runs it with none.
func (s *Stmt) SetPrincipal(principal string) error {
	return s.setActor(cStmtSetPrincipal, principal, true)
}

// ClearActor makes the statement run under its transaction's or handle's label and principal
// again.
func (s *Stmt) ClearActor() error {
	if err := s.setActor(cStmtSetLabel, "", false); err != nil {
		return err
	}
	return s.setActor(cStmtSetPrincipal, "", false)
}

func (s *Stmt) setActor(fn func(unsafe.Pointer, *byte) int32, name string, has bool) error {
	if strings.IndexByte(name, 0) >= 0 {
		return errorOf(StatusInvalidArg, "a label or principal cannot hold a NUL byte")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.usable(); err != nil {
		return err
	}
	var p *byte
	var b []byte
	if has {
		b = cstr(name)
		p = &b[0]
	}
	if s.tx == nil {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
	}
	st := fn(s.h, p)
	runtime.KeepAlive(b)
	if st < 0 {
		return s.errOf(st)
	}
	return nil
}

// Close releases the statement; a second Close returns nil.
func (s *Stmt) Close() error {
	if s.tx == nil && s.db != nil {
		s.db.mu.Lock()
		delete(s.db.stmts, s)
		s.db.mu.Unlock()
	}
	s.finalize()
	return nil
}

func (s *Stmt) finalize() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.finalizeLocked()
}

func (s *Stmt) finalizeLocked() {
	if s.h != nil {
		if s.tx == nil {
			runtime.LockOSThread()
		}
		cStmtFinalize(s.h)
		if s.tx == nil {
			runtime.UnlockOSThread()
		}
		s.h = nil
	}
	s.endStep()
	s.pin.Unpin()
}

func (s *Stmt) usable() error {
	if s.tx != nil && s.tx.done {
		return txEnded()
	}
	if s.h == nil {
		if s.tx == nil {
			if err := s.db.enter(); err != nil {
				return err
			}
			s.db.life.RUnlock()
		}
		return errorOf(StatusInvalidArg, "the statement is closed")
	}
	return nil
}

// last is the message and position of the statement's failed call.
func (s *Stmt) last() (string, int32) {
	if s.tx != nil {
		return s.tx.last()
	}
	return s.db.last()
}

func (s *Stmt) errOf(st int32) error { msg, pos := s.last(); return newError(st, msg, pos) }

// ---------------------------------------------------------------------------
// Rows

// Rows reads a statement's rows one at a time, from DB.Rows, Tx.Rows or Stmt.Rows:
//
//	for rows.Next() { m, err := rows.Map() ... }
//	err := rows.Err(); rows.Close()
type Rows struct {
	s    *Stmt
	own  bool // prepared for these rows: finalized by Close
	err  error
	done bool
}

// Next moves to the next row; false at the end or on an error (Err).
func (r *Rows) Next() bool {
	if r.done || r.err != nil {
		return false
	}
	ok, err := r.s.step()
	if !ok {
		r.done, r.err = true, err
	}
	return ok
}

// Err is the error that ended Next, if any.
func (r *Rows) Err() error { return r.err }

// Columns are the names of the result's columns, after Next.
func (r *Rows) Columns() []string { return r.s.columns() }

// JSON is the current row as a JSON object (a copy).
func (r *Rows) JSON() (json.RawMessage, error) {
	b, err := r.s.rowJSON()
	return copyJSON(b), err
}

// Map is the current row decoded as Query decodes rows.
func (r *Rows) Map() (map[string]any, error) {
	b, err := r.s.rowJSON()
	if err != nil {
		return nil, err
	}
	return decodeRow(b)
}

// Value is one column of the current row, as Stmt.Column gives it.
func (r *Rows) Value(col int) (any, error) {
	if err := r.s.usable(); err != nil {
		return nil, err
	}
	res := cStmtResult(r.s.h)
	if res == nil {
		return nil, errorOf(StatusTxState, "no current row")
	}
	var v dbValue
	if st := cResultValue(res, uint32(col), &v); st < 0 {
		return nil, r.s.errOf(st)
	}
	return r.s.db.valueOut(&v)
}

// Close ends the rows; a second Close returns nil.
func (r *Rows) Close() error {
	if r.s == nil {
		return nil
	}
	s := r.s
	r.s, r.done = nil, true
	if r.own {
		s.finalize()
		return nil
	}
	err := s.reset()
	s.mu.Unlock()
	return err
}

// ---------------------------------------------------------------------------
// Running statements and values

var ident = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (db *DB) last() (string, int32) { return cErrmsg(db.h), cErrpos(db.h) }

func (tx *Tx) last() (string, int32) { return cTxErrmsg(tx.h), cTxErrpos(tx.h) }

func (db *DB) err(st int32) error { msg, pos := db.last(); return newError(st, msg, pos) }

func (tx *Tx) err(st int32) error { msg, pos := tx.last(); return newError(st, msg, pos) }

func (db *DB) run(sql string, params []any) ([]map[string]any, error) {
	if err := db.enter(); err != nil {
		return nil, err
	}
	defer db.life.RUnlock()
	s, err := db.prepare(sql)
	if err != nil {
		return nil, err
	}
	defer cStmtFinalize(s)
	text, err := runStmt(s, params, db.last)
	if err != nil {
		return nil, err
	}
	return decodeRows(text)
}

func (tx *Tx) run(sql string, params []any) ([]map[string]any, error) {
	s, err := tx.prepare(sql)
	if err != nil {
		return nil, err
	}
	defer cStmtFinalize(s)
	text, err := runStmt(s, params, tx.last)
	if err != nil {
		return nil, err
	}
	return decodeRows(text)
}

// bindValues encodes params as DB_Values whose bytes are pinned until pin.Unpin.
func bindValues(params []any) ([]dbValue, *runtime.Pinner, error) {
	pin := &runtime.Pinner{}
	values := make([]dbValue, len(params))
	for i, p := range params {
		b, err := toValue(p)
		if err != nil {
			return nil, pin, errorOf(StatusInvalidArg, fmt.Sprintf("parameter %d: %v", i+1, err))
		}
		if len(b) > 0 {
			pin.Pin(&b[0])
			values[i].data = unsafe.Pointer(&b[0])
			values[i].length = uintptr(len(b) - 1)
			values[i].typ = uint32(b[len(b)-1])
		}
	}
	if len(values) > 0 {
		pin.Pin(&values[0])
	}
	return values, pin, nil
}

// runStmt binds params, runs the statement once and returns its rows' JSON array in the
// engine's memory (valid until the statement's next call); last gives the message and
// position of a failure.
func runStmt(stmt unsafe.Pointer, params []any, last func() (string, int32)) ([]byte, error) {
	values, pin, err := bindValues(params)
	defer pin.Unpin()
	if err != nil {
		return nil, err
	}
	var vp *dbValue
	if len(values) > 0 {
		vp = &values[0]
	}
	var out dbSlice
	if st := cStmtRun(stmt, vp, uint32(len(values)), &out); st < 0 {
		msg, pos := last()
		return nil, newError(st, msg, pos)
	}
	return bytesOf(out), nil
}

func copyJSON(b []byte) json.RawMessage {
	if b == nil {
		return nil
	}
	return append(json.RawMessage(nil), b...)
}

// decodeRows decodes the engine's rows, the text of one JSON array. A whole number is an
// int64, or a uint64 past int64; any other number a float64.
func decodeRows(text []byte) ([]map[string]any, error) {
	rows := []map[string]any{}
	if len(text) == 0 {
		return rows, nil
	}
	dec := json.NewDecoder(bytes.NewReader(text))
	dec.UseNumber()
	if err := dec.Decode(&rows); err != nil {
		return nil, errorOf(StatusInternal, "rows are not JSON: "+err.Error())
	}
	for _, r := range rows {
		for k, v := range r {
			r[k] = numbers(v)
		}
	}
	return rows, nil
}

func decodeRow(text []byte) (map[string]any, error) {
	var row map[string]any
	dec := json.NewDecoder(bytes.NewReader(text))
	dec.UseNumber()
	if err := dec.Decode(&row); err != nil {
		return nil, errorOf(StatusInternal, "a row is not JSON: "+err.Error())
	}
	for k, v := range row {
		row[k] = numbers(v)
	}
	return row, nil
}

func numbers(v any) any {
	switch x := v.(type) {
	case json.Number:
		s := string(x)
		if !strings.ContainsAny(s, ".eE") {
			if i, err := strconv.ParseInt(s, 10, 64); err == nil {
				return i
			}
			if u, err := strconv.ParseUint(s, 10, 64); err == nil {
				return u
			}
		}
		f, _ := strconv.ParseFloat(s, 64)
		return f
	case map[string]any:
		for k, e := range x {
			x[k] = numbers(e)
		}
	case []any:
		for i, e := range x {
			x[i] = numbers(e)
		}
	}
	return v
}

// valueOut copies an engine value into Go memory: nil, bool, int64, uint64, float64, string
// (text and keys), []byte, or json.RawMessage for a document or array. Call it on the thread
// that made v: a document's text is the thread's until its next call.
func (db *DB) valueOut(v *dbValue) (any, error) {
	switch v.typ {
	case typeNull:
		return nil, nil
	case typeBool:
		return *(*uint8)(v.data) != 0, nil
	case typeInt64:
		return *(*int64)(v.data), nil
	case typeUint64:
		return *(*uint64)(v.data), nil
	case typeFloat64:
		return *(*float64)(v.data), nil
	case typeString, typeKey:
		return string(bytesOf(dbSlice{v.data, v.length})), nil
	case typeBytes:
		return append([]byte{}, bytesOf(dbSlice{v.data, v.length})...), nil
	case typeJSON:
		var out dbSlice
		if st := cValueToJSON(db.h, v, &out); st < 0 {
			return nil, errorOf(st, "")
		}
		text := bytesOf(out)
		if len(text) > 0 && text[0] != '{' && text[0] != '[' {
			// a number, text, true, false or null inside a document: its Go value
			var x any
			dec := json.NewDecoder(bytes.NewReader(text))
			dec.UseNumber()
			if err := dec.Decode(&x); err != nil {
				return nil, errorOf(StatusInternal, "a value is not JSON: "+err.Error())
			}
			return numbers(x), nil
		}
		return copyJSON(text), nil
	}
	return nil, errorOf(StatusInternal, fmt.Sprintf("unknown value type %d", v.typ))
}

// rawOf is a stored value as GetRaw returns it.
func (db *DB) rawOf(v *dbValue) ([]byte, bool, error) {
	x, err := db.valueOut(v)
	if err != nil {
		return nil, false, err
	}
	switch b := x.(type) {
	case json.RawMessage:
		return b, true, nil
	case []byte:
		return b, true, nil
	case string:
		return []byte(b), true, nil
	}
	b, err := json.Marshal(x)
	return b, true, err
}

// cName is a label or principal as a C string; nil (NULL) for "".
func cName(s string) (*byte, error) {
	if s == "" {
		return nil, nil
	}
	if strings.IndexByte(s, 0) >= 0 {
		return nil, errorOf(StatusInvalidArg, "a label or principal cannot hold a NUL byte")
	}
	return &cstr(s)[0], nil
}

type rawDoc []byte

// asDoc turns a document into JSON text, bound as a JSON value.
func asDoc(doc any) any {
	switch d := doc.(type) {
	case json.RawMessage:
		return rawDoc(d)
	case string:
		return rawDoc(d)
	case []byte:
		return rawDoc(d)
	}
	b, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	return rawDoc(b)
}

// putDoc is asDoc for Put, where text or bytes that are not JSON are a bytes value, as the
// engine's db_put stores them.
func putDoc(doc any) any {
	var b []byte
	switch d := doc.(type) {
	case json.RawMessage:
		b = d
	case string:
		b = []byte(d)
	case []byte:
		b = d
	default:
		return asDoc(doc)
	}
	if json.Valid(b) {
		return rawDoc(b)
	}
	return b
}

// toValue encodes one parameter: its bytes followed by one byte, its DB_Type (empty for NULL).
// A string is text, []byte bytes, Key a record address, json.RawMessage JSON text, and any
// other value what encoding/json makes of it, bound as a document.
func toValue(p any) ([]byte, error) {
	le := func(u uint64, t byte) []byte {
		b := make([]byte, 9)
		for i := 0; i < 8; i++ {
			b[i] = byte(u >> (8 * i))
		}
		b[8] = t
		return b
	}
	withType := func(b []byte, t byte) []byte {
		out := make([]byte, len(b)+1)
		copy(out, b)
		out[len(b)] = t
		return out
	}
	switch x := p.(type) {
	case nil:
		return nil, nil
	case error:
		return nil, x
	case bool:
		if x {
			return []byte{1, typeBool}, nil
		}
		return []byte{0, typeBool}, nil
	case int:
		return le(uint64(int64(x)), typeInt64), nil
	case int8:
		return le(uint64(int64(x)), typeInt64), nil
	case int16:
		return le(uint64(int64(x)), typeInt64), nil
	case int32:
		return le(uint64(int64(x)), typeInt64), nil
	case int64:
		return le(uint64(x), typeInt64), nil
	case uint:
		return le(uint64(x), typeUint64), nil
	case uint8:
		return le(uint64(x), typeInt64), nil
	case uint16:
		return le(uint64(x), typeInt64), nil
	case uint32:
		return le(uint64(x), typeInt64), nil
	case uint64:
		return le(x, typeUint64), nil
	case float32:
		return le(math.Float64bits(float64(x)), typeFloat64), nil
	case float64:
		return le(math.Float64bits(x), typeFloat64), nil
	case string:
		return withType([]byte(x), typeString), nil
	case Key:
		return withType([]byte(x), typeKey), nil
	case []byte:
		return withType(x, typeBytes), nil
	case rawDoc:
		return withType(x, typeJSON), nil
	case json.RawMessage:
		return withType(x, typeJSON), nil
	}
	b, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	return withType(b, typeJSON), nil
}

// first is the first row of a statement the package wrote itself (Get, Insert).
func first(rows []map[string]any, err error) (map[string]any, error) {
	if err != nil || len(rows) == 0 {
		return nil, noPos(err)
	}
	return rows[0], nil
}

// noPos clears the position of an error in a statement the package wrote itself: it points
// into no text of the caller's.
func noPos(err error) error {
	if e, ok := err.(*Error); ok {
		e.Pos = -1
	}
	return err
}
