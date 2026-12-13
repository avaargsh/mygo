//go:build !unix

package core

import "os"

const fileBrowserOpenFlags = os.O_RDONLY
