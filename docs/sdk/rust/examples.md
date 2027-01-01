# Examples

**edbe 0.1.11 (Alpha)**

Complete Rust programs. Each runs inside a function returning `edbe::Result<()>`, assumes
`use edbe::{Database, Mode, Transaction, Value};`, and shows the values the calls return
(generated UUIDs differ on every run). A row is shown as `{:?}` prints it, the JSON of one
object.

## 1. A task tracker: collections, ids, CRUD

```rust
let db = Database::open("tasks.edbe")?;

// Decide ids per collection. Tasks get readable numbers; users have natural keys.
db.execute("
  CREATE COLLECTION tasks ID INTEGER START 1;
  CREATE COLLECTION users ID STRING;
  CREATE INDEX idx_task_status ON tasks(status, due);
", &[])?;                                                                       // ()

db.put("users:m00001", r#"{"name":"M00001","email":"m00001@example.invalid"}"#)?;  // ()

// The owner field refers to a user, so it stores the bare id.
db.query("INSERT INTO tasks (doc) VALUES (?)",
    &[Value::Json(r#"{"title":"Write docs","status":"open","due":"2026-11-10","owner":"m00001"}"#)])?;
// [{"id":1}]
db.query("INSERT INTO tasks (doc) VALUES (?)",
    &[Value::Json(r#"{"title":"Ship","status":"open","due":"2026-11-12","owner":"m00001"}"#)])?;
// [{"id":2}]

let open = db.query("SELECT id, title FROM tasks WHERE status = ? ORDER BY due", &["open".into()])?;
// [{"id":1,"title":"Write docs"}, {"id":2,"title":"Ship"}]
open[0].get::<i64>("id")?;                // 1
open[0].get::<String>("title")?;          // "Write docs"

// Rows as a type of the program: fields by column name, an Option for what a record may lack.
#[derive(Debug)]
struct Task { id: i64, title: String, due: String, done_at: Option<String> }
edbe::from_row!(Task { id, title, due, done_at });

db.query_as::<Task>("SELECT * FROM tasks WHERE status = ? ORDER BY due", &["open".into()])?;
// [Task { id: 1, title: "Write docs", due: "2026-11-10", done_at: None }, Task { id: 2, title: "Ship", due: "2026-11-12", done_at: None }]

db.execute("UPDATE tasks SET status = 'done', done_at = ? WHERE id = ?", &["2026-11-09".into(), 1.into()])?;   // ()
db.get("tasks:1")?;
// Some({"id":1,"done_at":"2026-11-09","due":"2026-11-10","owner":"m00001","status":"done","title":"Write docs"})
db.get_as::<Task>("tasks:1")?;
// Some(Task { id: 1, title: "Write docs", due: "2026-11-10", done_at: Some("2026-11-09") })

// A join's rows as tuples: the columns in order.
db.query_as::<(String, String)>("SELECT t.title, u.name FROM tasks t JOIN users u ON u.id = t.owner WHERE t.id = ?", &[1.into()])?;
// [("Write docs", "M00001")]

db.execute("UPDATE tasks SET done_at = NULL WHERE id = ?", &[1.into()])?;   // ()  (removes the field)
db.get("tasks:1")?;
// Some({"id":1,"due":"2026-11-10","owner":"m00001","status":"done","title":"Write docs"})
db.delete("tasks:2")?;                                                    // ()
db.query_as::<i64>("SELECT COUNT(*) FROM tasks", &[])?;
// [1]
```

## 2. Relations and traversal

Edges connect records many-to-many and are followed by traversals; a field that holds
another record's id is read with a join. Both are shown.

