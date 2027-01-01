# Examples

**edbe 0.1.11 (Alpha)**

Complete Odin procedures. Each assumes these imports and the helper `new_id`, and shows the
values the calls return, a typed row as `fmt.println` prints it (generated UUIDs differ on
every run):

```odin
import "core:fmt"
import "core:strings"
import edbe "edbe"

// new_id runs an INSERT of one document and returns the id of the record it made, in a UUID
// collection: the row an INSERT returns, read as one value.
new_id :: proc(db: edbe.DB, sql: string, doc: string) -> string {
	ids, _ := edbe.query_as(db, string, sql, edbe.JSON(doc), allocator = context.temp_allocator)
	return len(ids) == 1 ? ids[0] : ""
}
```

## 1. A task tracker: collections, ids, CRUD

```odin
Task :: struct {
	id:      int,
	title:   string,
	status:  string,
	due:     string,
	done_at: Maybe(string), // nil until the task is done
}

tasks :: proc() {
	db, _ := edbe.open("tasks.edbe")
	defer edbe.close(db)   // .OK

	// Decide ids per collection. Tasks get readable numbers; users have natural keys.
	edbe.execute(db, `
	  CREATE COLLECTION tasks ID INTEGER START 1;
	  CREATE COLLECTION users ID STRING;
	  CREATE INDEX idx_task_status ON tasks(status, due);
	`)                                                                                  // .OK

	edbe.put(db, "users:m00001", `{"name":"M00001","email":"m00001@example.invalid"}`)     // .OK

	// The owner field refers to a user, so it stores the bare id. An INSERT returns the new
	// record's id as a row: read as one value, or as JSON text.
	edbe.query_as(db, int, "INSERT INTO tasks (doc) VALUES (?)",
		edbe.JSON(`{"title":"Write docs","status":"open","due":"2026-11-10","owner":"m00001"}`))   // [1], .OK
	edbe.query(db, "INSERT INTO tasks (doc) VALUES (?)",
		edbe.JSON(`{"title":"Ship","status":"open","due":"2026-11-12","owner":"m00001"}`))         // `[{"id":2}]`, .OK

	// Rows as a struct, filled by column name (the owner column has no field and is skipped),
	pending, _ := edbe.query_as(db, Task, "SELECT * FROM tasks WHERE status = ? ORDER BY due", "open")
	// [Task{id = 1, title = "Write docs", status = "open", due = "2026-11-10", done_at = nil}, Task{id = 2, title = "Ship", status = "open", due = "2026-11-12", done_at = nil}], .OK
	delete(pending)   // the rows and their text: one allocation
	// or as JSON text.
	edbe.query(db, "SELECT id, title FROM tasks WHERE status = ? ORDER BY due", "open")
	// `[{"id":1,"title":"Write docs"},{"id":2,"title":"Ship"}]`, .OK

	edbe.query(db, "UPDATE tasks SET status = 'done', done_at = ? WHERE id = ?", "2026-11-09", 1)   // `[{"affected":1}]`, .OK
	edbe.query_as(db, Task, "SELECT * FROM tasks WHERE id = ?", 1, allocator = context.temp_allocator)
	// [Task{id = 1, title = "Write docs", status = "done", due = "2026-11-10", done_at = "2026-11-09"}], .OK
	edbe.get(db, "tasks:1")
	// `{"id":1,"done_at":"2026-11-09","due":"2026-11-10","owner":"m00001","status":"done","title":"Write docs"}`, .OK

	edbe.query(db, "SELECT t.title, u.name FROM tasks t JOIN users u ON u.id = t.owner WHERE t.id = ?", 1)
	// `[{"t.title":"Write docs","u.name":"M00001"}]`, .OK

	edbe.query(db, "UPDATE tasks SET done_at = NULL WHERE id = ?", 1)   // `[{"affected":1}]`, .OK  (removes the field)
	edbe.get(db, "tasks:1")
	// `{"id":1,"due":"2026-11-10","owner":"m00001","status":"done","title":"Write docs"}`, .OK
	edbe.delete(db, "tasks:2")                                          // .OK
	edbe.query_as(db, int, "SELECT COUNT(*) FROM tasks", allocator = context.temp_allocator)   // [1], .OK
}
```

