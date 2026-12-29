package exporter

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// An existing completion marker must not cause a new JSON export to appear.
func TestSaveBundlePreservesExistingIndex(t *testing.T) {
	result := testResult(t)
	index := filepath.Join(result.OutputDir, "index.md")
	const original = "previous collection"
	if err := os.WriteFile(index, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveBundle(result); !errors.Is(err, os.ErrExist) {
		t.Fatalf("SaveBundle() error = %v, want os.ErrExist", err)
	}
	data, err := os.ReadFile(index)
	if err != nil || string(data) != original {
		t.Fatalf("existing index changed: %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(result.OutputDir, "result.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected result.json after rejected bundle: %v", err)
	}
}

// An existing JSON file must be preserved, including when the index is absent.
func TestSaveBundlePreservesExistingJSON(t *testing.T) {
	result := testResult(t)
	path := filepath.Join(result.OutputDir, "result.json")
	const original = "previous JSON"
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveBundle(result); !errors.Is(err, os.ErrExist) {
		t.Fatalf("SaveBundle() error = %v, want os.ErrExist", err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != original {
		t.Fatalf("existing JSON changed: %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(result.OutputDir, "index.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected index.md after rejected bundle: %v", err)
	}
}
