# Examples

**edbe 0.1.10 (Alpha)**

Complete Python programs. Each assumes `from edbe import Database, EdbeError` and shows the
values the calls return (generated UUIDs differ on every run).

## 1. A task tracker: collections, ids, CRUD

```python
db = Database("tasks.edbe")

# Decide ids per collection. Tasks get readable numbers; users have natural keys.
db.execute("""
  CREATE COLLECTION tasks ID INTEGER START 1;
  CREATE COLLECTION users ID STRING;
  CREATE INDEX idx_task_status ON tasks(status, due);
""")                                                                            # None

db.put("users:m00001", {"name": "M00001", "email": "m00001@example.invalid"})     # None

# The owner field refers to a user, so it stores the bare id.
t1 = db.insert("tasks", {"title": "Write docs", "status": "open", "due": "2026-11-10", "owner": "m00001"})
t2 = db.insert("tasks", {"title": "Ship", "status": "open", "due": "2026-11-12", "owner": "m00001"})
# t1 == 1, t2 == 2  (ints: the collection is ID INTEGER)

list(db.query("SELECT id, title FROM tasks WHERE status = ? ORDER BY due", "open"))
# [{"id": 1, "title": "Write docs"}, {"id": 2, "title": "Ship"}]

db.execute("UPDATE tasks SET status = 'done', done_at = ? WHERE id = ?", "2026-11-09", t1)   # None
db.get(f"tasks:{t1}")
# {"done_at": "2026-11-09", "due": "2026-11-10", "owner": "m00001", "status": "done", "title": "Write docs"}

list(db.query("SELECT t.title, u.name FROM tasks t JOIN users u ON u.id = t.owner WHERE t.id = ?", t1))
# [{"t.title": "Write docs", "u.name": "M00001"}]

db.execute("UPDATE tasks SET done_at = NULL WHERE id = ?", t1)    # None  (removes the field)
db.get(f"tasks:{t1}")
# {"due": "2026-11-10", "owner": "m00001", "status": "done", "title": "Write docs"}
db.delete(f"tasks:{t2}")                                           # None
list(db.query("SELECT COUNT(*) AS n FROM tasks"))
# [{"n": 1}]
db.close()
```

## 2. Relations and traversal

Edges connect records many-to-many and are followed by traversals; a field that holds
another record's id is read with a join. Both are shown.

```python
db = Database(":memory:")
db.put("users:m00001", {"name": "M00001"})                                 # None
db.put("users:a02", {"name": "A02"})                                       # None
org1 = db.insert("companies", {"name": "Org1"})                            # "01a1cbc9-a49d-7000-a7b1-a19e57a4a2eb"
docs = db.insert("projects", {"name": "Docs", "company": org1})            # "01a1cbc9-a49d-7001-bc9a-b6bb487b58d8"

# insert returned bare ids; edges connect addresses, so prefix the collection.
db.execute("LINK users:m00001 ->works_at-> ?", f"companies:{org1}")        # None
db.execute("LINK users:a02 ->works_at-> ?", f"companies:{org1}")           # None
db.execute("LINK users:m00001 ->friend-> users:a02")                       # None
db.execute("LINK ? ->member-> users:a02", f"projects:{docs}")              # None

# who works at Org1: a reverse traversal from an address built at runtime
list(db.query("SELECT name FROM ?<-works_at ORDER BY name", f"companies:{org1}"))
# [{"name": "A02"}, {"name": "M00001"}]

list(db.query("SELECT name FROM users:m00001->friend->works_at"))            # two hops
# [{"name": "Org1"}]

# the company field holds the bare id, which is what c.id carries
list(db.query("SELECT p.name FROM projects p JOIN companies c ON p.company = c.id WHERE c.name = 'Org1'"))
# [{"p.name": "Docs"}]

list(db.query("SELECT COUNT(*) AS n FROM users:m00001->*"))                   # any edge type
# [{"n": 2}]

db.delete("users:a02")                                                     # None; removes her edges too
list(db.query(f"SELECT name FROM 'companies:{org1}'<-works_at"))
# [{"name": "M00001"}]
list(db.query(f"SELECT COUNT(*) AS n FROM 'projects:{docs}'->member"))
# [{"n": 0}]
```

## 3. Search: full text, similarity, vectors

