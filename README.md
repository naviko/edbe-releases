# edbe

**edbe 0.1.11 (Alpha)**

An embedded database for applications: documents, relationships, search and permissions in
one small library, with short syntax for each. Your application opens a file. There is no
server to run.

```sql
PUT users:a01 {"name":"A01","address":{"city":"O-01"}};
SELECT name FROM users WHERE address.city = 'O-01';
SELECT name FROM users:a01->follows DEPTH 3;
SELECT title FROM articles WHERE match(body, 'deploy') ORDER BY rank() DESC;
GRANT SELECT ON notes TO app WHERE owner = @principal.id;
```

## Documentation

[Getting started](docs/getting-started.md) · [SQL cookbook and everyday tasks](docs/query-cookbook.md) · [Field types and indexes](docs/field-types.md) · [Query language](docs/query-language.md) · [Application files and game saves](docs/files.md) · [All guides](docs/README.md) · [SDK best practices](docs/README.md#language-sdks) · [AI assistants](docs/llms.md)

**SDKs** · [Node.js and Bun](docs/sdk/node/README.md) · [Python](docs/sdk/python/README.md) · [C# / .NET](docs/sdk/dotnet/README.md) · [Go](docs/sdk/go/README.md) · [Elixir](docs/sdk/elixir/README.md) · [Rust](docs/sdk/rust/README.md) · [Odin](docs/sdk/odin/README.md) · [C](docs/c-api.md) · [C++](docs/sdk/cpp/README.md)

The SDKs and documentation follow the engine release stage. Versions `0.1.x` are Alpha,
`0.2.x` and later `0.x` releases are Beta, and `1.x` onward is Production.

## Why edbe

- **Embedded database.** Nothing to install, configure or keep running beside your app.
- **One database instead of several.** Documents, a graph, full-text and vector search, and
  access control, where you would otherwise combine a database, a search engine and
  application code.
- **Short queries.** Nested fields, arrays, relationships and search read as plain SQL, with
  no JSON functions, recursive queries or side tables.
- **Safe by default.** ACID transactions, snapshot reads, and a file that survives crashes
  and power loss.
- **Access rules in the database.** Row- and field-level permissions apply to every query,
  whoever wrote it.

## Features

- JSON documents and key-value records; nested fields, arrays, partial updates
- Queries: filters, joins, GROUP BY, subqueries, sorting and paging
- Optional schemas: types, NOT NULL, UNIQUE, CHECK, defaults
- References between records with ON DELETE rules
- Graph edges and traversals over many hops
- Full-text search with ranking, typo-tolerant matching, vector search
- Roles, field-level grants and row-level policies
- Many readers and one writer, across threads and processes; readers never wait
- Durability modes: default, durable, fast
- Online backups, compaction, integrity check, a commit journal for replicas
- A stable C API (`edbe.h`)

## Install

Download the file for your language and platform from the [releases](https://github.com/naviko/edbe-releases/releases).
`<platform>` is `darwin_arm64` (macOS Apple silicon), `darwin_amd64` (macOS Intel),
`linux_amd64` (Linux x64) or `linux_arm64` (Linux ARM64).

### Node.js / Bun

```sh
npm install edbe-node-0.1.11-<platform>.tar.gz
```

```js
const { Database } = require("edbe");
const db = new Database("app.edbe");
db.put("users:a01", { name: "A01", city: "O-01" });
db.query("SELECT name FROM users WHERE city = ?", ["O-01"]);   // [ { name: "A01" } ]
```

### Python

```sh
pip install edbe-python-0.1.11-<platform>.tar.gz
```

```python
from edbe import Database
db = Database("app.edbe")
db.put("users:a01", {"name": "A01", "city": "O-01"})
list(db.query("SELECT name FROM users WHERE city = ?", "O-01"))  # [{'name': 'A01'}]
```

### .NET

```sh
tar xzf edbe-dotnet-0.1.11-<platform>.tar.gz
dotnet add package Edbe --source edbe-dotnet-0.1.11-<platform>
```

```csharp
using Edbe;
using var db = new Database("app.edbe");
db.Put("users:a01", new { name = "A01", city = "O-01" });
db.Query("SELECT name FROM users WHERE city = ?", "O-01");      // [ { "name": "A01" } ]
```

### C / C++

```sh
tar xzf edbe-0.1.11-<platform>.tar.gz
c++ -std=c++17 app.cpp -Iedbe-0.1.11-<platform> edbe-0.1.11-<platform>/libedbe.a -pthread -o app
```

```cpp
#include "edbe.hpp"
#include <iostream>

int main() {
    edbe::Database db("app.edbe");
    db.put("users:a01", R"({"name":"A01","city":"O-01"})");
    auto rows = db.query("SELECT name FROM users WHERE city = 'O-01'");   // [ { "name": "A01" } ]
    std::cout << rows[0].get<std::string>("name") << "\n";                // A01
}
```

### Go

```sh
go get github.com/naviko/edbe-releases/go@v0.1.11
```

```go
import edbe "github.com/naviko/edbe-releases/go"

db, err := edbe.Open("app.edbe")
db.Put("users:a01", map[string]any{"name": "A01", "city": "O-01"})
db.Query("SELECT name FROM users WHERE city = ?", "O-01")   // [map[name:A01]]
```

With cgo the engine's static library is linked into the program; with `CGO_ENABLED=0` the
package loads its embedded shared library. Nothing is compiled from edbe's sources either way.

### Rust

```toml
[dependencies]
edbe = { git = "https://github.com/naviko/edbe-releases", tag = "v0.1.11" }
```

```rust
use edbe::Database;

let db = Database::open("app.edbe")?;
db.put("users:a01", r#"{"name":"A01","city":"O-01"}"#)?;
db.query("SELECT name FROM users WHERE city = ?", &["O-01".into()])?;   // [{"name":"A01"}]
```

### Odin

```sh
tar xzf edbe-odin-0.1.11-<platform>.tar.gz    # the package folder edbe/: put it beside your code
```

```odin
import edbe "edbe"

db, _ := edbe.open("app.edbe")
edbe.put(db, "users:a01", `{"name":"A01","city":"O-01"}`)
edbe.query(db, "SELECT name FROM users WHERE city = ?", "O-01")   // [{"name":"A01"}]
```

### Elixir / Erlang

```sh
tar xzf edbe-elixir-0.1.11-<platform>.tar.gz -C vendor    # a Mix project with the engine compiled (a NIF)
```

```elixir
# mix.exs: {:edbe, path: "vendor/edbe-elixir-0.1.11-<platform>"}
{:ok, db} = Edbe.open("app.edbe")
:ok = Edbe.put(db, "users", "a01", %{"name" => "A01", "city" => "O-01"})
Edbe.query(db, "SELECT name FROM users WHERE city = ?", ["O-01"])   # {:ok, [%{"name" => "A01"}]}
```

Erlang/OTP 22 or later. Every call runs on a dirty scheduler.

## License

Copyright (c) 2026 naviko. All rights reserved. edbe is closed source: it is distributed
compiled, under the [edbe License](LICENSE).
