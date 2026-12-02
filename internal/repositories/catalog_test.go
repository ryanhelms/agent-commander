package repositories

import (
	"errors"
	"sync"
	"testing"
)

type memoryCatalogStore struct {
	mu       sync.Mutex
	data     []byte
	writeErr error
}

func (m *memoryCatalogStore) ReadEntry(_ string, _ int64) ([]byte, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.data == nil {
		return nil, false, nil
	}
	return append([]byte(nil), m.data...), true, nil
}
func (m *memoryCatalogStore) UpdateAtomic(_ string, _ int64, update func([]byte, bool) ([]byte, error)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	data, err := update(append([]byte(nil), m.data...), m.data != nil)
	if err != nil {
		return err
	}
	if m.writeErr != nil {
		return m.writeErr
	}
	m.data = append([]byte(nil), data...)
	return nil
}

func TestCatalogExplicitEnrollmentAndProjectAttachments(t *testing.T) {
	store := &memoryCatalogStore{}
	catalog, err := NewCatalog(store)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := catalog.List(); !errors.Is(err, ErrCatalogMissing) {
		t.Fatalf("missing catalog: %v", err)
	}
	if err := catalog.Initialize(); err != nil {
		t.Fatal(err)
	}
	if err := catalog.Initialize(); !errors.Is(err, ErrCatalogExists) {
		t.Fatalf("reenrolled catalog: %v", err)
	}
	attachment := Attachment{ID: "attachment-1", ProjectID: "project-1", Identity: Identity{ContractVersion: 1, ProviderID: GitHubProviderID, InstanceID: "public", RepositoryID: "123"}, Checkouts: []CheckoutBinding{{ID: "checkout-1", HostID: "host-1", Path: "/projects/repo"}}}
	rev, err := catalog.Attach(attachment, 1)
	if err != nil || rev != 2 {
		t.Fatalf("attach: %d %v", rev, err)
	}
	if _, err := catalog.Attach(attachment, 1); err == nil {
		t.Fatal("accepted stale revision")
	}
	if _, err := catalog.Attach(attachment, 2); err == nil {
		t.Fatal("accepted duplicate ID")
	}
	duplicate := attachment
	duplicate.ID = "another-attachment"
	duplicate.Checkouts = []CheckoutBinding{{ID: "another-checkout", HostID: "host-1", Path: "/other"}}
	if _, err := catalog.Attach(duplicate, 2); err == nil {
		t.Fatal("accepted same repository twice in one project")
	}
	other := attachment
	other.ID = "attachment-2"
	other.ProjectID = "project-2"
	other.Checkouts = []CheckoutBinding{{ID: "checkout-2", HostID: "host-1", Path: "/projects/repo"}}
	if _, err := catalog.Attach(other, 2); err != nil {
		t.Fatalf("same repository in another project: %v", err)
	}
	items, revision, err := catalog.List()
	if err != nil || len(items) != 2 || revision != 3 {
		t.Fatalf("list: %+v %d %v", items, revision, err)
	}
	items[0].ID = "changed"
	again, _, _ := catalog.List()
	if again[0].ID != attachment.ID {
		t.Fatal("list changed stored state")
	}
	if _, err := catalog.Detach("project-2", "attachment-1", 3); err == nil {
		t.Fatal("detached another project's repository")
	}
	if _, err := catalog.Detach("project-1", "attachment-1", 2); err == nil {
		t.Fatal("detached with stale revision")
	}
	if rev, err := catalog.Detach("project-1", "attachment-1", 3); err != nil || rev != 4 {
		t.Fatalf("detach: %d %v", rev, err)
	}
	if _, err := catalog.Attach(attachment, 4); err == nil {
		t.Fatal("reused retired attachment ID")
	}
	attachment.ID = "new-attachment"
	if _, err := catalog.Attach(attachment, 4); err == nil {
		t.Fatal("reused retired checkout ID")
	}
}

