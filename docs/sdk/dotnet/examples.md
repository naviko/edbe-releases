# Examples

**edbe 0.1.10 (Alpha)**

Complete .NET programs (top-level statements, `using Edbe;`). Each shows the exact values the
calls return, as JSON.

## 1. A task tracker: collections, ids, CRUD

```csharp
using var db = new Database("tasks.edbe");

// Decide ids per collection. Tasks get readable numbers; users have natural ids.
db.Execute("""
  CREATE COLLECTION tasks ID INTEGER START 1;
  CREATE COLLECTION users ID STRING;
  CREATE INDEX idx_task_status ON tasks(status, due);
""");

db.Put("users:m00001", new { name = "M00001", email = "m00001@example.invalid" });

// owner references a user, so it stores the bare id.
RecordId t1 = db.Insert("tasks", new { title = "Write docs", status = "open", due = "2026-11-10", owner = "m00001" });
RecordId t2 = db.Insert("tasks", new { title = "Ship", status = "open", due = "2026-11-12", owner = "m00001" });
// t1 == 1, t2 == 2

db.Query("SELECT id, title FROM tasks WHERE status = ? ORDER BY due", "open");
// [ { "id": 1, "title": "Write docs" }, { "id": 2, "title": "Ship" } ]

db.Query("SELECT t.title, u.name FROM tasks t JOIN users u ON u.id = t.owner WHERE t.id = ?", t1);
// [ { "t.title": "Write docs", "u.name": "M00001" } ]

// WHERE id = ? takes the bare id as the collection types it: the RecordId or the number 1
// finds task 1, the text "1" (a RecordId converted to string, too) finds nothing.
db.Execute("UPDATE tasks SET status = 'done', done_at = ? WHERE id = ?", "2026-11-09", t1);
db.Get($"tasks:{t1}");                                                // Get takes the address
// { "id": 1, "done_at": "2026-11-09", "due": "2026-11-10", "owner": "m00001", "status": "done", "title": "Write docs" }

db.Execute("UPDATE tasks SET done_at = NULL WHERE id = ?", t1);    // removes the field
db.Get($"tasks:{t1}");
// { "id": 1, "due": "2026-11-10", "owner": "m00001", "status": "done", "title": "Write docs" }

db.Delete($"tasks:{t2}");
db.Query("SELECT COUNT(*) AS n FROM tasks");
// [ { "n": 1 } ]
```

## 2. Relations and traversal

Edges model many-to-many relations and are followed by traversals; a field holding an id
is joined. Both are shown; [relationships](../../relationships.md) compares them.

```csharp
using var db = new Database(":memory:");
db.Put("users:m00001", new { name = "M00001" });
db.Put("users:a02", new { name = "A02" });
string org1 = db.Insert("companies", new { name = "Org1" });          // "018f6e2a-7c3b-7d41-9a2e-4f1c8b7d2a10"
string docs = db.Insert("projects", new { name = "Docs", company = org1 });   // company holds the bare id
// docs == "018f6e2a-7c3b-7d41-9a2e-4f1c8b7d2a11"

// LINK takes addresses, so a generated id is prefixed with its collection.
db.Execute("LINK users:m00001 ->works_at-> ?", $"companies:{org1}");
db.Execute("LINK users:a02 ->works_at-> ?", $"companies:{org1}");
db.Execute("LINK users:m00001 ->friend-> users:a02");
db.Execute("LINK ? ->member-> users:a02", $"projects:{docs}");

// who works at Org1: a reverse traversal from an address built at runtime
db.Query("SELECT name FROM ?<-works_at ORDER BY name", $"companies:{org1}");
// [ { "name": "A02" }, { "name": "M00001" } ]

db.Query("SELECT name FROM users:m00001->friend->works_at");            // two hops
// [ { "name": "Org1" } ]

db.Query("SELECT p.name FROM projects p JOIN companies c ON p.company = c.id WHERE c.name = 'Org1'");
// [ { "p.name": "Docs" } ]

db.Query("SELECT COUNT(*) AS n FROM users:m00001->*");                   // any edge type
// [ { "n": 2 } ]

db.Delete("users:a02");                                                // removes her edges too
db.Query($"SELECT name FROM 'companies:{org1}'<-works_at");
// [ { "name": "M00001" } ]
```

## 3. Search: full text, similarity, vectors

