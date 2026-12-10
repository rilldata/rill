package semanticimport

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// modelMetadataKey is the metadata key in which a generated metrics view records its semantic model.
const modelMetadataKey = "ossie_model"

// File is a generated file.
type File struct {
	// Path is relative to the project root, with forward slashes.
	Path string
	Data []byte
}

// Files renders a model's metrics views as files in dir, a directory relative to the project root with forward slashes.
func Files(m *Model, dir string, p Provenance) ([]*File, error) {
	var res []*File
	for _, mv := range m.MetricsViews {
		data, err := Render(mv, p)
		if err != nil {
			return nil, err
		}
		res = append(res, &File{Path: path.Join(dir, mv.Name+".yaml"), Data: data})
	}
	return res, nil
}

// ConflictPolicy says what to do with an existing file that a generated file would overwrite,
// when the existing file was not generated from the same document.
type ConflictPolicy string

const (
	ConflictFail    ConflictPolicy = "fail"
	ConflictReplace ConflictPolicy = "replace"
	ConflictSkip    ConflictPolicy = "skip"
)

// ChangeAction is what happens to one file.
type ChangeAction string

const (
	ChangeCreate    ChangeAction = "create"
	ChangeUpdate    ChangeAction = "update"
	ChangeUnchanged ChangeAction = "unchanged"
	// ChangeDelete removes a file generated from the same document that is no longer generated.
	ChangeDelete ChangeAction = "delete"
	// ChangeConflict is an existing file that is not generated from the same document, under ConflictFail.
	ChangeConflict ChangeAction = "conflict"
	// ChangeReplace overwrites such a file, under ConflictReplace.
	ChangeReplace ChangeAction = "replace"
	// ChangeSkip keeps such a file, under ConflictSkip.
	ChangeSkip ChangeAction = "skip"
)

// Change is a planned change to one file.
type Change struct {
	// Path is relative to the project root, with forward slashes.
	Path   string       `json:"path"`
	Action ChangeAction `json:"action"`
}

// Drift reports whether a change means the project differs from what generation produces.
func (c Change) Drift() bool {
	switch c.Action {
	case ChangeCreate, ChangeUpdate, ChangeDelete, ChangeReplace, ChangeConflict:
		return true
	}
	return false
}

// Plan compares generated files with the project on disk.
// It lists the files to create, update or leave unchanged,
// the files in dir generated from the same document that are no longer generated (to delete),
// and existing files that were not generated from the same document, handled according to policy.
// Changes are sorted by path.
func Plan(projectDir, dir string, p Provenance, files []*File, policy ConflictPolicy) ([]Change, error) {
	var res []Change
	generated := make(map[string]bool, len(files))
	var existingFiles []fs.FileInfo
	for _, f := range files {
		generated[f.Path] = true
		full := filepath.Join(projectDir, filepath.FromSlash(f.Path))
		existing, err := os.ReadFile(full)
		if errors.Is(err, fs.ErrNotExist) {
			res = append(res, Change{Path: f.Path, Action: ChangeCreate})
			continue
		}
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(full)
		if err != nil {
			return nil, err
		}
		existingFiles = append(existingFiles, info)
		action := ChangeUpdate
		switch {
		case bytes.Equal(existing, f.Data):
			action = ChangeUnchanged
		case !generatedFrom(existing, p):
			switch policy {
			case ConflictReplace:
				action = ChangeReplace
			case ConflictSkip:
				action = ChangeSkip
			default:
				action = ChangeConflict
			}
		}
		res = append(res, Change{Path: f.Path, Action: action})
	}

	// Files generated from the same document by an earlier run that are no longer generated.
	entries, err := os.ReadDir(filepath.Join(projectDir, filepath.FromSlash(dir)))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, e := range entries {
		ext := path.Ext(e.Name())
		rel := path.Join(dir, e.Name())
		if e.IsDir() || (ext != ".yaml" && ext != ".yml") || generated[rel] {
			continue
		}
		full := filepath.Join(projectDir, filepath.FromSlash(rel))
		info, err := os.Stat(full)
		if err != nil {
			return nil, err
		}
		// On a case-insensitive file system, a generated path that differs only in case names the same file.
		if slices.ContainsFunc(existingFiles, func(fi fs.FileInfo) bool { return os.SameFile(fi, info) }) {
			continue
		}
		data, err := os.ReadFile(full)
		if err != nil {
			return nil, err
		}
		if generatedFrom(data, p) {
			res = append(res, Change{Path: rel, Action: ChangeDelete})
		}
	}

	slices.SortFunc(res, func(a, b Change) int { return strings.Compare(a.Path, b.Path) })
	return res, nil
}

// Apply writes the planned changes. It refuses to write anything if the plan has a conflict.
func Apply(projectDir string, files []*File, changes []Change) error {
	for _, c := range changes {
		if c.Action == ChangeConflict {
			return fmt.Errorf("%s exists and was not generated from the same document", c.Path)
		}
	}
	data := make(map[string][]byte, len(files))
	for _, f := range files {
		data[f.Path] = f.Data
	}
	for _, c := range changes {
		full := filepath.Join(projectDir, filepath.FromSlash(c.Path))
		switch c.Action {
		case ChangeCreate, ChangeUpdate, ChangeReplace:
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(full, data[c.Path], 0o644); err != nil {
				return err
			}
		case ChangeDelete:
			if err := os.Remove(full); err != nil {
				return err
			}
		}
	}
	return nil
}

// generatedFrom reports whether a file's first line is the header of a file generated from the same document by the same command,
// and, if the provenance names a model, whether the file's metadata names the same model.
// The document's hash is ignored: a file generated from an earlier version of the document is still owned by it.
func generatedFrom(data []byte, p Provenance) bool {
	line, _, _ := bytes.Cut(data, []byte{'\n'})
	h, ok := ParseHeader(string(line))
	if !ok || h.Command != p.Command || h.Source != p.Source {
		return false
	}
	if p.Model == "" {
		return true
	}
	var mv struct {
		Metadata map[string]any `yaml:"metadata"`
	}
	if err := yaml.Unmarshal(data, &mv); err != nil {
		return false
	}
	return mv.Metadata[modelMetadataKey] == p.Model
}
