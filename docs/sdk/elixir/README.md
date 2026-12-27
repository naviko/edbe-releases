# Elixir SDK

**edbe 0.1.9 (Alpha)**

The `edbe` package is edbe for Elixir and Erlang: the engine, compiled, inside one NIF library,
and one module, `Edbe`. Nothing is compiled on install but the package's own Elixir, and the
package has no dependencies.

| Page | Contents |
| --- | --- |
| this page | install, open a database, a first program, processes and schedulers |
| [API reference](api.md) | every function of `Edbe`, options, documents, parameters, errors |

The query language itself is documented in [query-language.md](../../query-language.md) and
generated ids in [record-ids.md](../../record-ids.md).

Every example in these pages shows the complete value a call returns. Generated UUIDs differ
on every run.

## Install

[Download `edbe-elixir-0.1.9-<platform>.tar.gz`](https://github.com/naviko/edbe-releases/releases/tag/v0.1.9) for the system the application runs on
(`linux_amd64`, `linux_arm64`, `darwin_amd64`, `darwin_arm64`), unpack it into the project and
name the folder in `mix.exs`:

```elixir
defp deps do
  [{:edbe, path: "vendor/edbe-elixir-0.1.9-linux_amd64"}]
end
```

Requirements: Elixir 1.12+ on Erlang/OTP 22 or later, 64-bit Linux (glibc) or macOS. The one
compiled library loads on every OTP release from 22 on: it asks for the NIF version of OTP 22.

## Open a database

```elixir
{:ok, db} = Edbe.open("world.edbe")                  # a file, created if missing
{:ok, mem} = Edbe.open()                             # in memory, gone with the handle
{:ok, fast} = Edbe.open("world.edbe", mode: :fast)   # no sync per commit
:ok = Edbe.close(db)
```

The modes are described in [storage and durability](../../storage.md#durability-modes), the
other options under [`Edbe.open`](api.md#handles). A database is one
file plus companion files next to it (`world.edbe.lock`, and `world.edbe.wal` in `:fast` mode).
Open a file once and share the handle: keep it in a `:persistent_term`, an ETS table or the
state of the processes that use it. A handle nobody refers to any more is closed.

## A first program

```elixir
{:ok, db} = Edbe.open("world.edbe", mode: :fast)

# A record is a document under an id in a collection.
Edbe.put(db, "people", 123, %{"name" => "Ada", "gold" => 10, "stats" => %{"hp" => 7}})
# :ok
Edbe.get(db, "people", 123)
# {:ok, %{"gold" => 10, "name" => "Ada", "stats" => %{"hp" => 7}}}
Edbe.get(db, "people", 999)
# {:error, %Edbe.Error{code: :not_found, message: "no record people:999", position: nil}}

# Generated ids: a UUID, or the next number in a collection declared ID INTEGER.
Edbe.insert(db, "people", %{"name" => "Bo", "gold" => 3})
# {:ok, "01a298ca-bf89-7000-b9ed-2b06ad11b01f"}

# Some fields of a record, the others left as they are.
Edbe.update(db, "people", 123, %{"gold" => 15, "stats.hp" => 9})
# :ok

# Statements; each ? takes the parameter at its place.
Edbe.query(db, "SELECT name, gold FROM people WHERE gold >= ? ORDER BY name", [10])
# {:ok, [%{"gold" => 15, "name" => "Ada"}]}

# A conditional write says whether it happened: the number of records it changed.
Edbe.execute(db, "UPDATE people SET gold = gold - ? WHERE id = ? AND gold >= ?", [5, "123", 5])
# {:ok, 1}
Edbe.execute(db, "UPDATE people SET gold = gold - ? WHERE id = ? AND gold >= ?", [500, "123", 500])
# {:ok, 0}

# Several steps as one change.
Edbe.transaction(db, fn tx ->
  {:ok, person} = Edbe.get(tx, "people", 123)
  :ok = Edbe.put(tx, "people", 123, %{person | "gold" => person["gold"] + 5})
  person["gold"] + 5
end)
# {:ok, 15}

# Bytes, as they are: a saved game, an Erlang term.
Edbe.put(db, "saves", "world", {:binary, :erlang.term_to_binary(%{tick: 42})})
# :ok
{:ok, {:binary, bytes}} = Edbe.get(db, "saves", "world")
:erlang.binary_to_term(bytes)
# %{tick: 42}

Edbe.close(db)
# :ok
```

An id in a statement is typed by its collection: a number in an `ID INTEGER` collection, text
in any other (`people` above was made by its first `put`, so its ids are text and the statement
names the record `"123"`). `put`, `get`, `update` and `delete` name a record either way.

## Processes and schedulers

- Queries and commits run on dirty I/O schedulers. Another process can interrupt a query
  even when all dirty I/O schedulers are busy.
- The way to a dirty scheduler and back costs a call about 2 µs while the scheduler thread the
  process left stays awake for it. With the VM's scheduler pollset (on by default) one idle
  scheduler sleeps on file descriptors instead, and a process that happens to run on it pays
  about 15 µs more for each statement until it moves: a transaction of ten inserts then takes
  240 µs, not 65, for a third to a half of the time. `+IOs false` turns the pollset off and with it these slow
  stretches (`ERL_FLAGS="+IOs false"`, `elixir --erl "+IOs false"`, or the release's
  `vm.args`); the VM then makes more system calls for sockets that are read often, which is
  what the pollset is there to save. Measured on OTP 25. Whatever the setting, one
  `execute_many/3` or `batch/2` is one call: ten inserts take 26 µs that way.
- A handle is shared by any number of processes. Reads run at the same time as each other and
  as the writer, each on its own snapshot of the data: a reader never waits for a writer and
  never sees half of a change.
- One write runs at a time on a handle. The others wait in line as ordinary processes waiting
  for a message, holding no scheduler thread. A writer that dies, waiting or writing, gives
  its place up.
- A transaction belongs to the process that began it. It may be handed to another process;
  calls on it run one at a time.
- A write through the database from inside its own write transaction would wait for itself,
  and is refused with `:busy`. Write through the transaction.
- A transaction nobody refers to any more is rolled back, and a handle closed, when it is
  garbage collected. `Edbe.close/1` is refused while a transaction of the handle is open.

## Batch operations

Run one statement with several parameter lists in a single transaction.
Use [`Edbe.execute_many/3`](api.md#edbeexecute_manyconn-sql-rows) for the affected
count or [`Edbe.query_many/3`](api.md#edbequery_manyconn-sql-params_lists) for
result rows and generated IDs.

For records by ID, use [`Edbe.put_many/3`](api.md#edbeput_manyconn-collection-records)
or [`Edbe.get_many/3`](api.md#edbeget_manyconn-collection-ids). Use
[`Edbe.batch/2`](api.md#edbebatchconn-operations) to combine different operations.