```csharp
using var db = new Database(":memory:");
db.Execute("CREATE TEXT INDEX ft_notes ON notes(title, body) LANGUAGE en;");
db.Insert("notes", new { title = "Deployment", body = "Deploy the local database to the server", tags = new[] { "ops" } });
db.Insert("notes", new { title = "Backups", body = "Back up the local database nightly", tags = new[] { "ops", "data" } });
db.Insert("notes", new { title = "Design", body = "Choose a colour palette", tags = new[] { "ui" } });

db.Query("SELECT title, rank() AS r FROM notes WHERE match(body, 'local database -nightly') ORDER BY r DESC");
// [ { "title": "Deployment", "r": 0.8689142725551414 } ]

db.Query("SELECT title FROM notes WHERE match(body, '\"local database\"') AND any(tags, '=', 'data')");
// [ { "title": "Backups" } ]

db.Execute("CREATE TEXT INDEX tri_people ON people(name) TRIGRAM;");
db.Insert("people", new { name = "J01 S2345" });
db.Insert("people", new { name = "J0A1 S2Y45" });
db.Query("SELECT name, similar(name, 'j01 s2345') AS s FROM people WHERE similar(name, 'j01 s2345') > 0.3 ORDER BY s DESC");
// [ { "name": "J01 S2345", "s": 1 }, { "name": "J0A1 S2Y45", "s": 0.35294117647058826 } ]

db.Execute("CREATE VECTOR INDEX vx ON docs(embedding) DIMS 3 METRIC cosine;");
db.Insert("docs", new { title = "a", embedding = new[] { 1.0, 0, 0 } });
db.Insert("docs", new { title = "b", embedding = new[] { 0.9, 0.1, 0 } });
db.Insert("docs", new { title = "c", embedding = new[] { 0.0, 1, 0 } });
var q = new[] { 1.0, 0, 0 };
db.Query("SELECT title, distance(embedding, ?) AS d FROM docs ORDER BY distance(embedding, ?) LIMIT 2", q, q);
// [ { "title": "a", "d": 0 }, { "title": "b", "d": 0.006116271018981934 } ]
```

A text score depends on every document in the index: compare scores within one query.
[Search](../../search.md) describes the query syntax and the scores.

## 4. Multi-tenant permissions

Each request runs under a label and a principal; the engine enforces the rules inside every
statement, so application code cannot forget a filter.

```csharp
using var db = new Database("app.edbe");

// Schema and rules are set up once, with full access. Reference fields (org, owner) store
// bare ids; @principal is the acting member's address, @principal.id its id and
// @principal.org a field of the member's own record.
db.Execute("""
  CREATE COLLECTION orgs ID STRING;
  CREATE COLLECTION members ID STRING;
  CREATE COLLECTION docs;
  GRANT SELECT ON docs TO app WHERE org = @principal.org;
  GRANT INSERT, UPDATE(title, body), DELETE ON docs TO app WHERE org = @principal.org AND owner = @principal.id;
  GRANT SELECT(name) ON members TO app WHERE org = @principal.org;
""");
db.Put("orgs:org1", new { name = "Org1" });
db.Put("members:m00001", new { name = "M00001", org = "org1" });
db.Put("members:z01", new { name = "Z01", org = "other" });

// Per request: act as a member. SetPrincipal takes the member's address.
T AsMember<T>(string memberAddress, Func<T> fn)
{
    db.SetLabel("app");
    db.SetPrincipal(memberAddress);
    try { return fn(); }
    finally { db.SetLabel(null); db.SetPrincipal(null); }
}

string id = AsMember("members:m00001", () => db.Insert("docs", new { org = "org1", owner = "m00001", title = "Plan" }));
// id == "018f6e2a-7c3b-7d41-9a2e-4f1c8b7d2a10"

AsMember("members:m00001", () => db.Query("SELECT name FROM members"));
// [ { "name": "M00001" } ]            Z01 is in another org; the policy hides him

AsMember("members:z01", () => db.Query("SELECT title FROM docs"));
// []                                nothing from Org1 is visible to Z01

try
{
    AsMember("members:z01", () => db.Insert("docs", new { org = "org1", owner = "z01", title = "Spoof" }));
}
catch (EdbeException e)
{
    e.Message;   // "DB_ERR_DENIED: row-level policy denies insert into docs"
}

try
{
    AsMember("members:m00001", () => { db.Execute("UPDATE docs SET owner = 'z01' WHERE id = ?", id); return 0; });
}
catch (EdbeException e)
{
    e.Message;   // "DB_ERR_DENIED: label 'app' may not update field owner of docs"
}
```

`SetLabel` / `SetPrincipal` are per handle, so a server that serves many users from one
handle sets them per request, as above, or sets them on the `Transaction` it opens.

## 5. Bulk loading and consistent reads

