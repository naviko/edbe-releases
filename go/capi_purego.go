//go:build !cgo || edbe_purego || !((linux || darwin) && (amd64 || arm64))

package edbe

// The engine through purego: no cgo and no C compiler. See capi.go.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

const backend = "purego"

var (
	cOptionsInit    func(o *dbOptions)
	cOpen           func(path *byte, o *dbOptions, out *unsafe.Pointer) int32
	cClose          func(db unsafe.Pointer) int32
	cABIVersion     func() uint32
	cVersion        func() string
	cErrmsg         func(db unsafe.Pointer) string
	cErrpos         func(db unsafe.Pointer) int32
	cTxErrmsg       func(tx unsafe.Pointer) string
	cTxErrpos       func(tx unsafe.Pointer) int32
	cStatusStr      func(s int32) string
	cInterrupt      func(db unsafe.Pointer)
	cTxInterrupt    func(tx unsafe.Pointer)
	cSetLabel       func(db unsafe.Pointer, label *byte) int32
	cGetLabel       func(db unsafe.Pointer) string
	cTxSetLabel     func(tx unsafe.Pointer, label *byte) int32
	cSetPrincipal   func(db unsafe.Pointer, principal *byte) int32
	cGetPrincipal   func(db unsafe.Pointer) string
	cTxSetPrincipal func(tx unsafe.Pointer, principal *byte) int32
	cStats          func(db unsafe.Pointer, out *dbStats) int32
	cIndexSeeks     func(db unsafe.Pointer, name *byte) uint64
	cStatsReset     func(db unsafe.Pointer)
	cGet            func(db unsafe.Pointer, key dbSlice, out *dbValue) int32
	cPut            func(db unsafe.Pointer, key, value dbSlice) int32
	cDelete         func(db unsafe.Pointer, key dbSlice) int32
	cInsert         func(db unsafe.Pointer, collection, value dbSlice, out *dbSlice) int32
	cExecute        func(db unsafe.Pointer, sql *byte) int32
	cPrepare        func(db unsafe.Pointer, sql *byte, out *unsafe.Pointer) int32

	cBindName func(stmt unsafe.Pointer, name *byte, v *dbValue) int32

	cColumn         func(stmt unsafe.Pointer, col uint32, out *dbValue) int32
	cStmtResult     func(stmt unsafe.Pointer) unsafe.Pointer
	cStmtRowsJSON   func(stmt unsafe.Pointer, out *dbSlice) int32
	cStmtRunMany    func(stmt unsafe.Pointer, params dbSlice, out *dbSlice) int32
	dbStmtRunValues func(stmt unsafe.Pointer, values uintptr, rows, columns uint32, affected *uint64) int32

	cStmtFinalize        func(stmt unsafe.Pointer) int32
	cStmtSetLabel        func(stmt unsafe.Pointer, label *byte) int32
	cStmtSetPrincipal    func(stmt unsafe.Pointer, principal *byte) int32
	cBegin               func(db unsafe.Pointer, mode int32, out *unsafe.Pointer) int32
	cBeginAs             func(db unsafe.Pointer, mode int32, label, principal *byte, out *unsafe.Pointer) int32
	cTxExecute           func(tx unsafe.Pointer, sql *byte) int32
	cTxGet               func(tx unsafe.Pointer, key dbSlice, out *dbValue) int32
	cTxPut               func(tx unsafe.Pointer, key, value dbSlice) int32
	cTxDelete            func(tx unsafe.Pointer, key dbSlice) int32
	cTxInsert            func(tx unsafe.Pointer, collection, value dbSlice, out *dbSlice) int32
	cTxPrepare           func(tx unsafe.Pointer, sql *byte, out *unsafe.Pointer) int32
	cCommit              func(tx unsafe.Pointer) int32
	cRollback            func(tx unsafe.Pointer) int32
	cResultNext          func(r unsafe.Pointer) int32
	cResultColumnCount   func(r unsafe.Pointer) uint32
	cResultColumnName    func(r unsafe.Pointer, col uint32) string
	cResultValue         func(r unsafe.Pointer, col uint32, out *dbValue) int32
	cResultRowJSON       func(r unsafe.Pointer, out *dbSlice) int32
	cResultRowsJSON      func(r unsafe.Pointer, max uint32, out *dbSlice) int32
	cResultFree          func(r unsafe.Pointer) int32
	dbValueToJSON        func(db unsafe.Pointer, v *dbValue, out *dbSlice) int32
	cJSONGet             func(doc *dbValue, path *byte, out *dbValue) int32
	cPoolStart           func(db unsafe.Pointer, threads uint32) int32
	cPoolStop            func(db unsafe.Pointer) int32
	cCancel              func(db unsafe.Pointer, job uint64) int32
	cPoolStats           func(db unsafe.Pointer, out *dbPoolStats) int32
	cAnalyze             func(db unsafe.Pointer) int32
	cCheck               func(db unsafe.Pointer, out *dbSlice) int32
	cCompact             func(db unsafe.Pointer, dest *byte) int32
	cCheckpoint          func(db unsafe.Pointer) int32
	cTxSetPayload        func(tx unsafe.Pointer, data dbSlice) int32
	cJournalInfo         func(db unsafe.Pointer, out *dbJournalInfo) int32
	cJournalRead         func(db unsafe.Pointer, after uint64, maxBytes uintptr, out *dbSlice) int32
	cJournalApply        func(db unsafe.Pointer, entry dbSlice, out *uint64) int32
	cJournalTruncate     func(db unsafe.Pointer, keepAfter uint64) int32
	cJournalSetTerm      func(db unsafe.Pointer, term uint64) int32
	cJournalEntryPayload func(entry dbSlice, pageSize uint32, out *dbSlice) int32
	cJournalEntryChanges func(entry dbSlice, pageSize uint32, out *dbSlice) int32
	cChangesNext         func(changes dbSlice, pos *uintptr, out *dbChange) int32
	cSnapshotCopy        func(db unsafe.Pointer, dest *byte, out *uint64) int32

	dbSubmit        func(db unsafe.Pointer, sql *byte, params *dbValue, n uint32, done, ctx uintptr, out *uint64) int32
	dbSetCommitHook func(db unsafe.Pointer, fn, ctx uintptr, flags uint32) int32

	logCallback, doneCallback, commitCallback uintptr

	// the calls made for every run and row of a statement, by address: purego.SyscallN costs
	// a third of a call through a function registered as the ones above are
	symStmtReset, symBind, symStep, symStmtRow, symStmtRun uintptr
)

