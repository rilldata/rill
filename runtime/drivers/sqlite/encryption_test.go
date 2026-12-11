package sqlite

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/storage"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
)

// testSecret is planted in every encrypted column by createInstanceWithSecrets.
const testSecret = "planted-secret-c0ffee"

func TestEncryptExistingMetastore(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "data.sqlite")
	open := func(keyring string) drivers.Handle {
		h, err := driver{}.Open(t.Context(), "", "", map[string]any{"dsn": dbPath, "encryption_keyring": keyring}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
		require.NoError(t, err)
		return h
	}

	// Create a plaintext metastore. Its file also keeps plaintext from rows that were deleted, in free pages.
	h := open("")
	require.NoError(t, h.Migrate(t.Context()))
	inst, resourceData := createInstanceWithSecrets(t, h, "a")
	createInstanceWithSecrets(t, h, "b")
	registry, ok := h.AsRegistry()
	require.True(t, ok)
	require.NoError(t, registry.DeleteInstance(t.Context(), "b"))
	// The registry writes BLOBs, but older rows can hold TEXT values.
	_, err := h.(*connection).db.ExecContext(t.Context(), `UPDATE instances SET project_variables = '{"token":"`+testSecret+`"}' WHERE id = 'a'`)
	require.NoError(t, err)
	require.NoError(t, h.Close())
	require.True(t, bytes.Contains(must(os.ReadFile(dbPath)), []byte(testSecret)))

	// Migrate with a keyring encrypts it in place, leaving no plaintext secrets in the file.
	h = open(testKeyring("k1"))
	require.NoError(t, h.Migrate(t.Context()))
	requireNoSecret(t, dbPath)
	requireInstanceWithSecrets(t, h, inst, resourceData)
	require.NoError(t, h.Close())

	// Once encrypted, the metastore can't be used without its key, or with a different secret under the same key ID.
	for keyring, msg := range map[string]string{
		"":                    `encrypted with key "k1", which is not in the metastore encryption keyring`,
		testKeyring("k2"):     `encrypted with key "k1", which is not in the metastore encryption keyring`,
		testKeyringZero("k1"): "not the one",
	} {
		h = open(keyring)
		require.ErrorContains(t, h.Migrate(t.Context()), msg)
		require.NoError(t, h.Close())
	}

	// Reopening with the keyring works without encrypting again.
	h = open(testKeyring("k1"))
	require.NoError(t, h.Migrate(t.Context()))
	requireInstanceWithSecrets(t, h, inst, resourceData)

	// Keep the values encrypted with k1, including those of an instance that is then deleted.
	createInstanceWithSecrets(t, h, "c")
	var retired [][]byte
	for _, col := range encryptedColumns {
		var vals [][]byte
		require.NoError(t, h.(*connection).db.SelectContext(t.Context(), &vals, fmt.Sprintf("SELECT %s FROM %s WHERE %[1]s IS NOT NULL", col.column, col.table)))
		retired = append(retired, vals...)
	}
	require.NotEmpty(t, retired)
	registry, ok = h.AsRegistry()
	require.True(t, ok)
	require.NoError(t, registry.DeleteInstance(t.Context(), "c"))
	require.NoError(t, h.Close())

	// Rotation: with a new first key, Migrate re-encrypts the metastore with it, after which the old key is no longer needed.
	// It doesn't vacuum, so secure_delete must zero the values encrypted with the retired key.
	h = open(testKeyring("k2", "k1"))
	require.NoError(t, h.Migrate(t.Context()))
	requireInstanceWithSecrets(t, h, inst, resourceData)
	require.NoError(t, h.Close())
	requireNoSecret(t, dbPath, retired...)
	h = open(testKeyring("k1"))
	require.ErrorContains(t, h.Migrate(t.Context()), `encrypted with key "k2"`)
	require.NoError(t, h.Close())
	h = open(testKeyring("k2"))
	require.NoError(t, h.Migrate(t.Context()))
	requireInstanceWithSecrets(t, h, inst, resourceData)
	require.NoError(t, h.Close())
}