```rust
let db = Database::open(":memory:")?;
db.put("users:m00001", r#"{"name":"M00001"}"#)?;                          // ()
db.put("users:a02", r#"{"name":"A02"}"#)?;                                // ()
db.put("companies:org1", r#"{"name":"Org1"}"#)?;                          // ()
db.put("projects:docs", r#"{"name":"Docs","company":"org1"}"#)?;          // ()

// Edges connect addresses; one built at runtime is bound as a parameter.
let org1 = String::from("companies:org1");
db.execute("LINK users:m00001 ->works_at-> ?", &[(&org1).into()])?;       // ()
db.execute("LINK users:a02 ->works_at-> ?", &[(&org1).into()])?;          // ()
db.execute("LINK users:m00001 ->friend-> users:a02;", &[])?;              // ()
db.execute("LINK projects:docs ->member-> users:a02;", &[])?;             // ()

// who works at Org1: a reverse traversal from a bound address
db.query_as::<String>("SELECT name FROM ?<-works_at ORDER BY name", &[(&org1).into()])?;
// ["A02", "M00001"]

db.query("SELECT name FROM users:m00001->friend->works_at", &[])?;        // two hops
// [{"name":"Org1"}]

// the company field holds the bare id, which is what c.id carries
db.query("SELECT p.name FROM projects p JOIN companies c ON p.company = c.id WHERE c.name = 'Org1'", &[])?;
// [{"p.name":"Docs"}]

db.query("SELECT COUNT(*) AS n FROM users:m00001->*", &[])?;              // any edge type
// [{"n":2}]

db.delete("users:a02")?;                                                  // (); removes her edges too
db.query("SELECT name FROM companies:org1<-works_at", &[])?;
// [{"name":"M00001"}]
db.query("SELECT COUNT(*) AS n FROM projects:docs->member", &[])?;
// [{"n":0}]
```

## 3. Search: full text, similarity, vectors

```rust
let db = Database::open(":memory:")?;
db.execute("CREATE TEXT INDEX ft_notes ON notes(title, body) LANGUAGE en;", &[])?;   // ()
// one INSERT for every parameter list: the three documents
db.prepare("INSERT INTO notes (doc) VALUES (?)")?.run_many(r#"[
  [{"title":"Deployment","body":"Deploy the local database to the server","tags":["ops"]}],
  [{"title":"Backups","body":"Back up the local database nightly","tags":["ops","data"]}],
  [{"title":"Design","body":"Choose a colour palette","tags":["ui"]}]
]"#)?;
// "[{\"id\":\"01a1d6e8-8877-7000-a614-987fd1576c41\"},{\"id\":\"01a1d6e8-8877-7001-8f97-352c0f94d864\"},{\"id\":\"01a1d6e8-8877-7002-9242-394d0762968c\"}]"

db.query_as::<(String, f64)>("SELECT title, rank() AS r FROM notes WHERE match(body, 'local database -nightly') ORDER BY r DESC", &[])?;
// [("Deployment", 0.8689142725551414)]

db.query(r#"SELECT title FROM notes WHERE match(body, '"local database"') AND any(tags, '=', 'data')"#, &[])?;
// [{"title":"Backups"}]

db.execute(r#"CREATE TEXT INDEX tri_people ON people(name) TRIGRAM;
  PUT people {"name":"J01 S2345"}; PUT people {"name":"J0A1 S2Y45"};"#, &[])?;     // ()
db.query("SELECT name, similar(name, ?) AS s FROM people WHERE similar(name, ?) > 0.3 ORDER BY s DESC",
    &["j01 s2345".into(), "j01 s2345".into()])?;
// [{"name":"J01 S2345","s":1}, {"name":"J0A1 S2Y45","s":0.35294117647058826}]

db.execute(r#"CREATE VECTOR INDEX vx ON docs(embedding) DIMS 3 METRIC cosine;
  PUT docs {"title":"a","embedding":[1,0,0]};
  PUT docs {"title":"b","embedding":[0.9,0.1,0]};
  PUT docs {"title":"c","embedding":[0,1,0]};"#, &[])?;                             // ()
let q = Value::Json("[1,0,0]");
db.query("SELECT title, distance(embedding, ?) AS d FROM docs ORDER BY distance(embedding, ?) LIMIT 2", &[q.clone(), q])?;
// [{"title":"a","d":0}, {"title":"b","d":0.006116271018981934}]
```

