package edbe

// Rows as Go values. A run of a statement is read row by row, each column's value and name
// where the engine holds them (cRow), and a row is copied out as a map, or into a type of the
// caller's by a plan made once per type. No JSON is written or parsed for a row: only a
// nested object or array is decoded from its JSON text.

import (
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"
)

// rowsAs collects the rows of a run, each as a T.
func rowsAs[T any](run func(row func(*Stmt) error) error) ([]T, error) {
	rows := []T{}
	p := planOf(reflect.TypeOf((*T)(nil)).Elem())
	err := run(func(s *Stmt) error {
		rows = append(rows, *new(T))
		return p.fill(s, unsafe.Pointer(&rows[len(rows)-1]))
	})
	if err != nil {
		return nil, err
	}
	return rows, nil
}

func (db *DB) each(sql string, params []any, row func(*Stmt) error) error {
	if err := db.enter(); err != nil {
		return err
	}
	defer db.life.RUnlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	s, err := db.take(sql)
	if err != nil {
		return err
	}
	defer db.give(s)
	return s.run(params, row)
}

func (tx *Tx) each(sql string, params []any, row func(*Stmt) error) error {
	if tx.done {
		return txEnded()
	}
	s, err := tx.take(sql)
	if err != nil {
		return err
	}
	defer tx.give(s)
	return s.run(params, row)
}

// query is one run of a prepared statement with params, row called at each of its rows (nil:
// the rows are not wanted).
func (s *Stmt) query(params []any, row func(*Stmt) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.usable(); err != nil {
		return err
	}
	s.endStep()
	if s.tx == nil {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
	}
	return s.run(params, row)
}

// run binds params and steps the statement to its end, calling row at each row; an error of
// row's ends the run. With no row function the rows are not read.
func (s *Stmt) run(params []any, row func(*Stmt) error) error {
	if row == nil && s.one {
		// one call into the engine for the whole run, where a reset, a bind for each value and
		// two steps were five for an insert of two values: ten inserts in a transaction took
		// 34 µs without cgo and take 30 (with cgo, where the five were three, 28 as before).
		// Only for a write, whose rows are one: the call hands back every row as text, which
		// the rows of a query that nobody reads are not worth
		_, err := s.runJSON(params)
		if err != nil {
			cStmtReset(s.h)
		}
		return err
	}
	if err := s.start(params); err != nil {
		return err
	}
	for {
		ok, err := s.advance(row != nil)
		if err == nil && ok {
			if row == nil {
				continue
			}
			if err = row(s); err == nil {
				continue
			}
		}
		if err != nil {
			s.noRow()
			cStmtReset(s.h)
		}
		return err
	}
}

// advance steps to the next row, and reads it when read is set: false at the end.
func (s *Stmt) advance(read bool) (bool, error) {
	if read {
		return s.read()
	}
	st := cStep(s.h)
	if st < 0 {
		return false, s.errOf(st)
	}
	return st == StatusRow, nil
}

// values encodes params as the values of a run: every value's bytes end to end in one buffer
// the statement keeps between runs, and each value's type, length and address there. The
// caller keeps the buffer alive across the call that takes the values.
func (s *Stmt) values(params []any) (vals []boundValue, buf []byte, err error) {
	buf, vals = s.bindBuf[:0], s.bindVals[:0]
	for i, p := range params {
		if buf, vals, err = appendBound(buf, vals, p); err != nil {
			return nil, nil, errorOf(StatusInvalidArg, fmt.Sprintf("parameter %d: %v", i+1, err))
		}
	}
	buf = locate(buf, vals)
	if s.bindVals = vals; cap(buf) <= 1<<16 {
		s.bindBuf = buf // (the room a large document took is not kept)
	}
	return vals, buf, nil
}

// appendBound appends one value's bytes to buf, and to vals the value with where they begin
// in buf: locate makes that an address once the buffer is whole.
func appendBound(buf []byte, vals []boundValue, p any) ([]byte, []boundValue, error) {
	buf, off, n, typ, err := appendValue(buf, p)
	return buf, append(vals, boundValue{at: uintptr(off), length: uintptr(n), typ: uint32(typ)}), err
}

