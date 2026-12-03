//go:build darwin && cgo

package main

/*
#include <stdint.h>
*/
import "C"

import (
	"errors"

	"agentcommander.network/hostkit/privatestore"
)

const (
	statusOK          = 0
	statusUnavailable = 1
	statusInvalid     = 2
	statusUnsupported = 3
)

var bridgeAnchors = newAnchorTable(openNativeAnchor)

func bridgeStatus(err error) C.int {
	switch {
	case err == nil:
		return statusOK
	case errors.Is(err, errInvalidHandle):
		return statusInvalid
	case errors.Is(err, privatestore.ErrBrokerAnchorUnsupported):
		return statusUnsupported
	default:
		return statusUnavailable
	}
}

// ACBrokerAnchorOpen, ACBrokerAnchorValidate, and ACBrokerAnchorClose expose
// only a preliminary root-directory check. A successful result never grants
// access or proves checkout exclusion. The C caller must supply valid memory;
// this internal ABI does not authenticate a caller or validate arbitrary pointers.

//export ACBrokerAnchorOpen
func ACBrokerAnchorOpen(out *C.uint64_t) (status C.int) {
	defer func() {
		if recover() != nil {
			status = statusUnavailable
		}
	}()
	if out == nil {
		return statusInvalid
	}
	*out = 0
	id, err := bridgeAnchors.open()
	if err != nil {
		return bridgeStatus(err)
	}
	*out = C.uint64_t(id)
	return statusOK
}

//export ACBrokerAnchorValidate
func ACBrokerAnchorValidate(id C.uint64_t) (status C.int) {
	defer func() {
		if recover() != nil {
			status = statusUnavailable
		}
	}()
	return bridgeStatus(bridgeAnchors.validate(uint64(id)))
}

//export ACBrokerAnchorClose
func ACBrokerAnchorClose(id C.uint64_t) (status C.int) {
	defer func() {
		if recover() != nil {
			status = statusUnavailable
		}
	}()
	return bridgeStatus(bridgeAnchors.close(uint64(id)))
}

func main() {}
