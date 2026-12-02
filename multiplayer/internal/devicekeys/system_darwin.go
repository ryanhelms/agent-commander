package devicekeys

// System selects the native credential store for this build.
func System(account string) (Store, error) {
	return Keychain(account)
}
