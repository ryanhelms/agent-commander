package harness

// statusChangeWatcher signals filesystem and Keychain changes that could
// affect a harness. Signals are coalesced; the monitor reads current state.
type statusChangeWatcher interface {
	SetPaths(directories []string) error
	Changes() <-chan struct{}
	// TakeKeychainChange clears the pending flag even when wakeups coalesce.
	TakeKeychainChange() bool
	Close()
}
