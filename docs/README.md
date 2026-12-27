# edbe documentation

**edbe 0.1.9 (Alpha)**

edbe is an embedded database for applications: JSON documents, graph relationships, full-text
and vector search, schemas, permissions and transactions in one file, with no server to run.
Start with getting started, then read the guides for the features you need.

## Guides

| Page | What it covers |
| --- | --- |
| [Getting started](getting-started.md) | Install, open a database, the data model, first records from the CLI and from Node |
| [Guide for AI assistants](llms.md) | The rules and patterns an AI coding assistant needs to write correct edbe code; also published as `llms.txt` and `llms-full.txt` on the website |
| [Schemas and constraints](schemas.md) | Typed fields, required fields, defaults, checks, unique values, strict collections; references between records: declaring and writing them, `ON DELETE` rules, cycles, querying through them without an index |
| [Relationships](relationships.md) | Joins on any field with or without an index, references and graph edges, and when to use each; traversals over several hops |
| [Search](search.md) | Full-text search with ranking, typo-tolerant similarity search, vector search over your embeddings |
| [Encryption](encryption.md) | Encrypted fields and the `encrypt()` / `decrypt()` functions under a key given when the database is opened; what is and is not protected |
| [Permissions](permissions.md) | Roles, field-level access and row-level policies for multi-tenant and user-facing queries; policies that ask other collections with subqueries |
| [Storage, durability and concurrency](storage.md) | Database files, in-memory databases, durability modes, readers and writers, every limit and its error |
| [Performance](performance.md) | Batching, indexing, paging and query plans |
| [Backups and maintenance](operations.md) | Online backups, integrity checks, reclaiming space, keeping queries fast, change capture and replication |
| [Command line](cli.md) | The `edbe` command for scripts, inspection and maintenance |

## Reference

| Page | What it covers |
| --- | --- |
| [Query language](query-language.md) | Every statement, expression, operator and function, with what each returns: joins, subqueries (`IN`, `EXISTS`, a query as a value, reading the outer row), queries as sources (`FROM (SELECT ...)`, `JOIN (SELECT ...)`, `WITH`), limits and errors |
| [Data types](data-types.md) | JSON values, numbers and arithmetic, text, dates, nulls, arrays and objects |
| [Record ids](record-ids.md) | Explicit and generated ids, the UUID / INTEGER / STRING kinds, how ids compare, the `{"id"}` row every `PUT` and `INSERT` returns |
| [C API](c-api.md) | Every exported function of `edbe.h`, grouped by purpose, with the rules for buffers and handles |

## Language SDKs

| SDK | Pages |
| --- | --- |
| [Node and Bun](sdk/node/README.md) | [API reference](sdk/node/api.md), [transactions](sdk/node/transactions.md), [errors](sdk/node/errors.md), [examples](sdk/node/examples.md) |
| [Python](sdk/python/README.md) | [API reference](sdk/python/api.md), [transactions](sdk/python/transactions.md), [errors](sdk/python/errors.md), [examples](sdk/python/examples.md) |
| [.NET](sdk/dotnet/README.md) | [API reference](sdk/dotnet/api.md), [transactions](sdk/dotnet/transactions.md), [errors](sdk/dotnet/errors.md), [examples](sdk/dotnet/examples.md) |
| [Go](sdk/go/README.md) | [API reference](sdk/go/api.md), [transactions](sdk/go/transactions.md), [errors](sdk/go/errors.md), [examples](sdk/go/examples.md) |
| [Rust](sdk/rust/README.md) | [API reference](sdk/rust/api.md), [transactions](sdk/rust/transactions.md), [errors](sdk/rust/errors.md), [examples](sdk/rust/examples.md) |
| [Odin](sdk/odin/README.md) | [API reference](sdk/odin/api.md), [transactions](sdk/odin/transactions.md), [errors](sdk/odin/errors.md), [examples](sdk/odin/examples.md) |
| [Elixir](sdk/elixir/README.md) | [API reference](sdk/elixir/api.md) |
| [C](c-api.md) | [API reference](c-api.md) |
| [C++](sdk/cpp/README.md) | [API reference](sdk/cpp/api.md) |

The C++ binding is a header-only wrapper over the C API; the C API reference has its
ownership and error-handling rules, and [its last section](c-api.md#the-c-header) says how
rows reach a C++ program.

## Conventions

- A statement that "returns rows" yields them through `query`; `execute` runs the same
  statement and discards them.
- Examples show the complete value a call returns. When a value is unwrapped, that happens on
  its own line, so `db.query(...)` is always shown returning an array, never an element.
