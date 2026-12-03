//go:build !darwin

package privatestore

type BrokerAnchor struct{}

func OpenBrokerAnchor() (*BrokerAnchor, error) { return nil, ErrBrokerAnchorUnsupported }
func (*BrokerAnchor) Validate() error          { return ErrBrokerAnchorUnsupported }
func (*BrokerAnchor) Close() error             { return ErrBrokerAnchorUnsupported }
