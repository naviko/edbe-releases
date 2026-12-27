# Schemas and constraints

**edbe 0.1.10 (Alpha)**

[SQL cookbook](query-cookbook.md) · [Field types and indexes](field-types.md)

A collection holds any JSON by default. Declare fields when you want the database to enforce
the shape of your data: types, required fields, defaults, checks, unique values and
references to other records. Every write is checked, from SQL and from every SDK method, and a
document that breaks a rule is refused before anything is stored.

Declarations are optional and per collection. You can start schemaless and add rules later.

## Auto-increment and unique fields

Use `ID INTEGER` to generate numeric record ids and `TEXT NOT NULL UNIQUE` to
require a distinct value such as an email. See the [complete example with duplicate
handling](query-cookbook.md#auto-increment-and-unique-constraints) and
[unique indexes on multiple fields](field-types.md#unique-and-partial-indexes).

## Declare fields

```sql
CREATE COLLECTION users ID INTEGER STRICT (
  name    TEXT NOT NULL,
  email   TEXT UNIQUE,
  age     INTEGER CHECK (age >= 0) DEFAULT 0,
  address OBJECT,
  address.zip TEXT,
  tags    ARRAY,
  joined  TEXT DEFAULT NOW()
);
-- (no rows)

INSERT INTO users (doc) VALUES ({"name":"A01","email":"a01@example.invalid"});
-- {"id":1}
SELECT id, name, age FROM users;
-- {"id":1,"name":"A01","age":0}
```

A field is a path and a type. Nested paths such as `address.zip` declare fields inside an
object.

| Type | Accepts |
| --- | --- |
| `TEXT` | a string |
| `ENCRYPTED` | a string, stored encrypted under the key the database was opened with and read back as the string; no index, `UNIQUE` or `CHECK` (see [encryption](encryption.md)) |
| `INTEGER` | a whole number within ±2^53-1 (`2.0` counts) |
| `NUMBER` | any number |
| `BOOL` | `true` or `false` |
| `OBJECT` | a JSON object |
| `ARRAY` | a JSON array |
| `ANY` | any value |
| `REF collection` | the id of a record in that collection (see [references](#references)) |
| `REF collection[]` | an array of ids |

## Rules

| Rule | Effect |
| --- | --- |
| `NOT NULL` | the field must be present and not null |
| `DEFAULT expr` | fills the field when an insert or full replacement leaves it out. An `UPDATE` never adds it back. The expression may use literals, arithmetic and `NOW()` |
| `CHECK (expr)` | must be true for the value the field holds. It may read other fields of the same document and use scalar functions. It is skipped when the field is absent or null; use `NOT NULL` to require it |
| `UNIQUE` | no two records hold the same value. Records where the field is missing, `null`, an array or an object never collide. Only for scalar types: `UNIQUE` on an `OBJECT`, `ARRAY` or `REF collection[]` field is refused |
| `STRICT` | the document may hold only declared fields. Fields declared `OBJECT` or `ANY` may hold anything inside |

Without `NOT NULL`, a field may be missing or `null`. `DEFAULT` fills only a missing field: an
explicit `null` is kept, or refused when the field is `NOT NULL`. `DEFAULT` and `CHECK`
expressions do not take subqueries.

## What a refused write looks like

A rule violation fails with `DB_ERR_CONSTRAINT`. The message names the collection, the field
and the rule. A duplicate of a `UNIQUE` field fails with `DB_ERR_CONFLICT`.

```sql
CREATE COLLECTION members ID INTEGER STRICT (
  name  TEXT NOT NULL,
  email TEXT UNIQUE,
  age   INTEGER CHECK (age >= 0)
);
-- (no rows)
INSERT INTO members (doc) VALUES ({"name":"A01","email":"a01@example.invalid"});
-- {"id":1}

INSERT INTO members (doc) VALUES ({"email":"b2@example.invalid"});
-- error: DB_ERR_CONSTRAINT: constraint: members.name must not be null
INSERT INTO members (doc) VALUES ({"name":"B2","age":-1});
-- error: DB_ERR_CONSTRAINT: constraint: members.age fails CHECK (age >= 0)
INSERT INTO members (doc) VALUES ({"name":"B2","age":"old"});
-- error: DB_ERR_CONSTRAINT: constraint: members.age must be INTEGER
INSERT INTO members (doc) VALUES ({"name":"B2","nick":"b"});
-- error: DB_ERR_CONSTRAINT: constraint: members.nick is not a declared field (STRICT)
INSERT INTO members (doc) VALUES ({"name":"B2","email":"a01@example.invalid"});
-- error: DB_ERR_CONFLICT: unique index violation: members_email_key
```

In the SDKs these are errors with the status name and the same message, so you can show the
message to a user or map the status to an HTTP response. A refused write changes nothing.

## References

A `REF` field holds the id of a record in another collection, or in its own. The database
checks that the record exists when the field is written, and applies the rule you chose when
the record it names is deleted. Queries through a reference need no index
([query through a reference](#query-through-a-reference)).

### Declare and write a reference

`field REF collection` holds one id, `field REF collection[]` an array of ids. `NOT NULL`
makes the field required (an array reference may still be an empty array); `ON DELETE`
chooses what a delete of the target does ([below](#on-delete)).

```sql
CREATE COLLECTION users ID INTEGER (name TEXT NOT NULL);     -- (no rows)
CREATE COLLECTION tags ID STRING (label TEXT);               -- (no rows)
CREATE COLLECTION posts ID INTEGER (
  title   TEXT,
  author  REF users NOT NULL ON DELETE CASCADE,
  editors REF users[] ON DELETE REMOVE,
  parent  REF posts ON DELETE SET NULL,
  tag     REF tags                          -- ON DELETE RESTRICT, the default
);
-- (no rows)

INSERT INTO users (doc) VALUES ({"name":"A01"});      -- {"id":1}
INSERT INTO users (doc) VALUES ({"name":"B2"});       -- {"id":2}
INSERT INTO users (doc) VALUES ({"name":"C1"});       -- {"id":3}
PUT tags:howto {"label":"How-to"};                    -- {"id":"howto"}

INSERT INTO posts (doc) VALUES ({"title":"Hello","author":1,"editors":[2,3],"tag":"howto"});
-- {"id":1}
INSERT INTO posts (doc) VALUES ({"title":"Reply","author":2,"parent":1,"editors":[null,1]});
-- {"id":2}
INSERT INTO posts (id, doc) VALUES (10, {"title":"Thread","author":1,"parent":10});
-- {"id":10}

SELECT id, author, editors, parent, tag FROM posts ORDER BY id;
-- {"id":1,"author":1,"editors":[2,3],"parent":null,"tag":"howto"}
-- {"id":2,"author":2,"editors":[null,1],"parent":1,"tag":null}
-- {"id":10,"author":1,"editors":null,"parent":10,"tag":null}
```

- **The value is the bare id** of the target, as the target's `id` column shows it: a number
  for an `ID INTEGER` collection (`"author":1`), a string otherwise (`"tag":"howto"`). It is
  never the address `users:1`.
- **An array reference** holds any number of ids. A `null` in the array is ignored.
- **Optional by default.** A single reference without `NOT NULL` may be absent or `null`.
- **A record may name itself**, also in the write that creates it (post 10 above), and a
  collection may reference itself (`parent REF posts`).
- **The target collection must exist** when the field is declared; declaring a reference to a
  collection that does not fails with `DB_ERR_CONSTRAINT`
  (`constraint: orders.customer references customers, which does not exist`). Create the
  collections in order, or add the field later with `ALTER COLLECTION`.

### What a refused write returns

A write that names a record that does not exist, or puts something other than an id of the
target in the field, fails with `DB_ERR_CONSTRAINT`. The message names the field and the
record it could not find. This holds for every way of writing: `INSERT`, `PUT`, `UPDATE` and
the SDKs' record methods.

```sql
CREATE COLLECTION users ID INTEGER (name TEXT NOT NULL);     -- (no rows)
CREATE COLLECTION tags ID STRING (label TEXT);               -- (no rows)
CREATE COLLECTION posts ID INTEGER (
  title   TEXT,
  author  REF users NOT NULL,
  editors REF users[],
  tag     REF tags
);
-- (no rows)
INSERT INTO users (doc) VALUES ({"name":"A01"});             -- {"id":1}
INSERT INTO posts (doc) VALUES ({"title":"Hello","author":1});   -- {"id":1}

INSERT INTO posts (doc) VALUES ({"title":"Bad","author":9});
-- error: DB_ERR_CONSTRAINT: constraint: posts.author references users:9, which does not exist
INSERT INTO posts (doc) VALUES ({"title":"Bad","author":1,"editors":[1,7]});
-- error: DB_ERR_CONSTRAINT: constraint: posts.editors references users:7, which does not exist
INSERT INTO posts (doc) VALUES ({"title":"Bad","author":1,"tag":"nope"});
-- error: DB_ERR_CONSTRAINT: constraint: posts.tag references tags:nope, which does not exist
UPDATE posts SET author = 8 WHERE id = 1;
-- error: DB_ERR_CONSTRAINT: constraint: posts.author references users:8, which does not exist
INSERT INTO posts (doc) VALUES ({"title":"Bad","author":"1"});
-- error: DB_ERR_CONSTRAINT: constraint: posts.author must hold the id of users
INSERT INTO posts (doc) VALUES ({"title":"Bad","author":1,"editors":2});
-- error: DB_ERR_CONSTRAINT: constraint: posts.editors must hold ids of users
INSERT INTO posts (doc) VALUES ({"title":"Bad"});
-- error: DB_ERR_CONSTRAINT: constraint: posts.author must not be null

SELECT id, title, author FROM posts;
-- {"id":1,"title":"Hello","author":1}
```

A refused write changes nothing: the record is as it was, whichever of its fields was wrong,
and inside a transaction the transaction goes on.

### ON DELETE

`ON DELETE` says what happens to a record when the record it names is deleted.

| `ON DELETE` | When the referenced record is deleted |
| --- | --- |
| `RESTRICT` (default) | the delete fails with `DB_ERR_CONSTRAINT` |
| `CASCADE` | the referencing record is deleted too, and the references to it are treated the same way |
| `SET NULL` | the field is removed from the referencing record (a single reference without `NOT NULL`) |
| `REMOVE` | the id is taken out of the array (an array reference) |

One example of each, with the collections declared [above](#declare-and-write-a-reference):

```sql
CREATE COLLECTION users ID INTEGER (name TEXT NOT NULL);     -- (no rows)
CREATE COLLECTION tags ID STRING (label TEXT);               -- (no rows)
CREATE COLLECTION posts ID INTEGER (
  title   TEXT,
  author  REF users NOT NULL ON DELETE CASCADE,
  editors REF users[] ON DELETE REMOVE,
  parent  REF posts ON DELETE SET NULL,
  tag     REF tags
);
-- (no rows)
INSERT INTO users (doc) VALUES ({"name":"A01"});      -- {"id":1}
INSERT INTO users (doc) VALUES ({"name":"B2"});       -- {"id":2}
INSERT INTO users (doc) VALUES ({"name":"C1"});       -- {"id":3}
PUT tags:howto {"label":"How-to"};                    -- {"id":"howto"}
INSERT INTO posts (doc) VALUES ({"title":"Hello","author":1,"editors":[2,3],"tag":"howto"});
-- {"id":1}
INSERT INTO posts (doc) VALUES ({"title":"Reply","author":2,"parent":1,"editors":[1]});
-- {"id":2}
```

`RESTRICT`: a tag in use cannot be deleted.

```sql
DELETE tags:howto;
-- error: DB_ERR_CONSTRAINT: constraint: tags record howto is referenced by posts:1 (tag)
```

`REMOVE`: deleting a user takes them out of every `editors` array.

```sql
DELETE users:3;                                       -- (no rows)
SELECT id, editors FROM posts ORDER BY id;
-- {"id":1,"editors":[2]}
-- {"id":2,"editors":[1]}
```

`SET NULL`: deleting a post clears the `parent` of its replies.

```sql
DELETE posts:1;                                       -- (no rows)
SELECT id, title, parent FROM posts;
-- {"id":2,"title":"Reply","parent":null}
```

`CASCADE`: deleting a user deletes their posts.

```sql
DELETE users:2;                                       -- (no rows)
SELECT count(*) AS n FROM posts;                      -- {"n":0}
SELECT id, name FROM users;                           -- {"id":1,"name":"A01"}
```

Each action fits one kind of field, and a declaration that mixes them is refused with
`DB_ERR_CONSTRAINT`: `SET NULL` needs a single reference that is not `NOT NULL`, and `REMOVE`
is for array references.

### A delete is held back only by a record that stays

A `RESTRICT` reference refuses a delete when it would leave a record naming one that is gone.
A record that the same delete removes anyway never blocks it: the record itself, a record its
cascades reach, or another record matched by the same `DELETE FROM`. A delete that is refused
changes nothing, however far its cascades would have gone.

**A cascade that takes the referrer along.** An order goes with its customer, and a payment
must not lose its order. While the payment would stay, the customer cannot be deleted; once
the payment goes with the customer too, the same delete removes all three.

```sql
CREATE COLLECTION customers ID INTEGER (name TEXT);                   -- (no rows)
CREATE COLLECTION orders ID INTEGER (
  customer REF customers NOT NULL ON DELETE CASCADE,
  total    NUMBER
);
-- (no rows)
CREATE COLLECTION payments ID INTEGER (
  "order"  REF orders NOT NULL,
  amount   NUMBER
);
-- (no rows)
INSERT INTO customers (doc) VALUES ({"name":"Org002"});               -- {"id":1}
INSERT INTO orders (doc) VALUES ({"customer":1,"total":5});           -- {"id":1}
INSERT INTO payments (doc) VALUES ({"order":1,"amount":5});           -- {"id":1}

DELETE customers:1;
-- error: DB_ERR_CONSTRAINT: constraint: orders record 1 is referenced by payments:1 (order)
SELECT count(*) AS n FROM orders;                                     -- {"n":1}

ALTER COLLECTION payments ADD FIELD customer REF customers ON DELETE CASCADE;   -- (no rows)
UPDATE payments SET customer = 1 WHERE id = 1;                        -- {"affected":1}
DELETE customers:1;                                                   -- (no rows)
SELECT count(*) AS n FROM payments;                                   -- {"n":0}
```

**`DELETE FROM` deletes its matches together.** Every matched record, and everything their
cascades reach, is one set; only a `RESTRICT` reference from a record outside the set refuses
the statement, and the order the records are met in does not matter.

```sql
CREATE COLLECTION tasks ID INTEGER (done BOOL, blocks REF tasks);     -- (no rows)
INSERT INTO tasks (doc) VALUES ({"done":true});                       -- {"id":1}
INSERT INTO tasks (doc) VALUES ({"done":true,"blocks":1});            -- {"id":2}
INSERT INTO tasks (doc) VALUES ({"done":false,"blocks":2});           -- {"id":3}

DELETE tasks:1;
-- error: DB_ERR_CONSTRAINT: constraint: tasks record 1 is referenced by tasks:2 (blocks)
DELETE FROM tasks WHERE done = true;
-- error: DB_ERR_CONSTRAINT: constraint: tasks record 2 is referenced by tasks:3 (blocks)
UPDATE tasks SET blocks = NULL WHERE id = 3;                          -- {"affected":1}
DELETE FROM tasks WHERE done = true;                                  -- {"affected":2}
SELECT id, done FROM tasks;
-- {"id":3,"done":false}
```

**Cycles and self-references.** Records that name each other delete as a whole. With
`CASCADE`, deleting one member of a cycle deletes the cycle, each record once:

```sql
CREATE COLLECTION people ID STRING (name TEXT, partner REF people ON DELETE CASCADE);
-- (no rows)
PUT people:a {"name":"A"};                            -- {"id":"a"}
PUT people:b {"name":"B","partner":"a"};              -- {"id":"b"}
UPDATE people SET partner = 'b' WHERE id = 'a';       -- {"affected":1}
PUT people:c {"name":"C"};                            -- {"id":"c"}

DELETE people:a;                                      -- (no rows)
SELECT id FROM people;                                -- {"id":"c"}
```

With `RESTRICT`, a ring of records that must each name the next cannot lose one member, and
can be deleted in one statement that matches all of them:

```sql
CREATE COLLECTION nodes ID STRING (next REF nodes NOT NULL);          -- (no rows)
PUT nodes:x {"next":"x"};                             -- {"id":"x"}
PUT nodes:y {"next":"x"};                             -- {"id":"y"}
PUT nodes:z {"next":"y"};                             -- {"id":"z"}
UPDATE nodes SET next = 'z' WHERE id = 'x';           -- {"affected":1}

DELETE nodes:x;
-- error: DB_ERR_CONSTRAINT: constraint: nodes record x is referenced by nodes:y (next)
DELETE FROM nodes WHERE id IN ('x', 'y');
-- error: DB_ERR_CONSTRAINT: constraint: nodes record y is referenced by nodes:z (next)
DELETE FROM nodes;                                    -- {"affected":3}
SELECT count(*) AS n FROM nodes;                      -- {"n":0}
```

A record that names only itself deletes like any other:

```sql
CREATE COLLECTION folders ID STRING (parent REF folders);             -- (no rows)
PUT folders:root {"parent":"root"};                   -- {"id":"root"}
PUT folders:docs {"parent":"root"};                   -- {"id":"docs"}

DELETE folders:root;
-- error: DB_ERR_CONSTRAINT: constraint: folders record root is referenced by folders:docs (parent)
DELETE folders:docs;                                  -- (no rows)
DELETE folders:root;                                  -- (no rows)
```

**How far a cascade goes.** One delete cascades at most 64 levels deep and over at most a
million records. Past either bound it fails with `DB_ERR_LIMIT` (`cascade: too deep`,
`cascade: too many records`) and changes nothing; delete such a tree in parts, from the leaves
or a few levels at a time.

### Query through a reference

Conditions on a reference field, joins on it and subqueries tied by it use the reference
itself as their index from the moment the field is declared; they need no `CREATE INDEX`.

```sql
CREATE COLLECTION users ID INTEGER (name TEXT NOT NULL, team TEXT);   -- (no rows)
CREATE COLLECTION posts ID INTEGER (
  title   TEXT,
  author  REF users NOT NULL ON DELETE CASCADE,
  editors REF users[] ON DELETE REMOVE,
  parent  REF posts ON DELETE SET NULL
);
-- (no rows)
INSERT INTO users (doc) VALUES ({"name":"A01","team":"core"});        -- {"id":1}
INSERT INTO users (doc) VALUES ({"name":"B2","team":"docs"});         -- {"id":2}
INSERT INTO users (doc) VALUES ({"name":"C1","team":"core"});         -- {"id":3}
INSERT INTO posts (doc) VALUES ({"title":"Hello","author":1,"editors":[2,3]});   -- {"id":1}
INSERT INTO posts (doc) VALUES ({"title":"Reply","author":2,"parent":1,"editors":[1]});
-- {"id":2}
INSERT INTO posts (doc) VALUES ({"title":"Notes","author":1,"parent":1});        -- {"id":3}
```

The records that name a given record, newest first or counted:

```sql
SELECT id, title FROM posts WHERE author = 1 ORDER BY id DESC;
-- {"id":3,"title":"Notes"}
-- {"id":1,"title":"Hello"}

SELECT count(*) AS n FROM posts WHERE author = 1;
-- {"n":2}
```

A join in either direction, and a collection joined to itself:

```sql
SELECT p.title, u.name FROM posts p JOIN users u ON u.id = p.author ORDER BY p.id;
-- {"p.title":"Hello","u.name":"A01"}
-- {"p.title":"Reply","u.name":"B2"}
-- {"p.title":"Notes","u.name":"A01"}

SELECT u.name, p.title FROM users u JOIN posts p ON p.author = u.id WHERE u.team = 'docs';
-- {"u.name":"B2","p.title":"Reply"}

SELECT c.title, p.title AS parent FROM posts p JOIN posts c ON c.parent = p.id ORDER BY c.id;
-- {"c.title":"Reply","parent":"Hello"}
-- {"c.title":"Notes","parent":"Hello"}
```

Subqueries: who has no post, how many posts each user has, the posts of a team:

```sql
SELECT name FROM users u WHERE NOT EXISTS (SELECT 1 FROM posts p WHERE p.author = u.id);
-- {"name":"C1"}

SELECT u.name, (SELECT count(*) FROM posts p WHERE p.author = u.id) AS posts
FROM users u ORDER BY u.id;
-- {"u.name":"A01","posts":2}
-- {"u.name":"B2","posts":1}
-- {"u.name":"C1","posts":0}

SELECT title FROM posts WHERE author IN (SELECT id FROM users WHERE team = 'core') ORDER BY id;
-- {"title":"Hello"}
-- {"title":"Notes"}
```

An array reference answers "names this record" the same way, for one id, for a set, and from
the side of the record that is named:

```sql
SELECT id, title FROM posts WHERE any(editors, '=', 3);
-- {"id":1,"title":"Hello"}

SELECT id, title FROM posts WHERE editors IN (SELECT id FROM users WHERE team = 'docs');
-- {"id":1,"title":"Hello"}

SELECT u.name FROM users u
WHERE EXISTS (SELECT 1 FROM posts p WHERE any(p.editors, '=', u.id)) ORDER BY u.name;
-- {"u.name":"A01"}
-- {"u.name":"B2"}
-- {"u.name":"C1"}
```

Create an index, as for any field, when a query needs more than "which records name this
one": a range or a sort on the reference field, or a condition on several fields at once.

```sql
CREATE INDEX posts_author_title ON posts(author, title);              -- (no rows)
SELECT title FROM posts WHERE author = 1 ORDER BY title;
-- {"title":"Hello"}
-- {"title":"Notes"}
```

### Change or drop a reference

Add a reference to a collection that already has records with `ALTER COLLECTION ... ADD
FIELD`. Every id the existing records hold in that field is checked first; the statement
fails naming the first record that breaks the rule, and changes nothing.

```sql
CREATE COLLECTION teams ID STRING (name TEXT);        -- (no rows)
PUT teams:core {"name":"Core"};                       -- {"id":"core"}
PUT members:m1 {"name":"A01","team":"core"};          -- {"id":"m1"}
PUT members:m2 {"name":"B2","team":"ghost"};          -- {"id":"m2"}
PUT members:m3 {"name":"C1"};                         -- {"id":"m3"}

ALTER COLLECTION members ADD FIELD team REF teams ON DELETE SET NULL;
-- error: DB_ERR_CONSTRAINT: constraint: members.team references teams:ghost, which does not exist (record members:m2)
UPDATE members SET team = NULL WHERE id = 'm2';       -- {"affected":1}
ALTER COLLECTION members ADD FIELD team REF teams ON DELETE SET NULL;
-- (no rows)
```

`DROP FIELD` ends the reference: the stored ids stay in the documents as plain values, and
nothing checks or follows them any more. To change the target or the `ON DELETE` rule of a
reference, drop the field and add it again.

```sql
ALTER COLLECTION members DROP FIELD team;             -- (no rows)
ALTER COLLECTION members ADD FIELD team REF teams ON DELETE CASCADE;
-- (no rows)
SELECT id, team FROM members ORDER BY id;
-- {"id":"m1","team":"core"}
-- {"id":"m2","team":null}
-- {"id":"m3","team":null}
```

A reference takes `NOT NULL` when it is declared in `CREATE COLLECTION` or added to an empty
collection. A reference has no `DEFAULT`, so it cannot be added as `NOT NULL` to a collection
that already has records: add it without, fill it in, and then
`ALTER FIELD ... SET NOT NULL`, which is accepted once every record holds one.

```sql
ALTER COLLECTION members ADD FIELD lead REF members NOT NULL;
-- error: DB_ERR_CONSTRAINT: constraint: members.lead NOT NULL needs a DEFAULT to fill the existing records
ALTER COLLECTION members ALTER FIELD team SET NOT NULL;
-- error: DB_ERR_CONSTRAINT: constraint: members.team must not be null (record members:m2)
```

A collection cannot be dropped while a field of another collection references it. Drop the
field (or the other collection) first. References between a collection's own records never
hold its drop back, whatever their `ON DELETE`.

```sql
DROP COLLECTION teams;
-- error: DB_ERR_CONSTRAINT: constraint: teams is referenced by members.team; drop that field first
ALTER COLLECTION members DROP FIELD team;             -- (no rows)
DROP COLLECTION teams;                                -- (no rows)
```

References are separate from graph edges (`LINK`): traversals do not follow them. See
[relationships](relationships.md) for when to use which.

## Change a schema

`ALTER COLLECTION` adds, drops and changes declarations on a collection that already holds
records. Every rule you add is checked against the records already stored. If one breaks it,
the statement fails, names the record, and changes nothing.

```sql
CREATE COLLECTION accounts ID INTEGER (name TEXT, email TEXT);                  -- (no rows)
INSERT INTO accounts (doc) VALUES ({"name":"A01","email":"a01@example.invalid"});   -- {"id":1}
INSERT INTO accounts (doc) VALUES ({"email":"b2@example.invalid","nick":"b2"});     -- {"id":2}

ALTER COLLECTION accounts ADD FIELD plan TEXT NOT NULL DEFAULT 'free';          -- (no rows)
SELECT id, name, plan FROM accounts ORDER BY id;
-- {"id":1,"name":"A01","plan":"free"}
-- {"id":2,"name":null,"plan":"free"}

ALTER COLLECTION accounts ALTER FIELD email SET UNIQUE;                         -- (no rows)

ALTER COLLECTION accounts ALTER FIELD name SET NOT NULL;
-- error: DB_ERR_CONSTRAINT: constraint: accounts.name must not be null (record accounts:2)
UPDATE accounts SET name = 'B2' WHERE id = 2;                                   -- {"affected":1}
ALTER COLLECTION accounts ALTER FIELD name SET NOT NULL;                        -- (no rows)

ALTER COLLECTION accounts ALTER FIELD plan SET CHECK (plan = 'team');
-- error: DB_ERR_CONSTRAINT: constraint: accounts.plan fails CHECK (plan = 'team') (record accounts:1)
ALTER COLLECTION accounts ALTER FIELD plan SET CHECK (plan IN ('free', 'team'));   -- (no rows)

ALTER COLLECTION accounts SET STRICT;
-- error: DB_ERR_CONSTRAINT: constraint: accounts.nick is not a declared field (STRICT) (record accounts:2)
ALTER COLLECTION accounts ADD FIELD nick TEXT;                                  -- (no rows)
ALTER COLLECTION accounts SET STRICT;                                           -- (no rows)

ALTER COLLECTION accounts DROP STRICT;                                          -- (no rows)
ALTER COLLECTION accounts DROP FIELD nick;                                      -- (no rows)
ALTER COLLECTION accounts ALTER FIELD plan DROP DEFAULT;                        -- (no rows)
```

Adding a `NOT NULL` field to a collection that has records needs a `DEFAULT`; the default is
written into every existing record. `DROP FIELD` removes the declaration, not the stored
values. [Change or drop a reference](#change-or-drop-a-reference) covers `REF` fields, and
the full list of `ALTER` forms is in the
[query language reference](query-language.md#alter-collection-name).

## Inspect a schema

`SHOW COLLECTION` returns the definition as one row. Here is the `accounts` collection of the
previous section, declared in one statement:

```sql
CREATE COLLECTION accounts ID INTEGER (
  name  TEXT NOT NULL,
  email TEXT UNIQUE,
  plan  TEXT NOT NULL CHECK (plan IN ('free', 'team'))
);
-- (no rows)
SHOW COLLECTION accounts;
-- {"definition":{"fields":[{"notNull":true,"path":"name","type":"TEXT","unique":false},{"notNull":false,"path":"email","type":"TEXT","unique":true},{"check":"plan IN ('free', 'team')","notNull":true,"path":"plan","type":"TEXT","unique":false}],"id":{"kind":"integer","start":1},"indexes":[{"constraint":true,"fields":["email"],"kind":"btree","name":"accounts_email_key","unique":true}],"name":"accounts","strict":false}}
```

A reference field shows its target and rule:
`{"notNull":true,"path":"author","ref":{"array":false,"onDelete":"cascade","target":"users"},"type":"REF","unique":false}`.

Use it to render admin screens, generate types, or check in a test that a migration produced
the schema you expect.

## Inside transactions

Each statement applies completely or not at all. A multi-row `UPDATE` that fails on its
hundredth record, a delete that a reference holds back, or an `ALTER` that existing data
breaks, changes nothing, and the transaction can continue and commit what succeeded. See
[transactions](query-language.md#transactions).

## When to declare fields

- **Data that other code relies on**: ids, emails, foreign keys, money amounts. Let the
  database refuse bad values instead of checking in every code path.
- **Uniqueness**: usernames, emails, external ids.
- **Relationships with lifecycle rules**: posts that disappear with their author, tags that
  cannot be deleted while in use.
- **Leave it open** for payloads you do not control (webhook bodies, user settings blobs):
  declare the field `OBJECT` or `ANY`, or leave the collection without declarations.