```python
db = Database(":memory:")
db.execute("CREATE TEXT INDEX ft_notes ON notes(title, body) LANGUAGE en;")        # None
db.insert("notes", {"title": "Deployment", "body": "Deploy the local database to the server", "tags": ["ops"]})
db.insert("notes", {"title": "Backups", "body": "Back up the local database nightly", "tags": ["ops", "data"]})
db.insert("notes", {"title": "Design", "body": "Choose a colour palette", "tags": ["ui"]})
# each insert returns the new id, e.g. "01a1cbc9-a49e-7000-8910-1b71237838d2"

list(db.query("SELECT title, rank() AS r FROM notes WHERE match(body, 'local database -nightly') ORDER BY r DESC"))
# [{"title": "Deployment", "r": 0.8689142725551414}]

list(db.query("""SELECT title FROM notes WHERE match(body, '"local database"') AND any(tags, '=', 'data')"""))
# [{"title": "Backups"}]

db.execute("CREATE TEXT INDEX tri_people ON people(name) TRIGRAM;")             # None
db.insert("people", {"name": "J01 S2345"})
db.insert("people", {"name": "J0A1 S2Y45"})
list(db.query("SELECT name, similar(name, 'j01 s2345') AS s FROM people WHERE similar(name, 'j01 s2345') > 0.3 ORDER BY s DESC"))
# [{"name": "J01 S2345", "s": 1}, {"name": "J0A1 S2Y45", "s": 0.35294117647058826}]

db.execute("CREATE VECTOR INDEX vx ON docs(embedding) DIMS 3 METRIC cosine;")   # None
db.insert("docs", {"title": "a", "embedding": [1, 0, 0]})
db.insert("docs", {"title": "b", "embedding": [0.9, 0.1, 0]})
db.insert("docs", {"title": "c", "embedding": [0, 1, 0]})
list(db.query("SELECT title, distance(embedding, ?) AS d FROM docs ORDER BY distance(embedding, ?) LIMIT 2", [1, 0, 0], [1, 0, 0]))
# [{"title": "a", "d": 0}, {"title": "b", "d": 0.006116271018981934}]
```

A score depends on every indexed document; rely on the order, not on the exact value.

## 4. Multi-tenant permissions

Each request runs under a label and a principal; the engine applies the rules to every
statement, so queries need no tenant filter of their own.

```python
db = Database("app.edbe")

# Schema and rules are set up once, with full access.
db.execute("""
  CREATE COLLECTION orgs ID STRING;
  CREATE COLLECTION members ID STRING;
  CREATE COLLECTION docs;
  GRANT SELECT ON docs TO app WHERE org = @principal.org;
  GRANT INSERT, UPDATE(title, body), DELETE ON docs TO app WHERE org = @principal.org AND owner = @principal.id;
  GRANT SELECT(name) ON members TO app WHERE org = @principal.org;
""")                                                                # None
# org and owner refer to records in fixed collections, so they store bare ids; the policy
# compares owner with @principal.id, the bare id of the principal's address.
db.put("orgs:org1", {"name": "Org1"})                           # None
db.put("members:m00001", {"name": "M00001", "org": "org1"})         # None
db.put("members:z01", {"name": "Z01", "org": "other"})          # None

# Per request: act as a member, identified by the address of the members record.
def as_member(member_address, fn):
    db.set_label("app")
    db.set_principal(member_address)
    try:
        return fn()
    finally:
        db.set_label(None)
        db.set_principal(None)

doc_id = as_member("members:m00001", lambda: db.insert("docs", {"org": "org1", "owner": "m00001", "title": "Plan"}))
# doc_id == "01a1cbc9-a4a3-7000-a695-83776f86b0d4"

as_member("members:m00001", lambda: list(db.query("SELECT name FROM members")))
# [{"name": "M00001"}]            Z01 is in another org; the policy hides him

as_member("members:m00001", lambda: list(db.query("SELECT * FROM members")))
# [{"id": "m00001", "name": "M00001"}]      org is not granted, so * leaves it out

as_member("members:m00001", lambda: list(db.query("SELECT title, owner FROM docs WHERE id = ?", doc_id)))
# [{"title": "Plan", "owner": "m00001"}]

as_member("members:z01", lambda: list(db.query("SELECT title FROM docs")))
# []                            nothing from Org1 is visible to Z01

try:
    as_member("members:z01", lambda: db.insert("docs", {"org": "org1", "owner": "z01", "title": "Spoof"}))
except EdbeError as e:
    e.name    # "DB_ERR_DENIED"
    str(e)    # "DB_ERR_DENIED: row-level policy denies insert into docs"

as_member("members:m00001", lambda: db.execute("UPDATE docs SET title = 'Plan 2' WHERE id = ?", doc_id))   # None
as_member("members:m00001", lambda: db.execute("UPDATE docs SET org = 'x' WHERE id = ?", doc_id))
# raises EdbeError: DB_ERR_DENIED: label 'app' may not update field org of docs
db.close()
```

`set_label` / `set_principal` are per handle, so a server that serves many users from one
handle sets them per request, as above, or sets them on the `Transaction` it opens.

## 5. Bulk loading and consistent reads

```python
db = Database("big.edbe", mode="fast")
db.execute("CREATE COLLECTION events ID INTEGER;")      # None

# A batch is one transaction: a thousand rows, one commit. Use executemany instead if you
# need the generated IDs.
ins = db.prepare("INSERT INTO events (n, kind) VALUES (?, ?)")
for batch in range(100):
    rows = [(batch * 1000 + i, "click" if i % 3 == 0 else "view") for i in range(1000)]
    ins.execute_many(rows)                              # 1000
ins.finalize()                                          # None
list(db.query("SELECT COUNT(*) AS n FROM events"))
# [{"n": 100000}]

# A read transaction sees one snapshot even while another process writes.
with db.begin("read") as r:
    total = list(r.query("SELECT COUNT(*) AS n FROM events"))[0]["n"]
    clicks = list(r.query("SELECT COUNT(*) AS n FROM events WHERE kind = 'click'"))[0]["n"]
# total == 100000, clicks == 33400
db.close()
```