func cStmtReset(stmt unsafe.Pointer) int32 {
	st, _, _ := purego.SyscallN(symStmtReset, uintptr(stmt))
	return int32(st)
}

func cBind(stmt unsafe.Pointer, index uint32, v *dbValue) int32 {
	st, _, _ := purego.SyscallN(symBind, uintptr(stmt), uintptr(index), uintptr(unsafe.Pointer(v)))
	runtime.KeepAlive(v)
	return int32(st)
}

// addr is where values begin, as the engine takes it (0 for none).
func addr(values []boundValue) uintptr {
	if len(values) == 0 {
		return 0
	}
	return uintptr(unsafe.Pointer(&values[0]))
}

func cStep(stmt unsafe.Pointer) int32 {
	st, _, _ := purego.SyscallN(symStep, uintptr(stmt))
	return int32(st)
}

// cStart resets the statement and binds values to its placeholders in order, from the first.
func cStart(stmt unsafe.Pointer, values []boundValue) int32 {
	st := cStmtReset(stmt)
	for i := 0; i < len(values) && st >= 0; i++ {
		r, _, _ := purego.SyscallN(symBind, uintptr(stmt), uintptr(i+1), uintptr(unsafe.Pointer(&values[i])))
		st = int32(r)
	}
	runtime.KeepAlive(values)
	return st
}

// cRun is cStart and the statement run to its end, in one call (db_stmt_run): its rows as the
// text of one JSON array, in the engine's memory until the statement's next call.
func cRun(stmt unsafe.Pointer, values []boundValue) ([]byte, int32) {
	var out dbSlice
	st, _, _ := purego.SyscallN(symStmtRun, uintptr(stmt), addr(values), uintptr(len(values)), uintptr(unsafe.Pointer(&out)))
	runtime.KeepAlive(values)
	if int32(st) < 0 {
		return nil, int32(st)
	}
	return bytesOf(out), 0
}

func cStmtRunValues(stmt unsafe.Pointer, values []boundValue, rows, columns uint32, affected *uint64) int32 {
	st := dbStmtRunValues(stmt, addr(values), rows, columns, affected)
	runtime.KeepAlive(values)
	return st
}

