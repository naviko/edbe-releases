# Field types and indexes

**edbe 0.1.10 (Alpha)**

An edbe collection holds documents. A declared field is the equivalent of a typed
column. You can declare just the fields you need to validate, or add `STRICT` to
reject undeclared fields. A query can project a stored field, a nested path or
a calculated value. Start with the [city guide dataset](query-cookbook.md#shared-setup)
to try the expressions below.

## All field declarations

The predicate column gives a condition for `WHERE`. Bind the question marks using
your SDK. The field type and the kind of index are separate choices.

| Declaration | Accepted value and typical use | Predicate | Index choice |
| --- | --- | --- | --- |
| `TEXT` or `STRING` | Text such as a name or code | `name = ?` or `name LIKE 'Hill%'` | Ordinary for equality and prefixes, unique for a code, text for words, trigram for spelling |
| `ENCRYPTED` | Text automatically encrypted with the database key | `hint = ?` | No index, `UNIQUE` or `CHECK` on this field. Narrow by another indexed field first. |
| `INTEGER` or `INT` | Whole number from −9,007,199,254,740,991 to 9,007,199,254,740,991, including values such as `2.0` | `fee BETWEEN ? AND ?` | Range, composite or partial. Use integer minor units for money with fixed precision. |
| `NUMBER`, `FLOAT` or `REAL` | Whole or fractional number such as latitude | `lat >= ? AND lat <= ?` | Range. Keep calculations out of the initial range test. |
| `BOOL` or `BOOLEAN` | JSON `true` or `false` | `live = true` | A partial index on another field can suit a frequent search over a small subset. |
| `OBJECT` or `JSON` | Object such as `{"seats":18}` | `details.seats >= ?` | Index the exact nested path. Declare `details.seats INTEGER` to check its type too. |
| `ARRAY` | Ordered JSON list of tags, samples or numbers | `any(tags, '=', ?)` or `tags[0] = ?` | For member ids use a reference array. For embeddings use a vector index. An ordinary index on the array does not create one entry per element. |
| `ANY` | Any document value, including different shapes on different records | `extra IS NOT NULL` | Extract a consistently typed field for frequent ordering or range tests. |
| `REF members` | A single existing member id such as `"a01"` | `host = ?` | The reference already supports lookups, joins and subqueries. |
| `REF members[]` | A list of existing ids such as `["a01","b01"]` | `any(helpers, '=', ?)` | Reference membership is available without a second index. |

Fields are optional and nullable unless declared `NOT NULL`. A missing field and
an explicit null both satisfy `IS NULL`. `DEFAULT` fills a missing field on insert
or full replacement. It leaves an explicit null alone. Pair `CHECK` with `NOT NULL`
if the field must always exist. `UNIQUE` applies to scalar values. See
[constraints and deletion rules](schemas.md) for what happens on rejected writes
and how `RESTRICT`, `CASCADE`, `SET NULL` and `REMOVE` affect references.

## Ids, dates, bytes and coordinates

| Need | Representation | Query or write rule |
| --- | --- | --- |
| Generated text id | `ID UUID` (default) | Omit the id for UUIDv7. Explicit text is allowed. |
| Auto-increment numeric id | `ID INTEGER START 100` | Bind a number. Explicit ids are whole numbers from zero through 9,007,199,254,740,991. |
| Natural key | `ID STRING` | Supply the id on every insert. The key `places:pier` has the bare id `'pier'`. |
| Calendar date | `TEXT` with fixed-width `YYYY-MM-DD` | Use an inclusive start and exclusive end. See [date queries](query-cookbook.md#text-numbers-and-dates). |
| Timestamp | Uniform UTC text or a numeric epoch with one agreed unit | Use the same offset, precision and format throughout an indexed field. |
| Binary value | The SDK's bytes binding, e.g. `DB_TYPE_BYTES` in C | Use a parameter. [Native value tags](c-api.md#value-types) describe bound and returned data. They are separate from schema declarations. |
| Location | Two `NUMBER` fields with range checks | Filter a conservative rectangle, then compute distance. See [map queries](query-cookbook.md#latitude-longitude-and-nearby-places). |
| Embedding | An `ARRAY` of numbers with a matching vector index | Use a fixed model, dimension and metric. See [vector queries](query-cookbook.md#vector-retrieval). |
| Many-to-many relationship | A `REF` array or named edges created with `LINK` | Choose edges for reverse traversal or multi-hop paths. See [graph queries](query-cookbook.md#graph-traversal). |

For a working example see [auto-increment and unique constraints](query-cookbook.md#auto-increment-and-unique-constraints).

`id` is indexed automatically. In a projection `doc.id` addresses a user field
called `id`. For stable pagination keep the same sort keys in the continuation
condition, including the tie breaker. See [record ids](record-ids.md) and
[the paging recipes](query-cookbook.md#read-documents-and-page-results).

## Choosing an index

The declarations below use the cookbook's collections. Its setup already creates
the named indexes in the first block. Use these as patterns when designing your own schema.

```sql
CREATE INDEX by_lat ON places(lat);
CREATE INDEX by_seats ON places(details.seats);
CREATE INDEX by_area_fee ON places(area, fee);
CREATE INDEX open_price ON places(fee) WHERE live = true;
CREATE TEXT INDEX words ON places(name);
CREATE TEXT INDEX spelling ON places(name) TRIGRAM;
CREATE VECTOR INDEX interests ON places(embedding) DIMS 3 METRIC cosine;
```

| Query shape | Why this index |
| --- | --- |
| `lat BETWEEN ? AND ?` | A scalar range on `by_lat` reduces candidates for a longitude filter. |
| `details.seats >= ?` | `by_seats` indexes the nested value directly. |
| `area = ? AND fee <= ?` | `by_area_fee` leads with equality and then a range. A fee-only search cannot rely on that leading equality. |
| `live = true AND fee < ?` | `open_price` contains only live venues. Keep the eligibility condition literal so the planner can prove that the partial index covers the query. |
| `match(name, ?) ORDER BY rank() DESC` | `words` supports token, phrase and prefix search. Use `LANGUAGE en` for English word forms. |
| `similar(name, ?) > 0.3` | `spelling` is a one-field trigram index. Higher scores indicate closer spelling. |
| `ORDER BY distance(embedding, ?) LIMIT 10` | `interests` ranks by cosine distance. Lower is closer. Other metrics are `l2` and `dot`. `LISTS` enables approximate search once trained. |

### Unique and partial indexes

On a fresh collection a unique composite index can stop two active reservations
for one seat and date. Cancelling a booking removes it from the index. The old
record remains available for reporting.

```sql
CREATE COLLECTION bookings ID INTEGER (
  seat TEXT NOT NULL, day TEXT NOT NULL, active BOOL NOT NULL DEFAULT true
);
CREATE UNIQUE INDEX reserved ON bookings(day, seat) WHERE active = true;
INSERT INTO bookings (day, seat) VALUES ('2026-04-04', 'B7');
UPDATE bookings SET active = false WHERE id = 1;
INSERT INTO bookings (day, seat) VALUES ('2026-04-04', 'B7');
SELECT id FROM bookings
WHERE active = true AND day = '2026-04-04' AND seat = 'B7';
-- {"id":2}
```

Another active booking with that pair fails with `DB_ERR_CONFLICT`. A partial
predicate can combine up to 16 constant comparisons using `AND`. See the
[allowed conditions and planner rules](query-language.md#schema).

## Verify and maintain an index

1. Run `EXPLAIN SELECT ...` before and after creating the index. Check which
   predicates appear as filters. [Compare seven plans](query-cookbook.md#plans-and-index-selection).
2. Run `ANALYZE SELECT ...` for actual row counts and timing. Use representative data.
   A tiny fixture is useful for correctness but cannot predict production costs.
3. After a bulk load run `ANALYZE;` to refresh collection statistics and train
   eligible approximate vector indexes. `REINDEX interests;` rebuilds that named index.
4. Remove an unused index with `DROP INDEX name;` after checking its role in
   uniqueness and the plans of other queries. Every extra index adds work on writes.

[SQL cookbook](query-cookbook.md) · [Query reference](query-language.md) · [Performance](performance.md) · [SDKs](README.md#language-sdks)
