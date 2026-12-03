package repositories

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const catalogFile = "repository-attachments.json"
const catalogLimit = 4 << 20

var (
	ErrCatalogMissing    = errors.New("repository attachment catalog is not initialized")
	ErrCatalogExists     = errors.New("repository attachment catalog already exists")
	ErrCatalogCorrupt    = errors.New("repository attachment catalog is invalid")
	ErrInvalidAttachment = errors.New("repository attachment is invalid")
	ErrInvalidProjectID  = errors.New("repository project ID is invalid")
	catalogID            = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
	catalogProviderID    = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)
)

// Attachment is one project's relationship to a provider repository.
// Checkout bindings have their own IDs and host scope. An identity may occur
// in multiple projects. This record
// contains no credentials or grants; a trusted service must validate the
// origin and authorize each operation independently.
type Attachment struct {
	ID        string            `json:"id"`
	ProjectID string            `json:"project_id"`
	Identity  Identity          `json:"identity"`
	Checkouts []CheckoutBinding `json:"checkouts"`
}

type CheckoutBinding struct {
	ID     string `json:"id"`
	HostID string `json:"host_id"`
	Path   string `json:"path"`
}

type catalogDocument struct {
	Version              int          `json:"version"`
	Revision             uint64       `json:"revision"`
	Attachments          []Attachment `json:"attachments"`
	RetiredAttachmentIDs []string     `json:"retired_attachment_ids"`
	RetiredCheckoutIDs   []string     `json:"retired_checkout_ids"`
}

// CatalogStore must be a service-owned protected store with serialized,
// durable atomic updates across all handles.
// OpenDirectory alone does not establish a protected store.
type CatalogStore interface {
	ReadEntry(name string, maxBytes int64) ([]byte, bool, error)
	UpdateAtomic(name string, maxBytes int64, update func([]byte, bool) ([]byte, error)) error
}

// Catalog persists attachment facts. It does not authenticate or authorize a
// caller, verify provider identity, migrate legacy paths, or launch workers.
type Catalog struct {
	store CatalogStore
}

func NewCatalog(store CatalogStore) (*Catalog, error) {
	if store == nil {
		return nil, errors.New("repository catalog store is required")
	}
	// An interface can contain a nil pointer (or another nilable value) while
	// itself being non-nil. Reject it before invoking store methods.
	value := reflect.ValueOf(store)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		if value.IsNil() {
			return nil, errors.New("repository catalog store is required")
		}
	}
	return &Catalog{store: store}, nil
}

// Initialize is an explicit first enrollment. Missing state is never silently
// treated as an empty catalog by reads or updates. A caller must first check
// its independent enrollment/recovery state before invoking this method.
func (c *Catalog) Initialize() error {
	return c.store.UpdateAtomic(catalogFile, catalogLimit, func(_ []byte, exists bool) ([]byte, error) {
		if exists {
			return nil, ErrCatalogExists
		}
		return encodeCatalog(catalogDocument{Version: 1, Revision: 1, Attachments: []Attachment{}, RetiredAttachmentIDs: []string{}, RetiredCheckoutIDs: []string{}})
	})
}

func (c *Catalog) List() ([]Attachment, uint64, error) {
	document, err := c.read()
	if err != nil {
		return nil, 0, err
	}
	return document.Attachments, document.Revision, nil
}

// ListProject selects attachments for exactly one project from the current
// catalog revision. The service must authorize the resolved project before
// calling; this filter does not authenticate, authorize or redact paths.
func (c *Catalog) ListProject(projectID string) ([]Attachment, uint64, error) {
	if !catalogID.MatchString(projectID) {
		return nil, 0, ErrInvalidProjectID
	}
	document, err := c.read()
	if err != nil {
		return nil, 0, err
	}
	attachments := make([]Attachment, 0)
	for _, attachment := range document.Attachments {
		if attachment.ProjectID == projectID {
			attachments = append(attachments, attachment)
		}
	}
	return attachments, document.Revision, nil
}