func locate(buf []byte, vals []boundValue) []byte {
	buf = append(buf, 0) // (so a value of no bytes at the end still has an address)
	base := uintptr(unsafe.Pointer(&buf[0]))
	for i := range vals {
		vals[i].at += base
	}
	return buf
}

// start resets the statement and binds params to its placeholders: the beginning of a run.
func (s *Stmt) start(params []any) error {
	vals, buf, err := s.values(params)
	if err != nil {
		return err
	}
	st := cStart(s.h, vals)
	runtime.KeepAlive(buf)
	if st < 0 {
		return s.refused(st)
	}
	return nil
}

// runJSON binds params and runs the statement to its end in one call: its rows as the text of
// one JSON array, in the engine's memory until the statement's next call.
func (s *Stmt) runJSON(params []any) ([]byte, error) {
	vals, buf, err := s.values(params)
	if err != nil {
		return nil, err
	}
	text, st := cRun(s.h, vals)
	runtime.KeepAlive(buf)
	if st < 0 {
		return nil, s.refused(st)
	}
	return text, nil
}

// writesOne says whether sql begins with a word of a statement that writes records and
// answers with one row.
func writesOne(sql string) bool {
	i := 0
	for i < len(sql) && (sql[i] == ' ' || sql[i] == '\n' || sql[i] == '\t' || sql[i] == '\r') {
		i++
	}
	j := i
	for j < len(sql) && j-i < 7 && (sql[j]|0x20) >= 'a' && (sql[j]|0x20) <= 'z' {
		j++
	}
	switch w := sql[i:j]; len(w) {
	case 3:
		return strings.EqualFold(w, "PUT")
	case 6:
		return strings.EqualFold(w, "INSERT") || strings.EqualFold(w, "UPDATE") || strings.EqualFold(w, "DELETE")
	}
	return false
}

// refused is the error of a run the engine did not begin or did not finish.
func (s *Stmt) refused(st int32) error {
	msg, pos := s.last()
	if st == StatusInvalidArg && msg == "" { // (the one bind the engine refuses without saying why)
		msg = "more values bound than the statement has placeholders"
	}
	return newError(st, msg, pos)
}

// read steps to the next row and reads it: false at the end or on an error.
func (s *Stmt) read() (bool, error) {
	if s.vals == nil {
		s.vals, s.names = rowRoom(8)
	}
	st, n := cRow(s.h, true, s.vals, s.names)
	if st == StatusRow && int(n) > len(s.vals) {
		s.vals, s.names = rowRoom(int(n))
		cRow(s.h, false, s.vals, s.names)
	}
	if st != StatusRow {
		s.noRow()
		if st < 0 {
			return false, s.errOf(st)
		}
		return false, nil
	}
	s.n = int(n)
	if s.cols == nil || !s.cols.same(s.names[:n]) {
		s.cols = s.shape()
	}
	return true, nil
}

// noRow says the statement is at no row: what the last one pointed at is the engine's again.
func (s *Stmt) noRow() { s.n = 0 }

// columns are the names that rows of one shape share: Go strings made once for the shape, not
// once per row.
type columns struct {
	names []string
	plan  *plan   // the type last filled from rows of this shape,
	to    []int32 // and the field of it each column goes into (-1: none)
}

// same reports whether names, a row's column names in the engine's memory, are these.
func (c *columns) same(names []unsafe.Pointer) bool {
	if len(names) != len(c.names) {
		return false
	}
	for i, want := range c.names {
		p := names[i]
		for k := 0; k < len(want); k++ {
			if *(*byte)(unsafe.Add(p, k)) != want[k] {
				return false
			}
		}
		if *(*byte)(unsafe.Add(p, len(want))) != 0 {
			return false
		}
	}
	return true
}

