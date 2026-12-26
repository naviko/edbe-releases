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
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"runtime"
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
	// EncryptionKey is the key encrypt(), decrypt() and fields declared ENCRYPTED work with:
	// any bytes, 32 random ones are a good key. It is read by Open and never written to the
	// file.
	EncryptionKey []byte
	ReadOnly      bool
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
	// db_journal_read's output belongs to the handle until its next journal call: the call
	// and its copy are one section
	journalMu sync.Mutex
	logID     uintptr
	commitIDs []uintptr // every hook set: a commit under way may still call an earlier one
	// The statements of Query, Execute, Put, Get and Insert, idle under their text between
	// calls (take, give): prepared and finalized for each call, a read of one row took 6.3 µs
	// where a prepared statement's takes 3.7. A text that goroutines run at once has one each.
	keptMu sync.Mutex
	kept   map[string][]*Stmt
	keptN  int
}

// keptStatements is how many idle statements a DB keeps, and keptInTx a transaction.
const keptStatements, keptInTx = 64, 8

// Tx is a transaction, from Begin or BeginAs.
type Tx struct {
	h                unsafe.Pointer
	db               *DB
	done             bool
	write            bool
	label, principal string
	stmts            []*Stmt // prepared on the transaction: finalized when it ends
	kept             []*Stmt // those of Query, Execute, Put and Get, idle between calls (take, give)
}

