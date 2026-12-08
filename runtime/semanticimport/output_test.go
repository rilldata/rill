package semanticimport

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPlanAndApply(t *testing.T) {
	p := Provenance{Command: OssieCommand, Source: "ossie/sales.ossie.yaml", SHA256: strings.Repeat("b", 64), Model: "sales"}
	old := Provenance{Command: OssieCommand, Source: "ossie/sales.ossie.yaml", SHA256: strings.Repeat("a", 64), Model: "sales"}
	other := Provenance{Command: OssieCommand, Source: "ossie/other.ossie.yaml", SHA256: strings.Repeat("c", 64), Model: "sales"}
	otherModel := Provenance{Command: OssieCommand, Source: "ossie/sales.ossie.yaml", SHA256: strings.Repeat("b", 64), Model: "returns"}
	file := func(name string, p Provenance, body string) *File {
		return &File{Path: "metrics/ossie/sales/" + name, Data: []byte(p.Header() + "\n\nmetadata:\n  ossie_model: " + p.Model + "\n" + body)}
	}
	generated := []*File{
		file("a.yaml", p, "a: 1\n"),
		file("b.yaml", p, "b: 1\n"),
		file("c.yaml", p, "c: 1\n"),
		file("d.yaml", p, "d: 1\n"),
		file("e.yaml", p, "e: 1\n"),
	}
	existing := map[string]string{
		// b is identical, c was generated from an earlier version of the document, d was written by hand, e from another document.
		"metrics/ossie/sales/b.yaml": string(generated[1].Data),
		"metrics/ossie/sales/c.yaml": string(file("c.yaml", old, "c: 0\n").Data),
		"metrics/ossie/sales/d.yaml": "type: metrics_view\n",
		"metrics/ossie/sales/e.yaml": string(file("e.yaml", other, "e: 0\n").Data),
		// stale was generated from the document but is no longer; mine, other and returns are not the model's to delete.
		"metrics/ossie/sales/stale.yaml":   string(file("stale.yaml", old, "s: 0\n").Data),
		"metrics/ossie/sales/mine.yaml":    "type: metrics_view\n",
		"metrics/ossie/sales/other.yaml":   string(file("other.yaml", other, "o: 0\n").Data),
		"metrics/ossie/sales/returns.yaml": string(file("returns.yaml", otherModel, "r: 0\n").Data),
		"metrics/ossie/sales/notes.md":     p.Header() + "\n",
	}

	tests := []struct {
		policy ConflictPolicy
		want   []Change
	}{
		{ConflictFail, plan("conflict", "conflict")},
		{ConflictReplace, plan("replace", "replace")},
		{ConflictSkip, plan("skip", "skip")},
	}
	for _, tt := range tests {
		t.Run(string(tt.policy), func(t *testing.T) {
			dir := t.TempDir()
			for name, data := range existing {
				full := filepath.Join(dir, filepath.FromSlash(name))
				require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
				require.NoError(t, os.WriteFile(full, []byte(data), 0o644))
			}

			changes, err := Plan(dir, "metrics/ossie/sales", p, generated, tt.policy)
			require.NoError(t, err)
			require.Equal(t, tt.want, changes)

			err = Apply(dir, generated, changes)
			if tt.policy == ConflictFail {
				require.ErrorContains(t, err, "was not generated from the same document")
				data, err := os.ReadFile(filepath.Join(dir, "metrics/ossie/sales/c.yaml"))
				require.NoError(t, err)
				require.Equal(t, existing["metrics/ossie/sales/c.yaml"], string(data), "nothing is written when the plan has a conflict")
				return
			}
			require.NoError(t, err)

			// After applying, the project matches the generated files, and planning again finds no drift.
			_, err = os.Stat(filepath.Join(dir, "metrics/ossie/sales/stale.yaml"))
			require.ErrorIs(t, err, os.ErrNotExist)
			for _, name := range []string{"mine.yaml", "other.yaml", "returns.yaml", "notes.md"} {
				_, err := os.Stat(filepath.Join(dir, "metrics/ossie/sales", name))
				require.NoError(t, err, name)
			}
			changes, err = Plan(dir, "metrics/ossie/sales", p, generated, tt.policy)
			require.NoError(t, err)
			for _, c := range changes {
				require.False(t, c.Drift(), "%s %s", c.Path, c.Action)
			}
		})
	}
}

// TestPlanCaseRename renames a metrics view by case only, which keeps one file on any file system.
// On a case-insensitive one, the old and new names are the same file, which must not be deleted after it is written.
func TestPlanCaseRename(t *testing.T) {
	p := Provenance{Command: OssieCommand, Source: "ossie/sales.ossie.yaml", SHA256: strings.Repeat("b", 64)}
	dir := t.TempDir()
	full := filepath.Join(dir, "metrics", "ossie", "sales")
	require.NoError(t, os.MkdirAll(full, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(full, "orders.yaml"), []byte(p.Header()+"\n\nold: 1\n"), 0o644))

	generated := []*File{{Path: "metrics/ossie/sales/Orders.yaml", Data: []byte(p.Header() + "\n\nnew: 1\n")}}
	changes, err := Plan(dir, "metrics/ossie/sales", p, generated, ConflictFail)
	require.NoError(t, err)
	require.NoError(t, Apply(dir, generated, changes))

	data, err := os.ReadFile(filepath.Join(full, "Orders.yaml"))
	require.NoError(t, err)
	require.Equal(t, string(generated[0].Data), string(data))
	entries, err := os.ReadDir(full)
	require.NoError(t, err)
	require.Len(t, entries, 1)
}

// plan returns the expected changes for TestPlanAndApply, with the actions for the hand-written file and the file of another document.
func plan(handWritten, otherDocument ChangeAction) []Change {
	return []Change{
		{Path: "metrics/ossie/sales/a.yaml", Action: ChangeCreate},
		{Path: "metrics/ossie/sales/b.yaml", Action: ChangeUnchanged},
		{Path: "metrics/ossie/sales/c.yaml", Action: ChangeUpdate},
		{Path: "metrics/ossie/sales/d.yaml", Action: handWritten},
		{Path: "metrics/ossie/sales/e.yaml", Action: otherDocument},
		{Path: "metrics/ossie/sales/stale.yaml", Action: ChangeDelete},
	}
}