## 2. Relations and traversal

Edges connect records many-to-many and are followed by traversals; a field that holds
another record's id is read with a join. Both are shown.

```odin
relations :: proc() {
	db, _ := edbe.open(":memory:")
	defer edbe.close(db)

	edbe.put(db, "users:m00001", `{"name":"M00001"}`)   // .OK
	edbe.put(db, "users:a02", `{"name":"A02"}`)         // .OK
	org1 := new_id(db, "INSERT INTO companies (doc) VALUES (?)", `{"name":"Org1"}`)
	// "01a1d6d5-70ca-7000-bac1-8e2018f0d4c3"
	docs := new_id(db, "INSERT INTO projects (doc) VALUES (?)", fmt.tprintf(`{{"name":"Docs","company":%q}}`, org1))
	// "01a1d6d5-70ca-7001-bae3-f8936277a3a3"

	// INSERT returned bare ids; edges connect addresses, so prefix the collection.
	acme_key := fmt.tprintf("companies:%s", org1)
	docs_key := fmt.tprintf("projects:%s", docs)
	edbe.query(db, "LINK users:m00001 ->works_at-> ?", acme_key)   // `[]`, .OK
	edbe.query(db, "LINK users:a02 ->works_at-> ?", acme_key)      // `[]`, .OK
	edbe.query(db, "LINK users:m00001 ->friend-> users:a02")       // `[]`, .OK
	edbe.query(db, "LINK ? ->member-> users:a02", docs_key)        // `[]`, .OK

	// who works at Org1: a reverse traversal from an address built at run time
	edbe.query(db, "SELECT name FROM ?<-works_at ORDER BY name", acme_key)
	// `[{"name":"A02"},{"name":"M00001"}]`, .OK
	edbe.query_as(db, string, "SELECT name FROM ?<-works_at ORDER BY name", acme_key, allocator = context.temp_allocator)
	// ["A02", "M00001"], .OK: one value a row

	edbe.query(db, "SELECT name FROM users:m00001->friend->works_at")   // `[{"name":"Org1"}]`, .OK: two hops

	// the company field holds the bare id, which is what c.id carries
	edbe.query(db, "SELECT p.name FROM projects p JOIN companies c ON p.company = c.id WHERE c.name = 'Org1'")
	// `[{"p.name":"Docs"}]`, .OK

	edbe.query(db, "SELECT COUNT(*) AS n FROM users:m00001->*")   // `[{"n":2}]`, .OK: any edge type

	edbe.delete(db, "users:a02")                                    // .OK; removes her edges too
	edbe.query(db, "SELECT name FROM ?<-works_at", acme_key)        // `[{"name":"M00001"}]`, .OK
	edbe.query(db, "SELECT COUNT(*) AS n FROM ?->member", docs_key) // `[{"n":0}]`, .OK
}
```

## 3. Search: full text, similarity, vectors

