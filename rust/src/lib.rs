//! edbe for Rust: an embedded database (documents, relationships, search and permissions in
//! one file). The engine is linked from the static library this crate carries; nothing is
//! compiled but this crate's Rust.
//!
//! ```no_run
//! use edbe::Database;
//! let db = Database::open("app.edbe")?;
//! db.put("users:a01", r#"{"name":"A01","city":"O-01","age":36}"#)?;
//! let rows = db.query("SELECT name, age FROM users WHERE city = ?", &["O-01".into()])?;
//! assert_eq!(rows[0].get::<String>("name")?, "A01");
//! let people: Vec<(String, i64)> = db.query_as("SELECT name, age FROM users", &[])?;
//! assert_eq!(people, [("A01".to_string(), 36)]);
//! # Ok::<(), edbe::Error>(())
//! ```
//!
//! A row reaches the caller as the values the record holds, read from the engine's own row: a
//! [`Row`], or a type of the caller's ([`FromRow`]). No JSON is written or parsed for it;
//! `query_json` returns the rows as the text of one JSON array instead, to hand on as it is,
//! and [`Statement::rows`] reads a result row by row without keeping it.
//! A `Database` may be shared between threads; a `Transaction` or a `Statement` stays on the
//! thread that made it.

use std::cell::{OnceCell, RefCell};
use std::collections::HashMap;
use std::ffi::{c_char, c_void, CStr, CString};
use std::fmt::{self, Write as _};
use std::marker::PhantomData;
use std::sync::Arc;

mod ffi {
    use super::*;

    #[repr(C)]
    #[derive(Clone, Copy)]
    pub struct Slice {
        pub data: *const c_void,
        pub length: usize,
    }

    // DB_Change (ABI 1.9)
    #[repr(C)]
    pub struct Change {
        pub kind: u32,
        pub flags: u32,
        pub collection: Slice,
        pub id: Slice,
        pub doc: Slice,
    }

    pub type CommitFn = Option<unsafe extern "C" fn(ctx: *mut c_void, txid: u64, changes: Slice)>;

    #[repr(C)]
    #[derive(Clone, Copy)]
    pub struct Value {
        pub data: *const c_void,
        pub length: usize,
        pub ty: u32,
    }

    #[repr(C)]
    pub struct Options {
        pub struct_size: u32,
        pub page_size: u32,
        pub durability: i32,
        pub read_only: u8,
        pub create_if_missing: u8,
        pub exclusive: u8,
        pub _pad: u8,
        pub busy_timeout_ms: u32,
        pub max_document_bytes: u64,
        pub max_query_memory: u64,
        pub max_tx_memory: u64,
        pub max_traversal_depth: u32,
        pub max_snapshots: u32,
        pub reserved0: u64,
        pub alloc: *const c_void,
        pub free: *const c_void,
        pub alloc_ctx: *const c_void,
        pub log: *const c_void,
        pub log_ctx: *const c_void,
        pub journal: u8,
        pub replica: u8,
        pub _pad2: [u8; 6],
        pub reserved1: u64,
        pub wal: u8,
        pub _pad3: [u8; 7],
        pub wal_checkpoint_bytes: u64,
        pub mode: u8,
        pub _pad4: [u8; 7],
        pub encryption_key: *const c_void,
        pub encryption_key_len: u64,
    }

    extern "C" {
        pub fn db_options_init(o: *mut Options);
        pub fn db_open(path: *const c_char, o: *const Options, out: *mut *mut c_void) -> i32;
        pub fn db_close(db: *mut c_void) -> i32;
        pub fn db_errmsg(db: *const c_void) -> *const c_char;
        pub fn db_errpos(db: *const c_void) -> i32;
        pub fn db_tx_errmsg(tx: *const c_void) -> *const c_char;
        pub fn db_tx_errpos(tx: *const c_void) -> i32;
        pub fn db_status_str(s: i32) -> *const c_char;
        pub fn db_version() -> *const c_char;
        pub fn db_abi_version() -> u32;
        pub fn db_set_label(db: *mut c_void, label: *const c_char) -> i32;
        pub fn db_set_principal(db: *mut c_void, principal: *const c_char) -> i32;
        pub fn db_tx_set_label(tx: *mut c_void, label: *const c_char) -> i32;
        pub fn db_tx_set_principal(tx: *mut c_void, principal: *const c_char) -> i32;
        pub fn db_execute(db: *mut c_void, sql: *const c_char) -> i32;
        pub fn db_prepare(db: *mut c_void, sql: *const c_char, out: *mut *mut c_void) -> i32;
        pub fn db_tx_prepare(tx: *mut c_void, sql: *const c_char, out: *mut *mut c_void) -> i32;
        pub fn db_bind(stmt: *mut c_void, index: u32, value: *const Value) -> i32;
        pub fn db_step(stmt: *mut c_void) -> i32;
        pub fn db_stmt_result(stmt: *mut c_void) -> *mut c_void;
        pub fn db_stmt_reset(stmt: *mut c_void) -> i32;
        pub fn db_result_column_count(result: *mut c_void) -> u32;
        pub fn db_result_column_name(result: *mut c_void, col: u32) -> *const c_char;
        pub fn db_result_value(result: *mut c_void, col: u32, out: *mut Value) -> i32;
        pub fn db_value_to_json(db: *mut c_void, value: *const Value, out: *mut Slice) -> i32;
        pub fn db_stmt_run(stmt: *mut c_void, values: *const Value, count: u32, out: *mut Slice) -> i32;
        pub fn db_stmt_run_many(stmt: *mut c_void, params: Slice, out: *mut Slice) -> i32;
        pub fn db_stmt_run_values(stmt: *mut c_void, values: *const Value, rows: u32, columns: u32, affected: *mut u64) -> i32; // ABI 1.11
        pub fn db_stmt_finalize(stmt: *mut c_void) -> i32;
        pub fn db_stmt_set_label(stmt: *mut c_void, label: *const c_char) -> i32; // ABI 1.9
        pub fn db_stmt_set_principal(stmt: *mut c_void, principal: *const c_char) -> i32; // ABI 1.9
        pub fn db_begin(db: *mut c_void, mode: i32, out: *mut *mut c_void) -> i32;
        pub fn db_begin_as(db: *mut c_void, mode: i32, label: *const c_char, principal: *const c_char, out: *mut *mut c_void) -> i32;
        pub fn db_tx_execute(tx: *mut c_void, sql: *const c_char) -> i32;
        pub fn db_commit(tx: *mut c_void) -> i32;
        pub fn db_rollback(tx: *mut c_void) -> i32;
        pub fn db_set_commit_hook(db: *mut c_void, f: CommitFn, ctx: *mut c_void, flags: u32) -> i32; // ABI 1.9
        pub fn db_changes_next(changes: Slice, pos: *mut usize, out: *mut Change) -> i32; // ABI 1.9
        pub fn db_interrupt(db: *mut c_void);
        pub fn db_tx_interrupt(tx: *mut c_void);
        pub fn db_stats(db: *mut c_void, out: *mut super::Stats) -> i32;
        pub fn db_stats_reset(db: *mut c_void);
        pub fn db_index_seeks(db: *mut c_void, index: *const c_char) -> u64;
        pub fn db_check(db: *mut c_void, report: *mut Slice) -> i32;
        pub fn db_compact(db: *mut c_void, dest: *const c_char) -> i32;
        pub fn db_checkpoint(db: *mut c_void) -> i32;
    }
}

/// The engine's status codes (`DB_OK`, `DB_ERR_NOT_FOUND`, ... in `edbe.h`); `as i32` gives the
/// number. An [`Error`] carries one of the negative ones.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash)]
#[repr(i32)]
pub enum Status {
    Ok = 0,
    Row = 1,
    Done = 2,
    NotFound = -1,
    Exists = -2,
    InvalidArg = -3,
    Syntax = -4,
    Schema = -5,
    NoIndex = -6,
    Conflict = -7,
    Busy = -8,
    ReadOnly = -9,
    Io = -10,
    Corrupt = -11,
    Version = -12,
    NoMem = -13,
    Limit = -14,
    TxState = -15,
    Interrupted = -16,
    Denied = -17,
    Constraint = -18,
    Internal = -99,
}

impl Status {
    const ALL: [Status; 22] = [
        Status::Ok, Status::Row, Status::Done, Status::NotFound, Status::Exists, Status::InvalidArg,
        Status::Syntax, Status::Schema, Status::NoIndex, Status::Conflict, Status::Busy, Status::ReadOnly,
        Status::Io, Status::Corrupt, Status::Version, Status::NoMem, Status::Limit, Status::TxState,
        Status::Interrupted, Status::Denied, Status::Constraint, Status::Internal,
    ];

    /// The status of a code, `None` for a number `edbe.h` does not list.
    pub fn from_code(code: i32) -> Option<Status> {
        Status::ALL.iter().copied().find(|s| *s as i32 == code)
    }

    /// The name `edbe.h` gives it: `"DB_ERR_BUSY"`.
    pub fn name(self) -> String {
        unsafe { text(ffi::db_status_str(self as i32)) }
    }

    // What an error says when the engine gave it no message of its own.
    fn says(self) -> &'static str {
        match self {
            Status::Ok | Status::Row | Status::Done => "",
            Status::NotFound => "not found",
            Status::Exists => "already exists",
            Status::InvalidArg => "invalid argument",
            Status::Syntax => "syntax error",
            Status::Schema => "schema error",
            Status::NoIndex => "no index can answer the statement",
            Status::Conflict => "conflict",
            Status::Busy => "the database is busy: another writer held it past the busy timeout",
            Status::ReadOnly => "the database or transaction is read-only",
            Status::Io => "input/output error",
            Status::Corrupt => "the file is corrupt",
            Status::Version => "the file was written by an incompatible engine",
            Status::NoMem => "out of memory",
            Status::Limit => "a limit was reached",
            Status::TxState => "the transaction cannot go on: roll it back",
            Status::Interrupted => "interrupted",
            Status::Denied => "permission denied",
            Status::Constraint => "a declared constraint refused the write",
            Status::Internal => "internal error",
        }
    }
}

