# Command line

**edbe 0.1.10 (Alpha)**

The `edbe` command opens a database file and runs statements against it. Use it for scripts,
migrations, inspection and backups. Download the native archive for your platform from
[edbe 0.1.10](https://github.com/naviko/edbe-releases/releases/tag/v0.1.10).
Put the extracted `edbe` executable on your `PATH` or run it as `./edbe` from its directory.

## Run statements

```sh
edbe app.edbe 'PUT users:m00001 {"name":"M00001","city":"M-001"};'
# {"id":"m00001"}

edbe app.edbe 'SELECT name FROM users WHERE city = '"'"'M-001'"'"';'
# {"name":"M00001"}
```

Each argument after the file is a script of one or more statements. The rows of the script's
last row-producing statement are printed as one JSON object per line. Several arguments run as
separate scripts, in order:

```sh
edbe app.edbe "CREATE COLLECTION invoices ID INTEGER;" "INSERT INTO invoices (doc) VALUES ({\"total\":10});"
# {"id":1}
```

Without statements, the CLI reads one script from standard input, which suits files:

```sh
edbe app.edbe < schema.sql
edbe :memory: < tutorial.sql            # a throwaway in-memory database
```

A failing script prints `error: <status>: <message>` on standard error. A syntax error is
followed by `(at byte <offset>)`, the place of the error; another error by
`(statement at byte <offset>)`, the start of the failing statement, when it is not the
script's first.
The status is the `DB_ERR_` name in the engine's spelling: `Syntax`, `Not_Found`, `Denied`,
`Read_Only` for `DB_ERR_READONLY`, `No_Memory` for `DB_ERR_NOMEM`. The remaining scripts
still run, and the command exits with status 1:

```sh
edbe :memory: 'SELECT FROM;'
# error: Syntax: unexpected keyword (at byte 7)
edbe :memory: 'PUT a:1 {"x":1}; DELETE a:9;'
# error: Not_Found: no record a:9 (statement at byte 17)
```

A file that cannot be opened prints `error: <status>: <reason>` (for example
`error: IO: cannot create /x/y.edbe: No such file or directory`) and exits with status 1.

## Maintenance

| Command | Effect |
| --- | --- |
| `edbe app.edbe --check` | check the database and print the report; exit status 1 when problems are found |
| `edbe app.edbe --compact OUT` | write a compacted, consistent copy to `OUT` (works while other processes use the file) |
| `edbe app.edbe --checkpoint` | `fast` mode: move recent commits into the main file, so it can be copied alone |

These options must come right after the file. See [backups and maintenance](operations.md).

## Version and help

```sh
edbe --version
```

```
edbe 0.1.10 (ABI 1.13)
```

The engine version and the version of its C API. `edbe --help` (or `-h`) prints the usage line.
A first argument that starts with `-` is always an option: a database file whose name starts
with `-` is given as `./-name`.

## Durability mode

`EDBE_MODE` (`default`, `durable` or `fast`) selects the
[durability mode](storage.md#durability-modes) for the command:

```sh
EDBE_MODE=fast edbe events.edbe < import.sql
```

## Encryption key

`EDBE_KEY` is the key that `encrypt()`, `decrypt()` and `ENCRYPTED` fields work with
([encryption](encryption.md)), as text. Without it, encrypted values are shown as they are
stored and `--check`, `--compact` and backups work as always.

```sh
EDBE_KEY="$(cat app.key)" edbe app.edbe "SELECT name, token FROM profiles WHERE id = '1';"
```

```
{"name":"A02","token":"demo-key-01"}
```

## Exit status

| Status | Meaning |
| --- | --- |
| 0 | success, `--version` and `--help` included |
| 1 | a statement failed, the database could not be opened, or `--check` found problems |
| 2 | no database file given, an unknown option, or an option with the wrong arguments; the usage line is printed |
