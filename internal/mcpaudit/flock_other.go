//go:build !unix

package mcpaudit

import "os"

func lockFileExclusive(_ *os.File) error {
	return nil
}

func unlockFile(_ *os.File) error {
	return nil
}