// cRow steps the statement (when step is set) and reads its row: the number of columns, and
// each column's value and name where the engine holds them, valid until the next step. A row
// of more columns than values has room for is not read: ask again, without a step.
func cRow(stmt unsafe.Pointer, step bool, values []dbValue, names []unsafe.Pointer) (status int32, columns uint32) {
	// one call into the engine for the whole row (db_stmt_row): a call for the step, the count
	// and each column's name and value was twice the time of the same read through cgo
	var n uint32
	var do uintptr
	if step {
		do = 1
	}
	// (the names are the engine's memory: nothing the collector follows)
	st, _, _ := purego.SyscallN(symStmtRow, uintptr(stmt), do, uintptr(unsafe.Pointer(&values[0])),
		uintptr(unsafe.Pointer(&names[0])), uintptr(len(values)), uintptr(unsafe.Pointer(&n)))
	runtime.KeepAlive(values)
	runtime.KeepAlive(names)
	return int32(st), n
}

// cValueJSON is v as JSON text, in the engine's memory until the thread's next call.
func cValueJSON(db unsafe.Pointer, v *dbValue) ([]byte, int32) {
	var out dbSlice
	if st := dbValueToJSON(db, v, &out); st < 0 {
		return nil, st
	}
	return bytesOf(out), 0
}

// cSetCommitHook makes the handle's commits reach goCommit with ctx; ctx 0 removes the hook.
func cSetCommitHook(db unsafe.Pointer, ctx uintptr, flags uint32) int32 {
	if ctx == 0 {
		return dbSetCommitHook(db, 0, 0, flags)
	}
	return dbSetCommitHook(db, commitCallback, ctx, flags)
}

// cSetLog makes the engine's log calls reach goLog with ctx.
func cSetLog(o *dbOptions, ctx uintptr) {
	o.log = logCallback
	o.logCtx = ctx
}

// cSubmit queues a job whose completion reaches goJobDone with ctx.
func cSubmit(db unsafe.Pointer, sql *byte, params *dbValue, n uint32, ctx uintptr, out *uint64) int32 {
	return dbSubmit(db, sql, params, n, doneCallback, ctx, out)
}

var (
	loadOnce sync.Once
	loadErr  error
)