/// An engine error: its status (`-3`, named `DB_ERR_INVALID_ARG`), its message, and the byte
/// offset in the statement text the engine noted for it (`-1` when none).
#[derive(Debug, Clone, PartialEq)]
pub struct Error {
    pub status: i32,
    pub name: String,
    pub message: String,
    pub pos: i32,
}

impl Error {
    /// The status as a [`Status`]; a code this crate does not know (from a newer engine) reads
    /// as [`Status::Internal`], and `status` keeps its number.
    pub fn kind(&self) -> Status {
        Status::from_code(self.status).unwrap_or(Status::Internal)
    }
}

impl fmt::Display for Error {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        if self.message.is_empty() {
            write!(f, "{}", self.name)
        } else {
            write!(f, "{}: {}", self.name, self.message)
        }
    }
}

impl std::error::Error for Error {}

pub type Result<T> = std::result::Result<T, Error>;

/// A value where it lies: a parameter bound to a `?` of a statement, and what a column of a
/// row holds when a [`FromValue`] type is made of it.
#[derive(Debug, Clone, PartialEq)]
pub enum Value<'a> {
    Null,
    Bool(bool),
    Int(i64),
    UInt(u64),
    Float(f64),
    Text(&'a str),
    Bytes(&'a [u8]),
    /// a JSON document (an object or array) as text
    Json(&'a str),
}

impl From<bool> for Value<'_> { fn from(v: bool) -> Self { Value::Bool(v) } }
impl From<i32> for Value<'_> { fn from(v: i32) -> Self { Value::Int(v as i64) } }
impl From<i64> for Value<'_> { fn from(v: i64) -> Self { Value::Int(v) } }
impl From<u32> for Value<'_> { fn from(v: u32) -> Self { Value::Int(v as i64) } }
impl From<u64> for Value<'_> { fn from(v: u64) -> Self { Value::UInt(v) } }
impl From<f64> for Value<'_> { fn from(v: f64) -> Self { Value::Float(v) } }
impl<'a> From<&'a str> for Value<'a> { fn from(v: &'a str) -> Self { Value::Text(v) } }
impl<'a> From<&'a String> for Value<'a> { fn from(v: &'a String) -> Self { Value::Text(v) } }
impl<'a> From<&'a [u8]> for Value<'a> { fn from(v: &'a [u8]) -> Self { Value::Bytes(v) } }
impl<'a, T: Into<Value<'a>>> From<Option<T>> for Value<'a> {
    fn from(v: Option<T>) -> Self { v.map_or(Value::Null, Into::into) }
}
/// A cell of a row binds as the value it holds.
impl<'a> From<&'a Cell> for Value<'a> {
    fn from(c: &'a Cell) -> Self {
        match c {
            Cell::Null => Value::Null,
            Cell::Bool(b) => Value::Bool(*b),
            Cell::Int(n) => Value::Int(*n),
            Cell::UInt(n) => Value::UInt(*n),
            Cell::Float(f) => Value::Float(*f),
            Cell::Text(s) => Value::Text(s),
            Cell::Bytes(b) => Value::Bytes(b),
            Cell::Json(s) => Value::Json(s),
        }
    }
}

/// One value of a row, as the record holds it. A whole number is an `Int` (a `UInt` past
/// `i64`'s range) and a number with a fraction a `Float`; the `id` column is an `Int` in an
/// `ID INTEGER` collection and `Text` otherwise.
#[derive(Debug, Clone, PartialEq)]
pub enum Cell {
    Null,
    Bool(bool),
    Int(i64),
    UInt(u64),
    Float(f64),
    Text(String),
    Bytes(Vec<u8>),
    /// an object or an array, as JSON text
    Json(String),
}

impl From<Value<'_>> for Cell {
    fn from(v: Value<'_>) -> Self {
        match v {
            Value::Null => Cell::Null,
            Value::Bool(b) => Cell::Bool(b),
            Value::Int(n) => Cell::Int(n),
            Value::UInt(n) => Cell::UInt(n),
            Value::Float(f) => Cell::Float(f),
            Value::Text(s) => Cell::Text(s.to_string()),
            Value::Bytes(b) => Cell::Bytes(b.to_vec()),
            Value::Json(s) => Cell::Json(s.to_string()),
        }
    }
}

/// A type one value of a row is read as: what [`Row::get`] returns, and what a tuple or a
/// single value of [`FromRow`] is made of. It is implemented for the integers and floats,
/// `bool`, `String`, `Vec<u8>`, [`Cell`] (any value) and `Option<T>` (`None` for `NULL`).
/// A whole number goes into every integer type that holds it and into the floats, a number
/// with a fraction into the floats only; nothing else is converted.
///
/// Implement it for a type of your own that one column holds: a date kept as text, a nested
/// object ([`Value::Json`], its JSON text) read with a JSON parser.
pub trait FromValue: Sized {
    /// What the type takes, as an error says it: `"a whole number that fits i32"`.
    const WANTED: &'static str;
    /// The value as this type; `None` when it does not fit.
    fn from_value(value: Value<'_>) -> Option<Self>;
}

macro_rules! whole_from_value {
    ($($t:ident)+) => {$(
        impl FromValue for $t {
            const WANTED: &'static str = concat!("a whole number that fits ", stringify!($t));
            fn from_value(value: Value<'_>) -> Option<Self> {
                let n: i128 = match value {
                    Value::Int(n) => n.into(),
                    Value::UInt(n) => n.into(),
                    // (a float that is whole and exact, to 2^53: a number stored as 3.0)
                    Value::Float(f) if f.fract() == 0.0 && f.abs() <= 9007199254740992.0 => f as i128,
                    _ => return None,
                };
                n.try_into().ok()
            }
        }
    )+};
}
whole_from_value!(i8 i16 i32 i64 isize u8 u16 u32 u64 usize);

impl FromValue for f64 {
    const WANTED: &'static str = "a number";
    fn from_value(value: Value<'_>) -> Option<Self> {
        match value {
            Value::Float(f) => Some(f),
            Value::Int(n) => Some(n as f64),
            Value::UInt(n) => Some(n as f64),
            _ => None,
        }
    }
}
impl FromValue for f32 {
    const WANTED: &'static str = "a number";
    fn from_value(value: Value<'_>) -> Option<Self> { f64::from_value(value).map(|f| f as f32) }
}
impl FromValue for bool {
    const WANTED: &'static str = "a bool";
    fn from_value(value: Value<'_>) -> Option<Self> {
        match value { Value::Bool(b) => Some(b), _ => None }
    }
}
impl FromValue for String {
    const WANTED: &'static str = "text";
    fn from_value(value: Value<'_>) -> Option<Self> {
        match value { Value::Text(s) => Some(s.to_string()), _ => None }
    }
}
impl FromValue for Vec<u8> {
    const WANTED: &'static str = "bytes";
    fn from_value(value: Value<'_>) -> Option<Self> {
        match value { Value::Bytes(b) => Some(b.to_vec()), _ => None }
    }
}
impl FromValue for Cell {
    const WANTED: &'static str = "a value";
    fn from_value(value: Value<'_>) -> Option<Self> { Some(value.into()) }
}
impl<T: FromValue> FromValue for Option<T> {
    const WANTED: &'static str = T::WANTED;
    fn from_value(value: Value<'_>) -> Option<Self> {
        match value { Value::Null => Some(None), v => T::from_value(v).map(Some) }
    }
}

/// How a column of a row is named: by its name (`"age"`) or by its position (`0`).
pub trait ColumnIndex: sealed::Sealed {
    #[doc(hidden)]
    fn by(&self) -> By<'_>;
}
impl ColumnIndex for usize { fn by(&self) -> By<'_> { By::At(*self) } }
impl ColumnIndex for &str { fn by(&self) -> By<'_> { By::Name(self) } }

#[doc(hidden)]
#[derive(Clone, Copy)]
pub enum By<'a> {
    At(usize),
    Name(&'a str),
}

mod sealed {
    pub trait Sealed {}
    impl Sealed for usize {}
    impl Sealed for &str {}
}

impl By<'_> {
    #[inline]
    fn find(self, columns: &[String]) -> Option<usize> {
        match self {
            By::At(i) => (i < columns.len()).then_some(i),
            By::Name(name) => columns.iter().position(|c| c == name),
        }
    }
}

// The error of a value that does not fit: the column, what it holds and what was wanted, or
// that the row has no such column.
fn misfit(columns: &[String], by: By<'_>, held: Value<'_>, wanted: &str) -> Error {
    let Some(at) = by.find(columns) else {
        let which = match by { By::At(i) => i.to_string(), By::Name(name) => name.to_string() };
        return invalid(&format!("the row has no column {which} (it has: {})", columns.join(", ")));
    };
    let holds = match held {
        Value::Null => "NULL".to_string(),
        Value::Bool(b) => b.to_string(),
        Value::Int(n) => n.to_string(),
        Value::UInt(n) => n.to_string(),
        Value::Float(f) => float_text(f),
        Value::Text(_) => "text".to_string(),
        Value::Bytes(_) => "bytes".to_string(),
        Value::Json(_) => "an object or an array".to_string(),
    };
    invalid(&format!("column {} holds {holds}, not {wanted}", columns[at]))
}

// The column names that rows of one shape share.
type Shape = Arc<[String]>;

// A row as the engine hands it out: the value and the name of each column.
type Whole = Vec<(ffi::Value, *const c_char)>;

/// One row of a query: its values by column name or position, each as what the record holds
/// (a [`Cell`]). Rows with the same columns share one list of names. A row never changes and
/// may be read from any thread; `{}` and `{:?}` print it as the JSON of one object.
#[derive(Clone, PartialEq)]
pub struct Row {
    columns: Shape,
    cells: Vec<Cell>,
}

impl Row {
    /// The value of a column, by name or position, as a `T` ([`FromValue`]). A column that is
    /// `NULL`, or that the row does not have, is `None` for an `Option<T>` and an error for
    /// any other type; so is a value that does not fit `T`, and the error names the column and
    /// what it holds.
    pub fn get<T: FromValue>(&self, column: impl ColumnIndex) -> Result<T> {
        let by = column.by();
        let held = by.find(&self.columns).map_or(Value::Null, |i| (&self.cells[i]).into());
        T::from_value(held.clone()).ok_or_else(|| misfit(&self.columns, by, held, T::WANTED))
    }