// Attach records a service-verified attachment after authorization. IDs must
// be service-generated; neither the checkout nor locator itself is a grant.
// A write error can have an uncertain outcome; the caller must use its
// store's recovery contract before retrying. A reread alone does not prove
// that a successful rename was durable.
func (c *Catalog) Attach(attachment Attachment, expectedRevision uint64) (uint64, error) {
	return c.mutate(expectedRevision, func(document *catalogDocument) error {
		if !validAttachment(attachment) {
			return ErrInvalidAttachment
		}
		for _, id := range document.RetiredAttachmentIDs {
			if id == attachment.ID {
				return errors.New("repository attachment ID is retired")
			}
		}
		for _, checkout := range attachment.Checkouts {
			for _, id := range document.RetiredCheckoutIDs {
				if id == checkout.ID {
					return errors.New("repository checkout ID is retired")
				}
			}
		}
		for _, current := range document.Attachments {
			if current.ID == attachment.ID || current.ProjectID == attachment.ProjectID && current.Identity == attachment.Identity {
				return errors.New("repository attachment already exists")
			}
			for _, oldCheckout := range current.Checkouts {
				for _, newCheckout := range attachment.Checkouts {
					if oldCheckout.ID == newCheckout.ID || (oldCheckout.HostID == newCheckout.HostID && oldCheckout.Path == newCheckout.Path && (current.ProjectID == attachment.ProjectID || current.Identity != attachment.Identity)) {
						return errors.New("repository checkout already exists")
					}
				}
			}
		}
		document.Attachments = append(document.Attachments, attachment)
		return nil
	})
}

// Detach removes only the recorded relationship. It never deletes a checkout
// or a provider repository. The service authorizes the selected project first.
func (c *Catalog) Detach(projectID, attachmentID string, expectedRevision uint64) (uint64, error) {
	return c.mutate(expectedRevision, func(document *catalogDocument) error {
		for i, current := range document.Attachments {
			if current.ProjectID != projectID || current.ID != attachmentID {
				continue
			}
			document.RetiredAttachmentIDs = append(document.RetiredAttachmentIDs, current.ID)
			for _, checkout := range current.Checkouts {
				document.RetiredCheckoutIDs = append(document.RetiredCheckoutIDs, checkout.ID)
			}
			document.Attachments = append(document.Attachments[:i], document.Attachments[i+1:]...)
			return nil
		}
		return errors.New("repository attachment not found")
	})
}

// BindCheckout records a host-scoped checkout for a verified attachment. The
// service verifies the actual host, filesystem and provider identity first.
func (c *Catalog) BindCheckout(projectID, attachmentID string, binding CheckoutBinding, expectedRevision uint64) (uint64, error) {
	return c.mutate(expectedRevision, func(document *catalogDocument) error {
		for _, id := range document.RetiredCheckoutIDs {
			if id == binding.ID {
				return errors.New("repository checkout ID is retired")
			}
		}
		selected := -1
		for i, current := range document.Attachments {
			if current.ID == attachmentID && current.ProjectID == projectID {
				selected = i
				break
			}
		}
		if selected < 0 {
			return errors.New("repository attachment not found")
		}
		for _, current := range document.Attachments {
			for _, checkout := range current.Checkouts {
				if checkout.ID == binding.ID || checkout.HostID == binding.HostID && checkout.Path == binding.Path && (current.ProjectID == projectID || current.Identity != document.Attachments[selected].Identity) {
					return errors.New("repository checkout already exists")
				}
			}
		}
		document.Attachments[selected].Checkouts = append(document.Attachments[selected].Checkouts, binding)
		if !validAttachment(document.Attachments[selected]) {
			return ErrInvalidAttachment
		}
		return nil
	})
}

