# SQL query cookbook

**edbe 0.1.9 (Alpha)**

Build a guide to a fictional city with six places, four members and seven visits. Start with the shared
setup, then pick any recipe. Each example includes its expected rows as SQL comments.
For syntax and limits see the [query language](query-language.md). For storage choices
see [field types and indexes](field-types.md).

## Find a recipe

- [Read documents and page results](#read-documents-and-page-results) · 1
- [Text, numbers and dates](#text-numbers-and-dates) · 15
- [Nested fields, arrays and references](#nested-fields-arrays-and-references) · 29
- [Latitude, longitude and nearby places](#latitude-longitude-and-nearby-places) · 42
- [Full-text and typo-tolerant search](#full-text-and-typo-tolerant-search) · 53
- [Vector retrieval](#vector-retrieval) · 63
- [Graph traversal](#graph-traversal) · 73
- [Joins and grouped reports](#joins-and-grouped-reports) · 85
- [Subqueries and common table expressions](#subqueries-and-common-table-expressions) · 98
- [Window functions](#window-functions) · 112
- [Combine graph, search, location and reports](#combine-graph-search-location-and-reports) · 121
- [Plans and index selection](#plans-and-index-selection) · 135
- [Try a write and roll it back](#try-a-write-and-roll-it-back) · 142
- [Encrypted data and mixed queries](#encrypted-data-and-mixed-queries) · 151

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

**1. Fetch one document by address**

```sql
GET members:a01;
-- {"id":"a01","active":true,"home":"Bay","name":"A01"}
```

**2. Project the bare id and the collection**

```sql
SELECT id, collection, name FROM places WHERE id = 'pier';
-- {"id":"pier","collection":"places","name":"Pier Coffee Q7"}
```

**3. List open venues alphabetically**

```sql
SELECT name FROM places WHERE live = true ORDER BY name;
-- {"name":"Bay Arts Q7"}
-- {"name":"Harbor Park Q7"}
-- {"name":"Hill Coffee Q7"}
-- {"name":"Pier Coffee Q7"}
-- {"name":"Wood Park Q7"}
```

**4. Find a unique venue by its exact name**

```sql
SELECT id FROM places WHERE name = 'Hill Coffee Q7';
-- {"id":"hill"}
```

**5. Get a set of categories**

```sql
SELECT DISTINCT kind FROM places ORDER BY kind;
-- {"kind":"cafe"}
-- {"kind":"museum"}
-- {"kind":"park"}
```

**6. Combine a category list with a price ceiling**

```sql
SELECT id FROM places WHERE kind IN ('cafe','museum') AND fee <= 5 ORDER BY id;
-- {"id":"old"}
-- {"id":"pier"}
```

**7. Find prices in an inclusive range**

```sql
SELECT id FROM places WHERE fee BETWEEN 4 AND 6 ORDER BY fee;
-- {"id":"pier"}
-- {"id":"hill"}
```

**8. Exclude closed venues and two categories**

```sql
SELECT id
FROM places
WHERE live = true AND kind NOT IN ('cafe','museum')
ORDER BY id;
-- {"id":"park"}
-- {"id":"wood"}
```

**9. Start a page ordered by text id**

```sql
SELECT id FROM places ORDER BY id LIMIT 2;
-- {"id":"arts"}
-- {"id":"hill"}
```

**10. Resume after the last text id**

```sql
SELECT id FROM places WHERE id > 'hill' ORDER BY id LIMIT 2;
-- {"id":"old"}
-- {"id":"park"}
```

**11. Start a page with tied prices**

```sql
SELECT fee, id FROM places WHERE live = true ORDER BY fee, id LIMIT 1;
-- {"fee":0,"id":"park"}
```

**12. Continue after the price and id pair**

```sql
SELECT fee, id
FROM places
WHERE live = true AND (fee > 0 OR (fee = 0 AND id > 'park'))
ORDER BY fee, id
LIMIT 2;
-- {"fee":0,"id":"wood"}
-- {"fee":4,"id":"pier"}
```

**13. Read the latest visits first**

```sql
SELECT id, stamp FROM visits ORDER BY stamp DESC, id DESC LIMIT 2;
-- {"id":7,"stamp":"2026-04-02"}
-- {"id":6,"stamp":"2026-04-01"}
```

**14. Skip a small fixed number of rows**

```sql
SELECT id FROM visits ORDER BY id LIMIT 2 OFFSET 3;
-- {"id":4}
-- {"id":5}
```

## Text, numbers and dates

Store calendar dates consistently. A half-open interval includes the first day and excludes the
next month. Keeping the stored field on its own side of the comparison lets the planner
consider a range index.

**15. Find a name prefix**

```sql
SELECT id FROM places WHERE name LIKE 'Hill%';
-- {"id":"hill"}
```

**16. Normalize a search term**

```sql
SELECT id FROM places WHERE lower(name) = lower(trim('  PIER COFFEE Q7  '));
-- {"id":"pier"}
```

**17. Build a display label**

```sql
SELECT concat_ws(' / ', area, upper(kind), name) AS label
FROM places
WHERE id = 'pier';
-- {"label":"Bay / CAFE / Pier Coffee Q7"}
```

**18. Extract a name fragment**

```sql
SELECT substr(name, 1, 4) AS prefix, length(name) AS chars
FROM places
WHERE id = 'hill';
-- {"prefix":"Hill","chars":14}
```

**19. Locate and replace a word**

```sql
SELECT instr(name, 'Coffee') AS pos, replace(name, 'Coffee', 'Cafe') AS title
FROM places
WHERE id = 'pier';
-- {"pos":6,"title":"Pier Cafe Q7"}
```

**20. Strip punctuation from either side**

```sql
SELECT ltrim('...Pier', '.') AS a, rtrim('Park!', '!') AS b
FROM places
WHERE id = 'park';
-- {"a":"Pier","b":"Park"}
```

**21. Estimate a fee after tax**

```sql
SELECT id, round(fee * 1.075, 2) AS billed FROM places WHERE fee > 4 ORDER BY id;
-- {"id":"arts","billed":12.9}
-- {"id":"hill","billed":6.45}
```

**22. Find fees far from the target**

```sql
SELECT id FROM places WHERE abs(fee - 5) > 5 ORDER BY id;
-- {"id":"arts"}
```

**23. Split visit ids into two buckets**

```sql
SELECT id FROM visits WHERE mod(id, 2) = 0 ORDER BY id;
-- {"id":2}
-- {"id":4}
-- {"id":6}
```

**24. Read March visits**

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

**25. Compute the day after a visit**

```sql
SELECT date(stamp, '+1 day') AS tomorrow FROM visits WHERE id = 6;
-- {"tomorrow":"2026-04-02"}
```

**26. Convert midnight UTC to Unix seconds**

```sql
SELECT unixepoch(stamp) AS seconds FROM visits WHERE id = 1;
-- {"seconds":1772323200}
```

**27. Report spending by calendar month**

```sql
SELECT strftime('%Y-%m', stamp) AS month, sum(cost) AS total
FROM visits
GROUP BY month
ORDER BY month;
-- {"month":"2026-03","total":30}
-- {"month":"2026-04","total":4}
```

**28. Return the newest date for each guest**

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

**29. Filter the indexed nested field**

```sql
SELECT id, details.seats AS seats
FROM places
WHERE details.seats >= 30
ORDER BY seats;
-- {"id":"hill","seats":32}
-- {"id":"arts","seats":80}
```

**30. Substitute zero for missing seat counts**

```sql
SELECT id, coalesce(details.seats, 0) AS seats
FROM places
WHERE area = 'Hill'
ORDER BY id;
-- {"id":"hill","seats":32}
-- {"id":"wood","seats":0}
```

**31. Find missing or null values**

```sql
SELECT id FROM places WHERE extra IS NULL ORDER BY id;
-- {"id":"arts"}
-- {"id":"hill"}
-- {"id":"old"}
-- {"id":"wood"}
```

**32. Read heterogeneous values from ANY**

```sql
SELECT id, extra FROM places WHERE extra IS NOT NULL ORDER BY id;
-- {"id":"park","extra":42}
-- {"id":"pier","extra":"wifi"}
```

**33. Read the first tag**

```sql
SELECT id, tags[0] AS tag FROM places WHERE live = true ORDER BY id LIMIT 3;
-- {"id":"arts","tag":"art"}
-- {"id":"hill","tag":"coffee"}
-- {"id":"park","tag":"water"}
```

**34. Find an empty tag array**

```sql
SELECT id FROM places WHERE length(tags) = 0;
-- {"id":"old"}
```

**35. Find a tag anywhere in the array**

```sql
SELECT id FROM places WHERE any(tags, '=', 'water') ORDER BY id;
-- {"id":"park"}
-- {"id":"pier"}
```

**36. Find a tag by pattern**

```sql
SELECT id FROM places WHERE any(tags, 'like', 'cof%') ORDER BY id;
-- {"id":"hill"}
-- {"id":"pier"}
```

**37. Match a scalar reference**

```sql
SELECT id FROM places WHERE host = 'a01' ORDER BY id;
-- {"id":"arts"}
-- {"id":"pier"}
```

**38. Match an array reference**

```sql
SELECT id FROM places WHERE any(helpers, '=', 'b01') ORDER BY id;
-- {"id":"hill"}
-- {"id":"pier"}
```

**39. Combine host and helper roles**

```sql
SELECT id FROM places WHERE host = 'a01' OR any(helpers, '=', 'a01') ORDER BY id;
-- {"id":"arts"}
-- {"id":"park"}
-- {"id":"pier"}
-- {"id":"wood"}
```

**40. Count helpers on open venues**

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

**41. Join a reference to its target**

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

**42. Filter the visible map rectangle**

```sql
SELECT id
FROM places
WHERE lat BETWEEN -0.005 AND 0.005 AND lon BETWEEN -0.006 AND 0.006
ORDER BY id;
-- {"id":"old"}
-- {"id":"park"}
-- {"id":"pier"}
```

**43. Find live places north of the map center**

```sql
SELECT name
FROM places
WHERE live = true AND lat > 0.000 AND lon BETWEEN -0.010 AND 0.010
ORDER BY lat;
-- {"name":"Pier Coffee Q7"}
-- {"name":"Harbor Park Q7"}
```

**44. Find places just west of the center**

```sql
SELECT id
FROM places
WHERE lon < 0.000 AND lat BETWEEN -0.010 AND 0.010
ORDER BY lon;
-- {"id":"old"}
```

**45. Handle a viewport that crosses the date line on a world map**

```sql
SELECT count(*) AS visible
FROM places
WHERE lat BETWEEN -1 AND 1 AND (lon >= 170 OR lon <= -170);
-- {"visible":0}
```

**46. Compute signed offsets in meters**

```sql
SELECT id, round((lon - 0.000) * 111200) AS east_m, round((lat - 0.000) * 111200) AS north_m
FROM places
WHERE id = 'park';
-- {"id":"park","east_m":222,"north_m":445}
```

**47. Rank by approximate local distance in meters**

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

**48. Filter by a local 500 meter radius after narrowing the box**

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

**49. Count categories on the map**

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

**50. Compute the extent of saved places**

```sql
SELECT min(lon) AS west, max(lon) AS east, min(lat) AS south, max(lat) AS north
FROM members:a01->saved;
-- {"west":0,"east":0.002,"south":0.001,"north":0.004}
```

**51. Find a nearby park suitable for play**

```sql
SELECT name
FROM places
WHERE lat BETWEEN -0.010 AND 0.010
  AND lon BETWEEN -0.010 AND 0.010
  AND any(tags, '=', 'play');
-- {"name":"Harbor Park Q7"}
```

**52. Find the cheapest open venue in each local latitude band**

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

**53. Search for a whole token**

```sql
SELECT id FROM places WHERE match(name, 'coffee') ORDER BY id;
-- {"id":"hill"}
-- {"id":"old"}
-- {"id":"pier"}
```

**54. Search an exact phrase**

```sql
SELECT id FROM places WHERE match(name, '"pier coffee Q7"');
-- {"id":"pier"}
```

**55. Find a token prefix**

```sql
SELECT id FROM places WHERE match(name, 'harb*');
-- {"id":"park"}
```

**56. Exclude a word**

```sql
SELECT id FROM places WHERE match(name, 'coffee -old') ORDER BY id;
-- {"id":"hill"}
-- {"id":"pier"}
```

**57. Rank reviews and break ties deterministically**

```sql
SELECT id, note FROM visits WHERE match(note, 'coffee') ORDER BY rank() DESC, id;
-- {"id":2,"note":"good coffee"}
-- {"id":4,"note":"great coffee"}
```

**58. Require two review terms**

```sql
SELECT id FROM visits WHERE match(note, 'quiet walk');
-- {"id":7}
```

**59. Count live matching venues by area**

```sql
SELECT area, count(*) AS n
FROM places
WHERE live = true AND match(name, 'coffee')
GROUP BY area
ORDER BY area;
-- {"area":"Bay","n":1}
-- {"area":"Hill","n":1}
```

**60. Recover a misspelling**

```sql
SELECT id, round(similar(name, 'Peir Coffee Q7'), 3) AS score
FROM places
WHERE similar(name, 'Peir Coffee Q7') > 0.3
ORDER BY score DESC, id
LIMIT 2;
-- {"id":"pier","score":0.619}
-- {"id":"old","score":0.5}
```

**61. Combine fuzzy matching and a category**

```sql
SELECT name
FROM places
WHERE kind = 'park' AND similar(name, 'Harbr Park Q7') > 0.2
ORDER BY similar(name, 'Harbr Park Q7') DESC
LIMIT 1;
-- {"name":"Harbor Park Q7"}
```

**62. Find venues with at least one review mentioning water**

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

**63. Find the two closest coffee vectors**

```sql
SELECT id FROM places ORDER BY distance(embedding, [1,0,0]) LIMIT 2;
-- {"id":"pier"}
-- {"id":"hill"}
```

**64. Ask for outdoor recommendations**

```sql
SELECT id FROM places ORDER BY distance(embedding, [0,1,0]) LIMIT 2;
-- {"id":"wood"}
-- {"id":"park"}
```

**65. Find the closest art venue**

```sql
SELECT name FROM places ORDER BY distance(embedding, [0,0,1]) LIMIT 1;
-- {"name":"Bay Arts Q7"}
```

**66. Show rounded distances for inspection**

```sql
SELECT id, round(distance(embedding, [1,0,0]), 3) AS d
FROM places
ORDER BY d, id
LIMIT 3;
-- {"id":"pier","d":0}
-- {"id":"hill","d":0.006}
-- {"id":"old","d":0.015}
```

**67. Exclude a known venue before choosing a neighbor**

```sql
SELECT id
FROM places
WHERE id != 'pier' AND live = true
ORDER BY distance(embedding, [1,0,0])
LIMIT 1;
-- {"id":"hill"}
```

**68. Find recommendations in the visible area**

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

**69. Require a tag before ranking**

```sql
SELECT name
FROM places
WHERE any(tags, '=', 'water')
ORDER BY distance(embedding, [1,0,0])
LIMIT 2;
-- {"name":"Pier Coffee Q7"}
-- {"name":"Harbor Park Q7"}
```

**70. Search by words and rerank with a vector**

```sql
SELECT name
FROM places
WHERE live = true AND match(name, 'coffee')
ORDER BY distance(embedding, [1,0,0])
LIMIT 2;
-- {"name":"Pier Coffee Q7"}
-- {"name":"Hill Coffee Q7"}
```

**71. Apply a distance threshold**

```sql
SELECT id FROM places WHERE distance(embedding, [1,0,0]) < 0.02 ORDER BY id;
-- {"id":"hill"}
-- {"id":"old"}
-- {"id":"pier"}
```

**72. Recommend an unseen place**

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

**73. Read outgoing follows**

```sql
SELECT name FROM members:a01->follows;
-- {"name":"B01"}
```

**74. Read incoming follows**

```sql
SELECT name FROM members:c1<-follows;
-- {"name":"B01"}
```

**75. Follow exactly two edges**

```sql
SELECT name FROM members:a01->follows->follows;
-- {"name":"C1"}
```

**76. Reach people within three hops**

```sql
SELECT name FROM members:a01->follows DEPTH 3 ORDER BY name;
-- {"name":"B01"}
-- {"name":"C1"}
-- {"name":"D01"}
```

**77. Find the people who bookmarked a place**

```sql
SELECT name FROM places:pier<-saved ORDER BY name;
-- {"name":"A01"}
-- {"name":"B01"}
```

**78. Show venues saved by a friend**

```sql
SELECT name FROM members:a01->follows->saved WHERE live = true ORDER BY name;
-- {"name":"Bay Arts Q7"}
-- {"name":"Pier Coffee Q7"}
```

**79. Find an open recommendation two contacts away**

```sql
SELECT id FROM members:a01->follows->follows->saved WHERE fee = 0 AND live = true;
-- {"id":"wood"}
```

**80. Filter a traversal by an array element**

```sql
SELECT id FROM members:a01->saved WHERE any(tags, '=', 'play');
-- {"id":"park"}
```

**81. Group saved venues by category**

```sql
SELECT kind, count(*) AS n FROM members:b01->saved GROUP BY kind ORDER BY kind;
-- {"kind":"cafe","n":2}
-- {"kind":"museum","n":1}
```

**82. Compute the cost of visiting every open bookmark**

```sql
SELECT sum(fee) AS total FROM members:b01->saved WHERE live = true;
-- {"total":16}
```

**83. Find venues saved by both members**

```sql
SELECT name FROM members:a01->saved WHERE id IN (SELECT id FROM members:b01->saved);
-- {"name":"Pier Coffee Q7"}
```

**84. Suggest something a friend saved that A01 has not**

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

**85. Show a receipt with member and venue**

```sql
SELECT m.name AS guest, p.name AS venue, v.cost AS paid
FROM visits v
JOIN members m ON m.id = v.guest
JOIN places p ON p.id = v.spot
WHERE v.id = 5;
-- {"guest":"B01","venue":"Bay Arts Q7","paid":12}
```

**86. Count visits including members with none**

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

**87. Include venues without a five-star review**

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

**88. Find members with no visits**

```sql
SELECT m.name AS member
FROM members m
LEFT JOIN visits v ON v.guest = m.id
WHERE v.id IS NULL;
-- {"member":"D01"}
```

**89. Pair distinct venues of the same kind**

```sql
SELECT a.id AS first, b.id AS second
FROM places a
JOIN places b ON b.kind = a.kind
WHERE a.id < b.id AND a.live = true AND b.live = true
ORDER BY a.id;
-- {"first":"hill","second":"pier"}
-- {"first":"park","second":"wood"}
```

**90. Count visits and spending by guest**

```sql
SELECT guest, count(*) AS n, sum(cost) AS paid
FROM visits
GROUP BY guest
ORDER BY paid DESC, guest;
-- {"guest":"b01","n":2,"paid":16}
-- {"guest":"a01","n":3,"paid":10}
-- {"guest":"c1","n":2,"paid":8}
```

**91. Filter before grouping and after grouping**

```sql
SELECT spot, count(*) AS n
FROM visits
WHERE stars >= 4
GROUP BY spot
HAVING count(*) >= 2;
-- {"spot":"pier","n":3}
```

**92. Show rating range and rounded average**

```sql
SELECT spot, min(stars) AS low, max(stars) AS high, round(avg(stars), 2) AS mean
FROM visits
GROUP BY spot
HAVING count(*) > 1;
-- {"spot":"pier","low":4,"high":5,"mean":4.33}
```

**93. Group by two keys**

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

**94. Count present fields separately from records**

```sql
SELECT count(*) AS total, count(details.seats) AS with_seats FROM places;
-- {"total":6,"with_seats":3}
```

**95. Find the highest grossing category**

```sql
SELECT p.kind AS category, sum(v.cost) AS paid
FROM visits v
JOIN places p ON p.id = v.spot
GROUP BY p.kind
ORDER BY paid DESC
LIMIT 1;
-- {"category":"cafe","paid":22}
```

**96. Group visits by the host rather than the guest**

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

**97. Count visitors once per venue using a derived table**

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

**98. Compare a fee with the average fee**

```sql
SELECT id FROM places WHERE fee > (SELECT avg(fee) FROM places) ORDER BY id;
-- {"id":"arts"}
-- {"id":"hill"}
```

**99. Find hosts of open parks**

```sql
SELECT name
FROM members
WHERE id IN (
  SELECT host
  FROM places
  WHERE kind = 'park' AND live = true);
-- {"name":"B01"}
```

**100. Find a member with no visits using an anti-join**

```sql
SELECT m.name AS member
FROM members m
WHERE NOT EXISTS (
  SELECT 1
  FROM visits v
  WHERE v.guest = m.id);
-- {"member":"D01"}
```

**101. Find a venue with a perfect review**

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

**102. Find people who visited their own venue**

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

**103. Find people who paid for a visit to a different area**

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

**104. Project a correlated count**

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

**105. Compare to the average in the same category**

```sql
SELECT p.name AS venue
FROM places p
WHERE p.fee > (
  SELECT avg(q.fee)
  FROM places q
  WHERE q.kind = p.kind);
-- {"venue":"Hill Coffee Q7"}
```

**106. Find guests of the most frequently visited place**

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

**107. Average the per-guest totals**

```sql
SELECT round(avg(total), 2) AS mean
FROM (
  SELECT guest, sum(cost) AS total
  FROM visits
  GROUP BY guest) AS bills;
-- {"mean":11.33}
```

**108. Attach a grouped report to member names**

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

**109. Name and reuse a shortlist**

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

**110. Chain two common table expressions**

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

**111. Find places that have visits but no perfect score**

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

**112. Number a member’s visits**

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

**113. Compare competition rank with dense rank**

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

**114. Show the running bill**

```sql
SELECT id, sum(cost) OVER (ORDER BY id) AS balance
FROM visits
WHERE guest = 'a01'
ORDER BY id;
-- {"id":1,"balance":0}
-- {"id":3,"balance":6}
-- {"id":6,"balance":10}
```

**115. Show the previous rating**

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

**116. Show the next visit date**

```sql
SELECT id, lead(stamp) OVER (ORDER BY id) AS next_date
FROM visits
WHERE guest = 'b01'
ORDER BY id;
-- {"id":2,"next_date":"2026-03-04"}
-- {"id":5,"next_date":null}
```

**117. Keep individual fees beside the category total**

```sql
SELECT id, fee, sum(fee) OVER (PARTITION BY kind) AS total
FROM places
WHERE kind = 'cafe'
ORDER BY id;
-- {"id":"hill","fee":6,"total":12}
-- {"id":"old","fee":2,"total":12}
-- {"id":"pier","fee":4,"total":12}
```

**118. Return a page with the full matching count**

```sql
SELECT id, count(*) OVER () AS found
FROM places
WHERE live = true
ORDER BY id
LIMIT 2;
-- {"id":"arts","found":5}
-- {"id":"hill","found":5}
```

**119. Choose the latest visit per guest**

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

**120. Pick the best review per venue**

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

**121. Search an individual bookmark list**

```sql
SELECT name FROM members:a01->saved WHERE match(name, 'coffee');
-- {"name":"Pier Coffee Q7"}
```

**122. Rank a friend’s live bookmarks by embedding**

```sql
SELECT id
FROM members:a01->follows->saved
WHERE live = true
ORDER BY distance(embedding, [1,0,0])
LIMIT 1;
-- {"id":"pier"}
```

**123. Search for a misspelled bookmark near the map center**

```sql
SELECT name
FROM members:a01->saved
WHERE lat BETWEEN -0.010 AND 0.010
  AND lon BETWEEN -0.010 AND 0.010
  AND similar(name, 'Harbr Park Q7') > 0.2;
-- {"name":"Harbor Park Q7"}
```

**124. Find saved venues visited by another user**

```sql
SELECT name
FROM members:a01->saved
WHERE id IN (
  SELECT spot
  FROM visits
  WHERE guest = 'b01');
-- {"name":"Pier Coffee Q7"}
```

**125. Find reviews of a friend’s saved venues**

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

**126. Combine a tag, a word and a vector**

```sql
SELECT name
FROM places
WHERE any(tags, '=', 'coffee') AND match(name, 'coffee')
ORDER BY distance(embedding, [1,0,0])
LIMIT 1;
-- {"name":"Pier Coffee Q7"}
```

**127. Find a nearby saved place with strong reviews**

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

**128. Find the nearest art vector among friends’ choices with a perfect review**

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

**129. Count categories among the two closest coffee vectors**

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

**130. Rank live venues reviewed by contacts within two hops**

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

**131. Find the cheapest visible saved match by word and host status**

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

**132. Rank nearby bookmarks by topic after filtering on grouped review totals**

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

**133. Choose one highly rated coffee venue per area**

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

**134. Group nearby saved venues after a review filter and vector shortlist**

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

**135. Inspect the composite equality and range lookup**

```sql
EXPLAIN SELECT id FROM places WHERE area = 'Bay' AND fee BETWEEN 3 AND 10;
-- {"depth":0,"operator":"Project","detail":"id","est_rows":1}
-- {"depth":1,"operator":"IndexScan","detail":"by_area_fee (area = 'Bay', fee >= 3 <= 10) (entries only)","est_rows":1}
```

**136. Inspect the scalar path index**

```sql
EXPLAIN SELECT id FROM places WHERE details.seats > 20;
-- {"depth":0,"operator":"Project","detail":"id","est_rows":2}
-- {"depth":1,"operator":"IndexScan","detail":"by_seats (details.seats > 20)","est_rows":2}
```

**137. Check a partial index with its predicate present**

```sql
EXPLAIN SELECT id FROM places WHERE live = true AND fee < 5;
-- {"depth":0,"operator":"Project","detail":"id","est_rows":1}
-- {"depth":1,"operator":"IndexScan","detail":"open_price (fee < 5; partial)","est_rows":1}
```

**138. Compare a query that must include closed venues**

```sql
EXPLAIN SELECT id FROM places WHERE fee < 5;
-- {"depth":0,"operator":"Project","detail":"id","est_rows":1}
-- {"depth":1,"operator":"Filter","detail":"fee < 5","est_rows":1}
-- {"depth":2,"operator":"CollectionScan","detail":"places","est_rows":6}
```

**139. Inspect the latitude range and residual longitude test**

```sql
EXPLAIN SELECT id
FROM places
WHERE lat BETWEEN -0.005 AND 0.005 AND lon BETWEEN -0.006 AND 0.006;
-- {"depth":0,"operator":"Project","detail":"id","est_rows":1}
-- {"depth":1,"operator":"Filter","detail":"lon BETWEEN -0.006 AND 0.006","est_rows":1}
-- {"depth":2,"operator":"IndexScan","detail":"by_lat (lat >= -0.005 <= 0.005)","est_rows":2}
```

**140. Inspect exact nearest-neighbor retrieval**

```sql
EXPLAIN SELECT id FROM places ORDER BY distance(embedding, [1,0,0]) LIMIT 2;
-- {"depth":0,"operator":"Limit","detail":"2","est_rows":1}
-- {"depth":1,"operator":"Project","detail":"id","est_rows":1}
-- {"depth":2,"operator":"Filter","detail":"DISTANCE(embedding, [1,0,0]) IS NOT NULL","est_rows":1}
-- {"depth":3,"operator":"VectorScan","detail":"interests (distance [1,0,0], flat)","est_rows":6}
```

**141. Inspect a text search**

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

**142. Add a visit using a generated integer id**

```sql
BEGIN;
INSERT INTO visits (guest, spot, stars, cost, stamp)
VALUES ('d01','pier',4,4,'2026-04-04');
ROLLBACK;
-- {"id":8}
```

**143. Update a nested field without replacing the document**

```sql
BEGIN;
UPDATE places SET details.seats = details.seats + 2 WHERE id = 'pier';
SELECT details.seats AS seats FROM places WHERE id = 'pier';
ROLLBACK;
-- {"seats":20}
```

**144. Change membership of the partial index**

```sql
BEGIN;
UPDATE places SET live = true WHERE id = 'old';
SELECT id FROM places WHERE live = true AND fee < 3 ORDER BY id;
ROLLBACK;
-- {"id":"old"}
-- {"id":"park"}
-- {"id":"wood"}
```

**145. Delete selected events by condition**

```sql
BEGIN;
DELETE FROM visits WHERE stamp < '2026-03-02';
ROLLBACK;
-- {"affected":2}
```

**146. Remove one bookmark and read the changed graph**

```sql
BEGIN;
UNLINK members:a01 ->saved-> places:pier;
SELECT name FROM members:a01->saved;
ROLLBACK;
-- {"name":"Harbor Park Q7"}
```

**147. Add a bookmark and count the new total**

```sql
BEGIN;
LINK members:a01 ->saved-> places:wood;
SELECT count(*) AS n FROM members:a01->saved;
ROLLBACK;
-- {"n":3}
```

**148. Test a new nested document with a fixed key**

```sql
BEGIN;
PUT members:guest {"name":"Guest","home":"Bay"};
SELECT name, active FROM members WHERE id = 'guest';
ROLLBACK;
-- {"name":"Guest","active":true}
```

**149. Test deleting a record by key**

```sql
BEGIN;
DELETE visits:7;
SELECT count(*) AS n FROM visits;
ROLLBACK;
-- {"n":6}
```

**150. Confirm the original visit count**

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

**151. Read a declared encrypted field and normalize whitespace**

```sql
SELECT trim(hint) AS hint FROM tips WHERE id = 't1';
-- {"hint":"Upper deck"}
```

**152. Decrypt a payload after a reference lookup**

```sql
SELECT decrypt(payload) AS clue FROM tips WHERE spot = 'park';
-- {"clue":"Oak tree"}
```

**153. Compare decrypted text after narrowing by spot**

```sql
SELECT id FROM tips WHERE spot = 'pier' AND lower(decrypt(payload)) = 'blue door';
-- {"id":"t1"}
```

**154. Round-trip a computed number**

```sql
SELECT decrypt(encrypt(fee + 2)) AS total FROM places WHERE id = 'pier';
-- {"total":6}
```

**155. Join a saved venue to its protected directions**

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

**156. Combine traversal, reviews, location, a vector and a protected hint**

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