// shape is the columns of the row just read: the ones met before, for a row of the same
// names in the same order (the statement keeps them between its runs).
func (s *Stmt) shape() *columns {
	now := s.names[:s.n]
	for _, c := range s.seen {
		if c.same(now) {
			return c
		}
	}
	c := &columns{names: make([]string, len(now))}
	for i, p := range now {
		c.names[i] = goString(p)
	}
	if len(s.seen) < 16 { // (SELECT * over records of different fields has a few)
		s.seen = append(s.seen, c)
	}
	return c
}

// match works out which field of p's struct each column goes into.
func (c *columns) match(p *plan) {
	c.plan, c.to = p, make([]int32, len(c.names))
	for i, name := range c.names {
		at, ok := p.byName[name]
		if !ok {
			at = -1
			for k := range p.fields {
				if strings.EqualFold(p.fields[k].name, name) {
					at = int32(k)
					break
				}
			}
		}
		c.to[i] = at
	}
}

// rowMap is the row just read as a map: what Query returns for it.
func (s *Stmt) rowMap() (map[string]any, error) {
	if s.n == 0 {
		return nil, errorOf(StatusTxState, "no current row")
	}
	m := make(map[string]any, s.n)
	for i, name := range s.cols.names {
		x, err := s.value(&s.vals[i])
		if err != nil {
			return nil, err
		}
		m[name] = x
	}
	return m, nil
}

// value copies one value of the row into Go memory, as a map holds it: nil, bool, int64 (a
// uint64 past its range), float64, string, []byte, and for an object or an array the
// map[string]any or []any that encoding/json makes of it, its numbers as these (decodeValue).
func (s *Stmt) value(v *dbValue) (any, error) {
	switch v.typ {
	case typeUint64:
		if u := *(*uint64)(v.data); u <= math.MaxInt64 {
			return int64(u), nil
		}
	case typeJSON:
		text, err := s.jsonOf(v)
		if err != nil {
			return nil, err
		}
		return s.dec.decode(text)
	}
	return s.db.valueOut(v)
}

// jsonOf is v as JSON text, in the engine's memory: valid until this thread's next call.
func (s *Stmt) jsonOf(v *dbValue) ([]byte, error) {
	text, st := cValueJSON(s.db.h, v)
	if st < 0 {
		return nil, errorOf(st, "")
	}
	return text, nil
}

// holds says what v is, for the error of a value that does not fit.
func (s *Stmt) holds(v *dbValue) string {
	switch v.typ {
	case typeNull:
		return "NULL"
	case typeBool:
		return strconv.FormatBool(*(*uint8)(v.data) != 0)
	case typeInt64:
		return strconv.FormatInt(*(*int64)(v.data), 10)
	case typeUint64:
		return strconv.FormatUint(*(*uint64)(v.data), 10)
	case typeFloat64:
		return strconv.FormatFloat(*(*float64)(v.data), 'g', -1, 64)
	case typeBytes:
		return "bytes"
	case typeJSON:
		if text, _ := s.jsonOf(v); len(text) > 0 && text[0] == '[' {
			return "an array"
		}
		return "an object"
	}
	return "text"
}

// misfit is err, why the value of column col did not go into a t, as a *ColumnError.
func (s *Stmt) misfit(col int, t reflect.Type, err error) error {
	if _, engine := err.(*Error); err == nil || engine {
		return err
	}
	e := &ColumnError{Column: s.cols.names[col], Holds: s.holds(&s.vals[col]), Type: t.String()}
	if err != errMisfit {
		e.Err = err
	}
	return e
}

// ---------------------------------------------------------------------------
// A row into a type of the caller's

// plan is how a row becomes a value of one Go type, worked out once per type.
type plan struct {
	typ    reflect.Type
	asMap  bool             // map[string]any: the row as Query returns it
	first  setter           // a type that is one value: the row's first column
	strct  reflect.Type     // a struct, or a pointer to one (ptr), filled by column name:
	ptr    bool             // each row is then a new struct
	fields []field          // its fields,
	byName map[string]int32 // and each by its name
}

// field is one field of a struct that a column may fill.
type field struct {
	name   string
	typ    reflect.Type
	set    setter
	offset uintptr // where it is in the struct,
	index  []int   // or the way to it, when a struct embedded by pointer is on the way
}

