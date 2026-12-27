# Application files and game saves

**edbe 0.1.10 (Alpha)**

Use EDBE as the format for a game save, drawing, project or recording. You
choose the extension and a format name. A single file holds SQL records,
binary streams attached to those records, and named versions of the whole
document. One program opens it at a time.

The [Python SDK](sdk/python/README.md) provides `edbe.File`. The [C API](#from-c)
provides the underlying file, transaction, stream and version operations.
The other SDKs do not expose this API yet.

## Save and reload a game

This complete example creates a new file. Run it in a directory where
`slot7.sav` does not already exist. The game stores the level and score as
queryable fields and the explored map as bytes.

```python
from edbe import File

with File.create("slot7.sav", "example.quest", version=1) as game:
    game.records.put("players", "lhkj324f", {"level": 4, "score": 900})
    with game.streams.open("players", "lhkj324f", "explored") as explored:
        explored.write(0, bytes([1, 0, 0, 1]))
    game.save()

with File.open("slot7.sav", "example.quest", version=1) as game:
    player = game.records.get("players", "lhkj324f")
    assert player["score"] == 900
    with game.streams.open("players", "lhkj324f", "explored") as explored:
        assert explored.read() == bytes([1, 0, 0, 1])

    game.versions.create("checkpoint")
    game.records.execute("UPDATE players SET level = 5 WHERE id = ?", "lhkj324f")
    game.save()
    game.versions.set_default("checkpoint")

with File.open("slot7.sav", "example.quest", version=1) as game:
    assert game.records.get("players", "lhkj324f")["level"] == 5
    game.versions.switch("main")
    assert game.records.get("players", "lhkj324f")["level"] == 4
```

- `game.records.get("players", "lhkj324f")` takes the collection and id separately.
  The ordinary database API uses `db.get("players:lhkj324f")`.
- Call `save()` at a point where the records and bytes describe the same state.
  A save commits both atomically. Closing discards pending edits. Stream data
  may already occupy disk space before the save.
- Use `version=1` for the application's **format version**. A named **saved
  version** such as `checkpoint` lets you resume or inspect a different state
  in that same format. Creating a version saves pending edits and opens the
  new version. To resume editing a frozen state, create a new version from it.
- Select [durability](storage.md#durability-modes) when creating and opening the
  file. On macOS, use `mode="durable"` when a save must survive power loss.
  Both default and durable mode support streams and versions.

## Create, open, save

```python
from edbe import File, FormatError

f = File.create("drawing.sketch", "example.sketch", version=2)   # refuses a path that exists; overwrite=True replaces it
f.records.execute("CREATE COLLECTION layers")                 # None
f.records.put("layers", "bg", {"name": "Background", "opacity": 1.0})   # None
f.unsaved                                                     # True
f.save()                                                      # None
f.unsaved                                                     # False
f.close()                                                     # None; unsaved changes are dropped
```

```python
f = File.open("drawing.sketch", "example.sketch", version=2)
f.records.get("layers", "bg")        # {'name': 'Background', 'opacity': 1}
f.discard()                          # None: back to the last save
f.save_as("copy.sketch")             # None: a compacted copy of the saved file; refused with unsaved changes
f.check()                            # {'pages': 1, 'leaves': 1, 'entries': 4, 'depth': 1, 'overflow_values': 0, 'index_entries': 0, 'problems': []}
f.close()
```

`File` is a context manager (`with File.open(...) as f:`); leaving the block closes the file.

A file is open once at a time: a second open, in this process or another, raises `EdbeError`
(`DB_ERR_BUSY`). EDBE locks the file directly. Compaction uses temporary space in its directory. `File.create` on
a path that is there raises `EdbeError` (`DB_ERR_EXISTS`). `File.create` and `File.open`
take `page_size=` and `encryption_key=` (see [Encryption](encryption.md)).

A file that lost more than a third of its size to deleted or rewritten content (and at least
1 MiB) is rewritten without the unused space when it is closed. Nothing else in the API
needs tending.

## The format's name and version

The second argument is your format's name, the third its version, a whole number that you
raise when the layout of your records or streams changes. Both are stored in the file.

```python
try:
    File.open("drawing.sketch", "other.format")
except FormatError as e:
    assert e.found_format == "example.sketch" and e.found_version == 2

def upgrade(file, from_version):     # called once, before open returns, when the file is older
    if from_version < 3:
        file.records.execute("UPDATE layers SET blend = 'normal'")

f = File.open("drawing.sketch", "example.sketch", version=3, migrate=upgrade)
f.format_version                     # 3: the file is saved as version 3 once upgrade returns
```

A writable file version older than `version` opened without `migrate`, and a file newer than `version`, raise
`FormatError`. A frozen older version stays readable in its original format.

## Records

`file.records` is the whole query language ([reference](query-language.md)) on the document.

```python
f.records.execute("INSERT INTO layers (id, name, opacity) VALUES (?, ?, ?)", "ink", "Ink", 0.8)   # {'id': 'ink'}
f.records.query("SELECT id, name FROM layers WHERE opacity < ? ORDER BY id", 1)    # [{'id': 'ink', 'name': 'Ink'}]
f.records.execute("UPDATE layers SET opacity = 0.5 WHERE id = 'ink'")              # {'affected': 1}
f.records.get("layers", "ink")       # {'name': 'Ink', 'opacity': 0.5}; None when there is no such record
f.records.put("layers", "ink", {"name": "Ink", "opacity": 0.5})    # None
f.records.delete("layers", "ink")    # None; raises EdbeError (DB_ERR_NOT_FOUND) when there is none
```

`query` returns a list of rows, each a `dict`. `execute` returns what the statement gives:
`None`, one row as a `dict`, or a list of rows when there are several.

## Streams

A stream belongs to a record: it is named by the record's collection and id, and by a name
of its own when the record has several. Deleting the record deletes its streams.

```python
pixels = bytes([16]) * 4096
more = b" " * 100
buffer = bytearray(8)
px = f.streams.open("layers", "bg", "pixels")   # a Stream; one never written is empty
px.write(0, pixels)                  # 4096: the count written; the stream grows to hold it
px.append(more)                      # 4096: the offset the bytes were written at
px.size                              # 4196
px.read(4090, 10)                    # b'\x10\x10\x10\x10\x10\x10    ': up to 10 bytes from 4090
px.read()                            # all of it
px.readinto(0, buffer)               # 8: the count read into a bytearray or a numpy array
px.insert(0, b"HEAD")                # None: what was there moves up; no byte moves in the file
px.remove(0, 4)                      # None: what came after moves down
px.truncate(4196)                    # None: shorter, or longer with zeros that take no space
px.reserve(1 << 20)                  # None: room to grow to 1 MiB in one piece of the file
px.close()                           # None

f.streams.list("layers", "bg")       # [{'name': 'pixels', 'size': 4196}]
f.streams.delete("layers", "bg", "pixels")
f.save()
```

`data` is `bytes`, a `bytearray`, a `memoryview` or anything with the buffer protocol (a
numpy array), written without a copy in Python.

**No copy.** `px.map(offset)` is a read-only `memoryview` of the file's own mapping from
`offset`, as far as the bytes lie together in the file (a stream written in one go, or
appended to, lies together). Hand it to numpy or a decoder as it is. Release the views before
`close()`.

**A file object.** `px.as_file()` is a Python file object (`read`, `write`, `seek`, `tell`,
`truncate`) for a library that takes one: `PIL.Image.open(px.as_file())`,
`zipfile.ZipFile(px.as_file())`. For many writes of a few bytes each, wrap it as you would
any raw file: `io.BufferedWriter(px.as_file())`, and `flush()` it before `save()`.

**Threads.** Any number of threads may read one stream or different streams at the same
time, and write at the same time: `write` of 64 KB or more copies its bytes beside the other
threads. Everything else (records, saves, versions) is done by one thread at a time, and the
file sees to that itself: no lock is needed in the application. Threads pay off when they
have work of their own on each piece (compressing, encoding, hashing): the copy into one
file is done by the system one write at a time, for a plain file as well.

**What a write costs.** Bytes that were saved are never written over: a write into them goes
to a new place in the file and the save switches to it, which is what makes a save atomic.
Bytes written since the last save are written over where they are. The file reuses the
places of bytes no save needs any more.

## Versions

A version is a saved state of the whole document, with a name. A new version shares
everything with the one it was made from and stores changed data separately.

```python
f.versions.list()
# [{'number': 1, 'name': 'main', 'parent': 0, 'created': 0, 'default': True, 'frozen': False, 'current': True}]
f.versions.create("draft")           # 2: the file as it is now, unsaved changes included, saved as a new version; work goes on in it
f.records.put("layers", "bg", {"name": "Sky", "opacity": 1.0})
f.save()
f.versions.changes("main", "draft")
# [{'collection': 'layers', 'id': 'bg', 'change': 'changed'}]      ('added', 'removed' or 'changed'; a stream's entry also has 'stream': its name)
f.versions.changes("main")           # against the file as it is now, unsaved changes included
f.versions.current
# {'number': 2, 'name': 'draft', 'parent': 1, 'created': 1798349275964, 'default': False, 'frozen': False, 'current': True}
f.versions.switch("main")            # None: the file is now the version 'main'
f.versions.set_default("draft")      # None: the version File.open opens
f.versions.rename("draft", "final")  # None
f.versions.switch("final")
f.versions.delete("main")            # None: what only that version held is free; not the open one, not the default
```

A version is named by its name or its number. A version that others were made from is
frozen: it is read, and no longer written. `switch`, `set_default`, `rename` and `delete`
are refused while there are unsaved changes, and are saved at once.

## What it does not do

- Stream bytes are not checksummed and not encrypted by the file (records are checksummed;
  [encrypted fields](encryption.md) are for records). Encrypt or compress the bytes yourself
  before writing them where that is wanted.
- A file with streams or versions is opened by one process, in default or durable mode; it
  has no label permissions on streams and is not replicated through the commit journal.
- For many small reads, batch them or use `map()` to reduce calls across the Python boundary.

## From C

This C function stores a player and a map in one transaction on a new file.
The application supplies the path and the bytes. The transaction closes its
stream on commit or rollback.

```c
#include "edbe.h"

DB_Status save_slot(const char *path, DB_Slice map) {
    DB *db = NULL;
    DB_Tx *tx = NULL;
    DB_Stream *stream = NULL;
    const char key[] = "players:lhkj324f";
    const char doc[] = "{\"level\":4,\"score\":900}";
    DB_Slice address = {key, sizeof key - 1};
    DB_Status rc = db_open_file(path, NULL, 0, &db);
    if (rc != DB_OK) return rc;

    rc = db_begin(db, DB_TX_WRITE, &tx);
    if (rc == DB_OK) {
        rc = db_tx_put(tx, address, (DB_Slice){doc, sizeof doc - 1});
        if (rc == DB_OK)
            rc = db_stream_open(tx, address, (DB_Slice){"explored", 8}, &stream);
        if (rc == DB_OK) rc = db_stream_truncate(stream, 0);
        if (rc == DB_OK) rc = db_stream_write(stream, 0, map);
        if (rc == DB_OK) rc = db_commit(tx);
        else db_rollback(tx);
    }
    DB_Status closed = db_close(db);
    return rc == DB_OK ? closed : rc;
}
```

The Python `File` wrapper stores its format name and version in the record
`edbe_file:format`. The C example above uses only the native data operations.
To exchange files with Python, create the file with `File.create` first or
supply the same metadata from C. Reserve that record for format information.

See the [C API reference](c-api.md) for mapped reads, parallel writes, stream
editing, version management and file usage.