// UnbindCheckout retires a checkout ID without touching its files.
func (c *Catalog) UnbindCheckout(projectID, attachmentID, checkoutID string, expectedRevision uint64) (uint64, error) {
	return c.mutate(expectedRevision, func(document *catalogDocument) error {
		for i := range document.Attachments {
			attachment := &document.Attachments[i]
			if attachment.ProjectID != projectID || attachment.ID != attachmentID {
				continue
			}
			for j, checkout := range attachment.Checkouts {
				if checkout.ID != checkoutID {
					continue
				}
				document.RetiredCheckoutIDs = append(document.RetiredCheckoutIDs, checkout.ID)
				attachment.Checkouts = append(attachment.Checkouts[:j], attachment.Checkouts[j+1:]...)
				return nil
			}
		}
		return errors.New("repository checkout not found")
	})
}

func (c *Catalog) read() (catalogDocument, error) {
	var document catalogDocument
	raw, exists, err := c.store.ReadEntry(catalogFile, catalogLimit)
	if err != nil {
		return document, err
	}
	if !exists {
		return document, ErrCatalogMissing
	}
	return decodeCatalog(raw)
}

func decodeCatalog(raw []byte) (catalogDocument, error) {
	var document catalogDocument
	if !uniqueJSONKeys(raw) {
		return catalogDocument{}, ErrCatalogCorrupt
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&document) != nil || decoder.Decode(new(any)) != io.EOF || document.Version != 1 || document.Revision == 0 || document.Attachments == nil || document.RetiredAttachmentIDs == nil || document.RetiredCheckoutIDs == nil {
		return catalogDocument{}, ErrCatalogCorrupt
	}
	ids, checkoutIDs := map[string]bool{}, map[string]bool{}
	checkouts := map[string]bool{}
	checkoutIdentities := map[string]Identity{}
	for _, id := range document.RetiredAttachmentIDs {
		if !catalogID.MatchString(id) || ids[id] {
			return catalogDocument{}, ErrCatalogCorrupt
		}
		ids[id] = true
	}
	for _, id := range document.RetiredCheckoutIDs {
		if !catalogID.MatchString(id) || checkoutIDs[id] {
			return catalogDocument{}, ErrCatalogCorrupt
		}
		checkoutIDs[id] = true
	}
	identities := map[struct {
		ProjectID string
		Identity  Identity
	}]bool{}
	for _, a := range document.Attachments {
		identityKey := struct {
			ProjectID string
			Identity  Identity
		}{a.ProjectID, a.Identity}
		if !validAttachment(a) || ids[a.ID] || identities[identityKey] {
			return catalogDocument{}, ErrCatalogCorrupt
		}
		ids[a.ID], identities[identityKey] = true, true
		for _, checkout := range a.Checkouts {
			key := a.ProjectID + "\x00" + checkout.HostID + "\x00" + checkout.Path
			pathKey := checkout.HostID + "\x00" + checkout.Path
			identity, exists := checkoutIdentities[pathKey]
			if checkoutIDs[checkout.ID] || checkouts[key] || exists && identity != a.Identity {
				return catalogDocument{}, ErrCatalogCorrupt
			}
			checkoutIDs[checkout.ID], checkouts[key] = true, true
			checkoutIdentities[pathKey] = a.Identity
		}
	}
	return document, nil
}

