# C best practices

**edbe 0.1.11 (Alpha)**

## Import numeric samples in one call

Prepare once and pass a row-major array of native values. Each row has a device
number and a reading. The call returns a count. Keep the underlying integers
alive through the call and report cleanup errors if the operation succeeded.

```c
#include "edbe.h"
#include <inttypes.h>
#include <stdio.h>

int main(void) {
    DB *db = NULL;
    DB_Stmt *stmt = NULL;
    int64_t data[] = {7, 42, 8, 39};
    DB_Value values[4];
    for (int i = 0; i < 4; ++i)
        values[i] = (DB_Value){&data[i], sizeof data[i], DB_TYPE_INT64};

    uint64_t count = 0;
    DB_Status s = db_open(":memory:", NULL, &db);
    if (s == DB_OK)
        s = db_execute(db, "CREATE COLLECTION samples ID INTEGER");
    if (s == DB_OK)
        s = db_prepare(db, "INSERT INTO samples (device, reading) VALUES (?, ?)", &stmt);
    if (s == DB_OK)
        s = db_stmt_run_values(stmt, values, 2, 2, &count);
    if (stmt) {
        DB_Status end = db_stmt_finalize(stmt);
        if (s == DB_OK) s = end;
    }
    if (db) {
        DB_Status end = db_close(db);
        if (s == DB_OK) s = end;
    }
    if (s != DB_OK) {
        fprintf(stderr, "%s\n", db_status_str(s));
        return 1;
    }
    printf("%" PRIu64 " samples\n", count); /* 2 samples */
    return 0;
}
```

## Native integration

Unpack the [native archive](https://github.com/naviko/edbe-releases/releases) for your
platform. Build beside `edbe.h` and `libedbe.a` with `cc -std=c11 app.c libedbe.a -pthread -lm -o app`.
On Linux add `-ldl`.

- Use `db_stmt_run_many` for returned rows. For a multi-step import start a write
  transaction and use `db_tx_prepare`. On a step error finalize the statement and
  roll back. Check the commit status before acknowledging success.
- For typed reads handle `DB_ROW` and `DB_DONE` explicitly. Call `db_column` while
  on the row. Read text by byte length. Use `db_value_copy` and `db_value_free`
  if the value must survive the next step.
- Free each `DB_Result` and finalize statements before closing their owner. Keep
  async callback context alive until completion and finish jobs before closing.
  A retry after `DB_ERR_BUSY` should address the outstanding work first.

[C API and ownership rules](../../c-api.md) · [All guides](../../README.md)
