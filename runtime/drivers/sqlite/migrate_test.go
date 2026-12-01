package sqlite

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/storage"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestDeleteExpiredAISessions(t *testing.T) {
	now := time.Now().UTC()
	old := now.Add(-aiSessionTTL - 24*time.Hour)

	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test.db")
	storageDir := filepath.Join(tmpDir, "storage")
	cfg := map[string]any{"dsn": dbPath}

	// Open the database and run migrations.
	h, err := driver{}.Open(t.Context(), "", "", cfg, storage.MustNew(storageDir, nil), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	defer h.Close()
	require.NoError(t, h.Migrate(t.Context()))
	db := h.(*connection).db

	// Seed test data in a single transaction.
	// Migrate starts a cleanup run in the background that can land anywhere in the seeding:
	// with row-by-row inserts, it can delete s1 before m1 is inserted, or s3 before its recent message m3 is.
	// In one transaction, it sees either no rows or all of them, and both end in the same state.
	tx, err := db.BeginTxx(t.Context(), nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	insertSession := func(id string, createdOn time.Time) {
		_, err := tx.ExecContext(t.Context(), `
			INSERT INTO ai_sessions (id, instance_id, owner_id, title, user_agent, created_on, updated_on)
			VALUES (?, 'inst', '', '', '', ?, ?)
		`, id, createdOn, createdOn)
		require.NoError(t, err)
	}
	insertMessage := func(id, sessionID string, createdOn time.Time) {
		_, err := tx.ExecContext(t.Context(), `
			INSERT INTO ai_messages (id, parent_id, session_id, created_on, updated_on, "index", role, type, tool, content_type, content)
			VALUES (?, '', ?, ?, ?, 0, '', '', '', '', '')
		`, id, sessionID, createdOn, createdOn)
		require.NoError(t, err)
	}

	// Session 1: old session with only old messages (should be deleted).
	insertSession("s1", old)
	insertMessage("m1", "s1", old)

	// Session 2: old session with no messages (should be deleted).
	insertSession("s2", old)

	// Session 3: old session with a recent message (should be kept).
	insertSession("s3", old)
	insertMessage("m3", "s3", now)

	// Session 4: new session with no messages (should be kept).
	insertSession("s4", now)

	require.NoError(t, tx.Commit())

	require.NoError(t, h.(*connection).deleteExpiredAISessions(t.Context()))

	// Query the database directly to verify results.
	var sessionIDs []string
	require.NoError(t, db.SelectContext(t.Context(), &sessionIDs, `SELECT id FROM ai_sessions ORDER BY id`))
	require.Equal(t, []string{"s3", "s4"}, sessionIDs)

	var messageIDs []string
	require.NoError(t, db.SelectContext(t.Context(), &messageIDs, `SELECT id FROM ai_messages ORDER BY id`))
	require.Equal(t, []string{"m3"}, messageIDs)
}
