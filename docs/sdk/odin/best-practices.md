# Odin best practices

**edbe 0.1.10 (Alpha)**

## Load the next scene from a graph

A route is an edge between scenes. Bind the starting address and fetch only the
fields the game needs. A typed result owns the strings used by its rows.

```odin
package main

import "core:fmt"
import edbe "edbe"

Scene :: struct {
    name: string,
    cost: int,
}

main :: proc() {
    db, st := edbe.open(":memory:")
    if st != .OK { fmt.println(st); return }
    defer edbe.close(db)

    st = edbe.execute(db, `
        PUT scenes:port {"name":"Port","cost":0};
        PUT scenes:hill {"name":"Hill","cost":4};
        LINK scenes:port ->route-> scenes:hill;
    `)
    if st != .OK { fmt.println(st, edbe.errmsg(db)); return }

    exits, status := edbe.query_as(db, Scene,
        "SELECT name, cost FROM ?->route ORDER BY cost", "scenes:port")
    if status != .OK { fmt.println(status, edbe.errmsg(db)); return }
    defer delete(exits)
    for scene in exits {
        fmt.println(scene.name, scene.cost) // Hill 4
    }
}
```

## Lifetimes and frame loops

- Match struct fields to projected names. `delete(exits)` frees both rows and text.
  Clone any names retained by the scene cache before deleting the slice. With a
  frame allocator, finish using the results before resetting it.
- For a large scan use `rows` and `rows_next`. Handle `.ROW`, `.DONE` and error
  statuses separately. Finalize the statement on early return as well.
- Use a [graph edge](../../relationships.md) for a route that can have several
  destinations. For a single required owner, use a [reference](../../schemas.md)
  with the desired deletion rule.
- Keep file handles open between frames. Group a save slot's related changes in one
  write transaction. Check the commit status before showing “Saved”.

[Installation](README.md) · [API reference](api.md) · [All guides](../../README.md)
