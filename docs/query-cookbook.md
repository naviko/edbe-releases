# SQL query cookbook

**edbe 0.1.10 (Alpha)**

Choose from 228 SQL examples with expected results. Each everyday task uses its own
collections. Pick a group and run its blocks in order on a fresh database.
For the larger examples, load the
[shared setup](#shared-setup) once, then jump to any city guide recipe.

The comments show expected rows or the error deliberately triggered by an example.
Run each block separately so you can continue after an expected error. The data is
fictional. In application code bind values with `?` and choose field and collection names
from a fixed list. Use your SDK's query method when you need an id or affected count.
For a script with several statements the example shows the last result.

## Everyday database tasks

| I want to… | Start here |
| --- | --- |
| Create a collection, generate numeric ids, set defaults, reject duplicates | [Auto-increment and unique constraints](#auto-increment-and-unique-constraints) |
| Save settings by key, upsert, patch a field, check existence or delete | [Key-value storage](#key-value-storage) |
| Reserve stock, increment a counter, prevent an old edit from overwriting a new one | [Conditional updates](#conditional-updates) |
| Keep history, archive a row, restore it, enforce one active booking | [Soft deletes and unique indexes](#soft-deletes-and-unique-indexes) |
| Commit related writes, roll back a transfer, read consistent balances | [Transactions](#transactions) |
| Connect line items to orders, join records and control deletes | [References and joins](#references-and-joins) |
| Add, follow, reverse and remove links, find friends of friends | [Graph basics](#graph-basics) |
| Import records, deduplicate retries, read a batch, purge expired keys | [Batches and expiration](#batches-and-expiration) |
| Add a field and index, backfill it and enforce a rule | [Evolving a collection](#evolving-a-collection) |
| Build a search box, tolerate typos, find similar items | [Text and vector search](#text-and-vector-search) |
| Claim a task once, retry failed work and mark it complete | [A work queue](#a-work-queue) |
| Bind user input, restrict records by user and handle errors | [Application code](#application-code) |
| Sort and paginate a list, filter rows or get a distinct set | [Read documents and page results](#read-documents-and-page-results) |
| Work with strings, date ranges, missing fields or tags | [Text and dates](#text-numbers-and-dates) and [nested data](#nested-fields-arrays-and-references) |
| Build a dashboard, group totals or rank rows | [Grouped reports](#joins-and-grouped-reports) and [window functions](#window-functions) |
| Find nearby places or combine graph, vector and location filters | [Map queries](#latitude-longitude-and-nearby-places) and [combined queries](#combine-graph-search-location-and-reports) |
| Check an index, write a subquery or encrypt a value | [All city guide recipes](#find-a-recipe) |

For a first application, see [open a database](getting-started.md) and
[examples in each SDK](README.md#language-sdks). The [query reference](query-language.md)
and [field types and indexes](field-types.md) cover syntax and storage choices.

### Auto-increment and unique constraints

Choose `ID INTEGER` for auto-increment starting at 1. Add `START` for a custom first
number. The counter belongs to the collection's `id`. An ordinary `INTEGER` field
gets a number only if you supply one or declare a default.

```sql
CREATE COLLECTION accounts ID INTEGER START 1000 STRICT (
  email TEXT NOT NULL UNIQUE,
  plan TEXT DEFAULT 'basic',
  credits INTEGER NOT NULL DEFAULT 0 CHECK (credits >= 0)
);
```

**1. Create an account and get the generated id**

```sql
INSERT INTO accounts (email) VALUES ('a01@example.invalid');
-- {"id":1000}
```

**2. Read the default values**

```sql
SELECT id, plan, credits FROM accounts WHERE id = 1000;
-- {"id":1000,"plan":"basic","credits":0}
```

**3. Reject a duplicate email**

Let the constraint decide which concurrent insert wins. A separate lookup before
the insert can race with another writer.

```sql
INSERT INTO accounts (email) VALUES ('a01@example.invalid');
-- DB_ERR_CONFLICT
```

**4. Check that the refused insert consumed no number**

```sql
INSERT INTO accounts (email, credits) VALUES ('b02@example.invalid', 8);
-- {"id":1001}
```

**5. Reject a negative balance**

```sql
UPDATE accounts SET credits = -1 WHERE id = 1001;
-- DB_ERR_CONSTRAINT
```

**6. Find the account by its unique value**

```sql
SELECT id, credits FROM accounts WHERE email = 'b02@example.invalid';
-- {"id":1001,"credits":8}
```

**7. Delete a row and inspect the affected count**

```sql
DELETE FROM accounts WHERE id = 1001;
-- {"affected":1}
```

**8. Generate a new id after a delete**

```sql
PUT accounts {"email":"c03@example.invalid"};
-- {"id":1002}
```

Committed numbers stay consumed after a delete. An explicit id above the counter
advances it. Avoid calculating `max(id) + 1`. For automatic UUIDs use `ID UUID`
or omit the id declaration. For application keys use `ID STRING`.
See [how the counter works](record-ids.md#integer-counters).

### Key-value storage

Use `collection:key` for a direct lookup. Use just the key in an `id` comparison.
An explicit `PUT` creates the record or replaces its entire document.

```sql
CREATE COLLECTION prefs ID STRING;
```

**9. Save a document under a known key**

```sql
PUT prefs:a01 {"theme":"dark","alerts":{"email":true},"zoom":125};
-- {"id":"a01"}
```

**10. Get it by key**

```sql
GET prefs:a01;
-- {"id":"a01","alerts":{"email":true},"theme":"dark","zoom":125}
```

**11. Check whether a key exists**

```sql
SELECT count(*) AS found FROM prefs WHERE id = 'a01';
-- {"found":1}
```

**12. Patch a nested setting and keep the other fields**

```sql
UPDATE prefs SET alerts.email = false WHERE id = 'a01';
GET prefs:a01;
-- {"id":"a01","alerts":{"email":false},"theme":"dark","zoom":125}
```

**13. Upsert a complete replacement**

The omitted `alerts` and `zoom` fields disappear. Use `UPDATE` to preserve them.

```sql
PUT prefs:a01 {"theme":"light"};
GET prefs:a01;
-- {"id":"a01","theme":"light"}
```

**14. Create only if absent**

```sql
INSERT INTO prefs (id, doc) VALUES ('a01', {"theme":"dark"});
-- DB_ERR_EXISTS
```

**15. Remove a key and confirm it is gone**

```sql
DELETE prefs:a01;
SELECT count(*) AS found FROM prefs WHERE id = 'a01';
-- {"found":0}
```

**16. Handle a repeated delete**

```sql
DELETE prefs:a01;
-- DB_ERR_NOT_FOUND
```

A missing `GET` yields no row. For an idempotent delete, use `DELETE FROM prefs
WHERE id = ?` and accept an affected count of zero.

### Conditional updates

Put the guard and the change in one statement. Check the returned `affected` count
before telling a caller that a reservation or edit succeeded.

```sql
CREATE COLLECTION stock ID STRING (
  units INTEGER NOT NULL CHECK (units >= 0), revision INTEGER NOT NULL
);
```

**17. Create an inventory item**

```sql
PUT stock:q1 {"units":5,"revision":1};
-- {"id":"q1"}
```

**18. Reserve only when enough units remain**

```sql
UPDATE stock SET units = units - 3, revision = revision + 1
WHERE id = 'q1' AND units >= 3;
-- {"affected":1}
```

**19. Refuse an oversized reservation without an exception**

```sql
UPDATE stock SET units = units - 3, revision = revision + 1
WHERE id = 'q1' AND units >= 3;
-- {"affected":0}
```

**20. Reject a stale edit with an optimistic concurrency check**

```sql
UPDATE stock SET units = 20, revision = revision + 1
WHERE id = 'q1' AND revision = 1;
-- {"affected":0}
```

**21. Reload the current version**

```sql
SELECT units, revision FROM stock WHERE id = 'q1';
-- {"units":2,"revision":2}
```

**22. Increment a counter using the current value**

```sql
UPDATE stock SET units = units + 4, revision = revision + 1
WHERE id = 'q1' AND revision = 2;
-- {"affected":1}
```

### Soft deletes and unique indexes

A partial unique index enforces one active booking per room and day. Archived
records remain available. Omit the `WHERE` on the index to enforce uniqueness
across the entire collection.

```sql
CREATE COLLECTION bookings ID INTEGER (
  room TEXT NOT NULL, day TEXT NOT NULL, active BOOL NOT NULL DEFAULT true
);
CREATE UNIQUE INDEX one_booking ON bookings(room, day) WHERE active = true;
```

**23. Book a room**

```sql
INSERT INTO bookings (room, day) VALUES ('r1', '2026-04-04');
-- {"id":1}
```

**24. Prevent a double booking**

```sql
INSERT INTO bookings (room, day) VALUES ('r1', '2026-04-04');
-- DB_ERR_CONFLICT
```

**25. Archive the original booking**

```sql
UPDATE bookings SET active = false WHERE id = 1;
-- {"affected":1}
```

**26. Reuse the slot**

```sql
INSERT INTO bookings (room, day) VALUES ('r1', '2026-04-04');
-- {"id":2}
```

**27. Detect a conflict when restoring the original**

```sql
UPDATE bookings SET active = true WHERE id = 1;
-- DB_ERR_CONFLICT
```

**28. Restore the original after freeing the slot**

```sql
BEGIN;
UPDATE bookings SET active = false WHERE id = 2;
UPDATE bookings SET active = true WHERE id = 1;
COMMIT;
SELECT id FROM bookings WHERE room = 'r1' AND day = '2026-04-04' AND active = true;
-- {"id":1}
```

### Transactions

The examples use fixed, known keys. In an application begin a write transaction
through the SDK, check that **each** update affected one row and roll back on
any error or unexpected count. A successful statement matching zero rows does
not automatically cancel other statements. Acknowledge the transfer after commit.

```sql
CREATE COLLECTION wallets ID STRING (balance INTEGER NOT NULL CHECK (balance >= 0));
```

**29. Initialize two balances together**

```sql
BEGIN;
PUT wallets:a01 {"balance":10};
PUT wallets:b02 {"balance":0};
COMMIT;
SELECT id, balance FROM wallets ORDER BY id;
-- {"id":"a01","balance":10}
-- {"id":"b02","balance":0}
```

**30. Commit a transfer**

```sql
BEGIN;
UPDATE wallets SET balance = balance - 3 WHERE id = 'a01';
UPDATE wallets SET balance = balance + 3 WHERE id = 'b02';
COMMIT;
SELECT id, balance FROM wallets ORDER BY id;
-- {"id":"a01","balance":7}
-- {"id":"b02","balance":3}
```

**31. Read an uncommitted change and roll it back**

Submit these statements separately on the same handle. The shown row comes
from the read before rollback.

```sql
BEGIN;
UPDATE wallets SET balance = balance - 2 WHERE id = 'a01';
SELECT balance FROM wallets WHERE id = 'a01';
ROLLBACK;
-- {"balance":5}
```

**32. Verify the rollback**

```sql
GET wallets:a01;
-- {"id":"a01","balance":7}
```

**33. Check the total on a single snapshot**

```sql
SELECT count(*) AS wallets_count, sum(balance) AS total FROM wallets;
-- {"wallets_count":2,"total":10}
```

**34. Detect an insufficient balance before crediting another wallet**

```sql
UPDATE wallets SET balance = balance - 20 WHERE id = 'a01' AND balance >= 20;
-- {"affected":0}
```

### References and joins

Use a reference when a child must have a valid parent. Here a line belongs to
one order and is deleted with it. For other policies see [reference rules](schemas.md#on-delete).

```sql
CREATE COLLECTION orders ID INTEGER (code TEXT NOT NULL UNIQUE);
CREATE COLLECTION lines ID INTEGER (
  parent REF orders NOT NULL ON DELETE CASCADE,
  units INTEGER NOT NULL, cents INTEGER NOT NULL
);
```

**35. Create the parent and take its returned id**

```sql
INSERT INTO orders (code) VALUES ('ord01');
-- {"id":1}
```

**36. Reject an unknown parent**

```sql
INSERT INTO lines (parent, units, cents) VALUES (9, 1, 200);
-- DB_ERR_CONSTRAINT
```

**37. Add line items using the numeric id**

```sql
INSERT INTO lines (parent, units, cents) VALUES (1, 2, 200);
INSERT INTO lines (parent, units, cents) VALUES (1, 1, 75);
SELECT count(*) AS items FROM lines WHERE parent = 1;
-- {"items":2}
```

**38. Calculate a total across the join**

```sql
SELECT o.code AS code, sum(l.units * l.cents) AS total_cents
FROM orders o JOIN lines l ON l.parent = o.id GROUP BY o.code;
-- {"code":"ord01","total_cents":475}
```

**39. Delete the parent**

```sql
DELETE FROM orders WHERE id = 1;
-- {"affected":1}
```

**40. Check the cascade**

```sql
SELECT count(*) AS remaining FROM lines;
-- {"remaining":0}
```

### Graph basics

Use a named edge for a connection you want to follow in either direction.
The endpoints are full record addresses. Create the records before linking them.

```sql
CREATE COLLECTION nodes ID STRING;
PUT nodes:a01 {"active":true};
PUT nodes:b02 {"active":true};
PUT nodes:c03 {"active":false};
PUT nodes:d04 {"active":true};
```

**41. Connect two nodes and read the destination**

```sql
LINK nodes:a01 ->follows-> nodes:b02;
SELECT id FROM nodes:a01->follows;
-- {"id":"b02"}
```

**42. Add a second outgoing edge**

```sql
LINK nodes:a01 ->follows-> nodes:c03;
SELECT id FROM nodes:a01->follows ORDER BY id;
-- {"id":"b02"}
-- {"id":"c03"}
```

**43. Find incoming connections**

```sql
SELECT id FROM nodes:b02<-follows;
-- {"id":"a01"}
```

**44. Find active neighbors**

```sql
SELECT id FROM nodes:a01->follows WHERE active = true;
-- {"id":"b02"}
```

**45. Find friends of friends exactly two hops away**

```sql
LINK nodes:b02 ->follows-> nodes:d04;
SELECT id FROM nodes:a01->follows->follows;
-- {"id":"d04"}
```

**46. Find all reachable nodes within two hops**

```sql
SELECT id FROM nodes:a01->follows DEPTH 2 ORDER BY id;
-- {"id":"b02"}
-- {"id":"c03"}
-- {"id":"d04"}
```

**47. Remove a connection without deleting either node**

```sql
UNLINK nodes:a01 ->follows-> nodes:c03;
SELECT count(*) AS following FROM nodes:a01->follows;
-- {"following":1}
```

**48. Confirm the former neighbor is still stored**

```sql
GET nodes:c03;
-- {"id":"c03","active":false}
```

### Batches and expiration

Use a stable event key to detect retries. For large imports prepare once and use
the [batch method in your SDK](README.md#language-sdks). Here `expires` is an
application-supplied timestamp in seconds. The application supplies the current
time, hides expired records on reads and schedules cleanup.

```sql
CREATE COLLECTION events ID STRING (expires INTEGER NOT NULL, kind TEXT);
CREATE INDEX expiry ON events(expires);
```

**49. Import a batch in one transaction**

```sql
BEGIN;
INSERT INTO events (id, doc) VALUES ('e1', {"expires":100,"kind":"start"});
INSERT INTO events (id, doc) VALUES ('e2', {"expires":200,"kind":"stop"});
INSERT INTO events (id, doc) VALUES ('e3', {"expires":300,"kind":"start"});
COMMIT;
SELECT count(*) AS imported FROM events;
-- {"imported":3}
```

**50. Detect a repeated event**

```sql
INSERT INTO events (id, doc) VALUES ('e1', {"expires":100,"kind":"start"});
-- DB_ERR_EXISTS
```

**51. Fetch several keys at once**

```sql
SELECT id, kind FROM events WHERE id IN ('e3','e1') ORDER BY id;
-- {"id":"e1","kind":"start"}
-- {"id":"e3","kind":"start"}
```

**52. Hide expired events at time 200**

```sql
SELECT id FROM events WHERE expires > 200 ORDER BY expires;
-- {"id":"e3"}
```

**53. Purge expired records**

```sql
DELETE FROM events WHERE expires <= 200;
-- {"affected":2}
```

**54. Run cleanup again safely**

```sql
DELETE FROM events WHERE expires <= 200;
-- {"affected":0}
```

### Evolving a collection

Adding a field with a `DEFAULT` fills missing values on existing records too.
For a custom backfill, first add the field without a default, then set the default
after updating existing records. Try this on a [backup](operations.md#back-up)
before applying it to a populated database.

```sql
CREATE COLLECTION tickets ID INTEGER (title TEXT);
INSERT INTO tickets (title) VALUES ('Task 01');
INSERT INTO tickets (title) VALUES ('Task 02');
```

**55. Add a field to an existing collection**

```sql
ALTER COLLECTION tickets ADD FIELD state TEXT;
SELECT count(*) AS missing FROM tickets WHERE state IS NULL;
-- {"missing":2}
```

**56. Backfill the existing records**

```sql
UPDATE tickets SET state = 'open' WHERE state IS NULL;
-- {"affected":2}
```

**57. Require a state on future writes**

```sql
ALTER COLLECTION tickets ALTER FIELD state SET NOT NULL;
ALTER COLLECTION tickets ALTER FIELD state SET DEFAULT 'open';
INSERT INTO tickets (title) VALUES ('Task 03');
-- {"id":3}
```

**58. Add an index for an active queue**

```sql
CREATE INDEX active_tickets ON tickets(title) WHERE state = 'open';
SELECT id FROM tickets WHERE state = 'open' ORDER BY title LIMIT 2;
-- {"id":1}
-- {"id":2}
```

**59. Close several tasks by id**

```sql
UPDATE tickets SET state = 'closed' WHERE id IN (1, 2);
-- {"affected":2}
```

**60. Count tasks by state**

```sql
SELECT state, count(*) AS n FROM tickets GROUP BY state ORDER BY state;
-- {"state":"closed","n":2}
-- {"state":"open","n":1}
```

### Text and vector search

A text index supports word queries, a trigram index helps with spelling, and
a vector index searches numeric embeddings. This example uses tiny synthetic
vectors. In an application generate both stored and query vectors with the same model.

```sql
CREATE COLLECTION items ID STRING (title TEXT, visible BOOL, embedding ARRAY);
PUT items:k1 {"title":"Flux lamp","visible":true,"embedding":[1,0,0]};
PUT items:k2 {"title":"Flux lantern","visible":true,"embedding":[0.9,0.1,0]};
PUT items:k3 {"title":"Spare lamp","visible":false,"embedding":[0,1,0]};
CREATE TEXT INDEX item_words ON items(title);
CREATE TEXT INDEX item_spelling ON items(title) TRIGRAM;
CREATE VECTOR INDEX item_vectors ON items(embedding) DIMS 3 METRIC cosine;
```

**61. Match a prefix at the start of a field**

```sql
SELECT id FROM items WHERE title LIKE 'Flux%' ORDER BY id;
-- {"id":"k1"}
-- {"id":"k2"}
```

**62. Find a word anywhere in the title**

```sql
SELECT id FROM items WHERE match(title, 'lamp') ORDER BY id;
-- {"id":"k1"}
-- {"id":"k3"}
```

**63. Filter the search results before ranking**

```sql
SELECT title FROM items WHERE visible = true AND match(title, 'lamp')
ORDER BY rank() DESC LIMIT 10;
-- {"title":"Flux lamp"}
```

**64. Suggest a spelling correction**

```sql
SELECT title FROM items WHERE similar(title, 'Flx lamp') > 0.2
ORDER BY similar(title, 'Flx lamp') DESC LIMIT 1;
-- {"title":"Flux lamp"}
```

**65. Find the closest available item**

```sql
SELECT id FROM items WHERE visible = true
ORDER BY distance(embedding, [1,0,0]) LIMIT 1;
-- {"id":"k1"}
```

**66. Recommend another item like the one being viewed**

```sql
SELECT title FROM items WHERE visible = true AND id != 'k1'
ORDER BY distance(embedding, [1,0,0]) LIMIT 1;
-- {"title":"Flux lantern"}
```

### A work queue

Two workers may read the same candidate. Claim it with a conditional update.
Only a worker that sees `affected = 1` should process it. Commit the claim before
starting slow work. For a persistent queue, also plan how to reclaim abandoned
jobs and make retries safe for external side effects.

```sql
CREATE COLLECTION jobs ID INTEGER (
  state TEXT DEFAULT 'ready', worker TEXT, attempts INTEGER DEFAULT 0
);
CREATE INDEX job_state ON jobs(state);
INSERT INTO jobs (doc) VALUES ({});
INSERT INTO jobs (doc) VALUES ({});
```

**67. Find the oldest ready job**

```sql
SELECT id FROM jobs WHERE state = 'ready' ORDER BY id LIMIT 1;
-- {"id":1}
```

**68. Claim it and count the attempt**

```sql
UPDATE jobs SET state = 'running', worker = 'w1', attempts = attempts + 1
WHERE id = 1 AND state = 'ready';
-- {"affected":1}
```

**69. Handle a competing claim**

```sql
UPDATE jobs SET state = 'running', worker = 'w2', attempts = attempts + 1
WHERE id = 1 AND state = 'ready';
-- {"affected":0}
```

**70. Return failed work to the queue with a retry limit**

```sql
UPDATE jobs SET state = 'ready', worker = NULL
WHERE id = 1 AND state = 'running' AND worker = 'w1' AND attempts < 3;
-- {"affected":1}
```

**71. Claim the retry and inspect the attempt number**

```sql
UPDATE jobs SET state = 'running', worker = 'w2', attempts = attempts + 1
WHERE id = 1 AND state = 'ready';
SELECT worker, attempts FROM jobs WHERE id = 1;
-- {"worker":"w2","attempts":2}
```

**72. Let only the current owner complete the job**

```sql
UPDATE jobs SET state = 'done'
WHERE id = 1 AND state = 'running' AND worker = 'w2' AND attempts = 2;
-- {"affected":1}
```

### Application code

Use an authenticated identity supplied by your application. Apply it to the request's
transaction. Bind the search term separately. This Python example checks that two
matching records yield only the one the caller can read.

```python
from edbe import Database

with Database(":memory:") as db:
    db.put("users:a01", {"active": True})
    db.put("users:b02", {"active": True})
    db.put("notes:n1", {"owner": "a01", "title": "Task 01"})
    db.put("notes:n2", {"owner": "b02", "title": "Task 02"})
    db.execute("GRANT SELECT ON notes TO viewer WHERE owner = @principal.id")

    with db.begin("read") as tx:
        tx.set_label("viewer")
        tx.set_principal("users:a01")
        rows = list(tx.query("SELECT title FROM notes WHERE title LIKE ?", "Task%"))
        assert rows == [{"title": "Task 01"}]
```

| Result | Application response |
| --- | --- |
| No matching row | Return an empty result or your application's missing-record response. |
| `affected = 0` | The guard did not match. Reload before retrying an edit. |
| `DB_ERR_EXISTS` | The requested id already exists. Verify a retry carries the same data. |
| `DB_ERR_CONFLICT` | A unique value or index entry is taken. Handle the conflict at the point of the write. |
| `DB_ERR_CONSTRAINT` | Inspect the type, field rule or reference that failed. Correct the data before retrying. |
| `DB_ERR_BUSY` | Check for open handles or writer contention. Retry a complete unit of work only when safe. |

See [permissions](permissions.md), [SDK best practices](README.md#language-sdks)
and [all statuses](c-api.md#statuses). For operations, see how to
[back up](operations.md#back-up), [check integrity](operations.md#check-integrity),
[compact](operations.md#reclaim-space) and [track changes](operations.md#change-capture-and-replication).

## Find a recipe

The city guide below uses a shared dataset for 156 more examples. Start with
[the setup](#shared-setup) for a fictional city with six places, four members and seven visits. Only the final section needs an encryption key.

- [Read documents and page results](#read-documents-and-page-results) · 73
- [Text, numbers and dates](#text-numbers-and-dates) · 87
- [Nested fields, arrays and references](#nested-fields-arrays-and-references) · 101
- [Latitude, longitude and nearby places](#latitude-longitude-and-nearby-places) · 114
- [Full-text and typo-tolerant search](#full-text-and-typo-tolerant-search) · 125
- [Vector retrieval](#vector-retrieval) · 135
- [Graph traversal](#graph-traversal) · 145
- [Joins and grouped reports](#joins-and-grouped-reports) · 157
- [Subqueries and common table expressions](#subqueries-and-common-table-expressions) · 170
- [Window functions](#window-functions) · 184
- [Combine graph, search, location and reports](#combine-graph-search-location-and-reports) · 193
- [Plans and index selection](#plans-and-index-selection) · 207
- [Try a write and roll it back](#try-a-write-and-roll-it-back) · 214
- [Encrypted data and mixed queries](#encrypted-data-and-mixed-queries) · 223

## Shared setup

Run this block once on an empty database. In the [CLI](cli.md), save it as `city.sql`
and run `edbe city.edbe < city.sql`. Run a query with `edbe city.edbe "SELECT name FROM places ORDER BY name"`.
In an SDK, execute the setup as a script and use its query method to read results.
The last section uses a key. All earlier examples run without one.

- `places.host` and `visits.spot` hold bare record ids. `LINK` connects full addresses.
- `fee` and `cost` use whole currency units. `stamp` uses calendar dates.
  The synthetic map is centered at (0, 0). The vector components are hand-picked for this exercise.
- The examples use literal values so they can be pasted into the CLI. In application code
  bind values through `?`. Choose identifiers and sort directions from trusted alternatives.

```sql
CREATE COLLECTION members ID STRING STRICT (
  name TEXT NOT NULL, home TEXT, active BOOL DEFAULT true
);
PUT members:a01 {"name":"A01","home":"Bay"};
PUT members:b01 {"name":"B01","home":"Bay"};
PUT members:c1 {"name":"C1","home":"Hill","active":false};
PUT members:d01 {"name":"D01","home":"Hill"};

CREATE COLLECTION places ID STRING STRICT (
  name TEXT NOT NULL UNIQUE, kind TEXT, area TEXT, live BOOL DEFAULT true,
  lat NUMBER NOT NULL CHECK (lat >= -90 AND lat <= 90),
  lon NUMBER NOT NULL CHECK (lon >= -180 AND lon <= 180),
  fee INTEGER DEFAULT 0 CHECK (fee >= 0),
  details OBJECT, details.seats INTEGER, tags ARRAY, embedding ARRAY,
  host REF members, helpers REF members[] ON DELETE REMOVE, extra ANY
);
PUT places:pier {"name":"Pier Coffee Q7", "kind":"cafe", "area":"Bay", "lat":0.001, "lon":0.0,
  "fee":4, "details":{"seats":18}, "tags":["coffee", "water"], "embedding":[1, 0, 0],
  "host":"a01", "helpers":["b01", "d01"], "extra":"wifi"};
PUT places:park {"name":"Harbor Park Q7", "kind":"park", "area":"Bay", "lat":0.004, "lon":0.002,
  "tags":["water", "play"], "embedding":[0.2, 0.9, 0], "host":"b01", "helpers":["a01"],
  "extra":42};
PUT places:arts {"name":"Bay Arts Q7", "kind":"museum", "area":"Bay", "lat":0.01, "lon":0.011,
  "fee":12, "details":{"seats":80}, "tags":["art"], "embedding":[0, 0, 1], "host":"a01",
  "helpers":[]};
PUT places:hill {"name":"Hill Coffee Q7", "kind":"cafe", "area":"Hill", "lat":0.02, "lon":-0.03,
  "fee":6, "details":{"seats":32}, "tags":["coffee", "view"], "embedding":[0.9, 0.1, 0],
  "host":"c1", "helpers":["b01"]};
PUT places:wood {"name":"Wood Park Q7", "kind":"park", "area":"Hill", "lat":0.03, "lon":-0.035,
  "tags":["trees", "play"], "embedding":[0, 1, 0], "host":"b01", "helpers":["a01", "c1"]};
PUT places:old {"name":"Old Coffee Q7", "kind":"cafe", "area":"Bay", "lat":0.0, "lon":-0.001,
  "live":false, "fee":2, "tags":[], "embedding":[0.8, 0.1, 0.1], "host":"c1", "extra":null};

CREATE COLLECTION visits ID INTEGER STRICT (
  guest REF members NOT NULL, spot REF places NOT NULL,
  stars INTEGER CHECK (stars BETWEEN 1 AND 5), cost INTEGER, stamp TEXT, note TEXT
);
INSERT INTO visits (guest, spot, stars, cost, stamp, note)
  VALUES ('a01','park',5,0,'2026-03-01','quiet water');
INSERT INTO visits (guest, spot, stars, cost, stamp, note)
  VALUES ('b01','pier',4,4,'2026-03-01','good coffee');
INSERT INTO visits (guest, spot, stars, cost, stamp, note)
  VALUES ('a01','hill',3,6,'2026-03-02','long walk');
INSERT INTO visits (guest, spot, stars, cost, stamp, note)
  VALUES ('c1','pier',5,8,'2026-03-03','great coffee');
INSERT INTO visits (guest, spot, stars, cost, stamp, note)
  VALUES ('b01','arts',5,12,'2026-03-04','local art');
INSERT INTO visits (guest, spot, stars, cost, stamp, note)
  VALUES ('a01','pier',4,4,'2026-04-01','water view');
INSERT INTO visits (guest, spot, stars, cost, stamp, note)
  VALUES ('c1','wood',4,0,'2026-04-02','quiet walk');

LINK members:a01 ->follows-> members:b01;
LINK members:b01 ->follows-> members:c1;
LINK members:c1 ->follows-> members:d01;
LINK members:a01 ->saved-> places:pier;
LINK members:a01 ->saved-> places:park;
LINK members:b01 ->saved-> places:arts;
LINK members:b01 ->saved-> places:pier;
LINK members:b01 ->saved-> places:old;
LINK members:c1 ->saved-> places:wood;
LINK members:c1 ->saved-> places:hill;

CREATE INDEX by_lat ON places(lat);
CREATE INDEX by_area_fee ON places(area, fee);
CREATE INDEX by_seats ON places(details.seats);
CREATE INDEX open_price ON places(fee) WHERE live = true;
CREATE INDEX by_stamp ON visits(stamp);
CREATE TEXT INDEX words ON places(name);
CREATE TEXT INDEX spelling ON places(name) TRIGRAM;
CREATE TEXT INDEX visit_words ON visits(note);
CREATE VECTOR INDEX interests ON places(embedding) DIMS 3 METRIC cosine;
ANALYZE;
```

## Read documents and page results

Use the address for a known record and a projection for a stable response shape. A second page
must use exactly the same order as the first, including its tie breaker.

**73. Fetch one document by address**

```sql
GET members:a01;
-- {"id":"a01","active":true,"home":"Bay","name":"A01"}
```

**74. Project the bare id and the collection**

```sql
SELECT id, collection, name FROM places WHERE id = 'pier';
-- {"id":"pier","collection":"places","name":"Pier Coffee Q7"}
```

**75. List open venues alphabetically**

```sql
SELECT name FROM places WHERE live = true ORDER BY name;
-- {"name":"Bay Arts Q7"}
-- {"name":"Harbor Park Q7"}
-- {"name":"Hill Coffee Q7"}
-- {"name":"Pier Coffee Q7"}
-- {"name":"Wood Park Q7"}
```

**76. Find a unique venue by its exact name**

```sql
SELECT id FROM places WHERE name = 'Hill Coffee Q7';
-- {"id":"hill"}
```

**77. Get a set of categories**

```sql
SELECT DISTINCT kind FROM places ORDER BY kind;
-- {"kind":"cafe"}
-- {"kind":"museum"}
-- {"kind":"park"}
```

**78. Combine a category list with a price ceiling**

```sql
SELECT id FROM places WHERE kind IN ('cafe','museum') AND fee <= 5 ORDER BY id;
-- {"id":"old"}
-- {"id":"pier"}
```

**79. Find prices in an inclusive range**

```sql
SELECT id FROM places WHERE fee BETWEEN 4 AND 6 ORDER BY fee;
-- {"id":"pier"}
-- {"id":"hill"}
```

**80. Exclude closed venues and two categories**

```sql
SELECT id
FROM places
WHERE live = true AND kind NOT IN ('cafe','museum')
ORDER BY id;
-- {"id":"park"}
-- {"id":"wood"}
```

**81. Start a page ordered by text id**

```sql
SELECT id FROM places ORDER BY id LIMIT 2;
-- {"id":"arts"}
-- {"id":"hill"}
```

**82. Resume after the last text id**

```sql
SELECT id FROM places WHERE id > 'hill' ORDER BY id LIMIT 2;
-- {"id":"old"}
-- {"id":"park"}
```

**83. Start a page with tied prices**

```sql
SELECT fee, id FROM places WHERE live = true ORDER BY fee, id LIMIT 1;
-- {"fee":0,"id":"park"}
```

**84. Continue after the price and id pair**

```sql
SELECT fee, id
FROM places
WHERE live = true AND (fee > 0 OR (fee = 0 AND id > 'park'))
ORDER BY fee, id
LIMIT 2;
-- {"fee":0,"id":"wood"}
-- {"fee":4,"id":"pier"}
```

**85. Read the latest visits first**

```sql
SELECT id, stamp FROM visits ORDER BY stamp DESC, id DESC LIMIT 2;
-- {"id":7,"stamp":"2026-04-02"}
-- {"id":6,"stamp":"2026-04-01"}
```

**86. Skip a small fixed number of rows**

```sql
SELECT id FROM visits ORDER BY id LIMIT 2 OFFSET 3;
-- {"id":4}
-- {"id":5}
```

## Text, numbers and dates

Store calendar dates consistently. A half-open interval includes the first day and excludes the
next month. Keeping the stored field on its own side of the comparison lets the planner
consider a range index.

**87. Find a name prefix**

```sql
SELECT id FROM places WHERE name LIKE 'Hill%';
-- {"id":"hill"}
```

**88. Normalize a search term**

```sql
SELECT id FROM places WHERE lower(name) = lower(trim('  PIER COFFEE Q7  '));
-- {"id":"pier"}
```

**89. Build a display label**

```sql
SELECT concat_ws(' / ', area, upper(kind), name) AS label
FROM places
WHERE id = 'pier';
-- {"label":"Bay / CAFE / Pier Coffee Q7"}
```

**90. Extract a name fragment**

```sql
SELECT substr(name, 1, 4) AS prefix, length(name) AS chars
FROM places
WHERE id = 'hill';
-- {"prefix":"Hill","chars":14}
```

**91. Locate and replace a word**

```sql
SELECT instr(name, 'Coffee') AS pos, replace(name, 'Coffee', 'Cafe') AS title
FROM places
WHERE id = 'pier';
-- {"pos":6,"title":"Pier Cafe Q7"}
```

**92. Strip punctuation from either side**

```sql
SELECT ltrim('...Pier', '.') AS a, rtrim('Park!', '!') AS b
FROM places
WHERE id = 'park';
-- {"a":"Pier","b":"Park"}
```

**93. Estimate a fee after tax**

```sql
SELECT id, round(fee * 1.075, 2) AS billed FROM places WHERE fee > 4 ORDER BY id;
-- {"id":"arts","billed":12.9}
-- {"id":"hill","billed":6.45}
```

**94. Find fees far from the target**

```sql
SELECT id FROM places WHERE abs(fee - 5) > 5 ORDER BY id;
-- {"id":"arts"}
```

**95. Split visit ids into two buckets**

```sql
SELECT id FROM visits WHERE mod(id, 2) = 0 ORDER BY id;
-- {"id":2}
-- {"id":4}
-- {"id":6}
```

**96. Read March visits**

```sql
SELECT id
FROM visits
WHERE stamp >= '2026-03-01' AND stamp < '2026-04-01'
ORDER BY id;
-- {"id":1}
-- {"id":2}
-- {"id":3}
-- {"id":4}
-- {"id":5}
```

**97. Compute the day after a visit**

```sql
SELECT date(stamp, '+1 day') AS tomorrow FROM visits WHERE id = 6;
-- {"tomorrow":"2026-04-02"}
```

**98. Convert midnight UTC to Unix seconds**

```sql
SELECT unixepoch(stamp) AS seconds FROM visits WHERE id = 1;
-- {"seconds":1772323200}
```

**99. Report spending by calendar month**

```sql
SELECT strftime('%Y-%m', stamp) AS month, sum(cost) AS total
FROM visits
GROUP BY month
ORDER BY month;
-- {"month":"2026-03","total":30}
-- {"month":"2026-04","total":4}
```

**100. Return the newest date for each guest**

```sql
SELECT guest, max(stamp) AS latest FROM visits GROUP BY guest ORDER BY guest;
-- {"guest":"a01","latest":"2026-04-01"}
-- {"guest":"b01","latest":"2026-03-04"}
-- {"guest":"c1","latest":"2026-04-02"}
```

## Nested fields, arrays and references

`details.seats` points at a scalar inside an object. `tags[0]` is positional. `any` checks all
elements. A declared `REF` enforces membership in the target collection and supports lookups
without a separate index.

**101. Filter the indexed nested field**

```sql
SELECT id, details.seats AS seats
FROM places
WHERE details.seats >= 30
ORDER BY seats;
-- {"id":"hill","seats":32}
-- {"id":"arts","seats":80}
```

**102. Substitute zero for missing seat counts**

```sql
SELECT id, coalesce(details.seats, 0) AS seats
FROM places
WHERE area = 'Hill'
ORDER BY id;
-- {"id":"hill","seats":32}
-- {"id":"wood","seats":0}
```

**103. Find missing or null values**

```sql
SELECT id FROM places WHERE extra IS NULL ORDER BY id;
-- {"id":"arts"}
-- {"id":"hill"}
-- {"id":"old"}
-- {"id":"wood"}
```

**104. Read heterogeneous values from ANY**

```sql
SELECT id, extra FROM places WHERE extra IS NOT NULL ORDER BY id;
-- {"id":"park","extra":42}
-- {"id":"pier","extra":"wifi"}
```

**105. Read the first tag**

```sql
SELECT id, tags[0] AS tag FROM places WHERE live = true ORDER BY id LIMIT 3;
-- {"id":"arts","tag":"art"}
-- {"id":"hill","tag":"coffee"}
-- {"id":"park","tag":"water"}
```

**106. Find an empty tag array**

```sql
SELECT id FROM places WHERE length(tags) = 0;
-- {"id":"old"}
```

**107. Find a tag anywhere in the array**

```sql
SELECT id FROM places WHERE any(tags, '=', 'water') ORDER BY id;
-- {"id":"park"}
-- {"id":"pier"}
```

**108. Find a tag by pattern**

```sql
SELECT id FROM places WHERE any(tags, 'like', 'cof%') ORDER BY id;
-- {"id":"hill"}
-- {"id":"pier"}
```

**109. Match a scalar reference**

```sql
SELECT id FROM places WHERE host = 'a01' ORDER BY id;
-- {"id":"arts"}
-- {"id":"pier"}
```

**110. Match an array reference**

```sql
SELECT id FROM places WHERE any(helpers, '=', 'b01') ORDER BY id;
-- {"id":"hill"}
-- {"id":"pier"}
```

**111. Combine host and helper roles**

```sql
SELECT id FROM places WHERE host = 'a01' OR any(helpers, '=', 'a01') ORDER BY id;
-- {"id":"arts"}
-- {"id":"park"}
-- {"id":"pier"}
-- {"id":"wood"}
```

**112. Count helpers on open venues**

```sql
SELECT id, length(helpers) AS n
FROM places
WHERE live = true
ORDER BY n DESC, id
LIMIT 3;
-- {"id":"pier","n":2}
-- {"id":"wood","n":2}
-- {"id":"hill","n":1}
```

**113. Join a reference to its target**

```sql
SELECT p.name, m.name AS owner
FROM places p
JOIN members m ON m.id = p.host
WHERE p.live = true
ORDER BY p.id
LIMIT 2;
-- {"p.name":"Bay Arts Q7","owner":"A01"}
-- {"p.name":"Hill Coffee Q7","owner":"C1"}
```

## Latitude, longitude and nearby places

These are ordinary numeric fields in decimal degrees. For this small map around the equator use
roughly 111.2 km per degree on both axes. This is a local approximation.
For an exact radius check use a conservative bounding box, then a geodesic calculation in your
application before applying the final limit. Widen the box at high latitudes. When the box
crosses 180°, split the longitude condition as shown below.

Select a rectangle first. A latitude index can narrow the candidates. A second inequality on
longitude can still require filtering. Vector distance on raw degrees does not account for
latitude or the date line.

**114. Filter the visible map rectangle**

```sql
SELECT id
FROM places
WHERE lat BETWEEN -0.005 AND 0.005 AND lon BETWEEN -0.006 AND 0.006
ORDER BY id;
-- {"id":"old"}
-- {"id":"park"}
-- {"id":"pier"}
```

**115. Find live places north of the map center**

```sql
SELECT name
FROM places
WHERE live = true AND lat > 0.000 AND lon BETWEEN -0.010 AND 0.010
ORDER BY lat;
-- {"name":"Pier Coffee Q7"}
-- {"name":"Harbor Park Q7"}
```

**116. Find places just west of the center**

```sql
SELECT id
FROM places
WHERE lon < 0.000 AND lat BETWEEN -0.010 AND 0.010
ORDER BY lon;
-- {"id":"old"}
```

**117. Handle a viewport that crosses the date line on a world map**

```sql
SELECT count(*) AS visible
FROM places
WHERE lat BETWEEN -1 AND 1 AND (lon >= 170 OR lon <= -170);
-- {"visible":0}
```

**118. Compute signed offsets in meters**

```sql
SELECT id, round((lon - 0.000) * 111200) AS east_m, round((lat - 0.000) * 111200) AS north_m
FROM places
WHERE id = 'park';
-- {"id":"park","east_m":222,"north_m":445}
```

**119. Rank by approximate local distance in meters**

```sql
SELECT id, round(sqrt(pow((lat - 0.000) * 111200, 2) + pow((lon - 0.000) * 111200, 2))) AS
  meters
FROM places
WHERE live = true
ORDER BY meters, id
LIMIT 3;
-- {"id":"pier","meters":111}
-- {"id":"park","meters":497}
-- {"id":"arts","meters":1653}
```

**120. Filter by a local 500 meter radius after narrowing the box**

```sql
SELECT id
FROM places
WHERE live = true
  AND lat BETWEEN -0.005 AND 0.005
  AND lon BETWEEN -0.006 AND 0.006
  AND pow((lat - 0.000) * 111200, 2) + pow((lon - 0.000) * 111200, 2) <= 250000
ORDER BY id;
-- {"id":"park"}
-- {"id":"pier"}
```

**121. Count categories on the map**

```sql
SELECT kind, count(*) AS n
FROM places
WHERE live = true
  AND lat BETWEEN -0.010 AND 0.015
  AND lon BETWEEN -0.010 AND 0.020
GROUP BY kind
ORDER BY kind;
-- {"kind":"cafe","n":1}
-- {"kind":"museum","n":1}
-- {"kind":"park","n":1}
```

**122. Compute the extent of saved places**

```sql
SELECT min(lon) AS west, max(lon) AS east, min(lat) AS south, max(lat) AS north
FROM members:a01->saved;
-- {"west":0,"east":0.002,"south":0.001,"north":0.004}
```

**123. Find a nearby park suitable for play**

```sql
SELECT name
FROM places
WHERE lat BETWEEN -0.010 AND 0.010
  AND lon BETWEEN -0.010 AND 0.010
  AND any(tags, '=', 'play');
-- {"name":"Harbor Park Q7"}
```

**124. Find the cheapest open venue in each local latitude band**

```sql
SELECT floor(round(lat * 100, 4)) AS band, min(fee) AS cheapest
FROM places
WHERE live = true
GROUP BY band
ORDER BY band;
-- {"band":0,"cheapest":0}
-- {"band":1,"cheapest":12}
-- {"band":2,"cheapest":6}
-- {"band":3,"cheapest":0}
```

## Full-text and typo-tolerant search

Use `match` for tokens, phrases and prefixes. Use `similar` for character overlap. The scores
come from different calculations. Compare and order scores within the same search.

**125. Search for a whole token**

```sql
SELECT id FROM places WHERE match(name, 'coffee') ORDER BY id;
-- {"id":"hill"}
-- {"id":"old"}
-- {"id":"pier"}
```

**126. Search an exact phrase**

```sql
SELECT id FROM places WHERE match(name, '"pier coffee Q7"');
-- {"id":"pier"}
```

**127. Find a token prefix**

```sql
SELECT id FROM places WHERE match(name, 'harb*');
-- {"id":"park"}
```

**128. Exclude a word**

```sql
SELECT id FROM places WHERE match(name, 'coffee -old') ORDER BY id;
-- {"id":"hill"}
-- {"id":"pier"}
```

**129. Rank reviews and break ties deterministically**

```sql
SELECT id, note FROM visits WHERE match(note, 'coffee') ORDER BY rank() DESC, id;
-- {"id":2,"note":"good coffee"}
-- {"id":4,"note":"great coffee"}
```

**130. Require two review terms**

```sql
SELECT id FROM visits WHERE match(note, 'quiet walk');
-- {"id":7}
```

**131. Count live matching venues by area**

```sql
SELECT area, count(*) AS n
FROM places
WHERE live = true AND match(name, 'coffee')
GROUP BY area
ORDER BY area;
-- {"area":"Bay","n":1}
-- {"area":"Hill","n":1}
```

**132. Recover a misspelling**

```sql
SELECT id, round(similar(name, 'Peir Coffee Q7'), 3) AS score
FROM places
WHERE similar(name, 'Peir Coffee Q7') > 0.3
ORDER BY score DESC, id
LIMIT 2;
-- {"id":"pier","score":0.619}
-- {"id":"old","score":0.5}
```

**133. Combine fuzzy matching and a category**

```sql
SELECT name
FROM places
WHERE kind = 'park' AND similar(name, 'Harbr Park Q7') > 0.2
ORDER BY similar(name, 'Harbr Park Q7') DESC
LIMIT 1;
-- {"name":"Harbor Park Q7"}
```

**134. Find venues with at least one review mentioning water**

```sql
SELECT name
FROM places
WHERE id IN (
  SELECT spot
  FROM visits
  WHERE match(note, 'water'))
ORDER BY name;
-- {"name":"Harbor Park Q7"}
-- {"name":"Pier Coffee Q7"}
```

## Vector retrieval

For this fixture the three illustrative coordinates represent coffee, outdoors and art. Store
embeddings from the same model with exactly the configured dimension. Smaller distance comes
first. The index here uses exact cosine search. The [search guide](search.md#vector-search)
explains `LISTS`, training and probes.

**135. Find the two closest coffee vectors**

```sql
SELECT id FROM places ORDER BY distance(embedding, [1,0,0]) LIMIT 2;
-- {"id":"pier"}
-- {"id":"hill"}
```

**136. Ask for outdoor recommendations**

```sql
SELECT id FROM places ORDER BY distance(embedding, [0,1,0]) LIMIT 2;
-- {"id":"wood"}
-- {"id":"park"}
```

**137. Find the closest art venue**

```sql
SELECT name FROM places ORDER BY distance(embedding, [0,0,1]) LIMIT 1;
-- {"name":"Bay Arts Q7"}
```

**138. Show rounded distances for inspection**

```sql
SELECT id, round(distance(embedding, [1,0,0]), 3) AS d
FROM places
ORDER BY d, id
LIMIT 3;
-- {"id":"pier","d":0}
-- {"id":"hill","d":0.006}
-- {"id":"old","d":0.015}
```

**139. Exclude a known venue before choosing a neighbor**

```sql
SELECT id
FROM places
WHERE id != 'pier' AND live = true
ORDER BY distance(embedding, [1,0,0])
LIMIT 1;
-- {"id":"hill"}
```

**140. Find recommendations in the visible area**

```sql
SELECT id
FROM places
WHERE live = true
  AND lat BETWEEN -0.010 AND 0.015
  AND lon BETWEEN -0.010 AND 0.020
ORDER BY distance(embedding, [0,1,0]), id
LIMIT 2;
-- {"id":"park"}
-- {"id":"arts"}
```

**141. Require a tag before ranking**

```sql
SELECT name
FROM places
WHERE any(tags, '=', 'water')
ORDER BY distance(embedding, [1,0,0])
LIMIT 2;
-- {"name":"Pier Coffee Q7"}
-- {"name":"Harbor Park Q7"}
```

**142. Search by words and rerank with a vector**

```sql
SELECT name
FROM places
WHERE live = true AND match(name, 'coffee')
ORDER BY distance(embedding, [1,0,0])
LIMIT 2;
-- {"name":"Pier Coffee Q7"}
-- {"name":"Hill Coffee Q7"}
```

**143. Apply a distance threshold**

```sql
SELECT id FROM places WHERE distance(embedding, [1,0,0]) < 0.02 ORDER BY id;
-- {"id":"hill"}
-- {"id":"old"}
-- {"id":"pier"}
```

**144. Recommend an unseen place**

```sql
SELECT id
FROM places
WHERE live = true AND id NOT IN (
  SELECT spot
  FROM visits
  WHERE guest = 'a01')
ORDER BY distance(embedding, [0,1,0])
LIMIT 1;
-- {"id":"wood"}
```

## Graph traversal

Start at a `collection:id` address. A fixed path follows exactly the edges written. `DEPTH`
bounds a reachability search. Traversal returns destination records, so use a separate visit
collection when each visit needs its own date, cost or rating.

**145. Read outgoing follows**

```sql
SELECT name FROM members:a01->follows;
-- {"name":"B01"}
```

**146. Read incoming follows**

```sql
SELECT name FROM members:c1<-follows;
-- {"name":"B01"}
```

**147. Follow exactly two edges**

```sql
SELECT name FROM members:a01->follows->follows;
-- {"name":"C1"}
```

**148. Reach people within three hops**

```sql
SELECT name FROM members:a01->follows DEPTH 3 ORDER BY name;
-- {"name":"B01"}
-- {"name":"C1"}
-- {"name":"D01"}
```

**149. Find the people who bookmarked a place**

```sql
SELECT name FROM places:pier<-saved ORDER BY name;
-- {"name":"A01"}
-- {"name":"B01"}
```

**150. Show venues saved by a friend**

```sql
SELECT name FROM members:a01->follows->saved WHERE live = true ORDER BY name;
-- {"name":"Bay Arts Q7"}
-- {"name":"Pier Coffee Q7"}
```

**151. Find an open recommendation two contacts away**

```sql
SELECT id FROM members:a01->follows->follows->saved WHERE fee = 0 AND live = true;
-- {"id":"wood"}
```

**152. Filter a traversal by an array element**

```sql
SELECT id FROM members:a01->saved WHERE any(tags, '=', 'play');
-- {"id":"park"}
```

**153. Group saved venues by category**

```sql
SELECT kind, count(*) AS n FROM members:b01->saved GROUP BY kind ORDER BY kind;
-- {"kind":"cafe","n":2}
-- {"kind":"museum","n":1}
```

**154. Compute the cost of visiting every open bookmark**

```sql
SELECT sum(fee) AS total FROM members:b01->saved WHERE live = true;
-- {"total":16}
```

**155. Find venues saved by both members**

```sql
SELECT name FROM members:a01->saved WHERE id IN (SELECT id FROM members:b01->saved);
-- {"name":"Pier Coffee Q7"}
```

**156. Suggest something a friend saved that A01 has not**

```sql
SELECT name
FROM members:a01->follows->saved
WHERE live = true AND id NOT IN (
  SELECT id
  FROM members:a01->saved);
-- {"name":"Bay Arts Q7"}
```

## Joins and grouped reports

Use an inner join when both records must exist. Keep a filter on the optional side of a left
join inside `ON` to retain unmatched rows. Count the right-side id to get zero for those rows.

**157. Show a receipt with member and venue**

```sql
SELECT m.name AS guest, p.name AS venue, v.cost AS paid
FROM visits v
JOIN members m ON m.id = v.guest
JOIN places p ON p.id = v.spot
WHERE v.id = 5;
-- {"guest":"B01","venue":"Bay Arts Q7","paid":12}
```

**158. Count visits including members with none**

```sql
SELECT m.name AS member, count(v.id) AS visits
FROM members m
LEFT JOIN visits v ON v.guest = m.id
GROUP BY m.name
ORDER BY m.name;
-- {"member":"A01","visits":3}
-- {"member":"B01","visits":2}
-- {"member":"C1","visits":2}
-- {"member":"D01","visits":0}
```

**159. Include venues without a five-star review**

```sql
SELECT p.id AS venue, count(v.id) AS wins
FROM places p
LEFT JOIN visits v ON v.spot = p.id AND v.stars = 5
GROUP BY p.id
ORDER BY p.id;
-- {"venue":"arts","wins":1}
-- {"venue":"hill","wins":0}
-- {"venue":"old","wins":0}
-- {"venue":"park","wins":1}
-- {"venue":"pier","wins":1}
-- {"venue":"wood","wins":0}
```

**160. Find members with no visits**

```sql
SELECT m.name AS member
FROM members m
LEFT JOIN visits v ON v.guest = m.id
WHERE v.id IS NULL;
-- {"member":"D01"}
```

**161. Pair distinct venues of the same kind**

```sql
SELECT a.id AS first, b.id AS second
FROM places a
JOIN places b ON b.kind = a.kind
WHERE a.id < b.id AND a.live = true AND b.live = true
ORDER BY a.id;
-- {"first":"hill","second":"pier"}
-- {"first":"park","second":"wood"}
```

**162. Count visits and spending by guest**

```sql
SELECT guest, count(*) AS n, sum(cost) AS paid
FROM visits
GROUP BY guest
ORDER BY paid DESC, guest;
-- {"guest":"b01","n":2,"paid":16}
-- {"guest":"a01","n":3,"paid":10}
-- {"guest":"c1","n":2,"paid":8}
```

**163. Filter before grouping and after grouping**

```sql
SELECT spot, count(*) AS n
FROM visits
WHERE stars >= 4
GROUP BY spot
HAVING count(*) >= 2;
-- {"spot":"pier","n":3}
```

**164. Show rating range and rounded average**

```sql
SELECT spot, min(stars) AS low, max(stars) AS high, round(avg(stars), 2) AS mean
FROM visits
GROUP BY spot
HAVING count(*) > 1;
-- {"spot":"pier","low":4,"high":5,"mean":4.33}
```

**165. Group by two keys**

```sql
SELECT area, kind, count(*) AS n
FROM places
GROUP BY area, kind
ORDER BY area, kind;
-- {"area":"Bay","kind":"cafe","n":2}
-- {"area":"Bay","kind":"museum","n":1}
-- {"area":"Bay","kind":"park","n":1}
-- {"area":"Hill","kind":"cafe","n":1}
-- {"area":"Hill","kind":"park","n":1}
```

**166. Count present fields separately from records**

```sql
SELECT count(*) AS total, count(details.seats) AS with_seats FROM places;
-- {"total":6,"with_seats":3}
```

**167. Find the highest grossing category**

```sql
SELECT p.kind AS category, sum(v.cost) AS paid
FROM visits v
JOIN places p ON p.id = v.spot
GROUP BY p.kind
ORDER BY paid DESC
LIMIT 1;
-- {"category":"cafe","paid":22}
```

**168. Group visits by the host rather than the guest**

```sql
SELECT p.host AS host, count(*) AS n
FROM places p
JOIN visits v ON v.spot = p.id
GROUP BY p.host
ORDER BY n DESC, host;
-- {"host":"a01","n":4}
-- {"host":"b01","n":2}
-- {"host":"c1","n":1}
```

**169. Count visitors once per venue using a derived table**

```sql
SELECT spot, count(*) AS visitors
FROM (
  SELECT DISTINCT spot, guest
  FROM visits) AS pairs
GROUP BY spot
ORDER BY visitors DESC, spot
LIMIT 2;
-- {"spot":"pier","visitors":3}
-- {"spot":"arts","visitors":1}
```

## Subqueries and common table expressions

A scalar subquery must return at most one row. Use `EXISTS` for presence and `IN` for
membership. Qualify outer fields in a correlated query. Pre-aggregate before joining if each
side can contribute multiple rows.

**170. Compare a fee with the average fee**

```sql
SELECT id FROM places WHERE fee > (SELECT avg(fee) FROM places) ORDER BY id;
-- {"id":"arts"}
-- {"id":"hill"}
```

**171. Find hosts of open parks**

```sql
SELECT name
FROM members
WHERE id IN (
  SELECT host
  FROM places
  WHERE kind = 'park' AND live = true);
-- {"name":"B01"}
```

**172. Find a member with no visits using an anti-join**

```sql
SELECT m.name AS member
FROM members m
WHERE NOT EXISTS (
  SELECT 1
  FROM visits v
  WHERE v.guest = m.id);
-- {"member":"D01"}
```

**173. Find a venue with a perfect review**

```sql
SELECT p.id AS venue
FROM places p
WHERE EXISTS (
  SELECT 1
  FROM visits v
  WHERE v.spot = p.id AND v.stars = 5)
ORDER BY p.id;
-- {"venue":"arts"}
-- {"venue":"park"}
-- {"venue":"pier"}
```

**174. Find people who visited their own venue**

```sql
SELECT m.name AS member
FROM members m
WHERE EXISTS (
  SELECT 1
  FROM visits v
  JOIN places p ON p.id = v.spot
  WHERE v.guest = m.id AND p.host = m.id);
-- {"member":"A01"}
```

**175. Find people who paid for a visit to a different area**

```sql
SELECT m.name AS member
FROM members m
WHERE EXISTS (
  SELECT 1
  FROM visits v
  JOIN places p ON p.id = v.spot
  WHERE v.guest = m.id AND p.area != m.home AND v.cost > 0)
ORDER BY m.name;
-- {"member":"A01"}
-- {"member":"C1"}
```

**176. Project a correlated count**

```sql
SELECT m.name AS member, (
  SELECT count(*)
  FROM visits v
  WHERE v.guest = m.id) AS n
FROM members m
ORDER BY m.name;
-- {"member":"A01","n":3}
-- {"member":"B01","n":2}
-- {"member":"C1","n":2}
-- {"member":"D01","n":0}
```

**177. Compare to the average in the same category**

```sql
SELECT p.name AS venue
FROM places p
WHERE p.fee > (
  SELECT avg(q.fee)
  FROM places q
  WHERE q.kind = p.kind);
-- {"venue":"Hill Coffee Q7"}
```

**178. Find guests of the most frequently visited place**

```sql
SELECT name
FROM members
WHERE id IN (
  SELECT guest
  FROM visits
  WHERE spot = (
    SELECT spot
    FROM visits
    GROUP BY spot
    ORDER BY count(*) DESC
    LIMIT 1))
ORDER BY name;
-- {"name":"A01"}
-- {"name":"B01"}
-- {"name":"C1"}
```

**179. Average the per-guest totals**

```sql
SELECT round(avg(total), 2) AS mean
FROM (
  SELECT guest, sum(cost) AS total
  FROM visits
  GROUP BY guest) AS bills;
-- {"mean":11.33}
```

**180. Attach a grouped report to member names**

```sql
SELECT m.name AS member, b.paid AS total
FROM members m
JOIN (
  SELECT guest, sum(cost) AS paid
  FROM visits
  GROUP BY guest) b ON b.guest = m.id
ORDER BY b.paid DESC, m.name;
-- {"member":"B01","total":16}
-- {"member":"A01","total":10}
-- {"member":"C1","total":8}
```

**181. Name and reuse a shortlist**

```sql
WITH popular AS (
  SELECT spot
  FROM visits
  GROUP BY spot
  HAVING count(*) >= 2)
SELECT name
FROM places
WHERE id IN (
  SELECT spot
  FROM popular);
-- {"name":"Pier Coffee Q7"}
```

**182. Chain two common table expressions**

```sql
WITH rated AS (
  SELECT spot, stars
  FROM visits
  WHERE stars >= 4), winners AS (
  SELECT spot
  FROM rated
  GROUP BY spot
  HAVING count(*) > 1)
SELECT name
FROM places
WHERE id IN (
  SELECT spot
  FROM winners);
-- {"name":"Pier Coffee Q7"}
```

**183. Find places that have visits but no perfect score**

```sql
SELECT name
FROM places
WHERE id IN (
  SELECT spot
  FROM visits) AND id NOT IN (
  SELECT spot
  FROM visits
  WHERE stars = 5)
ORDER BY name;
-- {"name":"Hill Coffee Q7"}
-- {"name":"Wood Park Q7"}
```

## Window functions

Use a window to keep the detail rows. The order inside `OVER` drives the calculation. The final
`ORDER BY` controls display. Include a tie breaker when you need one specific winner.

**184. Number a member’s visits**

```sql
SELECT id, row_number() OVER (PARTITION BY guest
  ORDER BY stamp, id) AS seq
FROM visits
WHERE guest = 'a01'
ORDER BY id;
-- {"id":1,"seq":1}
-- {"id":3,"seq":2}
-- {"id":6,"seq":3}
```

**185. Compare competition rank with dense rank**

```sql
SELECT id, rank() OVER (ORDER BY fee) AS r, dense_rank() OVER (ORDER BY fee) AS dense
FROM places
WHERE live = true
ORDER BY fee, id;
-- {"id":"park","r":1,"dense":1}
-- {"id":"wood","r":1,"dense":1}
-- {"id":"pier","r":3,"dense":2}
-- {"id":"hill","r":4,"dense":3}
-- {"id":"arts","r":5,"dense":4}
```

**186. Show the running bill**

```sql
SELECT id, sum(cost) OVER (ORDER BY id) AS balance
FROM visits
WHERE guest = 'a01'
ORDER BY id;
-- {"id":1,"balance":0}
-- {"id":3,"balance":6}
-- {"id":6,"balance":10}
```

**187. Show the previous rating**

```sql
SELECT id, lag(stars) OVER (PARTITION BY guest
  ORDER BY id) AS previous
FROM visits
WHERE guest = 'a01'
ORDER BY id;
-- {"id":1,"previous":null}
-- {"id":3,"previous":5}
-- {"id":6,"previous":3}
```

**188. Show the next visit date**

```sql
SELECT id, lead(stamp) OVER (ORDER BY id) AS next_date
FROM visits
WHERE guest = 'b01'
ORDER BY id;
-- {"id":2,"next_date":"2026-03-04"}
-- {"id":5,"next_date":null}
```

**189. Keep individual fees beside the category total**

```sql
SELECT id, fee, sum(fee) OVER (PARTITION BY kind) AS total
FROM places
WHERE kind = 'cafe'
ORDER BY id;
-- {"id":"hill","fee":6,"total":12}
-- {"id":"old","fee":2,"total":12}
-- {"id":"pier","fee":4,"total":12}
```

**190. Return a page with the full matching count**

```sql
SELECT id, count(*) OVER () AS found
FROM places
WHERE live = true
ORDER BY id
LIMIT 2;
-- {"id":"arts","found":5}
-- {"id":"hill","found":5}
```

**191. Choose the latest visit per guest**

```sql
SELECT guest, spot
FROM (
  SELECT guest, spot, row_number() OVER (PARTITION BY guest
    ORDER BY stamp DESC, id DESC) AS seq
  FROM visits) AS recent
WHERE seq = 1
ORDER BY guest;
-- {"guest":"a01","spot":"pier"}
-- {"guest":"b01","spot":"arts"}
-- {"guest":"c1","spot":"wood"}
```

**192. Pick the best review per venue**

```sql
SELECT spot, guest
FROM (
  SELECT spot, guest, row_number() OVER (PARTITION BY spot
    ORDER BY stars DESC, id) AS pos
  FROM visits) AS ranked
WHERE pos = 1
ORDER BY spot
LIMIT 3;
-- {"spot":"arts","guest":"b01"}
-- {"spot":"hill","guest":"a01"}
-- {"spot":"park","guest":"a01"}
```

## Combine graph, search, location and reports

Use a traversal to select candidates, then apply scalar filters or a subquery before a final
ranking. Moving a `LIMIT` inside a derived table restricts which records can participate in
later filtering or grouping.

**193. Search an individual bookmark list**

```sql
SELECT name FROM members:a01->saved WHERE match(name, 'coffee');
-- {"name":"Pier Coffee Q7"}
```

**194. Rank a friend’s live bookmarks by embedding**

```sql
SELECT id
FROM members:a01->follows->saved
WHERE live = true
ORDER BY distance(embedding, [1,0,0])
LIMIT 1;
-- {"id":"pier"}
```

**195. Search for a misspelled bookmark near the map center**

```sql
SELECT name
FROM members:a01->saved
WHERE lat BETWEEN -0.010 AND 0.010
  AND lon BETWEEN -0.010 AND 0.010
  AND similar(name, 'Harbr Park Q7') > 0.2;
-- {"name":"Harbor Park Q7"}
```

**196. Find saved venues visited by another user**

```sql
SELECT name
FROM members:a01->saved
WHERE id IN (
  SELECT spot
  FROM visits
  WHERE guest = 'b01');
-- {"name":"Pier Coffee Q7"}
```

**197. Find reviews of a friend’s saved venues**

```sql
SELECT spot, count(*) AS reviews, max(stars) AS best
FROM visits
WHERE spot IN (
  SELECT id
  FROM members:b01->saved
  WHERE live = true)
GROUP BY spot
ORDER BY spot;
-- {"spot":"arts","reviews":1,"best":5}
-- {"spot":"pier","reviews":3,"best":5}
```

**198. Combine a tag, a word and a vector**

```sql
SELECT name
FROM places
WHERE any(tags, '=', 'coffee') AND match(name, 'coffee')
ORDER BY distance(embedding, [1,0,0])
LIMIT 1;
-- {"name":"Pier Coffee Q7"}
```

**199. Find a nearby saved place with strong reviews**

```sql
SELECT name
FROM members:a01->saved
WHERE lat BETWEEN -0.010 AND 0.010 AND lon BETWEEN -0.010 AND 0.010 AND id IN (
  SELECT spot
  FROM visits
  GROUP BY spot
  HAVING avg(stars) >= 4.5);
-- {"name":"Harbor Park Q7"}
```

**200. Find the nearest art vector among friends’ choices with a perfect review**

```sql
SELECT name
FROM members:a01->follows->saved
WHERE id IN (
  SELECT spot
  FROM visits
  WHERE stars = 5)
ORDER BY distance(embedding, [0,0,1])
LIMIT 1;
-- {"name":"Bay Arts Q7"}
```

**201. Count categories among the two closest coffee vectors**

```sql
SELECT kind, count(*) AS n
FROM (
  SELECT kind
  FROM places
  WHERE live = true
  ORDER BY distance(embedding, [1,0,0])
  LIMIT 2) AS shortlist
GROUP BY kind;
-- {"kind":"cafe","n":2}
```

**202. Rank live venues reviewed by contacts within two hops**

```sql
SELECT name
FROM places
WHERE live = true AND id IN (
  SELECT spot
  FROM visits
  WHERE guest IN (
    SELECT id
    FROM members:a01->follows DEPTH 2))
ORDER BY distance(embedding, [0,1,0]), id
LIMIT 2;
-- {"name":"Wood Park Q7"}
-- {"name":"Bay Arts Q7"}
```

**203. Find the cheapest visible saved match by word and host status**

```sql
SELECT name
FROM members:a01->saved
WHERE match(name, 'coffee') AND host IN (
  SELECT id
  FROM members
  WHERE active = true)
  AND lat BETWEEN -0.010 AND 0.010
  AND lon BETWEEN -0.010 AND 0.010
ORDER BY fee
LIMIT 1;
-- {"name":"Pier Coffee Q7"}
```

**204. Rank nearby bookmarks by topic after filtering on grouped review totals**

```sql
SELECT id, trim(name) AS title
FROM members:a01->saved
WHERE lat BETWEEN -0.010 AND 0.010 AND lon BETWEEN -0.010 AND 0.010 AND id IN (
  SELECT spot
  FROM visits
  GROUP BY spot
  HAVING avg(stars) >= 4)
ORDER BY distance(embedding, [0,1,0])
LIMIT 2;
-- {"id":"park","title":"Harbor Park Q7"}
-- {"id":"pier","title":"Pier Coffee Q7"}
```

**205. Choose one highly rated coffee venue per area**

```sql
WITH candidates AS (
  SELECT area, name, fee
  FROM places
  WHERE live = true AND match(name, 'coffee') AND id IN (
    SELECT spot
    FROM visits
    GROUP BY spot
    HAVING avg(stars) >= 4))
SELECT area, name
FROM (
  SELECT area, name, row_number() OVER (PARTITION BY area
    ORDER BY fee, name) AS pos
  FROM candidates) AS ranked
WHERE pos = 1
ORDER BY area;
-- {"area":"Bay","name":"Pier Coffee Q7"}
```

**206. Group nearby saved venues after a review filter and vector shortlist**

```sql
WITH nearby AS (
  SELECT kind, fee
  FROM members:a01->saved
  WHERE lat BETWEEN -0.010 AND 0.010 AND lon BETWEEN -0.010 AND 0.010 AND id IN (
    SELECT spot
    FROM visits
    GROUP BY spot
    HAVING avg(stars) >= 4)
  ORDER BY distance(embedding, [0,1,0])
  LIMIT 2)
SELECT kind, count(*) AS n, sum(fee) AS total
FROM nearby
GROUP BY kind
ORDER BY kind;
-- {"kind":"cafe","n":1,"total":4}
-- {"kind":"park","n":1,"total":0}
```

## Plans and index selection

`EXPLAIN` describes a plan without returning the actual matches. Look for an index name and
check which conditions still appear as filters. Plans can change as the data and statistics
change. `ANALYZE SELECT` executes the query and includes timings. Run `ANALYZE;` after a large
load to refresh statistics.

**207. Inspect the composite equality and range lookup**

```sql
EXPLAIN SELECT id FROM places WHERE area = 'Bay' AND fee BETWEEN 3 AND 10;
-- {"depth":0,"operator":"Project","detail":"id","est_rows":1}
-- {"depth":1,"operator":"IndexScan","detail":"by_area_fee (area = 'Bay', fee >= 3 <= 10) (entries only)","est_rows":1}
```

**208. Inspect the scalar path index**

```sql
EXPLAIN SELECT id FROM places WHERE details.seats > 20;
-- {"depth":0,"operator":"Project","detail":"id","est_rows":2}
-- {"depth":1,"operator":"IndexScan","detail":"by_seats (details.seats > 20)","est_rows":2}
```

**209. Check a partial index with its predicate present**

```sql
EXPLAIN SELECT id FROM places WHERE live = true AND fee < 5;
-- {"depth":0,"operator":"Project","detail":"id","est_rows":1}
-- {"depth":1,"operator":"IndexScan","detail":"open_price (fee < 5; partial)","est_rows":1}
```

**210. Compare a query that must include closed venues**

```sql
EXPLAIN SELECT id FROM places WHERE fee < 5;
-- {"depth":0,"operator":"Project","detail":"id","est_rows":1}
-- {"depth":1,"operator":"Filter","detail":"fee < 5","est_rows":1}
-- {"depth":2,"operator":"CollectionScan","detail":"places","est_rows":6}
```

**211. Inspect the latitude range and residual longitude test**

```sql
EXPLAIN SELECT id
FROM places
WHERE lat BETWEEN -0.005 AND 0.005 AND lon BETWEEN -0.006 AND 0.006;
-- {"depth":0,"operator":"Project","detail":"id","est_rows":1}
-- {"depth":1,"operator":"Filter","detail":"lon BETWEEN -0.006 AND 0.006","est_rows":1}
-- {"depth":2,"operator":"IndexScan","detail":"by_lat (lat >= -0.005 <= 0.005)","est_rows":2}
```

**212. Inspect exact nearest-neighbor retrieval**

```sql
EXPLAIN SELECT id FROM places ORDER BY distance(embedding, [1,0,0]) LIMIT 2;
-- {"depth":0,"operator":"Limit","detail":"2","est_rows":1}
-- {"depth":1,"operator":"Project","detail":"id","est_rows":1}
-- {"depth":2,"operator":"Filter","detail":"DISTANCE(embedding, [1,0,0]) IS NOT NULL","est_rows":1}
-- {"depth":3,"operator":"VectorScan","detail":"interests (distance [1,0,0], flat)","est_rows":6}
```

**213. Inspect a text search**

```sql
EXPLAIN SELECT id FROM places WHERE match(name, 'coffee');
-- {"depth":0,"operator":"Project","detail":"id","est_rows":1}
-- {"depth":1,"operator":"Filter","detail":"MATCH(name, 'coffee')","est_rows":1}
-- {"depth":2,"operator":"TextScan","detail":"words (match 'coffee')","est_rows":1}
```

## Try a write and roll it back

Each block includes its own `BEGIN` and `ROLLBACK`. Submit each statement separately, in order,
on one idle handle. The illustrated rows come from the statement immediately before `ROLLBACK`.
Submitting the block as a single script can return no rows. The original fixture stays intact.

**214. Add a visit using a generated integer id**

```sql
BEGIN;
INSERT INTO visits (guest, spot, stars, cost, stamp)
VALUES ('d01','pier',4,4,'2026-04-04');
ROLLBACK;
-- {"id":8}
```

**215. Update a nested field without replacing the document**

```sql
BEGIN;
UPDATE places SET details.seats = details.seats + 2 WHERE id = 'pier';
SELECT details.seats AS seats FROM places WHERE id = 'pier';
ROLLBACK;
-- {"seats":20}
```

**216. Change membership of the partial index**

```sql
BEGIN;
UPDATE places SET live = true WHERE id = 'old';
SELECT id FROM places WHERE live = true AND fee < 3 ORDER BY id;
ROLLBACK;
-- {"id":"old"}
-- {"id":"park"}
-- {"id":"wood"}
```

**217. Delete selected events by condition**

```sql
BEGIN;
DELETE FROM visits WHERE stamp < '2026-03-02';
ROLLBACK;
-- {"affected":2}
```

**218. Remove one bookmark and read the changed graph**

```sql
BEGIN;
UNLINK members:a01 ->saved-> places:pier;
SELECT name FROM members:a01->saved;
ROLLBACK;
-- {"name":"Harbor Park Q7"}
```

**219. Add a bookmark and count the new total**

```sql
BEGIN;
LINK members:a01 ->saved-> places:wood;
SELECT count(*) AS n FROM members:a01->saved;
ROLLBACK;
-- {"n":3}
```

**220. Test a new nested document with a fixed key**

```sql
BEGIN;
PUT members:guest {"name":"Guest","home":"Bay"};
SELECT name, active FROM members WHERE id = 'guest';
ROLLBACK;
-- {"name":"Guest","active":true}
```

**221. Test deleting a record by key**

```sql
BEGIN;
DELETE visits:7;
SELECT count(*) AS n FROM visits;
ROLLBACK;
-- {"n":6}
```

**222. Confirm the original visit count**

```sql
SELECT count(*) AS n FROM visits;
-- {"n":7}
```

## Encrypted data and mixed queries

Only this section requires an encryption key. Open the database with a key as described in
[encryption](encryption.md) before running the setup below. The CLI reads `EDBE_KEY`. Use a
disposable key for this exercise. All examples use fictional data. Keep plaintext out of SQL
logs and bind real inputs.

`hint` is automatically decrypted on read. `payload` holds the result of an explicit `encrypt`
call and requires `decrypt`. Use an ordinary field or a reference to find candidates before
reading protected content.

Run this additional setup once.

```sql
CREATE COLLECTION tips ID STRING (spot REF places, hint ENCRYPTED, payload ANY);
INSERT INTO tips (id, spot, hint, payload)
  VALUES ('t1','pier','  Upper deck  ',encrypt('Blue door'));
INSERT INTO tips (id, spot, hint, payload)
  VALUES ('t2','park','  East gate  ',encrypt('Oak tree'));
```

**223. Read a declared encrypted field and normalize whitespace**

```sql
SELECT trim(hint) AS hint FROM tips WHERE id = 't1';
-- {"hint":"Upper deck"}
```

**224. Decrypt a payload after a reference lookup**

```sql
SELECT decrypt(payload) AS clue FROM tips WHERE spot = 'park';
-- {"clue":"Oak tree"}
```

**225. Compare decrypted text after narrowing by spot**

```sql
SELECT id FROM tips WHERE spot = 'pier' AND lower(decrypt(payload)) = 'blue door';
-- {"id":"t1"}
```

**226. Round-trip a computed number**

```sql
SELECT decrypt(encrypt(fee + 2)) AS total FROM places WHERE id = 'pier';
-- {"total":6}
```

**227. Join a saved venue to its protected directions**

```sql
SELECT p.name AS venue, trim(t.hint) AS hint, decrypt(t.payload) AS clue
FROM tips t
JOIN places p ON p.id = t.spot
WHERE t.spot IN (
  SELECT id
  FROM members:a01->saved)
ORDER BY p.name;
-- {"venue":"Harbor Park Q7","hint":"East gate","clue":"Oak tree"}
-- {"venue":"Pier Coffee Q7","hint":"Upper deck","clue":"Blue door"}
```

**228. Combine traversal, reviews, location, a vector and a protected hint**

```sql
WITH picks AS (
  SELECT id
  FROM members:a01->saved
  WHERE lat BETWEEN -0.010 AND 0.010 AND lon BETWEEN -0.010 AND 0.010 AND id IN (
    SELECT spot
    FROM visits
    GROUP BY spot
    HAVING avg(stars) >= 4)
  ORDER BY distance(embedding, [0,1,0])
  LIMIT 1)
SELECT spot, trim(hint) AS directions, decrypt(payload) AS clue
FROM tips
WHERE spot IN (
  SELECT id
  FROM picks);
-- {"spot":"park","directions":"East gate","clue":"Oak tree"}
```

[Field types and indexes](field-types.md) · [Query reference](query-language.md) · [SDK best practices](README.md#language-sdks)
