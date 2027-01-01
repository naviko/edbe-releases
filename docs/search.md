# Search

**edbe 0.1.11 (Alpha)**

[SQL cookbook](query-cookbook.md) · [Field types and indexes](field-types.md)

edbe searches in three ways, each with its own index and query function. All three combine
with ordinary filters, joins and permissions in the same `SELECT`.

| Search | Index | Query | Use it for |
| --- | --- | --- | --- |
| Full text | `CREATE TEXT INDEX` | `match(field, 'query')`, `rank()` | search boxes, documentation, product catalogues |
| Similarity | `CREATE TEXT INDEX ... TRIGRAM` | `similar(field, 'text')` | typo-tolerant name lookup, deduplication |
| Vectors | `CREATE VECTOR INDEX` | `distance(field, [...])` | semantic search, recommendations, retrieval for LLM prompts |

Every query also works without an index and finds the same records; the index saves reading
the whole collection. Two settings belong to an index, so without one their defaults apply:
`match()` compares words exactly (an index's `LANGUAGE en` also matches word forms), and
`distance()` is cosine (an index's `METRIC` decides).

## Full-text search

```sql
PUT articles:1 {"title":"Deploying edbe","body":"Deploy the library with your application. No server to run.","status":"published"};
-- {"id":"1"}
PUT articles:2 {"title":"Backups","body":"Copy a consistent snapshot while the application keeps running.","status":"published"};
-- {"id":"2"}
PUT articles:3 {"title":"Search","body":"Ranked full text search with phrases and prefixes.","status":"draft"};
-- {"id":"3"}

CREATE TEXT INDEX articles_text ON articles(title, body) LANGUAGE en;
-- (no rows)

SELECT id, title FROM articles
WHERE match(body, 'deploy application')
ORDER BY rank() DESC;
-- {"id":"1","title":"Deploying edbe"}
```

`LANGUAGE en` matches word forms (`deploy` finds `deploying`); `LANGUAGE none` matches words
exactly. Matching ignores case. An index may cover several string fields and arrays of
strings. A record is searchable as soon as it is written.

### Query syntax

| Query | Matches |
| --- | --- |
| `deploy application` | records with every term |
| `"full text"` | the words next to each other, in order |
| `snap*` | words starting with `snap` |
| `application -server` | `application` but not `server` |

```sql
SELECT id, title FROM articles WHERE match(body, '"full text"');      -- {"id":"3","title":"Search"}
SELECT id, title FROM articles WHERE match(body, 'snap*');            -- {"id":"2","title":"Backups"}
SELECT id FROM articles WHERE match(body, 'application -server');     -- {"id":"2"}
```

`match()` is false, never null, on a record without the field, so `NOT match(...)` includes
such records.

### Ranking

`rank()` is the relevance score of the current row (0 in a query without `match()`). Sort by
it, and select it when you want to show or threshold scores:

```sql
SELECT id, title, rank() AS score FROM articles
WHERE match(title, 'deploying')
ORDER BY score DESC LIMIT 5;
-- {"id":"1","title":"Deploying edbe","score":0.9201176761402992}
```

### Combine with filters

```js
db.query(
  "SELECT id, title, rank() AS score FROM articles WHERE match(body, ?) AND status = ? ORDER BY rank() DESC LIMIT 20",
  ["application", "published"]
);
// [ { id: "2", title: "Backups", score: 0.4762889675268821 },
//   { id: "1", title: "Deploying edbe", score: 0.4409112450420793 } ]
```

## Similarity search

A trigram index finds strings that look alike, so `K1T21R3N4` finds `K1T24R3N4`.

```sql
PUT people:1 {"name":"K1T24R3N4"};                -- {"id":"1"}
PUT people:2 {"name":"C1T24R3N4"};                -- {"id":"2"}
PUT people:3 {"name":"K4V3N"};                    -- {"id":"3"}

CREATE TEXT INDEX people_name_sim ON people(name) TRIGRAM;
-- (no rows)

SELECT name, similar(name, 'K1T21R3N4') AS score FROM people ORDER BY score DESC LIMIT 2;
-- {"name":"K1T24R3N4","score":0.5384615384615384}
-- {"name":"C1T24R3N4","score":0.25}

SELECT name FROM people WHERE similar(name, 'K1T21R3N4') > 0.3;
-- {"name":"K1T24R3N4"}
```

`similar()` returns a score from 0 (nothing in common) to 1 (identical). A trigram index covers
one field; naming several is `DB_ERR_INVALID_ARG`. A record whose field is missing, null or not
text scores 0. The index serves `WHERE similar(...) > c` (or `>= c` with `c` above 0); a bound
that also admits a score of 0, such as `>= 0`, matches every record.

## Vector search

Store embeddings from your model as arrays of numbers, index them, and order by distance.

```sql
PUT docs:1 {"title":"Cats","lang":"en","embedding":[0.9,0.1,0.0]};       -- {"id":"1"}
PUT docs:2 {"title":"Dogs","lang":"en","embedding":[0.8,0.2,0.1]};       -- {"id":"2"}
PUT docs:3 {"title":"Stocks","lang":"de","embedding":[0.0,0.1,0.9]};     -- {"id":"3"}

CREATE VECTOR INDEX docs_embedding ON docs(embedding) DIMS 3 METRIC cosine;
-- (no rows)

SELECT title FROM docs ORDER BY distance(embedding, [1.0, 0.0, 0.0]) LIMIT 2;
-- {"title":"Cats"}
-- {"title":"Dogs"}

SELECT title FROM docs WHERE lang = 'de' ORDER BY distance(embedding, [1.0, 0.0, 0.0]) LIMIT 2;
-- {"title":"Stocks"}
```

| Option | Meaning |
| --- | --- |
| `DIMS n` | the vector length; must match your embedding model |
| `METRIC cosine` (default), `l2`, `dot` | how distance is measured; smaller is closer |
| `LISTS k` | approximate search over `k` partitions, for large collections. Without it, search is exact |

With `LISTS`, pass how many partitions to probe as a third argument,
`distance(embedding, ?, 8)`: more is more accurate and slower.

The partitions are learned from the vectors there are. An index created on fewer records than
`LISTS` (an empty collection, say) searches exactly until `ANALYZE` finds at least `LISTS`
vectors and trains it; `ANALYZE` trains it again once the collection has doubled since. `EXPLAIN`
shows which: `VectorScan v (distance [1,0,0], ivf untrained: exact)` before, `(..., ivf)` after.
`REINDEX name` rebuilds the index now.

```sql
CREATE VECTOR INDEX v ON docs(embedding) DIMS 3 LISTS 2;   -- docs is empty: untrained, exact
PUT docs:1 {"embedding":[1,0,0]}; PUT docs:2 {"embedding":[0,1,0]};
ANALYZE;                                                   -- two vectors for two lists: trained
SELECT id FROM docs ORDER BY distance(embedding, [1,0,0], 2) LIMIT 1;
-- {"id":"1"}
```

`ORDER BY distance(...)` returns only records that have a vector; `distance()` of a record
without one is `NULL`. A query vector of another length than the index's `DIMS` is
`DB_ERR_INVALID_ARG`. Once a vector index exists, a write whose field is present, not null,
and not an array of exactly `DIMS` numbers is refused:

```sql
PUT docs:4 {"title":"Bad","embedding":[1,2]};
-- error: DB_ERR_SCHEMA: field embedding must be an array of 3 numbers (vector index docs_embedding)
```

Pass the query vector as a parameter from your application:

```js
db.query(
  "SELECT id, title FROM docs WHERE lang = ? ORDER BY distance(embedding, ?) LIMIT 5",
  ["en", [1.0, 0.0, 0.0]]
);
// [ { id: "1", title: "Cats" }, { id: "2", title: "Dogs" } ]
```

## Search and permissions

Search results respect the reader's policies: a handle restricted to its own records only
finds its own records, and searching a field the label may not select is `DB_ERR_DENIED`. See
[permissions](permissions.md).

## Index reference

The exact statement forms are in the [query language reference](query-language.md#create-text-index-name-on-collectionpath-language-ennone-trigram).
