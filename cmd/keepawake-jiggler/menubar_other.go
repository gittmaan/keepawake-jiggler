//go:build !darwin

package main

import (
	"errors"

	"keepawake-jiggler/internal/core"
)

// runMenuBar is only implemented on macOS.
func runMenuBar(cfg config, backend core.Backend, hidden bool) error {
	return errors.New("-menubar is only supported on macOS")
}
