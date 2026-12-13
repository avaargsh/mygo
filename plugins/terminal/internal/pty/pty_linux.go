//go:build !android

package pty

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"syscall"
	"unsafe"
)

func openMaster() (*os.File, string, error) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, "", fmt.Errorf("pty: %w", err)
	}
	var unlock int32
	if err := ioctl(master, syscall.TIOCSPTLCK, unsafe.Pointer(&unlock)); err != nil {
		master.Close()
		return nil, "", fmt.Errorf("pty: unlocking: %w", err)
	}
	var n uint32
	if err := ioctl(master, syscall.TIOCGPTN, unsafe.Pointer(&n)); err != nil {
		master.Close()
		return nil, "", fmt.Errorf("pty: %w", err)
	}
	return master, "/dev/pts/" + strconv.Itoa(int(n)), nil
}

// waitReadable waits until the master has output, for a read that came back
// with EAGAIN because the os package could not make the descriptor one its
// poller waits on.
func (p *PTY) waitReadable() error {
	conn, err := p.master.SyscallConn()
	if errors.Is(err, os.ErrClosed) {
		return io.EOF
	}
	if err != nil {
		return err
	}
	// pollfd uses the Linux UAPI layout. Unlike select, ppoll accepts
	// descriptors above FD_SETSIZE. Bound each Control call so Close can
	// release the file even when the slave produces no output.
	const pollIn, pollNval = 0x0001, 0x0020
	for {
		var n uintptr
		var errno syscall.Errno
		var revents int16
		err := conn.Control(func(fd uintptr) {
			pfd := struct {
				fd              int32
				events, revents int16
			}{fd: int32(fd), events: pollIn}
			timeout := syscall.NsecToTimespec(100 * 1000 * 1000)
			n, _, errno = syscall.Syscall6(syscall.SYS_PPOLL, uintptr(unsafe.Pointer(&pfd)), 1, uintptr(unsafe.Pointer(&timeout)), 0, 0, 0)
			revents = pfd.revents
		})
		if err != nil {
			// RawControl may report the runtime's unwrapped closing error.
			// Stat uses os.File's public error contract to recognize Close.
			if _, statErr := p.master.Stat(); errors.Is(statErr, os.ErrClosed) {
				return io.EOF
			}
			return err
		}
		if errno == syscall.EINTR {
			continue
		}
		if errno != 0 {
			return errno
		}
		if revents&pollNval != 0 {
			return syscall.EBADF
		}
		if n != 0 {
			// Read handles data, hangup and error as usual.
			return nil
		}
	}
}