```odin
search :: proc() {
	db, _ := edbe.open(":memory:")
	defer edbe.close(db)

	edbe.execute(db, "CREATE TEXT INDEX ft_notes ON notes(title, body) LANGUAGE en;")   // .OK
	edbe.query(db, "INSERT INTO notes (doc) VALUES (?)",
		edbe.JSON(`{"title":"Deployment","body":"Deploy the local database to the server","tags":["ops"]}`))
	edbe.query(db, "INSERT INTO notes (doc) VALUES (?)",
		edbe.JSON(`{"title":"Backups","body":"Back up the local database nightly","tags":["ops","data"]}`))
	edbe.query(db, "INSERT INTO notes (doc) VALUES (?)",
		edbe.JSON(`{"title":"Design","body":"Choose a colour palette","tags":["ui"]}`))
	// each returns the new id, e.g. `[{"id":"01a1d6d5-70ca-7002-95d1-6a76eec466f9"}]`, .OK

	edbe.query(db, "SELECT title, rank() AS r FROM notes WHERE match(body, 'local database -nightly') ORDER BY r DESC")
	// `[{"title":"Deployment","r":0.8689142725551414}]`, .OK

	edbe.query(db, `SELECT title FROM notes WHERE match(body, '"local database"') AND any(tags, '=', 'data')`)
	// `[{"title":"Backups"}]`, .OK

	edbe.execute(db, "CREATE TEXT INDEX tri_people ON people(name) TRIGRAM;")   // .OK
	edbe.query(db, "INSERT INTO people (doc) VALUES (?)", edbe.JSON(`{"name":"J01 S2345"}`))
	edbe.query(db, "INSERT INTO people (doc) VALUES (?)", edbe.JSON(`{"name":"J0A1 S2Y45"}`))
	edbe.query(db, "SELECT name, similar(name, 'j01 s2345') AS s FROM people WHERE similar(name, 'j01 s2345') > 0.3 ORDER BY s DESC")
	// `[{"name":"J01 S2345","s":1},{"name":"J0A1 S2Y45","s":0.35294117647058826}]`, .OK

	edbe.execute(db, "CREATE VECTOR INDEX vx ON docs(embedding) DIMS 3 METRIC cosine;")   // .OK
	edbe.query(db, "INSERT INTO docs (doc) VALUES (?)", edbe.JSON(`{"title":"a","embedding":[1,0,0]}`))
	edbe.query(db, "INSERT INTO docs (doc) VALUES (?)", edbe.JSON(`{"title":"b","embedding":[0.9,0.1,0]}`))
	edbe.query(db, "INSERT INTO docs (doc) VALUES (?)", edbe.JSON(`{"title":"c","embedding":[0,1,0]}`))
	// a :name placeholder used twice is one parameter
	edbe.query(db, "SELECT title, distance(embedding, :v) AS d FROM docs ORDER BY distance(embedding, :v) LIMIT 2",
		edbe.JSON("[1,0,0]"))
	// `[{"title":"a","d":0},{"title":"b","d":0.006116271018981934}]`, .OK
}
```

A score depends on every indexed document; rely on the order, not on the exact value.

## 4. Multi-tenant permissions

Each request runs in a transaction of its own under a label and a principal; the engine
applies the rules to every statement, so queries need no tenant filter of their own.
`begin_as` sets both in the call that begins the transaction.