// Go's JSON decoder accepts case-insensitive field names, so reject duplicate
// decoded keys before decoding security-relevant attachment identities.
func uniqueJSONKeys(raw []byte) bool {
	if !utf8.Valid(raw) || !validSurrogateEscapes(raw) {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	var value func(int) bool
	value = func(depth int) bool {
		if depth > 32 {
			return false
		}
		token, err := decoder.Token()
		if err != nil {
			return false
		}
		delim, ok := token.(json.Delim)
		if !ok {
			return true
		}
		switch delim {
		case '{':
			keys := []string{}
			for decoder.More() {
				if len(keys) >= 16 {
					return false
				}
				token, err := decoder.Token()
				key, ok := token.(string)
				if err != nil || !ok {
					return false
				}
				for _, previous := range keys {
					if strings.EqualFold(previous, key) {
						return false
					}
				}
				keys = append(keys, key)
				if !value(depth + 1) {
					return false
				}
			}
			end, err := decoder.Token()
			return err == nil && end == json.Delim('}')
		case '[':
			for decoder.More() {
				if !value(depth + 1) {
					return false
				}
			}
			end, err := decoder.Token()
			return err == nil && end == json.Delim(']')
		default:
			return false
		}
	}
	if !value(0) {
		return false
	}
	_, err := decoder.Token()
	return err == io.EOF
}

// encoding/json replaces unpaired UTF-16 escapes with U+FFFD; accepting that
// conversion could change a persisted provider identity or checkout path.
func validSurrogateEscapes(raw []byte) bool {
	inString := false
	for i := 0; i < len(raw); i++ {
		switch raw[i] {
		case '"':
			inString = !inString
		case '\\':
			if !inString {
				continue
			}
			i++
			if i >= len(raw) {
				return false
			}
			if raw[i] != 'u' {
				continue
			}
			if i+4 >= len(raw) {
				return false
			}
			n, err := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
			if err != nil {
				return false
			}
			i += 4
			if n >= 0xdc00 && n <= 0xdfff {
				return false
			}
			if n >= 0xd800 && n <= 0xdbff {
				if i+6 >= len(raw) || raw[i+1] != '\\' || raw[i+2] != 'u' {
					return false
				}
				low, err := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
				if err != nil || low < 0xdc00 || low > 0xdfff {
					return false
				}
				i += 6
			}
		}
	}
	return true
}

func (c *Catalog) mutate(expected uint64, change func(*catalogDocument) error) (uint64, error) {
	var revision uint64
	err := c.store.UpdateAtomic(catalogFile, catalogLimit, func(raw []byte, exists bool) ([]byte, error) {
		if !exists {
			return nil, ErrCatalogMissing
		}
		document, err := decodeCatalog(raw)
		if err != nil {
			return nil, err
		}
		if document.Revision != expected {
			return nil, errors.New("repository attachment catalog revision changed")
		}
		if document.Revision == ^uint64(0) {
			return nil, ErrCatalogCorrupt
		}
		if err := change(&document); err != nil {
			return nil, err
		}
		document.Revision++
		revision = document.Revision
		return encodeCatalog(document)
	})
	if err != nil {
		return 0, err
	}
	return revision, nil
}

func encodeCatalog(document catalogDocument) ([]byte, error) {
	raw, err := json.Marshal(document)
	if err != nil {
		return nil, err
	}
	if len(raw) > catalogLimit {
		return nil, fmt.Errorf("%w: size limit exceeded", ErrCatalogCorrupt)
	}
	return raw, nil
}

func validAttachment(a Attachment) bool {
	id := a.Identity
	if !(catalogID.MatchString(a.ID) && catalogID.MatchString(a.ProjectID) && id.ContractVersion == 1 &&
		len(id.ProviderID) <= 64 && catalogProviderID.MatchString(id.ProviderID) && catalogID.MatchString(id.InstanceID) &&
		utf8.ValidString(id.RepositoryID) && len(id.RepositoryID) > 0 && len(id.RepositoryID) <= 512 && !strings.ContainsFunc(id.RepositoryID, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })) {
		return false
	}
	if id.ProviderID == GitHubProviderID {
		n, err := strconv.ParseInt(id.RepositoryID, 10, 64)
		if err != nil || n <= 0 || strconv.FormatInt(n, 10) != id.RepositoryID {
			return false
		}
	}
	ids, paths := map[string]bool{}, map[string]bool{}
	for _, checkout := range a.Checkouts {
		key := checkout.HostID + "\x00" + checkout.Path
		if !catalogID.MatchString(checkout.ID) || !catalogID.MatchString(checkout.HostID) || !utf8.ValidString(checkout.Path) || !filepath.IsAbs(checkout.Path) || filepath.Clean(checkout.Path) != checkout.Path || strings.ContainsRune(checkout.Path, 0) || ids[checkout.ID] || paths[key] {
			return false
		}
		ids[checkout.ID], paths[key] = true, true
	}
	return true
}