A score depends on every indexed document; rely on the order, not on the exact value.

## 4. Multi-tenant permissions

Each request runs in a transaction under a label and a principal; the engine applies the rules
to every statement, so queries need no tenant filter of their own.

```rust
let db = Database::open("app.edbe")?;

// Schema and rules are set up once, with full access.
db.execute("
  CREATE COLLECTION orgs ID STRING;
  CREATE COLLECTION members ID STRING;
  CREATE COLLECTION docs ID INTEGER;
  GRANT SELECT ON docs TO app WHERE org = @principal.org;
  GRANT INSERT, UPDATE(title, body), DELETE ON docs TO app WHERE org = @principal.org AND owner = @principal.id;
  GRANT SELECT(name) ON members TO app WHERE org = @principal.org;
", &[])?;                                                                // ()
// org and owner refer to records in fixed collections, so they store bare ids; the policy
// compares owner with @principal.id, the bare id of the principal's address.
db.put("orgs:org1", r#"{"name":"Org1"}"#)?;                              // ()
db.put("members:m00001", r#"{"name":"M00001","org":"org1"}"#)?;          // ()
db.put("members:z01", r#"{"name":"Z01","org":"other"}"#)?;               // ()

// Per request: one transaction acting as a member, identified by the address of the members
// record.
fn as_member<T>(db: &Database, member: &str, f: impl FnOnce(&Transaction) -> edbe::Result<T>) -> edbe::Result<T> {
    let tx = db.begin_as(true, Some("app"), Some(member))?;
    let out = f(&tx)?;     // an error drops tx: rolled back
    tx.commit()?;
    Ok(out)
}

as_member(&db, "members:m00001", |tx| {
    tx.query("INSERT INTO docs (doc) VALUES (?)", &[Value::Json(r#"{"org":"org1","owner":"m00001","title":"Plan"}"#)])
})?;
// [{"id":1}]

as_member(&db, "members:m00001", |tx| tx.query_as::<String>("SELECT name FROM members", &[]))?;
// ["M00001"]                            Z01 is in another org; the policy hides him

as_member(&db, "members:m00001", |tx| tx.query("SELECT * FROM members", &[]))?;
// [{"id":"m00001","name":"M00001"}]     org is not granted, so * leaves it out

as_member(&db, "members:m00001", |tx| tx.query("SELECT title, owner FROM docs WHERE id = ?", &[1.into()]))?;
// [{"title":"Plan","owner":"m00001"}]

as_member(&db, "members:z01", |tx| tx.query("SELECT title FROM docs", &[]))?;
// []                                    nothing from Org1 is visible to Z01

as_member(&db, "members:z01", |tx| {
    tx.query("INSERT INTO docs (doc) VALUES (?)", &[Value::Json(r#"{"org":"org1","owner":"z01","title":"Spoof"}"#)])
})
// Err(Error { status: -17, name: "DB_ERR_DENIED", message: "row-level policy denies insert into docs", pos: 0 })

as_member(&db, "members:m00001", |tx| tx.query("UPDATE docs SET title = 'Plan 2' WHERE id = ?", &[1.into()]))?;
// [{"affected":1}]
as_member(&db, "members:m00001", |tx| tx.query("UPDATE docs SET org = 'x' WHERE id = ?", &[1.into()]))
// Err(Error { status: -17, name: "DB_ERR_DENIED", message: "label 'app' may not update field org of docs", pos: 0 })

db.get("docs:1")?;                       // the handle itself has no label
// Some({"id":1,"org":"org1","owner":"m00001","title":"Plan 2"})
```

The label and principal last only as long as the transaction, so a server can serve every user
from one `Database`, from many threads at once.

## 5. Bulk loading and consistent reads

