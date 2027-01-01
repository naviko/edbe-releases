# Elixir best practices

**edbe 0.1.11 (Alpha)**

## Reserve inventory without overselling

Read and update through the same write transaction. A second reservation sees the
committed stock. A failed reservation returns a domain error to the caller.

```elixir
{:ok, db} = Edbe.open()
try do
  :ok = Edbe.put(db, "stock", "torch", %{"left" => 3})
  reserve = fn qty when is_integer(qty) and qty > 0 ->
    Edbe.transaction(db, fn tx ->
      {:ok, item} = Edbe.get(tx, "stock", "torch")
      if item["left"] < qty, do: Edbe.rollback(tx, :sold_out)
      remaining = item["left"] - qty
      :ok = Edbe.update(tx, "stock", "torch", left: remaining)
      remaining
    end)
  end

  {:ok, 1} = reserve.(2)
  {:error, :sold_out} = reserve.(2)
  {:ok, %{"left" => 1}} = Edbe.get(db, "stock", "torch")
after
  :ok = Edbe.close(db)
end
```

## OTP applications

- Give the handle a supervised owner. Let request processes call the handle directly.
  Shut down those processes before closing it. Keep a transaction in its callback.
- A normal callback return commits, including `{:error, reason}`. Use `Edbe.rollback/2`
  for expected failures. A failed pattern match raises and rolls back. Publish a
  notification only after `Edbe.transaction` returns `{:ok, value}`.
- For a consistent report use `mode: :read`. Set `label:` and `principal:` in the
  same options for a [restricted view](../../permissions.md). Use string keys
  for document fields coming from users to avoid creating atoms.
- For an import use `Edbe.put_many/3` to replace whole records by id,
  `Edbe.execute_many/3` for the affected count, or `Edbe.query_many/3` for rows
  such as generated ids.

[Installation](README.md) · [API reference](api.md) · [All guides](../../README.md)
