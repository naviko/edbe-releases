# Examples

**edbe 0.1.10 (Alpha)**

Complete Node programs. Each assumes `const { Database } = require("edbe")` and
shows the exact values the calls return.

## 1. A task tracker: collections, ids, CRUD

```js
const db = new Database("tasks.edbe");

// Decide ids per collection. Tasks get readable numbers; users have natural keys.
db.execute(`
  CREATE COLLECTION tasks ID INTEGER START 1;
  CREATE COLLECTION users ID STRING;
  CREATE INDEX idx_task_status ON tasks(status, due);
`);                                                                          // undefined

db.put("users:m00001", { name: "M00001", email: "m00001@example.invalid" });     // undefined

// A task's owner is a user id: the collection is fixed, so the bare id is stored.
const t1 = db.insert("tasks", { title: "Write docs", status: "open", due: "2026-11-10", owner: "m00001" });
const t2 = db.insert("tasks", { title: "Ship", status: "open", due: "2026-11-12", owner: "m00001" });
// t1 === 1, t2 === 2   (numbers: the collection is ID INTEGER)

db.query("SELECT id, title FROM tasks WHERE status = ? ORDER BY due", ["open"]);
// [ { id: 1, title: "Write docs" }, { id: 2, title: "Ship" } ]

db.execute("UPDATE tasks SET status = 'done', done_at = ? WHERE id = ?", ["2026-11-09", t1]);   // undefined
db.get(`tasks:${t1}`);                                                // the address: collection:id
// { id: 1, done_at: "2026-11-09", due: "2026-11-10", owner: "m00001", status: "done", title: "Write docs" }

db.query("SELECT t.title, u.name FROM tasks t JOIN users u ON u.id = t.owner WHERE t.id = ?", [t1]);
// [ { "t.title": "Write docs", "u.name": "M00001" } ]

db.execute("UPDATE tasks SET done_at = NULL WHERE id = ?", [t1]);    // undefined; removes the field
db.get(`tasks:${t1}`);
// { id: 1, due: "2026-11-10", owner: "m00001", status: "done", title: "Write docs" }
db.delete(`tasks:${t2}`);                                             // undefined
db.query("SELECT COUNT(*) AS n FROM tasks");
// [ { n: 1 } ]
```

## 2. Relations and traversal

Edges model many-to-many relations and paths; a document field that holds an id is read
with a join. Both are shown.

```js
const db = new Database(":memory:");
db.put("users:m00001", { name: "M00001" });                           // undefined
db.put("users:a02", { name: "A02" });                                 // undefined
const org1 = db.insert("companies", { name: "Org1" });               // "018f6e2a-7c3b-7d41-9a2e-4f1c8b7d2a10"
const docs = db.insert("projects", { name: "Docs", company: org1 }); // "018f6e2a-7c3b-7d41-9a2e-4f1c8b7d2a11"; `company` holds Org1's id

// Edges connect addresses, so the generated ids are prefixed with their collection.
db.execute("LINK users:m00001 ->works_at-> ?", [`companies:${org1}`]);   // undefined
db.execute("LINK users:a02 ->works_at-> ?", [`companies:${org1}`]);      // undefined
db.execute("LINK users:m00001 ->friend-> users:a02");                    // undefined
db.execute("LINK ? ->member-> users:a02", [`projects:${docs}`]);         // undefined

// Who works at Org1: a reverse traversal from the generated address.
db.query("SELECT name FROM ?<-works_at ORDER BY name", [`companies:${org1}`]);
// [ { name: "A02" }, { name: "M00001" } ]

db.query("SELECT name FROM users:m00001->friend->works_at");            // two hops
// [ { name: "Org1" } ]

db.query("SELECT p.name FROM projects p JOIN companies c ON p.company = c.id WHERE c.name = 'Org1'");
// [ { "p.name": "Docs" } ]

db.query("SELECT COUNT(*) AS n FROM users:m00001->*");                   // any edge type
// [ { n: 2 } ]

db.delete("users:a02");                                                // removes her edges too
db.query(`SELECT name FROM 'companies:${org1}'<-works_at`);
// [ { name: "M00001" } ]
```

## 3. Search: full text, similarity, vectors