```rust
let db = Database::open_with("big.edbe", Mode::Fast, false)?;
db.execute("CREATE COLLECTION events ID INTEGER;", &[])?; // ()

// One transaction per 1,000 rows: one commit per batch, and one run_many call for its rows,
// a JSON array of one parameter list per row.
for batch in 0..100 {
    let tx = db.begin(true)?;
    let lists: Vec<String> = (0..1000)
        .map(|i| {
            let kind = if i % 3 == 0 { "click" } else { "view" };
            format!(r#"[{{"n":{},"kind":"{}"}}]"#, batch * 1000 + i, kind)
        })
        .collect();
    tx.prepare("INSERT INTO events (doc) VALUES (?)")?.run_many(&format!("[{}]", lists.join(",")))?;
    // "[{\"id\":1},{\"id\":2},...,{\"id\":1000}]", then 1001 to 2000, ...
    tx.commit()?;                                         // ()
}
db.query("SELECT COUNT(*) AS n FROM events", &[])?;
// [{"n":100000}]

// A read transaction sees one snapshot even while another thread or process writes.
let r = db.begin(false)?;
r.query_as::<i64>("SELECT COUNT(*) FROM events", &[])?;                         // [100000]
r.query_as::<i64>("SELECT COUNT(*) FROM events WHERE kind = 'click'", &[])?;    // [33400]
// A prepared statement, the rows of each run as tuples.
let page = r.prepare("SELECT id, n, kind FROM events WHERE id > ? ORDER BY id LIMIT 3")?;
page.query_as::<(i64, i64, String)>(&[0.into()])?;                              // [(1, 0, "click"), (2, 1, "view"), (3, 2, "view")]
page.query_as::<(i64, i64, String)>(&[3.into()])?;                              // [(4, 3, "click"), (5, 4, "view"), (6, 5, "view")]
drop(page);
r.rollback()?;                                                                  // ()
```

JSON built with `format!` is only safe from values you control, as here; for anything else
write it with a JSON library.

## 6. Threads

A `Database` is shared between threads; each thread's calls are their own statements, and each
transaction stays on the thread that began it. With the database of example 5:

```rust
// Two queries at once on one handle.
std::thread::scope(|s| {
    let a = s.spawn(|| db.query_as::<(String, i64)>("SELECT kind, COUNT(*) AS n FROM events GROUP BY kind ORDER BY n DESC", &[]));
    let b = s.spawn(|| db.query("SELECT n FROM events WHERE n >= ? ORDER BY n LIMIT 3", &[99997.into()]));
    (a.join().unwrap(), b.join().unwrap())
})
// (Ok([("view", 66600), ("click", 33400)]), Ok([{"n":99997}, {"n":99998}, {"n":99999}]))

// Four writers, a transaction each; their commits take turns.
let counts: edbe::Result<Vec<i64>> = std::thread::scope(|s| {
    let workers: Vec<_> = (0..4)
        .map(|w| {
            let db = &db;
            s.spawn(move || {
                let tx = db.begin(true)?;
                for i in 0..250 {
                    tx.query("INSERT INTO hits (doc) VALUES (?)", &[Value::Json(&format!(r#"{{"worker":{w},"i":{i}}}"#))])?;
                }
                tx.commit()?;
                let hits = db.prepare("SELECT COUNT(*) FROM hits WHERE worker = ?")?.get_as::<i64>(&[w.into()])?;
                Ok(hits.unwrap_or(0))
            })
        })
        .collect();
    workers.into_iter().map(|h| h.join().unwrap()).collect()
});
counts?;
// [250, 250, 250, 250]
db.query("SELECT COUNT(*) AS n FROM hits", &[])?;
// [{"n":1000}]
```