```odin
// as_member runs one statement as a request of the member at the address member:
// in a transaction of its own, under the label app, with the member as the principal.
as_member :: proc(db: edbe.DB, member: string, sql: string, args: ..any) -> (rows: string, st: edbe.Status, msg: string) {
	tx: edbe.Tx
	principal := strings.clone_to_cstring(member, context.temp_allocator)
	if st = edbe.begin_as(db, .Write, "app", principal, &tx); st != .OK {return}
	defer edbe.rollback(&tx) // nil once committed
	if rows, st = edbe.tx_query(tx, sql, ..args); st != .OK {
		msg = strings.clone_from_cstring(edbe.tx_errmsg(tx)) // before the transaction ends
		return
	}
	st = edbe.commit(&tx)
	return
}

permissions :: proc() {
	db, _ := edbe.open("app.edbe")
	defer edbe.close(db)   // .OK

	// Schema and rules are set up once, with full access.
	edbe.execute(db, `
	  CREATE COLLECTION orgs ID STRING;
	  CREATE COLLECTION members ID STRING;
	  CREATE COLLECTION docs;
	  GRANT SELECT ON docs TO app WHERE org = @principal.org;
	  GRANT INSERT, UPDATE(title, body), DELETE ON docs TO app WHERE org = @principal.org AND owner = @principal.id;
	  GRANT SELECT(name) ON members TO app WHERE org = @principal.org;
	`)                                                                   // .OK
	// org and owner refer to records in fixed collections, so they store bare ids; the policy
	// compares owner with @principal.id, the bare id of the principal's address.
	edbe.put(db, "orgs:org1", `{"name":"Org1"}`)                         // .OK
	edbe.put(db, "members:m00001", `{"name":"M00001","org":"org1"}`)     // .OK
	edbe.put(db, "members:z01", `{"name":"Z01","org":"other"}`)          // .OK

	as_member(db, "members:m00001", "INSERT INTO docs (doc) VALUES (?)",
		edbe.JSON(`{"org":"org1","owner":"m00001","title":"Plan"}`))
	// `[{"id":"01a1d6e5-bfc1-7000-83bf-1ba2ad52b4aa"}]`, .OK, ""
	ids, _ := edbe.query_as(db, string, "SELECT id FROM docs WHERE title = ?", "Plan", allocator = context.temp_allocator)
	// ["01a1d6e5-bfc1-7000-83bf-1ba2ad52b4aa"], .OK: the handle has no label
	doc_id := ids[0]

	as_member(db, "members:m00001", "SELECT name FROM members")
	// `[{"name":"M00001"}]`, .OK, ""                  Z01 is in another org; the policy hides him

	as_member(db, "members:m00001", "SELECT * FROM members")
	// `[{"id":"m00001","name":"M00001"}]`, .OK, ""    org is not granted, so * leaves it out

	as_member(db, "members:m00001", "SELECT title, owner FROM docs WHERE id = ?", doc_id)
	// `[{"title":"Plan","owner":"m00001"}]`, .OK, ""

	as_member(db, "members:z01", "SELECT title FROM docs")
	// `[]`, .OK, ""                                   nothing from Org1 is visible to Z01

	as_member(db, "members:z01", "INSERT INTO docs (doc) VALUES (?)",
		edbe.JSON(`{"org":"org1","owner":"z01","title":"Spoof"}`))
	// "", .ERR_DENIED, "row-level policy denies insert into docs"

	as_member(db, "members:m00001", "UPDATE docs SET title = 'Plan 2' WHERE id = ?", doc_id)
	// `[{"affected":1}]`, .OK, ""
	as_member(db, "members:m00001", "UPDATE docs SET org = 'x' WHERE id = ?", doc_id)
	// "", .ERR_DENIED, "label 'app' may not update field org of docs"

	edbe.query(db, "SELECT title, org FROM docs")   // `[{"title":"Plan 2","org":"org1"}]`, .OK: the handle has no label
}
```

The label and principal end with each transaction, so one handle serves many users, one
request at a time per thread. [Permissions](../../permissions.md) is the guide.

## 5. Bulk loading and consistent reads

`tx_query` parses its text on every call; a bulk load prepares the statement once per
transaction and runs it for the whole batch with `run_many`, which takes the batch's parameter
lists as the text of one JSON array of arrays (a document in a list is bound as a document).
Reading goes the same way: a prepared statement's rows are read in place with `rows_next` and
the `column_` procedures.

