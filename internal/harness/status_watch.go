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

// A native watcher can follow exact files and directories without relying on
// delivery from the FSEvents daemon.
type vnodeChangeWatcher interface {
	SetVnodePaths(files, directories []string) error
}
