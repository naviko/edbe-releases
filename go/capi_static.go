//go:build cgo && !edbe_purego && (linux || darwin) && (amd64 || arm64)

package edbe

// The engine linked in: cgo and static/<platform>/libedbe.a, compiled by edbe's release, so
// building a program needs a C toolchain (to link) but compiles nothing of edbe. See capi.go.

/*
#cgo CFLAGS: -I${SRCDIR}/include
#cgo linux,amd64 LDFLAGS: ${SRCDIR}/static/linux_amd64/libedbe.a -lpthread -lm -ldl
#cgo linux,arm64 LDFLAGS: ${SRCDIR}/static/linux_arm64/libedbe.a -lpthread -lm -ldl
#cgo darwin,amd64 LDFLAGS: ${SRCDIR}/static/darwin_amd64/libedbe.a
#cgo darwin,arm64 LDFLAGS: ${SRCDIR}/static/darwin_arm64/libedbe.a
#include <stdint.h>
#include "edbe.h"

extern void edbeGoLog(uintptr_t ctx, int level, char *msg);
extern void edbeGoJobDone(uintptr_t ctx, DB_Status status, DB_Result *result);

static void edbe_log_thunk(void *ctx, int level, const char *msg) { edbeGoLog((uintptr_t)ctx, level, (char *)msg); }
static void edbe_done_thunk(void *ctx, DB_Status status, DB_Result *result) { edbeGoJobDone((uintptr_t)ctx, status, result); }
static void edbe_set_log(DB_Options *o, uintptr_t ctx) { o->log = edbe_log_thunk; o->log_ctx = (void *)ctx; }
extern void edbeGoCommit(uintptr_t ctx, uint64_t txid, void *data, size_t length);
static void edbe_commit_thunk(void *ctx, uint64_t txid, DB_Slice changes) {
	edbeGoCommit((uintptr_t)ctx, txid, (void *)changes.data, changes.length);
}
static DB_Status edbe_set_commit_hook(DB *db, uintptr_t ctx, uint32_t flags) {
	return db_set_commit_hook(db, ctx ? edbe_commit_thunk : NULL, (void *)ctx, flags);
}
static DB_Status edbe_submit(DB *db, const char *sql, const DB_Value *params, uint32_t n, uintptr_t ctx, uint64_t *out) {
	return db_submit(db, sql, params, n, edbe_done_thunk, (void *)ctx, out);
}
*/
import "C"

import "unsafe"

const backend = "static"

//export edbeGoLog
func edbeGoLog(ctx C.uintptr_t, level C.int, msg *C.char) {
	goLog(uintptr(ctx), int32(level), C.GoString(msg))
}

//export edbeGoJobDone
func edbeGoJobDone(ctx C.uintptr_t, status C.DB_Status, result *C.DB_Result) {
	goJobDone(uintptr(ctx), int32(status), unsafe.Pointer(result))
}

//export edbeGoCommit
func edbeGoCommit(ctx C.uintptr_t, txid C.uint64_t, data unsafe.Pointer, length C.size_t) {
	goCommit(uintptr(ctx), uint64(txid), dbSlice{data: data, length: uintptr(length)})
}

func load() error { return loadErr }

// the options' layout is checked once, when the program starts
var loadErr = checkOptionsSize()

type (
	cdb  = *C.DB
	ctx_ = *C.DB_Tx
	cst  = *C.DB_Stmt
	cres = *C.DB_Result
)

func ch(p *byte) *C.char                    { return (*C.char)(unsafe.Pointer(p)) }
func cs(s dbSlice) C.DB_Slice               { return *(*C.DB_Slice)(unsafe.Pointer(&s)) }
func cv(v *dbValue) *C.DB_Value             { return (*C.DB_Value)(unsafe.Pointer(v)) }
func co(s *dbSlice) *C.DB_Slice             { return (*C.DB_Slice)(unsafe.Pointer(s)) }
func st(s C.DB_Status) int32                { return int32(s) }
func gs(p *C.char) string                   { return C.GoString(p) }
func u64(p *uint64) *C.uint64_t             { return (*C.uint64_t)(unsafe.Pointer(p)) }
func outp(p *unsafe.Pointer) unsafe.Pointer { return unsafe.Pointer(p) }

