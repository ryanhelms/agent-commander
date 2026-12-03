//go:build !darwin

package privatestore

import "testing"

func TestBrokerAnchorUnsupported(t *testing.T) {
	anchor, err := OpenBrokerAnchor()
	if anchor != nil || err != ErrBrokerAnchorUnsupported {
		t.Fatal("unsupported platform returned an anchor")
	}
}
