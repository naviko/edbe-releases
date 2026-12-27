# C++ best practices

**edbe 0.1.10 (Alpha)**

## Search a catalogue without materializing every row

Build a text index during setup. Prepare the search once, bind the search term and
read the ranked titles while the cursor is valid.

```cpp
#include "edbe.hpp"
#include <iostream>
#include <string_view>

int main() try {
    edbe::Database db;
    db.put("books:a", R"({"title":"Bridge design"})");
    db.put("books:b", R"({"title":"River maps"})");
    db.execute("CREATE TEXT INDEX book_titles ON books(title)");
    auto search = db.prepare(
        "SELECT title FROM books WHERE match(title, ?) ORDER BY rank() DESC LIMIT 10");
    auto hits = search.reader("bridge");
    while (hits.next())
        std::cout << hits.get<std::string_view>(0) << '\n'; // Bridge design
} catch (const edbe::Error& e) {
    std::cerr << e.what() << '\n';
    return 1;
}
```

## Object lifetimes

- Declare the database first, then a transaction if needed, then the statement
  and reader. Reverse destruction closes them in dependency order. Close a reader
  before reusing its statement or committing the transaction.
- Consume `std::string_view` before the next step. Use `get<std::string>` to retain
  a title and `get<std::optional<int>>` for a nullable number. Use `row()` to
  retain a full row, or `query<T>` for a bounded list.
- Bind user values with a prepared statement. A bound [text search](../../search.md)
  still recognizes search operators. Choose a trigram index for misspellings or
  a vector index for an embedding search.
- Inspect `edbe::Error::code` to distinguish constraint failures from transient
  contention. Let exceptions leave the transaction scope to roll back unfinished work.

[Installation](README.md) · [API reference](api.md) · [All guides](../../README.md)
