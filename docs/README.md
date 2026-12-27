# edbe documentation

**edbe 0.1.10 (Alpha)**

edbe is an embedded database for applications: JSON documents, graph relationships, full-text
and vector search, schemas, permissions and transactions in one file, with no server to run.
Start with [Getting started](getting-started.md), then try the [SQL cookbook](query-cookbook.md).
All sample records, people, addresses and locations are fictional. The map examples
use a synthetic grid centered at zero latitude and longitude.

## Guides

| Page | What it covers |
| --- | --- |
| [Getting started](getting-started.md) | Install, open a database, the data model, first records from the CLI and from Node |
| [SQL query cookbook](query-cookbook.md) | 228 tested examples, from [auto-increment and unique constraints](query-cookbook.md#auto-increment-and-unique-constraints), key-value storage and graph basics to search, reports and encryption |
| [Field types and indexes](field-types.md) | Every declared field type, concrete predicates, index choices, ids and special representations |
| [Guide for AI assistants](llms.md) | The rules and patterns an AI coding assistant needs to write correct edbe code; also published as `llms.txt` and `llms-full.txt` on the website |
| [Schemas and constraints](schemas.md) | Typed fields, required fields, defaults, checks, unique values, strict collections; references between records: declaring and writing them, `ON DELETE` rules, cycles, querying through them without an index |
| [Relationships](relationships.md) | Joins on any field with or without an index, references and graph edges, and when to use each; traversals over several hops |
| [Search](search.md) | Full-text search with ranking, typo-tolerant similarity search, vector search over your embeddings |
| [Encryption](encryption.md) | Encrypted fields and the `encrypt()` / `decrypt()` functions under a key given when the database is opened; what is and is not protected |
| [Application files and game saves](files.md) | Save SQL records, binary streams and named versions together in one file with Python or C. |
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
| [Record ids](record-ids.md) | Explicit and generated ids, UUIDs, auto-incrementing integers and string keys, how ids compare, the `{"id"}` row every `PUT` and `INSERT` returns |
| [C API](c-api.md) | Every exported function of `edbe.h`, grouped by purpose, with the rules for buffers and handles |

## Language SDKs

| SDK | Pages |
| --- | --- |
| [Node and Bun](sdk/node/README.md) | [Best practices](sdk/node/best-practices.md), [API reference](sdk/node/api.md), [transactions](sdk/node/transactions.md), [errors](sdk/node/errors.md), [examples](sdk/node/examples.md) |
| [Python](sdk/python/README.md) | [Best practices](sdk/python/best-practices.md), [API reference](sdk/python/api.md), [transactions](sdk/python/transactions.md), [errors](sdk/python/errors.md), [examples](sdk/python/examples.md) |
| [.NET](sdk/dotnet/README.md) | [Best practices](sdk/dotnet/best-practices.md), [API reference](sdk/dotnet/api.md), [transactions](sdk/dotnet/transactions.md), [errors](sdk/dotnet/errors.md), [examples](sdk/dotnet/examples.md) |
| [Go](sdk/go/README.md) | [Best practices](sdk/go/best-practices.md), [API reference](sdk/go/api.md), [transactions](sdk/go/transactions.md), [errors](sdk/go/errors.md), [examples](sdk/go/examples.md) |
| [Rust](sdk/rust/README.md) | [Best practices](sdk/rust/best-practices.md), [API reference](sdk/rust/api.md), [transactions](sdk/rust/transactions.md), [errors](sdk/rust/errors.md), [examples](sdk/rust/examples.md) |
| [Odin](sdk/odin/README.md) | [Best practices](sdk/odin/best-practices.md), [API reference](sdk/odin/api.md), [transactions](sdk/odin/transactions.md), [errors](sdk/odin/errors.md), [examples](sdk/odin/examples.md) |
| [Elixir](sdk/elixir/README.md) | [Best practices](sdk/elixir/best-practices.md), [API reference](sdk/elixir/api.md) |
| [C](c-api.md) | [Best practices](sdk/c/best-practices.md), [API reference](c-api.md) |
| [C++](sdk/cpp/README.md) | [Best practices](sdk/cpp/best-practices.md), [API reference](sdk/cpp/api.md) |

The C++ binding is a header-only wrapper over the C API; the C API reference has its
ownership and error-handling rules, and [its last section](c-api.md#the-c-header) says how
rows reach a C++ program.

## Choose an API for the job

The query language is shared across SDKs. Bind application values through `?` and
choose a fixed statement for each allowed collection, field and sort order.
The SDK references above list the host calls available in each language.

| Application task | Where to start |
| --- | --- |
| Save a profile or create an order | [Record ids](record-ids.md) and [writes](query-language.md#table-style-statements). Use `PUT` to replace a document, `INSERT` to reject a duplicate and `UPDATE` to preserve other fields. |
| Load one item, a page or an export | [Key lookups](query-language.md#key-value-statements), [projections and subqueries](query-language.md#select) and [paging](performance.md). Keep a cursor only while consuming rows. |
| Build a report | [Aggregates](query-language.md#aggregates) collapse groups. [Window functions](query-language.md#window-functions) preserve individual rows. |
| Enforce invariants | [Constraints and references](schemas.md) protect every write. Use one [transaction](query-language.md#transactions) for changes that must succeed together. |
| Model a network or catalogue | [Joins, references and graph paths](relationships.md) connect records. [Full-text, trigram and vector indexes](search.md) support different search criteria. |
| Serve multiple users | [Permissions](permissions.md) scope rows and fields to a label and principal. [Encryption](encryption.md) protects selected stored values. |
| Handle large imports | Prepare once, bind batches and choose whether you need returned rows. Review [memory limits and durability](storage.md) and [index choices](performance.md). |
| Run a responsive service | [Worker jobs](c-api.md#asynchronous-jobs), [cancellation](operations.md#interrupt-a-long-query) and [statuses](c-api.md#statuses) cover background work, deadlines and failures. |
| Investigate a slow request | Check [plans and actual row counts](query-language.md#diagnostics), then [statistics and maintenance](operations.md#keep-queries-fast). |
| Operate a database | [Back up](operations.md#back-up), [check integrity](operations.md#check-integrity) and [compact](operations.md#reclaim-space) from an SDK or the [CLI](cli.md). |
| Invalidate a cache or maintain a replica | Use [commit hooks](c-api.md#change-sets) for live notifications. For replay after disconnection use [snapshots and the journal](operations.md#change-capture-and-replication). |

## Conventions

- A statement that "returns rows" yields them through `query`; `execute` runs the same
  statement and discards them.
- Examples show the complete value a call returns. When a value is unwrapped, that happens on
  its own line, so `db.query(...)` is always shown returning an array, never an element.