A writer that waits more than 5 s for the others fails with `DB_ERR_BUSY`
([one writer at a time](transactions.md#one-writer-at-a-time)).

## 7. References, subqueries and queries as sources

```rust
let db = Database::open(":memory:")?;

// References are declared in the schema. The database checks every id and applies ON DELETE.
db.execute("
  CREATE COLLECTION authors ID INTEGER (name TEXT NOT NULL, team TEXT);
  CREATE COLLECTION posts ID INTEGER (
    title   TEXT NOT NULL,
    words   INTEGER,
    author  REF authors NOT NULL ON DELETE CASCADE,
    editors REF authors[] ON DELETE REMOVE
  );
", &[])?;                                                                              // ()
let insert = |c: &str, doc: &str| db.query(&format!("INSERT INTO {c} (doc) VALUES (?)"), &[Value::Json(doc)]);
insert("authors", r#"{"name":"A01","team":"core"}"#)?;                                // [{"id":1}]
insert("authors", r#"{"name":"B2","team":"docs"}"#)?;                                 // [{"id":2}]
insert("authors", r#"{"name":"C1","team":"core"}"#)?;                                 // [{"id":3}]
insert("posts", r#"{"title":"Pages","words":900,"author":1,"editors":[2,3]}"#)?;      // [{"id":1}]
insert("posts", r#"{"title":"Guides","words":400,"author":2,"editors":[1]}"#)?;       // [{"id":2}]
insert("posts", r#"{"title":"Trees","words":1500,"author":1}"#)?;                     // [{"id":3}]

// A write that names a record that does not exist is refused, and uses up no id.
insert("posts", r#"{"title":"Ghost","author":9}"#)
// Err(Error { status: -18, name: "DB_ERR_CONSTRAINT", message: "constraint: posts.author references authors:9, which does not exist", pos: 0 })

// Conditions and joins on a reference need no index.
db.query("SELECT id, title FROM posts WHERE author = ? ORDER BY id", &[1.into()])?;
// [{"id":1,"title":"Pages"}, {"id":3,"title":"Trees"}]

db.query("SELECT p.title, a.name FROM posts p JOIN authors a ON a.id = p.author WHERE a.team = ?", &["docs".into()])?;
// [{"p.title":"Guides","a.name":"B2"}]

db.query("SELECT title FROM posts WHERE any(editors, '=', ?)", &[3.into()])?;          // posts that name C1 as an editor
// [{"title":"Pages"}]

// Subqueries: a set, a test for "has none", and a value per row.
db.query("SELECT title FROM posts WHERE author IN (SELECT id FROM authors WHERE team = ?) ORDER BY title", &["core".into()])?;
// [{"title":"Pages"}, {"title":"Trees"}]

db.query("SELECT name FROM authors a WHERE NOT EXISTS (SELECT 1 FROM posts p WHERE p.author = a.id)", &[])?;
// [{"name":"C1"}]

db.query_as::<(String, u32)>("SELECT a.name, (SELECT COUNT(*) FROM posts p WHERE p.author = a.id) AS posts FROM authors a ORDER BY a.name", &[])?;
// [("A01", 2), ("B2", 1), ("C1", 0)]

// A query as a source: totals per author, joined to the authors, largest first.
db.query("
  WITH totals AS (SELECT author, SUM(words) AS words, COUNT(*) AS n FROM posts GROUP BY author)
  SELECT a.name, t.n, t.words FROM authors a JOIN totals t ON t.author = a.id
  ORDER BY t.words DESC", &[])?;
// [{"a.name":"A01","t.n":2,"t.words":2400}, {"a.name":"B2","t.n":1,"t.words":400}]

// ON DELETE: B2's post goes with B2, and B2 leaves every editors array. An array is a row's
// JSON text (Cell::Json); a post without editors has NULL there.
db.delete("authors:2")?;                                                               // ()
let posts = db.query("SELECT id, title, editors FROM posts ORDER BY id", &[])?;
// [{"id":1,"title":"Pages","editors":[3]}, {"id":3,"title":"Trees","editors":null}]
posts[0]["editors"]                                                                    // Json("[3]")
posts[1].is_null("editors")                                                            // true

insert("posts", r#"{"title":"Again","author":1}"#)?;                                  // [{"id":4}]  the refused Ghost took no id
```

The rules are in [schemas](../../schemas.md#references) and the
[query language reference](../../query-language.md#subqueries).

## 8. The CLI as a scratchpad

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

Each argument is its own script and prints its last statement's rows, one JSON object per line.
The [CLI reference](../../cli.md) has every option.
