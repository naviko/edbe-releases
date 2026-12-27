# Relationships

**edbe 0.1.10 (Alpha)**

[SQL cookbook](query-cookbook.md) · [Field types and indexes](field-types.md)

edbe connects records in three ways. Pick by what the relationship means to your application.

| Way | Use it for | Enforced by the database |
| --- | --- | --- |
| A field holding an id, joined in queries | simple lookups, no rules needed | no |
| A `REF` field ([schemas](schemas.md#references)) | ownership and foreign keys: the target must exist, deletes cascade or are blocked | yes |
| A graph edge (`LINK`) | many-to-many links, social graphs, recommendations, paths several hops long | edges disappear with either record |

## Join on a field

Store the other record's id in a field and join on it. A join is `JOIN collection alias ON
a.field = b.field`: an equality between a field (or the `id`) of the joined collection and a
value from the sources before it. `JOIN` is an inner join and `LEFT JOIN` keeps the rows with
no match; one query reads at most 64 sources
(its `FROM` and its `JOIN`s), and they work on any field, whether or not it has an index. Keep
an id in a field in the type the target's `id` column has: a string, or a number for an
`ID INTEGER` collection.

```sql
PUT users:m00001 {"name":"M00001","city":"M-001","email":"m00001@example.invalid"};   -- {"id":"m00001"}
PUT users:a02 {"name":"A02","city":"T-001","email":"a02@example.invalid"};            -- {"id":"a02"}
PUT users:l01 {"name":"L01","city":"M-001"};                                      -- {"id":"l01"}
PUT projects:docs {"name":"Docs","owner":"m00001","city":"M-001"};                -- {"id":"docs"}
PUT projects:api {"name":"API","owner":"a02","city":"M-001"};                     -- {"id":"api"}
PUT projects:web {"name":"Web","owner":"m00001"};                                 -- {"id":"web"}
PUT signups:1 {"email":"a02@example.invalid","plan":"team"};                          -- {"id":"1"}
```

From the record that holds the id to the record it names:

```sql
SELECT p.name, u.name AS owner FROM projects p JOIN users u ON u.id = p.owner ORDER BY p.name;
-- {"p.name":"API","owner":"A02"}
-- {"p.name":"Docs","owner":"M00001"}
-- {"p.name":"Web","owner":"M00001"}
```

The other way round, from a record to the records that name it:

```sql
SELECT u.name, p.name AS project FROM users u JOIN projects p ON p.owner = u.id
ORDER BY u.name, p.name;
-- {"u.name":"A02","project":"API"}
-- {"u.name":"M00001","project":"Docs"}
-- {"u.name":"M00001","project":"Web"}
```

On a field that is not an id on either side:

```sql
SELECT u.name, s.plan FROM users u JOIN signups s ON s.email = u.email;
-- {"u.name":"A02","s.plan":"team"}

SELECT u.name, p.name AS project FROM users u JOIN projects p ON p.city = u.city
ORDER BY u.name, p.name;
-- {"u.name":"L01","project":"API"}
-- {"u.name":"L01","project":"Docs"}
-- {"u.name":"M00001","project":"API"}
-- {"u.name":"M00001","project":"Docs"}
```

Several joins, a collection joined to itself, and an aggregate over a join:

```sql
SELECT u.name, p.name AS project, s.plan
FROM users u JOIN projects p ON p.owner = u.id JOIN signups s ON s.email = u.email;
-- {"u.name":"A02","project":"API","s.plan":"team"}

SELECT a.name, b.name AS neighbour FROM users a JOIN users b ON b.city = a.city
WHERE a.id != b.id ORDER BY a.name;
-- {"a.name":"L01","neighbour":"M00001"}
-- {"a.name":"M00001","neighbour":"L01"}

SELECT u.name, count(*) AS projects FROM users u JOIN projects p ON p.owner = u.id
GROUP BY u.name ORDER BY u.name;
-- {"u.name":"A02","projects":1}
-- {"u.name":"M00001","projects":2}
```

The `ON` clause holds the equality the join is made through; other conditions follow it
with `AND` or go in `WHERE`, which is the same thing in an inner join:

```sql
SELECT u.name, p.name AS project FROM users u JOIN projects p ON p.owner = u.id
WHERE p.city = 'M-001' ORDER BY p.name;
-- {"u.name":"A02","project":"API"}
-- {"u.name":"M00001","project":"Docs"}

SELECT u.name, p.name AS project FROM users u JOIN projects p ON p.owner = u.id AND p.city = 'M-001'
ORDER BY p.name;
-- {"u.name":"A02","project":"API"}
-- {"u.name":"M00001","project":"Docs"}

SELECT u.name FROM users u JOIN projects p ON p.city > u.city;
-- error: DB_ERR_SYNTAX: JOIN ... ON requires an equality condition
```

`LEFT JOIN` keeps every row of the sources before it; where nothing matches, the joined
collection's fields, its `id` included, are `NULL`. A condition in its `ON` is part of the
match, so a record that fails it is no match and the row stays:

```sql
SELECT u.name, p.name AS project FROM users u LEFT JOIN projects p ON p.owner = u.id
ORDER BY u.name, p.name;
-- {"u.name":"A02","project":"API"}
-- {"u.name":"L01","project":null}
-- {"u.name":"M00001","project":"Docs"}
-- {"u.name":"M00001","project":"Web"}

SELECT u.name, p.name AS project FROM users u LEFT JOIN projects p ON p.owner = u.id AND p.city = 'M-001'
ORDER BY u.name, p.name;
-- {"u.name":"A02","project":"API"}
-- {"u.name":"L01","project":null}
-- {"u.name":"M00001","project":"Docs"}

SELECT u.name FROM users u LEFT JOIN projects p ON p.owner = u.id WHERE p.id IS NULL;
-- {"u.name":"L01"}
```

"Records that have no related record" can also be asked with `NOT EXISTS`
([subqueries](query-language.md#reading-the-outer-row)); to join against totals or a filtered
set, join a query ([queries as sources](query-language.md#queries-as-sources)):

```sql
SELECT u.name FROM users u WHERE NOT EXISTS (SELECT 1 FROM projects p WHERE p.owner = u.id);
-- {"u.name":"L01"}

SELECT u.name, c.n FROM users u
JOIN (SELECT owner, count(*) AS n FROM projects GROUP BY owner) AS c ON c.owner = u.id
ORDER BY u.name;
-- {"u.name":"A02","c.n":1}
-- {"u.name":"M00001","c.n":2}
```

### Joins and indexes

No join needs an index to work. What an index changes is how large the joined collection may
be:

| The join is on | Size of the joined collection |
| --- | --- |
| the joined collection's `id` (`ON u.id = p.owner`) | any |
| a field declared as a reference (`owner REF users`) | any |
| a field with an index (`CREATE INDEX projects_owner ON projects(owner)`) | any |
| any other field | what fits in a quarter of the memory a query may use (`max_query_memory`: 64 MB of the default 256 MB) |

A join past that last bound fails with `DB_ERR_NO_INDEX`, and the message names the field:
`JOIN on p.owner has no index, and the collection is too large to index in memory for one
statement: create an index on that field`. Do what it says, and the same statement runs:

```sql
CREATE INDEX projects_owner ON projects(owner);       -- (no rows)
SELECT u.name, p.name AS project FROM users u JOIN projects p ON p.owner = u.id
WHERE u.id = 'a02';
-- {"u.name":"A02","project":"API"}
```

When the field is a foreign key, declaring it as a reference
(`owner REF users`, [schemas](schemas.md#references)) does both jobs: the database checks the
ids, and joins, conditions and subqueries on the field need no index.

## Graph edges

An edge has a type and a direction. Create one with `LINK`, remove it with `UNLINK`.

```sql
PUT users:a01 {"name":"A01"};                         -- {"id":"a01"}
PUT users:b2  {"name":"B2"};                          -- {"id":"b2"}
PUT users:c1  {"name":"C1"};                          -- {"id":"c1"}
LINK users:a01 ->follows-> users:b2;                  -- (no rows)
LINK users:b2  ->follows-> users:c1;                  -- (no rows)
```

Both records must exist: a missing one fails with `DB_ERR_NOT_FOUND` (`source record not
found`, `target record not found`). Linking the same pair twice with the same type has no
further effect. Deleting either record removes its edges.

### Traverse

A traversal is a source in `FROM`, so it takes `WHERE`, `ORDER BY` and `LIMIT` like a
collection does. With the edges above:

```sql
SELECT name FROM users:a01->follows;                 -- who A01 follows
-- {"name":"B2"}
SELECT name FROM users:a01->follows->follows;        -- two hops
-- {"name":"C1"}
SELECT name FROM users:c1<-follows;                  -- who follows C1 (reverse)
-- {"name":"B2"}
SELECT name FROM users:a01->follows DEPTH 5 ORDER BY name;   -- everyone reachable within 5 hops
-- {"name":"B2"}
-- {"name":"C1"}
```

| Source | Meaning |
| --- | --- |
| `users:a01->follows` | records A01 links to over `follows` |
| `users:a01->follows->owns` | two hops, different types |
| `users:c1<-follows` | records that link to C1 over `follows` |
| `users:a01->*` | one hop over any edge type |
| `users:a01->follows DEPTH 5` | up to five hops, each record once (the start too, when a cycle leads back to it) |
| `?->follows`, `?<-follows` | the start record as a parameter: an address (`'users:a01'`) or `{"collection":"users","id":"a01"}` |

### Remove an edge

```sql
UNLINK users:a01 ->follows-> users:b2;               -- (no rows)
SELECT name FROM users:a01->follows;                 -- (no rows)
```

Unlinking an edge that is not there fails with `DB_ERR_NOT_FOUND`.

### Examples

With the users and projects of [join on a field](#join-on-a-field):

```sql
LINK users:m00001 ->owns-> projects:docs;             -- (no rows)
LINK users:m00001 ->owns-> projects:web;              -- (no rows)
LINK users:a02 ->owns-> projects:api;                 -- (no rows)
LINK users:l01 ->follows-> users:m00001;              -- (no rows)
LINK users:l01 ->follows-> users:a02;                 -- (no rows)

-- the first 20 projects a user owns, by name
SELECT id, name FROM users:m00001->owns ORDER BY name LIMIT 20;
-- {"id":"docs","name":"Docs"}
-- {"id":"web","name":"Web"}

-- projects in M-001 owned by people L01 follows, except one
SELECT name FROM users:l01->follows->owns WHERE city = 'M-001' AND id != 'docs';
-- {"name":"API"}
```

The start record from a parameter, in Node:

```js
db.query("SELECT name FROM ?->owns ORDER BY name", ["users:m00001"]);
// [ { name: "Docs" }, { name: "Web" } ]
```

## Choosing

- An order belongs to one customer and must not outlive it: a `REF` field with
  `ON DELETE CASCADE`.
- A product has many categories, a category has many products: edges, or a `REF` array
  (`categories REF categories[]`) when the database should check the ids.
- You only need to show the owner's name next to a project: a plain field and a join.
- You need "everyone within three hops": edges with `DEPTH`.

Permissions apply to every relationship query: a reader only sees joined or traversed records
its policies allow. See [permissions](permissions.md).
