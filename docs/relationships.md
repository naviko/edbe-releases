# Relationships

**edbe 0.1.9 (Alpha)**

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
PUT users:morgan {"name":"Morgan","city":"Miami","email":"morgan@example.com"};   -- {"id":"morgan"}
PUT users:ana {"name":"Ana","city":"Tampa","email":"ana@example.com"};            -- {"id":"ana"}
PUT users:lee {"name":"Lee","city":"Miami"};                                      -- {"id":"lee"}
PUT projects:docs {"name":"Docs","owner":"morgan","city":"Miami"};                -- {"id":"docs"}
PUT projects:api {"name":"API","owner":"ana","city":"Miami"};                     -- {"id":"api"}
PUT projects:web {"name":"Web","owner":"morgan"};                                 -- {"id":"web"}
PUT signups:1 {"email":"ana@example.com","plan":"team"};                          -- {"id":"1"}
```

From the record that holds the id to the record it names:

```sql
SELECT p.name, u.name AS owner FROM projects p JOIN users u ON u.id = p.owner ORDER BY p.name;
-- {"p.name":"API","owner":"Ana"}
-- {"p.name":"Docs","owner":"Morgan"}
-- {"p.name":"Web","owner":"Morgan"}
```

The other way round, from a record to the records that name it:

```sql
SELECT u.name, p.name AS project FROM users u JOIN projects p ON p.owner = u.id
ORDER BY u.name, p.name;
-- {"u.name":"Ana","project":"API"}
-- {"u.name":"Morgan","project":"Docs"}
-- {"u.name":"Morgan","project":"Web"}
```

On a field that is not an id on either side:

```sql
SELECT u.name, s.plan FROM users u JOIN signups s ON s.email = u.email;
-- {"u.name":"Ana","s.plan":"team"}

SELECT u.name, p.name AS project FROM users u JOIN projects p ON p.city = u.city
ORDER BY u.name, p.name;
-- {"u.name":"Lee","project":"API"}
-- {"u.name":"Lee","project":"Docs"}
-- {"u.name":"Morgan","project":"API"}
-- {"u.name":"Morgan","project":"Docs"}
```

Several joins, a collection joined to itself, and an aggregate over a join:

```sql
SELECT u.name, p.name AS project, s.plan
FROM users u JOIN projects p ON p.owner = u.id JOIN signups s ON s.email = u.email;
-- {"u.name":"Ana","project":"API","s.plan":"team"}

SELECT a.name, b.name AS neighbour FROM users a JOIN users b ON b.city = a.city
WHERE a.id != b.id ORDER BY a.name;
-- {"a.name":"Lee","neighbour":"Morgan"}
-- {"a.name":"Morgan","neighbour":"Lee"}

SELECT u.name, count(*) AS projects FROM users u JOIN projects p ON p.owner = u.id
GROUP BY u.name ORDER BY u.name;
-- {"u.name":"Ana","projects":1}
-- {"u.name":"Morgan","projects":2}
```

The `ON` clause holds the equality the join is made through; other conditions follow it
with `AND` or go in `WHERE`, which is the same thing in an inner join:

```sql
SELECT u.name, p.name AS project FROM users u JOIN projects p ON p.owner = u.id
WHERE p.city = 'Miami' ORDER BY p.name;
-- {"u.name":"Ana","project":"API"}
-- {"u.name":"Morgan","project":"Docs"}

SELECT u.name, p.name AS project FROM users u JOIN projects p ON p.owner = u.id AND p.city = 'Miami'
ORDER BY p.name;
-- {"u.name":"Ana","project":"API"}
-- {"u.name":"Morgan","project":"Docs"}

SELECT u.name FROM users u JOIN projects p ON p.city > u.city;
-- error: DB_ERR_SYNTAX: JOIN ... ON requires an equality condition
```

`LEFT JOIN` keeps every row of the sources before it; where nothing matches, the joined
collection's fields, its `id` included, are `NULL`. A condition in its `ON` is part of the
match, so a record that fails it is no match and the row stays:

```sql
SELECT u.name, p.name AS project FROM users u LEFT JOIN projects p ON p.owner = u.id
ORDER BY u.name, p.name;
-- {"u.name":"Ana","project":"API"}
-- {"u.name":"Lee","project":null}
-- {"u.name":"Morgan","project":"Docs"}
-- {"u.name":"Morgan","project":"Web"}