// load finds the engine library and binds the API, once. EDBE_LIBRARY names a library file to
// use instead of the one in this package.
func load() error {
	loadOnce.Do(func() {
		path := os.Getenv("EDBE_LIBRARY")
		if path == "" {
			path, loadErr = extractLibrary()
			if loadErr != nil {
				return
			}
		}
		lib, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			loadErr = fmt.Errorf("edbe: cannot load the engine library %s: %w", path, err)
			return
		}
		bind := func(fn any, name string) { purego.RegisterLibFunc(fn, lib, name) }
		bind(&cOptionsInit, "db_options_init")
		bind(&cOpen, "db_open")
		bind(&cClose, "db_close")
		bind(&cABIVersion, "db_abi_version")
		bind(&cVersion, "db_version")
		bind(&cErrmsg, "db_errmsg")
		bind(&cErrpos, "db_errpos")
		bind(&cTxErrmsg, "db_tx_errmsg")
		bind(&cTxErrpos, "db_tx_errpos")
		bind(&cStatusStr, "db_status_str")
		bind(&cInterrupt, "db_interrupt")
		bind(&cTxInterrupt, "db_tx_interrupt")
		bind(&cSetLabel, "db_set_label")
		bind(&cGetLabel, "db_get_label")
		bind(&cTxSetLabel, "db_tx_set_label")
		bind(&cSetPrincipal, "db_set_principal")
		bind(&cGetPrincipal, "db_get_principal")
		bind(&cTxSetPrincipal, "db_tx_set_principal")
		bind(&cStats, "db_stats")
		bind(&cIndexSeeks, "db_index_seeks")
		bind(&cStatsReset, "db_stats_reset")
		bind(&cGet, "db_get")
		bind(&cPut, "db_put")
		bind(&cDelete, "db_delete")
		bind(&cInsert, "db_insert")
		bind(&cExecute, "db_execute")
		bind(&cPrepare, "db_prepare")

		bind(&cBindName, "db_bind_name")

		bind(&cColumn, "db_column")
		bind(&cStmtResult, "db_stmt_result")
		bind(&cStmtRowsJSON, "db_stmt_rows_json")
		bind(&cStmtRunMany, "db_stmt_run_many")
		bind(&dbStmtRunValues, "db_stmt_run_values")

		bind(&cStmtFinalize, "db_stmt_finalize")
		bind(&cStmtSetLabel, "db_stmt_set_label")
		bind(&cStmtSetPrincipal, "db_stmt_set_principal")
		bind(&cBegin, "db_begin")
		bind(&cBeginAs, "db_begin_as")
		bind(&cTxExecute, "db_tx_execute")
		bind(&cTxGet, "db_tx_get")
		bind(&cTxPut, "db_tx_put")
		bind(&cTxDelete, "db_tx_delete")
		bind(&cTxInsert, "db_tx_insert")
		bind(&cTxPrepare, "db_tx_prepare")
		bind(&cCommit, "db_commit")
		bind(&cRollback, "db_rollback")
		bind(&cResultNext, "db_result_next")
		bind(&cResultColumnCount, "db_result_column_count")
		bind(&cResultColumnName, "db_result_column_name")
		bind(&cResultValue, "db_result_value")
		bind(&cResultRowJSON, "db_result_row_json")
		bind(&cResultRowsJSON, "db_result_rows_json")
		bind(&cResultFree, "db_result_free")
		bind(&dbValueToJSON, "db_value_to_json")
		bind(&cJSONGet, "db_json_get")
		bind(&cPoolStart, "db_pool_start")
		bind(&cPoolStop, "db_pool_stop")
		bind(&dbSubmit, "db_submit")
		bind(&cCancel, "db_cancel")
		bind(&cPoolStats, "db_pool_stats")
		bind(&cAnalyze, "db_analyze")
		bind(&cCheck, "db_check")
		bind(&cCompact, "db_compact")
		bind(&cCheckpoint, "db_checkpoint")
		bind(&cTxSetPayload, "db_tx_set_payload")
		bind(&cJournalInfo, "db_journal_info")
		bind(&cJournalRead, "db_journal_read")
		bind(&cJournalApply, "db_journal_apply")
		bind(&cJournalTruncate, "db_journal_truncate")
		bind(&cJournalSetTerm, "db_journal_set_term")
		bind(&cJournalEntryPayload, "db_journal_entry_payload")
		bind(&cJournalEntryChanges, "db_journal_entry_changes")
		bind(&cChangesNext, "db_changes_next")
		bind(&dbSetCommitHook, "db_set_commit_hook")
		bind(&cSnapshotCopy, "db_snapshot_copy")
		for name, sym := range map[string]*uintptr{"db_stmt_reset": &symStmtReset, "db_bind": &symBind, "db_step": &symStep,
			"db_stmt_row": &symStmtRow, "db_stmt_run": &symStmtRun} {
			if *sym, err = purego.Dlsym(lib, name); err != nil {
				loadErr = fmt.Errorf("edbe: the engine library %s has no %s: %w", path, name, err)
				return
			}
		}
		commitCallback = purego.NewCallback(func(ctx uintptr, txid uint64, data unsafe.Pointer, length uintptr) {
			goCommit(ctx, txid, dbSlice{data: data, length: length})
		})
		logCallback = purego.NewCallback(func(ctx uintptr, level int32, msg unsafe.Pointer) {
			goLog(ctx, level, goString(msg))
		})
		doneCallback = purego.NewCallback(func(ctx uintptr, status int32, result unsafe.Pointer) {
			goJobDone(ctx, status, result)
		})
		loadErr = checkOptionsSize()
	})
	return loadErr
}

// extractLibrary writes the library embedded for this platform into the user's cache
// directory, once per library, and returns its path.
func extractLibrary() (string, error) {
	name := "libedbe.so"
	if runtime.GOOS == "darwin" {
		name = "libedbe.dylib"
	}
	data, err := fs.ReadFile(embedded, "lib/"+runtime.GOOS+"_"+runtime.GOARCH+"/"+name)
	if err != nil {
		return "", fmt.Errorf("edbe: this package holds no engine for %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	sum := sha256.Sum256(data)
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}
	dir = filepath.Join(dir, "edbe", hex.EncodeToString(sum[:8]))
	path := filepath.Join(dir, name)
	if st, err := os.Stat(path); err == nil && st.Size() == int64(len(data)) {
		return path, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("edbe: cannot write the engine library: %w", err)
	}
	tmp, err := os.CreateTemp(dir, name+".*")
	if err != nil {
		return "", fmt.Errorf("edbe: cannot write the engine library: %w", err)
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		os.Remove(tmp.Name())
		return "", fmt.Errorf("edbe: cannot write the engine library to %s", dir)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		os.Remove(tmp.Name())
		return "", fmt.Errorf("edbe: cannot write the engine library: %w", err)
	}
	return path, nil
}