// setter puts the value v, which is not NULL, into the Go value at p; errMisfit when v is not
// of a kind or size that goes into it.
type setter func(s *Stmt, v *dbValue, p unsafe.Pointer) error

var (
	errMisfit = errors.New("the value does not fit")
	plans     sync.Map // reflect.Type -> *plan

	rowType             = reflect.TypeOf(map[string]any(nil))
	timeType            = reflect.TypeOf(time.Time{})
	jsonUnmarshalerType = reflect.TypeOf((*json.Unmarshaler)(nil)).Elem()
	textUnmarshalerType = reflect.TypeOf((*encoding.TextUnmarshaler)(nil)).Elem()
)

// oneValue reports whether a struct type is read as one value, not field by field.
func oneValue(t reflect.Type) bool {
	p := reflect.PointerTo(t)
	return t == timeType || p.Implements(jsonUnmarshalerType) || p.Implements(textUnmarshalerType)
}

func planOf(t reflect.Type) *plan {
	if p, ok := plans.Load(t); ok {
		return p.(*plan)
	}
	p := &plan{typ: t}
	st := t
	if t.Kind() == reflect.Pointer {
		st = t.Elem()
	}
	switch {
	case t.Kind() == reflect.Map && t.ConvertibleTo(rowType):
		p.asMap = true
	case st.Kind() == reflect.Struct && !oneValue(st):
		p.strct, p.ptr = st, st != t
		p.fields = structFields(st)
		p.byName = make(map[string]int32, len(p.fields))
		for i := range p.fields {
			p.byName[p.fields[i].name] = int32(i)
		}
	default:
		p.first = setterOf(t)
	}
	plans.Store(t, p) // (two goroutines may each have made one: they are alike)
	return p
}

// fill makes the row just read into the T at dst, a new one.
func (p *plan) fill(s *Stmt, dst unsafe.Pointer) error {
	if p.asMap {
		m, err := s.rowMap()
		*(*map[string]any)(dst) = m
		return err
	}
	if p.first != nil {
		if s.n == 0 || s.vals[0].typ == typeNull {
			return nil
		}
		return s.misfit(0, p.typ, p.first(s, &s.vals[0], dst))
	}
	if p.ptr {
		made := reflect.New(p.strct).UnsafePointer()
		*(*unsafe.Pointer)(dst) = made
		dst = made
	}
	cols := s.cols
	if cols.plan != p {
		cols.match(p)
	}
	for i, at := range cols.to {
		v := &s.vals[i]
		if at < 0 || v.typ == typeNull {
			continue
		}
		f := &p.fields[at]
		var to unsafe.Pointer
		if f.index == nil {
			to = unsafe.Add(dst, f.offset)
		} else {
			to = fieldAt(reflect.NewAt(p.strct, dst).Elem(), f.index)
		}
		if err := f.set(s, v, to); err != nil {
			return s.misfit(i, f.typ, err)
		}
	}
	return nil
}

// fieldAt is the address of the field at index in v, the embedded structs on the way made
// where their pointers are nil.
func fieldAt(v reflect.Value, index []int) unsafe.Pointer {
	for _, i := range index {
		if v.Kind() == reflect.Pointer {
			if v.IsNil() {
				v.Set(reflect.New(v.Type().Elem()))
			}
			v = v.Elem()
		}
		v = v.Field(i)
	}
	return v.Addr().UnsafePointer()
}

