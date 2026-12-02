package devicekeys

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	secretBus        = "org.freedesktop.secrets"
	secretPrefix     = "org.freedesktop.Secret."
	secretRoot       = dbus.ObjectPath("/org/freedesktop/secrets")
	secretAttributes = secretPrefix + "Item.Attributes"
)

var (
	errSecretUnavailable = errors.New("Linux Secret Service is unavailable; start a Secret Service provider for this user")
	errSecretLocked      = errors.New("Linux device keyring is locked; unlock your default Secret Service collection")
	errSecretCollection  = errors.New("Linux Secret Service needs a persistent default collection")
	errSecretRequest     = errors.New("Linux Secret Service could not complete the device keystore operation")
)

// System selects the native credential store for this build.
func System(account string) (Store, error) {
	if account == "" {
		return nil, errors.New("device keystore account is required")
	}
	return secretStore{account: account}, nil
}

type secretStore struct{ account string }

type secretValue struct {
	Session     dbus.ObjectPath
	Parameters  []byte
	Value       []byte
	ContentType string
}

func (s secretStore) attributes() map[string]string {
	return map[string]string{"service": "local.agentcommander.network", "account": s.account}
}

// withCollection limits every operation to the current persistent collection.
// A locked or unavailable keyring must never be treated as a missing device.
func (s secretStore) withCollection(run func(context.Context, *dbus.Conn, dbus.BusObject) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	address := os.Getenv("DBUS_SESSION_BUS_ADDRESS")
	if address == "" {
		dir := os.Getenv("XDG_RUNTIME_DIR")
		if dir == "" {
			dir = filepath.Join("/run/user", strconv.Itoa(os.Getuid()))
		}
		address = "unix:path=" + filepath.Join(dir, "bus")
	}
	if !strings.HasPrefix(address, "unix:") || strings.Contains(address, ";") {
		return errSecretUnavailable
	}
	conn, err := dbus.Connect(address, dbus.WithContext(ctx))
	if err != nil {
		return errSecretUnavailable
	}
	defer conn.Close()

	service := conn.Object(secretBus, secretRoot)
	var collectionPath, sessionPath dbus.ObjectPath
	if err := service.CallWithContext(ctx, secretPrefix+"Service.ReadAlias", 0, "default").Store(&collectionPath); err != nil {
		return errSecretUnavailable
	}
	if err := service.CallWithContext(ctx, secretPrefix+"Service.ReadAlias", 0, "session").Store(&sessionPath); err != nil {
		return errSecretRequest
	}
	if collectionPath == "/" || collectionPath == sessionPath || !collectionPath.IsValid() {
		return errSecretCollection
	}
	collection := conn.Object(secretBus, collectionPath)
	var property dbus.Variant
	if err := collection.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, secretPrefix+"Collection", "Locked").Store(&property); err != nil {
		return errSecretRequest
	}
	locked, ok := property.Value().(bool)
	if !ok {
		return errSecretRequest
	}
	if locked {
		return errSecretLocked
	}
	return run(ctx, conn, collection)
}

func (s secretStore) find(ctx context.Context, collection dbus.BusObject) (dbus.ObjectPath, error) {
	var items []dbus.ObjectPath
	if err := collection.CallWithContext(ctx, secretPrefix+"Collection.SearchItems", 0, s.attributes()).Store(&items); err != nil {
		return "", errSecretRequest
	}
	switch len(items) {
	case 0:
		return "", os.ErrNotExist
	case 1:
		return items[0], nil
	default:
		return "", errors.New("Linux Secret Service has duplicate device entries")
	}
}

func withSecretSession(ctx context.Context, conn *dbus.Conn, run func(dbus.ObjectPath) error) error {
	var output dbus.Variant
	var session dbus.ObjectPath
	// Secret Service's standard local session runs on this user's Unix D-Bus.
	// The provider owns encryption of the persistent collection.
	err := conn.Object(secretBus, secretRoot).CallWithContext(ctx, secretPrefix+"Service.OpenSession", 0, "plain", dbus.MakeVariant("")).Store(&output, &session)
	if err != nil || session == "/" || !session.IsValid() {
		return errSecretRequest
	}
	defer conn.Object(secretBus, session).CallWithContext(ctx, secretPrefix+"Session.Close", dbus.FlagNoReplyExpected)
	return run(session)
}

func (s secretStore) Load() ([]byte, error) {
	var secret secretValue
	err := s.withCollection(func(ctx context.Context, conn *dbus.Conn, collection dbus.BusObject) error {
		item, err := s.find(ctx, collection)
		if err != nil {
			return err
		}
		return withSecretSession(ctx, conn, func(session dbus.ObjectPath) error {
			err := conn.Object(secretBus, item).CallWithContext(ctx, secretPrefix+"Item.GetSecret", 0, session).Store(&secret)
			if err != nil || secret.Session != session || len(secret.Parameters) != 0 || len(secret.Value) == 0 || len(secret.Value) > maxRecord {
				return errSecretRequest
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	return secret.Value, nil
}

func (s secretStore) Save(data []byte) error {
	if len(data) == 0 || len(data) > maxRecord {
		return errors.New("invalid credential record size")
	}
	return s.withCollection(func(ctx context.Context, conn *dbus.Conn, collection dbus.BusObject) error {
		item, err := s.find(ctx, collection)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return withSecretSession(ctx, conn, func(session dbus.ObjectPath) error {
			secret := secretValue{Session: session, Value: data, ContentType: "application/octet-stream"}
			if item != "" {
				if err := conn.Object(secretBus, item).CallWithContext(ctx, secretPrefix+"Item.SetSecret", 0, secret).Err; err != nil {
					return errSecretRequest
				}
				return nil
			}
			properties := map[string]dbus.Variant{
				secretPrefix + "Item.Label": dbus.MakeVariant("Agent Commander relay device"),
				secretAttributes:            dbus.MakeVariant(s.attributes()),
			}
			var created, prompt dbus.ObjectPath
			err := collection.CallWithContext(ctx, secretPrefix+"Collection.CreateItem", 0, properties, secret, true).Store(&created, &prompt)
			if err != nil || created == "/" || !created.IsValid() || prompt != "/" {
				return errSecretRequest
			}
			return nil
		})
	})
}

func (s secretStore) Delete() error {
	return s.withCollection(func(ctx context.Context, conn *dbus.Conn, collection dbus.BusObject) error {
		item, err := s.find(ctx, collection)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		var prompt dbus.ObjectPath
		if err := conn.Object(secretBus, item).CallWithContext(ctx, secretPrefix+"Item.Delete", 0).Store(&prompt); err != nil || prompt != "/" {
			return errSecretRequest
		}
		return nil
	})
}
