//go:build darwin || linux

package repositories

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"agentcommander.network/hostkit/privatestore"
)

func TestCatalogWithProtectedStoreAcrossRestart(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, state := filepath.Join(base, "home"), filepath.Join(base, "state")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	open := func() *privatestore.Directory {
		store, err := privatestore.OpenSecurityStore(state, func() ([]string, error) { return nil, nil })
		if err != nil {
			t.Fatal(err)
		}
		return store
	}
	store := open()
	catalog, _ := NewCatalog(store)
	if err := catalog.Initialize(); err != nil {
		t.Fatal(err)
	}
	attachment := Attachment{ID: "a", ProjectID: "p", Identity: Identity{ContractVersion: 1, ProviderID: GitHubProviderID, InstanceID: "public", RepositoryID: "123"}, Checkouts: []CheckoutBinding{{ID: "c", HostID: "h", Path: "/repo"}}}
	if _, err := catalog.Attach(attachment, 1); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store = open()
	defer store.Close()
	catalog, _ = NewCatalog(store)
	items, revision, err := catalog.List()
	if err != nil || revision != 2 || len(items) != 1 || !reflect.DeepEqual(items[0], attachment) {
		t.Fatalf("restart: %+v %d %v", items, revision, err)
	}
	if _, err := catalog.Detach("p", "a", 2); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store = open()
	defer store.Close()
	catalog, _ = NewCatalog(store)
	if _, err := catalog.Attach(attachment, 3); err == nil {
		t.Fatal("reused retired attachment after restart")
	}
	entries, err := os.ReadDir(state)
	if err != nil || len(entries) != 0 {
		t.Fatalf("service state contains attachment catalog: %v %v", entries, err)
	}
}

func TestCatalogWithJournaledInstanceStore(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, state := filepath.Join(base, "home"), filepath.Join(base, "state")
	for _, path := range []string{home, state} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	roots := func() ([]string, error) { return nil, nil }
	registry, err := privatestore.OpenInstanceRegistry(roots)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Initialize(); err != nil {
		t.Fatal(err)
	}
	if err := registry.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := privatestore.InitializeInstanceStore(state, roots)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := NewCatalog(store)
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.Initialize(); err != nil {
		t.Fatal(err)
	}
	a := Attachment{ID: "a", ProjectID: "p", Identity: Identity{ContractVersion: 1, ProviderID: GitHubProviderID, InstanceID: "public", RepositoryID: "123"}}
	if _, err := catalog.Attach(a, 1); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = privatestore.OpenInstanceStore(state, roots)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	catalog, _ = NewCatalog(store)
	items, revision, err := catalog.List()
	if err != nil || len(items) != 1 || revision != 2 || !reflect.DeepEqual(items[0], a) {
		t.Fatalf("journaled restart: %+v %d %v", items, revision, err)
	}
	entries, err := os.ReadDir(state)
	if err != nil || len(entries) != 0 {
		t.Fatalf("service state contains private records: %v %v", entries, err)
	}
}

func TestCatalogDistinguishesVanishedInventoryFromMissingRecord(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, state, checkout := filepath.Join(base, "home"), filepath.Join(base, "state"), filepath.Join(base, "checkout")
	for _, path := range []string{home, state, checkout} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	store, err := privatestore.OpenSecurityStore(state, func() ([]string, error) { return []string{checkout}, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	catalog, _ := NewCatalog(store)
	if err := catalog.Initialize(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(checkout); err != nil {
		t.Fatal(err)
	}
	if _, _, err := catalog.List(); err == nil || errors.Is(err, ErrCatalogMissing) {
		t.Fatalf("inventory failure misidentified: %v", err)
	}
	if err := catalog.Initialize(); err == nil {
		t.Fatal("initialized while inventory was unavailable")
	}
}

func TestCatalogHandlesSerializeUpdates(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, state := filepath.Join(base, "home"), filepath.Join(base, "state")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	store, err := privatestore.OpenSecurityStore(state, func() ([]string, error) { return nil, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	first, _ := NewCatalog(store)
	second, _ := NewCatalog(store)
	if err := first.Initialize(); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for i, catalog := range []*Catalog{first, second} {
		wg.Add(1)
		go func(i int, c *Catalog) {
			defer wg.Done()
			<-start
			a := Attachment{ID: []string{"a", "b"}[i], ProjectID: "p", Identity: Identity{ContractVersion: 1, ProviderID: GitHubProviderID, InstanceID: "public", RepositoryID: []string{"1", "2"}[i]}}
			_, err := c.Attach(a, 1)
			results <- err
		}(i, catalog)
	}
	close(start)
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		}
	}
	items, rev, err := first.List()
	if err != nil || success != 1 || rev != 2 || len(items) != 1 {
		t.Fatalf("concurrent update: success %d revision %d items %d error %v", success, rev, len(items), err)
	}
}
