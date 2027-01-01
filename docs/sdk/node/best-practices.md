# Node.js and Bun best practices

**edbe 0.1.11 (Alpha)**

## Ingest a batch and stream a report

A worker receives a batch of meter readings. Store them together and compute the total
in the same transaction. The subsequent export uses a fresh snapshot and can see later commits.

```js
const { Database } = require("edbe");

async function main() {
  const db = new Database(":memory:");
  try {
    await db.executeAsync("CREATE COLLECTION readings ID INTEGER");
    const total = await db.transactionAsync(async tx => {
      await tx.executeMany("INSERT INTO readings (meter, wh) VALUES (?, ?)",
                           [["east", 7], ["west", 4], ["east", 2]]);
      const rows = await tx.query("SELECT sum(wh) AS total FROM readings WHERE meter = ?", ["east"]);
      return rows[0].total;
    });
    console.log(total); // 9
    for await (const row of db.iterate("SELECT wh FROM readings WHERE meter = ? ORDER BY id", ["east"])) {
      console.log(row.wh); // 7, then 2
    }
  } finally {
    await db.closeAsync();
  }
}

main().catch(err => { console.error(err); process.exitCode = 1; });
```

## Request handling

- Open one handle at startup. Finish outstanding requests before `closeAsync()`. For per-user
  access, set the label and principal on the request's transaction. See [permissions](../../permissions.md).
- Await each transaction operation in order. Throw to roll back. Fetch remote data before
  entering the callback so a slow network never holds the writer. Use `transaction` only
  with synchronous callbacks.
- Use `queryAsync` for a bounded page and `iterate` for an export. Break the loop on
  disconnect to release the cursor. For expensive queries pass the request's `AbortSignal`
  in the options. Check [runtime differences](api.md) before relying on worker execution in Bun.
- Use a prepared statement's `runMany` when you need generated ids. For counts alone
  `executeMany` avoids building a result array.

[Installation](README.md) · [API reference](api.md) · [All guides](../../README.md)