// TestEncryptedColumnsClassified fails when a migration adds a table or column that isn't classified as encrypted or plaintext.
// A column that can hold secrets belongs in encryptedColumns, and any other column belongs in plaintextColumns below.
func TestEncryptedColumnsClassified(t *testing.T) {
	plaintextColumns := map[string][]string{
		"ai_memories":        {"id", "instance_id", "owner_id", "agent", "content", "source_session_id", "created_on", "updated_on"},
		"ai_memory_settings": {"instance_id", "owner_id", "enabled", "updated_on"},
		"ai_messages":        {"id", "parent_id", "session_id", "created_on", "updated_on", "index", "role", "type", "tool", "content_type", "content"},
		"ai_sessions":        {"id", "instance_id", "owner_id", "title", "user_agent", "created_on", "updated_on", "shared_until_message_id", "forked_from_session_id", "model", "effort"},
		"catalog":            {"instance_id", "name", "type", "path", "created_on", "updated_on", "refreshed_on", "bytes_ingested"},
		"catalogv2":          {"instance_id", "kind", "name", "created_on", "updated_on"},
		"controller_version": {"instance_id", "version"},
		"instance_health":    {"instance_id", "health_json", "updated_on"},
		"instances": {
			"id", "environment", "project_display_name", "created_on", "updated_on",
			"olap_connector", "project_olap_connector", "repo_connector", "admin_connector", "ai_connector", "project_ai_connector", "catalog_connector",
			"annotations", "feature_flags", "public_paths", "ai_instructions", "ai_prompts", "frontend_url", "theme", "embed_open_url", "email_connector",
		},
		"metastore_encryption":      {"key_id"},
		"model_partitions":          {"instance_id", "model_id", "key", "data_json", "idx", "watermark", "executed_on", "error", "elapsed_ms", "skipped"},
		"runtime_migration_version": {"version"},
	}
	var want []string
	for table, cols := range plaintextColumns {
		for _, col := range cols {
			want = append(want, table+"."+col)
		}
	}
	for _, col := range append(encryptedColumns, encKeyCheck) {
		want = append(want, col.table+"."+col.column)
	}
	slices.Sort(want)

	h, err := driver{}.Open(t.Context(), "", "", map[string]any{"dsn": filepath.Join(t.TempDir(), "data.sqlite"), "encryption_keyring": testKeyring("k1")}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	defer h.Close()
	require.NoError(t, h.Migrate(t.Context()))
	var got []string
	err = h.(*connection).db.SelectContext(t.Context(), &got, `
		SELECT m.name || '.' || p.name FROM sqlite_master m JOIN pragma_table_info(m.name) p
		WHERE m.type = 'table' AND m.name NOT LIKE 'sqlite_%' ORDER BY 1
	`)
	require.NoError(t, err)
	require.Equal(t, want, got)
}

func TestParseKeyring(t *testing.T) {
	key := `"MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="` // 32 bytes
	for keyring, msg := range map[string]string{
		`{"key_id": "a"}`:        "failed to parse",
		`[]`:                     "is empty",
		`[{"key": ` + key + `}]`: "needs a key_id",
		`[{"key_id": "a", "key": ` + key + `}, {"key_id": "a", "key": ` + key + `}]`: "more than one key",
		`[{"key_id": "a", "key": "c2hvcnQ="}]`:                                       "32-byte key",
	} {
		_, err := parseKeyring(keyring, "id")
		require.ErrorContains(t, err, msg, keyring)
	}
	keyring, err := parseKeyring(`[{"key_id": "b", "key": `+key+`}, {"key_id": "a", "key": `+key+`}]`, "id")
	require.NoError(t, err)
	require.Equal(t, "b", keyring[0].id)
}

// createInstanceWithSecrets creates an instance with testSecret in each of its encrypted columns,
// and a connector resource with testSecret as an inline property.
// Some values are large enough to span overflow pages.
// It returns the instance and the resource's data.
func createInstanceWithSecrets(t *testing.T, h drivers.Handle, id string) (*drivers.Instance, []byte) {
	largeValue := testSecret + strings.Repeat("x", 10_000)
	inst := &drivers.Instance{
		ID:                 id,
		ProjectDisplayName: "Display name",
		AdminConnector:     "admin",
		Connectors: []*runtimev1.Connector{{
			Name:   "admin",
			Type:   "admin",
			Config: must(structpb.NewStruct(map[string]any{"admin_url": "http://localhost", "access_token": testSecret})),
		}},
		ProjectConnectors: []*runtimev1.Connector{{
			Name:   "pg",
			Type:   "postgres",
			Config: must(structpb.NewStruct(map[string]any{"dsn": largeValue})),
		}},
		Variables:        map[string]string{"connector.pg.password": testSecret, "large": largeValue},
		ProjectVariables: map[string]string{"token": testSecret},
		SystemVariables:  map[string]string{"rill.secret": testSecret},
		Annotations:      map[string]string{"organization_name": "org"},
	}
	registry, ok := h.AsRegistry()
	require.True(t, ok)
	require.NoError(t, registry.CreateInstance(t.Context(), inst))

	data := must(proto.Marshal(&runtimev1.Resource{
		Meta: &runtimev1.ResourceMeta{Name: &runtimev1.ResourceName{Kind: "rill.runtime.v1.Connector", Name: "pg"}},
		Resource: &runtimev1.Resource_Connector{Connector: &runtimev1.ConnectorV2{Spec: &runtimev1.ConnectorSpec{
			Driver:        "postgres",
			Properties:    must(structpb.NewStruct(map[string]any{"password": testSecret})),
			ProvisionArgs: must(structpb.NewStruct(map[string]any{"password": testSecret})),
		}}},
	}))
	catalog, ok := h.AsCatalogStore(id)
	require.True(t, ok)
	v, err := catalog.NextControllerVersion(t.Context())
	require.NoError(t, err)
	require.NoError(t, catalog.CreateResource(t.Context(), v, drivers.Resource{Kind: "rill.runtime.v1.Connector", Name: "pg", Data: data}))
	return inst, data
}

// requireInstanceWithSecrets checks that the metastore has the instance and resource created by createInstanceWithSecrets.
func requireInstanceWithSecrets(t *testing.T, h drivers.Handle, inst *drivers.Instance, resourceData []byte) {
	registry, ok := h.AsRegistry()
	require.True(t, ok)
	got, err := registry.FindInstance(t.Context(), inst.ID)
	require.NoError(t, err)
	require.Equal(t, inst.ProjectDisplayName, got.ProjectDisplayName)
	require.Equal(t, inst.Annotations, got.Annotations)
	require.Equal(t, inst.Variables, got.Variables)
	require.Equal(t, inst.ProjectVariables, got.ProjectVariables)
	require.Equal(t, inst.SystemVariables, got.SystemVariables)
	require.Len(t, got.Connectors, 1)
	require.True(t, proto.Equal(inst.Connectors[0], got.Connectors[0]))
	require.Len(t, got.ProjectConnectors, 1)
	require.True(t, proto.Equal(inst.ProjectConnectors[0], got.ProjectConnectors[0]))

	catalog, ok := h.AsCatalogStore(inst.ID)
	require.True(t, ok)
	resources, err := catalog.FindResources(t.Context())
	require.NoError(t, err)
	require.Len(t, resources, 1)
	require.Equal(t, resourceData, resources[0].Data)
}

// requireNoSecret checks that testSecret doesn't appear anywhere in the SQLite file at path or its journal files,
// and that no chunk of the other values does either.
func requireNoSecret(t *testing.T, path string, values ...[]byte) {
	for _, p := range []string{path, path + "-wal", path + "-journal"} {
		data, err := os.ReadFile(p)
		if os.IsNotExist(err) {
			continue
		}
		require.NoError(t, err)
		require.False(t, bytes.Contains(data, []byte(testSecret)), "%s contains a plaintext secret", filepath.Base(p))
		for _, v := range values {
			for chunk := range slices.Chunk(v, 64) {
				if len(chunk) < 16 {
					continue // Too short to be unique.
				}
				require.False(t, bytes.Contains(data, chunk), "%s contains part of a value it shouldn't", filepath.Base(p))
			}
		}
	}
}

// testKeyring returns a JSON encryption keyring with a fixed test secret for each of the key IDs.
func testKeyring(ids ...string) string {
	keys := make([]encryptionKey, len(ids))
	for i, id := range ids {
		keys[i] = encryptionKey{ID: id, Secret: []byte(fmt.Sprintf("%-32.32s", "test-secret-"+id))}
	}
	return string(must(json.Marshal(keys)))
}

// testKeyringZero returns a JSON encryption keyring with an all-zero secret for the key ID, which differs from the secret testKeyring uses for it.
func testKeyringZero(id string) string {
	return string(must(json.Marshal([]encryptionKey{{ID: id, Secret: make([]byte, 32)}})))
}
