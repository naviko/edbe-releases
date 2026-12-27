# Encryption

**edbe 0.1.9 (Alpha)**

edbe encrypts values, not the file: the fields you choose are stored encrypted, and everything
else stays readable and indexed as always. The key is given once, when the database is
opened. It is never written to the file, its log or its journal, and no statement holds it.

## The key

Every SDK takes the key as an option of the open call:

```js
const db = new Database("app.edbe", { encryptionKey: key });       // Node and Bun: a Buffer, a Uint8Array or a string
```

```python
db = edbe.Database("app.edbe", encryption_key=key)                  # bytes or str
```

```csharp
using var db = new Database("app.edbe", new Options { EncryptionKey = key });   // byte[]
```

From C it is `DB_Options.encryption_key` and `encryption_key_len`; the `edbe` command reads the
`EDBE_KEY` environment variable.

The key is any bytes, at most 4096. Use 32 random bytes from your secret store: edbe does
nothing to make a short password slow to guess. There is one key per open database, and no
call that changes it: to move to a new key, open the database with the old one, read the
values, and write them into a database opened with the new one.

## ENCRYPTED fields

A field declared `ENCRYPTED` holds text. A write encrypts it, a read gives the text back, and
statements are written as for any other field:

```sql
CREATE COLLECTION patients (name TEXT NOT NULL, ssn ENCRYPTED NOT NULL, notes ENCRYPTED, age INTEGER);

INSERT INTO patients (id, name, ssn, age) VALUES ('1', 'Ana', '123-45-6789', 41);
-- {"id":"1"}
PUT patients:2 {"name":"Morgan","ssn":"987-65-4321","notes":"allergic to penicillin","age":36};
-- {"id":"2"}

SELECT * FROM patients WHERE ssn = '987-65-4321';
-- {"id":"2","age":36,"name":"Morgan","notes":"allergic to penicillin","ssn":"987-65-4321"}

SELECT name, ssn FROM patients ORDER BY ssn;
-- {"name":"Ana","ssn":"123-45-6789"}
-- {"name":"Morgan","ssn":"987-65-4321"}
```

What follows from the text being stored encrypted:

- **No index.** The same text is stored as a different value every time, so an `ENCRYPTED`
  field cannot be in an index, cannot be `UNIQUE` and takes no `CHECK`. `CREATE INDEX` on
  one is refused.
- **Comparing reads every record.** `WHERE ssn = ...`, `ORDER BY ssn` and `GROUP BY ssn` work,
  by decrypting each record they pass. Find the records through another field's index where
  you can (`WHERE clinic = ? AND ssn = ?`).
- **Reading costs about a microsecond a record.** A scan of 100,000 records with an encrypted
  field took 100 ms where the same records without one took 7 ms; a record read by its id
  costs the same either way. A write costs about a microsecond more.
- **Other fields are not affected**, and neither are collections without an encrypted field.

An existing field becomes encrypted with `ALTER COLLECTION c ADD FIELD f ENCRYPTED`: every
record's value is encrypted in that one transaction. It is refused while the field is in an
index; drop the index first.

## encrypt() and decrypt()

For anything that is not a declared text field: a number, an object, an array, or a field of
a collection with no declarations. `encrypt(x)` gives the encrypted text of any value, and
`decrypt(x)` gives back the value with its type.

```sql
PUT visits:1 {"patient":"1","reason":"checkup","result":{"bp":[120,80],"ok":true}};
-- {"id":"1"}
UPDATE visits SET result = encrypt(result), reason = encrypt(reason);
-- {"affected":1}

SELECT reason FROM visits;
-- {"reason":"enc:v1:MnMgKcOCl359HHwaWbSZBQEAAAAAAAAAS1HOi33bmHRaCrRCjXv0xn+FgeSPsx2RmQ=="}

SELECT decrypt(reason) AS reason, decrypt(result) AS result FROM visits;
-- {"reason":"checkup","result":{"bp":[120,80],"ok":true}}

SELECT id FROM visits WHERE decrypt(reason) = 'checkup';
-- {"id":"1"}
```

- `encrypt(NULL)` is `NULL`.
- `encrypt` of a value that is already encrypted returns it unchanged, so running the same
  `UPDATE` twice does nothing the second time.
- `decrypt` of a value that is not encrypted returns it unchanged, so a column that holds
  both kinds while you convert it reads whole.
- With these functions nothing encrypts for you: a write that leaves `encrypt` out stores the
  value as it is.

## Without the key, and with the wrong one

| The database is opened | What happens |
| --- | --- |
| without a key | Everything that is not encrypted reads and writes as always. An encrypted value reads as its stored text (`"enc:v1:..."`). `encrypt`, `decrypt` of an encrypted value, and writing text to an `ENCRYPTED` field are refused with `DB_ERR_INVALID_ARG`. Backups, `check`, `compact` and replication need no key. |
| with another key | An encrypted value is refused with `DB_ERR_DENIED`, in `decrypt` and in any statement that reads a record holding one in an `ENCRYPTED` field, whichever fields it asks for; it is never returned as something else. Other collections read as always. |

```sql
-- opened without the key
SELECT name, ssn FROM patients WHERE id = '1';
-- {"name":"Ana","ssn":"enc:v1:1g/M6TPuIty9rYvZsKwUhAAAAAAAAAAAlx2kPIU9bsUKwwrNrSUswmESWNryldgxwiQiRYM="}
PUT patients:3 {"name":"X","ssn":"1"};
-- DB_ERR_INVALID_ARG: patients.ssn is ENCRYPTED and the database was opened without an encryption key

-- opened with another key
SELECT ssn FROM patients;
-- DB_ERR_DENIED: patients.ssn was not encrypted with the key this database was opened with, or was changed since
```

Text that begins with `enc:v1:` and was not encrypted with the database's key is refused when
it is written to an `ENCRYPTED` field or given to `encrypt` (`DB_ERR_DENIED`).

## What it protects

- **Protected:** the encrypted values in the database file, the write-ahead log, the journal,
  backups, replicas and the change set a commit hook receives. Someone who has the file and
  not the key reads none of them, and a value that was changed in the file is refused.
- **Not protected:** everything that is not encrypted, including the other fields of the same
  record, record ids, collection and field names, and the length of an encrypted value. The
  process that holds the key sees plain values, as does anyone who can run statements on its
  handle.
- **Values encrypted later:** a value that was stored as plain text and encrypted afterwards
  (`UPDATE ... SET f = encrypt(f)`, or `ALTER COLLECTION ... ADD FIELD f ENCRYPTED`) leaves its
  old plain copy in pages the file no longer uses until they are written again. `compact`
  writes a new file without them. The same holds for a log or journal written before.

The cipher is XChaCha20-Poly1305 under a key derived from yours with HKDF-SHA256.
