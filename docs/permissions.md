# Permissions

**edbe 0.1.9 (Alpha)**

edbe can restrict what a connection may read and write: which collections, which fields, and
which records. Use it to run untrusted or user-facing queries safely, to build multi-tenant
applications on one database, or to give a reporting job read-only access.

Rules are enforced by the database on every statement: queries, joins, subqueries,
traversals, search, `GET`, inserts, updates and deletes. A restricted connection cannot read
around them.

## The model

- A **label** names a role, such as `app`, `reports` or `support`.
- **Grants** give a label privileges on a collection, optionally limited to some fields and to
  rows matching a policy.
- A **principal** is the end user a connection acts for (`users:ada`). Policies can refer to
  it.
- A connection without a label has full access. Only it may grant and revoke.

## Grant privileges

```sql
GRANT SELECT ON posts TO reports;
GRANT SELECT(owner, text), INSERT, UPDATE(text) ON notes TO app WHERE owner = @principal.id;
GRANT ALL ON drafts TO editor;
REVOKE UPDATE ON notes FROM app;
```

| Privilege | Allows |
| --- | --- |
| `SELECT` or `SELECT(f, ...)` | reading records, or only the listed fields |
| `INSERT` | creating records |
| `UPDATE` or `UPDATE(f, ...)` | changing records, or only the listed fields |
| `DELETE` | deleting records |
| `LINK` | creating and removing edges from records of the collection |
| `ALL` | everything above |

`WHERE policy` limits the privilege to records matching the expression. For `SELECT` it hides
other records; for writes it checks the new document. `GRANT` refuses with `DB_ERR_SYNTAX` a
policy that does not parse, holds a JSON constant nested more than 128 levels deep, joins
more than 64 sources in one query or reads more than 256 in all.

## Policies

