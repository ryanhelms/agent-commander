package service

import (
	"os"
	"testing"

	"agentcommander/internal/plugins/pluginfixture"
)

// pageFixtureMode makes the test binary serve as the fixture page plugin,
// for tests that install it as a real plugin process.
const pageFixtureMode = "SERVICE_PAGE_FIXTURE"

func TestMain(m *testing.M) {
	if os.Getenv(pageFixtureMode) == "pages" {
		pluginfixture.ServePages()
		return
	}
	os.Exit(m.Run())
}
