package edbe

// The engine's C API (include/edbe.h), as the rest of the package calls it. Two files
// implement it, chosen when the program is built:
//
//   - capi_static.go (cgo, the default when cgo is on: a C toolchain is installed): links the
//     engine's static library, static/<platform>/libedbe.a, into the program. One binary,
//     nothing written or loaded at run time.
//   - capi_purego.go (CGO_ENABLED=0, the build tag edbe_purego, or a platform with no static
//     library): plain Go through purego, loading the shared library this package embeds
//     (lib/<platform>/), written once to the user's cache directory, or EDBE_LIBRARY.
//
// Both define the same c* functions below with the same signatures. cStart is more than one
// call of the API, because every call into the engine costs about 50 ns: it resets a statement
// and binds its values. With cgo it is one call, a C function of a few lines; through purego
// it is the calls it is made of. Handles are the engine's pointers held as unsafe.Pointer (C
// memory, which the collector ignores). Strings go in as NUL-terminated bytes (cstr) and come
// back as Go copies. The values of a run and the room for a row are Go memory with no pointer
// in it, handed over by address (boundValue, rowRoom); what else the engine reads is pinned
// (runtime.Pinner), which cgo allows since Go 1.21.
//
// Not bound: db_query and db_tx_query (Prepare and Rows cover them, with parameters),
// db_value_copy and db_value_free (every value is copied into Go memory before the call that
// made it returns), and DB_Options' allocator hooks (Go cannot lend the engine its allocator).

import "unsafe"

// value types (DB_Type)
const (
	typeNull    = 0
	typeBool    = 1
	typeInt64   = 2
	typeUint64  = 3
	typeFloat64 = 4
	typeString  = 5
	typeBytes   = 6
	typeJSON    = 7
	typeKey     = 8
)

// DB_Slice
type dbSlice struct {
	data   unsafe.Pointer
	length uintptr
}

// DB_Value
type dbValue struct {
	data   unsafe.Pointer
	length uintptr
	typ    uint32
	_      uint32
}

// boundValue is a DB_Value a statement is run with (cStart, cRun, cStmtRunValues): its data is
// the address of the value's bytes in the run's buffer, kept as a number. Values with a
// pointer in them had their bytes pinned for the call (runtime.Pinner), each one, which was 8%
// of a transaction of ten inserts; the caller keeps the buffer alive across the call instead.
type boundValue struct {
	at     uintptr
	length uintptr
	typ    uint32
	_      uint32
}

// DB_Options, field for field (Go pads it as C does)
type dbOptions struct {
	structSize         uint32
	pageSize           uint32
	durability         int32
	readOnly           uint8
	createIfMissing    uint8
	exclusive          uint8
	_                  uint8
	busyTimeoutMs      uint32
	maxDocumentBytes   uint64
	maxQueryMemory     uint64
	maxTxMemory        uint64
	maxTraversalDepth  uint32
	maxSnapshots       uint32
	reserved0          uint64
	alloc              uintptr
	free               uintptr
	allocCtx           uintptr
	log                uintptr
	logCtx             uintptr
	journal            uint8
	replica            uint8
	_                  [6]uint8
	reserved1          uint64
	wal                uint8
	_                  [7]uint8
	walCheckpointBytes uint64
	mode               uint8
	_                  [7]uint8
	encryptionKey      unsafe.Pointer // pinned for the open, which keeps no pointer to it
	encryptionKeyLen   uint64
}

// DB_Stats
type dbStats struct {
	pageReads, pageWrites                uint64
	collectionScans, indexSeeks          uint64
	queries, queryNsTotal                uint64
	txCommits, txRollbacks, txNsTotal    uint64
	pagesReclaimed, pagesFree, fileBytes uint64
	activeReaders, oldestSnapshotTx      uint64
}

// DB_Journal_Info
type dbJournalInfo struct {
	generation [16]byte
	baseTxid   uint64
	lastTxid   uint64
	bytes      uint64
	term       uint64
	entries    uint64
	pageSize   uint32
	_          uint32
}

// DB_Change
type dbChange struct {
	kind, flags         uint32
	collection, id, doc dbSlice
}

// DB_Pool_Stats
type dbPoolStats struct {
	workers, queued, running        uint32
	submitted, completed, cancelled uint64
}

// cstr is s as a C string: its bytes and a NUL. Keep the slice alive across the call.
func cstr(s string) []byte {
	b := make([]byte, len(s)+1)
	copy(b, s)
	return b
}

// sliceOf is b as a DB_Slice pointing into b (pin or keep b alive across the call).
func sliceOf(b []byte) dbSlice {
	if len(b) == 0 {
		return dbSlice{}
	}
	return dbSlice{data: unsafe.Pointer(&b[0]), length: uintptr(len(b))}
}

// bytesOf is the engine memory a DB_Slice names, not copied.
func bytesOf(s dbSlice) []byte {
	if s.length == 0 || s.data == nil {
		return nil
	}
	return unsafe.Slice((*byte)(s.data), s.length)
}

// rowRoom is room for a row of n columns, for cRow: a value and a name each. The addresses
// kept there are the engine's, so the memory is of a kind the collector does not look into
// (nor cgo, which checks at every call what it hands to C).
func rowRoom(n int) ([]dbValue, []unsafe.Pointer) {
	const words = int(unsafe.Sizeof(dbValue{}) / unsafe.Sizeof(uintptr(0)))
	room := make([]uintptr, (words+1)*n)
	return unsafe.Slice((*dbValue)(unsafe.Pointer(&room[0])), n), unsafe.Slice((*unsafe.Pointer)(unsafe.Pointer(&room[words*n])), n)
}

// goString copies a NUL-terminated C string ("" for NULL).
func goString(p unsafe.Pointer) string {
	if p == nil {
		return ""
	}
	n := 0
	for *(*byte)(unsafe.Add(p, n)) != 0 {
		n++
	}
	return string(unsafe.Slice((*byte)(p), n))
}
