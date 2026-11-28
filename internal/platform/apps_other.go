//go:build !darwin

package platform

import (
	"errors"

	"keepawake-jiggler/internal/core"
)

// RunningApps lists the applications that have a normal window.
func RunningApps() ([]string, error) {
	return nil, errors.New("listing running apps is only supported on macOS")
}

// AllTargets lists windows to aim at. Off macOS that is just ListTargets.
func AllTargets(b core.Backend) ([]core.Target, error) {
	return b.ListTargets()
}