```odin
bulk :: proc() {
	db, _ := edbe.open("big.edbe", .Fast)
	defer edbe.close(db)                                          // .OK
	edbe.execute(db, "CREATE COLLECTION events ID INTEGER;")      // .OK

	// One transaction per 1,000 rows: one commit per batch, and one call.
	for batch in 0 ..< 100 {
		// the batch's parameter lists: [[{"n":0,"kind":"click"}],[{"n":1,"kind":"view"}],...]
		b := strings.builder_make(context.temp_allocator)
		strings.write_byte(&b, '[')
		for i in 0 ..< 1000 {
			fmt.sbprintf(&b, `%s[{{"n":%d,"kind":"%s"}}]`, i == 0 ? "" : ",", batch * 1000 + i, i % 3 == 0 ? "click" : "view")
		}
		strings.write_byte(&b, ']')

		tx: edbe.Tx
		edbe.begin(db, .Write, &tx)                                         // .OK
		ins: edbe.Stmt
		edbe.tx_prepare(tx, "INSERT INTO events (doc) VALUES (?)", &ins)   // .OK
		edbe.run_many(ins, strings.to_string(b), context.temp_allocator)
		// `[{"id":1},{"id":2},{"id":3}, ... {"id":999},{"id":1000}]`, .OK; the last batch's ends with {"id":100000}
		edbe.stmt_finalize(ins)   // .OK; before the commit
		edbe.commit(&tx)          // .OK
		free_all(context.temp_allocator)
	}
	edbe.query_as(db, int, "SELECT COUNT(*) FROM events", allocator = context.temp_allocator)   // [100000], .OK

	// A read transaction sees one snapshot even while another process writes.
	r: edbe.Tx
	edbe.begin(db, .Read, &r)                                                    // .OK
	edbe.tx_query(r, "SELECT COUNT(*) AS n FROM events")                         // `[{"n":100000}]`, .OK
	edbe.tx_query(r, "SELECT COUNT(*) AS n FROM events WHERE kind = 'click'")   // `[{"n":33400}]`, .OK
	edbe.rollback(&r)                                                            // .OK

	Kind :: struct {kind: string, n: int}
	edbe.query_as(db, Kind, "SELECT kind, COUNT(*) AS n FROM events GROUP BY kind ORDER BY n DESC", allocator = context.temp_allocator)
	// [Kind{kind = "view", n = 66600}, Kind{kind = "click", n = 33400}], .OK
	edbe.query(db, "SELECT n FROM events WHERE n >= ? ORDER BY n LIMIT 3", 99997)
	// `[{"n":99997},{"n":99998},{"n":99999}]`, .OK

	// A large result read in place, column by column: nothing is allocated for a row.
	all: edbe.Stmt
	edbe.prepare(db, "SELECT n, kind FROM events WHERE n < ?", &all)   // .OK
	edbe.stmt_bind(all, 50000)                                         // .OK
	sum, clicks := 0, 0
	for edbe.rows_next(all) == .ROW {                                  // .ROW 50,000 times, then .DONE
		n, _ := edbe.column_int(all, 0)
		kind, _ := edbe.column_string(all, 1)                          // the engine's memory, until the next row
		sum += int(n)
		clicks += int(kind == "click")
	}
	// sum is 1249975000, clicks 16700
	edbe.stmt_finalize(all)                                            // .OK
}
```

## 6. References, subqueries and queries as sources

