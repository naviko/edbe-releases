# Query language reference

**edbe 0.1.10 (Alpha)**

[SQL cookbook](query-cookbook.md) · [Field types and indexes](field-types.md)

edbe uses its own SQL-like dialect over JSON document collections. Use the collection in
`FROM`, `INSERT INTO`, `UPDATE`, or `DELETE FROM`, and the bare identifier in `id`.

```sql
CREATE COLLECTION users ID STRING;
INSERT INTO users (id, doc) VALUES ('a101', {"name":"A101","age":30});
SELECT id, name FROM users WHERE id = 'a101';
UPDATE users SET age = age + 1 WHERE id = 'a101';
DELETE FROM users WHERE id = 'a101';
```

The SELECT returns `{"id":"a101","name":"A101"}`. JSON documents are supplied through
`(id, doc)` or `(doc)`; arbitrary SQL column lists in INSERT are not supported.

## SQL dialect and address syntax

edbe supports the statements and expressions below. Among them:

- **Joins** on any field, with or without an index ([JOIN](#select)).
- **Subqueries**: `x IN (SELECT ...)`, `EXISTS (SELECT ...)` and `(SELECT ...)` as a value,
  each of which may read the row of the statement around it ([Subqueries](#subqueries)).
- **Queries as sources**: `FROM (SELECT ...) AS x`, `JOIN (SELECT ...) AS x ON ...` and
  `WITH name AS (SELECT ...)` ([Queries as sources](#queries-as-sources)).
- **Window functions**: `row_number()`, `rank()`, `dense_rank()`, `lag`, `lead` and the
  aggregates `OVER (PARTITION BY ... ORDER BY ...)` ([Window functions](#window-functions)).

Not part of the language: `CREATE TABLE`, `ALTER TABLE`, `WITH RECURSIVE`, `UNION`,
`FULL` / `CROSS` / `NATURAL JOIN`, window frames (`ROWS BETWEEN ...`) and `RETURNING`. Use
`CREATE COLLECTION` and JSON document fields for the schema and a traversal with `DEPTH` for
hierarchies. `SELECT` requires a `FROM` source.

Bare IDs identify rows within a known collection. The key-value and graph statements take an
address holding both the collection and the id: `GET users:a101`, `PUT users:a101 {...}`,
`DELETE users:a101`, and `LINK users:a101 ->owns-> projects:docs`. An address is not the
value returned in `id`. Traversal parameters also accept a
`{"collection":"users","id":"a101"}` object.

Statements end with `;`. A script may hold several; `query` returns the rows of its last
statement (none when that statement returns none) and `execute` discards all rows. Keywords
are case-insensitive.
Only these words are reserved: `SELECT FROM WHERE AND OR NOT IN BETWEEN LIKE IS NULL TRUE FALSE
ORDER BY ASC DESC LIMIT OFFSET GROUP HAVING JOIN ON AS DISTINCT INSERT INTO VALUES UPDATE SET
DELETE DEPTH`. Any other word, including `type`, `label`, `index`, `uuid`, `integer`,
`string`, is usable as a field or collection name without quoting; a reserved word becomes a
name in double quotes (`"order"`). `id`, `key`, `collection` and `doc` name parts of the
record (see the table below); a stored field of one of those names is read as `doc.<name>`. A function's name is not reserved
either: `count`, `rank`, `match`, `now` and the others are functions only before a
parenthesis, and plain fields everywhere else.

```sql
PUT plays:1 {"rank":3,"count":120,"match":"final"};         -- {"id":"1"}
PUT plays:2 {"rank":1,"count":95,"match":"semi"};           -- {"id":"2"}

SELECT rank, count, match FROM plays WHERE count > 100;     -- {"rank":3,"count":120,"match":"final"}
SELECT count(*) AS plays, max(rank) AS worst FROM plays;    -- {"plays":2,"worst":3}
```

## Lexical elements

| Element | Form | Notes |
| --- | --- | --- |
| Record address | `users:1`, `projects:018f6e2a-...`, `users:'a b'` | collection, colon, id; quote an id with spaces or punctuation. `'users:1'` as a string literal is also accepted where an address is expected (`GET`, `PUT`, `DELETE`, `LINK`, a traversal start) |
| Collection | `users`, `"order"` | identifier; quote reserved words |
| String | `'M-001'`, `'it''s'` | single quotes, doubled to escape |
| Number | `42`, `-3`, `2.5`, `1e3` | an integer that fits 64 bits is exact; a larger one, or one with a fraction or exponent, is a double |
| Boolean / null | `true`, `false`, `null` | |
| JSON document | `{"name":"M00001","tags":["a"]}` | literal document in `PUT`, `INSERT`, `LINK` |
| Parameter | `?` or `:name` | placeholders are numbered from 1 in order of first appearance, `?` and distinct `:name` placeholders in one count; a repeated name is the same parameter. In a script, each statement numbers its own placeholders from 1 and binds the same arguments |
| Path | `name`, `address.city`, `tags[0]`, `p.name` | dots descend into objects, `[n]` indexes arrays, a leading alias qualifies a join source. A bare name equal to a source's alias (or its collection name, without an alias) is that source's whole document: in `FROM users`, read a field named `users` as `users.users` or `doc.users` |
| `id` / `key` | the record's own id: `'1'`, or the number `1` in an `ID INTEGER` collection | a pseudo-field of every record, usable anywhere a field is; see [record ids](record-ids.md) for how a comparison is typed |
| `collection` | the record's collection name, `'users'` | a pseudo-field, not part of `*`; a document field of that name is read as `doc.collection` |
| `doc`, `doc.path` | the whole stored document, or one of its fields | `doc.id` reaches a stored field named `id`, which the record id shadows. `doc.path` is the document's own `path` and nothing else: NULL in a record without it, also when the record has a field named `doc` that holds one, which is `doc.doc.path` |

## Key-value statements

### GET key

Returns the record as one row: `id` plus every top-level field. No row when the key does not
exist, or when a row-level policy hides it.

```sql
CREATE COLLECTION invoices ID INTEGER START 100;      -- (no rows)
PUT users:1 {"name":"M00001","city":"M-001"};         -- {"id":"1"}
INSERT INTO invoices (doc) VALUES ({"total":10});     -- {"id":100}

GET users:1;            -- {"id":"1","city":"M-001","name":"M00001"}
GET invoices:100;       -- {"id":100,"total":10}
GET users:nobody;       -- (no rows)
```

### PUT key {json} / PUT collection {json}

Creates or replaces the record under `key` (an upsert), or, with a collection name only,
inserts a new record under a generated id. Returns one row, `{"id": <the record's id>}`, in
both forms. A generated-id `PUT` never overwrites: it is an insert. The document may be a JSON
literal or a parameter holding JSON text or a JSON value (`PUT projects ?;`). A text parameter
that does not parse as JSON, or a bytes parameter, is stored as raw bytes, which read back as
one column `value` in hexadecimal (`{"id":"a","value":"6e6f746a736f6e"}`); a collection with
declared fields refuses it with `DB_ERR_CONSTRAINT`.

```sql
CREATE COLLECTION invoices ID INTEGER START 100;      -- (no rows)
PUT users:m00001 {"name":"M00001"};       -- {"id":"m00001"}
PUT users:m00001 {"name":"M00001 M."};    -- {"id":"m00001"}   (replaced)
PUT projects {"name":"Docs"};             -- {"id":"018f6e2a-7c3b-7d41-9a2e-4f1c8b7d2a10"}
PUT invoices {"total":10};                -- {"id":100}
```

Replacing a record keeps its edges. The id must be at most 1024 bytes; in a collection
declared `ID INTEGER` it must be a plain decimal (see [record ids](record-ids.md)).

### DELETE key

Removes the record and every edge to or from it, and applies the `ON DELETE` rule of every
[reference](#references) that names it. Error `DB_ERR_NOT_FOUND` when absent,
`DB_ERR_CONSTRAINT` when a reference holds the record back. No rows.

```sql
PUT users:m00001 {"name":"M00001"};     -- {"id":"m00001"}
DELETE users:m00001;                    -- (no rows)
DELETE users:m00001;                    -- error: DB_ERR_NOT_FOUND: no record users:m00001
```

## Table-style statements

### INSERT INTO collection (id, doc) VALUES (?, ?) / INSERT INTO collection (doc) VALUES (?)

Insert-only: `DB_ERR_EXISTS` if the id is taken. The id is the record's own id: a string, or
in an `ID INTEGER` collection a number (its digits as text are read as the number, as in the
address `invoices:8`). The second form generates the id.
Returns `{"id": <the record's id>}`.

```sql
CREATE COLLECTION invoices ID INTEGER START 100;                  -- (no rows)
INSERT INTO invoices (id, doc) VALUES (7, {"total":7});           -- {"id":7}
INSERT INTO invoices (id, doc) VALUES ('8', {"total":8});         -- {"id":8}
INSERT INTO invoices (doc) VALUES ({"total":10});                 -- {"id":100}
INSERT INTO users (id, doc) VALUES ('m00001', {"name":"M00001"}); -- {"id":"m00001"}
INSERT INTO users (id, doc) VALUES ('m00001', {"name":"Again"});
-- error: DB_ERR_EXISTS: record users:m00001 exists already
```

### INSERT INTO collection (field, ...) VALUES (?, ...)

The document written as its fields, one value each: no JSON is written or read, so it is the
form for bound parameters and for batches of typed values (`db_stmt_run_values`, the SDKs'
batch calls). A listed `id` is the record's id; without it the id is generated. The fields are
top-level names, each listed once; a value is any expression, an object or an array included.
A field given `NULL` is left out of the document, as `UPDATE ... SET field = NULL` removes
one: its `DEFAULT` applies, and `NOT NULL` refuses it. `doc` stays the whole document: it is
listed alone or as `(id, doc)`, and a field of that name is written `"doc"`.
Returns `{"id": <the record's id>}`.

```sql
CREATE COLLECTION players ID INTEGER (name TEXT NOT NULL, level INTEGER DEFAULT 1);  -- (no rows)
INSERT INTO players (name, level, zone) VALUES ('A01', 7, 'north');   -- {"id":1}
INSERT INTO players (id, name, zone) VALUES (10, 'B2', null);         -- {"id":10}
GET players:10;
-- {"id":10,"level":1,"name":"B2"}
INSERT INTO players (name, pos) VALUES ('C1', {"x":1,"y":2});         -- {"id":11}
GET players:11;
-- {"id":11,"level":1,"name":"C1","pos":{"x":1,"y":2}}
INSERT INTO players (name, level) VALUES (null, 3);
-- error: DB_ERR_CONSTRAINT: constraint: players.name must not be null
```

### UPDATE collection SET path = expr, ... [WHERE expr]

Rewrites the matching records. Paths may be nested (`address.city = 'T-001'`); setting a path
to `NULL` removes the field. Expressions may reference the record's own fields
(`age = age + 1`) and hold [subqueries](#subqueries).

Returns one row, `{"affected": n}`: the number of records the `WHERE` named and the statement
changed. A record counts even when it was given the values it already had. Under a label, a
record the label's policy hides is not counted.

```sql
PUT users:m00001 {"name":"M00001","age":31,"address":{"city":"M-001"},"nick":"m0"};
-- {"id":"m00001"}
UPDATE users SET age = age + 1, address.city = 'T-001', nick = NULL WHERE id = 'm00001';
-- {"affected":1}
GET users:m00001;
-- {"id":"m00001","address":{"city":"T-001"},"age":32,"name":"M00001"}
```

The count says whether a conditional update took effect:

```sql
PUT accounts:a {"balance":10};                                               -- {"id":"a"}
UPDATE accounts SET balance = balance - 8 WHERE id = 'a' AND balance >= 8;   -- {"affected":1}
UPDATE accounts SET balance = balance - 8 WHERE id = 'a' AND balance >= 8;   -- {"affected":0}
GET accounts:a;                                                              -- {"id":"a","balance":2}
```

### DELETE FROM collection [WHERE expr]

Deletes the matching records, each as `DELETE key` does. The statement deletes them together:
a `RESTRICT` reference from one matched record to another does not refuse it, one from a record
that stays refuses the whole statement ([references](#references)).

Returns one row, `{"affected": n}`: the number of records the `WHERE` named and the statement
deleted. It counts the statement's own matches, not the records an `ON DELETE CASCADE` took
along. Under a label, a record the label's policy hides is not counted.

```sql
PUT logs:1 {"level":"debug"};             -- {"id":"1"}
PUT logs:2 {"level":"error"};             -- {"id":"2"}
DELETE FROM logs WHERE level = 'debug';   -- {"affected":1}
SELECT id, level FROM logs;               -- {"id":"2","level":"error"}
```

### SELECT

```sql
[WITH name AS (SELECT ...), ...]
SELECT [DISTINCT] item, ...
FROM source [alias]
[[LEFT] JOIN collection [alias] ON expr | [LEFT] JOIN (SELECT ...) alias ON expr] ...
[WHERE expr]
[GROUP BY expr, ...] [HAVING expr]
[ORDER BY expr [ASC|DESC], ...]
[LIMIT n [OFFSET m]];
```

**Items**: `*` (the `id` plus every top-level field of each source; a stored field named `id`
is shadowed, and the `collection` pseudo-field is not included), `alias.*` (one source of a join), or an
expression with an optional `AS name`. Without an alias a column is named after
its expression text (`p.name`, `COUNT(*)`), so give aggregates a name. `DISTINCT` removes
duplicate rows.

**Sources**:

| Source | Meaning |
| --- | --- |
| `users` | every record of the collection |
| `users:1->friend` | records reached from `users:1` over `friend` edges |
| `users:1->friend->owns` | two hops |
| `companies:5<-owns` | records that have an `owns` edge to `companies:5` (reverse direction) |
| `users:1->*` | one hop over edges of any type |
| `users:1->friend DEPTH 5` | up to five hops over `friend`, each record once |
| `?->owns`, `?<-owns` | the start as a parameter: the address `'users:1'` or an object `{"collection":"users","id":"1"}`, whose `id` has the collection's id type (a number for `ID INTEGER`) |
| `'companies:5'<-owns` | the start address as a string literal, which also covers reverse traversals from an address built at runtime |
| `(SELECT ...) AS name` | the rows of a query ([Queries as sources](#queries-as-sources)) |
| a `WITH` name | the rows of the query the statement's `WITH` gave that name |
| `people RECORD (id, doc)` | one record of the collection that is not stored: `id` and `doc` are expressions, usually parameters |

A traversal source may be followed by the same `WHERE`, `ORDER BY` and `LIMIT` clauses.

**RECORD** reads a document the caller holds as if it were stored in the collection: the label's
SELECT policy and hidden fields apply, and the `WHERE` and every expression read it as they
would a stored record, so a host can ask whether a document it is about to write, or has just
received, matches a filter or a policy. The id has the collection's id type (a number in an
`ID INTEGER` collection, text otherwise: `DB_ERR_INVALID_ARG` for the other); the document is
an object, or JSON text. The collection must exist (`DB_ERR_SCHEMA`).

```sql
PUT people:1 {"city":"M-001"};                                                            -- {"id":"1"}
SELECT id, city FROM people RECORD ('9', {"city":"O-01","age":20}) WHERE age >= 18;
-- {"id":"9","city":"O-01"}
SELECT id, city FROM people RECORD ('9', {"city":"O-01","age":17}) WHERE age >= 18;
-- (no rows)
SELECT * FROM people RECORD (9, {});
-- error: DB_ERR_INVALID_ARG: RECORD: the id is not one of this collection's (a number in an ID INTEGER collection, text in any other)
```

**LEFT JOIN** keeps every row of what stands before it: where the joined collection (or
query) has no match, the row comes once with that source's fields, its `id` included, `NULL`.
`WHERE b.id IS NULL` therefore finds the rows with no match, and `COUNT(b.id)` counts the
matches while `COUNT(*)` counts the rows. A condition on the joined source in `WHERE` is
tested after the join, so it drops the rows with no match; a condition written in `ON` after
the equality (`ON p.owner = u.id AND p.name = 'API'`) is part of the match, so a record that
fails it is no match and the row stays. Under a label, a record the joined collection's
policy hides is no match. `LEFT OUTER JOIN` is the same; `INNER JOIN` is `JOIN`;
`a RIGHT JOIN b` is `b LEFT JOIN a` and may only be the first join. `FULL JOIN`, `CROSS JOIN`
and `NATURAL JOIN` are refused with `DB_ERR_SYNTAX`.

```sql
SELECT u.name, p.name AS project FROM users u LEFT JOIN projects p ON p.owner = u.id ORDER BY u.name;
-- {"u.name":"A02","project":null}
-- {"u.name":"M00001","project":"Docs"}

SELECT u.name FROM users u LEFT JOIN projects p ON p.owner = u.id WHERE p.id IS NULL;   -- users with no project
-- {"u.name":"A02"}
```

**JOIN**: `JOIN collection alias ON a.field = b.field` is an inner join on an equality. One
side names a field, or the `id`, of the joined collection; the other is an expression over the
sources before it. `ON` may go on with `AND` and any further conditions, over the joined
source and the ones before it (in an inner join they read the same in `WHERE`); it must hold
one equality to join through. Any number of joins may follow `FROM`. The join works on any
field, whether or not the field has an index. Ids are typed
by their collection, whichever side of the join the collection is on: when `users` is
`ID INTEGER`, `JOIN users u ON u.id = p.owner` matches an `owner` of `7` and never one of
`'7'`; with text ids it matches `'m00001'` and never a number. Keep an id in a field in the
type its `id` column has.

```sql
PUT users:m00001 {"name":"M00001","email":"m00001@example.invalid"};   -- {"id":"m00001"}
PUT users:a02 {"name":"A02","email":"a02@example.invalid"};            -- {"id":"a02"}
PUT projects:docs {"name":"Docs","owner":"m00001"};                -- {"id":"docs"}
PUT projects:api {"name":"API","owner":"a02"};                     -- {"id":"api"}
PUT signups:1 {"email":"a02@example.invalid","plan":"team"};           -- {"id":"1"}

SELECT p.name, u.name AS owner FROM projects p JOIN users u ON u.id = p.owner ORDER BY p.name;
-- {"p.name":"API","owner":"A02"}
-- {"p.name":"Docs","owner":"M00001"}

SELECT u.name, s.plan FROM users u JOIN signups s ON s.email = u.email;
-- {"u.name":"A02","s.plan":"team"}

SELECT u.name, p.name AS project, s.plan
FROM users u JOIN projects p ON p.owner = u.id JOIN signups s ON s.email = u.email;
-- {"u.name":"A02","project":"API","s.plan":"team"}

SELECT u.name, p.name AS project FROM users u LEFT JOIN projects p ON p.owner = u.id AND p.name = 'API' ORDER BY u.name;
-- {"u.name":"A02","project":"API"}
-- {"u.name":"M00001","project":null}

SELECT u.name FROM users u JOIN projects p ON p.owner > u.id;
-- error: DB_ERR_SYNTAX: JOIN ... ON requires an equality condition
```

A join on a field that has no index may hold the joined collection's values of that field in
a quarter of the memory a query may use (`max_query_memory`, 64 MB of the default 256 MB,
[limits](#limits)): when the joined collection is too large for it, the
statement fails with `DB_ERR_NO_INDEX` and a message naming the field. Create an index on that
field and the bound is gone. A join on the joined collection's `id` and a join on a
[reference](#references) never have it. [Relationships](relationships.md#join-on-a-field) is
the guide to joins.

**WHERE / HAVING** take an expression (below). `HAVING` filters groups and may name aggregate
aliases from the item list.

**GROUP BY** groups by one or more expressions. An item that is neither a grouped expression
nor an aggregate takes its value from one record of the group; use an aggregate such as `MIN`
when you need a particular one. Records whose grouped field is missing or null form one group,
which `ORDER BY` puts first.

```sql
PUT people:1 {"city":"M-001"};            -- {"id":"1"}
PUT people:2 {"city":"M-001"};            -- {"id":"2"}
PUT people:7 {};                          -- {"id":"7"}
PUT people:8 {"city":null};               -- {"id":"8"}
SELECT city, min(id) AS first, COUNT(*) AS n FROM people GROUP BY city ORDER BY city;
-- {"city":null,"first":"7","n":2}
-- {"city":"M-001","first":"1","n":2}
```

**ORDER BY** sorts by expressions. `ORDER BY id` is the order `<` and `>` compare ids in:
numeric for INTEGER ids, and for text ids the order of the text by its bytes (`'ab'`, `'b'`,
`'b10'`), as a string field sorts. Rows whose sort keys are equal come in the order their
records are stored in (backwards when the last key is `DESC`), so `LIMIT` / `OFFSET` pages of
one query never repeat or skip a record. Use an explicit order when result order matters.

A whole number written alone in `ORDER BY` or `GROUP BY` is a column of the statement by its
place, from 1: `ORDER BY 2` sorts by the second column, `GROUP BY 1` groups by the first.
It needs a list of columns (not `*`), and a number past the list is refused.

```sql
SELECT city, COUNT(*) AS n FROM people GROUP BY 1 ORDER BY 2 DESC, 1;
-- {"city":null,"n":2}
-- {"city":"M-001","n":2}
```

To page through a collection, give the last id of the page before:
`WHERE id > ? ORDER BY id LIMIT ?` (`id < ?` with `ORDER BY id DESC` to go backwards). Each
page is found by its place, whatever the ids look like, and shows every record once. Over a
traversal (`FROM users:1->knows`), whose rows are records of any collection, `ORDER BY id` is
the order the records are stored in: by collection, then shorter ids first.

**LIMIT / OFFSET** cap and skip rows after sorting. Each takes an integer or a parameter
(`LIMIT ? OFFSET ?`, read again on every run of a prepared statement).

### Queries as sources

A `SELECT` in parentheses can stand where a collection does in `FROM` or `JOIN`, and `WITH`
gives a query a name for the statement that follows. Its rows are the source; its columns, by
their names, are the fields. The examples of this section use these records:

```sql
PUT authors:a01 {"name":"A01","team":"core"};                  -- {"id":"a01"}
PUT authors:b2 {"name":"B2","team":"docs"};                    -- {"id":"b2"}
PUT authors:c1 {"name":"C1","team":"core"};                    -- {"id":"c1"}
PUT posts:p1 {"title":"Pages","author":"a01","words":900};     -- {"id":"p1"}
PUT posts:p2 {"title":"Guides","author":"b2","words":400};     -- {"id":"p2"}
PUT posts:p3 {"title":"Draft","words":120};                    -- {"id":"p3"}
PUT posts:p4 {"title":"Trees","author":"a01","words":1500};    -- {"id":"p4"}
```

**In `FROM`.** Filter, sort or aggregate what another query returns:

```sql
SELECT author, n FROM (SELECT author, count(*) AS n FROM posts GROUP BY author) AS c
WHERE n > 1;
-- {"author":"a01","n":2}

SELECT title, words FROM (SELECT title, words FROM posts ORDER BY words DESC LIMIT 3) AS top
WHERE words < 1000;
-- {"title":"Pages","words":900}
-- {"title":"Guides","words":400}

SELECT avg(n) AS mean
FROM (SELECT count(*) AS n FROM posts WHERE author IS NOT NULL GROUP BY author) AS per_author;
-- {"mean":1.5}
```

**In `JOIN`.** Join a collection to a query, or a query to a collection:

```sql
SELECT a.name, c.n, c.words FROM authors a
JOIN (SELECT author, count(*) AS n, sum(words) AS words FROM posts GROUP BY author) AS c
  ON c.author = a.id
ORDER BY a.name;
-- {"a.name":"A01","c.n":2,"c.words":2400}
-- {"a.name":"B2","c.n":1,"c.words":400}

SELECT c.team, p.title
FROM (SELECT id, team FROM authors WHERE team = 'core') AS c JOIN posts p ON p.author = c.id
ORDER BY p.title;
-- {"c.team":"core","p.title":"Pages"}
-- {"c.team":"core","p.title":"Trees"}
```

**With `WITH`.** Name a query once and read it like a collection, as often as needed:

```sql
WITH counts AS (SELECT author, count(*) AS n FROM posts GROUP BY author)
SELECT a.name, c.n FROM authors a JOIN counts c ON c.author = a.id ORDER BY a.name;
-- {"a.name":"A01","c.n":2}
-- {"a.name":"B2","c.n":1}

WITH core AS (SELECT id FROM authors WHERE team = 'core'),
     mine AS (SELECT title, author FROM posts WHERE author IN (SELECT id FROM core))
SELECT * FROM mine ORDER BY title;
-- {"title":"Pages","author":"a01"}
-- {"title":"Trees","author":"a01"}

WITH totals AS (SELECT author, sum(words) AS words FROM posts GROUP BY author)
SELECT t.author, t.words FROM totals t WHERE t.words = (SELECT max(words) FROM totals);
-- {"t.author":"a01","t.words":2400}

SELECT title FROM posts
WHERE author IN (WITH core AS (SELECT id FROM authors WHERE team = 'core') SELECT id FROM core)
ORDER BY title;
-- {"title":"Pages"}
-- {"title":"Trees"}
```

The rules:

- **A name is required** for a query in `FROM` or `JOIN` (`AS` is optional). The name is the
  only qualifier: `c.n` or `n`. Without one the statement fails with `DB_ERR_SYNTAX`
  (`a query in FROM needs a name: FROM (SELECT ...) AS name`).
- **Columns.** The fields of the source are the query's columns under their names: the `AS`
  name, or else the expression text. A column selected through a qualifier and given no name
  (`a.id`) keeps that text as its name and is also read by its last part (`id`, `x.id`); when
  several columns end the same way, the first one is read, so give them names. A name the
  query does not return reads `NULL`, as a missing field does. `id` is a column only when the
  query selects it, and `key`, `collection` and `doc` are not columns of a query. `SELECT *`
  over the query returns its columns in its order.

```sql
SELECT x.id, x.name FROM
  (SELECT a.id, a.name FROM authors a JOIN posts p ON p.author = a.id WHERE p.words > 1000) AS x;
-- {"x.id":"a01","x.name":"A01"}

SELECT * FROM
  (SELECT a.id, a.name FROM authors a JOIN posts p ON p.author = a.id WHERE p.words > 1000) AS x;
-- {"a.id":"a01","a.name":"A01"}

SELECT x.author_id, x.post_id FROM
  (SELECT a.id AS author_id, p.id AS post_id
   FROM authors a JOIN posts p ON p.author = a.id WHERE p.words > 1000) AS x;
-- {"x.author_id":"a01","x.post_id":"p4"}

SELECT title, missing, id FROM (SELECT title FROM posts ORDER BY title LIMIT 2) AS p;
-- {"title":"Draft","missing":null,"id":null}
-- {"title":"Guides","missing":null,"id":null}
```

- **Order.** The query's own `ORDER BY` is the order of the statement's rows when the
  statement has no `ORDER BY`, `GROUP BY` or aggregate of its own. `ORDER BY id` over a query
  sorts the values of its `id` column as values.

```sql
SELECT title FROM (SELECT title, words FROM posts ORDER BY words DESC) AS p;
-- {"title":"Trees"}
-- {"title":"Pages"}
-- {"title":"Guides"}
-- {"title":"Draft"}
```

- **`WITH`** names one or more queries, separated by commas, before a `SELECT`. A later one
  may read an earlier one, the statement may read a name several times, and a name hides a
  collection of the same name for that statement. `WITH` may also start a subquery, as in the
  last `WITH` example above. There is no column list (`WITH t(a) AS`: name the columns in the
  query's `SELECT`), no `WITH RECURSIVE` (use a traversal with `DEPTH` for hierarchies), and
  no `WITH` before `UPDATE` or `DELETE`; each fails with `DB_ERR_SYNTAX`.

```sql
WITH authors AS (SELECT id, name FROM authors WHERE team = 'docs')
SELECT name FROM authors;
-- {"name":"B2"}

WITH RECURSIVE t AS (SELECT id FROM posts) SELECT id FROM t;
-- error: DB_ERR_SYNTAX: WITH RECURSIVE is not supported: walk a hierarchy with a traversal, FROM 'collection:id'->edge DEPTH n
```

- **`JOIN (SELECT ...) alias ON a.x = alias.y`** needs an equality between a column of the
  joined query and the rows before it. The rows of a joined query must fit in the memory a
  query may use (`max_query_memory`); a larger one fails with `DB_ERR_LIMIT`
  (`the query in JOIN holds more rows than max_query_memory allows`). Narrow the query with a
  `WHERE` or an aggregate, or join the collection itself.
- **Permissions.** The query is read under the caller's label like any statement: its
  collections need `SELECT`, their row policies apply inside it, and a field the label cannot
  read is not among its columns.

### Rows

A row is a JSON object whose keys are the column names: the `AS` name, or else the expression
text (`p.name`, `COUNT(*)`). `SELECT *` over one source returns the `id` and the record's
top-level fields. Over a join, `SELECT *` returns the `id` and the fields of every source,
each under its source's name (`u.id`, `p.name`), so two sources with a field of the same name
both keep theirs; `u.*, p.*` reads the same. One `alias.*` gives that source's columns under
their bare names:

```sql
PUT users:a02 {"name":"A02","city":"T-001"};        -- {"id":"a02"}
PUT projects:api {"name":"API","owner":"a02"};      -- {"id":"api"}

SELECT * FROM users u JOIN projects p ON p.owner = u.id;
-- {"u.id":"a02","u.city":"T-001","u.name":"A02","p.id":"api","p.name":"API","p.owner":"a02"}

SELECT u.*, p.name FROM users u JOIN projects p ON p.owner = u.id;
-- {"id":"a02","city":"T-001","name":"A02","p.name":"API"}
```

## Expressions

| Category | Syntax |
| --- | --- |
| Comparison | `=`, `!=`, `<`, `<=`, `>`, `>=` |
| Arithmetic | `+`, `-`, `*`, `/`, `%` |
| Logic | `AND`, `OR`, `NOT` |
| Membership | `x IN (a, b, c)`, `x NOT IN (...)`, `x IN (SELECT item FROM ...)`, `x NOT IN (SELECT ...)` |
| Existence | `EXISTS (SELECT ...)`, `NOT EXISTS (SELECT ...)` |
| Value of a query | `(SELECT item FROM ...)` |
| Range | `x BETWEEN a AND b`, `x NOT BETWEEN a AND b` |
| Pattern | `s LIKE 'M-%'`, `s NOT LIKE '%x'`: case-sensitive; `%` matches any run, `_` one character; a `prefix%` pattern is fast with an index on the field |
| Null test | `x IS NULL`, `x IS NOT NULL` |
| Grouping | `( ... )` |

**Comparisons** follow JSON types: numbers compare numerically (`1 = 1.0`), strings bytewise,
`false < true`. A missing field is `NULL`. A comparison with `NULL`, or between values of
different types (`'1' = 1`, `true > 0`), is unknown, as in SQL: `WHERE` keeps only rows where
the condition is true, `NOT` of unknown is unknown, `unknown AND false` is false and
`unknown OR true` is true. So `a != 1` and `NOT (a = 1)` both leave out records where `a` is
missing, null or a string. `a IN (x, y)` means `a = x OR a = y`, and `a NOT IN (x, y)` its
negation: a `NULL` in the list makes `NOT IN` hold for no record.

**Sorting** (`ORDER BY`, `MIN`, `MAX`) orders values of different types by type: `NULL` and
missing first, then `false`, `true`, numbers, strings, arrays, objects. Arrays among
themselves, and objects among themselves, come in a fixed order that is the same in every
query.

**Ids.** A record's `id` has the type its collection gives it: a number in an `ID INTEGER`
collection, text in every other. In an `ID INTEGER` collection `id = 7` and `id = 7.0` are
record 7 and `id = '7'` finds nothing; a text id compares exactly, and no number equals it.
The same holds for `id IN (...)`, for a subquery and for a join on an id, whichever
collection the join starts from. An `id` against a value of the other type is false, not
unknown, so `id != '7'` holds for every record of an `ID INTEGER` collection and `id != 7`
for every record of a collection with text ids. An order comparison (`<`, `>`, `BETWEEN`)
with a value of the other type matches nothing: write `id > 7`, not `id > '7'`.

```sql
CREATE COLLECTION invoices ID INTEGER;                      -- (no rows)
INSERT INTO invoices (id, doc) VALUES (7, {"total":70});    -- {"id":7}
INSERT INTO invoices (id, doc) VALUES (8, {"total":80});    -- {"id":8}
PUT users:m00001 {"name":"M00001"};                         -- {"id":"m00001"}

SELECT id FROM invoices WHERE id = 7;         -- {"id":7}
SELECT id FROM invoices WHERE id = 7.0;       -- {"id":7}
SELECT id FROM invoices WHERE id = '7';       -- (no rows)
SELECT id FROM invoices WHERE id != '7';
-- {"id":7}
-- {"id":8}
SELECT id FROM invoices WHERE id > 7;         -- {"id":8}
SELECT id FROM users WHERE id = 7;            -- (no rows)
SELECT id FROM users WHERE id != 7;           -- {"id":"m00001"}
SELECT id FROM invoices WHERE total != 'x';   -- (no rows)   a field against another type is unknown
```

**Nesting.** An expression may be nested 1,000 levels deep, as in SQLite: each parenthesis,
each `NOT` and each further term of a chain of `AND`, `OR`, `+` or `*` is a level, so a chain
of 1,000 terms is accepted and one of 1,001 is not. A deeper expression fails with
`DB_ERR_SYNTAX` (`the expression is nested too deeply (at most 1000 levels)`); write a long
list of alternatives as `x IN (...)`, which has no such bound.

Nesting also costs stack, so a statement may nest only as deep as the thread that runs it
has room for: the engine allows 8 KB of stack for each level (a parenthesis, a `NOT`, a
function call, a further term of `+`, `*` or `||`; the terms of an `AND` / `OR` chain cost
nothing), 16 KB for each query inside a query, and keeps 64 KB for the rest. A thread with the
usual 8 MB of stack has room for all 1,000 levels, one with 1 MB for 120, one with 512 KB
(a thread a program starts on macOS) for 56, and every thread may nest 16. A deeper
statement fails with `DB_ERR_SYNTAX` (`the statement is nested too deeply for the stack of
the thread that runs it`) instead of running the thread out of stack. Give a thread that
calls the engine at least 256 KB.

**Arithmetic** on two integers is integer arithmetic (`7 / 2` is `3`); with a fraction on
either side it is floating point. Arithmetic on anything that is not a number is `NULL`, and
so is what has no finite result: a division or `%` by zero, and a result outside the range of
a double (`1e308 * 10`). No row ever holds an infinity or a NaN: `SUM` and `AVG` whose result
is not finite are `NULL`, and a parameter bound to NaN or an infinity is `NULL`.

Numbers compare as the numbers they are, whatever their size or type: an integer and a
floating-point number of the same value are equal, and an integer too large for a double to
hold exactly still differs from its neighbours, in a condition, a sort, a join and through an
index alike.

```sql
PUT big:a {"n":9007199254740993};                             -- {"id":"a"}
PUT big:b {"n":9007199254740992.0};                           -- {"id":"b"}
PUT big:c {"n":9007199254740992};                             -- {"id":"c"}

SELECT id FROM big WHERE n = 9007199254740992 ORDER BY id;
-- {"id":"b"}
-- {"id":"c"}
SELECT id FROM big WHERE n > 9007199254740992.0;              -- {"id":"a"}
```

Integer arithmetic never wraps around. When the result of `+`, `-`, `*` or a negation does not
fit 64 bits it is the floating-point result, approximate from there on, as in SQLite. A `SUM`
of integers that passes 64 bits is an error, also as in SQLite (`DB_ERR_INVALID_ARG`,
`integer overflow in SUM`); `AVG` of the same values is a floating-point number.

```sql
PUT m:1 {"n":7,"x":1e308,"big":9223372036854775807};      -- {"id":"1"}
PUT m:2 {"n":2,"x":1e308,"big":1};                        -- {"id":"2"}

SELECT n / 2 AS a, n / 2.0 AS b, n / 0 AS c, n % 0 AS d, n + 'a' AS e, x * 10 AS f
FROM m WHERE id = '1';
-- {"a":3,"b":3.5,"c":null,"d":null,"e":null,"f":null}

SELECT big - 1 AS a, big + 1 AS b, big * 2 AS c FROM m WHERE id = '1';
-- {"a":9223372036854775806,"b":9.223372036854776e+18,"c":1.8446744073709552e+19}

SELECT sum(n) AS n, sum(x) AS x, avg(x) AS mean FROM m;
-- {"n":9,"x":null,"mean":null}

SELECT sum(big) AS total FROM m;
-- error: DB_ERR_INVALID_ARG: integer overflow in SUM

SELECT avg(big) AS mean, max(big) AS largest FROM m;
-- {"mean":4.611686018427388e+18,"largest":9223372036854775807}
```

**Equal values.** `GROUP BY` and `DISTINCT` put equal values in one group (`1` and `1.0`
together, `0` and `-0.0`; `NULL` and missing together), and arrays or objects with the same
JSON text (`[1]` and `[1.0]`).

### Subqueries

A subquery is a `SELECT` in parentheses inside an expression, in one of three forms:

| Form | Result |
| --- | --- |
| `x [NOT] IN (SELECT item FROM ...)` | whether `x` is among the values the query returns |
| `[NOT] EXISTS (SELECT ...)` | whether the query returns a row |
| `(SELECT item FROM ...)` | the query's one value |

The subquery is any `SELECT` (its own `WHERE`, joins, `LIMIT`, further subqueries, a `WITH`).
The `IN` and value forms select exactly one item; `EXISTS` takes any select list. A subquery
can stand wherever an expression can: `WHERE`, the select list, `HAVING`, `ORDER BY`,
`UPDATE ... SET`, the `WHERE` of an `UPDATE` or `DELETE`, and the policy of a `GRANT`. As a
source in `FROM` or `JOIN` a query follows [Queries as sources](#queries-as-sources).
`CHECK` and `DEFAULT` expressions refuse a subquery.

A subquery needs no index, whichever fields it compares. The examples use these records:

```sql
PUT authors:a01 {"name":"A01","team":"core"};                              -- {"id":"a01"}
PUT authors:b2 {"name":"B2","team":"docs"};                                -- {"id":"b2"}
PUT authors:c1 {"name":"C1","team":"core"};                                -- {"id":"c1"}
PUT tags:t1 {"name":"storage"};                                            -- {"id":"t1"}
PUT tags:t2 {"name":"howto"};                                              -- {"id":"t2"}
PUT posts:p1 {"title":"Pages","author":"a01","tags":["t1","t2"],"words":900};  -- {"id":"p1"}
PUT posts:p2 {"title":"Guides","author":"b2","tags":["t2"],"words":400};   -- {"id":"p2"}
PUT posts:p3 {"title":"Draft","words":120};                                -- {"id":"p3"}
```

**`IN` and `NOT IN`**: is the value among the query's values?

```sql
SELECT id, title FROM posts WHERE author IN (SELECT id FROM authors WHERE team = 'core');
-- {"id":"p1","title":"Pages"}

SELECT id FROM posts WHERE author NOT IN (SELECT id FROM authors WHERE team = 'core');
-- {"id":"p2"}

SELECT id, name FROM authors WHERE id IN (SELECT author FROM posts WHERE words > 300)
ORDER BY name;
-- {"id":"a01","name":"A01"}
-- {"id":"b2","name":"B2"}

SELECT id FROM posts WHERE tags IN (SELECT id FROM tags WHERE name = 'storage');
-- {"id":"p1"}

SELECT id FROM posts WHERE author IN (SELECT id, name FROM authors);
-- error: DB_ERR_SYNTAX: a subquery after IN selects exactly one column
```

**`EXISTS` and `NOT EXISTS`**: does the query return a row?

```sql
SELECT id FROM tags WHERE EXISTS (SELECT id FROM posts WHERE author = 'b2');
-- {"id":"t1"}
-- {"id":"t2"}

SELECT id FROM tags WHERE NOT EXISTS (SELECT id FROM posts WHERE author = 'b2');
-- (no rows)

SELECT id FROM tags WHERE EXISTS (SELECT count(*) FROM posts WHERE author = 'nobody');
-- {"id":"t1"}
-- {"id":"t2"}
```

**A subquery as a value**: one item, at most one row.

```sql
SELECT id, title FROM posts WHERE author = (SELECT id FROM authors WHERE name = 'A01');
-- {"id":"p1","title":"Pages"}

SELECT title, words FROM posts WHERE words > (SELECT avg(words) FROM posts);
-- {"title":"Pages","words":900}

SELECT title, (SELECT count(*) FROM posts) AS total FROM posts WHERE id = 'p1';
-- {"title":"Pages","total":3}

SELECT team, count(*) AS n FROM authors GROUP BY team
HAVING count(*) > (SELECT count(*) FROM tags) - 1;
-- {"team":"core","n":2}

SELECT id FROM posts WHERE author = (SELECT id FROM authors WHERE name = 'Nobody');
-- (no rows)

SELECT id FROM posts WHERE author = (SELECT id FROM authors);
-- error: DB_ERR_INVALID_ARG: a subquery used as a value returned more than one row

SELECT id FROM posts WHERE author = (SELECT id FROM authors ORDER BY name LIMIT 1);
-- {"id":"p1"}
```

The rules:

- **On its own or per row.** A subquery that names nothing of the statement around it has one
  answer for the whole statement, as in every example above. One that names the outer row is
  answered for each outer row: [Reading the outer row](#reading-the-outer-row).
- **Unknown, as with a list.** A `NULL` or missing value on the left is unknown, so `p3` above
  is in neither the `IN` nor the `NOT IN` result. A `NULL` among the subquery's values makes
  `NOT IN` hold for no record.
- **A subquery that returns no row** holds nothing, a `NULL` included, as in SQLite:
  `x IN (SELECT ...)` is then false and `x NOT IN (SELECT ...)` true for every record,
  whatever `x` is.

```sql
SELECT id FROM posts WHERE author NOT IN (SELECT id FROM authors WHERE team = 'nobody')
ORDER BY id;
-- {"id":"p1"}
-- {"id":"p2"}
-- {"id":"p3"}
```

- **Arrays.** An array on the left holds when any of its elements is among the values (`tags`
  above); an array among the subquery's values contributes its elements.
- **Ids.** When the subquery selects its collection's `id`, the left side is compared as an id
  of that collection: in an `ID INTEGER` collection `7` names record 7 and `'7'` names none, and
  a value of the other type is not among the ids (`7 NOT IN (SELECT id FROM authors)` is
  true when `authors` has text ids). `id` on the left is read in its own collection's id kind and is never unknown.
  When the subquery's source is itself a query (`SELECT id FROM (SELECT ...) AS q`), its `id`
  is an ordinary column: values are compared as they are, and one of another type is unknown
  (`7 NOT IN (SELECT id FROM (SELECT * FROM authors) AS q)` holds for no row).
- **`EXISTS`** is true or false, never unknown. A subquery that counts
  (`EXISTS (SELECT count(*) FROM c)`) always returns a row, so it is true.
- **A value subquery** gives `NULL` when its query returns no row, so a comparison with it is
  unknown and matches nothing (`'Nobody'` above). More than one row is an error; add `LIMIT 1`
  with an `ORDER BY`, or an aggregate, when the query can return several.
- **Permissions.** A subquery in a statement is read under the caller's label: its collections
  need `SELECT` and their row policies apply. A subquery in a policy is read differently:
  see [Permissions](#permissions).

#### Reading the outer row

A subquery may name the row of the statement around it (a correlated subquery). It is then
answered for each outer row, and the three forms mean what they mean above. With the same
records:

```sql
SELECT id FROM authors a
WHERE EXISTS (SELECT 1 FROM posts p WHERE p.author = a.id AND p.title = 'Pages');
-- {"id":"a01"}

SELECT id, name FROM authors a WHERE NOT EXISTS (SELECT 1 FROM posts p WHERE p.author = a.id);
-- {"id":"c1","name":"C1"}

SELECT id FROM posts p WHERE NOT EXISTS (SELECT 1 FROM authors a WHERE a.id = p.author);
-- {"id":"p3"}

SELECT a.name, (SELECT count(*) FROM posts p WHERE p.author = a.id) AS posts
FROM authors a ORDER BY a.name;
-- {"a.name":"A01","posts":1}
-- {"a.name":"B2","posts":1}
-- {"a.name":"C1","posts":0}

SELECT a.name, (SELECT max(words) FROM posts p WHERE p.author = a.id) AS longest
FROM authors a ORDER BY a.name;
-- {"a.name":"A01","longest":900}
-- {"a.name":"B2","longest":400}
-- {"a.name":"C1","longest":null}

SELECT id, title FROM posts p WHERE p.title > (SELECT name FROM authors a WHERE a.id = p.author);
-- {"id":"p1","title":"Pages"}
-- {"id":"p2","title":"Guides"}

SELECT id FROM authors a WHERE 't1' IN (SELECT tags FROM posts p WHERE p.author = a.id);
-- {"id":"a01"}

SELECT id FROM posts p WHERE p.author IN (SELECT id FROM authors a WHERE a.name < p.title);
-- {"id":"p1"}
-- {"id":"p2"}
```

`NOT EXISTS` asks for records with no related record (`c1` has no post, `p3` has no author),
as a `LEFT JOIN` with `WHERE b.id IS NULL` does. `p3` is missing from the
sixth result because its subquery returns no row, so the comparison is with `NULL`.

- **Naming the outer row.** Write the outer source's name and a field: its alias, or the
  collection's name when it has none. A name without a qualifier always belongs to the
  subquery's own source, and so does a qualified name whose first part is one of the subquery's
  own sources, so give the two sides different names:

```sql
SELECT id FROM authors
WHERE EXISTS (SELECT 1 FROM posts p WHERE p.author = authors.id AND p.title = 'Guides');
-- {"id":"b2"}

SELECT id FROM authors a WHERE EXISTS (SELECT 1 FROM posts WHERE author = a.id AND title = 'Guides');
-- {"id":"b2"}

SELECT id FROM authors a WHERE EXISTS (SELECT 1 FROM posts a WHERE a.author = a.id);
-- (no rows)
```

  In the last one the inner `a` hides the outer one: `a.id` is the post's id. A subquery inside
  a subquery can read the row of any statement around it; the nearest source of a name wins.
- **Where.** In the subquery's select list, join conditions, `WHERE`, `GROUP BY`, `HAVING`
  and `ORDER BY`, and inside a query written as its source
  (`EXISTS (SELECT 1 FROM (SELECT author FROM posts p WHERE p.author = a.id) AS x)`). Not in
  `LIMIT` / `OFFSET`, which take a number or a parameter, and not as the start of a traversal,
  which is an address or a parameter. A `WITH` query does not see the outer row, and neither
  does a query that is a source of the statement itself (`FROM a JOIN (SELECT ...) AS x`): a
  name of the outer row reads `NULL` there.
- **`UPDATE` and `DELETE`** name their row by the collection. An `UPDATE` reads the collection
  as the statement has changed it so far:

```sql
UPDATE authors SET posts = (SELECT count(*) FROM posts p WHERE p.author = authors.id);
-- {"affected":3}

SELECT id, posts FROM authors ORDER BY name;
-- {"id":"a01","posts":1}
-- {"id":"b2","posts":1}
-- {"id":"c1","posts":0}

DELETE FROM authors WHERE NOT EXISTS (SELECT 1 FROM posts p WHERE p.author = authors.id);
-- {"affected":1}

SELECT id FROM authors ORDER BY name;
-- {"id":"a01"}
-- {"id":"b2"}
```

- **Policies** name the record they judge by its collection:
  `GRANT SELECT ON posts TO reader WHERE EXISTS (SELECT 1 FROM authors a WHERE a.id = posts.author AND a.team = 'core')`.
  [Permissions](permissions.md#policies-with-subqueries) has the guide.
- **Large collections.** A subquery tied to the outer row by an equality (`p.author = a.id`)
  stays fast without an index while the inner field's values fit a quarter of the memory a
  query may use (`max_query_memory`); past that it reads the inner collection once per outer
  row. For a larger one, create an index on the inner field
  (`CREATE INDEX posts_author ON posts(author)`) or declare it as a
  [reference](#references).

### Scalar functions

| Function | Result |
| --- | --- |
| `lower(s)`, `upper(s)` | case-changed string |
| `trim(s)`, `ltrim(s)`, `rtrim(s)` | the string without the spaces at both ends, at its start, at its end (`trim('  A01 ')` is `'A01'`); with a second argument, without any of that argument's characters there (`trim('--A01-', '-')` is `'A01'`, `rtrim('a.txt', 'tx.')` is `'a'`). Only the space character is a space: a tab or a line break stays unless named. `NULL` for anything that is not a string |
| `substr(s, start[, length])`, `substring(...)` | part of a string, counted in characters from 1: `substr('database', 5)` is `'base'`, `substr('database', 1, 4)` is `'data'`. A negative `start` counts from the end (`substr('database', -4)` is `'base'`), a negative `length` takes the characters before `start` (`substr('database', 5, -2)` is `'ta'`). `NULL` when `s` is not a string or a number is not whole |
| `replace(s, from, to)` | the string with every `from` replaced by `to` (`replace('a-b-c', '-', '+')` is `'a+b+c'`); an empty `from` changes nothing |
| `a \|\| b`, `concat(a, b, ...)`, `concat_ws(sep, a, b, ...)` | the values as one string; a number joins as it is written (`'n' \|\| 5` is `'n5'`). `\|\|` is `NULL` when either side is, `concat` leaves a `NULL` out, `concat_ws` puts `sep` between what is there (`concat_ws('-', 'a', NULL, 'b')` is `'a-b'`) |
| `abs(x)`, `sign(x)`, `round(x[, digits])`, `ceil(x)` (`ceiling`), `floor(x)`, `trunc(x)` | `round` rounds halves away from zero (`round(2.5)` is 3, `round(3.14159, 2)` is 3.14); `ceil`, `floor` and `trunc` give a whole number |
| `sqrt(x)`, `pow(x, y)` (`power`), `exp(x)`, `ln(x)`, `log10(x)`, `log2(x)`, `log(x)`, `log(base, x)`, `mod(x, y)`, `pi()` | as in SQLite (`log(x)` is base 10); `NULL` where there is no answer (`sqrt(-1)`, `ln(0)`, `mod(1, 0)`) and for anything that is not a number |
| `date(t, modifier...)`, `time(...)`, `datetime(...)` | `'2026-03-09'`, `'14:05:07'`, `'2026-03-09 14:05:07'`, in UTC. `t` is text (`'2026-03-09'`, `'2026-03-09 14:05'`, `'2026-03-09T14:05:07.250Z'`, with `+02:00` at its end, or `'now'`, the statement's time; no `t` is `'now'`) or a number of seconds since 1970. Modifiers apply in order: `'+7 days'`, `'-1 month'`, `'+1.5 hours'` (seconds, minutes, hours, days, months, years), `'start of day'`, `'start of month'`, `'start of year'`. `date('2026-01-31', '+1 month')` is `'2026-03-03'`, as in SQLite. `NULL` for what is no date or no modifier |
| `unixepoch(t, modifier...)` | the moment as seconds since 1970 |
| `strftime(format, t, modifier...)` | the moment written by `format`: `%Y %m %d %H %M %S`, `%f` (seconds with milliseconds), `%j` (day of the year), `%w` (weekday, 0 is Sunday), `%u` (1 is Monday), `%s` (seconds since 1970), `%e`, `%F` (`%Y-%m-%d`), `%T` (`%H:%M:%S`), `%R` (`%H:%M`), `%%` |
| `encrypt(x)`, `decrypt(x)` | any value as encrypted text, and the value back with its type, under the key the database was opened with (see [encryption](encryption.md)). `encrypt` leaves `NULL` and an encrypted value as they are; `decrypt` leaves a value that is not encrypted as it is |
| `instr(s, part)` | where `part` first occurs in `s`, counted in characters from 1; 0 when it does not (`instr('database', 'base')` is 5) |
| `length(x)` | characters of a string (`length('héllo')` is 5), elements of an array, keys of an object; `NULL` for anything else |
| `coalesce(a, b, ...)` | the first non-null argument |
| `any(array, 'op', value)` | true when any element satisfies `op`: `=`, `!=`, `<`, `<=`, `>`, `>=`, `like`, `not like`. `WHERE any(tags, '=', 'go')` |
| `match(field, 'query')` | full-text match. Terms are ANDed, `"a phrase"` must be adjacent, `prefix*` matches a prefix, `-term` excludes. See [search](search.md) |
| `rank()` | relevance score of the current row for `match()` (0 when the row did not come from a text search) |
| `similar(field, 'text')` | similarity from 0 to 1; `similar(f, 'x') > c` is fast with a trigram index |
| `distance(field, vector[, probes])` | vector distance (smaller is closer); `ORDER BY distance(...) LIMIT k` is a nearest-neighbour search |

### Aggregates

`COUNT(*)`, `COUNT(expr)` (non-null values), `SUM`, `MIN`, `MAX`, `AVG`. Usable in the item
list and in `HAVING`; `MIN`/`MAX` of no rows is `NULL`.

### Window functions

`function(...) OVER ([PARTITION BY expr, ...] [ORDER BY expr [ASC | DESC], ...])` in the
item list gives every row a value worked out over the rows around it. The rows are those the
statement's `WHERE` leaves; `PARTITION BY` splits them into groups that are worked out
separately, `ORDER BY` puts the rows of a group in order. The statement's own `ORDER BY`,
`DISTINCT` and `LIMIT` apply afterwards, and a window's alias can be used in the statement's
`ORDER BY`.

| Function | Result |
| --- | --- |
| `row_number()` | the row's place in its partition, from 1; rows that sort equal are numbered in the order the statement read them |
| `rank()` | the place of the first row that sorts equal to this one, so ties share a number and the next one is skipped |
| `dense_rank()` | as `rank()`, without skipping |
| `lag(expr[, n[, default]])` | `expr` of the row `n` rows (1 unless given) before this one in its partition; `default`, or `NULL`, where there is none |
| `lead(expr[, n[, default]])` | the same for the row `n` rows after |
| `COUNT(*)`, `COUNT(expr)`, `SUM`, `AVG`, `MIN`, `MAX` | with an `ORDER BY`: over the rows of the partition up to this one and the rows that sort equal to it (a running total); without: over the whole partition |

```sql
CREATE COLLECTION sales ID INTEGER;
PUT sales:1 {"region":"north","rep":"A02","amount":120};   -- {"id":1}
PUT sales:2 {"region":"north","rep":"B01","amount":300};   -- {"id":2}
PUT sales:3 {"region":"north","rep":"C1","amount":300};    -- {"id":3}
PUT sales:4 {"region":"south","rep":"D01","amount":80};    -- {"id":4}
PUT sales:5 {"region":"south","rep":"E02","amount":210};   -- {"id":5}

SELECT rep, amount, row_number() OVER (PARTITION BY region ORDER BY amount DESC) AS place,
       rank() OVER (PARTITION BY region ORDER BY amount DESC) AS rank FROM sales ORDER BY id;
-- {"rep":"A02","amount":120,"place":3,"rank":3}
-- {"rep":"B01","amount":300,"place":1,"rank":1}
-- {"rep":"C1","amount":300,"place":2,"rank":1}
-- {"rep":"D01","amount":80,"place":2,"rank":2}
-- {"rep":"E02","amount":210,"place":1,"rank":1}

SELECT id, amount, SUM(amount) OVER (ORDER BY id) AS running, lag(amount) OVER (ORDER BY id) AS before FROM sales ORDER BY id;
-- {"id":1,"amount":120,"running":120,"before":null}
-- {"id":2,"amount":300,"running":420,"before":120}
-- {"id":3,"amount":300,"running":720,"before":300}
-- {"id":4,"amount":80,"running":800,"before":300}
-- {"id":5,"amount":210,"running":1010,"before":80}

SELECT rep, amount, SUM(amount) OVER (PARTITION BY region) AS region_total, COUNT(*) OVER () AS all_rows FROM sales ORDER BY id;
-- {"rep":"A02","amount":120,"region_total":720,"all_rows":5}
-- {"rep":"B01","amount":300,"region_total":720,"all_rows":5}
-- {"rep":"C1","amount":300,"region_total":720,"all_rows":5}
-- {"rep":"D01","amount":80,"region_total":290,"all_rows":5}
-- {"rep":"E02","amount":210,"region_total":290,"all_rows":5}
```

A window function stands in the item list only. To filter on one, as in "the best of every
group", put the query in `FROM`:

```sql
SELECT rep, amount FROM (SELECT rep, amount, row_number() OVER (PARTITION BY region ORDER BY amount DESC, id) AS place FROM sales) AS x
WHERE place = 1 ORDER BY rep;
-- {"rep":"B01","amount":300}
-- {"rep":"E02","amount":210}
```

Refused with `DB_ERR_SYNTAX`: a window function in `WHERE`, `ON`, `GROUP BY`, `HAVING` or
`ORDER BY`, or inside another; one beside `GROUP BY` or an aggregate of the same statement
(group in a query in `FROM` and put the window functions over its rows); frames
(`ROWS` / `RANGE` / `GROUPS BETWEEN ...`) and named windows. `row_number`, `dense_rank`,
`lag` and `lead` are functions only before a parenthesis, so fields of those names still
work; `rank()` without `OVER` is the text search's score. The rows a window is over are held
in memory: more than `max_query_memory` allows is `DB_ERR_LIMIT`.

```sql
SELECT region, SUM(amount) OVER (ORDER BY region) AS t FROM sales GROUP BY region;
-- error: DB_ERR_SYNTAX: window functions beside GROUP BY or an aggregate: write the grouped query in FROM and the window functions over its rows

SELECT SUM(amount) OVER (ORDER BY id ROWS BETWEEN 1 PRECEDING AND CURRENT ROW) AS t FROM sales;
-- error: DB_ERR_SYNTAX: a window is OVER ([PARTITION BY ...] [ORDER BY ...]): frames (ROWS, RANGE, GROUPS) and named windows are not supported
```

## Relationships

### LINK a ->type-> b [{json}]

Creates an edge of `type` from record `a` to record `b` (addresses, or parameters holding
addresses), optionally with a document attached to the edge. Both records must exist:
`DB_ERR_NOT_FOUND` (`source record not found`, `target record not found`) otherwise.
Idempotent for the same triple. No rows.

### UNLINK a ->type-> b

Removes that edge; `DB_ERR_NOT_FOUND` when there is none. No rows.

Traverse a relationship forward with `a->type` or backward with `b<-type`.
Deleting either record removes the edge. See [relationships](relationships.md).

## Transactions

A statement inside an explicit transaction either applies completely or not at all: a
multi-row `UPDATE` or `DELETE FROM` that fails on its hundredth row, or a schema statement
that existing data breaks, changes nothing, and the transaction may go on and commit what
succeeded. A write of one record is checked in full before it is stored (the id, the declared
fields, uniqueness, every reference, the shape of a vector), so a refused write changes
nothing either. After a statement fails with `DB_ERR_IO`, `DB_ERR_NOMEM` or `DB_ERR_LIMIT`
inside a transaction, `COMMIT` may fail with `DB_ERR_TX_STATE`; `ROLLBACK` is then the way
out.

| Statement | Effect |
| --- | --- |
| `BEGIN;` | start a write transaction on this handle; later statements run inside it |
| `BEGIN READ;` | start a read transaction: a stable snapshot; writes are refused with `DB_ERR_READONLY` |
| `COMMIT;` | make the writes durable and visible |
| `ROLLBACK;` | discard the writes (and any INTEGER ids generated inside) |

A statement outside `BEGIN` is its own transaction. A write statement that returns a row
(`PUT`, `INSERT`, `UPDATE`, `DELETE FROM`) commits before the row is returned. A failed
statement inside an open transaction leaves the transaction open; roll it back or keep going.

```sql
PUT authors:a01 {"name":"A01"};                         -- {"id":"a01"}
BEGIN;                                                  -- (no rows)
PUT authors:b2 {"name":"B2"};                           -- {"id":"b2"}
INSERT INTO authors (id, doc) VALUES ('a01', {});
-- error: DB_ERR_EXISTS: record authors:a01 exists already
PUT authors:c1 {"name":"C1"};                           -- {"id":"c1"}
COMMIT;                                                 -- (no rows)
SELECT count(*) AS n FROM authors;                      -- {"n":3}
```

## Schema

### CREATE COLLECTION name [ID UUID | ID INTEGER [START n] | ID STRING] [STRICT] [(fields)]

For **auto-increment**, choose `ID INTEGER` or `ID INTEGER START n` and omit
the id when inserting. See [generated ids and unique constraints](query-cookbook.md#auto-increment-and-unique-constraints).

In field declarations `INT` means `INTEGER`, `FLOAT` and `REAL` mean `NUMBER`,
`STRING` means `TEXT`, `BOOLEAN` means `BOOL` and `JSON` means `OBJECT`.

Creates an empty collection with an id kind (default `ID UUID`). Collections are also created
implicitly, with `ID UUID`, by the first write into them or the first index on them. The kind is fixed: `CREATE COLLECTION`
on an existing name fails with `DB_ERR_EXISTS`. See [record ids](record-ids.md).

A collection may declare fields. Without declarations it holds any JSON; with them every
write is checked before anything is stored. [Schemas and constraints](schemas.md) is the guide;
the rules are summarised here:

```sql
CREATE COLLECTION users ID INTEGER STRICT (
  name    TEXT NOT NULL,
  age     INTEGER CHECK (age >= 0) DEFAULT 0,
  email   TEXT UNIQUE,
  address OBJECT,
  address.zip TEXT,
  tags    ARRAY,
  joined  TEXT DEFAULT NOW()
);
```

- A field is a dot path and a type: `TEXT`, `INTEGER` (a whole number within ±2^53-1; `2.0`
  counts), `NUMBER`, `BOOL`, `OBJECT`, `ARRAY` or `ANY`. Declaring `address.zip` makes
  `address` an object; a declared ancestor must be `OBJECT` or `ANY`. Documents of a
  collection with declarations are JSON objects.
- `NOT NULL`: the field must be present and not null. Without it a null and an absent field
  are both allowed and never a `UNIQUE` collision.
- `DEFAULT expr` fills the field when an `INSERT`, `PUT` or full replacement leaves it out. An
  `UPDATE` never adds it back. An explicit `null` is not replaced: it is kept, or refused under
  `NOT NULL`. The expression may use literals, arithmetic and `NOW()` (or `@now`), not fields,
  parameters or subqueries; every record one statement writes gets the same time.
- `CHECK (expr)` must be true for the value the field holds; it is not evaluated when the field
  is absent or null (`NOT NULL` is the rule for presence). It may read other fields of the same
  document and use the scalar functions; not parameters, `@principal`, aggregates, search or
  subqueries. Comparisons with a null are false, so a check that reads another optional field
  fails when that field is missing.
- `UNIQUE` creates a unique index named `<collection>_<path>_key` (dots as `_`) that the field
  owns: `DROP INDEX` refuses it (`DB_ERR_SCHEMA`), `ALTER FIELD ... DROP UNIQUE` removes it. Nulls never collide.
- `STRICT` (before or after the field list): a document may hold only declared fields, checked
  recursively inside objects that declarations reach into; a field declared `OBJECT` or `ANY`
  holds anything.
- `REF collection` and `REF collection[]` (see below) hold the id of a record in that
  collection, or an array of them.

A rejected document fails with `DB_ERR_CONSTRAINT` and a message naming the collection, the
field and the rule (`constraint: users.age must be INTEGER`); a duplicate of a `UNIQUE` field is
`DB_ERR_CONFLICT`, like any unique index. A refused `CREATE COLLECTION` leaves nothing behind.

#### References

`path REF collection [NOT NULL] [ON DELETE RESTRICT | CASCADE | SET NULL | REMOVE]` declares a
field that holds the id of a record of `collection`; `REF collection[]` one that holds an
array of ids. [Schemas and constraints](schemas.md#references) is the guide, with an example
of every rule below.

```sql
CREATE COLLECTION authors ID INTEGER (name TEXT);     -- (no rows)
CREATE COLLECTION tags ID STRING;                     -- (no rows)
CREATE COLLECTION posts ID INTEGER (
  title   TEXT,
  author  REF authors NOT NULL ON DELETE CASCADE,
  editors REF authors[] ON DELETE REMOVE,
  parent  REF posts ON DELETE SET NULL,
  tag     REF tags                        -- ON DELETE RESTRICT, the default
);
-- (no rows)
INSERT INTO authors (doc) VALUES ({"name":"A01"});                        -- {"id":1}
PUT tags:howto {"label":"How-to"};                                        -- {"id":"howto"}
INSERT INTO posts (doc) VALUES ({"title":"Hello","author":1,"tag":"howto"});   -- {"id":1}

INSERT INTO posts (doc) VALUES ({"title":"Bad","author":9});
-- error: DB_ERR_CONSTRAINT: constraint: posts.author references authors:9, which does not exist
DELETE tags:howto;
-- error: DB_ERR_CONSTRAINT: constraint: tags record howto is referenced by posts:1 (tag)
DELETE authors:1;                         -- (no rows)   the post goes with its author
SELECT count(*) AS n FROM posts;          -- {"n":0}
```

- **The value** is the bare id of the target, as its `id` column shows it: a number for an
  `ID INTEGER` target, a string otherwise. Nulls in an array reference are ignored. The
  target collection must exist when the field is declared.
- **Writes.** A write that names a record that does not exist, or holds a value that cannot
  be an id of the target, fails with `DB_ERR_CONSTRAINT` and changes nothing. A record may
  name itself, also in the write that creates it.
- **Deletes.** When a referenced record is deleted, `ON DELETE` decides for each record that
  names it:

| action | effect on the referencing record |
| --- | --- |
| `RESTRICT` (default) | the delete fails with `DB_ERR_CONSTRAINT`: `constraint: tags record howto is referenced by posts:1 (tag)` |
| `CASCADE` | it is deleted too, and its own references are treated the same way |
| `SET NULL` | the field is removed (a single reference that is not `NOT NULL`) |
| `REMOVE` | the id is taken out of the array (an array reference) |

- **A delete is held back only by a record that stays.** A `RESTRICT` reference from a record
  that the same delete removes (the record itself, one its cascades reach, another record
  matched by the same `DELETE FROM`) never refuses it, so cycles and self-references delete
  as a whole. A delete that is refused changes nothing.
- **Bounds.** One delete cascades at most 64 levels deep and over at most a million records;
  past either it fails with `DB_ERR_LIMIT` and changes nothing.
- **Schema changes.** `ADD FIELD ... REF` checks the ids existing records hold; `DROP FIELD`
  ends the reference and leaves the stored values; a collection cannot be dropped while a
  field of another collection references it.
- **Queries.** A reference field needs no index: conditions, joins and subqueries on it are
  answered quickly without `CREATE INDEX`.
- References are their own kind of relationship: `LINK`/`UNLINK` and traversals do not see
  them.

### ALTER COLLECTION name

```sql
ALTER COLLECTION users ADD FIELD nick TEXT [NOT NULL] [UNIQUE] [DEFAULT expr] [CHECK (expr)];
ALTER COLLECTION users ADD FIELD team REF teams [NOT NULL] [ON DELETE action];
ALTER COLLECTION users DROP FIELD nick;
ALTER COLLECTION users ALTER FIELD age SET NOT NULL | DROP NOT NULL
                                      | SET DEFAULT expr | DROP DEFAULT
                                      | SET CHECK (expr) | DROP CHECK
                                      | SET UNIQUE | DROP UNIQUE;
ALTER COLLECTION users SET STRICT | DROP STRICT;
```

A rule that gets stricter is checked against every existing record first, and the statement
fails naming the first record that breaks it (`... (record users:7)`); nothing changes then.
`ADD FIELD ... NOT NULL` on a collection with records needs a `DEFAULT`, which is written into
every record that lacks the field (computed once). `DROP FIELD` drops the declaration and the
field's unique index, not the stored values. To change a reference's target or its
`ON DELETE`, drop the field and add it again. Inside a transaction a failed `ALTER` leaves no
trace and the transaction goes on.

### SHOW COLLECTION name

One row with a `definition` column: the collection's id kind, strictness, fields and indexes.

```sql
CREATE COLLECTION teams ID STRING (name TEXT NOT NULL);       -- (no rows)
CREATE COLLECTION members ID INTEGER (
  email TEXT UNIQUE,
  team  REF teams ON DELETE CASCADE
);
-- (no rows)
SHOW COLLECTION members;
-- {"definition":{"fields":[{"notNull":false,"path":"email","type":"TEXT","unique":true},{"notNull":false,"path":"team","ref":{"array":false,"onDelete":"cascade","target":"teams"},"type":"REF","unique":false}],"id":{"kind":"integer","start":1},"indexes":[{"constraint":true,"fields":["email"],"kind":"btree","name":"members_email_key","unique":true}],"name":"members","strict":false}}
```

### DROP COLLECTION name

Deletes every record (with their edges), its indexes and its counter. Refused with
`DB_ERR_CONSTRAINT` while a field of another collection references it
(`constraint: teams is referenced by members.team; drop that field first`); references between
its own records, whatever their `ON DELETE`, go with them.

### CREATE [UNIQUE] INDEX name ON collection(path, ...)

An index over one or more paths. It covers the records already stored and every later write.
An index changes how fast a query is answered, not what it returns (long strings excepted,
below): records whose indexed field is absent, null, an array or an object are found through
it like any other, and
`ORDER BY` puts absent and null values first with or without it. An index makes these fast on
its fields: equality and range conditions, `prefix%` patterns, `ORDER BY` on the leading
fields, `COUNT(*)` with such conditions, `GROUP BY` and `DISTINCT` on the leading fields when
the statement reads nothing else of a record (`SELECT status, COUNT(*) FROM tasks GROUP BY
status`, `SELECT DISTINCT status FROM tasks`), and joins and subqueries on a large collection.
`UNIQUE` makes a duplicate write fail with `DB_ERR_CONFLICT`; it applies to records whose
indexed fields all hold a single value, so any number of records with an absent, null, array
or object value coexist.

An index holds the first 1,024 bytes of a string or bytes value. Longer values are answered
the same with the index as without it; the index only narrows the search to the records that
share those bytes, so a field whose values often agree that far gains little from one. The values
one record has in the fields of one index, each counted up to 1,024 bytes, must fit a third of
a page together (about 1,300 bytes at the default page size); a write with longer ones fails
with `DB_ERR_INVALID_ARG`
(`index users_ab: the values of its fields are too long together for an index entry (1413 bytes, at most 1325)`),
so a one-field index takes values of any length.

### CREATE [UNIQUE] INDEX name ON collection(path, ...) WHERE condition

A partial index: it holds only the records its condition is true of, so it is as small as
that part of the collection and a write to any other record does not touch it. The condition
is up to 16 comparisons of a field with constants, joined by `AND`: `=`, `!=`, `<`, `<=`, `>`,
`>=`, `IN (...)`, `BETWEEN`, `IS NULL`, `IS NOT NULL`, the constants numbers, text, `true` or
`false`. Anything else (`OR`, a function, a comparison of two fields, `id`) is refused with
`DB_ERR_INVALID_ARG`. A record enters and leaves the index as its fields change.

A query is answered through a partial index only when its own `WHERE` shows that every row it
can return is in the index: each comparison of the index's condition must follow from
comparisons the query makes **with constants written in the statement** (`done = false` for
`done = false`, `level >= 5` for `level > 0`, `kind = 'a'` for `kind IN ('a', 'b')`), joined
to the rest by `AND`. A bound parameter never selects a partial index, whatever value it
holds: a prepared statement keeps one plan for all its runs, so write the comparison that
names the index's part as a constant and bind the rest (`WHERE done = false AND due < ?`). In
a statement with joins, the field is written with its source's name (`t.done = false`).
Where no partial index applies the query is answered as if there were none; an index never
changes what a query returns.

`UNIQUE` holds among the records in the index: two open tasks may not share a title, any
number of closed ones may.

```sql
CREATE COLLECTION tasks ID INTEGER;                                  -- (no rows)
INSERT INTO tasks (title, done, due) VALUES ('ship', false, 5);      -- {"id":1}
INSERT INTO tasks (title, done, due) VALUES ('rest', true, 9);       -- {"id":2}
INSERT INTO tasks (title, done, due) VALUES ('test', false, 2);      -- {"id":3}
CREATE INDEX tasks_open ON tasks(due) WHERE done = false;            -- (no rows)

SELECT title FROM tasks WHERE done = false AND due < 4;
-- {"title":"test"}
EXPLAIN SELECT title FROM tasks WHERE done = false AND due < 4;
-- {"depth":0,"operator":"Project","detail":"title","est_rows":1}
-- {"depth":1,"operator":"Filter","detail":"due < 4","est_rows":1}
-- {"depth":2,"operator":"IndexScan","detail":"tasks_open (due < 4; partial)","est_rows":1}
EXPLAIN SELECT title FROM tasks WHERE due < 4;
-- {"depth":0,"operator":"Project","detail":"title","est_rows":1}
-- {"depth":1,"operator":"Filter","detail":"due < 4","est_rows":1}
-- {"depth":2,"operator":"CollectionScan","detail":"tasks","est_rows":3}
SELECT COUNT(*) AS n FROM tasks WHERE done = false;                  -- {"n":2}
EXPLAIN SELECT COUNT(*) AS n FROM tasks WHERE done = false;
-- {"depth":0,"operator":"Project","detail":"n","est_rows":1}
-- {"depth":1,"operator":"HashAggregate","detail":"COUNT(*)","est_rows":1}
-- {"depth":2,"operator":"IndexScan","detail":"tasks_open (partial) (count from index)","est_rows":1}

CREATE UNIQUE INDEX tasks_open_title ON tasks(title) WHERE done = false;   -- (no rows)
INSERT INTO tasks (title, done) VALUES ('ship', false);
-- error: DB_ERR_CONFLICT: unique index violation: tasks_open_title
INSERT INTO tasks (title, done) VALUES ('ship', true);               -- {"id":4}
CREATE INDEX tasks_late ON tasks(due) WHERE done = false OR due > 3;
-- error: DB_ERR_INVALID_ARG: an index's WHERE is comparisons of a field with constants (=, !=, <, <=, >, >=, IN, BETWEEN, IS [NOT] NULL) joined by AND
```

`SHOW COLLECTION` lists a partial index with its condition (`"where":"done = false"`). An
engine from before partial indexes refuses a file that has one (`DB_ERR_VERSION`).

### CREATE TEXT INDEX name ON collection(path,...) [LANGUAGE en|none] [TRIGRAM]

An index for `match()` over string fields and arrays of strings; `LANGUAGE en` matches word
forms (`deploy` finds `deploying`). With `TRIGRAM` (one field), an index for `similar()`.

### CREATE VECTOR INDEX name ON collection(path) DIMS n [METRIC cosine|l2|dot] [LISTS k]

The metric aliases `euclidean` and `ip` select `l2` and `dot` respectively.

Indexes the field's array of numbers for `distance()`. `LISTS k` makes the search approximate
over `k` partitions, for large collections; without it the search is exact. The partitions
are learned from the vectors there are: an index created on fewer than `k` of them searches
exactly until `ANALYZE` finds `k` and trains it, and `ANALYZE` trains it again once the
collection has doubled since (see [search](search.md)). A write whose
document holds the field as anything but an array of exactly `n` numbers fails with
`DB_ERR_SCHEMA` (`field e must be an array of 2 numbers (vector index v_e)`); a document
without the field is accepted.

### DROP INDEX name

Removes the index. `DB_ERR_NOT_FOUND` when there is none of that name.

### REINDEX name

Rebuilds the index from the records: any kind, a vector index trained again on the vectors
there are. No rows; `DB_ERR_NOT_FOUND` when there is none of that name. Available only to a
handle without a label.

## Permissions

Available only to a handle without a label. [Permissions](permissions.md) is the guide.

| Statement | Effect |
| --- | --- |
| `GRANT SELECT[(f, ...)] \| INSERT \| UPDATE[(f, ...)] \| DELETE \| LINK \| ALL ON coll TO label [WHERE policy];` | give a label a privilege, optionally limited to fields and to rows matching `policy` |
| `REVOKE priv, ... ON coll FROM label;` | take it away (no-op if absent) |
| `SET LABEL 'label' [PRINCIPAL 'users:1'];` | restrict this handle, or the transaction it runs in (the SDKs expose `setLabel`) |
| `SET PRINCIPAL 'users:1';` / `SET PRINCIPAL NONE;` | the acting end user, visible to policies as `@principal` |

Under a label, `GRANT`, `REVOKE`, `SET LABEL` and `SET PRINCIPAL` fail with `DB_ERR_DENIED`:
a statement cannot change or clear the label. Clear it with the SDK's `setLabel`.

A policy is a `WHERE` expression over the record's fields plus `@principal` (the principal's
address, `'users:1'`), `@principal.id` and `@principal.collection` (its parts, the id typed by
its collection), `@principal.<path>` (a field of the principal's record, named with its exact
case: `@principal.isAdmin`), `@label` and `@now`
(UTC RFC 3339). A field holding a user's id is compared with `@principal.id`
(`WHERE owner = @principal.id`); one holding an address with `@principal`.
The `SELECT` policy applies to every query, join, subquery, traversal, search and `GET`; write policies
check the new document, including its generated id.

A policy may use any subquery form (`IN (SELECT ...)`, `EXISTS (SELECT ...)`, a value). That
subquery is read with the rights of whoever wrote the policy: the label's grants and policies
do not apply inside it, while `@principal` and `@label` keep the caller's values. So
`WHERE team IN (SELECT team FROM members WHERE user = @principal.id)` works for a label with
no access to `members`. A subquery in the caller's own statement is read under the caller's
label like any other query. A policy's subquery may read the record being judged, named by the
policy's collection (`posts.author` in a policy on `posts`;
[Reading the outer row](#reading-the-outer-row)).
[Policies with subqueries](permissions.md#policies-with-subqueries) has the examples.

## Diagnostics

| Statement | Returns |
| --- | --- |
| `EXPLAIN SELECT ...;` | how the statement would be answered, without running it: one row per step with `depth`, `operator`, `detail` and `est_rows` |
| `ANALYZE SELECT ...;` | the same rows after running the statement, each with `actual_rows` and `ns` (the time spent, in nanoseconds) |
| `ANALYZE;` | refresh the statistics about your data that the choice between indexes relies on; no rows |

```sql
PUT users:1 {"city":"M-001"};                 -- {"id":"1"}
PUT users:2 {"city":"T-001"};                 -- {"id":"2"}
CREATE INDEX users_city ON users(city);       -- (no rows)

EXPLAIN SELECT id FROM users WHERE city = 'M-001';
-- {"depth":0,"operator":"Project","detail":"id","est_rows":1}
-- {"depth":1,"operator":"IndexScan","detail":"users_city (city = 'M-001')","est_rows":1}
```

`depth` nests a step under the one it feeds, `operator` names the step, `detail` says what it
applies to and `est_rows` is the estimated number of rows. Use it to see whether an index you
created is the one a query takes: its name appears in `detail`. The step names and details
are for people; they may change between versions, so do not parse them in an application.

## Limits

Every limit a statement can reach, with what a statement past it fails with. Nothing is
changed by a statement that fails on one.

| Limit | Value | Past it |
| --- | --- | --- |
| Statement text | 1 MiB, valid UTF-8 | `DB_ERR_LIMIT` (`statement longer than 1 MiB`); `DB_ERR_SYNTAX` with the offset of the first invalid byte (`the statement is not valid UTF-8`) |
| Expression nesting | 1,000 levels | `DB_ERR_SYNTAX`: `the expression is nested too deeply (at most 1000 levels)` |
| Nesting on a thread with a small stack | what its stack has room for at 8 KB a level (56 levels on 512 KB, 120 on 1 MB; never fewer than 16) | `DB_ERR_SYNTAX`: `the statement is nested too deeply for the stack of the thread that runs it` |
| Sources in one query's join (its `FROM` and its `JOIN`s) | 64 | `DB_ERR_SYNTAX`: `a query joins more than 64 sources ...` |
| Sources in a statement (every `FROM` and `JOIN` of the statement and of the queries inside it) | 256 | `DB_ERR_SYNTAX`: `the statement reads more than 256 sources ...: split it into several statements` |
| Queries inside queries (subqueries, queries in `FROM` and `JOIN`) | 64 levels | `DB_ERR_SYNTAX`: `queries are nested too deeply (at most 64 levels)` |
| Parameters of one statement | 999 | `DB_ERR_SYNTAX`: `too many parameters (limit 999)` |
| Record id | 1024 bytes; in an `ID INTEGER` collection 0 to 2^53-1 | `DB_ERR_INVALID_ARG` |
| Generated INTEGER id | 2^53-1 | `DB_ERR_LIMIT`: `collection inv: id counter exhausted` |
| Document | `max_document_bytes`, 16 MB by default | `DB_ERR_LIMIT` |
| Document nesting | a value inside at most 128 arrays and objects | `DB_ERR_LIMIT`; for an `UPDATE`: `UPDATE deep: the document of deep:1 would nest deeper than 128 levels` |
| Memory of one query | `max_query_memory`, 256 MB by default | `ORDER BY`, `GROUP BY` and `DISTINCT` continue on disk, in a temporary file beside the database; a query in `JOIN` or a subquery's values that do not fit are `DB_ERR_LIMIT`, a join on a field without an index `DB_ERR_NO_INDEX` |
| Cascade of one delete | 64 levels deep, 1,000,000 records | `DB_ERR_LIMIT`: `cascade: too deep`, `cascade: too many records` |
| Indexed values of one record in one index | a third of a page together, each string counted up to 1,024 bytes | `DB_ERR_INVALID_ARG` |

The limits on sources and on nesting count a `WITH` name where it is read: each use counts
the sources of the name's query again and opens one more level. A statement with one `WITH`
query over one collection that reads the name twice has two sources:

```sql
PUT h:1 {"n":1};                         -- {"id":"1"}
WITH a AS (SELECT id FROM h)
SELECT count(*) AS c FROM a x JOIN a y ON y.id = x.id;
-- {"c":1}
```

Text is UTF-8 everywhere: a statement that is not fails as above, and a parameter, the id of
a record being written, a label or a principal that is not fails with `DB_ERR_INVALID_ARG`. Send arbitrary bytes as a
bytes parameter.

The memory limits (`max_document_bytes`, `max_query_memory`, `max_tx_memory`) and the page
size are chosen when the database is opened: [storage](storage.md#limits).

## Errors

Every statement either succeeds or fails with one status; the SDKs raise it with the status
name and the engine's message. The ones you will meet writing queries:

| Status | Cause |
| --- | --- |
| `DB_ERR_SYNTAX` | the statement did not parse (the message includes the byte offset), is not UTF-8, or is past a [limit](#limits) on nesting or sources |
| `DB_ERR_INVALID_ARG` | a malformed address, a wrong-kind id (or one above 2^53-1 in an INTEGER collection), a document parameter that is a number or a boolean, more arguments than placeholders, a value subquery that returned more than one row, a `SUM` of integers past 64 bits, index values too long for an entry |
| `DB_ERR_NOT_FOUND` | `DELETE key` of an absent record, `LINK` with an absent record, `UNLINK` of an absent edge, `DROP INDEX` of an absent index, `SHOW COLLECTION` or `DROP COLLECTION` of an absent collection |
| `DB_ERR_EXISTS` | `INSERT` on an existing key, `CREATE COLLECTION` or `CREATE INDEX` of an existing name |
| `DB_ERR_SCHEMA` | a query, `UPDATE`, `DELETE FROM` or `ALTER` names a collection that does not exist; a vector field of the wrong shape; `DROP INDEX` of a `UNIQUE` field's index |
| `DB_ERR_NO_INDEX` | a join on a field without an index, over a collection too large for a quarter of `max_query_memory`: create the index the message names |
| `DB_ERR_CONFLICT` | a unique index violation |
| `DB_ERR_CONSTRAINT` | a declared field rule refused the document (type, `NOT NULL`, `CHECK`, `STRICT`); a reference names a record that does not exist; a delete or `DROP COLLECTION` that a reference holds back; an `ALTER` that existing records break |
| `DB_ERR_DENIED` | the handle's label lacks the privilege, or a policy rejected the row |
| `DB_ERR_READONLY` | a write in a read transaction or on a replica |
| `DB_ERR_BUSY` | another writer held the lock past the busy timeout |
| `DB_ERR_LIMIT` | a document over `max_document_bytes` or nested deeper than 128, a query in `JOIN` or a subquery's values over `max_query_memory`, a statement over 1 MiB, an exhausted INTEGER counter, a cascade past its bound |
| `DB_ERR_TX_STATE` | `COMMIT` of a transaction that an earlier failure left unusable: `ROLLBACK` |
| `DB_ERR_INTERRUPTED` | the query was interrupted or its async job cancelled |
