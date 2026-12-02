//go:build !darwin && !linux

package privatestore

import "errors"

var (
	ErrRegistryUninitialized        = errors.New("security instance registry is not initialized")
	ErrRegistryInitialized          = errors.New("security instance registry is already initialized")
	ErrRegistryRecoveryRequired     = errors.New("security instance registry requires recovery")
	ErrRegistryCorrupt              = errors.New("security instance registry is corrupt")
	ErrRegistryConfirmationRequired = errors.New("security instance registry requires durability confirmation")
	ErrInstanceNotEnrolled          = errors.New("service instance is not enrolled")
	ErrInstanceRelocated            = errors.New("service instance directory was relocated")
	ErrInstanceReplaced             = errors.New("service instance directory was replaced")
	ErrInstanceIdentityUnavailable  = errors.New("service instance filesystem identity unavailable")
)

type InstanceRegistry struct{}

func OpenInstanceRegistry(CheckoutRoots) (*InstanceRegistry, error) { return nil, ErrUnsupported }
func (*InstanceRegistry) Close() error                              { return ErrUnsupported }
func (*InstanceRegistry) Initialize() error                         { return ErrUnsupported }
func (*InstanceRegistry) Confirm() error                            { return ErrUnsupported }
func (*InstanceRegistry) Resolve(string) (string, error)            { return "", ErrUnsupported }
func (*InstanceRegistry) Enroll(string) (string, error)             { return "", ErrUnsupported }