```odin
references :: proc() {
	db, _ := edbe.open(":memory:")
	defer edbe.close(db)

	// References are declared in the schema. The database checks every id and applies ON DELETE.
	edbe.execute(db, `
	  CREATE COLLECTION authors ID INTEGER (name TEXT NOT NULL, team TEXT);
	  CREATE COLLECTION posts ID INTEGER (
	    title   TEXT NOT NULL,
	    words   INTEGER,
	    author  REF authors NOT NULL ON DELETE CASCADE,
	    editors REF authors[] ON DELETE REMOVE
	  );
	`)                                                                                     // .OK
	edbe.query(db, "INSERT INTO authors (doc) VALUES (?)", edbe.JSON(`{"name":"A01","team":"core"}`))   // `[{"id":1}]`, .OK
	edbe.query(db, "INSERT INTO authors (doc) VALUES (?)", edbe.JSON(`{"name":"B2","team":"docs"}`))    // `[{"id":2}]`, .OK
	edbe.query(db, "INSERT INTO authors (doc) VALUES (?)", edbe.JSON(`{"name":"C1","team":"core"}`))    // `[{"id":3}]`, .OK
	edbe.query(db, "INSERT INTO posts (doc) VALUES (?)",
		edbe.JSON(`{"title":"Pages","words":900,"author":1,"editors":[2,3]}`))   // `[{"id":1}]`, .OK
	edbe.query(db, "INSERT INTO posts (doc) VALUES (?)",
		edbe.JSON(`{"title":"Guides","words":400,"author":2,"editors":[1]}`))    // `[{"id":2}]`, .OK
	edbe.query(db, "INSERT INTO posts (doc) VALUES (?)",
		edbe.JSON(`{"title":"Trees","words":1500,"author":1}`))                  // `[{"id":3}]`, .OK

	// A write that names a record that does not exist is refused, and uses up no id.
	edbe.query(db, "INSERT INTO posts (doc) VALUES (?)", edbe.JSON(`{"title":"Ghost","author":9}`))
	// "", .ERR_CONSTRAINT; edbe.errmsg(db): "constraint: posts.author references authors:9, which does not exist"

	// Conditions and joins on a reference need no index.
	edbe.query(db, "SELECT id, title FROM posts WHERE author = ? ORDER BY id", 1)
	// `[{"id":1,"title":"Pages"},{"id":3,"title":"Trees"}]`, .OK

	edbe.query(db, "SELECT p.title, a.name FROM posts p JOIN authors a ON a.id = p.author WHERE a.team = ?", "docs")
	// `[{"p.title":"Guides","a.name":"B2"}]`, .OK

	// As a struct: a tag names the column a field takes, here a join's alias.field.
	Byline :: struct {
		title:  string `json:"p.title"`,
		author: string `json:"a.name"`,
	}
	edbe.query_as(db, Byline, "SELECT p.title, a.name FROM posts p JOIN authors a ON a.id = p.author ORDER BY p.id",
		allocator = context.temp_allocator)
	// [Byline{title = "Pages", author = "A01"}, Byline{title = "Guides", author = "B2"}, Byline{title = "Trees", author = "A01"}], .OK

	edbe.query(db, "SELECT title FROM posts WHERE any(editors, '=', ?)", 3)   // `[{"title":"Pages"}]`, .OK: C1 edits it

	// * over a join names each column alias.field.
	edbe.query(db, "SELECT * FROM posts p JOIN authors a ON a.id = p.author WHERE p.id = 3")
	// `[{"p.id":3,"p.author":1,"p.title":"Trees","p.words":1500,"a.id":1,"a.name":"A01","a.team":"core"}]`, .OK

	// Subqueries: a set, a test for "has none", and a value per row.
	edbe.query(db, "SELECT title FROM posts WHERE author IN (SELECT id FROM authors WHERE team = ?) ORDER BY title", "core")
	// `[{"title":"Pages"},{"title":"Trees"}]`, .OK

	edbe.query(db, "SELECT name FROM authors a WHERE NOT EXISTS (SELECT 1 FROM posts p WHERE p.author = a.id)")
	// `[{"name":"C1"}]`, .OK

	edbe.query(db, "SELECT a.name, (SELECT COUNT(*) FROM posts p WHERE p.author = a.id) AS posts FROM authors a ORDER BY a.name")
	// `[{"a.name":"A01","posts":2},{"a.name":"B2","posts":1},{"a.name":"C1","posts":0}]`, .OK

	// A query as a source: totals per author, joined to the authors, largest first.
	edbe.query(db, `
	  WITH totals AS (SELECT author, SUM(words) AS words, COUNT(*) AS n FROM posts GROUP BY author)
	  SELECT a.name, t.n, t.words FROM authors a JOIN totals t ON t.author = a.id
	  ORDER BY t.words DESC`)
	// `[{"a.name":"A01","t.n":2,"t.words":2400},{"a.name":"B2","t.n":1,"t.words":400}]`, .OK

	// ON DELETE: B2's post goes with B2, and B2 leaves every editors array.
	edbe.delete(db, "authors:2")                                          // .OK
	edbe.query(db, "SELECT id, title, editors FROM posts ORDER BY id")
	// `[{"id":1,"title":"Pages","editors":[3]},{"id":3,"title":"Trees","editors":null}]`, .OK

	// An array goes into a string field as its JSON text; NULL leaves a Maybe nil.
	Post :: struct {id: int, title: string, editors: Maybe(string)}
	edbe.query_as(db, Post, "SELECT id, title, editors FROM posts ORDER BY id", allocator = context.temp_allocator)
	// [Post{id = 1, title = "Pages", editors = "[3]"}, Post{id = 3, title = "Trees", editors = nil}], .OK
}
```

The rules are in [schemas](../../schemas.md#references) and the
[query language reference](../../query-language.md#subqueries).
