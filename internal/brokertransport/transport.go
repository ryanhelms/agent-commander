// Package brokertransport provides a non-secret broker diagnostic only. It
// grants no authority, authenticates no user/session/worker, and is not wired
// into the service. The shipped broker currently accepts a different client
// role, so the service role remains unavailable until explicitly coordinated.
package brokertransport

import "agentcommander/internal/brokertransport/driver"

var ErrUnavailable = driver.ErrUnavailable
