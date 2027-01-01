# Python best practices

**edbe 0.1.11 (Alpha)**

## Serve a tenant's notes

Authenticate the caller in the application and derive the principal from the verified
identity. Bind the search value separately. The grant still filters the second tenant's
row even when the search term matches both.

```python
from edbe import Database

def titles(db, principal, topic):
    with db.begin("read") as tx:
        tx.set_label("reader")
        tx.set_principal(principal)
        return [r["title"] for r in tx.query(
            "SELECT title FROM notes WHERE topic = ? ORDER BY title", topic)]

with Database(":memory:") as db:
    db.put("users:a02", {"name": "A02"})
    db.put("users:j1", {"name": "J1"})
    db.put("notes:a", {"owner": "a02", "topic": "travel", "title": "P-001"})
    db.put("notes:b", {"owner": "j1", "topic": "travel", "title": "R-01"})
    db.execute("GRANT SELECT ON notes TO reader WHERE owner = @principal.id")
    assert titles(db, "users:a02", "travel") == ["P-001"]
    assert titles(db, "users:j1", "travel") == ["R-01"]
```

## Requests and imports

- Keep the handle open across requests and the [policy](../../permissions.md) on the
  transaction. Changing the shared handle's identity can affect another request.
  Grant management belongs in trusted setup code.
- Iterate `query` while its transaction is open. If a client reads slowly, fetch a bounded
  page and finish the transaction before sending the response.
- For imports prepare the statement once. Use `execute_many` for a count or `executemany`
  to collect returned rows. Put dependent changes inside one `with db.begin()` block.
  Let exceptions escape the block for rollback.
- In an asyncio service use `await db.aquery(...)` for a bounded result or `async for`
  with `db.aiterate(...)` for a stream. Use `tx.interrupt()` to target a single
  transaction if a synchronous request is cancelled.

[Installation](README.md) · [API reference](api.md) · [All guides](../../README.md)