    /// The column is `NULL`, or the row does not have it.
    pub fn is_null(&self, column: impl ColumnIndex) -> bool {
        match column.by().find(&self.columns) {
            Some(i) => self.cells[i] == Cell::Null,
            None => true,
        }
    }

    /// The number of columns.
    pub fn len(&self) -> usize {
        self.cells.len()
    }

    /// The row has no column.
    pub fn is_empty(&self) -> bool {
        self.cells.is_empty()
    }

    /// The column names, in the row's order.
    pub fn columns(&self) -> &[String] {
        &self.columns
    }

    /// The columns in order, each with its name.
    pub fn iter(&self) -> impl Iterator<Item = (&str, &Cell)> {
        self.columns.iter().map(String::as_str).zip(&self.cells)
    }

    /// The row as the text of one JSON object; bytes are written in hexadecimal, as the engine
    /// writes them.
    pub fn to_json(&self) -> String {
        let mut out = String::from("{");
        for (i, (name, cell)) in self.iter().enumerate() {
            if i > 0 {
                out.push(',');
            }
            json_text(&mut out, name);
            out.push(':');
            match cell {
                Cell::Null => out.push_str("null"),
                Cell::Bool(b) => out.push_str(if *b { "true" } else { "false" }),
                Cell::Int(n) => { let _ = write!(out, "{n}"); }
                Cell::UInt(n) => { let _ = write!(out, "{n}"); }
                Cell::Float(f) if !f.is_finite() => out.push_str("null"),
                Cell::Float(f) => out.push_str(&float_text(*f)),
                Cell::Text(s) => json_text(&mut out, s),
                Cell::Bytes(b) => {
                    out.push('"');
                    for byte in b {
                        let _ = write!(out, "{byte:02x}");
                    }
                    out.push('"');
                }
                Cell::Json(s) => out.push_str(s),
            }
        }
        out.push('}');
        out
    }
}

// A float as JSON holds it: the digits that tell it from its neighbours, with an exponent when
// they would be many.
fn float_text(f: f64) -> String {
    if f == 0.0 || (1e-5..1e16).contains(&f.abs()) { format!("{f}") } else { format!("{f:e}") }
}

// Text as a JSON string, escaped as the engine escapes it.
fn json_text(out: &mut String, s: &str) {
    out.push('"');
    for c in s.chars() {
        match c {
            '"' => out.push_str("\\\""),
            '\\' => out.push_str("\\\\"),
            '\n' => out.push_str("\\n"),
            '\r' => out.push_str("\\r"),
            '\t' => out.push_str("\\t"),
            c if c < ' ' => { let _ = write!(out, "\\u{:04x}", c as u32); }
            c => out.push(c),
        }
    }
    out.push('"');
}

/// The value of a column; panics when the row has no such column ([`Row::get`] does not).
impl<C: ColumnIndex> std::ops::Index<C> for Row {
    type Output = Cell;
    fn index(&self, column: C) -> &Cell {
        match column.by().find(&self.columns) {
            Some(i) => &self.cells[i],
            None => panic!("{}", misfit(&self.columns, column.by(), Value::Null, "").message),
        }
    }
}

impl fmt::Display for Row {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(&self.to_json())
    }
}

impl fmt::Debug for Row {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(&self.to_json())
    }
}

/// The row a query is on, read where the engine holds it: what [`Rows::next`] hands out and
/// what [`FromRow`] makes a value from. Nothing is allocated for it: a number is read where it
/// lies, [`text`](Self::text) and [`bytes`](Self::bytes) borrow the engine's own, and
/// [`get`](Self::get) copies text only into the `String` it makes.
pub struct RowRef<'a> {
    rows: &'a Rows<'a>,
}

impl<'a> RowRef<'a> {
    /// The value of a column, by name or position, as a `T`: as [`Row::get`].
    #[inline]
    pub fn get<T: FromValue>(&self, column: impl ColumnIndex) -> Result<T> {
        let by = column.by();
        let got = match self.rows.find(by) {
            Some(i) => self.rows.read(i, T::from_value)?,
            None => T::from_value(Value::Null),
        };
        match got {
            Some(v) => Ok(v),
            None => Err(self.rows.misfit(by, T::WANTED)),
        }
    }

    /// The text of a column, by name or position, where the engine holds it: valid until the
    /// rows move on, and nothing is copied. An error for a column that holds anything else,
    /// `NULL` included ([`is_null`](Self::is_null) tells, `get::<Option<String>>` reads either).
    #[inline]
    pub fn text(&self, column: impl ColumnIndex) -> Result<&'a str> {
        let by = column.by();
        let v = self.rows.find(by).map_or(raw(&[], TYPE_NULL), |i| self.rows.raw(i));
        if v.ty == TYPE_STRING || v.ty == TYPE_KEY {
            // (UTF-8, but for a key an earlier engine stored: get::<String> reads that one)
            let b = lent(&v);
            if b.is_ascii() {
                return Ok(unsafe { std::str::from_utf8_unchecked(b) });
            }
            if let Ok(s) = std::str::from_utf8(b) {
                return Ok(s);
            }
        }
        Err(self.rows.misfit(by, "text"))
    }

    /// The bytes of a column that holds bytes, where the engine holds them: as
    /// [`text`](Self::text).
    #[inline]
    pub fn bytes(&self, column: impl ColumnIndex) -> Result<&'a [u8]> {
        let by = column.by();
        let v = self.rows.find(by).map_or(raw(&[], TYPE_NULL), |i| self.rows.raw(i));
        if v.ty == TYPE_BYTES { Ok(lent(&v)) } else { Err(self.rows.misfit(by, "bytes")) }
    }

    /// The column is `NULL`, or the row does not have it.
    pub fn is_null(&self, column: impl ColumnIndex) -> bool {
        match self.rows.find(column.by()) {
            Some(i) => self.rows.raw(i).ty == TYPE_NULL,
            None => true,
        }
    }

    /// The number of columns.
    pub fn len(&self) -> usize {
        self.rows.len()
    }

    /// The row has no column.
    pub fn is_empty(&self) -> bool {
        self.len() == 0
    }

    /// The column names, in the row's order. A statement that lists its columns has the same
    /// ones in every row; `SELECT *` has each record's own.
    pub fn columns(&self) -> &[String] {
        self.rows.columns.get_or_init(|| self.rows.shape(&self.rows.whole()))
    }

    /// The row copied out of the engine.
    pub fn to_row(&self) -> Result<Row> {
        let whole = self.rows.whole();
        let columns = self.rows.shape(&whole);
        let mut cells = Vec::with_capacity(whole.len());
        for (value, _) in whole.iter() {
            cells.push(self.rows.value(*value, |v| v.into())?);
        }
        Ok(Row { columns, cells })
    }
}

