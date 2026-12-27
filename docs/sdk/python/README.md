# Python SDK

**edbe 0.1.10 (Alpha)**

[Best practices · Serve a tenant's notes](best-practices.md)

The Python package uses `ctypes` to load its bundled engine.

| Page | Contents |
| --- | --- |
| this page | install, open a database, a first program |
| [Save files](../../files.md) | Create an application file with `File`, save records and binary streams together, and switch between saved versions. |
| [API reference](api.md) | every method of `Database`, `Transaction`, `Statement` and `Result`, options, parameters, rows |
| [Transactions](transactions.md) | implicit and explicit transactions, snapshots, the single writer |
| [Errors](errors.md) | `EdbeError`, every status, handling patterns |
| [Examples](examples.md) | complete programs: task tracker, relations, search, permissions, bulk loading, asyncio, references and subqueries |

The query language itself is documented in [query-language.md](../../query-language.md) and
generated ids in [record-ids.md](../../record-ids.md).

Every example in these pages shows the complete value a call returns. `query` returns an
iterator over row dicts, shown wrapped in `list(...)`; `insert` returns the new record's id
(a `str`, or an `int` for an `ID INTEGER` collection); `execute`, `put` and `delete` return
`None`. Generated UUIDs differ on every run.

A record is addressed as `collection:id` (`users:team8x`, `invoices:100`): that is what `get`,
`put`, `delete`, `GET`, `PUT`, `LINK`, traversal starts and `set_principal` take. The `id`
column of a query result, and the value `insert` returns, is the record's own id without the
collection (`"team8x"`, `100`); the `collection` column gives the collection name.

## Install

Download the Python package for your platform from
[edbe 0.1.10](https://github.com/naviko/edbe-releases/releases/tag/v0.1.10).
For example, on x64 Linux run

```sh
python3 -m pip install ./edbe-python-0.1.10-linux_amd64.tar.gz
```

```python
from edbe import Database
```

Use Python 3.9+ with `ctypes`. Set `EDBE_LIBRARY` to load a specific shared library.

## Open a database

```python
db = Database("app.edbe")                              # file, created if missing
mem = Database(":memory:")                             # process-local
fast = Database("app.edbe", mode="fast")               # no sync per commit
safe = Database("app.edbe", mode="durable")            # survives a power loss on every OS
with Database("app.edbe") as db:                       # closed when the block ends
    ...
```

The modes are described in [storage and durability](../../storage.md#durability-modes). A
database is one file plus companion files next to it (`app.edbe.lock`, and `app.edbe.wal` in
`fast` mode; see [files](../../storage.md#files)). Many processes may read it at once; one
write transaction runs at a time. Both `db.close()` and leaving a `with Database(...)`
block finalize idle prepared statements. Close results and end transactions first.

For [bulk writes](examples.md#5-bulk-loading-and-consistent-reads), prepare a statement and
run it for a batch: `statement.execute_many(rows)` for the affected count or
`statement.executemany(rows)` for result rows and generated IDs. A batch is one transaction,
on a `Database` as on a transaction of your own.

## A first program

```python
from edbe import Database
db = Database("app.edbe")

# Explicit ids: the address collection:id, created or replaced.
db.put("users:team8x", {"name": "M00001", "city": "M-001", "age": 31})    # None

# Generated ids: the engine picks a UUIDv7 unless the collection was declared otherwise.
# A reference to a record in a known collection stores the bare id.
project = db.insert("projects", {"name": "Docs", "owner": "team8x"})
# project == "01a1cbc3-7cb4-7000-906e-8379b199c333"

# Queries return row dicts; ? binds the extra arguments in order.
list(db.query("SELECT name FROM users WHERE city = ?", "M-001"))
# [{"name": "M00001"}]

# PUT and INSERT statements return the record's id as a row.
list(db.query('PUT users:a02 {"name":"A02","city":"M-001"};'))
# [{"id": "a02"}]

# Relations are edges between addresses; a traversal follows them.
db.execute("LINK users:team8x ->owns-> ?", f"projects:{project}")    # None
list(db.query("SELECT name FROM users:team8x->owns"))
# [{"name": "Docs"}]

# get takes the address and returns the stored document itself (no id field): None when absent.
db.get(f"projects:{project}")
# {"name": "Docs", "owner": "team8x"}

# Lookups on id take the bare id, so a reference field joins directly.
list(db.query("SELECT p.name FROM projects p JOIN users u ON u.id = p.owner WHERE u.id = ?", "team8x"))
# [{"p.name": "Docs"}]

# Several writes, one commit: the block commits on success and rolls back on an exception.
with db.begin() as tx:
    tx.execute("UPDATE users SET age = age + 1 WHERE id = ?", "team8x")   # None
    tx.insert("events", {"kind": "birthday", "user": "team8x"})           # "01a1cbc3-7cb6-7000-ae30-ffcec85178e3"

db.get("users:team8x")
# {"age": 32, "city": "M-001", "name": "M00001"}

db.close()
```

## Choosing ids per collection

```python
db.execute("CREATE COLLECTION invoices ID INTEGER START 100;")   # 100, 101, 102 ...
db.execute("CREATE COLLECTION zones ID STRING;")             # ids you supply, never generated
db.insert("invoices", {"total": 10})       # 100  (an int: the id column is an int too)
db.get("invoices:100")                     # {"total": 10}
db.put("zones:z1", {"name": "Zone-F"}) # None
list(db.query("SELECT id, collection FROM zones"))
# [{"id": "z1", "collection": "zones"}]
```

Collections you never declare are created by their first write with UUID ids. INTEGER ids
count up to 2^53 - 1 (9007199254740991); generating one past that raises `DB_ERR_LIMIT`
(`collection invoices: id counter exhausted`). Details and the rules for explicit ids are in
[record-ids.md](../../record-ids.md).

## Next

- [API reference](api.md) for every method.
- [Transactions](transactions.md) before writing anything concurrent.
- [Examples](examples.md) for whole programs.
