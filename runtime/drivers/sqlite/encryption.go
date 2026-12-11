package sqlite

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"go.uber.org/zap"
)

// encryptedColumn is a column whose values are encrypted when the metastore has an encryption keyring.
type encryptedColumn struct {
	table  string
	column string
}

var (
	encConnectors        = encryptedColumn{"instances", "connectors"}
	encProjectConnectors = encryptedColumn{"instances", "project_connectors"}
	encVariables         = encryptedColumn{"instances", "variables"}
	encProjectVariables  = encryptedColumn{"instances", "project_variables"}
	encSystemVariables   = encryptedColumn{"instances", "system_variables"}
	encCatalogData       = encryptedColumn{"catalogv2", "data"}
	encLegacyCatalog     = encryptedColumn{"catalog", "object"}
)

// encryptedColumns are the columns that hold secrets.
//
// The instances columns hold connector configs (including the admin connector's deployment token) and variables.
// They are all excluded from instances.parquet, so encrypting them doesn't affect the backup's Parquet exports.
// The catalog's resource data is encrypted as a whole, since resource specs can embed secrets inline (for example connector properties).
// The legacy catalog table is no longer used, but older metastores can still hold source definitions in it.
// TestEncryptedColumnsClassified fails for a column that is neither listed here nor in its list of plaintext columns.
//
// Migrations must not read or write these columns in SQL, since the values are opaque to SQLite once encrypted.
// A new encrypted column must be nullable with no default: a default would put plaintext values in the existing rows, which fail to decrypt.
var encryptedColumns = []encryptedColumn{
	encConnectors,
	encProjectConnectors,
	encVariables,
	encProjectVariables,
	encSystemVariables,
	encCatalogData,
	encLegacyCatalog,
}

// encryptionTable marks the metastore as encrypted: if it exists, every non-NULL value in the encryptedColumns is encrypted with the key it names.
// It also holds a value encrypted with that key, so a different secret under the same key ID is detected before anything is decrypted with it.
const encryptionTable = "metastore_encryption"

var (
	encKeyCheck       = encryptedColumn{encryptionTable, "key_check"}
	keyCheckPlaintext = []byte("rill metastore encryption")
)

// encryptionKey is an entry of the metastore's encryption keyring, which is a JSON array of them.
// It's the same format as the admin database's keyring (see ParseEncryptionKeyring in admin/database).
type encryptionKey struct {
	ID     string `json:"key_id"`
	Secret []byte `json:"key"`
}

// metastoreKey is a key of the keyring, derived for one metastore.
type metastoreKey struct {
	id   string
	aead cipher.AEAD
}

// parseKeyring parses a JSON encryption keyring and derives its keys for the metastore with the given ID.
// The first key encrypts, and the others are only used to decrypt a metastore until Migrate re-encrypts it with the first key.
// Deriving the keys from the metastore ID means a metastore file or backup only decrypts for the ID it belongs to.
func parseKeyring(keyringJSON, metastoreID string) ([]metastoreKey, error) {
	var entries []encryptionKey
	err := json.Unmarshal([]byte(keyringJSON), &entries)
	if err != nil {
		return nil, fmt.Errorf("failed to parse the metastore encryption keyring: %w", err)
	}
	if len(entries) == 0 {
		return nil, errors.New("the metastore encryption keyring is empty")
	}

	keyring := make([]metastoreKey, 0, len(entries))
	for _, e := range entries {
		if e.ID == "" {
			return nil, errors.New("every key in the metastore encryption keyring needs a key_id")
		}
		for _, k := range keyring {
			if k.id == e.ID {
				return nil, fmt.Errorf("the metastore encryption keyring has more than one key with key_id %q", e.ID)
			}
		}
		if len(e.Secret) != 32 {
			return nil, fmt.Errorf("key %q in the metastore encryption keyring must be a base64-encoded 32-byte key", e.ID)
		}
		derived, err := hkdf.Key(sha256.New, e.Secret, nil, "rill metastore "+metastoreID, 32)
		if err != nil {
			return nil, err
		}
		block, err := aes.NewCipher(derived)
		if err != nil {
			return nil, err
		}
		aead, err := cipher.NewGCMWithRandomNonce(block)
		if err != nil {
			return nil, err
		}
		keyring = append(keyring, metastoreKey{id: e.ID, aead: aead})
	}
	return keyring, nil
}

// encrypt encrypts a value for the column. It returns the value unchanged if aead is nil.
func (e encryptedColumn) encrypt(aead cipher.AEAD, val []byte) []byte {
	if aead == nil {
		return val
	}
	return aead.Seal(nil, nil, val, []byte(e.table+"."+e.column))
}

// decrypt decrypts a value of the column. It returns the value unchanged if aead is nil or the value is NULL.
func (e encryptedColumn) decrypt(aead cipher.AEAD, val []byte) ([]byte, error) {
	if aead == nil || val == nil {
		return val, nil
	}
	plain, err := aead.Open(nil, nil, val, []byte(e.table+"."+e.column))
	if err != nil {
		return nil, fmt.Errorf("failed to decrypt %s.%s: %w", e.table, e.column, err)
	}
	return plain, nil
}

