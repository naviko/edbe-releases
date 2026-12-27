# Elixir API reference

**edbe 0.1.10 (Alpha)**

Everything is in the module `Edbe`. A function that takes `conn` takes a database handle, and
is then one transaction of its own, or a transaction of
[`Edbe.transaction`](#transactions), and then runs inside it.

The examples run in order on one database:

```elixir
{:ok, db} = Edbe.open("world.edbe", mode: :fast)
```

## Documents

| Elixir | Stored as |
| --- | --- |
| a map | an object; keys are binaries or atoms going in, binaries coming out |
| a list | an array |
| a binary | text (UTF-8) |
| an integer (64 bits, signed or unsigned), a float | a number; a whole float comes back as an integer |
| `true`, `false`, `nil` | `true`, `false`, `null` |
| another atom | its name, as text |
| `{:binary, bytes}` | the record is those bytes, whatever they spell; read back as `{:binary, bytes}` |

A struct, a tuple, a pid, an integer past 64 bits, text that is not UTF-8 and a value nested
more than 128 deep are refused with `:invalid_arg`. `{:binary, bytes}` is a whole record, not a
field of a document.

## Errors

A refused call returns `{:error, %Edbe.Error{code: code, message: text, position: n}}`;
`position` is the byte offset of a syntax error in its statement, else `nil`. `Edbe.Error` is
an exception, so it can be raised.

| `code` | Meaning |
| --- | --- |
| `:not_found` | no such record, collection or index |
| `:exists` | the record or name is there already |
| `:invalid_arg` | a value the engine does not take, or a closed database |
| `:syntax` | the statement does not parse |
| `:schema`, `:no_index` | the statement does not fit the collections and indexes there are |
| `:constraint` | a declared field rule or reference refused the document |
| `:denied` | the transaction's label lacks the privilege |
| `:busy` | the file is locked by another OS process, a transaction is still open at `close`, or a write through the database inside its own write transaction |
| `:read_only` | a write in a read transaction or on a read-only database |
| `:tx_state` | the transaction has ended, or a failed write left it only a rollback |
| `:limit`, `:no_memory` | a document, query or transaction past its bound |
| `:conflict`, `:interrupted`, `:io`, `:corrupt`, `:version`, `:internal` | as in the [C API](../../c-api.md) |

A collection name that is no name (letters, digits and `_`), an id that is neither a non-empty
binary nor an integer, and a field name that is no path raise `ArgumentError`.

## Handles

### Edbe.open(path \\ ":memory:", options \\ [])

```elixir
Edbe.open("world.edbe", mode: :fast)     # {:ok, db}
Edbe.open()                              # {:ok, db}   in memory
Edbe.open("/tmp/edbe_none/x.edbe")
# {:error, %Edbe.Error{code: :io, message: "cannot create /tmp/edbe_none/x.edbe: No such file or directory", position: nil}}
```

| Option | Default | |
| --- | --- | --- |
| `:mode` | `:default` | `:default` one fsync per commit; `:durable` the drive's barrier per commit; `:fast` the write-ahead log, no sync per commit; `:custom` `:durability` and `:wal` as given |
| `:durability` | | `:full`, `:fsync`, `:relaxed` or `:none` (`mode: :custom`) |
| `:wal` | | `true` or `false` (`mode: :custom`) |
| `:read_only` | `false` | |
| `:create` | `true` | create the file when it is not there |
| `:exclusive` | `false` | refuse other OS processes |
| `:busy_timeout` | `0` | milliseconds to wait for another OS process's write before `:busy` |
| `:page_size` | 4096 | of a new file |
| `:max_document_bytes`, `:max_query_memory`, `:max_tx_memory`, `:max_traversal_depth`, `:max_snapshots` | the engine's | bounds |
| `:wal_checkpoint_bytes` | 16 MB | log length that triggers a checkpoint |
| `:encryption_key` | none | a binary: the key `encrypt()`, `decrypt()` and `ENCRYPTED` fields use ([encryption](../../encryption.md)) |
| `:journal`, `:replica` | `false` | the commit journal, for replication |

### Edbe.close(db)

At the end of the examples:

```elixir
Edbe.close(db)     # :ok
Edbe.close(db)     # :ok   closed already
Edbe.get(db, "people", 123)
# {:error, %Edbe.Error{code: :invalid_arg, message: "the database is closed", position: nil}}
```

Refused with `:busy` while a transaction of the handle is open.

## Records by id

### Edbe.put(conn, collection, id, document)

Stores the record, replacing the one there. The collection is made by its first record.

```elixir
Edbe.put(db, "people", 123, %{"name" => "A01", "gold" => 10, "stats" => %{"hp" => 7}})   # :ok
Edbe.put(db, "saves", "slot1", {:binary, <<1, 2, 3>>})                                  # :ok
Edbe.put(db, "people", 9, %{"born" => ~D[2026-01-01]})
# {:error, %Edbe.Error{code: :invalid_arg, message: "the document holds a term edbe does not store", position: nil}}
```

### Edbe.get(conn, collection, id)

```elixir
Edbe.get(db, "people", 123)      # {:ok, %{"gold" => 10, "name" => "A01", "stats" => %{"hp" => 7}}}
Edbe.get(db, "saves", "slot1")   # {:ok, {:binary, <<1, 2, 3>>}}
Edbe.get(db, "people", 999)
# {:error, %Edbe.Error{code: :not_found, message: "no record people:999", position: nil}}
```

### Edbe.insert(conn, collection, document)

Stores a new record under an id the engine makes and returns the id: a UUID, or the next
number in a collection declared `ID INTEGER`.

```elixir
Edbe.insert(db, "people", %{"name" => "B2", "gold" => 3})   # {:ok, "01a298ca-bf89-7000-b9ed-2b06ad11b01f"}
Edbe.script(db, "CREATE COLLECTION invoices ID INTEGER; CREATE INDEX people_gold ON people (gold);")   # :ok
Edbe.insert(db, "invoices", %{"total" => 10})               # {:ok, 1}
```

### Edbe.update(conn, collection, id, fields)

Sets fields of a record and leaves its others as they are. `fields` is a map or a keyword
list; a field is a name or a path.

```elixir
Edbe.update(db, "people", 123, %{"gold" => 15, "stats.hp" => 9})   # :ok
Edbe.get(db, "people", 123)      # {:ok, %{"gold" => 15, "name" => "A01", "stats" => %{"hp" => 9}}}
Edbe.update(db, "people", 999, gold: 1)
# {:error, %Edbe.Error{code: :not_found, message: "no record people:999", position: nil}}
```

### Edbe.delete(conn, collection, id)

```elixir
Edbe.put(db, "people", 3, %{"name" => "F01"})   # :ok
Edbe.delete(db, "people", 3)                    # :ok
Edbe.delete(db, "people", 3)
# {:error, %Edbe.Error{code: :not_found, message: "no record people:3", position: nil}}
```

### Edbe.put_many(conn, collection, records)

Stores several records in one call and one transaction: all of them or none. `records` is a
list of `{id, document}` or a map.

```elixir
Edbe.put_many(db, "people", [{1, %{"name" => "D2"}}, {2, %{"name" => "E1"}}])   # :ok
```

### Edbe.get_many(conn, collection, ids)

Reads several records in one call, on one snapshot: a document per id in the order asked,
`nil` for a record that is not there.

```elixir
Edbe.get_many(db, "people", [1, 999, 2])   # {:ok, [%{"name" => "D2"}, nil, %{"name" => "E1"}]}
```

## Statements

### Parameters

Each `?` of a statement takes the parameter at its place.

| Elixir | Bound as |
| --- | --- |
| an integer, a float | a number |
| a binary | text |
| `true`, `false`, `nil` | `true`, `false`, `NULL` |
| a map, a list | a document |
| `{:binary, bytes}` | bytes |
| another atom | its name, as text |

An id is typed by its collection: bind a number for a record of an `ID INTEGER` collection and
text for a record of any other.

### Edbe.query(conn, sql, params \\ [])

Runs one statement and returns its rows, each a map from column name to value.

```elixir
Edbe.query(db, "SELECT name, gold FROM people WHERE gold >= ? ORDER BY name", [10])
# {:ok, [%{"gold" => 15, "name" => "A01"}]}
Edbe.query(db, "UPDATE people SET gold = gold - ? WHERE id = ? AND gold >= ?", [5, "123", 5])
# {:ok, [%{"affected" => 1}]}
Edbe.query(db, "SELECT name FROM people WHERE")
# {:error, %Edbe.Error{code: :syntax, message: "expected expression", position: 29}}
```

`UPDATE` and `DELETE FROM` return one row, `%{"affected" => n}`: the number of records they
changed. `PUT` and `INSERT` return `%{"id" => id}`. A statement with nothing to say returns
`[]`.

A handle keeps the statements of the 16 `SELECT` texts it ran last, so a `SELECT` on a handle
is planned the first time its text is run and not again. Write what changes from call to call
as a parameter, not into the text: `WHERE id = ?` with `[7]` is one text, `WHERE id = 7` and
`WHERE id = 8` are two.

### Edbe.query_named(conn, sql, params)

Bind a map of atom or string keys to named parameters. Omit the `:` in each key.

```elixir
Edbe.query_named(db, "SELECT name FROM people WHERE gold >= :min", %{min: 10})
# {:ok, [%{"name" => "A01"}]}
```

### Edbe.execute(conn, sql, params \\ [])

Runs one statement for what it changes and returns the number of records it wrote: what an
`UPDATE` or `DELETE FROM` changed, else the number of rows the statement returned (1 for a
`PUT` or `INSERT`, 0 for a statement such as `CREATE COLLECTION`).

```elixir
Edbe.execute(db, "UPDATE people SET gold = gold - ? WHERE id = ? AND gold >= ?", [5, "123", 5])       # {:ok, 1}
Edbe.execute(db, "UPDATE people SET gold = gold - ? WHERE id = ? AND gold >= ?", [500, "123", 500])   # {:ok, 0}
Edbe.execute(db, "PUT people:7 ?", [%{"name" => "C1", "gold" => 1}])                                  # {:ok, 1}
Edbe.execute(db, "CREATE COLLECTION strict (name TEXT NOT NULL)")                                     # {:ok, 0}
Edbe.execute(db, "DELETE FROM people WHERE gold < ?", [2])                                            # {:ok, 1}
```

### Edbe.execute_many(conn, sql, rows)

Pass one list per run, each with the same number of parameters. The batch runs
in one transaction and returns the total affected count. Use `query_many/3`
when you need the generated IDs or other result rows.

A run that fails ends the batch. On a handle nothing of the batch is kept. In a transaction
the runs before it stay in the transaction, as after a loop of `execute/3`: roll it back to
keep none of them.

```elixir
rows = for i <- 0..999, do: [i, if(rem(i, 3) == 0, do: "click", else: "view")]
Edbe.execute_many(db, "INSERT INTO events (n, kind) VALUES (?, ?)", rows)
# {:ok, 1000}
Edbe.execute_many(db, "INSERT INTO strict (name) VALUES (?)", [["A01"], [nil], ["C1"]])
# {:error, %Edbe.Error{code: :constraint, message: "constraint: strict.name must not be null", position: 0}}
Edbe.query(db, "SELECT count(*) AS n FROM strict")
# {:ok, [%{"n" => 0}]}
```

### Edbe.query_many(conn, sql, params_lists)

Runs one statement once for each list of parameters, in one call and one transaction, and
returns the rows of every run in order. A parameter here is a number, a binary, `true`,
`false`, `nil`, a map or a list. A run that fails ends the batch as it ends one of
`execute_many/3`.

```elixir
Edbe.query_many(db, "INSERT INTO invoices (doc) VALUES (?)", [[%{"total" => 20}], [%{"total" => 30}]])
# {:ok, [%{"id" => 2}, %{"id" => 3}]}
```

### Edbe.script(conn, sql)

Runs any number of statements separated by `;`, without parameters, as one transaction.

```elixir
Edbe.script(db, """
CREATE COLLECTION notes;
PUT notes:1 {"owner":"users:a01","text":"a"};
PUT notes:2 {"owner":"users:b2","text":"b"};
GRANT SELECT ON notes TO app WHERE owner = @principal;
""")
# :ok
```

### Edbe.batch(conn, operations)

Runs a list of operations in one call and one transaction: all of them or none. Each gives one
result, in order.

| Operation | Result |
| --- | --- |
| `{:put, collection, id, document}` | `:ok` |
| `{:get, collection, id}` | the document, or `nil` |
| `{:delete, collection, id}` | `true`, or `false` when the record was not there |
| `{:query, sql, params}` | its rows |

```elixir
Edbe.batch(db, [
  {:put, "people", 3, %{"name" => "F01"}},
  {:get, "people", 3},
  {:delete, "people", 4},
  {:query, "SELECT count(*) AS n FROM people", []}
])
# {:ok, [:ok, %{"name" => "F01"}, false, [%{"n" => 5}]]}

Edbe.batch(db, [{:put, "people", 5, %{}}, {:query, "NOT A STATEMENT"}])
# {:error, %Edbe.Error{code: :syntax, message: "operation 1: unknown statement", position: 0}}
```

The operation that fails ends the batch, nothing of the batch stands, and its number (from 0)
leads the message.

A declared rule refuses a write with `:constraint`:

```elixir
Edbe.put(db, "strict", 1, %{"other" => 1})
# {:error, %Edbe.Error{code: :constraint, message: "constraint: strict.name must not be null", position: nil}}
```

## Transactions

### Edbe.transaction(db, fun, options \\ [])

Runs `fun` with a transaction and commits when it returns: `{:ok, what fun returned}`.
Everything done through the transaction is one change, seen by nobody until the commit;
reads through it see one snapshot, and its own writes.

```elixir
Edbe.transaction(db, fn tx ->
  {:ok, person} = Edbe.get(tx, "people", 123)
  :ok = Edbe.put(tx, "people", 123, %{person | "gold" => person["gold"] + 5})
  person["gold"] + 5
end)
# {:ok, 10}
```

The transaction is rolled back when `fun` raises, throws or exits, which then goes on to the
caller, or calls `Edbe.rollback/2`.

| Option | Default | |
| --- | --- | --- |
| `:mode` | `:write` | `:read`: a snapshot that waits for nobody and holds nobody back; a write in it is refused with `:read_only` |
| `:label`, `:principal` | the system | the [label and principal](../../permissions.md) the transaction's statements run as |

```elixir
Edbe.transaction(db, fn tx ->
  {:ok, [%{"n" => n}]} = Edbe.query(tx, "SELECT count(*) AS n FROM people")
  {:ok, [%{"gold" => gold}]} = Edbe.query(tx, "SELECT sum(gold) AS gold FROM people")
  {n, gold}
end, mode: :read)
# {:ok, {5, 13}}   both numbers from one moment

Edbe.transaction(db, fn tx -> Edbe.query(tx, "SELECT text FROM notes") end,
  mode: :read, label: "app", principal: "users:a01")
# {:ok, {:ok, [%{"text" => "a"}]}}   the rows the policy lets users:a01 see
```

One write transaction runs at a time on a handle; the others wait in line. A write through
the database itself from inside `fun` would wait for this transaction and is refused:

```elixir
Edbe.transaction(db, fn _tx -> Edbe.put(db, "people", 9, %{}) end)
# {:ok, {:error, %Edbe.Error{code: :busy, message: "this process holds the write transaction of this database: write through the transaction, not the database", position: nil}}}
```

### Edbe.rollback(tx, reason)

Rolls the transaction back from inside its function; `Edbe.transaction` returns
`{:error, reason}`.

```elixir
Edbe.transaction(db, fn tx ->
  {:ok, person} = Edbe.get(tx, "people", 123)
  if person["gold"] < 100, do: Edbe.rollback(tx, :too_poor)
  :ok = Edbe.update(tx, "people", 123, gold: person["gold"] - 100)
end)
# {:error, :too_poor}
```

## Commit notifications and replication

`Edbe.set_commit_hook(db, self(), deleted_docs: true)` sends
`{:edbe_commit, txid, changes}` to the given process on commit. Pass `nil` instead
of the PID to unsubscribe. `Edbe.set_payload(tx, bytes)` attaches a binary to a commit.

Open the primary with `journal: true, exclusive: true`. Seed a replica and
apply entries in order.

```elixir
{:ok, seed} = Edbe.snapshot_copy(primary, path)
{:ok, replica} = Edbe.open(path, replica: true)
{:ok, bytes} = Edbe.journal_read(primary, seed)
for entry <- Edbe.split_journal(bytes) do
  {:ok, id} = Edbe.journal_apply(replica, entry)
  id
end
```

Continue reading from the last applied ID until the result is empty.
`Edbe.journal_info(db)` returns metadata including `:page_size`. Pass that size
to `Edbe.journal_entry_payload(entry, page_size)` and
`Edbe.journal_entry_changes(entry, page_size)`. Use `Edbe.journal_set_term(db, term)`
to set the term and `Edbe.journal_truncate(db, id)` to remove entries through that ID.

## Maintenance

`Edbe.stats_reset(db)` resets counters and `Edbe.index_seeks(db, name)` returns
`{:ok, count}` for one index. Call `Edbe.interrupt(db)` or `Edbe.interrupt(tx)`
from a different process to interrupt a running operation.

```elixir
Edbe.checkpoint(db)     # :ok   the write-ahead log written into the file (mode: :fast)
Edbe.analyze(db)        # :ok   the planner's statistics refreshed, vector indexes trained
Edbe.compact(db, "/tmp/world_copy.edbe")   # :ok   a compact copy in a new file
Edbe.stats(db)
# {:ok, %{active_readers: 0, collection_scans: 4, file_bytes: 12288, index_seeks: 2, oldest_snapshot_tx: 0,
#         page_reads: 117, page_writes: 38, pages_free: 0, pages_reclaimed: 0, queries: 24,
#         query_ns_total: 1313779, tx_commits: 22, tx_ns_total: 3236896, tx_rollbacks: 4}}
Edbe.check(db)
# {:ok, %{"depth" => 1, "entries" => 32, "index_entries" => 5, "leaves" => 1, "overflow_values" => 0,
#         "pages" => 1, "problems" => []}}
Edbe.version()          # version string of the loaded engine
Edbe.abi_version()      # {1, 13}
```

`Edbe.check/1` reads the whole file: `{:ok, report}` when nothing is wrong, `{:corrupt, report}`
with what is in `"problems"` otherwise.
