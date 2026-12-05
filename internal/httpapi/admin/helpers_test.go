package admin

import (
	"testing"

	"github.com/CyKuang-2001/all2api/internal/domain"
	"github.com/CyKuang-2001/all2api/internal/storage"
)

func newTestState(t *testing.T) *domain.State {
	t.Helper()
	return domain.NewState()
}

func newTestStore(t *testing.T) storage.Store {
	t.Helper()
	return storage.NewJSONStore(t.TempDir() + "/state.json")
}
