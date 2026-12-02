package repositories

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
)

func reviewAttachment(id, project, repo, checkout, host, path string) Attachment {
	return Attachment{ID: id, ProjectID: project, Identity: Identity{ContractVersion: 1, ProviderID: GitHubProviderID, InstanceID: "public", RepositoryID: repo}, Checkouts: []CheckoutBinding{{ID: checkout, HostID: host, Path: path}}}
}

type nilMapCatalogStore map[string][]byte

func (nilMapCatalogStore) ReadEntry(string, int64) ([]byte, bool, error) { panic("nil store called") }
func (nilMapCatalogStore) UpdateAtomic(string, int64, func([]byte, bool) ([]byte, error)) error {
	panic("nil store called")
}

func TestNewCatalogRejectsNilStores(t *testing.T) {
	var pointer *memoryCatalogStore
	var mapped nilMapCatalogStore
	for _, store := range []CatalogStore{nil, pointer, mapped} {
		catalog, err := NewCatalog(store)
		if err == nil || catalog != nil {
			t.Fatalf("accepted nil store %T: catalog=%v error=%v", store, catalog, err)
		}
	}
	catalog, err := NewCatalog(&memoryCatalogStore{})
	if err != nil || catalog == nil {
		t.Fatalf("rejected a valid store: catalog=%v error=%v", catalog, err)
	}
}

func TestCatalogCheckoutPathCannotRepresentDifferentRepositories(t *testing.T) {
	store := &memoryCatalogStore{}
	catalog, _ := NewCatalog(store)
	if err := catalog.Initialize(); err != nil {
		t.Fatal(err)
	}
	first := reviewAttachment("a", "p1", "123", "c1", "h", "/repo")
	if _, err := catalog.Attach(first, 1); err != nil {
		t.Fatal(err)
	}
	conflict := reviewAttachment("b", "p2", "456", "c2", "h", "/repo")
	if _, err := catalog.Attach(conflict, 2); err == nil {
		t.Fatal("attached a different provider repository to the same checkout")
	}
	conflict.Checkouts = nil
	if _, err := catalog.Attach(conflict, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.BindCheckout("p2", "b", CheckoutBinding{ID: "c2", HostID: "h", Path: "/repo"}, 3); err == nil {
		t.Fatal("bound a different provider repository to the same checkout")
	}
	if _, err := catalog.BindCheckout("p2", "b", CheckoutBinding{ID: "c2", HostID: "other-host", Path: "/repo"}, 3); err != nil {
		t.Fatalf("host scoped path should remain independent: %v", err)
	}
	shared := reviewAttachment("shared", "p3", "123", "c3", "h", "/repo")
	if _, err := catalog.Attach(shared, 4); err != nil {
		t.Fatalf("same repository should be shareable across projects: %v", err)
	}
}

func TestCatalogRejectsStoredCrossProjectIdentityCollision(t *testing.T) {
	doc := catalogDocument{Version: 1, Revision: 1, RetiredAttachmentIDs: []string{}, RetiredCheckoutIDs: []string{}, Attachments: []Attachment{
		reviewAttachment("a", "p1", "123", "c1", "h", "/repo"), reviewAttachment("b", "p2", "456", "c2", "h", "/repo"),
	}}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	catalog, _ := NewCatalog(&memoryCatalogStore{data: raw})
	if _, _, err := catalog.List(); !errors.Is(err, ErrCatalogCorrupt) {
		t.Fatalf("accepted conflicting checkout identity: %v", err)
	}
}

func TestCatalogSerializesCompetingRevisionWrites(t *testing.T) {
	store := &memoryCatalogStore{}
	first, _ := NewCatalog(store)
	second, _ := NewCatalog(store)
	if err := first.Initialize(); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for _, item := range []struct {
		catalog    *Catalog
		attachment Attachment
	}{
		{first, reviewAttachment("a", "p1", "1", "c1", "h", "/a")},
		{second, reviewAttachment("b", "p2", "2", "c2", "h", "/b")},
	} {
		wg.Add(1)
		go func() { defer wg.Done(); <-start; _, err := item.catalog.Attach(item.attachment, 1); results <- err }()
	}
	close(start)
	wg.Wait()
	close(results)
	var successes int
	for err := range results {
		if err == nil {
			successes++
		}
	}
	items, rev, err := first.List()
	if err != nil || successes != 1 || len(items) != 1 || rev != 2 {
		t.Fatalf("successes %d, items %d, revision %d: %v", successes, len(items), rev, err)
	}
}

type failedReadCatalogStore struct{ *memoryCatalogStore }

func (s failedReadCatalogStore) ReadEntry(_ string, _ int64) ([]byte, bool, error) {
	return nil, false, fmt.Errorf("checkout inventory: %w", os.ErrNotExist)
}

func TestCatalogPreservesInventoryReadFailure(t *testing.T) {
	catalog, _ := NewCatalog(failedReadCatalogStore{&memoryCatalogStore{}})
	_, _, err := catalog.List()
	if !errors.Is(err, os.ErrNotExist) || errors.Is(err, ErrCatalogMissing) {
		t.Fatalf("inventory failure became enrollment absence: %v", err)
	}
}

func TestCatalogRejectsEscapedDuplicateKeys(t *testing.T) {
	for _, raw := range []string{
		`{"version":1,"\u0056ERSION":1,"revision":1,"attachments":[],"retired_attachment_ids":[],"retired_checkout_ids":[]}`,
		`{"version":1,"revision":1,"attachments":[{"id":"a","project_id":"p","identity":{"contract_version":1,"provider_id":"commander.github","instance_id":"public","repository_id":"1","REPOSITORY_ID":"2"},"checkouts":[]}],"retired_attachment_ids":[],"retired_checkout_ids":[]}`,
	} {
		catalog, _ := NewCatalog(&memoryCatalogStore{data: []byte(raw)})
		if _, _, err := catalog.List(); !errors.Is(err, ErrCatalogCorrupt) {
			t.Fatalf("accepted duplicate keys: %v", err)
		}
	}
}