```js
const db = new Database(":memory:");
db.execute("CREATE TEXT INDEX ft_notes ON notes(title, body) LANGUAGE en;");   // undefined
// every put below returns undefined
db.put("notes:1", { title: "Deployment", body: "Deploy the local database to the server", tags: ["ops"] });
db.put("notes:2", { title: "Backups", body: "Back up the local database nightly", tags: ["ops", "data"] });
db.put("notes:3", { title: "Design", body: "Choose a colour palette", tags: ["ui"] });

db.query(`SELECT title, rank() AS r FROM notes WHERE match(body, 'local database -nightly') ORDER BY r DESC`);
// [ { title: "Deployment", r: 0.8689142725551414 } ]

db.query(`SELECT title FROM notes WHERE match(body, '"local database"') AND any(tags, '=', 'data')`);
// [ { title: "Backups" } ]

db.execute("CREATE TEXT INDEX tri_people ON people(name) TRIGRAM;");
db.put("people:1", { name: "J01 S2345" });
db.put("people:2", { name: "J0A1 S2Y45" });
db.query("SELECT name, similar(name, 'j01 s2345') AS s FROM people WHERE similar(name, 'j01 s2345') > 0.3 ORDER BY s DESC");
// [ { name: "J01 S2345", s: 1 }, { name: "J0A1 S2Y45", s: 0.35294117647058826 } ]

db.execute("CREATE VECTOR INDEX vx ON docs(embedding) DIMS 3 METRIC cosine;");
db.put("docs:a", { title: "a", embedding: [1, 0, 0] });
db.put("docs:b", { title: "b", embedding: [0.9, 0.1, 0] });
db.put("docs:c", { title: "c", embedding: [0, 1, 0] });
db.query("SELECT title, distance(embedding, ?) AS d FROM docs ORDER BY distance(embedding, ?) LIMIT 2", [[1, 0, 0], [1, 0, 0]]);
// [ { title: "a", d: 0 }, { title: "b", d: 0.006116271018981934 } ]
```

`ORDER BY d`, the alias of the `distance(...)` column, is the same query: the vector index
answers both.

## 4. Multi-tenant permissions

Each request runs under a label and a principal; the engine applies the rules inside every
statement, so queries need no tenant filter of their own.

```js
const db = new Database("app.edbe");

// Schema and rules are set up once, with full access.
db.execute(`
  CREATE COLLECTION orgs ID STRING;
  CREATE COLLECTION members ID STRING;
  CREATE COLLECTION docs;
  GRANT SELECT ON docs TO app WHERE org = @principal.org;
  GRANT INSERT, UPDATE(title, body), DELETE ON docs TO app WHERE org = @principal.org AND owner = @principal.id;
  GRANT SELECT(name) ON members TO app WHERE org = @principal.org;
`);                                                                 // undefined
// References store bare ids: `org` is an orgs id, `owner` a members id. The policies read
// the principal's own org through @principal.org and its id through @principal.id.
db.put("orgs:org1", { name: "Org1" });                          // undefined
db.put("members:m00001", { name: "M00001", org: "org1" });          // undefined
db.put("members:z01", { name: "Z01", org: "other" });           // undefined

// Per request: act as a member. The principal is an address, collection:id.
function asMember(member, fn) {
  db.setLabel("app");
  db.setPrincipal(`members:${member}`);
  try { return fn(); } finally { db.setLabel(null); db.setPrincipal(null); }
}

const id = asMember("m00001", () => db.insert("docs", { org: "org1", owner: "m00001", title: "Plan" }));
// id === "018f6e2a-7c3b-7d41-9a2e-4f1c8b7d2a10"

asMember("m00001", () => db.query("SELECT name FROM members"));
// [ { name: "M00001" } ]            Z01 is in another org; the policy hides him

asMember("m00001", () => db.get(`docs:${id}`));
// { id: "018f6e2a-7c3b-7d41-9a2e-4f1c8b7d2a10", org: "org1", owner: "m00001", title: "Plan" }

asMember("z01", () => db.query("SELECT title FROM docs"));
// []                              nothing from Org1 is visible to Z01

try {
  asMember("z01", () => db.insert("docs", { org: "org1", owner: "z01", title: "Spoof" }));
} catch (e) {
  e.code;   // "DB_ERR_DENIED"
}

try {
  asMember("m00001", () => db.execute("UPDATE docs SET org = 'other' WHERE id = ?", [id]));
} catch (e) {
  e.message;   // "DB_ERR_DENIED: label 'app' may not update field org of docs"
}
```

`setLabel` / `setPrincipal` are per handle and apply to transactions begun after them. A
server that serves many users from one handle sets them per request, as above.

## 5. Bulk loading and consistent reads

```js
const db = new Database("big.edbe", { mode: "fast" });
db.execute("CREATE COLLECTION events ID INTEGER;");

// One transaction per 1,000 rows: a batch on a Database commits once, or not at all.
// Use runMany instead if you need the generated IDs.
const ins = db.prepare("INSERT INTO events (n, kind) VALUES (?, ?)");
for (let batch = 0; batch < 100; batch++) {
  const rows = Array.from({ length: 1000 }, (_, i) =>
    [batch * 1000 + i, i % 3 === 0 ? "click" : "view"]);
  ins.executeMany(rows);   // 1000
}
db.query("SELECT COUNT(*) AS n FROM events");
// [ { n: 100000 } ]

// A read transaction sees one snapshot even while another process writes.
const r = db.begin("read");
const total = r.query("SELECT COUNT(*) AS n FROM events")[0].n;                         // 100000
const clicks = r.query("SELECT COUNT(*) AS n FROM events WHERE kind = 'click'")[0].n;   // 33400
r.rollback();                                                                            // undefined

// Long reports off the main thread (await: inside an async function or an ES module).
const top = await db.queryAsync("SELECT kind, COUNT(*) AS n FROM events GROUP BY kind ORDER BY n DESC");
// top === [ { kind: "view", n: 66600 }, { kind: "click", n: 33400 } ]

// Every row of a large result, at most a thousand at a time: the event loop turns between batches.
let views = 0;
for await (const e of db.iterate("SELECT kind FROM events")) if (e.kind === "view") views++;
// views === 66600
```