## 6. asyncio

```python
import asyncio
from edbe import Database

async def main():
    db = Database("big.edbe")
    # on a worker thread; the event loop keeps serving while the query runs
    top = await db.aquery("SELECT kind, COUNT(*) AS n FROM events GROUP BY kind ORDER BY n DESC")
    # top == [{"kind": "view", "n": 66600}, {"kind": "click", "n": 33400}]
    # on the engine's own worker pool; cancelling the task cancels the job
    rows = await db.asubmit("SELECT n FROM events WHERE n >= ? ORDER BY n LIMIT 3", 99997)
    # rows == [{"n": 99997}, {"n": 99998}, {"n": 99999}]
    # several statements in one transaction, each step off the event loop
    async with db.atransaction() as tx:
        await tx.execute("UPDATE events SET seen = true WHERE n < ?", 10)    # None
        await tx.query("SELECT COUNT(*) AS n FROM events WHERE seen = true")  # [{"n": 10}]
    # every row of a large result, a thousand in memory at a time
    views = 0
    async for e in db.aiterate("SELECT kind FROM events"):
        views += e["kind"] == "view"
    # views == 66600
    await db.aclose()                                                         # None

asyncio.run(main())
```

## 7. References, subqueries and queries as sources

```python
db = Database(":memory:")

# References are declared in the schema. The database checks every id and applies ON DELETE.
db.execute("""
  CREATE COLLECTION authors ID INTEGER (name TEXT NOT NULL, team TEXT);
  CREATE COLLECTION posts ID INTEGER (
    title   TEXT NOT NULL,
    words   INTEGER,
    author  REF authors NOT NULL ON DELETE CASCADE,
    editors REF authors[] ON DELETE REMOVE
  );
""")                                                            # None
a01 = db.insert("authors", {"name": "A01", "team": "core"})     # 1
b2 = db.insert("authors", {"name": "B2", "team": "docs"})       # 2
c1 = db.insert("authors", {"name": "C1", "team": "core"})       # 3
db.insert("posts", {"title": "Pages", "words": 900, "author": a01, "editors": [b2, c1]})   # 1
db.insert("posts", {"title": "Guides", "words": 400, "author": b2, "editors": [a01]})      # 2
db.insert("posts", {"title": "Trees", "words": 1500, "author": a01})                       # 3

# A write that names a record that does not exist is refused, and uses up no id.
try:
    db.insert("posts", {"title": "Ghost", "author": 9})
except EdbeError as e:
    e.name      # "DB_ERR_CONSTRAINT"
    str(e)      # "DB_ERR_CONSTRAINT: constraint: posts.author references authors:9, which does not exist"

# Conditions and joins on a reference need no index.
list(db.query("SELECT id, title FROM posts WHERE author = ? ORDER BY id", a01))
# [{"id": 1, "title": "Pages"}, {"id": 3, "title": "Trees"}]

list(db.query("SELECT p.title, a.name FROM posts p JOIN authors a ON a.id = p.author WHERE a.team = ?", "docs"))
# [{"p.title": "Guides", "a.name": "B2"}]

list(db.query("SELECT title FROM posts WHERE any(editors, '=', ?)", c1))     # posts that name C1 as an editor
# [{"title": "Pages"}]

# Subqueries: a set, a test for "has none", and a value per row.
list(db.query("SELECT title FROM posts WHERE author IN (SELECT id FROM authors WHERE team = ?) ORDER BY title", "core"))
# [{"title": "Pages"}, {"title": "Trees"}]

list(db.query("SELECT name FROM authors a WHERE NOT EXISTS (SELECT 1 FROM posts p WHERE p.author = a.id)"))
# [{"name": "C1"}]

list(db.query("SELECT a.name, (SELECT COUNT(*) FROM posts p WHERE p.author = a.id) AS posts FROM authors a ORDER BY a.name"))
# [{"a.name": "A01", "posts": 2}, {"a.name": "B2", "posts": 1}, {"a.name": "C1", "posts": 0}]

# A query as a source: totals per author, joined to the authors, largest first.
list(db.query("""
  WITH totals AS (SELECT author, SUM(words) AS words, COUNT(*) AS n FROM posts GROUP BY author)
  SELECT a.name, t.n, t.words FROM authors a JOIN totals t ON t.author = a.id
  ORDER BY t.words DESC"""))
# [{"a.name": "A01", "t.n": 2, "t.words": 2400}, {"a.name": "B2", "t.n": 1, "t.words": 400}]

# ON DELETE: B2's post goes with B2, and B2 leaves every editors array.
db.delete(f"authors:{b2}")                                           # None
list(db.query("SELECT id, title, editors FROM posts ORDER BY id"))
# [{"id": 1, "title": "Pages", "editors": [3]}, {"id": 3, "title": "Trees", "editors": None}]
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
