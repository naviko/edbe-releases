# Record ids

**edbe 0.1.11 (Alpha)**

Use the full **address** `collection:id` for key lookups, writes, deletes, links
and traversal starts. In `users:lhkj324f`, the collection is `users` and the
**id** is `lhkj324f`. SQL already names the collection in `FROM`, so compare
the `id` column with just the id.

| Operation | Example |
| --- | --- |
| Store a record by address | `PUT users:lhkj324f {"active":true};` |
| Read it by address | `GET users:lhkj324f;` |
| Read it by id | `SELECT * FROM users WHERE id = 'lhkj324f';` |

You choose the format of a text id. For example, `lhkj324f`, `draft7` and
`q92` can all belong to the same collection. The collection's **id kind**
determines whether EDBE can generate ids when you omit them.

## Auto-increment with ID INTEGER

`CREATE COLLECTION tickets ID INTEGER;` generates ids starting at 1.
`CREATE COLLECTION tickets ID INTEGER START 1000;` starts at 1000 instead.
Choose one declaration when creating the collection. Omit `id` on insert and
read the generated id from the returned row. Only the collection id has an
auto-increment counter. Use `UNIQUE` for other fields that must be distinct.

Try [auto-increment and unique constraints](query-cookbook.md#auto-increment-and-unique-constraints)
or read about [rollbacks, deletes and explicit ids](#integer-counters).

## The three kinds

```sql
CREATE COLLECTION projects;                       -- (no rows)
CREATE COLLECTION invoices ID INTEGER START 100;  -- (no rows)
CREATE COLLECTION users ID STRING;                -- (no rows)
```

`projects` gets the default kind, `UUID`; `invoices` numbers its records 100, 101, 102 ...;
`users` never generates an id, so every write must name one.

| Kind | Generated id | Explicit ids allowed | The `id` column | Use it for |
| --- | --- | --- | --- | --- |
| `UUID` | a UUIDv7 as 36-character lowercase text, e.g. `018f6e2a-7c3b-7d41-9a2e-4f1c8b7d2a10` | any string | a string | the default: unique everywhere without coordination, time-ordered |
| `INTEGER` | the next number from a per-collection counter | integers 0 .. 2^53-1 (`7`, not `007` or `abc`) | a number | invoice numbers, ticket numbers, anything people read |
| `STRING` | none; omitting the id is `DB_ERR_INVALID_ARG` | any string | a string | natural keys such as `users:m00001`, `zones:z1` |

A collection created implicitly by its first write is `ID UUID`. The kind is fixed at creation:
`CREATE COLLECTION` on an existing name fails with `DB_ERR_EXISTS`, so to change a kind, drop
and recreate the collection.

## The id column

Every row that carries an `id` carries the record's own id, typed by the collection: a JSON
string for `UUID` and `STRING` collections, a JSON number for `INTEGER` ones. `SELECT *`
includes it; a stored document field named `id` is shadowed by it and stays reachable as
`doc.id`. The record's collection is the pseudo-column `collection`, which is not part of `*`.

```sql
CREATE COLLECTION invoices ID INTEGER START 100;     -- (no rows)
PUT users:m00001 {"name":"M00001"};                  -- {"id":"m00001"}
INSERT INTO invoices (doc) VALUES ({"total":10});    -- {"id":100}
SELECT id, collection, name FROM users;              -- {"id":"m00001","collection":"users","name":"M00001"}
GET invoices:100;                                    -- {"id":100,"total":10}
```

## Comparing ids

An id has the type its collection gives it, and a comparison with `id` is typed the same
way. In an `INTEGER` collection the id is a number: `id = 7`, `id = 7.0` and a parameter
bound to `7` find record 7; text (`'7'`, a parameter bound to `"7"`) and `7.5` find nothing.
In every other collection the id is text and compares exactly: `id = 'm00001'` finds
`users:m00001`, `id = 'users:m00001'` finds nothing, and no number equals a text id. The
same typing applies to `id IN (...)`, to `id IN (SELECT ...)` and to a join on an id, which
gives the same rows whichever collection it starts from: a field joins an `INTEGER` id when
it holds the number, a text id when it holds the same text.

An `id` against a value of the other type is false; it is not unknown, as a comparison of a
field with a value of another type is. So `id != '7'` holds for every record of an `INTEGER`
collection, and `id != 7` for every record of a collection with text ids. An order
comparison (`<`, `>`, `BETWEEN`) with a value of the other type matches nothing: write
`id > 7` for an `INTEGER` collection, `id > 'm'` for text ids.

An address (`GET invoices:7`, `PUT users:m00001`) is the record's name written out, not a
comparison: it is spelled the same way for every kind of id.

```sql
CREATE COLLECTION invoices ID INTEGER;                      -- (no rows)
INSERT INTO invoices (id, doc) VALUES (7, {"total":70});    -- {"id":7}
INSERT INTO invoices (id, doc) VALUES (8, {"total":80});    -- {"id":8}
PUT users:m00001 {"name":"M00001"};                         -- {"id":"m00001"}
PUT users:7 {"name":"Seven"};                               -- {"id":"7"}

SELECT id FROM invoices WHERE id = 7;                -- {"id":7}
SELECT id FROM invoices WHERE id = 7.0;              -- {"id":7}
SELECT id FROM invoices WHERE id = '7';              -- (no rows)
SELECT id FROM invoices WHERE id IN ('7', 8, 'x');   -- {"id":8}
SELECT id FROM invoices WHERE id != '7';
-- {"id":7}
-- {"id":8}
SELECT id FROM invoices WHERE id > 7;                -- {"id":8}
SELECT id FROM invoices WHERE id > '7';              -- (no rows)

SELECT id FROM users WHERE id = '7';                 -- {"id":"7"}
SELECT id FROM users WHERE id = 7;                   -- (no rows)
SELECT id FROM users WHERE id != 7 ORDER BY id;
-- {"id":"7"}
-- {"id":"m00001"}
SELECT id FROM users WHERE id = 'users:m00001';      -- (no rows)
```

A field that refers to another record stores the target's bare id when the target collection
is fixed (`{"owner":"m00001"}`, `{"invoice":7}`), and joins on it directly; declare it as a
[reference](schemas.md#references) to have the database check it. A reference that may
point into several collections stores the address (`"users:m00001"`) or an object
`{"collection":"users","id":"m00001"}`; a traversal accepts either as its start.

## Writing with a generated id

```sql
CREATE COLLECTION invoices ID INTEGER START 100;      -- (no rows)
PUT projects {"name":"Docs"};                         -- {"id":"018f6e2a-7c3b-7d41-9a2e-4f1c8b7d2a10"}
INSERT INTO invoices (doc) VALUES ({"total":10});     -- {"id":100}
PUT invoices {"total":20};                            -- {"id":101}
```

Both forms are insert-only. In Node, `db.insert(collection, doc)` does the same and returns
the id directly (a string, or a number for an `INTEGER` collection); `db.query('PUT projects
{...}')` returns `[ { id: "018f..." } ]`. In Python `db.insert` returns a `str` or an `int`;
in C and C++ `db_insert` / `insert` return the id as text, and in C# `Insert` returns a
`RecordId`, which is the text or the number the collection's ids are. Generation needs a
literal collection name in the SQL text: a parameter is a value, never a collection, so `PUT ?
{...}` with a parameter that has no colon fails with `DB_ERR_INVALID_ARG` (`malformed record
key (expected collection:id)`).

## Every PUT and INSERT returns the id

Explicit or generated, a write returns one row, `{"id": <the record's id>}`, so callers have
one code path. `query` returns it, `execute` discards it, a script returns only its last
statement's row. Outside an explicit transaction the write is committed before the row comes
back. The address, when a caller needs it, is `collection + ":" + id`.

## UUID ids

Generated UUIDs are UUIDv7: they sort by creation time. `ID UUID` does not validate explicit
ids: any string is accepted.

## INTEGER counters

- The counter belongs to the database: it commits and rolls back with the record it
  numbered, is carried to replicas and into a compacted copy, and continues after a reopen.
- A number is never reused once committed, also after its record is deleted. An insert that
  is refused (a constraint, a permission, a missing reference) or rolled back uses up no
  number: the next insert gets it. Gaps appear when records are deleted or an explicit id
  jumps ahead.
- An explicit id at or above the counter moves the counter past it: after `PUT invoices:500`
  the next generated id is `501`. An explicit id below the counter leaves it alone.
- Explicit ids must be integers from 0 to 2^53-1 (9007199254740991, the largest integer every
  JSON reader keeps exact). In an address and in `INSERT`'s id it is written as a number (`7`)
  or as its plain digits (`'7'`: no sign, no leading zero except `0`). Anything else is
  `DB_ERR_INVALID_ARG`, through SQL and through the key API alike. An address not spelled
  that way names no record: `GET invoices:007` returns no row and `DELETE invoices:007` fails
  with `DB_ERR_NOT_FOUND` (`no record invoices:007`).
- `START n` sets the first id at creation. When the counter reaches 2^53-1 the next
  generation fails with `DB_ERR_LIMIT`.
- `ORDER BY id` on an INTEGER collection is numeric: `9` before `10`. Text ids come in the
  order of their text (`'10'` before `'9'`, `'ab'` before `'b'`), the order `<` and `>`
  compare them in, so `WHERE id > ? ORDER BY id LIMIT ?` pages through either kind.

## Ids and permissions

An `INSERT` policy sees the record's final id, generated or explicit, so a policy such as
`GRANT INSERT ON notes TO app WHERE id = 1` works with generated ids. A generated insert
that is denied uses up no number. The acting user is the address in `@principal`
(`'users:m00001'`) and its parts in `@principal.id` (`'m00001'`, or a number for an `INTEGER`
collection) and `@principal.collection`: compare a field holding user ids with
`@principal.id`, one holding addresses with `@principal`.

## Choosing

Use the default unless you have a reason not to. Choose `INTEGER` when ids are shown to people
or must be dense and sortable as numbers. Choose `STRING` when the natural key is the id and a
generated one would be a mistake you want the engine to catch.
