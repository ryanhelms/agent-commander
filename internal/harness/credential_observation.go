package harness

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"runtime"
	"syscall"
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

func (p codexProfile) directoryID() string { return credentialDirectoryID(p.info) }

func credentialDirectoryID(info os.FileInfo) string {
	if info != nil {
		if stat, ok := info.Sys().(*syscall.Stat_t); ok {
			device := uint64(stat.Dev)
			if runtime.GOOS == "darwin" {
				device = uint64(uint32(stat.Dev))
			}
			return fmt.Sprintf("%d:%d", device, uint64(stat.Ino))
		}
	}
	return ""
}

// CredentialChanges wakes the service's credential observer. Each wake asks
// the service to read the latest observation rather than carrying a status.
func (m *Monitor) CredentialChanges() <-chan struct{} { return m.credentialChanged }

func (m *Monitor) Done() <-chan struct{} { return m.ctx.Done() }

func (m *Monitor) CodexCredential() CredentialObservation {
	codex, _ := m.WorkerCredentials()
	return codex
}

func (m *Monitor) ClaudeCredential() CredentialObservation {
	_, claude := m.WorkerCredentials()
	return claude
}

// WorkerCredentials returns the latest observations from one monitor revision.
func (m *Monitor) WorkerCredentials() (codex, claude CredentialObservation) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.codexObservation, m.claudeObservation
}

// recordCredentialObservation runs under the monitor lock and uses only the
// native probe result. Optional account lookups cannot change this state.
func (m *Monitor) recordCredentialObservation(current *CredentialObservation, next CredentialObservation) {
	if next.Profile == "" {
		next.State = ""
	} else {
		switch next.State {
		case SignedIn, SignedOut, Expired:
		default:
			next.State = ""
			if current.Profile == next.Profile {
				next.State = current.State
			}
		}
	}
	if next != *current {
		*current = next
		wakeMonitor(m.credentialChanged)
	}
}