/// A type a row is read as: what `query_as` and `get_as` return. It is implemented for
///
/// - [`Row`], the row as it is (what `query` and `get` return);
/// - every [`FromValue`] type, read from the first column: `String`, `i64`, `Option<f64>` ...;
/// - tuples of them, up to eight, filled from the columns in order;
/// - `HashMap<String, Cell>`, the row by column name.
///
/// A struct of yours is filled by column name with [`from_row!`], or by an implementation
/// of your own:
///
/// ```
/// struct User { name: String, age: Option<i64>, city: String }
///
/// impl edbe::FromRow for User {
///     fn from_row(row: &edbe::RowRef<'_>) -> edbe::Result<Self> {
///         Ok(User {
///             name: row.get("name")?,
///             age: row.get("age")?,                                              // None when NULL or not there
///             city: row.get::<Option<String>>("city")?.unwrap_or_default(),      // "" when NULL or not there
///         })
///     }
/// }
/// ```
pub trait FromRow: Sized {
    fn from_row(row: &RowRef<'_>) -> Result<Self>;
}

impl FromRow for Row {
    fn from_row(row: &RowRef<'_>) -> Result<Self> {
        row.to_row()
    }
}

impl<T: FromValue> FromRow for T {
    fn from_row(row: &RowRef<'_>) -> Result<Self> {
        row.get(0)
    }
}

impl FromRow for HashMap<String, Cell> {
    fn from_row(row: &RowRef<'_>) -> Result<Self> {
        let row = row.to_row()?;
        Ok(row.columns.iter().cloned().zip(row.cells).collect())
    }
}

macro_rules! tuple_from_row {
    ($($t:ident $i:tt),+) => {
        impl<$($t: FromValue),+> FromRow for ($($t,)+) {
            fn from_row(row: &RowRef<'_>) -> Result<Self> {
                Ok(($(row.get::<$t>($i)?,)+))
            }
        }
    };
}
tuple_from_row!(A 0);
tuple_from_row!(A 0, B 1);
tuple_from_row!(A 0, B 1, C 2);
tuple_from_row!(A 0, B 1, C 2, D 3);
tuple_from_row!(A 0, B 1, C 2, D 3, E 4);
tuple_from_row!(A 0, B 1, C 2, D 3, E 4, F 5);
tuple_from_row!(A 0, B 1, C 2, D 3, E 4, F 5, G 6);
tuple_from_row!(A 0, B 1, C 2, D 3, E 4, F 5, G 6, H 7);

/// Implements [`FromRow`] for a struct, each field listed read from the column of its name
/// (`r#type` from the column `type`), as [`RowRef::get`] reads it: a column the struct does
/// not list is skipped; a column that is `NULL` or that the row does not have is `None` for
/// an `Option` field and an error for any other; a value that does not fit its field is an
/// error naming the column.
///
/// ```
/// struct User { id: String, name: String, age: Option<i64> }
/// edbe::from_row!(User { id, name, age });
/// ```
#[macro_export]
macro_rules! from_row {
    ($t:ty { $($field:ident),* $(,)? }) => {
        impl $crate::FromRow for $t {
            fn from_row(row: &$crate::RowRef<'_>) -> $crate::Result<Self> {
                Ok(Self { $($field: { const COLUMN: &str = $crate::column_of(stringify!($field)); row.get(COLUMN)? }),* })
            }
        }
    };
}

// The column a field of from_row! reads: its name, without the r# of a raw identifier.
#[doc(hidden)]
pub const fn column_of(field: &'static str) -> &'static str {
    match field.as_bytes() {
        [b'r', b'#', name @ ..] => match std::str::from_utf8(name) {
            Ok(name) => name,
            Err(_) => field,
        },
        _ => field,
    }
}

/// The commit mode of a database: `Default`, `Durable` (also survives a power loss on macOS)
/// or `Fast` (no sync per commit).
#[derive(Debug, Clone, Copy, PartialEq, Eq, Default)]
pub enum Mode {
    #[default]
    Default,
    Durable,
    Fast,
}

/// How [`Database::open_with_options`] opens a file. `Options::default()` holds the engine's
/// own defaults; change the fields you need:
///
/// ```no_run
/// let db = edbe::Database::open_with_options("app.edbe", &edbe::Options {
///     busy_timeout_ms: 200,
///     ..Default::default()
/// })?;
/// # Ok::<(), edbe::Error>(())
/// ```
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct Options {
    /// the commit mode
    pub mode: Mode,
    /// refuse every write
    pub read_only: bool,
    /// create the file when it does not exist (default `true`)
    pub create_if_missing: bool,
    /// refuse other processes while this handle is open
    pub exclusive: bool,
    /// how long a writer waits for another one, in milliseconds (0: fail at once; default 5000)
    pub busy_timeout_ms: u32,
    /// the largest document a write accepts
    pub max_document_bytes: u64,
    /// the memory one query may use
    pub max_query_memory: u64,
    /// the memory one write transaction may hold
    pub max_tx_memory: u64,
    /// the most hops a traversal may take
    pub max_traversal_depth: u32,
    /// the most snapshots (read transactions) open at once
    pub max_snapshots: u32,
    /// record every commit in `<path>.journal` (a file opened `exclusive`)
    pub journal: bool,
    /// in `Mode::Fast`, the length of log that starts a checkpoint
    pub wal_checkpoint_bytes: u64,
}

impl Default for Options {
    fn default() -> Options {
        let o = engine_options();
        Options {
            mode: match o.mode { 2 => Mode::Durable, 3 => Mode::Fast, _ => Mode::Default },
            read_only: o.read_only != 0,
            create_if_missing: o.create_if_missing != 0,
            exclusive: o.exclusive != 0,
            busy_timeout_ms: o.busy_timeout_ms,
            max_document_bytes: o.max_document_bytes,
            max_query_memory: o.max_query_memory,
            max_tx_memory: o.max_tx_memory,
            max_traversal_depth: o.max_traversal_depth,
            max_snapshots: o.max_snapshots,
            journal: o.journal != 0,
            wal_checkpoint_bytes: o.wal_checkpoint_bytes,
        }
    }
}

fn engine_options() -> ffi::Options {
    let mut o = std::mem::MaybeUninit::<ffi::Options>::zeroed();
    unsafe {
        ffi::db_options_init(o.as_mut_ptr());
        o.assume_init()
    }
}

/// The engine's version, e.g. "0.1.0".
pub fn version() -> String {
    unsafe { text(ffi::db_version()) }
}

/// The engine's C ABI version (major, minor).
pub fn abi_version() -> (u32, u32) {
    let v = unsafe { ffi::db_abi_version() };
    (v >> 16, v & 0xffff)
}

/// What one entry of a commit's change set says changed.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash)]
pub enum ChangeKind {
    /// a record was inserted
    Insert,
    /// a record was updated
    Update,
    /// a record was deleted
    Delete,
    /// the collection's records changed; which ones is not listed (past 10,000 records in one
    /// transaction)
    Collection,
    /// collections, fields or indexes changed
    Schema,
    /// grants or policies changed
    Grants,
    /// `LINK` / `UNLINK`, or the edges of a deleted record
    Edges,
}

/// One entry of a commit's change set, as [`Database::set_commit_hook`] hands it over.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Change {
    pub kind: ChangeKind,
    /// empty for `Schema`, `Grants` and `Edges`
    pub collection: String,
    /// the bare id as text; empty but for `Insert`, `Update` and `Delete`
    pub id: String,
    /// the id is a number (an `ID INTEGER` collection)
    pub integer_id: bool,
    /// a delete's document as JSON text, when the hook asked for deleted documents
    pub doc: Option<String>,
}

type Hook = Box<dyn Fn(u64, &[Change]) + Send + Sync>;

// The engine's commit hook: decodes the set (valid only during the call) and calls the closure.
unsafe extern "C" fn on_commit(ctx: *mut c_void, txid: u64, set: ffi::Slice) {
    let hook = &*(ctx as *const Hook);
    let text = |s: &ffi::Slice| {
        if s.length == 0 { String::new() } else { String::from_utf8_lossy(std::slice::from_raw_parts(s.data as *const u8, s.length)).into_owned() }
    };
    let mut changes = Vec::new();
    let mut pos = 0usize;
    let mut c = std::mem::MaybeUninit::<ffi::Change>::zeroed();
    while ffi::db_changes_next(set, &mut pos, c.as_mut_ptr()) == 0 {
        let c = &*c.as_ptr();
        let kind = match c.kind {
            1 => ChangeKind::Insert,
            2 => ChangeKind::Update,
            3 => ChangeKind::Delete,
            4 => ChangeKind::Collection,
            5 => ChangeKind::Schema,
            6 => ChangeKind::Grants,
            7 => ChangeKind::Edges,
            _ => continue, // a kind of a newer engine
        };
        changes.push(Change {
            kind,
            collection: text(&c.collection),
            id: text(&c.id),
            integer_id: c.flags & 1 != 0,
            doc: if c.doc.length == 0 { None } else { Some(text(&c.doc)) },
        });
    }
    // the commit is made; a panic must not unwind into the engine
    let _ = std::panic::catch_unwind(std::panic::AssertUnwindSafe(|| hook(txid, &changes)));
}

/// The engine's counters of a database since it was opened or [`Database::stats_reset`], and
/// the state of its file now (`pages_free`, `file_bytes`, `active_readers`,
/// `oldest_snapshot_tx`): what [`Database::stats`] returns. (The engine's `DB_Stats`, field
/// for field.)
#[repr(C)]
#[derive(Debug, Clone, Copy, PartialEq, Eq, Default)]
pub struct Stats {
    /// pages fetched by transactions
    pub page_reads: u64,
    /// pages written by commits
    pub page_writes: u64,
    /// scans of a whole collection
    pub collection_scans: u64,
    /// seeks in an index
    pub index_seeks: u64,
    /// statements run
    pub queries: u64,
    /// the time they took, in nanoseconds
    pub query_ns_total: u64,
    /// transactions committed
    pub tx_commits: u64,
    /// transactions rolled back
    pub tx_rollbacks: u64,
    /// the time write transactions took, from their begin to their commit or rollback, in
    /// nanoseconds
    pub tx_ns_total: u64,
    /// free pages handed out again
    pub pages_reclaimed: u64,
    /// pages of the file that are free now
    pub pages_free: u64,
    /// the size of the file now
    pub file_bytes: u64,
    /// read transactions (snapshots) open now
    pub active_readers: u64,
    /// the transaction id of the oldest of them, 0 when there is none
    pub oldest_snapshot_tx: u64,
}

/// An open database.
pub struct Database {
    h: *mut c_void,
    // every hook set, kept until the database is closed: a transaction begun before a hook was
    // replaced or removed still calls it at its commit
    hooks: std::sync::Mutex<Vec<Box<Hook>>>,
}

unsafe impl Send for Database {}
unsafe impl Sync for Database {}

impl Database {
    /// Opens or creates a database file; `":memory:"` lives only in this process.
    pub fn open(path: &str) -> Result<Database> {
        Database::open_with_options(path, &Options::default())
    }

    /// Opens with a commit mode, and read-only when `read_only`.
    pub fn open_with(path: &str, mode: Mode, read_only: bool) -> Result<Database> {
        Database::open_with_options(path, &Options { mode, read_only, ..Options::default() })
    }

    /// Opens with every option of [`Options`].
    pub fn open_with_options(path: &str, options: &Options) -> Result<Database> {
        Database::open_with_key(path, options, &[])
    }

    /// Opens with the key that `encrypt()`, `decrypt()` and fields declared `ENCRYPTED` work
    /// with: any bytes, 32 random ones are a good key. It is read here and never written to
    /// the file. Without a key an encrypted value reads as its stored text; with another key
    /// it is refused (`DB_ERR_DENIED`).
    ///
    /// ```
    /// let db = edbe::Database::open_with_key(":memory:", &edbe::Options::default(), b"0123456789abcdef0123456789abcdef")?;
    /// db.execute("CREATE COLLECTION people (name TEXT, token ENCRYPTED)", &[])?;
    /// db.execute("PUT people:1 {\"name\":\"A01\",\"token\":\"demo-key-03\"}", &[])?;
    /// let names: Vec<String> = db.query_as("SELECT name FROM people WHERE token = ?", &[edbe::Value::Text("demo-key-03")])?;
    /// assert_eq!(names, ["A01"]);
    /// # Ok::<(), edbe::Error>(())
    /// ```
    pub fn open_with_key(path: &str, options: &Options, key: &[u8]) -> Result<Database> {
        let cpath = cstring(path)?;
        let mut o = engine_options();
        if o.struct_size as usize != std::mem::size_of::<ffi::Options>() {
            return Err(invalid("the engine library does not match this crate"));
        }
        o.mode = match options.mode { Mode::Default => 1, Mode::Durable => 2, Mode::Fast => 3 };
        o.read_only = options.read_only as u8;
        o.create_if_missing = options.create_if_missing as u8;
        o.exclusive = options.exclusive as u8;
        o.busy_timeout_ms = options.busy_timeout_ms;
        o.max_document_bytes = options.max_document_bytes;
        o.max_query_memory = options.max_query_memory;
        o.max_tx_memory = options.max_tx_memory;
        o.max_traversal_depth = options.max_traversal_depth;
        o.max_snapshots = options.max_snapshots;
        o.journal = options.journal as u8;
        o.wal_checkpoint_bytes = options.wal_checkpoint_bytes;
        if !key.is_empty() {
            // (the engine reads the key during the open and keeps no pointer to it)
            o.encryption_key = key.as_ptr() as *const c_void;
            o.encryption_key_len = key.len() as u64;
        }
        let mut h = std::ptr::null_mut();
        let st = unsafe { ffi::db_open(cpath.as_ptr(), &o, &mut h) };
        if st < 0 {
            return Err(unsafe { engine_error(st, ffi::db_errmsg(std::ptr::null()), -1, None) });
        }
        Ok(Database { h, hooks: std::sync::Mutex::new(Vec::new()) })
    }