## 6. References, subqueries and queries as sources

```js
const db = new Database(":memory:");

// References are declared in the schema. The database checks every id and applies ON DELETE.
db.execute(`
  CREATE COLLECTION authors ID INTEGER (name TEXT NOT NULL, team TEXT);
  CREATE COLLECTION posts ID INTEGER (
    title   TEXT NOT NULL,
    words   INTEGER,
    author  REF authors NOT NULL ON DELETE CASCADE,
    editors REF authors[] ON DELETE REMOVE
  );
`);
const a01 = db.insert("authors", { name: "A01", team: "core" });   // 1
const b2 = db.insert("authors", { name: "B2", team: "docs" });     // 2
const c1 = db.insert("authors", { name: "C1", team: "core" });     // 3
db.insert("posts", { title: "Pages", words: 900, author: a01, editors: [b2, c1] });   // 1
db.insert("posts", { title: "Guides", words: 400, author: b2, editors: [a01] });      // 2
db.insert("posts", { title: "Trees", words: 1500, author: a01 });                     // 3

// A write that names a record that does not exist is refused.
try {
  db.insert("posts", { title: "Ghost", author: 9 });
} catch (e) {
  e.code;      // "DB_ERR_CONSTRAINT"
  e.message;   // "DB_ERR_CONSTRAINT: constraint: posts.author references authors:9, which does not exist"
}

// Conditions and joins on a reference need no index.
db.query("SELECT id, title FROM posts WHERE author = ? ORDER BY id", [a01]);
// [ { id: 1, title: "Pages" }, { id: 3, title: "Trees" } ]

db.query("SELECT p.title, a.name FROM posts p JOIN authors a ON a.id = p.author WHERE a.team = ?", ["docs"]);
// [ { "p.title": "Guides", "a.name": "B2" } ]

db.query("SELECT title FROM posts WHERE any(editors, '=', ?)", [c1]);     // posts that name C1 as an editor
// [ { title: "Pages" } ]

// Subqueries: a set, a test for "has none", and a value per row.
db.query("SELECT title FROM posts WHERE author IN (SELECT id FROM authors WHERE team = ?) ORDER BY title", ["core"]);
// [ { title: "Pages" }, { title: "Trees" } ]

db.query("SELECT name FROM authors a WHERE NOT EXISTS (SELECT 1 FROM posts p WHERE p.author = a.id)");
// [ { name: "C1" } ]

db.query("SELECT a.name, (SELECT COUNT(*) FROM posts p WHERE p.author = a.id) AS posts FROM authors a ORDER BY a.name");
// [ { "a.name": "A01", posts: 2 }, { "a.name": "B2", posts: 1 }, { "a.name": "C1", posts: 0 } ]

// A query as a source: totals per author, joined to the authors, largest first.
db.query(`
  WITH totals AS (SELECT author, SUM(words) AS words, COUNT(*) AS n FROM posts GROUP BY author)
  SELECT a.name, t.n, t.words FROM authors a JOIN totals t ON t.author = a.id
  ORDER BY t.words DESC`);
// [ { "a.name": "A01", "t.n": 2, "t.words": 2400 }, { "a.name": "B2", "t.n": 1, "t.words": 400 } ]

// ON DELETE: B2's post goes with B2, and B2 leaves every editors array.
db.delete(`authors:${b2}`);                                           // undefined
db.query("SELECT id, title, editors FROM posts ORDER BY id");
// [ { id: 1, title: "Pages", editors: [ 3 ] }, { id: 3, title: "Trees", editors: null } ]
```

The rules are in [schemas](../../schemas.md#references) and the
[query language reference](../../query-language.md#subqueries).

## 7. The CLI as a scratchpad

```sh
edbe scratch.edbe 'CREATE COLLECTION inv ID INTEGER START 100;' \
                        'INSERT INTO inv (doc) VALUES ({"total":10});' \
                        'PUT inv {"total":20};' \
                        'SELECT id, total FROM inv ORDER BY id;'
# {"id":100}
# {"id":101}
# {"id":100,"total":10}
# {"id":101,"total":20}
edbe scratch.edbe --check
# {"pages":1,"leaves":1,"entries":4,"depth":1,"overflow_values":0,"index_entries":0,"problems":[]}
edbe scratch.edbe --compact compacted.edbe    # prints nothing; exit status 0
```

Each argument is its own script and prints its last statement's rows, one JSON object per line.