SELECT u.name, p.name AS project FROM users u LEFT JOIN projects p ON p.owner = u.id AND p.city = 'Miami'
ORDER BY u.name, p.name;
-- {"u.name":"Ana","project":"API"}
-- {"u.name":"Lee","project":null}
-- {"u.name":"Morgan","project":"Docs"}

SELECT u.name FROM users u LEFT JOIN projects p ON p.owner = u.id WHERE p.id IS NULL;
-- {"u.name":"Lee"}
```

"Records that have no related record" can also be asked with `NOT EXISTS`
([subqueries](query-language.md#reading-the-outer-row)); to join against totals or a filtered
set, join a query ([queries as sources](query-language.md#queries-as-sources)):

```sql
SELECT u.name FROM users u WHERE NOT EXISTS (SELECT 1 FROM projects p WHERE p.owner = u.id);
-- {"u.name":"Lee"}

SELECT u.name, c.n FROM users u
JOIN (SELECT owner, count(*) AS n FROM projects GROUP BY owner) AS c ON c.owner = u.id
ORDER BY u.name;
-- {"u.name":"Ana","c.n":1}
-- {"u.name":"Morgan","c.n":2}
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
WHERE u.id = 'ana';
-- {"u.name":"Ana","project":"API"}
```

When the field is a foreign key, declaring it as a reference
(`owner REF users`, [schemas](schemas.md#references)) does both jobs: the database checks the
ids, and joins, conditions and subqueries on the field need no index.

## Graph edges

An edge has a type and a direction. Create one with `LINK`, remove it with `UNLINK`.

```sql
PUT users:ada {"name":"Ada"};                         -- {"id":"ada"}
PUT users:bo  {"name":"Bo"};                          -- {"id":"bo"}
PUT users:cy  {"name":"Cy"};                          -- {"id":"cy"}
LINK users:ada ->follows-> users:bo;                  -- (no rows)
LINK users:bo  ->follows-> users:cy;                  -- (no rows)
```

Both records must exist: a missing one fails with `DB_ERR_NOT_FOUND` (`source record not
found`, `target record not found`). Linking the same pair twice with the same type has no
further effect. Deleting either record removes its edges.

### Traverse

A traversal is a source in `FROM`, so it takes `WHERE`, `ORDER BY` and `LIMIT` like a
collection does. With the edges above:

```sql
SELECT name FROM users:ada->follows;                 -- who Ada follows
-- {"name":"Bo"}
SELECT name FROM users:ada->follows->follows;        -- two hops
-- {"name":"Cy"}
SELECT name FROM users:cy<-follows;                  -- who follows Cy (reverse)
-- {"name":"Bo"}
SELECT name FROM users:ada->follows DEPTH 5 ORDER BY name;   -- everyone reachable within 5 hops
-- {"name":"Bo"}
-- {"name":"Cy"}
```

| Source | Meaning |
| --- | --- |
| `users:ada->follows` | records Ada links to over `follows` |
| `users:ada->follows->owns` | two hops, different types |
| `users:cy<-follows` | records that link to Cy over `follows` |
| `users:ada->*` | one hop over any edge type |
| `users:ada->follows DEPTH 5` | up to five hops, each record once (the start too, when a cycle leads back to it) |
| `?->follows`, `?<-follows` | the start record as a parameter: an address (`'users:ada'`) or `{"collection":"users","id":"ada"}` |

### Remove an edge

```sql
UNLINK users:ada ->follows-> users:bo;               -- (no rows)
SELECT name FROM users:ada->follows;                 -- (no rows)
```

Unlinking an edge that is not there fails with `DB_ERR_NOT_FOUND`.

### Examples

With the users and projects of [join on a field](#join-on-a-field):

```sql
LINK users:morgan ->owns-> projects:docs;             -- (no rows)
LINK users:morgan ->owns-> projects:web;              -- (no rows)
LINK users:ana ->owns-> projects:api;                 -- (no rows)
LINK users:lee ->follows-> users:morgan;              -- (no rows)
LINK users:lee ->follows-> users:ana;                 -- (no rows)

-- the first 20 projects a user owns, by name
SELECT id, name FROM users:morgan->owns ORDER BY name LIMIT 20;
-- {"id":"docs","name":"Docs"}
-- {"id":"web","name":"Web"}

-- projects in Miami owned by people Lee follows, except one
SELECT name FROM users:lee->follows->owns WHERE city = 'Miami' AND id != 'docs';
-- {"name":"API"}
```

The start record from a parameter, in Node:

```js
db.query("SELECT name FROM ?->owns ORDER BY name", ["users:morgan"]);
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
