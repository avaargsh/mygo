//go:build unix

package core

import (
	"os"
	"syscall"
)

const fileBrowserOpenFlags = os.O_RDONLY | syscall.O_NONBLOCK