```csharp
using var db = new Database("big.edbe", new Options { Mode = Mode.Fast });
db.Execute("CREATE COLLECTION events ID INTEGER;");

// Use RunMany instead if you need the generated IDs.
for (int batch = 0; batch < 100; batch++)
{
    using var tx = db.Begin();
    using var ins = tx.Prepare("INSERT INTO events (n, kind) VALUES (?, ?)");
    long written = ins.ExecuteMany(Enumerable.Range(0, 1000), (values, i) =>
    {
        values.Add((long)batch * 1000 + i);
        values.Add(i % 3 == 0 ? "click" : "view");
    });
    if (written != 1000) throw new InvalidOperationException("Incomplete batch");
    tx.Commit(); // also finalizes the idle statement
}
db.Query("SELECT COUNT(*) AS n FROM events");
// [ { "n": 100000 } ]

// A read transaction sees one snapshot even while another process writes.
using (var r = db.Begin(false))
{
    long total = r.ExecuteScalar<long>("SELECT COUNT(*) FROM events");                        // 100000
    long clicks = r.ExecuteScalar<long>("SELECT COUNT(*) FROM events WHERE kind = 'click'");  // 33400
}

// Long reports off the calling thread.
var top = await db.QueryAsync("SELECT kind, COUNT(*) AS n FROM events GROUP BY kind ORDER BY n DESC");
// [ { "kind": "view", "n": 66600 }, { "kind": "click", "n": 33400 } ]
```

## 6. References, subqueries and queries as sources

```csharp
using var db = new Database(":memory:");

// References are declared in the schema. The database checks every id and applies ON DELETE.
db.Execute("""
  CREATE COLLECTION authors ID INTEGER (name TEXT NOT NULL, team TEXT);
  CREATE COLLECTION posts ID INTEGER (
    title   TEXT NOT NULL,
    words   INTEGER,
    author  REF authors NOT NULL ON DELETE CASCADE,
    editors REF authors[] ON DELETE REMOVE
  );
""");
// The id Insert returns is stored as what it is: the number, for an ID INTEGER collection.
var a01 = db.Insert("authors", new { name = "A01", team = "core" });   // 1
var b2 = db.Insert("authors", new { name = "B2", team = "docs" });     // 2
var c1 = db.Insert("authors", new { name = "C1", team = "core" });     // 3
db.Insert("posts", new { title = "Pages", words = 900, author = a01, editors = new[] { b2, c1 } });   // 1
db.Insert("posts", new { title = "Guides", words = 400, author = b2, editors = new[] { a01 } });      // 2
db.Insert("posts", new { title = "Trees", words = 1500, author = a01 });                              // 3

// A write that names a record that does not exist is refused, and uses up no id.
try
{
    db.Insert("posts", new { title = "Ghost", author = 9 });
}
catch (EdbeException e)
{
    e.Name;       // "DB_ERR_CONSTRAINT"
    e.Message;    // "DB_ERR_CONSTRAINT: constraint: posts.author references authors:9, which does not exist"
}

// Conditions and joins on a reference need no index.
db.Query("SELECT id, title FROM posts WHERE author = ? ORDER BY id", a01);
// [ { "id": 1, "title": "Pages" }, { "id": 3, "title": "Trees" } ]

db.Query("SELECT p.title, a.name FROM posts p JOIN authors a ON a.id = p.author WHERE a.team = ?", "docs");
// [ { "p.title": "Guides", "a.name": "B2" } ]

db.Query("SELECT title FROM posts WHERE any(editors, '=', ?)", c1);     // posts that name C1 as an editor
// [ { "title": "Pages" } ]

// Subqueries: a set, a test for "has none", and a value per row.
db.Query("SELECT title FROM posts WHERE author IN (SELECT id FROM authors WHERE team = ?) ORDER BY title", "core");
// [ { "title": "Pages" }, { "title": "Trees" } ]

db.Query("SELECT name FROM authors a WHERE NOT EXISTS (SELECT 1 FROM posts p WHERE p.author = a.id)");
// [ { "name": "C1" } ]

db.Query("SELECT a.name, (SELECT COUNT(*) FROM posts p WHERE p.author = a.id) AS posts FROM authors a ORDER BY a.name");
// [ { "a.name": "A01", "posts": 2 }, { "a.name": "B2", "posts": 1 }, { "a.name": "C1", "posts": 0 } ]

// A query as a source: totals per author, joined to the authors, largest first.
db.Query("""
  WITH totals AS (SELECT author, SUM(words) AS words, COUNT(*) AS n FROM posts GROUP BY author)
  SELECT a.name, t.n, t.words FROM authors a JOIN totals t ON t.author = a.id
  ORDER BY t.words DESC
""");
// [ { "a.name": "A01", "t.n": 2, "t.words": 2400 }, { "a.name": "B2", "t.n": 1, "t.words": 400 } ]

// ON DELETE: B2's post goes with B2, and B2 leaves every editors array.
db.Delete($"authors:{b2}");
db.Query("SELECT id, title, editors FROM posts ORDER BY id");
// [ { "id": 1, "title": "Pages", "editors": [ 3 ] }, { "id": 3, "title": "Trees", "editors": null } ]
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
edbe scratch.edbe --compact compacted.edbe
# (no output)
```

Each argument is its own script and prints its last statement's rows, one JSON object per
line. See [the CLI](../../cli.md).