    /// Calls `hook(txid, changes)` once each commit made through this handle is durable, on the
    /// committing thread, in place of any hook set before. With `deleted_docs` a delete carries
    /// the document it removed. A panic in the hook is caught and dropped: the commit is made.
    ///
    /// ```no_run
    /// # let db = edbe::Database::open(":memory:")?;
    /// db.set_commit_hook(|txid, changes| println!("{txid}: {changes:?}"), false)?;
    /// # Ok::<(), edbe::Error>(())
    /// ```
    pub fn set_commit_hook<F>(&self, hook: F, deleted_docs: bool) -> Result<()>
    where
        F: Fn(u64, &[Change]) + Send + Sync + 'static,
    {
        let hook: Box<Hook> = Box::new(Box::new(hook));
        let ctx = &*hook as *const Hook as *mut c_void;
        let mut hooks = self.hooks.lock().unwrap_or_else(|e| e.into_inner());
        let st = unsafe { ffi::db_set_commit_hook(self.h, Some(on_commit), ctx, deleted_docs as u32) };
        if st < 0 {
            return Err(self.owner().error(st, None));
        }
        hooks.push(hook);
        Ok(())
    }

    /// Removes the commit hook.
    pub fn clear_commit_hook(&self) -> Result<()> {
        let st = unsafe { ffi::db_set_commit_hook(self.h, None, std::ptr::null_mut(), 0) };
        if st < 0 { Err(self.owner().error(st, None)) } else { Ok(()) }
    }

    /// Runs one statement, `?` bound to `params` in order, and returns its rows.
    pub fn query(&self, sql: &str, params: &[Value]) -> Result<Vec<Row>> {
        self.prepare(sql)?.query(params)
    }

    /// [`query`](Self::query) with each row as a `T` ([`FromRow`]): a struct of yours, a tuple
    /// filled from the columns in order, or one value from the first column.
    pub fn query_as<T: FromRow>(&self, sql: &str, params: &[Value]) -> Result<Vec<T>> {
        self.prepare(sql)?.query_as(params)
    }

    /// [`query`](Self::query) with the rows as the text of one JSON array, as the engine
    /// writes them: to hand on as it is.
    pub fn query_json(&self, sql: &str, params: &[Value]) -> Result<String> {
        self.prepare(sql)?.query_json(params)
    }

    /// Runs `sql` and discards its rows. With `params` it is run as [`query`](Self::query) is;
    /// without, it may be a script of several statements (`BEGIN; ...; COMMIT;`).
    pub fn execute(&self, sql: &str, params: &[Value]) -> Result<()> {
        if !params.is_empty() {
            return self.prepare(sql)?.execute(params);
        }
        let csql = cstring(sql)?;
        let st = unsafe { ffi::db_execute(self.h, csql.as_ptr()) };
        if st < 0 { Err(self.owner().error(st, None)) } else { Ok(()) }
    }

    /// Prepares `sql` once, to run it many times with [`Statement::query`],
    /// [`Statement::query_as`], [`Statement::execute`] or [`Statement::execute_many`]. Each run
    /// is its own transaction.
    pub fn prepare(&self, sql: &str) -> Result<Statement<'_>> {
        self.owner().prepare(sql)
    }

    /// Stores `doc` at the address `key` ("users:a01"), created or replaced. `doc` is JSON
    /// text (a document), or any other bytes, which are stored as they are (as `db_put` does).
    pub fn put(&self, key: &str, doc: impl AsRef<[u8]>) -> Result<()> {
        self.owner().put(key, doc.as_ref())
    }

    /// Reads the record at `key`, as `GET` returns it: its `id` and then its fields. `None`
    /// when there is none.
    pub fn get(&self, key: &str) -> Result<Option<Row>> {
        self.get_as(key)
    }

    /// [`get`](Self::get) with the record as a `T` ([`FromRow`]).
    pub fn get_as<T: FromRow>(&self, key: &str) -> Result<Option<T>> {
        self.prepare("GET ?")?.get_as(&[Value::Text(key)])
    }

    /// [`get`](Self::get) with the record as the text of one JSON object.
    pub fn get_json(&self, key: &str) -> Result<Option<String>> {
        self.query_json("GET ?", &[Value::Text(key)]).map(first)
    }

    /// Removes the record at `key`; `DB_ERR_NOT_FOUND` when there is none.
    pub fn delete(&self, key: &str) -> Result<()> {
        self.execute("DELETE ?", &[Value::Text(key)])
    }

    /// Begins a transaction, a write transaction when `write`.
    pub fn begin(&self, write: bool) -> Result<Transaction<'_>> {
        let mut tx = std::ptr::null_mut();
        let st = unsafe { ffi::db_begin(self.h, write as i32, &mut tx) };
        if st < 0 {
            return Err(self.owner().error(st, None));
        }
        Ok(Transaction { h: tx, db: self.h, done: false, _db: PhantomData, _thread: PhantomData })
    }

    /// Begins a transaction under a label and a principal (the record key of the acting user,
    /// `"users:42"`), for this transaction only; `None` keeps the handle's own.
    pub fn begin_as(&self, write: bool, label: Option<&str>, principal: Option<&str>) -> Result<Transaction<'_>> {
        let label = label.map(cstring).transpose()?;
        let principal = principal.map(cstring).transpose()?;
        let mut tx = std::ptr::null_mut();
        let st = unsafe {
            ffi::db_begin_as(self.h, write as i32, ptr_or_null(&label), ptr_or_null(&principal), &mut tx)
        };
        if st < 0 {
            return Err(self.owner().error(st, None));
        }
        Ok(Transaction { h: tx, db: self.h, done: false, _db: PhantomData, _thread: PhantomData })
    }

    /// Sets the label of the handle, which every later call on it (from any thread) runs under;
    /// `""` clears it. A host call: it is always permitted, unlike `SET LABEL`.
    pub fn set_label(&self, label: &str) -> Result<()> {
        let c = nonempty(label)?;
        let st = unsafe { ffi::db_set_label(self.h, ptr_or_null(&c)) };
        if st < 0 { Err(self.owner().error(st, None)) } else { Ok(()) }
    }

    /// Sets the principal of the handle (`"users:42"`), which row-level policies read as
    /// `@principal`; `""` clears it.
    pub fn set_principal(&self, principal: &str) -> Result<()> {
        let c = nonempty(principal)?;
        let st = unsafe { ffi::db_set_principal(self.h, ptr_or_null(&c)) };
        if st < 0 { Err(self.owner().error(st, None)) } else { Ok(()) }
    }

    /// Stops the statements running on the handle, in every transaction and on any thread:
    /// each ends with `DB_ERR_INTERRUPTED`, and its transaction stays open. Called from another
    /// thread than the one that waits for the statement. An interrupt that finds nothing
    /// running is dropped: it stops no later statement.
    pub fn interrupt(&self) {
        unsafe { ffi::db_interrupt(self.h) };
    }

    /// The engine's counters since the database was opened or [`stats_reset`](Self::stats_reset),
    /// and the size, free pages and open snapshots of the file now.
    pub fn stats(&self) -> Result<Stats> {
        let mut stats = Stats::default();
        let st = unsafe { ffi::db_stats(self.h, &mut stats) };
        if st < 0 { Err(self.owner().error(st, None)) } else { Ok(stats) }
    }

    /// Sets the counters of [`stats`](Self::stats) back to zero.
    pub fn stats_reset(&self) {
        unsafe { ffi::db_stats_reset(self.h) };
    }

    /// How many seeks the index of this name served since the database was opened or
    /// [`stats_reset`](Self::stats_reset): 0 for an index no statement used, and for a name
    /// that is no index.
    pub fn index_seeks(&self, index: &str) -> u64 {
        match cstring(index) {
            Ok(name) => unsafe { ffi::db_index_seeks(self.h, name.as_ptr()) },
            Err(_) => 0,
        }
    }

    /// Verifies the whole file (every page, record, index entry and reference) and returns the
    /// report as JSON text, its `problems` empty. A file with problems is an error,
    /// `DB_ERR_CORRUPT`, whose message is the report that lists them.
    pub fn check(&self) -> Result<String> {
        let mut out = ffi::Slice { data: std::ptr::null(), length: 0 };
        let st = unsafe { ffi::db_check(self.h, &mut out) };
        let report = utf8(bytes(&out)).into_owned();
        if st == Status::Corrupt as i32 && !report.is_empty() {
            return Err(Error { status: st, name: Status::Corrupt.name(), message: report, pos: -1 });
        }
        if st < 0 { Err(self.owner().error(st, None)) } else { Ok(report) }
    }

    /// Writes a compacted copy of the database, as it is at this moment, to a new file at
    /// `dest`: the records without the free pages between them. This database stays as it is
    /// and may be written meanwhile.
    pub fn compact(&self, dest: &str) -> Result<()> {
        let dest = cstring(dest)?;
        let st = unsafe { ffi::db_compact(self.h, dest.as_ptr()) };
        if st < 0 { Err(self.owner().error(st, None)) } else { Ok(()) }
    }

    /// In [`Mode::Fast`], writes every page of the write-ahead log into the file and empties
    /// the log (emptied only once no reader holds a snapshot): what commits do by themselves
    /// every `wal_checkpoint_bytes` of log, done now, before the file is copied. Nothing in
    /// the other modes.
    pub fn checkpoint(&self) -> Result<()> {
        let st = unsafe { ffi::db_checkpoint(self.h) };
        if st < 0 { Err(self.owner().error(st, None)) } else { Ok(()) }
    }

    fn owner(&self) -> Owner {
        Owner::Db(self.h)
    }
}

impl Drop for Database {
    fn drop(&mut self) {
        unsafe { ffi::db_close(self.h) };
    }
}

/// A transaction from [`Database::begin`]; rolled back when dropped without `commit`.
pub struct Transaction<'db> {
    h: *mut c_void,
    db: *mut c_void,
    done: bool,
    _db: PhantomData<&'db Database>,
    _thread: PhantomData<*const ()>,
}

