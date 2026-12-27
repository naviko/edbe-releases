# Examples

**edbe 0.1.9 (Alpha)**

Complete Go programs, shown as the body of `main`. Each assumes
`import edbe "github.com/naviko/edbe-releases/go"` and `type M = map[string]any`, and shows
every value the calls return (generated UUIDs differ on every run). Error checks are left out
where the comment shows the error is `nil`.

Use `edbe.QueryAs[T]` when you know the fields. Match the column names with
exported fields, JSON tags or SQL aliases; a `T` that is not a struct (`string`, `int64`)
is the first column. Use `Query` when the selected fields vary, as in the
[permissions example](#4-multi-tenant-permissions).

## 1. A task tracker: collections, ids, CRUD

```go
db, err := edbe.Open("tasks.edbe")
if err != nil {
	panic(err)
}
defer db.Close()

// Decide ids per collection. Tasks get readable numbers; users have natural keys.
db.Execute(`
  CREATE COLLECTION tasks ID INTEGER START 1;
  CREATE COLLECTION users ID STRING;
  CREATE INDEX idx_task_status ON tasks(status, due);
`)                                                                            // nil

db.Put("users:morgan", M{"name": "Morgan", "email": "morgan@example.com"})   // nil

// The owner field refers to a user, so it stores the bare id.
t1, _ := db.Insert("tasks", M{"title": "Write docs", "status": "open", "due": "2026-11-10", "owner": "morgan"})
t2, _ := db.Insert("tasks", M{"title": "Ship", "status": "open", "due": "2026-11-12", "owner": "morgan"})
// 1, nil and 2, nil  (int64: the collection is ID INTEGER)

type Task struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
}
tasks, err := edbe.QueryAs[Task](db, "SELECT id, title FROM tasks WHERE status = ? ORDER BY due", "open")
if err != nil {
	panic(err)
}
for _, task := range tasks {
	fmt.Println(task.ID, task.Title)
}
// 1 Write docs
// 2 Ship

db.Execute("UPDATE tasks SET status = 'done', done_at = ? WHERE id = ?", "2026-11-09", t1)   // nil
db.Get(fmt.Sprintf("tasks:%v", t1))
// map[done_at:2026-11-09 due:2026-11-10 id:1 owner:morgan status:done title:Write docs], nil

type Assignment struct{ Title, Owner string }
edbe.QueryAs[Assignment](db, `SELECT t.title AS title, u.name AS owner
  FROM tasks t JOIN users u ON u.id = t.owner WHERE t.id = ?`, t1)
// [{Write docs Morgan}], nil

db.Execute("UPDATE tasks SET done_at = NULL WHERE id = ?", t1)   // nil  (removes the field)
db.Get(fmt.Sprintf("tasks:%v", t1))
// map[due:2026-11-10 id:1 owner:morgan status:done title:Write docs], nil
db.Delete(fmt.Sprintf("tasks:%v", t2))                          // nil
edbe.QueryAs[struct{ N int64 }](db, "SELECT COUNT(*) AS n FROM tasks")
// [{1}], nil
```

The ids are `int64`, so `%v` writes them in full in an address, however large
([Insert](api.md#insertcollection-string-doc-any-any-error)).

## 2. Relations and traversal

Edges connect records many-to-many and are followed by traversals; a field that holds
another record's id is read with a join. Both are shown.

```go
db, _ := edbe.Open(":memory:")
defer db.Close()
db.Put("users:morgan", M{"name": "Morgan"})                      // nil
db.Put("users:ana", M{"name": "Ana"})                            // nil
acme, _ := db.Insert("companies", M{"name": "Acme"})             // 01a1d6d0-ffd0-7000-a25e-240128e04c6f, nil
docs, _ := db.Insert("projects", M{"name": "Docs", "company": acme})
// 01a1d6d0-ffd0-7001-a4fe-dba57d88fe12, nil

// Insert returned bare ids; edges connect addresses, so prefix the collection.
company := "companies:" + acme.(string)
project := "projects:" + docs.(string)
db.Execute("LINK users:morgan ->works_at-> ?", company)          // nil
db.Execute("LINK users:ana ->works_at-> ?", company)             // nil
db.Execute("LINK users:morgan ->friend-> users:ana")             // nil
db.Execute("LINK ? ->member-> users:ana", project)               // nil

type Named struct{ Name string }
type Count struct{ N int64 }
// Find everyone who works at Acme by following edges in reverse.
edbe.QueryAs[Named](db, "SELECT name FROM ?<-works_at ORDER BY name", company)
// [{Ana} {Morgan}], nil

edbe.QueryAs[Named](db, "SELECT name FROM users:morgan->friend->works_at") // two hops
// [{Acme}], nil

// the company field holds the bare id, which is what c.id carries
edbe.QueryAs[Named](db, "SELECT p.name AS name FROM projects p JOIN companies c ON p.company = c.id WHERE c.name = 'Acme'")
// [{Docs}], nil

edbe.QueryAs[Count](db, "SELECT COUNT(*) AS n FROM users:morgan->*") // any edge type
// [{2}], nil

db.Delete("users:ana")                                           // nil; removes her edges too
edbe.QueryAs[Named](db, "SELECT name FROM ?<-works_at", company)
// [{Morgan}], nil
edbe.QueryAs[Count](db, "SELECT COUNT(*) AS n FROM ?->member", project)
// [{0}], nil
```

## 3. Search: full text, similarity, vectors

```go
db, _ := edbe.Open(":memory:")
defer db.Close()
db.Execute("CREATE TEXT INDEX ft_notes ON notes(title, body) LANGUAGE en;")   // nil
db.Insert("notes", M{"title": "Deployment", "body": "Deploy the local database to the server", "tags": []string{"ops"}})
db.Insert("notes", M{"title": "Backups", "body": "Back up the local database nightly", "tags": []string{"ops", "data"}})
db.Insert("notes", M{"title": "Design", "body": "Choose a colour palette", "tags": []string{"ui"}})
// each Insert returns the new id, e.g. 01a1d6d0-ffd1-7000-8c7b-a0a6850320ea, nil

type Hit struct {
	Title string
	Score float64
}
edbe.QueryAs[Hit](db, "SELECT title, rank() AS score FROM notes WHERE match(body, 'local database -nightly') ORDER BY score DESC")
// [{Deployment 0.8689142725551414}], nil

edbe.QueryAs[struct{ Title string }](db, `SELECT title FROM notes WHERE match(body, '"local database"') AND any(tags, '=', 'data')`)
// [{Backups}], nil

db.Execute("CREATE TEXT INDEX tri_people ON people(name) TRIGRAM;")          // nil
db.Insert("people", M{"name": "Jon Smith"})
db.Insert("people", M{"name": "Joan Smyth"})
edbe.QueryAs[Hit](db, "SELECT name AS title, similar(name, 'jon smith') AS score FROM people WHERE similar(name, 'jon smith') > 0.3 ORDER BY score DESC")
// [{Jon Smith 1} {Joan Smyth 0.35294117647058826}], nil

db.Execute("CREATE VECTOR INDEX vx ON docs(embedding) DIMS 3 METRIC cosine;") // nil
db.Insert("docs", M{"title": "a", "embedding": []float64{1, 0, 0}})
db.Insert("docs", M{"title": "b", "embedding": []float64{0.9, 0.1, 0}})
db.Insert("docs", M{"title": "c", "embedding": []float64{0, 1, 0}})
q := []float64{1, 0, 0}
edbe.QueryAs[Hit](db, "SELECT title, distance(embedding, ?) AS score FROM docs ORDER BY distance(embedding, ?) LIMIT 2", q, q)
// [{a 0} {b 0.006116271018981934}], nil
```

A score depends on every indexed document; rely on the order, not on the exact value.

## 4. Multi-tenant permissions

Each request runs in a transaction under a label and a principal; the engine applies the
rules to every statement, so queries need no tenant filter of their own.

```go
db, _ := edbe.Open("app.edbe")
defer db.Close()

// Schema and rules are set up once, with full access.
db.Execute(`
  CREATE COLLECTION orgs ID STRING;
  CREATE COLLECTION members ID STRING;
  CREATE COLLECTION docs;
  GRANT SELECT ON docs TO app WHERE org = @principal.org;
  GRANT INSERT, UPDATE(title, body), DELETE ON docs TO app WHERE org = @principal.org AND owner = @principal.id;
  GRANT SELECT(name) ON members TO app WHERE org = @principal.org;
`)                                                                  // nil
// org and owner refer to records in fixed collections, so they store bare ids; the policy
// compares owner with @principal.id, the bare id of the principal's address.
db.Put("orgs:acme", M{"name": "Acme"})                              // nil
db.Put("members:morgan", M{"name": "Morgan", "org": "acme"})        // nil
db.Put("members:zed", M{"name": "Zed", "org": "other"})             // nil

// Per request: one transaction under the label app, acting as a member, identified by the
// address of the members record.
asMember := func(member string, fn func(tx *edbe.Tx) error) error {
	tx, err := db.BeginAs(true, "app", member)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

var docID any
type Member struct{ Name string }
type Document struct{ Title, Owner string }
var members []Member
var docs []Document
asMember("members:morgan", func(tx *edbe.Tx) (err error) {
	docID, err = tx.Insert("docs", M{"org": "acme", "owner": "morgan", "title": "Plan"})
	return err
})                                                                  // nil
fmt.Println(docID)   // 01a1d6e7-1033-7000-8ca9-99abbac6f35b

asMember("members:morgan", func(tx *edbe.Tx) (err error) {
	members, err = edbe.QueryAs[Member](tx, "SELECT name FROM members")
	return err
})                                                                  // nil
fmt.Println(members) // [{Morgan}]  The policy hides Zed because he belongs to another org.

// The label determines which fields SELECT * returns. Keep these rows as maps.
var rows []map[string]any

asMember("members:morgan", func(tx *edbe.Tx) (err error) {
	rows, err = tx.Query("SELECT * FROM members")
	return err
})                                                                  // nil
fmt.Println(rows)    // [map[id:morgan name:Morgan]]  org is not granted, so * leaves it out

asMember("members:morgan", func(tx *edbe.Tx) (err error) {
	docs, err = edbe.QueryAs[Document](tx, "SELECT title, owner FROM docs WHERE id = ?", docID)
	return err
})                                                                  // nil
fmt.Println(docs)    // [{Plan morgan}]

asMember("members:zed", func(tx *edbe.Tx) (err error) {
	docs, err = edbe.QueryAs[Document](tx, "SELECT title FROM docs")
	return err
})                                                                  // nil
fmt.Println(docs)    // []  nothing from Acme is visible to Zed

asMember("members:zed", func(tx *edbe.Tx) error {
	_, err := tx.Insert("docs", M{"org": "acme", "owner": "zed", "title": "Spoof"})
	return err
})
// DB_ERR_DENIED: row-level policy denies insert into docs

asMember("members:morgan", func(tx *edbe.Tx) error {
	return tx.Execute("UPDATE docs SET title = 'Plan 2' WHERE id = ?", docID)
})                                                                  // nil
asMember("members:morgan", func(tx *edbe.Tx) error {
	return tx.Execute("UPDATE docs SET org = 'x' WHERE id = ?", docID)
})
// DB_ERR_DENIED: label 'app' may not update field org of docs

edbe.QueryAs[struct{ Title, Org string }](db, "SELECT title, org FROM docs") // outside, no label
// [{Plan 2 acme}], nil
```

The label and principal belong to the transaction, so one `DB` serves every user from many
goroutines at once, each request in its own transaction.

## 5. Bulk loading and consistent reads

```go
db, _ := edbe.Open("big.edbe", edbe.Options{Mode: "fast"})
defer db.Close()
db.Execute("CREATE COLLECTION events ID INTEGER;")   // nil

// One transaction per 1,000 rows: one commit per batch, and one call into the engine for
// the batch's inserts through a prepared statement.
for batch := 0; batch < 100; batch++ {
	tx, err := db.Begin(true)
	if err != nil {
		panic(err)
	}
	ins, err := tx.Prepare("INSERT INTO events (doc) VALUES (?)")   // ins, nil
	if err != nil {
		panic(err)
	}
	lists := make([][]any, 1000)
	for i := range lists {
		kind := "view"
		if i%3 == 0 {
			kind = "click"
		}
		lists[i] = []any{M{"n": batch*1000 + i, "kind": kind}}
	}
	if _, err := ins.RunMany(lists); err != nil {   // [map[id:1] map[id:2] ... map[id:1000]], nil for the first batch
		tx.Rollback()
		panic(err)
	}
	if err := tx.Commit(); err != nil {   // nil; ins is closed with the transaction
		panic(err)
	}
}
type Count struct{ N int64 }
edbe.QueryAs[Count](db, "SELECT COUNT(*) AS n FROM events")
// [{100000}], nil

// A read transaction sees one snapshot even while another goroutine or process writes.
r, _ := db.Begin(false)
total, _ := edbe.QueryAs[Count](r, "SELECT COUNT(*) AS n FROM events")
clicks, _ := edbe.QueryAs[Count](r, "SELECT COUNT(*) AS n FROM events WHERE kind = 'click'")
r.Rollback()                                         // nil
fmt.Println(total[0].N, clicks[0].N)          // 100000 33400
```

## 6. Goroutines

A `DB` is shared by every goroutine; a transaction stays in the goroutine that began it.

```go
db, _ := edbe.Open("big.edbe")
defer db.Close()

// Two queries at once.
var wg sync.WaitGroup
type KindCount struct {
	Kind string
	N    int64
}
type Number struct{ N int64 }
var kinds []KindCount
var last []Number
wg.Add(2)
go func() {
	defer wg.Done()
	kinds, _ = edbe.QueryAs[KindCount](db, "SELECT kind, COUNT(*) AS n FROM events GROUP BY kind ORDER BY n DESC")
}()
go func() {
	defer wg.Done()
	last, _ = edbe.QueryAs[Number](db, "SELECT n FROM events WHERE n >= ? ORDER BY n LIMIT 3", 99997)
}()
wg.Wait()
fmt.Println(kinds)   // [{view 66600} {click 33400}]
fmt.Println(last)    // [{99997} {99998} {99999}]

// Four writers, each with its own transaction: they take turns at the single writer slot.
for w := 0; w < 4; w++ {
	wg.Add(1)
	go func(w int) {
		defer wg.Done()
		tx, err := db.Begin(true)
		if err != nil {
			return
		}
		defer tx.Rollback()
		for i := 0; i < 250; i++ {
			if _, err := tx.Insert("events", M{"n": 100000 + w*250 + i, "kind": "batch"}); err != nil {
				return
			}
		}
		tx.Commit()   // nil
	}(w)
}
wg.Wait()
edbe.QueryAs[Number](db, "SELECT COUNT(*) AS n FROM events WHERE kind = 'batch'")
// [{1000}], nil
```

A writer waits at most 5 s for the slot and then gets `DB_ERR_BUSY`, so keep each
transaction short ([one writer at a time](transactions.md#one-writer-at-a-time)).

## 7. References, subqueries and queries as sources

```go
db, _ := edbe.Open(":memory:")
defer db.Close()

// References are declared in the schema. The database checks every id and applies ON DELETE.
db.Execute(`
  CREATE COLLECTION authors ID INTEGER (name TEXT NOT NULL, team TEXT);
  CREATE COLLECTION posts ID INTEGER (
    title   TEXT NOT NULL,
    words   INTEGER,
    author  REF authors NOT NULL ON DELETE CASCADE,
    editors REF authors[] ON DELETE REMOVE
  );
`)                                                                 // nil
ada, _ := db.Insert("authors", M{"name": "Ada", "team": "core"})   // 1, nil
bo, _ := db.Insert("authors", M{"name": "Bo", "team": "docs"})     // 2, nil
cy, _ := db.Insert("authors", M{"name": "Cy", "team": "core"})     // 3, nil
db.Insert("posts", M{"title": "Pages", "words": 900, "author": ada, "editors": []any{bo, cy}})   // 1, nil
db.Insert("posts", M{"title": "Guides", "words": 400, "author": bo, "editors": []any{ada}})      // 2, nil
db.Insert("posts", M{"title": "Trees", "words": 1500, "author": ada})                           // 3, nil

// A write that names a record that does not exist is refused, and uses up no id.
db.Insert("posts", M{"title": "Ghost", "author": 9})
// nil, DB_ERR_CONSTRAINT: constraint: posts.author references authors:9, which does not exist

type Post struct {
	ID      int64
	Title   string
	Editors []int64
}
type Title struct{ Title string }
type Byline struct{ Title, Author string }

// Conditions and joins on a reference need no index.
edbe.QueryAs[Post](db, "SELECT id, title FROM posts WHERE author = ? ORDER BY id", ada)
// [{1 Pages []} {3 Trees []}], nil

edbe.QueryAs[Byline](db, "SELECT p.title AS title, a.name AS author FROM posts p JOIN authors a ON a.id = p.author WHERE a.team = ?", "docs")
// [{Guides Bo}], nil

edbe.QueryAs[Title](db, "SELECT title FROM posts WHERE any(editors, '=', ?)", cy)
// [{Pages}], nil

// Find posts by the core team and authors without posts.
edbe.QueryAs[Title](db, "SELECT title FROM posts WHERE author IN (SELECT id FROM authors WHERE team = ?) ORDER BY title", "core")
// [{Pages} {Trees}], nil

edbe.QueryAs[struct{ Name string }](db, "SELECT name FROM authors a WHERE NOT EXISTS (SELECT 1 FROM posts p WHERE p.author = a.id)")
// [{Cy}], nil

type Totals struct {
	Name  string
	Posts int64
	Words int64
}
edbe.QueryAs[Totals](db, "SELECT a.name AS name, (SELECT COUNT(*) FROM posts p WHERE p.author = a.id) AS posts FROM authors a ORDER BY a.name")
// [{Ada 2 0} {Bo 1 0} {Cy 0 0}], nil

// Include word counts and sort authors by the total number of words.
edbe.QueryAs[Totals](db, `
  WITH totals AS (SELECT author, SUM(words) AS words, COUNT(*) AS n FROM posts GROUP BY author)
  SELECT a.name AS name, t.n AS posts, t.words AS words FROM authors a JOIN totals t ON t.author = a.id
  ORDER BY t.words DESC`)
// [{Ada 2 2400} {Bo 1 400}], nil

// Deleting Bo removes his post and his ID from every editors array.
db.Delete(fmt.Sprintf("authors:%v", bo)) // nil
edbe.QueryAs[Post](db, "SELECT id, title, editors FROM posts ORDER BY id")
// [{1 Pages [3]} {3 Trees []}], nil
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

Each argument is its own script and prints its last statement's rows, one JSON object per
line. See the [CLI reference](../../cli.md) for all options. In Go, use `db.Check()` for an
integrity check and `db.Compact(path)` to write a compact copy.
