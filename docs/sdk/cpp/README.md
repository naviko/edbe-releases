# C++ SDK

**edbe 0.1.9 (Alpha)**

[Best practices · Search a catalogue without materializing every row](best-practices.md)

`edbe.hpp` is one header over the [C API](../../c-api.md): `edbe::Database`, `Transaction`,
`Statement`, `Reader` and `Row` (C++17, no other dependency). It comes with the engine in the
archive for your platform, `edbe-0.1.9-<platform>.tar.gz`, where `<platform>` is
`linux_amd64`, `linux_arm64`, `darwin_amd64` or `darwin_arm64`: `edbe.hpp`, `edbe.h` and the
static library `libedbe.a`. Nothing of edbe is compiled but the header.

## Install

Unpack the archive and compile your program with its folder on the include path and the
library on the link line. On Linux:

```sh
tar xzf edbe-0.1.9-linux_amd64.tar.gz
g++ -std=c++17 -Iedbe-0.1.9-linux_amd64 app.cpp edbe-0.1.9-linux_amd64/libedbe.a -lm -ldl -pthread -o app
```

```cpp
#include "edbe.hpp"
```

## Open a database

```cpp
edbe::Database db("app.edbe");                    // a file, created if missing
edbe::Database mem;                               // ":memory:": lives only in this process
edbe::Database fast("app.edbe", DB_MODE_FAST);    // DB_MODE_DEFAULT, DB_MODE_DURABLE or DB_MODE_FAST
```

The modes are described in [storage and durability](../../storage.md#durability-modes). A
`Database` may be used by several threads at once and is closed when it is destroyed. A call
that fails throws `edbe::Error`: its `code` is the status and `what()` the status name and
the message. A database that cannot be opened throws from the constructor.

## A first program

Every comment shows the complete value the call returns, a row as the JSON of one object.
Generated UUIDs differ on every run.

```cpp
#include "edbe.hpp"

int main() {
    edbe::Database db("app.edbe");

    // Explicit ids: the address collection:id, created or replaced.
    db.put("users:m00001", R"({"name":"M00001","city":"M-001","age":31})");   // (void)

    // Generated ids: an ID INTEGER collection counts up, any other gets a UUIDv7. A statement
    // returns the new id as a row, insert() as text.
    db.execute("CREATE COLLECTION projects ID INTEGER;");                           // (void)
    db.query("INSERT INTO projects (name, owner) VALUES ('Docs', 'm00001')");      // [ {"id":1} ]
    db.insert("projects", R"({"name":"Site","owner":"m00001"})");                 // "2"

    // A statement with parameters is prepared once and run with its values, ? in order.
    edbe::Statement by_city = db.prepare("SELECT name, age FROM users WHERE city = ?");
    by_city.all("M-001");                                    // [ {"name":"M00001","age":31} ]
    by_city.all<std::tuple<std::string, int>>("M-001");      // [ ("M00001", 31) ]
    by_city.all("O-01");                                     // [ ]

    // get takes the address and returns the record with its id; std::nullopt when absent.
    db.get("projects:1");     // {"id":1,"name":"Docs","owner":"m00001"}
    db.get("projects:9");     // std::nullopt

    // Lookups on id take the bare id, so a field that holds one joins directly.
    db.query("SELECT p.name FROM projects p JOIN users u ON u.id = p.owner WHERE u.id = 'm00001' ORDER BY p.id");
    // [ {"p.name":"Docs"}, {"p.name":"Site"} ]

    // Several writes, one commit. A transaction destroyed without commit() is rolled back,
    // so an exception leaves nothing behind.
    edbe::Transaction tx = db.begin();
    tx.query("UPDATE users SET age = age + 1 WHERE id = 'm00001'");     // [ {"affected":1} ]
    tx.insert("events", R"({"kind":"birthday","user":"m00001"})");     // "01a1d6d0-2324-7000-8951-cba4f8261913"
    tx.commit();                                                        // (void)

    db.get("users:m00001");   // {"id":"m00001","age":32,"city":"M-001","name":"M00001"}
}   // db is destroyed here, which closes it
```

## Rows

`query`, `all` and `get` return `edbe::Row`s: the values of a row by column name or position,
each as the type the record holds, read from the engine's own row with no JSON in between.
`query<T>` returns each row as a tuple of its columns or as one value, `query(sql, fn)` as a
struct of yours, and a `Reader` reads a large result one row at a time. They are described,
with the rules of `get<T>`, in [the C++ header](../../c-api.md#the-c-header).

## Errors

```cpp
try { db.query("SELECT FROM"); }
catch (const edbe::Error& e) {
    e.code;      // DB_ERR_SYNTAX (-4)
    e.what();    // "DB_ERR_SYNTAX: unexpected keyword"
}
```

The status codes are those of the [C API](../../c-api.md).

## Next

- [API reference](api.md): every call, with batches, labels and principals, statistics and
  maintenance.
- [Permissions](../../permissions.md) for what a label and a principal are.
- [Backups and maintenance](../../operations.md) for when to compact and checkpoint.