impl Transaction<'_> {
    /// [`Database::query`] in the transaction.
    pub fn query(&self, sql: &str, params: &[Value]) -> Result<Vec<Row>> {
        self.prepare(sql)?.query(params)
    }

    /// [`Database::query_as`] in the transaction.
    pub fn query_as<T: FromRow>(&self, sql: &str, params: &[Value]) -> Result<Vec<T>> {
        self.prepare(sql)?.query_as(params)
    }

    /// [`Database::query_json`] in the transaction.
    pub fn query_json(&self, sql: &str, params: &[Value]) -> Result<String> {
        self.prepare(sql)?.query_json(params)
    }

    /// [`Database::execute`] in the transaction.
    pub fn execute(&self, sql: &str, params: &[Value]) -> Result<()> {
        if !params.is_empty() {
            return self.prepare(sql)?.execute(params);
        }
        let csql = cstring(sql)?;
        let st = unsafe { ffi::db_tx_execute(self.h, csql.as_ptr()) };
        if st < 0 { Err(self.owner().error(st, None)) } else { Ok(()) }
    }

    /// [`Database::prepare`] in the transaction: every run of the statement is part of it, and
    /// the statement cannot outlive it.
    pub fn prepare(&self, sql: &str) -> Result<Statement<'_>> {
        self.owner().prepare(sql)
    }

    /// Stores `doc` at the address `key` in the transaction, created or replaced: JSON text
    /// (a document), or any other bytes, stored as they are. Returns `()`.
    pub fn put(&self, key: &str, doc: impl AsRef<[u8]>) -> Result<()> {
        self.owner().put(key, doc.as_ref())
    }

    /// Reads the record at `key` as the transaction sees it (its own writes included), its
    /// `id` first; `None` when there is none or a policy hides it.
    pub fn get(&self, key: &str) -> Result<Option<Row>> {
        self.get_as(key)
    }

    /// [`get`](Self::get) with the record as a `T` ([`FromRow`]).
    pub fn get_as<T: FromRow>(&self, key: &str) -> Result<Option<T>> {
        self.prepare("GET ?")?.get_as(&[Value::Text(key)])
    }

    /// [`get`](Self::get) with the record as the text of one JSON object.
    pub fn get_json(&self, key: &str) -> Result<Option<String>> {
        self.query_json("GET ?", &[Value::Text(key)]).map(first)
    }

    /// Removes the record at `key` in the transaction; `DB_ERR_NOT_FOUND` when there is none.
    pub fn delete(&self, key: &str) -> Result<()> {
        self.execute("DELETE ?", &[Value::Text(key)])
    }

    /// Sets the label of this transaction only; `""` clears it (the transaction then runs as
    /// the system principal, whatever the handle's label).
    pub fn set_label(&self, label: &str) -> Result<()> {
        let c = nonempty(label)?;
        let st = unsafe { ffi::db_tx_set_label(self.h, ptr_or_null(&c)) };
        if st < 0 { Err(self.owner().error(st, None)) } else { Ok(()) }
    }

    /// Sets the principal of this transaction only; `""` clears it.
    pub fn set_principal(&self, principal: &str) -> Result<()> {
        let c = nonempty(principal)?;
        let st = unsafe { ffi::db_tx_set_principal(self.h, ptr_or_null(&c)) };
        if st < 0 { Err(self.owner().error(st, None)) } else { Ok(()) }
    }

    /// What stops the statement this transaction is running, from another thread, and no
    /// other transaction's: an [`Interrupter`] borrows the transaction, so a thread of a
    /// [`std::thread::scope`] around the statement takes it, and it is gone before the
    /// transaction ends.
    ///
    /// ```
    /// # let db = edbe::Database::open(":memory:")?;
    /// # db.execute("CREATE COLLECTION n ID INTEGER", &[])?;
    /// # let values: Vec<edbe::Value> = (0..3000).map(|_| edbe::Value::Int(1)).collect();
    /// # db.prepare("INSERT INTO n (k) VALUES (?)")?.execute_many(&values, 1)?;
    /// let tx = db.begin(false)?;
    /// let stop = tx.interrupter();
    /// let done = std::sync::atomic::AtomicBool::new(false);
    /// let stopped = std::thread::scope(|scope| {
    ///     // (a watchdog would wait for its moment; this one keeps asking until the statement ends)
    ///     scope.spawn(|| while !done.load(std::sync::atomic::Ordering::Relaxed) { stop.interrupt() });
    ///     let stopped = tx.query("SELECT COUNT(*) FROM n a JOIN n b ON a.k = b.k", &[]);   // nine million pairs
    ///     done.store(true, std::sync::atomic::Ordering::Relaxed);
    ///     stopped
    /// });
    /// assert_eq!(stopped.unwrap_err().kind(), edbe::Status::Interrupted);
    /// // the transaction goes on (an interrupt that came after the statement's end stops the next one)
    /// let count = tx.query_as::<i64>("SELECT COUNT(*) FROM n", &[]).or_else(|_| tx.query_as::<i64>("SELECT COUNT(*) FROM n", &[]))?;
    /// assert_eq!(count, [3000]);
    /// # Ok::<(), edbe::Error>(())
    /// ```
    pub fn interrupter(&self) -> Interrupter<'_> {
        Interrupter { tx: self.h, _tx: PhantomData }
    }

    /// Makes the writes durable and ends the transaction.
    pub fn commit(mut self) -> Result<()> {
        self.done = true;
        let st = unsafe { ffi::db_commit(self.h) };
        // (the transaction is gone: the message of a failed commit is the handle's)
        if st < 0 { Err(Owner::Db(self.db).error(st, None)) } else { Ok(()) }
    }

    /// Discards the writes and ends the transaction.
    pub fn rollback(mut self) -> Result<()> {
        self.done = true;
        let st = unsafe { ffi::db_rollback(self.h) };
        if st < 0 { Err(Owner::Db(self.db).error(st, None)) } else { Ok(()) }
    }

    fn owner(&self) -> Owner {
        Owner::Tx(self.h, self.db)
    }
}

impl Drop for Transaction<'_> {
    fn drop(&mut self) {
        if !self.done {
            unsafe { ffi::db_rollback(self.h) };
        }
    }
}

/// Stops the statement one transaction is running, and no other transaction's
/// ([`Transaction::interrupter`]; [`Database::interrupt`] stops every one). It may be sent to
/// another thread and shared, and cannot outlive its transaction.
#[derive(Clone, Copy)]
pub struct Interrupter<'tx> {
    tx: *mut c_void,
    _tx: PhantomData<&'tx Transaction<'tx>>,
}

// (db_tx_interrupt sets one flag of the transaction, which lives as long as the borrow)
unsafe impl Send for Interrupter<'_> {}
unsafe impl Sync for Interrupter<'_> {}

impl Interrupter<'_> {
    /// The statement the transaction is running ends with `DB_ERR_INTERRUPTED`; the
    /// transaction stays open. An interrupt that finds the transaction running nothing stays
    /// and stops its next statement.
    pub fn interrupt(&self) {
        unsafe { ffi::db_tx_interrupt(self.tx) };
    }
}

/// A prepared statement from [`Database::prepare`] or [`Transaction::prepare`]: parsed once,
/// run any number of times. It borrows what prepared it, and is finalized when dropped. It
/// stays on the thread that prepared it.
pub struct Statement<'a> {
    h: *mut c_void,
    owner: Owner,
    // the lists of column names its rows have had: rows of one shape share one, across runs
    shapes: RefCell<Vec<Shape>>,
    // the row being copied, as the engine hands it out (Rows::whole)
    whole: RefCell<Whole>,
    // the names of the last row of the run whose list was asked for, as the engine handed them
    // out, and the list made of them
    last: RefCell<(Vec<*const c_char>, Option<Shape>)>,
    // its rows are being read: a run begun from inside a FromRow is refused
    reading: std::cell::Cell<bool>,
    _owner: PhantomData<&'a ()>,
    _thread: PhantomData<*const ()>,
}