// queryRower is implemented by *sql.DB, *sqlx.DB and *sql.Tx.
type queryRower interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// findEncryptionKey returns the key of the keyring that the SQLite database queried by db is encrypted with, or nil if it isn't encrypted.
// It fails if the database is encrypted with a key that isn't in the keyring, or with a different secret under the same key ID.
func findEncryptionKey(ctx context.Context, db queryRower, keyring []metastoreKey) (*metastoreKey, error) {
	var tables int
	err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, encryptionTable).Scan(&tables)
	if err != nil {
		return nil, err
	}
	if tables == 0 {
		return nil, nil
	}

	var id string
	var check []byte
	err = db.QueryRowContext(ctx, fmt.Sprintf("SELECT key_id, key_check FROM %s", encryptionTable)).Scan(&id, &check)
	if err != nil {
		return nil, fmt.Errorf("failed to read the metastore's encryption key: %w", err)
	}
	for i := range keyring {
		if keyring[i].id != id {
			continue
		}
		_, err = encKeyCheck.decrypt(keyring[i].aead, check)
		if err != nil {
			return nil, fmt.Errorf("key %q in the metastore encryption keyring is not the one the metastore was encrypted with", id)
		}
		return &keyring[i], nil
	}
	return nil, fmt.Errorf("the metastore is encrypted with key %q, which is not in the metastore encryption keyring", id)
}

// encryptMetastore makes sure the encryptedColumns are encrypted with the first key of the keyring.
// It encrypts a metastore that isn't encrypted yet, and re-encrypts one that is encrypted with another key of the keyring (after a key rotation).
// It runs as the last step of Migrate, so it also covers a restored backup that was taken before encryption or before a rotation.
// It fails if the metastore is encrypted with a key that isn't in the keyring, including when no keyring is configured.
func (c *connection) encryptMetastore(ctx context.Context) error {
	current, err := findEncryptionKey(ctx, c.db, c.keyring)
	if err != nil {
		return err
	}
	if len(c.keyring) == 0 || (current != nil && current.id == c.keyring[0].id) {
		return nil
	}

	// The first encryption rebuilds the file, so free pages don't keep plaintext from values that were updated or deleted before.
	// The values replaced below are zeroed, since the connection has secure_delete on when a keyring is configured (see Open).
	// A rotation doesn't need it: secure_delete has been on since the first encryption, so free pages don't keep values encrypted with the retired key.
	// The VACUUM blocks startup and needs free disk of up to twice the file's size, so it logs the size first.
	if current == nil {
		var size int64
		err = c.db.QueryRowContext(ctx, "SELECT page_count * page_size FROM pragma_page_count(), pragma_page_size()").Scan(&size)
		if err != nil {
			return err
		}
		c.logger.Info("sqlite: vacuuming the metastore before encrypting its secrets", zap.Int64("size_bytes", size))
		_, err = c.db.ExecContext(ctx, "VACUUM")
		if err != nil {
			return fmt.Errorf("failed to vacuum the metastore before encrypting it: %w", err)
		}
	}

	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	for _, col := range encryptedColumns {
		err := rewriteColumn(ctx, tx, col.table, col.column, func(val []byte) ([]byte, error) {
			if current != nil {
				var err error
				val, err = col.decrypt(current.aead, val)
				if err != nil {
					return nil, err
				}
			}
			return col.encrypt(c.aead, val), nil
		})
		if err != nil {
			return fmt.Errorf("failed to encrypt %s.%s: %w", col.table, col.column, err)
		}
	}

	_, err = tx.ExecContext(ctx, fmt.Sprintf("CREATE TABLE IF NOT EXISTS %s (key_id TEXT NOT NULL, key_check BLOB NOT NULL)", encryptionTable))
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, fmt.Sprintf("DELETE FROM %s", encryptionTable))
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, fmt.Sprintf("INSERT INTO %s (key_id, key_check) VALUES (?, ?)", encryptionTable), c.keyring[0].id, encKeyCheck.encrypt(c.aead, keyCheckPlaintext))
	if err != nil {
		return err
	}

	err = tx.Commit()
	if err != nil {
		return err
	}

	// In WAL mode, the database file only gets the encrypted pages when the WAL is checkpointed. It's a no-op otherwise.
	_, err = c.db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
	if err != nil {
		return fmt.Errorf("failed to checkpoint the metastore after encrypting it: %w", err)
	}

	if current == nil {
		c.logger.Info("sqlite: encrypted the metastore's secrets", zap.String("key_id", c.keyring[0].id))
	} else {
		c.logger.Info("sqlite: re-encrypted the metastore's secrets", zap.String("key_id", c.keyring[0].id), zap.String("previous_key_id", current.id))
	}
	return nil
}

// rewriteColumn replaces every non-NULL value of a column with the value fn returns for it.
// It pages through the table by rowid, so it doesn't hold the whole table in memory.
func rewriteColumn(ctx context.Context, tx *sql.Tx, table, column string, fn func(val []byte) ([]byte, error)) error {
	type row struct {
		id  int64
		val []byte
	}

	//nolint:gosec // Identifiers can't be passed as query args; callers only pass the identifiers in encryptedColumns.
	var (
		selectQry = fmt.Sprintf("SELECT rowid, %[1]s FROM %[2]s WHERE rowid > ? AND %[1]s IS NOT NULL ORDER BY rowid LIMIT 100", column, table)
		updateQry = fmt.Sprintf("UPDATE %s SET %s = ? WHERE rowid = ?", table, column)
	)

	var after int64
	for {
		rows, err := tx.QueryContext(ctx, selectQry, after)
		if err != nil {
			return err
		}
		var page []row
		for rows.Next() {
			var r row
			err := rows.Scan(&r.id, &r.val)
			if err != nil {
				rows.Close()
				return err
			}
			page = append(page, r)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if len(page) == 0 {
			return nil
		}

		for _, r := range page {
			val, err := fn(r.val)
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, updateQry, val, r.id)
			if err != nil {
				return err
			}
		}
		after = page[len(page)-1].id
	}
}
