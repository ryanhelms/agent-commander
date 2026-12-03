package repositories

import (
	"errors"
	"strings"
	"testing"
)

func TestCatalogListProjectMemory(t *testing.T) {
	store := &memoryCatalogStore{}
	catalog, err := NewCatalog(store)
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.Initialize(); err != nil {
		t.Fatal(err)
	}
	shared := Identity{ContractVersion: 1, ProviderID: GitHubProviderID, InstanceID: "public", RepositoryID: "123"}
	items := []Attachment{
		{ID: "a-1", ProjectID: "p-1", Identity: shared, Checkouts: []CheckoutBinding{{ID: "c-1", HostID: "host", Path: "/checkout/shared"}}},
		{ID: "a-2", ProjectID: "p-2", Identity: shared, Checkouts: []CheckoutBinding{{ID: "c-2", HostID: "host", Path: "/checkout/shared"}}},
		{ID: "a-3", ProjectID: "p-1", Identity: Identity{ContractVersion: 1, ProviderID: GitHubProviderID, InstanceID: "public", RepositoryID: "456"}, Checkouts: []CheckoutBinding{{ID: "c-3", HostID: "host", Path: "/checkout/other"}}},
	}
	for i, item := range items {
		if _, err := catalog.Attach(item, uint64(i+1)); err != nil {
			t.Fatal(err)
		}
	}
	selected, revision, err := catalog.ListProject("p-1")
	if err != nil || revision != 4 || len(selected) != 2 || selected[0].ID != "a-1" || selected[1].ID != "a-3" {
		t.Fatalf("project selection: %+v, revision %d, error %v", selected, revision, err)
	}
	selected[0].Checkouts[0].Path = "/changed"
	again, _, err := catalog.ListProject("p-1")
	if err != nil || again[0].Checkouts[0].Path != "/checkout/shared" {
		t.Fatalf("result changed catalog: %+v, %v", again, err)
	}
	other, otherRevision, err := catalog.ListProject("p-2")
	if err != nil || otherRevision != revision || len(other) != 1 || other[0].ID != "a-2" || other[0].Checkouts[0].ID != "c-2" {
		t.Fatalf("shared repository leaked attachment: %+v, revision %d, error %v", other, otherRevision, err)
	}
	empty, emptyRevision, err := catalog.ListProject("P-1")
	if err != nil || empty == nil || len(empty) != 0 || emptyRevision != revision {
		t.Fatalf("case-sensitive empty selection: %+v, revision %d, error %v", empty, emptyRevision, err)
	}
	if _, err := catalog.Detach("p-1", "a-1", revision); err != nil {
		t.Fatal(err)
	}
	selected, revision, err = catalog.ListProject("p-1")
	if err != nil || revision != 5 || len(selected) != 1 || selected[0].ID != "a-3" {
		t.Fatalf("updated selection: %+v, revision %d, error %v", selected, revision, err)
	}
}

type failedProjectReadStore struct{ err error }

func (s failedProjectReadStore) ReadEntry(string, int64) ([]byte, bool, error) {
	return nil, false, s.err
}

func (s failedProjectReadStore) UpdateAtomic(string, int64, func([]byte, bool) ([]byte, error)) error {
	return s.err
}

func TestCatalogListProjectMemoryErrors(t *testing.T) {
	missing, _ := NewCatalog(&memoryCatalogStore{})
	for _, id := range []string{"", "../p", "p/1", " p", "é", strings.Repeat("a", 129)} {
		if _, _, err := missing.ListProject(id); !errors.Is(err, ErrInvalidProjectID) {
			t.Errorf("invalid project %q: %v", id, err)
		}
	}
	if _, _, err := missing.ListProject("p"); !errors.Is(err, ErrCatalogMissing) {
		t.Fatalf("missing catalog: %v", err)
	}
	corrupt, _ := NewCatalog(&memoryCatalogStore{data: []byte(`{"version":1}`)})
	if _, _, err := corrupt.ListProject("p"); !errors.Is(err, ErrCatalogCorrupt) {
		t.Fatalf("corrupt catalog: %v", err)
	}
	unavailable := errors.New("store unavailable")
	failed, _ := NewCatalog(failedProjectReadStore{err: unavailable})
	if _, _, err := failed.ListProject("p"); !errors.Is(err, unavailable) {
		t.Fatalf("store error: %v", err)
	}
}