impl Statement<'_> {
    /// Runs the statement, `?` bound to `params` in order, and returns its rows.
    pub fn query(&self, params: &[Value]) -> Result<Vec<Row>> {
        self.query_as(params)
    }

    /// [`query`](Self::query) with each row as a `T` ([`FromRow`]), made from the engine's own
    /// row.
    pub fn query_as<T: FromRow>(&self, params: &[Value]) -> Result<Vec<T>> {
        let mut rows = self.rows(params)?;
        let mut out = Vec::new();
        while let Some(row) = rows.next()? {
            out.push(T::from_row(&row)?);
        }
        Ok(out)
    }

    /// Runs the statement and returns its first row, `None` when it has none. The statement
    /// stops there: the rows after it are not read.
    pub fn get(&self, params: &[Value]) -> Result<Option<Row>> {
        self.get_as(params)
    }

    /// [`get`](Self::get) with the row as a `T` ([`FromRow`]): `get_as::<i64>` is the first
    /// column of the first row.
    pub fn get_as<T: FromRow>(&self, params: &[Value]) -> Result<Option<T>> {
        let mut rows = self.rows(params)?;
        match rows.next()? {
            Some(row) => T::from_row(&row).map(Some),
            None => Ok(None),
        }
    }

    /// [`query`](Self::query) with the rows as the text of one JSON array, as the engine
    /// writes them.
    pub fn query_json(&self, params: &[Value]) -> Result<String> {
        self.run(params, |rows| utf8(rows).into_owned())
    }

    /// Runs the statement and discards its rows.
    pub fn execute(&self, params: &[Value]) -> Result<()> {
        self.run(params, |_| ())
    }

    // One run in one call into the engine, its rows as JSON text handed to `f` where the
    // statement holds them.
    fn run<R>(&self, params: &[Value], f: impl FnOnce(&[u8]) -> R) -> Result<R> {
        self.idle()?;
        let values: Vec<ffi::Value> = params.iter().map(raw_of).collect();
        let done = match run_values(self.h, &values) {
            Ok(rows) => Ok(f(rows)),
            Err(st) => Err(self.owner.error(st, None)),
        };
        // (the result is freed and an implicit snapshot let go now, not at the next run)
        unsafe { ffi::db_stmt_reset(self.h) };
        done
    }

    /// Begins a run, `?` bound to `params` in order, whose rows are read one by one where the
    /// engine holds them ([`Rows::next`]): no row is copied and nothing is allocated for one,
    /// so a result of any size is read in the memory of one row (50,000 rows of five columns:
    /// 16 ms, 25 ms into a `Vec` of structs). The run ends with its last row or when the
    /// `Rows` is dropped; until then the statement runs nothing else.
    ///
    /// ```
    /// # let db = edbe::Database::open(":memory:")?;
    /// # db.execute(r#"PUT users:a01 {"name":"A01","age":36}; PUT users:b2 {"name":"B2"};"#, &[])?;
    /// let by_age = db.prepare("SELECT id, name, age FROM users WHERE age >= ? OR age IS NULL ORDER BY id")?;
    /// let mut rows = by_age.rows(&[18.into()])?;
    /// let mut seen = Vec::new();
    /// while let Some(row) = rows.next()? {
    ///     let name: &str = row.text("name")?;             // the engine's own text, until the next row
    ///     let age: Option<i64> = row.get("age")?;
    ///     seen.push(format!("{name} {age:?}"));
    /// }
    /// assert_eq!(seen, ["A01 Some(36)", "B2 None"]);
    /// # Ok::<(), edbe::Error>(())
    /// ```
    pub fn rows(&self, params: &[Value]) -> Result<Rows<'_>> {
        self.idle()?;
        self.reading.set(true);
        // (the names an earlier run handed out are gone with its result)
        self.last.borrow_mut().1 = None;
        // (dropped when a value is refused: the statement is reset)
        let rows = Rows { stmt: self, res: std::ptr::null_mut(), open: true, next: std::cell::Cell::new(0), columns: OnceCell::new() };
        for (i, p) in params.iter().enumerate() {
            let st = unsafe { ffi::db_bind(self.h, i as u32 + 1, &raw_of(p)) };
            if st < 0 {
                return Err(self.owner.error(st, Some("more values bound than the statement has placeholders")));
            }
        }
        Ok(rows)
    }

    fn idle(&self) -> Result<()> {
        if self.reading.get() { Err(invalid("the statement is in use: its rows are being read")) } else { Ok(()) }
    }

    /// Runs the statement once for each list of parameters in `params_json`, the text of a JSON
    /// array of arrays (`[[1,{"name":"A03"}],[2,{"name":"B03"}]]`; an object or an array is
    /// bound as a document), in one call, and returns the rows of every run as one JSON array.
    /// A batch that writes is one transaction, committed once: a run that fails ends the call
    /// with its error and nothing of the batch is kept. On a statement of a transaction the
    /// runs before the failing one stay in that transaction.
    pub fn run_many(&self, params_json: &str) -> Result<String> {
        self.idle()?;
        let mut out = ffi::Slice { data: std::ptr::null(), length: 0 };
        let st = unsafe { ffi::db_stmt_run_many(self.h, slice(params_json.as_bytes()), &mut out) };
        if st < 0 {
            return Err(self.owner.error(st, None));
        }
        Ok(utf8(bytes(&out)).into_owned())
    }

    /// Runs the statement once for each row of `values` (`columns` values a row, row after
    /// row) in one call, and returns how many records the runs wrote: one for each INSERT, PUT
    /// and DELETE by key, what an UPDATE or DELETE FROM reports as affected. No rows are made
    /// and nothing is copied or turned into JSON: the engine reads each number, text and byte
    /// string where it lies in `values`. With `INSERT INTO c (a, b) VALUES (?, ?)` a record
    /// is written from its fields alone.
    ///
    /// A row holds at most one value per placeholder. The batch is one transaction, committed
    /// once (2,000 inserts: 2 ms, 18 ms when each run committed by itself): a run that fails
    /// ends the call with its error and nothing of the batch is kept. On a statement of a
    /// transaction the runs before the failing one stay in that transaction.
    pub fn execute_many(&self, values: &[Value], columns: usize) -> Result<u64> {
        if columns == 0 || values.len() % columns != 0 {
            return Err(invalid("execute_many: the values are not whole rows of `columns` values"));
        }
        self.idle()?;
        let raw_values: Vec<ffi::Value> = values.iter().map(raw_of).collect();
        let mut affected: u64 = 0;
        let rows = (values.len() / columns) as u32;
        let st = unsafe { ffi::db_stmt_run_values(self.h, raw_values.as_ptr(), rows, columns as u32, &mut affected) };
        if st < 0 {
            return Err(self.owner.error(st, None));
        }
        Ok(affected)
    }

    /// The label this statement runs and reads its rows under: `Some("")` the system, `None`
    /// its transaction's or handle's again. The transaction's own label is left as it is.
    pub fn set_label(&self, label: Option<&str>) -> Result<()> {
        let c = label.map(cstring).transpose()?;
        let st = unsafe { ffi::db_stmt_set_label(self.h, c.as_ref().map_or(std::ptr::null(), |c| c.as_ptr())) };
        if st < 0 { Err(self.owner.error(st, None)) } else { Ok(()) }
    }

    /// The principal this statement runs with (`@principal`): `Some("")` none, `None` its
    /// transaction's or handle's again.
    pub fn set_principal(&self, principal: Option<&str>) -> Result<()> {
        let c = principal.map(cstring).transpose()?;
        let st = unsafe { ffi::db_stmt_set_principal(self.h, c.as_ref().map_or(std::ptr::null(), |c| c.as_ptr())) };
        if st < 0 { Err(self.owner.error(st, None)) } else { Ok(()) }
    }
}

impl Drop for Statement<'_> {
    fn drop(&mut self) {
        unsafe { ffi::db_stmt_finalize(self.h) };
    }
}

/// One run of a statement ([`Statement::rows`]), its rows read one by one where the engine
/// holds them. It ends at its last row, at an error, or when dropped: the statement is reset
/// then (a snapshot of the run's own is let go) and can run again.
pub struct Rows<'s> {
    stmt: &'s Statement<'s>,
    res: *mut c_void,
    // the run is on: the statement is reset when it ends
    open: bool,
    // where the column after the last one found by name is: fields read in the columns' order
    // find theirs at the first look
    next: std::cell::Cell<usize>,
    // the list of the current row's column names, once it was asked for
    columns: OnceCell<Shape>,
}

impl Rows<'_> {
    /// Moves to the next row and hands it out; `None` when there is none. The row, and the
    /// text and bytes read from it, borrow the `Rows`, so they are let go before the next call.
    #[allow(clippy::should_implement_trait)]
    #[inline]
    pub fn next(&mut self) -> Result<Option<RowRef<'_>>> {
        if !self.open {
            return Ok(None);
        }
        let st = unsafe { ffi::db_step(self.stmt.h) };
        if st != Status::Row as i32 {
            let failed = (st < 0).then(|| self.stmt.owner.error(st, None));
            self.close();
            return failed.map_or(Ok(None), Err);
        }
        if self.res.is_null() {
            self.res = unsafe { ffi::db_stmt_result(self.stmt.h) };
        }
        self.next.set(0);
        if self.columns.get().is_some() {
            self.columns.take();
        }
        Ok(Some(RowRef { rows: self }))
    }

    fn close(&mut self) {
        if self.open {
            self.open = false;
            unsafe { ffi::db_stmt_reset(self.stmt.h) };
            self.stmt.reading.set(false);
        }
    }

    fn len(&self) -> usize {
        unsafe { ffi::db_result_column_count(self.res) as usize }
    }

    // The position of a column of the row. (A position is taken as it is: one the row does
    // not have reads as NULL.) A name is compared where the engine holds the row's: no list
    // of names is made for a row read by name, which cost a sixth of reading it.
    #[inline]
    fn find(&self, by: By<'_>) -> Option<usize> {
        let name = match by {
            By::At(i) => return Some(i),
            By::Name(name) => name,
        };
        let next = self.next.get();
        let at = if self.named(next, name) { Some(next) } else { (0..self.len()).find(|&i| self.named(i, name)) };
        if let Some(i) = at {
            self.next.set(i + 1);
        }
        at
    }

    // The row has a column at this position, of this name.
    #[inline]
    fn named(&self, i: usize, name: &str) -> bool {
        // ("" for a position the row does not have)
        let held = unsafe { ffi::db_result_column_name(self.res, u32::try_from(i).unwrap_or(u32::MAX)) } as *const u8;
        if name.is_empty() {
            return i < self.len() && unsafe { *held } == 0;
        }
        // (a byte that differs ends it before the name's end is passed)
        name.bytes().enumerate().all(|(k, b)| b != 0 && unsafe { *held.add(k) } == b) && unsafe { *held.add(name.len()) } == 0
    }

    // The error of a column that does not hold what was asked for, or that the row lacks.
    #[cold]
    fn misfit(&self, by: By<'_>, wanted: &str) -> Error {
        let columns = self.shape(&self.whole());
        let at = by.find(&columns).unwrap_or(usize::MAX);
        match self.read(at, |held| misfit(&columns, by, held, wanted)) {
            Ok(e) | Err(e) => e,
        }
    }

    // What the row holds at a column, as the engine hands it out: valid until the next row.
    // NULL for a column the row does not have.
    #[inline]
    fn raw(&self, i: usize) -> ffi::Value {
        let mut v = raw(&[], TYPE_NULL);
        unsafe { ffi::db_result_value(self.res, u32::try_from(i).unwrap_or(u32::MAX), &mut v) };
        v
    }

    // Hands `f` the value of a column, read where the engine holds it.
    #[inline]
    fn read<R>(&self, i: usize, f: impl FnOnce(Value<'_>) -> R) -> Result<R> {
        self.value(self.raw(i), f)
    }

    // Hands `f` a value the engine handed out, read where the engine holds it.
    #[inline]
    fn value<R>(&self, v: ffi::Value, f: impl FnOnce(Value<'_>) -> R) -> Result<R> {
        let number = || unsafe { (v.data as *const [u8; 8]).read_unaligned() };
        Ok(match v.ty {
            TYPE_BOOL => f(Value::Bool(unsafe { *(v.data as *const u8) } != 0)),
            TYPE_INT64 => f(Value::Int(i64::from_ne_bytes(number()))),
            TYPE_UINT64 => {
                let n = u64::from_ne_bytes(number());
                f(i64::try_from(n).map_or(Value::UInt(n), Value::Int))
            }
            TYPE_FLOAT64 => f(Value::Float(f64::from_ne_bytes(number()))),
            // (the id of a record with a text id is text)
            TYPE_STRING | TYPE_KEY => f(Value::Text(&utf8(lent(&v)))),
            TYPE_BYTES => f(Value::Bytes(lent(&v))),
            TYPE_JSON => {
                // an object or an array: its JSON text is in this thread's output buffer until
                // the thread's next such call, so `f` gets a copy
                let mut out = ffi::Slice { data: std::ptr::null(), length: 0 };
                let st = unsafe { ffi::db_value_to_json(self.stmt.owner.db(), &v, &mut out) };
                if st < 0 {
                    return Err(self.stmt.owner.error(st, None));
                }
                let text = utf8(self::bytes(&out)).into_owned();
                f(Value::Json(&text))
            }
            _ => f(Value::Null),
        })
    }

    // The whole row as the engine hands it out, each column's value and name, in the
    // statement's buffer. A row is copied from there: taking every column first and making the
    // cells and the list of names of them after took a twentieth off reading 50,000 rows
    // (30 ms to 28.5), where a call into the engine between two cells cost more than the call.
    fn whole(&self) -> std::cell::RefMut<'_, Whole> {
        let mut whole = self.stmt.whole.borrow_mut();
        let count = unsafe { ffi::db_result_column_count(self.res) } as usize;
        if whole.len() != count {
            whole.resize(count, (raw(&[], TYPE_NULL), std::ptr::null()));
        }
        for (i, (value, name)) in whole.iter_mut().enumerate() {
            unsafe { ffi::db_result_value(self.res, i as u32, value) };
            *name = unsafe { ffi::db_result_column_name(self.res, i as u32) };
        }
        whole
    }

    // The columns of the row: one list for every row that has the same names in the same
    // order, also across the runs of the statement.
    fn shape(&self, whole: &Whole) -> Shape {
        let mut last = self.stmt.last.borrow_mut();
        let (same, listed) = &mut *last;
        // (the engine hands a name out at the same address for every row of a run that has it
        // at that position)
        if let Some(shape) = listed {
            if same.len() == whole.len() && same.iter().zip(whole).all(|(p, (_, name))| p == name) {
                return shape.clone();
            }
        }
        same.clear();
        same.extend(whole.iter().map(|(_, name)| *name));
        let name = |p: &*const c_char| unsafe { CStr::from_ptr(*p) }.to_bytes();
        let mut shapes = self.stmt.shapes.borrow_mut();
        let known = shapes.iter().find(|s| s.len() == same.len() && s.iter().zip(same.iter()).all(|(s, p)| s.as_bytes() == name(p)));
        let shape = match known {
            Some(shape) => shape.clone(),
            None => {
                let shape: Shape = same.iter().map(|p| utf8(name(p)).into_owned()).collect();
                // (a few: SELECT * over records of different fields)
                if shapes.len() < 16 {
                    shapes.push(shape.clone());
                }
                shape
            }
        };
        *listed = Some(shape.clone());
        shape
    }
}

