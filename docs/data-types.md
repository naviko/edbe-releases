# Data types

**edbe 0.1.10 (Alpha)**

[SQL cookbook](query-cookbook.md) · [Field types and indexes](field-types.md)

An edbe document can contain JSON strings, numbers, booleans, nulls, arrays and objects.
Queries read document fields by name. Nested objects and arrays use paths such as
`address.city` and `tags[0]`.

## Values in documents

| Value | JSON example | Usage |
| --- | --- | --- |
| String | `"A101"` | Names, text, identifiers and formatted dates |
| Integer number | `42` | Counts, quantities and whole-number values |
| Fractional number | `19.95` | Measurements and fractional values |
| Boolean | `true`, `false` | Flags; distinct from the strings `"true"` and `"false"` |
| Null | `null` | An explicitly empty value |
| Array | `["docs", "api"]` | Lists; read an element with `tags[0]` |
| Object | `{"city":"P-00001"}` | Nested fields; read with `address.city` |

```sql
INSERT INTO products (id, doc) VALUES ('notebook', {
  "name":"Notebook",
  "quantity":42,
  "price":19.95,
  "available":true,
  "description":null,
  "tags":["office","paper"],
  "dimensions":{"width":15,"height":21}
});
-- {"id":"notebook"}

SELECT id, name, quantity, available, tags[0] AS category,
       dimensions.width AS width
FROM products WHERE id = 'notebook';
-- {"id":"notebook","name":"Notebook","quantity":42,"available":true,"category":"office","width":15}
```

## Strings and SQL literals

JSON strings use double quotes. SQL string literals use single quotes, with `''` for a quote
inside:

```sql
SELECT name FROM products WHERE name = 'Notebook';                     -- {"name":"Notebook"}
UPDATE products SET name = 'A101''s notebook' WHERE id = 'notebook';   -- {"affected":1}
```

Use parameters for application values so quotes and other characters need no escaping:

```js
db.query("SELECT id, name FROM products WHERE name = ?", ["A101's notebook"]);
// [ { id: "notebook", name: "A101's notebook" } ]
```

## Numbers and precision