// structFields are the fields of a struct that a column may fill, as encoding/json finds
// them: an exported field under its json tag's name, else its own; json:"-" left out; the
// fields of an embedded struct as the struct's own. Of two fields of one name the one nearer
// the top counts and, at one depth, the tagged one; when that does not settle it, neither.
func structFields(t reflect.Type) []field {
	type found struct {
		field
		at     int // where it is among the struct's fields, in the order they are written
		depth  int
		tagged bool
	}
	var all []found
	onWay := map[reflect.Type]bool{}
	var walk func(t reflect.Type, offset uintptr, index []int, ptr bool)
	walk = func(t reflect.Type, offset uintptr, index []int, ptr bool) {
		onWay[t] = true
		defer delete(onWay, t)
		for i := 0; i < t.NumField(); i++ {
			sf := t.Field(i)
			name, _, _ := strings.Cut(sf.Tag.Get("json"), ",")
			if sf.Tag.Get("json") == "-" {
				continue
			}
			way := append(index[:len(index):len(index)], i)
			if sf.Anonymous {
				in, byPtr := sf.Type, sf.Type.Kind() == reflect.Pointer
				if byPtr {
					in = in.Elem()
				}
				if in.Kind() == reflect.Struct && name == "" && !oneValue(in) {
					// (a pointer to an unexported struct cannot be set from here: its fields are left out)
					if !onWay[in] && !(byPtr && !sf.IsExported()) {
						walk(in, offset+sf.Offset, way, ptr || byPtr)
					}
					continue
				}
			}
			if !sf.IsExported() {
				continue
			}
			f := found{field: field{name: name, typ: sf.Type, set: setterOf(sf.Type), offset: offset + sf.Offset}, at: len(all), depth: len(way), tagged: name != ""}
			if !f.tagged {
				f.name = sf.Name
			}
			if ptr {
				f.index = way
			}
			all = append(all, f)
		}
	}
	walk(t, 0, nil, false)
	sort.SliceStable(all, func(a, b int) bool {
		x, y := &all[a], &all[b]
		if x.name != y.name {
			return x.name < y.name
		}
		if x.depth != y.depth {
			return x.depth < y.depth
		}
		return x.tagged && !y.tagged
	})
	kept := all[:0]
	for i := 0; i < len(all); {
		k := i + 1
		for k < len(all) && all[k].name == all[i].name {
			k++
		}
		if k == i+1 || all[i+1].depth != all[i].depth || all[i+1].tagged != all[i].tagged {
			kept = append(kept, all[i])
		}
		i = k
	}
	sort.Slice(kept, func(a, b int) bool { return kept[a].at < kept[b].at })
	fields := make([]field, len(kept))
	for i := range kept {
		fields[i] = kept[i].field
	}
	return fields
}

// setterOf is how a value goes into a Go value of type t.
func setterOf(t reflect.Type) setter {
	if t.Kind() != reflect.Pointer {
		switch pt := reflect.PointerTo(t); {
		case t == timeType:
			return setTime
		case pt.Implements(jsonUnmarshalerType):
			return func(s *Stmt, v *dbValue, p unsafe.Pointer) error {
				text, err := s.jsonOf(v)
				if err != nil {
					return err
				}
				return reflect.NewAt(t, p).Interface().(json.Unmarshaler).UnmarshalJSON(text)
			}
		case pt.Implements(textUnmarshalerType):
			return func(_ *Stmt, v *dbValue, p unsafe.Pointer) error {
				if v.typ != typeString && v.typ != typeKey {
					return errMisfit
				}
				return reflect.NewAt(t, p).Interface().(encoding.TextUnmarshaler).UnmarshalText(bytesOf(dbSlice{v.data, v.length}))
			}
		}
	}
	switch t.Kind() {
	case reflect.Pointer:
		elem, set := t.Elem(), setterOf(t.Elem())
		return func(s *Stmt, v *dbValue, p unsafe.Pointer) error {
			made := reflect.New(elem).UnsafePointer()
			if err := set(s, v, made); err != nil {
				return err
			}
			*(*unsafe.Pointer)(p) = made
			return nil
		}
	case reflect.String:
		return setString
	case reflect.Bool:
		return setBool
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return setInt(t.Size())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return setUint(t.Size())
	case reflect.Float32, reflect.Float64:
		return setFloat(t.Size())
	case reflect.Interface:
		if t.NumMethod() == 0 {
			return func(s *Stmt, v *dbValue, p unsafe.Pointer) error {
				x, err := s.value(v)
				*(*any)(p) = x
				return err
			}
		}
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			array := setJSON(t)
			return func(s *Stmt, v *dbValue, p unsafe.Pointer) error {
				if v.typ != typeBytes {
					return array(s, v, p)
				}
				*(*[]byte)(p) = append([]byte{}, bytesOf(dbSlice{v.data, v.length})...)
				return nil
			}
		}
	}
	return setJSON(t)
}