impl Drop for Rows<'_> {
    fn drop(&mut self) {
        self.close();
    }
}

// What a statement was prepared on: where its errors are read. A transaction comes with its
// handle.
#[derive(Clone, Copy)]
enum Owner {
    Db(*mut c_void),
    Tx(*mut c_void, *mut c_void),
}

// The start of the message db_stmt_run gives a parameter it cannot read (a Json value that does
// not parse).
const VALUE_REFUSED: &str = "a bound value is malformed";

impl Owner {
    fn prepare<'a>(self, sql: &str) -> Result<Statement<'a>> {
        let csql = cstring(sql)?;
        let mut stmt = std::ptr::null_mut();
        let st = unsafe {
            match self {
                Owner::Db(h) => ffi::db_prepare(h, csql.as_ptr(), &mut stmt),
                Owner::Tx(h, _) => ffi::db_tx_prepare(h, csql.as_ptr(), &mut stmt),
            }
        };
        if st < 0 {
            return Err(self.error(st, None));
        }
        Ok(Statement {
            h: stmt,
            owner: self,
            shapes: RefCell::new(Vec::new()),
            whole: RefCell::new(Vec::new()),
            last: RefCell::new((Vec::new(), None)),
            reading: std::cell::Cell::new(false),
            _owner: PhantomData,
            _thread: PhantomData,
        })
    }

    fn db(self) -> *mut c_void {
        match self {
            Owner::Db(h) | Owner::Tx(_, h) => h,
        }
    }

    fn error(self, st: i32, hint: Option<&str>) -> Error {
        unsafe {
            match self {
                Owner::Db(h) => engine_error(st, ffi::db_errmsg(h), ffi::db_errpos(h), hint),
                Owner::Tx(h, _) => engine_error(st, ffi::db_tx_errmsg(h), ffi::db_tx_errpos(h), hint),
            }
        }
    }

    // put: stores what db_put stores (JSON text or an encoded document as a document, anything
    // else as bytes), through a PUT statement: so that it runs inside a BEGIN a script left open
    // on the handle, as get and delete do, and says what a PUT statement says when refused.
    fn put(self, key: &str, doc: &[u8]) -> Result<()> {
        let put = self.prepare("PUT ? ?")?;
        let key = raw(key.as_bytes(), TYPE_STRING);
        if let Err(st) = run_values(put.h, &[key, raw(doc, TYPE_JSON)]) {
            let e = self.error(st, None);
            if !(e.kind() == Status::InvalidArg && e.message.starts_with(VALUE_REFUSED)) {
                return Err(e);
            }
            run_values(put.h, &[key, raw(doc, TYPE_BYTES)]).map_err(|st| self.error(st, None))?;
        }
        Ok(())
    }
}

// db_stmt_run: one run in one call, its rows as the text of one JSON array where the statement
// holds them until its next call; the status of a run that failed.
fn run_values<'a>(stmt: *mut c_void, values: &[ffi::Value]) -> std::result::Result<&'a [u8], i32> {
    let mut out = ffi::Slice { data: std::ptr::null(), length: 0 };
    let st = unsafe { ffi::db_stmt_run(stmt, values.as_ptr(), values.len() as u32, &mut out) };
    if st < 0 { Err(st) } else { Ok(bytes(&out)) }
}

// A parameter as the engine reads one: a number where the caller holds it, text and bytes
// where they lie.
fn raw_of(p: &Value) -> ffi::Value {
    match p {
        Value::Null => raw(&[], TYPE_NULL),
        Value::Bool(b) => ffi::Value { data: b as *const bool as *const c_void, length: 1, ty: TYPE_BOOL },
        Value::Int(n) => ffi::Value { data: n as *const i64 as *const c_void, length: 8, ty: TYPE_INT64 },
        Value::UInt(n) => ffi::Value { data: n as *const u64 as *const c_void, length: 8, ty: TYPE_UINT64 },
        Value::Float(f) => ffi::Value { data: f as *const f64 as *const c_void, length: 8, ty: TYPE_FLOAT64 },
        Value::Text(s) => raw(s.as_bytes(), TYPE_STRING),
        Value::Bytes(b) => raw(b, TYPE_BYTES),
        Value::Json(s) => raw(s.as_bytes(), TYPE_JSON),
    }
}

// DB_Type
const TYPE_NULL: u32 = 0;
const TYPE_BOOL: u32 = 1;
const TYPE_INT64: u32 = 2;
const TYPE_UINT64: u32 = 3;
const TYPE_FLOAT64: u32 = 4;
const TYPE_STRING: u32 = 5;
const TYPE_BYTES: u32 = 6;
const TYPE_JSON: u32 = 7;
const TYPE_KEY: u32 = 8;

fn raw(b: &[u8], ty: u32) -> ffi::Value {
    let data = if ty == TYPE_NULL { std::ptr::null() } else { b.as_ptr().cast() };
    ffi::Value { data, length: b.len(), ty }
}

// The text or bytes of a value the engine handed out, where it holds them.
#[inline]
fn lent<'a>(v: &ffi::Value) -> &'a [u8] {
    if v.length == 0 { &[] } else { unsafe { std::slice::from_raw_parts(v.data as *const u8, v.length) } }
}

// What the engine handed out, where it holds it.
fn bytes<'a>(out: &ffi::Slice) -> &'a [u8] {
    if out.data.is_null() { &[] } else { unsafe { std::slice::from_raw_parts(out.data as *const u8, out.length) } }
}

// Text the engine handed out, as a str: UTF-8 (but for a key an earlier engine stored), and
// most of it ASCII.
#[inline]
fn utf8(b: &[u8]) -> std::borrow::Cow<'_, str> {
    if b.is_ascii() { std::borrow::Cow::Borrowed(unsafe { std::str::from_utf8_unchecked(b) }) } else { String::from_utf8_lossy(b) }
}

fn first(rows: String) -> Option<String> {
    if rows.len() <= 2 { None } else { Some(rows[1..rows.len() - 1].to_string()) }
}

fn slice(b: &[u8]) -> ffi::Slice {
    ffi::Slice { data: b.as_ptr().cast(), length: b.len() }
}

fn cstring(s: &str) -> Result<CString> {
    CString::new(s).map_err(|_| invalid("text holds a NUL byte"))
}

fn nonempty(s: &str) -> Result<Option<CString>> {
    if s.is_empty() { Ok(None) } else { cstring(s).map(Some) }
}

fn ptr_or_null(c: &Option<CString>) -> *const c_char {
    c.as_ref().map_or(std::ptr::null(), |c| c.as_ptr())
}

fn invalid(msg: &str) -> Error {
    Error { status: Status::InvalidArg as i32, name: "DB_ERR_INVALID_ARG".into(), message: msg.into(), pos: -1 }
}

unsafe fn text(p: *const c_char) -> String {
    if p.is_null() { String::new() } else { CStr::from_ptr(p).to_string_lossy().into_owned() }
}

// An error from the engine's status, message and position. A failure the engine gives no message
// for says what its status means (`hint` when the caller knows better).
unsafe fn engine_error(st: i32, msg: *const c_char, pos: i32, hint: Option<&str>) -> Error {
    let mut message = text(msg);
    if message.is_empty() {
        message = match (hint, Status::from_code(st)) {
            (Some(h), _) => h.to_string(),
            (None, Some(s)) => s.says().to_string(),
            (None, None) => String::new(),
        };
    }
    Error { status: st, name: text(ffi::db_status_str(st)), message, pos }
}