Numbers compare numerically and exactly, at any size, through indexes and scans alike: `2`
equals `2.0`, and `9007199254740993` is greater than `9007199254740992.0` although no double
holds the first. The number `42` and the string `"42"` are different values. Record id
comparisons have their own rules, described in [Record ids](record-ids.md#comparing-ids).

JavaScript numbers represent integers exactly only between `-9007199254740991` and
`9007199254740991`, and a larger integer in a row reaches JavaScript rounded. Use strings for
larger exact identifiers or values that must survive a round trip through JavaScript. A
`BigInt` can be bound as a query parameter (from -2^63 to 2^64 - 1) but cannot be
stored in a document from JavaScript.

Fractional numbers use floating-point arithmetic. For exact currency amounts, a common
application representation is an integer in the smallest currency unit, such as
`{"price_cents":1995}`, within the client's exact integer range.

### Arithmetic

Integers are 64-bit. Arithmetic on two integers gives an integer (`7 / 2` is `3`); with a
fraction on either side it is floating point. The other rules are SQLite's:

| Situation | Result |
| --- | --- |
| an integer `+`, `-`, `*` or negation whose result does not fit 64 bits | the floating-point result, approximate from there on; it never wraps around |
| `SUM` over integers whose total does not fit 64 bits | an error: `DB_ERR_INVALID_ARG`, `integer overflow in SUM` |
| `AVG` over the same integers | a floating-point number |
| a division or `%` by zero | `NULL` |
| a result that is not a finite number (`1e308 * 10`), in an expression or in `SUM` / `AVG` | `NULL` |
| arithmetic on a value that is not a number | `NULL` |
| a parameter bound to `NaN`, `Infinity` or `-Infinity` | `NULL` |

```sql
PUT counters:a {"hits":9223372036854775807,"rate":1e308,"n":7};    -- {"id":"a"}
PUT counters:b {"hits":1,"rate":1e308,"n":2};                      -- {"id":"b"}

SELECT hits - 1 AS below, hits + 1 AS above, hits * 2 AS twice FROM counters WHERE id = 'a';
-- {"below":9223372036854775806,"above":9.223372036854776e+18,"twice":1.8446744073709552e+19}

SELECT n / 2 AS half, n / 2.0 AS exact, n / 0 AS by_zero, rate * 10 AS too_large
FROM counters WHERE id = 'a';
-- {"half":3,"exact":3.5,"by_zero":null,"too_large":null}

SELECT sum(n) AS n, sum(rate) AS rate FROM counters;
-- {"n":9,"rate":null}

SELECT sum(hits) AS total FROM counters;
-- error: DB_ERR_INVALID_ARG: integer overflow in SUM

SELECT avg(hits) AS mean FROM counters;
-- {"mean":4.611686018427388e+18}

SELECT sum(hits * 1.0) AS total FROM counters;
-- {"total":9.223372036854776e+18}
```

When a total can pass 64 bits, ask for an approximate one with `SUM(hits * 1.0)`, as above, or
add the values in your application for an exact one.

A document never holds an infinity or a NaN, and no row returns one. A `NaN` or an infinity
inside a document is stored as `null` from every SDK (from JavaScript, as `JSON.stringify`
writes it):

```js
db.query("SELECT ? AS a, ? AS b, ? AS c FROM counters WHERE id = 'a'", [NaN, Infinity, 1.5]);
// [ { a: null, b: null, c: 1.5 } ]

db.put("readings:1", { values: [1, NaN], peak: Infinity });    // undefined
db.get("readings:1");
// { id: "1", peak: null, values: [ 1, null ] }
```

### Text

Strings are UTF-8. Text that is not (in a statement, a parameter, the id of a record being
written or a document) is refused when it arrives: a statement with `DB_ERR_SYNTAX` (`the
statement is not valid UTF-8`) and the position of the first invalid byte, anything else
with `DB_ERR_INVALID_ARG`. Send arbitrary bytes as a bytes
value, which is returned as a hexadecimal string:

```python
list(db.query("SELECT ? AS raw FROM counters WHERE id = 'a'", b"\xff\x01"))
# [{"raw": "ff01"}]
```

## Null and missing fields

A document can contain an explicit null, or omit a field. Queries treat a missing field as
`NULL`; test it with `IS NULL` or `IS NOT NULL`. `UPDATE ... SET field = NULL` removes the
field from the document; an explicit null is written by inserting or replacing the document.

```sql
SELECT id FROM products WHERE description IS NULL;                -- {"id":"notebook"}
SELECT id FROM products WHERE color IS NULL;                      -- {"id":"notebook"}
UPDATE products SET description = NULL WHERE id = 'notebook';     -- {"affected":1}
```

## Arrays and objects

Read array elements by zero-based index and nested object fields by name. The `any`
function tests array elements:

```sql
SELECT id FROM products WHERE any(tags, '=', 'office');               -- {"id":"notebook"}
SELECT dimensions.width AS width FROM products WHERE id = 'notebook'; -- {"width":15}
UPDATE products SET dimensions.width = 16 WHERE id = 'notebook';      -- {"affected":1}
```

A value sits inside at most 128 containers, the document counting as one. A deeper document
is refused with `DB_ERR_LIMIT`, and so is an `UPDATE ... SET` that would nest a document
deeper. See [SQL & query syntax](query-language.md) for expressions and functions.

## Dates and times

There is no date type: store dates and timestamps as strings or numbers, in one
representation throughout, for example:

```json
{"created_at":"2026-11-05T12:00:00Z","due_date":"2026-11-30"}
```

Timestamp strings sort chronologically only when they share one UTC format and
fractional-second precision. `NOW()` returns the current time as such a string, in
milliseconds (`"2026-11-11T18:07:08.540Z"`). Alternatively, store a numeric epoch time with
an agreed unit.

## Record IDs

The `id` column is the record's bare identifier: a string in `UUID` and `STRING`
collections, a number in `INTEGER` ones. `SELECT collection, id FROM products` adds the
collection. A stored document field named `id` is read as `doc.id`. See
[Record ids](record-ids.md) for generated ids, addresses and how ids compare.