A policy is a `WHERE` expression over the record's fields, which may hold
[subqueries](#policies-with-subqueries), plus these values:

| Value | Meaning |
| --- | --- |
| `@principal` | the principal's address, `'users:ada'` |
| `@principal.id` | the principal's id, `'ada'` (a number in an `ID INTEGER` collection) |
| `@principal.collection` | `'users'` |
| `@principal.<field>` | a field of the principal's own record, e.g. `@principal.team` |
| `@label` | the connection's label |
| `@now` | the current time (UTC, RFC 3339) |

```sql
-- each user sees their own notes
GRANT SELECT ON notes TO app WHERE owner = @principal.id;

-- members see their team's projects
GRANT SELECT ON projects TO app WHERE team = @principal.team;

-- published posts are public, drafts only to their author
GRANT SELECT ON posts TO app WHERE status = 'published' OR author = @principal.id;

-- embargoed content opens at a date
GRANT SELECT ON releases TO app WHERE publish_at <= @now;
```

## Use a label

Set the label and principal on a connection, or on one transaction.

```js
const db = new Database("app.edbe");
db.put("notes:1", { owner: "ada", text: "Ada private" });      // undefined
db.put("notes:2", { owner: "bo", text: "Bo private" });        // undefined
db.execute("GRANT SELECT(owner, text), INSERT, UPDATE(text) ON notes TO app WHERE owner = @principal.id;");
// undefined

db.setLabel("app");                     // undefined
db.setPrincipal("users:ada");           // undefined

db.query("SELECT * FROM notes");
// [ { id: "1", owner: "ada", text: "Ada private" } ]

db.get("notes:2");                      // Bo's note
// null

db.query("SELECT salary FROM notes");
// throws DB_ERR_DENIED: label 'app' may not select from field salary of notes

db.execute('PUT notes:3 {"owner":"bo","text":"spoof"}');
// throws DB_ERR_DENIED: row-level policy denies insert into notes

db.setLabel(null);                      // undefined; back to full access
db.setPrincipal(null);                  // undefined
```

For a web server handling many users on one connection, set the label and principal per
transaction instead:

```js
const tx = db.begin("read");
tx.execute("SET LABEL 'app' PRINCIPAL 'users:bo';");   // undefined
tx.query("SELECT text FROM notes");
// [ { text: "Bo private" } ]
tx.commit();                                            // undefined; the connection has no label again
```

In Python, Rust, C++ and Odin the methods are `set_label` and `set_principal`; in .NET and Go
`SetLabel` and `SetPrincipal` (also on a transaction); in C `db_set_label`, `db_set_principal`
and `db_begin_as`. In SQL, `SET LABEL 'app' PRINCIPAL 'users:ada';` outside a transaction restricts
the connection. A connection under a label cannot change or clear it with a statement
(`DB_ERR_DENIED: SET LABEL / SET PRINCIPAL is not allowed under a label`): clear it with the
SDK method. A label and a principal are UTF-8 text; one that is not is refused with
`DB_ERR_INVALID_ARG`.

## Policies with subqueries

A policy may ask other collections, with any of the three subquery forms: `x IN (SELECT ...)`,
`EXISTS (SELECT ...)` and `(SELECT ...)` as a value
([subqueries](query-language.md#subqueries)). Use them when the rule is not a field of the
record: membership kept in its own collection, access inherited from a parent record, a quota.

The examples share this data, set up on a connection without a label. Ada is in the `core`
team, Bo in `core` and `docs`, Cy in none:

```sql
CREATE COLLECTION users ID STRING;
CREATE COLLECTION members ID INTEGER;
CREATE COLLECTION projects ID STRING;
CREATE COLLECTION tasks ID INTEGER;

PUT users:ada {"name":"Ada","role":"admin"};                    -- {"id":"ada"}
PUT users:bo {"name":"Bo","role":"member"};                     -- {"id":"bo"}
PUT users:cy {"name":"Cy","role":"member"};                     -- {"id":"cy"}
INSERT INTO members (doc) VALUES ({"user":"ada","team":"core"});   -- {"id":1}
INSERT INTO members (doc) VALUES ({"user":"bo","team":"docs"});    -- {"id":2}
INSERT INTO members (doc) VALUES ({"user":"bo","team":"core"});    -- {"id":3}
PUT projects:engine {"team":"core","name":"Engine","archived":false};   -- {"id":"engine"}
PUT projects:guide {"team":"docs","name":"Guide","archived":false};     -- {"id":"guide"}
PUT projects:old {"team":"docs","name":"Old site","archived":true};     -- {"id":"old"}
INSERT INTO tasks (doc) VALUES ({"project":"engine","title":"Pager","owner":"ada"});   -- {"id":1}
INSERT INTO tasks (doc) VALUES ({"project":"guide","title":"Intro","owner":"bo"});     -- {"id":2}
INSERT INTO tasks (doc) VALUES ({"project":"old","title":"Redirects","owner":"cy"});   -- {"id":3}
```

```js
// run fn as one end user, then return to full access
function as(user, fn) {
  db.setLabel("app");
  db.setPrincipal(user);
  try { return fn(); } finally { db.setLabel(null); db.setPrincipal(null); }
}
```

### Membership in another collection

`IN (SELECT ...)`: a user sees the projects of the teams they belong to.

```sql
GRANT SELECT ON projects TO app
  WHERE team IN (SELECT team FROM members WHERE user = @principal.id);
```

```js
as("users:ada", () => db.query("SELECT id, name FROM projects ORDER BY name"));
// [ { id: "engine", name: "Engine" } ]

as("users:bo", () => db.query("SELECT id, name FROM projects ORDER BY name"));
// [ { id: "engine", name: "Engine" }, { id: "guide", name: "Guide" }, { id: "old", name: "Old site" } ]

as("users:cy", () => db.query("SELECT id, name FROM projects ORDER BY name"));
// []
```

### Access through a parent record

`EXISTS (SELECT ...)` that reads the record being judged: a task is visible, and may be
changed, when its project is one the user's teams own and is not archived. The policy names
the judged record by its collection, `tasks.project`.

```sql
GRANT SELECT, UPDATE(title), DELETE ON tasks TO app
  WHERE EXISTS (SELECT 1 FROM projects p
                WHERE p.id = tasks.project AND p.archived = false
                  AND p.team IN (SELECT team FROM members WHERE user = @principal.id));
```

```js
as("users:ada", () => db.query("SELECT id, title FROM tasks ORDER BY id"));
// [ { id: 1, title: "Pager" } ]

as("users:bo", () => db.query("SELECT id, title FROM tasks ORDER BY id"));
// [ { id: 1, title: "Pager" }, { id: 2, title: "Intro" } ]      task 3 is in an archived project

as("users:ada", () => db.get("tasks:2"));
// null

as("users:ada", () => db.execute("UPDATE tasks SET title = 'Pager v2' WHERE id = 1"));
// undefined                      the task is Ada's to change

as("users:ada", () => db.execute("UPDATE tasks SET title = 'x' WHERE id = 2"));
// undefined                      task 2 is not visible to Ada: nothing matches, nothing changes

as("users:ada", () => db.delete("tasks:2"));
// throws DB_ERR_DENIED: row-level policy denies delete from tasks
```

### A value from another collection

A subquery as a value: a role looked up for the acting user, and a quota counted from the
collection itself. Here an admin sees every user's name and everyone else only their own, and
a user may create a task for themselves, in a project that is not archived, while they own
fewer than three.

```sql
GRANT SELECT(name) ON users TO app
  WHERE id = @principal.id OR (SELECT role FROM users WHERE id = @principal.id) = 'admin';

GRANT INSERT ON tasks TO app
  WHERE owner = @principal.id
    AND project IN (SELECT id FROM projects WHERE archived = false)
    AND (SELECT count(*) FROM tasks t WHERE t.owner = @principal.id) < 3;
```

```js
as("users:ada", () => db.query("SELECT id, name FROM users ORDER BY name"));
// [ { id: "ada", name: "Ada" }, { id: "bo", name: "Bo" }, { id: "cy", name: "Cy" } ]

as("users:bo", () => db.query("SELECT id, name FROM users ORDER BY name"));
// [ { id: "bo", name: "Bo" } ]

as("users:ada", () => db.query('INSERT INTO tasks (doc) VALUES ({"project":"engine","title":"Log","owner":"ada"})'));
// [ { id: 4 } ]

as("users:ada", () => db.query('INSERT INTO tasks (doc) VALUES ({"project":"engine","title":"Spoof","owner":"bo"})'));
// throws DB_ERR_DENIED: row-level policy denies insert into tasks

as("users:ada", () => db.query('INSERT INTO tasks (doc) VALUES ({"project":"guide","title":"Index","owner":"ada"})'));
// [ { id: 5 } ]

as("users:ada", () => db.query('INSERT INTO tasks (doc) VALUES ({"project":"engine","title":"Fourth","owner":"ada"})'));
// throws DB_ERR_DENIED: row-level policy denies insert into tasks      Ada owns three already
```

### What a label sees through a policy

- **A policy's subquery is read with the rights of whoever wrote the policy**, not with the
  label's. The label `app` above has no grant on `members`, and its policies still read it.
  `@principal` and `@label` keep the caller's values inside the subquery.
- **A subquery in the caller's own statement is read under the label**, like any query: its
  collections need `SELECT`, and their policies hide records from it. Bo's count for
  `Old site` below is 0: its one task is hidden from him, in a subquery as anywhere else.
- **The label needs no access to what the policy reads**, so keep membership, roles and
  quotas in collections the label cannot select from, and no statement run under the label
  can read them.
- **A policy that names a collection that does not exist** is accepted by `GRANT`; statements
  under the label then fail with `DB_ERR_SCHEMA` (`unknown collection: <name>`) until it exists.
- **A grant may name a collection that has no record yet.** A collection comes into being with
  its first record (or `CREATE COLLECTION`), so `GRANT SELECT ON notes TO app` is accepted
  before anything is written to `notes`; until then a query on it fails with `DB_ERR_SCHEMA`.
  A misspelt name is accepted the same way and grants nothing.
- **Without a principal** `@principal` is `NULL`, so a policy that compares with it matches no
  record.
- `CHECK` and `DEFAULT` expressions of a schema do not take subqueries; policies do.

```js
as("users:ada", () => db.query("SELECT team FROM members"));
// throws DB_ERR_DENIED: label 'app' may not select from members

as("users:ada", () => db.query("SELECT name FROM projects WHERE team IN (SELECT team FROM members)"));
// throws DB_ERR_DENIED: label 'app' may not select from members

as("users:bo", () => db.query(
  "SELECT p.name, (SELECT count(*) FROM tasks t WHERE t.project = p.id) AS tasks FROM projects p ORDER BY p.name"));
// [ { "p.name": "Engine", tasks: 2 }, { "p.name": "Guide", tasks: 2 }, { "p.name": "Old site", tasks: 0 } ]
```

## What a restricted connection sees

| Situation | Result |
| --- | --- |
| a record outside the `SELECT` policy | absent: not in results, `GET` returns nothing |
| a field outside `SELECT(...)` | not in `*`; naming it in a query fails with `DB_ERR_DENIED` |
| a collection the label has no `SELECT` on, also inside a subquery or a query in `FROM` | `DB_ERR_DENIED` |
| a write without the privilege | `DB_ERR_DENIED` |
| a write whose new document breaks the policy | `DB_ERR_DENIED` |
| `PUT key` or `DELETE key` of a record outside the policy | `DB_ERR_DENIED` |
| an `UPDATE` or `DELETE FROM` whose `WHERE` also matches records outside the policy | those records are left as they are and are not counted in `affected`; no error |
| `GRANT`, `REVOKE`, `SET LABEL` | `DB_ERR_DENIED`: only an unlabelled connection may change permissions |

Hidden records stay hidden in joins, subqueries, traversals and search results, and hidden
fields cannot be filtered or sorted on.

## Patterns

- **Multi-tenant SaaS**: store `tenant` on every record and grant `WHERE tenant = @principal.tenant`.
- **Teams and sharing**: keep membership in its own collection and grant
  `WHERE team IN (SELECT team FROM members WHERE user = @principal.id)`.
- **Inherited access**: let a child record follow its parent with
  `WHERE EXISTS (SELECT 1 FROM projects p WHERE p.id = tasks.project AND ...)`.
- **Read-only reporting**: `GRANT SELECT ON orders TO reports;` and open a connection with that
  label for the reporting job.
- **User-generated queries**: run them under a label so they can only reach what the user may
  see.
- **Field privacy**: grant `SELECT(name, avatar)` on `users` so emails and hashes never leave
  the database through that label.
