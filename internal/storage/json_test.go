package storage

import (
	"path/filepath"
	"testing"

	"github.com/CyKuang-2001/all2api/internal/domain"
)

func TestJSONStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "state.json")
	s := NewJSONStore(path)

	st, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if st.SchemaVersion == 0 || len(st.Models) == 0 {
		t.Fatalf("default state invalid: %+v", st)
	}
	st.APIKeys = append(st.APIKeys, domain.APIKey{ID: "k1", Key: "secret", Name: "test", Enable: true})
	if err := s.Save(st); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.APIKeys) != 1 || got.APIKeys[0].Key != "secret" {
		t.Fatalf("got=%+v", got)
	}
}