func TestCatalogRejectsCorruptionAndKeepsFailedWrites(t *testing.T) {
	for _, bad := range []string{`{}`, `{"version":1,"revision":1,"attachments":null}`, `{"version":1,"revision":1,"attachments":[],"extra":true}`, `{"version":1,"revision":1,"attachments":[]} {}`, `{"version":1,"VERSION":2,"revision":1,"attachments":[]}`} {
		catalog, _ := NewCatalog(&memoryCatalogStore{data: []byte(bad)})
		if _, _, err := catalog.List(); !errors.Is(err, ErrCatalogCorrupt) {
			t.Errorf("accepted corrupt %q: %v", bad, err)
		}
	}
	store := &memoryCatalogStore{}
	catalog, _ := NewCatalog(store)
	if err := catalog.Initialize(); err != nil {
		t.Fatal(err)
	}
	store.writeErr = errors.New("disk failure")
	attachment := Attachment{ID: "a", ProjectID: "p", Identity: Identity{ContractVersion: 1, ProviderID: GitHubProviderID, InstanceID: "public", RepositoryID: "123"}, Checkouts: []CheckoutBinding{{ID: "c", HostID: "h", Path: "/repo"}}}
	if _, err := catalog.Attach(attachment, 1); err == nil {
		t.Fatal("accepted failed write")
	}
	items, revision, err := catalog.List()
	if err != nil || len(items) != 0 || revision != 1 {
		t.Fatalf("failed write changed catalog: %v %d %v", items, revision, err)
	}
}

func TestCatalogRejectsMalformedIdentityAndCheckout(t *testing.T) {
	for _, malformed := range []string{string([]byte{0xff}), string([]byte{0xfe})} {
		store := &memoryCatalogStore{}
		catalog, _ := NewCatalog(store)
		if err := catalog.Initialize(); err != nil {
			t.Fatal(err)
		}
		a := Attachment{ID: "a", ProjectID: "p", Identity: Identity{ContractVersion: 1, ProviderID: GitHubProviderID, InstanceID: "public", RepositoryID: "123"}, Checkouts: []CheckoutBinding{{ID: "c", HostID: "h", Path: "/repo"}}}
		a.Identity.RepositoryID = malformed
		if _, err := catalog.Attach(a, 1); !errors.Is(err, ErrInvalidAttachment) {
			t.Fatalf("accepted malformed identity: %v", err)
		}
		a.Identity.RepositoryID = "123"
		a.Checkouts[0].Path = "/" + malformed
		if _, err := catalog.Attach(a, 1); !errors.Is(err, ErrInvalidAttachment) {
			t.Fatalf("accepted malformed path: %v", err)
		}
		a.Checkouts[0].Path = "/repo"
		a.Identity.RepositoryID = "0123"
		if _, err := catalog.Attach(a, 1); !errors.Is(err, ErrInvalidAttachment) {
			t.Fatalf("accepted malformed GitHub ID: %v", err)
		}
	}
}

func TestCatalogBindsAndRetiresHostCheckout(t *testing.T) {
	store := &memoryCatalogStore{}
	catalog, _ := NewCatalog(store)
	if err := catalog.Initialize(); err != nil {
		t.Fatal(err)
	}
	a := Attachment{ID: "a", ProjectID: "p", Identity: Identity{ContractVersion: 1, ProviderID: GitHubProviderID, InstanceID: "public", RepositoryID: "123"}}
	if _, err := catalog.Attach(a, 1); err != nil {
		t.Fatal(err)
	}
	binding := CheckoutBinding{ID: "c", HostID: "h", Path: "/repo"}
	if _, err := catalog.BindCheckout("wrong", "a", binding, 2); err == nil {
		t.Fatal("bound another project's checkout")
	}
	if rev, err := catalog.BindCheckout("p", "a", binding, 2); err != nil || rev != 3 {
		t.Fatalf("bind: %d %v", rev, err)
	}
	if _, err := catalog.UnbindCheckout("p", "a", "c", 2); err == nil {
		t.Fatal("unbound with stale revision")
	}
	if rev, err := catalog.UnbindCheckout("p", "a", "c", 3); err != nil || rev != 4 {
		t.Fatalf("unbind: %d %v", rev, err)
	}
	if _, err := catalog.BindCheckout("p", "a", binding, 4); err == nil {
		t.Fatal("reused retired checkout ID")
	}
}

func TestCatalogRejectsUnpairedSurrogates(t *testing.T) {
	for _, raw := range []string{
		`{"version":1,"revision":1,"attachments":[],"retired_attachment_ids":["\ud800"],"retired_checkout_ids":[]}`,
		`{"version":1,"revision":1,"attachments":[],"retired_attachment_ids":["\udc00"],"retired_checkout_ids":[]}`,
	} {
		catalog, _ := NewCatalog(&memoryCatalogStore{data: []byte(raw)})
		if _, _, err := catalog.List(); !errors.Is(err, ErrCatalogCorrupt) {
			t.Fatalf("accepted unpaired surrogate: %v", err)
		}
	}
	if !uniqueJSONKeys([]byte(`{"value":"\ud83d\ude00"}`)) {
		t.Fatal("rejected valid surrogate pair")
	}
	if !uniqueJSONKeys([]byte(`{"value":"\\ud800"}`)) {
		t.Fatal("rejected literal escape text")
	}
}
