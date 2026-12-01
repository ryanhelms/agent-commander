package harness

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
)

// CredentialObservation is private to the native monitor and service. The
// opaque profile ties the state to a physical directory, without account data.
type CredentialObservation struct {
	Profile string
	State   string
}

// ManagedCodexProfileID identifies a validated, private profile directory.
// Callers choose the managed profile before asking for its identity.
func ManagedCodexProfileID(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return resolveCodexProfile(path, info).identity()
}

func (p codexProfile) identity() string {
	dir := p.directoryID()
	if dir == "" {
		return ""
	}
	digest := sha256.Sum256([]byte(p.path + "\x00" + dir))
	return hex.EncodeToString(digest[:])
}

// CredentialChanges wakes the service's credential observer. Each wake asks
// the service to read the latest observation rather than carrying a status.
func (m *Monitor) CredentialChanges() <-chan struct{} { return m.credentialChanged }

func (m *Monitor) Done() <-chan struct{} { return m.ctx.Done() }

func (m *Monitor) CodexCredential() CredentialObservation {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.codexObservation
}

// recordCredentialObservation runs under the monitor lock and uses only the
// native probe result. Optional account lookups cannot change this state.
func (m *Monitor) recordCredentialObservation(profile, state string) {
	previous := m.codexObservation
	next := CredentialObservation{Profile: profile}
	if profile != "" {
		switch state {
		case SignedIn, SignedOut, Expired:
			next.State = state
		default:
			if previous.Profile == profile {
				next.State = previous.State
			}
		}
	}
	if next != previous {
		m.codexObservation = next
		wakeMonitor(m.credentialChanged)
	}
}