// Stmt is a prepared statement, from Prepare. One from DB.Prepare may be used from any
// goroutine (one call at a time) until Close or the DB's Close; one from Tx.Prepare belongs to
// the transaction's goroutine and is closed when the transaction ends.
type Stmt struct {
	mu       sync.Mutex
	h        unsafe.Pointer
	db       *DB
	tx       *Tx    // nil for a statement of the DB
	sql      string // its text, for one the DB or the transaction keeps between calls
	one      bool   // its text begins with INSERT, UPDATE, DELETE or PUT: a run answers with one row
	pin      runtime.Pinner
	stepping bool // a DB statement between its first Step and its end holds its thread
	// a run's values (start), kept between runs: their bytes in one buffer, and where each is
	bindBuf  []byte
	bindVals []boundValue
	// ExecMany's batch, kept between calls: every value's bytes in one buffer, and where each is
	batchBuf  []byte
	batchVals []boundValue
	// the row the statement is at (read, in row.go): its columns' values and names where the
	// engine holds them, valid until the next step, and their shape
	n     int
	vals  []dbValue
	names []unsafe.Pointer
	cols  *columns
	seen  []*columns // every shape met, kept between runs
	dec   decoder    // reads the row's nested objects and arrays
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
	if len(opt.EncryptionKey) > 0 {
		var pin runtime.Pinner
		pin.Pin(&opt.EncryptionKey[0])
		defer pin.Unpin()
		o.encryptionKey = unsafe.Pointer(&opt.EncryptionKey[0])
		o.encryptionKeyLen = uint64(len(opt.EncryptionKey))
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
	for _, list := range db.kept { // (no call is under way: every kept statement is here)
		for _, s := range list {
			cStmtFinalize(s.h)
		}
	}
	db.kept, db.keptN = nil, 0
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

// Query runs one statement, `?` bound to params in order, and returns its rows: each a map of
// its columns, a value as what the record holds. A whole number is an int64 (a uint64 past its
// range), a number with a fraction a float64, then bool, string, []byte and nil, and an
// object or an array the map[string]any or []any encoding/json makes of it. The id column is
// the record's own id: an int64 in an ID INTEGER collection, a string otherwise.
func (db *DB) Query(sql string, params ...any) ([]map[string]any, error) {
	return QueryAs[map[string]any](db, sql, params...)
}

// ColumnError says that a column's value does not fit the Go type a row was read into:
// text for a number, 1.5 for an int, a number past the type's range.
type ColumnError struct {
	Column string // the column's name
	Holds  string // what it holds: "text", "1.5", "an object", ...
	Type   string // the Go type the value was to go into
	Err    error  // why, when encoding/json or the type's own unmarshaler refused it
}

func (e *ColumnError) Error() string {
	msg := "edbe: column " + e.Column + " holds " + e.Holds + ", which does not fit " + e.Type
	if e.Err != nil {
		msg += ": " + e.Err.Error()
	}
	return msg
}

func (e *ColumnError) Unwrap() error { return e.Err }

// Querier is what QueryAs runs a statement on: a *DB or a *Tx.
type Querier interface {
	each(sql string, params []any, row func(*Stmt) error) error
}

// QueryAs runs one statement on a *DB or *Tx and returns its rows, each as a T:
//
//   - a struct, or a pointer to one, is filled by column name. A column goes to the exported
//     field of its name, else of its name whatever the case of the letters; a field's name is
//     its json tag's, when it has one, and json:"-" keeps a field out, as for encoding/json.
//     Embedded structs count as encoding/json counts them.
//   - map[string]any is the row as Query returns it.
//   - any other T (string, int64, float64, bool, []byte, time.Time, ...) is the row's first
//     column.
//
// A column with no field is skipped. A column that is NULL, or that the row does not have,
// leaves the field as it is in a new T: zero, or nil for a pointer. A value that does not fit
// the field's type is a *ColumnError: a whole number (3, or 3.0) goes into every integer type
// that holds it and into the floats, a number with a fraction into the floats only. A nested object or
// array is decoded by encoding/json into the field's own type; text goes into a time.Time
// when it is RFC 3339; a pointer field gets a new value; a type with UnmarshalJSON or
// UnmarshalText gets the value through it.
//
// An empty result is an empty slice. On an error the slice is nil.
func QueryAs[T any](q Querier, sql string, params ...any) ([]T, error) {
	return rowsAs[T](func(row func(*Stmt) error) error { return q.each(sql, params, row) })
}

// QueryJSON is Query returning the rows as the text of one JSON array.
func (db *DB) QueryJSON(sql string, params ...any) (json.RawMessage, error) {
	if err := db.enter(); err != nil {
		return nil, err
	}
	defer db.life.RUnlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	s, err := db.take(sql)
	if err != nil {
		return nil, err
	}
	defer db.give(s)
	text, err := s.runJSON(params)
	return copyJSON(text), err
}

// Execute runs a statement with params, or a script of several statements without.
func (db *DB) Execute(sql string, params ...any) error {
	if len(params) == 0 {
		q := cstr(sql)
		return db.call(func(h unsafe.Pointer) int32 { return cExecute(h, &q[0]) })
	}
	return db.each(sql, params, nil)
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
	return noPos(db.each("PUT ? ?", []any{key, putDoc(doc)}, nil))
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
	s := &Stmt{h: h, db: db, one: writesOne(sql)}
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

// take is a statement for one run of sql: one the DB kept from an earlier call, else a new
// one. give hands it back.
func (db *DB) take(sql string) (*Stmt, error) {
	db.keptMu.Lock()
	if list := db.kept[sql]; len(list) > 0 {
		s := list[len(list)-1]
		db.kept[sql] = list[:len(list)-1]
		db.keptN--
		db.keptMu.Unlock()
		return s, nil
	}
	db.keptMu.Unlock()
	h, err := db.prepare(sql)
	if err != nil {
		return nil, err
	}
	return &Stmt{h: h, db: db, sql: sql, one: writesOne(sql)}, nil
}

// give keeps a statement from take for the next call with its text. When the DB keeps as many
// as it may, one of another text, whichever the map names first, makes room.
func (db *DB) give(s *Stmt) {
	var drop *Stmt
	db.keptMu.Lock()
	if db.kept == nil {
		db.kept = map[string][]*Stmt{}
	}
	if db.keptN >= keptStatements {
		for sql, list := range db.kept {
			if n := len(list); n > 1 {
				drop, db.kept[sql] = list[n-1], list[:n-1]
			} else if n == 1 {
				drop = list[0]
				delete(db.kept, sql)
			} else {
				continue
			}
			db.keptN--
			break
		}
	}
	db.kept[s.sql] = append(db.kept[s.sql], s)
	db.keptN++
	db.keptMu.Unlock()
	if drop != nil {
		cStmtFinalize(drop.h)
	}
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
	return QueryAs[map[string]any](tx, sql, params...)
}

// QueryJSON is Query returning the rows as the text of one JSON array.
func (tx *Tx) QueryJSON(sql string, params ...any) (json.RawMessage, error) {
	if tx.done {
		return nil, txEnded()
	}
	s, err := tx.take(sql)
	if err != nil {
		return nil, err
	}
	defer tx.give(s)
	text, err := s.runJSON(params)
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
	return tx.each(sql, params, nil)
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
	return noPos(tx.each("PUT ? ?", []any{key, putDoc(doc)}, nil))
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
	s := &Stmt{h: h, db: tx.db, tx: tx, one: writesOne(sql)}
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

// take is a statement for one run of sql in the transaction: the one kept from an earlier
// call, else a new one (ten inserts of one text prepared and finalized ten statements, a
// quarter of the transaction's time). It is out of the list while it runs; give puts it back.
func (tx *Tx) take(sql string) (*Stmt, error) {
	for i, s := range tx.kept {
		if s.sql == sql {
			last := len(tx.kept) - 1
			tx.kept[i], tx.kept[last] = tx.kept[last], nil
			tx.kept = tx.kept[:last]
			return s, nil
		}
	}
	h, err := tx.prepare(sql)
	if err != nil {
		return nil, err
	}
	return &Stmt{h: h, db: tx.db, tx: tx, sql: sql, one: writesOne(sql)}, nil
}

func (tx *Tx) give(s *Stmt) {
	switch {
	case tx.done:
		cStmtFinalize(s.h)
	case len(tx.kept) == keptInTx:
		cStmtFinalize(tx.kept[0].h)
		tx.kept[0] = s
	default:
		tx.kept = append(tx.kept, s)
	}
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
	for _, s := range tx.kept {
		cStmtFinalize(s.h)
	}
	tx.stmts, tx.kept = nil, nil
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

// Query runs the statement once with params and returns its rows, as DB.Query returns them.
func (s *Stmt) Query(params ...any) ([]map[string]any, error) {
	return StmtAs[map[string]any](s, params...)
}

// StmtAs is QueryAs for a prepared statement: one run with params, its rows each as a T.
func StmtAs[T any](s *Stmt, params ...any) ([]T, error) {
	return rowsAs[T](func(row func(*Stmt) error) error { return s.query(params, row) })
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
	text, err := s.runJSON(params)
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
	return s.runJSON(params)
}

// Exec runs the statement once with params and discards its rows.
func (s *Stmt) Exec(params ...any) error { return s.query(params, nil) }

// RunMany runs the statement once for each list of parameters, in one call into the engine,
// and returns the rows of every run in order. Each list holds one value per placeholder; the
// lists are sent as JSON, so a value is what encoding/json makes of it (an object or array is
// bound as a document), and the rows come back as JSON too: a number without a fraction is
// an int64 whatever it was stored as, and bytes are hexadecimal text. A batch that writes is
// one transaction on a DB, committed once: a run that fails ends the call with its error and
// nothing of the batch is kept. In a transaction the runs before the failing one stay in it.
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
// Every list holds at most one value per placeholder; what a shorter list leaves out is NULL.
// On a DB the batch is one transaction, committed once (2,000 inserts in fast mode: 2 ms, 18
// when each run committed by itself): a run that fails ends the call with its error, nothing of the
// batch is kept and the count is 0. In a transaction the runs before the failing one stay in
// it, and the count is theirs.
func (s *Stmt) ExecMany(rows [][]any) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.usable(); err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return 0, nil
	}
	if s.tx == nil {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
	}
	// the batch is one call, so that it is one transaction: lists as wide as the widest, their
	// values' bytes end to end in one buffer
	width := 0
	for _, row := range rows {
		width = max(width, len(row))
	}
	buf, vals := s.batchBuf[:0], s.batchVals[:0]
	if n := len(rows) * width; cap(vals) < n {
		vals = make([]boundValue, 0, n)
	}
	for r, row := range rows {
		for i := 0; i < width; i++ {
			var p any
			if i < len(row) {
				p = row[i]
			}
			var err error
			if buf, vals, err = appendBound(buf, vals, p); err != nil {
				return 0, errorOf(StatusInvalidArg, fmt.Sprintf("list %d, parameter %d: %v", r+1, i+1, err))
			}
		}
	}
	if buf = locate(buf, vals); cap(buf) <= 1<<20 && cap(vals) <= 1<<15 {
		s.batchBuf, s.batchVals = buf, vals // (the room of a large batch is not kept: 1 MB each at most)
	}
	var affected uint64
	st := cStmtRunValues(s.h, vals, uint32(len(rows)), uint32(width), &affected)
	runtime.KeepAlive(buf)
	if st < 0 {
		msg, pos := s.last()
		return int64(affected), newError(st, msg, pos)
	}
	return int64(affected), nil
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
	case Key:
		return append(buf, x...), len(buf), len(x), typeKey, nil
	case rawDoc:
		return append(buf, x...), len(buf), len(x), typeJSON, nil
	case json.RawMessage:
		return append(buf, x...), len(buf), len(x), typeJSON, nil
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
	if err := s.start(params); err != nil {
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
	return s.step(false)
}

// step moves to the next row and, for Rows, reads it.
func (s *Stmt) step(read bool) (ok bool, err error) {
	if err := s.usable(); err != nil {
		return false, err
	}
	if s.tx == nil && !s.stepping {
		runtime.LockOSThread()
		s.stepping = true
	}
	if ok, err = s.advance(read); !ok {
		s.endStep()
	}
	return ok, err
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

// Reset ends the statement's run so it can run again, with nothing bound.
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
	s.noRow()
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
	ok, err := r.s.step(true)
	if !ok {
		r.done, r.err = true, err
	}
	return ok
}

// Err is the error that ended Next, if any.
func (r *Rows) Err() error { return r.err }

// Columns are the names of the current row's columns: a statement that lists its columns has
// the same ones at every row, SELECT * each record's own.
func (r *Rows) Columns() []string {
	if r.s.n == 0 {
		return r.s.columns()
	}
	return append([]string(nil), r.s.cols.names...)
}

// JSON is the current row as a JSON object (a copy).
func (r *Rows) JSON() (json.RawMessage, error) {
	b, err := r.s.rowJSON()
	return copyJSON(b), err
}

// Map is the current row as Query returns one.
func (r *Rows) Map() (map[string]any, error) {
	if err := r.s.usable(); err != nil {
		return nil, err
	}
	return r.s.rowMap()
}

// Value is one column of the current row, as Stmt.Column gives it.
func (r *Rows) Value(col int) (any, error) {
	s := r.s
	if err := s.usable(); err != nil {
		return nil, err
	}
	if s.n == 0 {
		return nil, errorOf(StatusTxState, "no current row")
	}
	if col < 0 || col >= s.n {
		return nil, errorOf(StatusInvalidArg, fmt.Sprintf("the row has no column %d", col))
	}
	return s.db.valueOut(&s.vals[col])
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

func copyJSON(b []byte) json.RawMessage {
	if b == nil {
		return nil
	}
	return append(json.RawMessage(nil), b...)
}

// decodeRows decodes rows the engine wrote as JSON, the text of one array of objects
// (RunMany's): each as decodeRow gives it.
func decodeRows(text []byte) ([]map[string]any, error) {
	rows := []map[string]any{}
	if len(text) == 0 {
		return rows, nil
	}
	v, err := decodeValue(text)
	list, ok := v.([]any)
	if err != nil || !ok {
		return nil, errorOf(StatusInternal, "rows are not JSON")
	}
	for _, e := range list {
		row, ok := e.(map[string]any)
		if !ok {
			return nil, errorOf(StatusInternal, "rows are not JSON")
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// decodeRow decodes one row the engine wrote as a JSON object (a job's). A whole number is an
// int64, or a uint64 past int64; any other number a float64.
func decodeRow(text []byte) (map[string]any, error) {
	v, err := decodeValue(text)
	row, ok := v.(map[string]any)
	if err != nil || !ok {
		return nil, errorOf(StatusInternal, "a row is not JSON")
	}
	return row, nil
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
		text, st := cValueJSON(db.h, v)
		if st < 0 {
			return nil, errorOf(st, "")
		}
		if len(text) > 0 && text[0] != '{' && text[0] != '[' {
			// a number, text, true, false or null inside a document: its Go value
			return decodeValue(text)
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
