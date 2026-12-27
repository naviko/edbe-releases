# Go best practices

**edbe 0.1.10 (Alpha)**

## Store scores and load a typed leaderboard

Use a count-only batch for writes and project just the fields the endpoint returns.
The query aliases match the JSON tags, so the same struct can be sent in an HTTP response.

```go
package main

import (
    "fmt"
    "log"

    edbe "github.com/naviko/edbe-releases/go"
)

type Score struct {
    Player string `json:"player"`
    Points int64  `json:"points"`
}

func run() error {
    db, err := edbe.Open(":memory:")
    if err != nil { return err }
    defer db.Close()
    if err := db.Execute("CREATE COLLECTION scores ID INTEGER"); err != nil { return err }
    add, err := db.Prepare("INSERT INTO scores (player, points) VALUES (?, ?)")
    if err != nil { return err }
    defer add.Close()
    n, err := add.ExecMany([][]any{{"A01", 8}, {"J1", 5}, {"A01", 4}})
    if err != nil { return fmt.Errorf("save scores: %w", err) }
    board, err := edbe.QueryAs[Score](db,
        "SELECT player, sum(points) AS points FROM scores GROUP BY player ORDER BY points DESC LIMIT 10")
    if err != nil { return err }
    fmt.Println(n, board) // 3 [{A01 12} {J1 5}]
    return nil
}

func main() {
    if err := run(); err != nil { log.Fatal(err) }
}
```

## Service design

- Share the `*edbe.DB`. Keep each transaction and its statements in the goroutine
  handling that unit of work. For a read under a [policy](../../permissions.md),
  call `db.BeginAs(false, label, principal)` with the authenticated identity.
- Use `QueryAs[T]` with a known shape, `Query` for dynamic fields and `QueryJSON` to
  pass a JSON array straight to an HTTP response. Bind values through `?`.
- `ExecMany` on a database statement is one transaction. For several dependent
  statements begin a write transaction, defer rollback for early returns, use only
  its methods, and check `Commit()` before acknowledging the request.
- Let edbe coordinate writers so durable commits can share a flush. For a cancelled
  request, interrupt only its transaction. Check [error statuses](api.md) through
  wrapped errors before deciding whether the entire operation is safe to retry.

[Installation](README.md) · [API reference](api.md) · [All guides](../../README.md)
