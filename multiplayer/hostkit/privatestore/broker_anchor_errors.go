package privatestore

import "errors"

var ErrBrokerAnchorUnavailable = errors.New("broker security anchor unavailable")
var ErrBrokerAnchorUnsupported = errors.New("broker security anchor unsupported on this platform")
