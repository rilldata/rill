# `drivers/sqlite`

The SQLite driver serves two purposes:

- A data connector for reading SQLite files into an OLAP engine.
- The runtime's metastore, which implements the registry (`instances` table) and catalog (`catalogv2` and other tables) stores. Migrations live in `migrations/`.

The metastore is configured with these connector properties, set from the corresponding `RILL_RUNTIME_METASTORE_*` environment variables in `cli/cmd/runtime/start.go`:

| Property | Environment variable | Description |
| --- | --- | --- |
| `dsn` | `RILL_RUNTIME_METASTORE_URL` | SQLite connection string. |
| `id` | `RILL_RUNTIME_METASTORE_ID` | Globally unique ID; identifies the backup directory and is bound into the encryption keys. |
| `backups_enable` | `RILL_RUNTIME_METASTORE_BACKUPS_ENABLE` | Enables backups and restores. |
| `encryption_keyring` | `RILL_RUNTIME_METASTORE_ENCRYPTION_KEYRING` | JSON keyring for encrypting the columns that hold secrets. |

## Encrypted columns

If `encryption_keyring` is set, the columns that hold secrets are encrypted with AES-256-GCM in the database file itself, so a leaked file or backup doesn't expose them (see `encryptedColumns` in `encryption.go`):

- `instances.connectors`, `project_connectors`, `variables`, `project_variables` and `system_variables`, which hold connector configs (including the admin connector's deployment token) and variables.
- `catalogv2.data`, since resource specs can embed secrets inline (for example connector properties), and the unused legacy `catalog.object`.

The registry and catalog encrypt these values when writing them and decrypt them when reading them.
The first `Migrate` with a keyring encrypts the existing values. It vacuums the file first, and the connection has `secure_delete` on, so no plaintext is left behind in free space.
The `VACUUM` blocks startup until it finishes, and needs free disk of up to twice the file's size (a temporary copy in the temp directory, and the journal next to the file). The runtime logs the file's size before it starts.
A rotation doesn't vacuum, since `secure_delete` has been on since the first encryption.
The `metastore_encryption` table marks a database as encrypted, names its key and holds a value for checking the key.
`TestEncryptedColumnsClassified` fails when a migration adds a table or column without classifying it as encrypted or plaintext.

The encryption is per column because the SQLite driver (`modernc.org/sqlite`) can't encrypt whole files.
Whole-file encryption of just the uploaded `snapshot.db` wouldn't hide much more: the other tables are also exported to Parquet in the same bucket.

### Keyring

The keyring has the same format as the admin database's (`RILL_ADMIN_DATABASE_ENCRYPTION_KEYRING`): a JSON array of `{"key_id": "...", "key": "<base64-encoded 32 bytes>"}`.
Each key is derived further with the metastore ID, so a metastore file or backup only decrypts for the ID it belongs to.

- The first key encrypts. `Migrate` re-encrypts a metastore that is encrypted with another key of the keyring, so rotating a key means adding a new first key and keeping the old one until every runtime has restarted.
- `Migrate` fails if the metastore's key is not in the keyring, which also happens when the keyring is removed.
- A runtime version from before encryption can't read an encrypted metastore. Set the keyring only once a version with encryption is the oldest one a deployment could be rolled back to, not in the release that ships it.
- Migrations must not read or write the encrypted columns in SQL; a change to their values needs a Go step.
- A new encrypted column must be nullable with no default. A default would put plaintext values in the existing rows, which then fail to decrypt.
- The keyring protects the file, not the running process: it is in the runtime's environment, so anything that can read the process environment (or the Kubernetes Deployment that sets it) can read the keys.
- The keyring must not be stored in the data bucket, and its keys should be unique to each runtime, so that a compromised runtime can't decrypt other runtimes' backups. The Kubernetes provisioner derives such keyrings from `metastore_encryption_keyring` in its spec (see `KubernetesSpec`).

## Backups

Hosted runtimes back up their metastore to the shared data bucket once a day, under `shared/metastore/<metastore ID>/`. See `startBackups()` in `backups.go`. A backup contains:

- `snapshot.db`: a copy of the database file, used for restores. It is only uploaded if the metastore is encrypted, so its secrets are encrypted too. Without a keyring, the runtime logs an error at startup, since a restore would bring back an older snapshot.
- Parquet exports of selected tables for downstream analytics. `instances.parquet` omits the encrypted columns, and `catalog.parquet` omits connector properties and provision args. Other resource kinds can still hold inline secrets in `catalog.parquet` (for example model input properties).

## Restores

On startup, if the metastore is empty, `restoreBackupIfEmpty()` in `restore.go` downloads `snapshot.db` and moves it into place before the database is opened.
It fails startup if the snapshot is encrypted with a key that isn't in the keyring; setting `RILL_RUNTIME_METASTORE_BACKUPS_ENABLE=false` skips the restore (and disables backups).
Snapshots taken before the metastore was encrypted, or with an older key of the keyring, are restored as they are, and `Migrate` encrypts them with the first key.