// setJSON is the setter of a type that an object or an array is decoded into by encoding/json.
func setJSON(t reflect.Type) setter {
	return func(s *Stmt, v *dbValue, p unsafe.Pointer) error {
		if v.typ != typeJSON {
			return errMisfit
		}
		text, err := s.jsonOf(v)
		if err != nil {
			return err
		}
		return json.Unmarshal(text, reflect.NewAt(t, p).Interface())
	}
}

func setString(_ *Stmt, v *dbValue, p unsafe.Pointer) error {
	if v.typ != typeString && v.typ != typeKey {
		return errMisfit
	}
	*(*string)(p) = string(bytesOf(dbSlice{v.data, v.length}))
	return nil
}

func setBool(_ *Stmt, v *dbValue, p unsafe.Pointer) error {
	if v.typ != typeBool {
		return errMisfit
	}
	*(*bool)(p) = *(*uint8)(v.data) != 0
	return nil
}

func setTime(_ *Stmt, v *dbValue, p unsafe.Pointer) error {
	if v.typ != typeString && v.typ != typeKey {
		return errMisfit
	}
	t, err := time.Parse(time.RFC3339, string(bytesOf(dbSlice{v.data, v.length})))
	if err != nil {
		return err
	}
	*(*time.Time)(p) = t
	return nil
}

// whole is the whole number v holds, when an int64 holds it. A float64 counts when it has no
// fraction and is exact (up to 2^53).
func whole(v *dbValue) (int64, bool) {
	switch v.typ {
	case typeInt64:
		return *(*int64)(v.data), true
	case typeUint64:
		u := *(*uint64)(v.data)
		return int64(u), u <= math.MaxInt64
	case typeFloat64:
		f := *(*float64)(v.data)
		return int64(f), f >= -1<<53 && f <= 1<<53 && f == math.Trunc(f)
	}
	return 0, false
}

func setInt(size uintptr) setter {
	lo, hi := int64(math.MinInt64), int64(math.MaxInt64)
	if size < 8 {
		hi = 1<<(size*8-1) - 1
		lo = -hi - 1
	}
	return func(_ *Stmt, v *dbValue, p unsafe.Pointer) error {
		i, ok := whole(v)
		if !ok || i < lo || i > hi {
			return errMisfit
		}
		switch size {
		case 1:
			*(*int8)(p) = int8(i)
		case 2:
			*(*int16)(p) = int16(i)
		case 4:
			*(*int32)(p) = int32(i)
		default:
			*(*int64)(p) = i
		}
		return nil
	}
}

func setUint(size uintptr) setter {
	hi := uint64(math.MaxUint64)
	if size < 8 {
		hi = 1<<(size*8) - 1
	}
	return func(_ *Stmt, v *dbValue, p unsafe.Pointer) error {
		var u uint64
		if v.typ == typeUint64 {
			u = *(*uint64)(v.data)
		} else if i, ok := whole(v); ok && i >= 0 {
			u = uint64(i)
		} else {
			return errMisfit
		}
		if u > hi {
			return errMisfit
		}
		switch size {
		case 1:
			*(*uint8)(p) = uint8(u)
		case 2:
			*(*uint16)(p) = uint16(u)
		case 4:
			*(*uint32)(p) = uint32(u)
		default:
			*(*uint64)(p) = u
		}
		return nil
	}
}

func setFloat(size uintptr) setter {
	return func(_ *Stmt, v *dbValue, p unsafe.Pointer) error {
		var f float64
		switch v.typ {
		case typeFloat64:
			f = *(*float64)(v.data)
		case typeInt64:
			f = float64(*(*int64)(v.data))
		case typeUint64:
			f = float64(*(*uint64)(v.data))
		default:
			return errMisfit
		}
		if size == 8 {
			*(*float64)(p) = f
		} else if math.Abs(f) <= math.MaxFloat32 {
			*(*float32)(p) = float32(f)
		} else {
			return errMisfit
		}
		return nil
	}
}
