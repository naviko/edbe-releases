# Guide for AI assistants

**edbe 0.1.11 (Alpha)**

This page is for AI coding assistants and the developers who use them. It lists what edbe is,
the rules that differ from SQL databases you may know, and the patterns to generate. Paste it
into your assistant's context, or point the assistant at `llms.txt` on the website, which links
every documentation page, and `llms-full.txt`, which holds them all in one file.

Use the [SQL cookbook](query-cookbook.md) for tested query combinations and
the [field guide](field-types.md) for types and indexes.

## What edbe is

- An embedded database: a library your application opens as a file (`app.edbe`) or in memory
  (`":memory:"`). There is no server, connection string, user or password.
- Data lives in **collections** of **records**. A record is a JSON document with an **id**.
- edbe has its own SQL-like language. It is not SQLite, PostgreSQL or MySQL, and code written for
  them does not run unchanged.
- [SDK guides](README.md#language-sdks) cover Node and Bun (`require("edbe")`), Python,
  .NET, Go, Rust, Odin, Elixir, C and C++. All use the same query language.

## Rules to follow

1. **No tables.** Use `CREATE COLLECTION name`. Never write `CREATE TABLE`, `ALTER TABLE`,
   column definitions with SQL types, or `PRIMARY KEY`. A collection is also created by the
   first write into it. A `SELECT`, `UPDATE` or `DELETE FROM` on a collection that does not
   exist yet fails with `DB_ERR_SCHEMA`; create it first when a read may come before any write.
2. **Insert a document, or its fields.** `INSERT INTO users (id, doc) VALUES (?, ?)` and
   `INSERT INTO users (doc) VALUES (?)` take the whole document;
   `INSERT INTO users (name, email) VALUES (?, ?)` writes one of those top-level fields, a
   field given `NULL` left out. `doc` and a field list do not mix.
3. **`id` is the bare id, typed by the collection.** In `WHERE`, `JOIN ... ON` and results, `id`
   is `'a01'` or `7`, never `'users:a01'`; `WHERE id = 'users:a01'` matches nothing. In an
   `ID INTEGER` collection the id is a number: `id = 7` matches, `id = '7'` and a parameter
   bound to the text `"7"` match nothing. In other collections the id is text and no number
   equals it. Bind the id with the type `insert` returned.
4. **Addresses only in key-value and graph statements.** `GET users:a01`, `PUT users:a01 {...}`,
   `DELETE users:a01`, `LINK users:a01 ->follows-> users:b2` and traversal sources
   (`FROM users:a01->follows`) take `collection:id`, with the id spelled either way
   (`users:7`).
5. **Always bind values** with `?` and pass parameters. Do not build SQL strings from user
   input. A parameter can start a traversal in either direction (`FROM ?->follows`,
   `FROM ?<-follows`).
6. **Not supported:** `WITH RECURSIVE` (use a traversal with `DEPTH n`), `UNION`,
   `FULL` / `CROSS` / `NATURAL JOIN`, window frames (`ROWS BETWEEN ...`), `RETURNING`,
   `AUTOINCREMENT`, `SERIAL`. Window functions are `row_number()`, `rank()`, `dense_rank()`,
   `lag`, `lead` and the aggregates with `OVER ([PARTITION BY ...] [ORDER BY ...])`, in the
   item list only: to filter on one, put the query in `FROM (...) AS x`.
7. **Joins** are `JOIN` and `LEFT JOIN` through one equality, `JOIN c alias ON alias.x = other.y`,
   which `AND` and further conditions may follow (`LEFT JOIN o ON o.user = u.id AND o.paid = true`
   keeps the users with no paid order; a join with no equality in `ON` is a syntax error). They work on any field
   and need no index. On a very large collection a join on a field without an index can fail
   with `DB_ERR_NO_INDEX`; the fix is `CREATE INDEX` on the field the message names, or
   declaring the field as a `REF`.
8. **Subqueries** come in three forms: `x [NOT] IN (SELECT one_item FROM ...)`,
   `[NOT] EXISTS (SELECT ...)` and `(SELECT one_item FROM ...)` as a value (`NULL` on no row,
   `DB_ERR_INVALID_ARG` on more than one). A subquery reads the outer row by its qualified
   name, `EXISTS (SELECT 1 FROM posts p WHERE p.author = a.id)`; give the inner source a
   different alias. No index is needed.
9. **A query can be a source:** `FROM (SELECT ...) AS name`,
   `JOIN (SELECT ...) AS name ON name.col = other.field`, or `WITH name AS (SELECT ...)` before
   a `SELECT`. The name is required, and its fields are the query's columns, so name computed
   columns with `AS`.
10. **References:** `field REF collection [NOT NULL] [ON DELETE RESTRICT | CASCADE | SET NULL |
    REMOVE]` and `field REF collection[]` hold bare ids (`"author": 1`, never `"users:1"`). A
    write naming a missing record fails with `DB_ERR_CONSTRAINT`; so does a delete that a
    `RESTRICT` reference (the default) holds back. A reference field needs no `CREATE INDEX`.
11. **Every write that creates a record returns its id.** `PUT` and `INSERT` return one row
    `{"id": ...}`; in Node, `db.insert(collection, doc)` returns the id itself. `UPDATE` and
    `DELETE FROM` return one row `{"affected": n}`, the number of records they changed (0 when
    the `WHERE` matched none, which is not an error). `DELETE key` and DDL return no rows.
    `query` returns the rows of a script's last statement.
12. **Fields:** a field a record does not have reads as `null`. `UPDATE c SET field = NULL
    WHERE ...` deletes the field. Stored documents come back with their fields in name order.
13. **Generated ids** are UUIDv7 strings by default. Use `CREATE COLLECTION c ID INTEGER` for
    numbers counting from 1 (`START n` to begin elsewhere), or `ID STRING` to require explicit
    ids. A refused insert uses up no integer id.
14. **Names:** reserved words used as names need double quotes: `"order"`, `"group"`. Most
    other words work without quotes, `type` and `label` included, and so do function names
    used as fields (`rank`, `count`, `match`: a function only before a parenthesis). `id` and
    `key` (both the record's id) and `collection` (the collection name) are pseudo-fields: a
    stored field with one of those names is read as `doc.id`, `doc.key`, `doc.collection`.
15. **Transactions:** `db.transaction(tx => { ... })` in Node commits when the function returns
    and rolls back when it throws; the function must be synchronous (no `await`). Inside it,
    write through `tx`: a write on `db` waits for the open transaction and throws
    `DB_ERR_BUSY`. One write transaction runs at a time; keep it short. A SQL script that fails
    after its `BEGIN` leaves the transaction open: catch the error and run `ROLLBACK`.
16. **Errors** are thrown with a status name first: `DB_ERR_CONSTRAINT` (a field rule or a
    reference), `DB_ERR_CONFLICT` (unique), `DB_ERR_EXISTS` (insert of an existing id),
    `DB_ERR_NOT_FOUND` (delete of a missing record), `DB_ERR_SCHEMA` (unknown collection),
    `DB_ERR_DENIED`, `DB_ERR_SYNTAX`, `DB_ERR_INVALID_ARG`, `DB_ERR_LIMIT`, `DB_ERR_NO_INDEX`,
    `DB_ERR_BUSY`. Match on the status (`e.code` in Node), not the message.
17. **Numbers:** integers and floating-point numbers compare exactly at any size (`2 = 2.0`).
    Integer arithmetic past 64 bits gives a floating-point result, `SUM` of integers past 64
    bits is `DB_ERR_INVALID_ARG`, and a division by zero, a NaN or an infinity is `NULL`.
18. **`SELECT *` over a join** names each column after its source (`u.id`, `p.name`); a
    column of an expression is named after its text unless aliased (`p.name` gives
    `{"p.name": ...}`).
19. **Limits:** an expression nests at most 1,000 levels, fewer on a thread with a small stack
    (56 on 512 KB; use `x IN (...)` for long lists of alternatives), a query joins at most 64 sources, a statement reads at most 256 sources and
    nests queries 64 deep, a statement is at most 1,000,000,000 bytes of UTF-8 text, and a value sits inside
    at most 128 containers (`DB_ERR_LIMIT`).

## Statement cheat sheet

```sql
-- schema (optional; a collection without fields accepts any JSON)
CREATE COLLECTION users ID INTEGER STRICT (           -- STRICT: only declared fields
  name    TEXT NOT NULL,
  email   TEXT UNIQUE,
  handle  TEXT,
  role    TEXT DEFAULT 'member' CHECK (role IN ('member', 'admin')),
  profile OBJECT,                                     -- anything inside
  tags    ARRAY
);
CREATE COLLECTION posts ID INTEGER (
  title   TEXT NOT NULL,
  author  REF users NOT NULL ON DELETE CASCADE,       -- holds a users id; posts go with their author
  editors REF users[] ON DELETE REMOVE,               -- an array of users ids
  parent  REF posts ON DELETE SET NULL                -- ON DELETE RESTRICT is the default
);
ALTER COLLECTION users ADD FIELD plan TEXT NOT NULL DEFAULT 'free';
SHOW COLLECTION users;

-- indexes
CREATE INDEX users_role ON users(role);
CREATE UNIQUE INDEX users_handle ON users(handle);
CREATE INDEX tasks_open ON tasks(due) WHERE done = false;   -- partial: read only by a query that says done = false as a constant
CREATE TEXT INDEX posts_text ON posts(title, body) LANGUAGE en;
CREATE TEXT INDEX users_name_sim ON users(name) TRIGRAM;
CREATE VECTOR INDEX docs_vec ON docs(embedding) DIMS 1536 METRIC cosine;

-- writes
INSERT INTO users (doc) VALUES (?);                    -- returns {"id": 1}
INSERT INTO users (id, doc) VALUES (?, ?);             -- returns {"id": <the id>}
INSERT INTO users (name, role) VALUES (?, ?);          -- the document as its fields; returns {"id": 2}
PUT users:7 {"name":"A01"};                            -- create or replace; returns {"id": 7}
UPDATE users SET role = ?, profile.city = ? WHERE id = ?;   -- returns {"affected": 1}, or 0 when no record matched
DELETE FROM users WHERE id = ?;                        -- returns {"affected": 1}, or 0
DELETE users:7;

-- reads
GET users:7;
SELECT id, name FROM users WHERE role = ? ORDER BY name LIMIT ? OFFSET ?;
SELECT p.title, u.name FROM posts p JOIN users u ON u.id = p.author;   -- joins need no index
SELECT role, COUNT(*) AS n FROM users GROUP BY role HAVING n > 1;
SELECT name FROM users WHERE any(tags, '=', 'go');
SELECT name FROM users WHERE name LIKE 'A0%' AND profile.city IS NOT NULL;

-- subqueries
SELECT title FROM posts WHERE author IN (SELECT id FROM users WHERE role = 'admin');
SELECT name FROM users u WHERE NOT EXISTS (SELECT 1 FROM posts p WHERE p.author = u.id);
SELECT u.name, (SELECT COUNT(*) FROM posts p WHERE p.author = u.id) AS posts FROM users u;
SELECT title FROM posts WHERE any(editors, '=', ?);                    -- posts that name this user

-- a query as a source
SELECT author, n FROM (SELECT author, COUNT(*) AS n FROM posts GROUP BY author) AS c WHERE n > 1;
WITH counts AS (SELECT author, COUNT(*) AS n FROM posts GROUP BY author)
SELECT u.name, c.n FROM users u JOIN counts c ON c.author = u.id;

-- graph
LINK people:a01 ->follows-> people:b2;
SELECT name FROM people:a01->follows;                  -- forward
SELECT name FROM people:b2<-follows;                   -- reverse
SELECT name FROM people:a01->follows DEPTH 3;          -- up to 3 hops
UNLINK people:a01 ->follows-> people:b2;

-- search
SELECT id, title FROM posts WHERE match(body, ?) ORDER BY rank() DESC LIMIT 10;
SELECT name FROM users WHERE similar(name, ?) > 0.3 ORDER BY similar(name, ?) DESC;
SELECT id FROM docs WHERE lang = ? ORDER BY distance(embedding, ?) LIMIT 5;

-- transactions and permissions
BEGIN; ... COMMIT;                                     -- or ROLLBACK
GRANT SELECT ON notes TO app WHERE owner = @principal.id;
GRANT SELECT ON projects TO app WHERE team IN (SELECT team FROM members WHERE user = @principal.id);
```

## Node and Bun patterns

```js
const { Database } = require("edbe");
const db = new Database("app.edbe");                    // or ":memory:" in tests
db.execute("CREATE COLLECTION users ID INTEGER;");     // undefined

const id = db.insert("users", { name: "A01" });         // 1 (a UUID string without ID INTEGER)
const rows = db.query("SELECT id, name FROM users WHERE name = ?", ["A01"]);
// [ { id: 1, name: "A01" } ]
const one = db.get(`users:${id}`);                      // { id: 1, name: "A01" }, or null
db.execute("UPDATE users SET name = ? WHERE id = ?", ["A01 L.", id]);   // undefined

const select = db.prepare("SELECT name FROM users WHERE id = ?");
select.get([id]);                                       // { name: "A01 L." }, or null
select.all([id]);                                       // [ { name: "A01 L." } ]
select.run([id]);                                       // undefined
select.finalize();                                      // undefined

const total = db.transaction((tx) => {
  tx.insert("orders", { user: id, total: 30 });
  return tx.query("SELECT COUNT(*) AS n FROM orders")[0].n;
});
// total === 1

const rowsAsync = await db.queryAsync("SELECT * FROM users");   // off the event loop
// [ { id: 1, name: "A01 L." } ]
db.close();                                             // undefined
```

- `query` returns an array of plain objects, `[]` when nothing matches. `execute` returns
  `undefined`. `get(address)` returns the record (with its `id`) or `null`.
- Objects and arrays passed as parameters are bound as JSON documents.
- Errors are `EdbeError` objects with `code` (`"DB_ERR_EXISTS"`) and `status` (`-2`).
- Open one `Database` per worker thread. Close it when done, after ending its transactions.

## Choosing features

| The user wants | Generate |
| --- | --- |
| validated data, required fields, uniqueness | field declarations in `CREATE COLLECTION` ([schemas](schemas.md)) |
| a foreign key that blocks or cascades deletes | a `REF` field with `ON DELETE` ([schemas](schemas.md#references)) |
| "records that have no ..." or "only those with ..." | `NOT EXISTS` / `EXISTS` / `IN (SELECT ...)` ([subqueries](query-language.md#subqueries)) |
| totals joined to their owners, top-N then filter | `FROM (SELECT ...) AS x`, `JOIN (SELECT ...)`, `WITH` ([queries as sources](query-language.md#queries-as-sources)) |
| many-to-many links, followers, paths, hierarchies | `LINK` and traversals ([relationships](relationships.md)) |
| a search box | a text index, `match()` and `rank()` ([search](search.md)) |
| "did you mean" name lookup | a trigram index and `similar()` |
| semantic search, RAG retrieval | a vector index and `distance()` with embeddings from the user's model |
| per-user data isolation | labels, grants and policies ([permissions](permissions.md)) |
| access by team membership or through a parent record | a policy with a subquery ([permissions](permissions.md#policies-with-subqueries)) |
| high write throughput, where losing the last commits to an OS crash or power loss is acceptable | `mode: "fast"` ([storage](storage.md)) |
| tests | `new Database(":memory:")` |
| backups while running | `edbe app.edbe --compact backup.edbe` ([operations](operations.md)) |

## Check your output

- No `CREATE TABLE`, no `FULL` / `CROSS JOIN`, no `UNION`.
- A `JOIN ... ON` holds one equality to join through; other conditions follow it with `AND` or go in `WHERE`.
- A subquery is `x [NOT] IN (SELECT ...)`, `[NOT] EXISTS (SELECT ...)` or a one-value
  `(SELECT ...)`; inside one, the outer row is named with its alias (`a.id`) and the
  subquery's own source has a different alias.
- A query in `FROM` / `JOIN` has a name (`AS x`), and a `JOIN` to it is an equality on one of
  its columns.
- A `REF` field holds a bare id, and no `CREATE INDEX` was written just to join or filter on
  it.
- Every value from outside the code is a bound parameter.
- `id` comparisons use bare ids of the collection's type (a number for `ID INTEGER`);
  addresses appear only in `GET`/`PUT`/`DELETE`/`LINK`/traversals.
- Aggregates have an alias (`COUNT(*) AS n`), so the row key is readable.
- Results are read as arrays (`rows[0]`), never assumed to be a single object.
- Inside `db.transaction(fn)`, every call goes through `tx` and nothing is awaited.

The complete language is in the [query language reference](query-language.md); every SDK
method and its return value is in the [Node](sdk/node/api.md), [Python](sdk/python/api.md),
[.NET](sdk/dotnet/api.md), [Go](sdk/go/api.md), [Rust](sdk/rust/api.md) and
[Odin](sdk/odin/api.md) references.
