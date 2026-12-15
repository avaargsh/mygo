//go:build !linux

package main

import "errors"

func configureMigrationSearch(h *workspaceHost, path string) error {
	return errors.New("managed migration search is available only on Linux amd64")
}

func recoverMigrationSearchConfig(h *workspaceHost, path string) error {
	return errors.New("managed migration recovery is available only on Linux amd64")
}