func cOptionsInit(o *dbOptions) { C.db_options_init((*C.DB_Options)(unsafe.Pointer(o))) }
func cOpen(path *byte, o *dbOptions, out *unsafe.Pointer) int32 {
	return st(C.db_open(ch(path), (*C.DB_Options)(unsafe.Pointer(o)), (**C.DB)(outp(out))))
}
func cClose(db unsafe.Pointer) int32               { return st(C.db_close(cdb(db))) }
func cABIVersion() uint32                          { return uint32(C.db_abi_version()) }
func cVersion() string                             { return gs(C.db_version()) }
func cErrmsg(db unsafe.Pointer) string             { return gs(C.db_errmsg(cdb(db))) }
func cErrpos(db unsafe.Pointer) int32              { return int32(C.db_errpos(cdb(db))) }
func cTxErrmsg(tx unsafe.Pointer) string           { return gs(C.db_tx_errmsg(ctx_(tx))) }
func cTxErrpos(tx unsafe.Pointer) int32            { return int32(C.db_tx_errpos(ctx_(tx))) }
func cStatusStr(s int32) string                    { return gs(C.db_status_str(C.DB_Status(s))) }
func cInterrupt(db unsafe.Pointer)                 { C.db_interrupt(cdb(db)) }
func cTxInterrupt(tx unsafe.Pointer)               { C.db_tx_interrupt(ctx_(tx)) }
func cSetLabel(db unsafe.Pointer, l *byte) int32   { return st(C.db_set_label(cdb(db), ch(l))) }
func cGetLabel(db unsafe.Pointer) string           { return gs(C.db_get_label(cdb(db))) }
func cTxSetLabel(tx unsafe.Pointer, l *byte) int32 { return st(C.db_tx_set_label(ctx_(tx), ch(l))) }
func cSetPrincipal(db unsafe.Pointer, p *byte) int32 {
	return st(C.db_set_principal(cdb(db), ch(p)))
}
func cGetPrincipal(db unsafe.Pointer) string { return gs(C.db_get_principal(cdb(db))) }
func cTxSetPrincipal(tx unsafe.Pointer, p *byte) int32 {
	return st(C.db_tx_set_principal(ctx_(tx), ch(p)))
}
func cStats(db unsafe.Pointer, out *dbStats) int32 {
	return st(C.db_stats(cdb(db), (*C.DB_Stats)(unsafe.Pointer(out))))
}
func cIndexSeeks(db unsafe.Pointer, name *byte) uint64 {
	return uint64(C.db_index_seeks(cdb(db), ch(name)))
}
func cStatsReset(db unsafe.Pointer) { C.db_stats_reset(cdb(db)) }
func cGet(db unsafe.Pointer, key dbSlice, out *dbValue) int32 {
	return st(C.db_get(cdb(db), cs(key), cv(out)))
}
func cPut(db unsafe.Pointer, key, value dbSlice) int32 {
	return st(C.db_put(cdb(db), cs(key), cs(value)))
}
func cDelete(db unsafe.Pointer, key dbSlice) int32 { return st(C.db_delete(cdb(db), cs(key))) }
func cInsert(db unsafe.Pointer, collection, value dbSlice, out *dbSlice) int32 {
	return st(C.db_insert(cdb(db), cs(collection), cs(value), co(out)))
}
func cExecute(db unsafe.Pointer, sql *byte) int32 { return st(C.db_execute(cdb(db), ch(sql))) }
func cPrepare(db unsafe.Pointer, sql *byte, out *unsafe.Pointer) int32 {
	return st(C.db_prepare(cdb(db), ch(sql), (**C.DB_Stmt)(outp(out))))
}
func cBind(s unsafe.Pointer, i uint32, v *dbValue) int32 {
	return st(C.db_bind(cst(s), C.uint32_t(i), cv(v)))
}
func cBindName(s unsafe.Pointer, name *byte, v *dbValue) int32 {
	return st(C.db_bind_name(cst(s), ch(name), cv(v)))
}
func cStep(s unsafe.Pointer) int32 { return st(C.db_step(cst(s))) }
func cColumn(s unsafe.Pointer, col uint32, out *dbValue) int32 {
	return st(C.db_column(cst(s), C.uint32_t(col), cv(out)))
}
func cStmtResult(s unsafe.Pointer) unsafe.Pointer { return unsafe.Pointer(C.db_stmt_result(cst(s))) }
func cStmtRowsJSON(s unsafe.Pointer, out *dbSlice) int32 {
	return st(C.db_stmt_rows_json(cst(s), co(out)))
}
func cStmtRun(s unsafe.Pointer, values *dbValue, n uint32, out *dbSlice) int32 {
	return st(C.db_stmt_run(cst(s), cv(values), C.uint32_t(n), co(out)))
}
func cStmtRunMany(s unsafe.Pointer, params dbSlice, out *dbSlice) int32 {
	return st(C.db_stmt_run_many(cst(s), cs(params), co(out)))
}
func cStmtRunValues(s unsafe.Pointer, values *dbValue, rows, columns uint32, affected *uint64) int32 {
	return st(C.db_stmt_run_values(cst(s), cv(values), C.uint32_t(rows), C.uint32_t(columns), (*C.uint64_t)(unsafe.Pointer(affected))))
}
func cStmtReset(s unsafe.Pointer) int32    { return st(C.db_stmt_reset(cst(s))) }
func cStmtFinalize(s unsafe.Pointer) int32 { return st(C.db_stmt_finalize(cst(s))) }
func cStmtSetLabel(s unsafe.Pointer, l *byte) int32 {
	return st(C.db_stmt_set_label(cst(s), ch(l)))
}
func cStmtSetPrincipal(s unsafe.Pointer, p *byte) int32 {
	return st(C.db_stmt_set_principal(cst(s), ch(p)))
}
func cBegin(db unsafe.Pointer, mode int32, out *unsafe.Pointer) int32 {
	return st(C.db_begin(cdb(db), C.DB_Tx_Mode(mode), (**C.DB_Tx)(outp(out))))
}
func cBeginAs(db unsafe.Pointer, mode int32, label, principal *byte, out *unsafe.Pointer) int32 {
	return st(C.db_begin_as(cdb(db), C.DB_Tx_Mode(mode), ch(label), ch(principal), (**C.DB_Tx)(outp(out))))
}
func cTxExecute(tx unsafe.Pointer, sql *byte) int32 { return st(C.db_tx_execute(ctx_(tx), ch(sql))) }
func cTxGet(tx unsafe.Pointer, key dbSlice, out *dbValue) int32 {
	return st(C.db_tx_get(ctx_(tx), cs(key), cv(out)))
}
func cTxPut(tx unsafe.Pointer, key, value dbSlice) int32 {
	return st(C.db_tx_put(ctx_(tx), cs(key), cs(value)))
}
func cTxDelete(tx unsafe.Pointer, key dbSlice) int32 { return st(C.db_tx_delete(ctx_(tx), cs(key))) }
func cTxInsert(tx unsafe.Pointer, collection, value dbSlice, out *dbSlice) int32 {
	return st(C.db_tx_insert(ctx_(tx), cs(collection), cs(value), co(out)))
}
func cTxPrepare(tx unsafe.Pointer, sql *byte, out *unsafe.Pointer) int32 {
	return st(C.db_tx_prepare(ctx_(tx), ch(sql), (**C.DB_Stmt)(outp(out))))
}
func cCommit(tx unsafe.Pointer) int32    { return st(C.db_commit(ctx_(tx))) }
func cRollback(tx unsafe.Pointer) int32  { return st(C.db_rollback(ctx_(tx))) }
func cResultNext(r unsafe.Pointer) int32 { return st(C.db_result_next(cres(r))) }
func cResultColumnCount(r unsafe.Pointer) uint32 {
	return uint32(C.db_result_column_count(cres(r)))
}
func cResultColumnName(r unsafe.Pointer, col uint32) string {
	return gs(C.db_result_column_name(cres(r), C.uint32_t(col)))
}
func cResultValue(r unsafe.Pointer, col uint32, out *dbValue) int32 {
	return st(C.db_result_value(cres(r), C.uint32_t(col), cv(out)))
}
func cResultRowJSON(r unsafe.Pointer, out *dbSlice) int32 {
	return st(C.db_result_row_json(cres(r), co(out)))
}
func cResultRowsJSON(r unsafe.Pointer, max uint32, out *dbSlice) int32 {
	return st(C.db_result_rows_json(cres(r), C.uint32_t(max), co(out)))
}
func cResultFree(r unsafe.Pointer) int32 { return st(C.db_result_free(cres(r))) }
func cValueToJSON(db unsafe.Pointer, v *dbValue, out *dbSlice) int32 {
	return st(C.db_value_to_json(cdb(db), cv(v), co(out)))
}
func cJSONGet(doc *dbValue, path *byte, out *dbValue) int32 {
	return st(C.db_json_get(cv(doc), ch(path), cv(out)))
}
func cPoolStart(db unsafe.Pointer, threads uint32) int32 {
	return st(C.db_pool_start(cdb(db), C.uint32_t(threads)))
}
func cPoolStop(db unsafe.Pointer) int32 { return st(C.db_pool_stop(cdb(db))) }
func cSubmit(db unsafe.Pointer, sql *byte, params *dbValue, n uint32, ctx uintptr, out *uint64) int32 {
	return st(C.edbe_submit(cdb(db), ch(sql), cv(params), C.uint32_t(n), C.uintptr_t(ctx), u64(out)))
}
func cCancel(db unsafe.Pointer, job uint64) int32 { return st(C.db_cancel(cdb(db), C.uint64_t(job))) }
func cPoolStats(db unsafe.Pointer, out *dbPoolStats) int32 {
	return st(C.db_pool_stats(cdb(db), (*C.DB_Pool_Stats)(unsafe.Pointer(out))))
}
func cAnalyze(db unsafe.Pointer) int32 { return st(C.db_analyze(cdb(db))) }
func cCheck(db unsafe.Pointer, out *dbSlice) int32 {
	return st(C.db_check(cdb(db), co(out)))
}
func cCompact(db unsafe.Pointer, dest *byte) int32 { return st(C.db_compact(cdb(db), ch(dest))) }
func cCheckpoint(db unsafe.Pointer) int32          { return st(C.db_checkpoint(cdb(db))) }
func cTxSetPayload(tx unsafe.Pointer, data dbSlice) int32 {
	return st(C.db_tx_set_payload(ctx_(tx), cs(data)))
}
func cJournalInfo(db unsafe.Pointer, out *dbJournalInfo) int32 {
	return st(C.db_journal_info(cdb(db), (*C.DB_Journal_Info)(unsafe.Pointer(out))))
}
func cJournalRead(db unsafe.Pointer, after uint64, maxBytes uintptr, out *dbSlice) int32 {
	return st(C.db_journal_read(cdb(db), C.uint64_t(after), C.size_t(maxBytes), co(out)))
}
func cJournalApply(db unsafe.Pointer, entry dbSlice, out *uint64) int32 {
	return st(C.db_journal_apply(cdb(db), cs(entry), u64(out)))
}
func cJournalTruncate(db unsafe.Pointer, keepAfter uint64) int32 {
	return st(C.db_journal_truncate(cdb(db), C.uint64_t(keepAfter)))
}
func cJournalSetTerm(db unsafe.Pointer, term uint64) int32 {
	return st(C.db_journal_set_term(cdb(db), C.uint64_t(term)))
}
func cJournalEntryPayload(entry dbSlice, pageSize uint32, out *dbSlice) int32 {
	return st(C.db_journal_entry_payload(cs(entry), C.uint32_t(pageSize), co(out)))
}
func cJournalEntryChanges(entry dbSlice, pageSize uint32, out *dbSlice) int32 {
	return st(C.db_journal_entry_changes(cs(entry), C.uint32_t(pageSize), co(out)))
}
func cChangesNext(changes dbSlice, pos *uintptr, out *dbChange) int32 {
	return st(C.db_changes_next(cs(changes), (*C.size_t)(unsafe.Pointer(pos)), (*C.DB_Change)(unsafe.Pointer(out))))
}
func cSetCommitHook(db unsafe.Pointer, ctx uintptr, flags uint32) int32 {
	return st(C.edbe_set_commit_hook(cdb(db), C.uintptr_t(ctx), C.uint32_t(flags)))
}
func cSnapshotCopy(db unsafe.Pointer, dest *byte, out *uint64) int32 {
	return st(C.db_snapshot_copy(cdb(db), ch(dest), u64(out)))
}
func cSetLog(o *dbOptions, ctx uintptr) {
	C.edbe_set_log((*C.DB_Options)(unsafe.Pointer(o)), C.uintptr_t(ctx))
}
