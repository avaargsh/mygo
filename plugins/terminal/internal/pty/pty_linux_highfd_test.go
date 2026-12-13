//go:build linux && !android

package pty

import (
	"errors"
	"io"
	"os"
	"syscall"
	"testing"
	"time"
)

func TestLinuxWaitReadableHighFD(t *testing.T) {
	master, slaveName, err := openMaster()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	slave, err := os.OpenFile(slaveName, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer slave.Close()
	// Deliberately place the real PTY outside select's fixed fd_set.
	const minFD = 1024
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit); err != nil {
		t.Fatal(err)
	}
	if limit.Cur <= minFD {
		t.Skip("requires a descriptor above FD_SETSIZE")
	}
	fd, _, errno := syscall.Syscall(syscall.SYS_FCNTL, master.Fd(), syscall.F_DUPFD_CLOEXEC, uintptr(minFD))
	if errno != 0 {
		t.Fatal(errno)
	}
	high := os.NewFile(fd, "high-pty-master")
	defer high.Close()
	if _, err := slave.Write([]byte("ready\n")); err != nil {
		t.Fatal(err)
	}
	p := &PTY{sys: sys{master: high}}
	if err := p.waitReadable(); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 64)
	n, err := high.Read(buf)
	if err != nil || n == 0 {
		t.Fatalf("read = %d, %v", n, err)
	}
}

func TestLinuxWaitReadableClosed(t *testing.T) {
	master, _, err := openMaster()
	if err != nil {
		t.Fatal(err)
	}
	if err := master.Close(); err != nil {
		t.Fatal(err)
	}
	p := &PTY{sys: sys{master: master}}
	if err := p.waitReadable(); !errors.Is(err, io.EOF) {
		t.Fatalf("wait after Close = %v", err)
	}
}

func TestLinuxWaitReadableInterruptedByClose(t *testing.T) {
	master, slaveName, err := openMaster()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	slave, err := os.OpenFile(slaveName, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer slave.Close()
	p := &PTY{sys: sys{master: master}}
	done := make(chan error, 1)
	go func() { done <- p.waitReadable() }()
	select {
	case err := <-done:
		t.Fatalf("unexpected readiness before close: %v", err)
	case <-time.After(25 * time.Millisecond):
	}
	closed := make(chan error, 1)
	go func() { closed <- master.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close blocked on readiness wait")
	}
	select {
	case err := <-done:
		if !errors.Is(err, io.EOF) {
			t.Fatalf("wait after close = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("readiness wait outlived close")
	}
}
