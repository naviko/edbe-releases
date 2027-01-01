# Rust best practices

**edbe 0.1.11 (Alpha)**

## Aggregate a batch of sensor readings

Keep the parameter width beside the statement. Here every pair of values is one
sample. A typed tuple maps the projection by position.

```rust
use edbe::{Database, Value};

fn main() -> edbe::Result<()> {
    let db = Database::open(":memory:")?;
    db.execute("CREATE COLLECTION samples ID INTEGER", &[])?;
    let values = [
        Value::Text("pier"), Value::Int(12),
        Value::Text("yard"), Value::Int(8),
        Value::Text("pier"), Value::Int(17),
    ];
    let add = db.prepare("INSERT INTO samples (station, temp) VALUES (?, ?)")?;
    let count = add.execute_many(&values, 2)?;
    assert_eq!(count, 3);

    let peaks: Vec<(String, i64)> = db.query_as(
        "SELECT station, max(temp) AS peak FROM samples GROUP BY station ORDER BY station",
        &[],
    )?;
    assert_eq!(peaks, vec![("pier".into(), 17), ("yard".into(), 8)]);
    Ok(())
}
```

## Ownership and errors

- Keep the storage borrowed by `Value::Text` alive until the call returns. Use
  `Value::Json` for a document. Choose `run_many` if the application needs returned rows.
- Use `Statement::rows` for a long scan. Keep the statement in scope, handle each
  row error and drop the iterator before running the statement again. Use `Option<T>`
  for a nullable column and an owned `String` when a value must outlive the row.
- For related writes, prepare on the transaction, propagate failures with `?` and
  check `commit()`. An unfinished transaction rolls back on drop. For request
  cancellation, give the controller the transaction's `interrupter()` and call
  `interrupt()` on it.
- Choose a [durability mode](../../storage.md) for the application at open.
  A batch already amortizes the cost of committing its rows.

[Installation](README.md) · [API reference](api.md) · [All guides](../../README.md)
