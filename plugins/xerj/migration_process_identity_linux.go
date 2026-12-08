package xerj

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// verifyMigrationProcessIdentity measures a directly owned Linux child at a
// point in time. The owner must separately ensure lifecycle and root stability.
func verifyMigrationProcessIdentity(ctx context.Context, pid int, digest string, args []string, port int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if pid <= 0 || port < 1 || port > 65535 || len(args) == 0 || len(digest) != 64 || strings.ToLower(digest) != digest {
		return errors.New("invalid process identity expectation")
	}
	if _, err := hex.DecodeString(digest); err != nil {
		return errors.New("invalid executable digest")
	}
	proc := filepath.Join("/proc", strconv.Itoa(pid))
	parentNS, err := os.Stat("/proc/self/ns/net")
	if err != nil {
		return err
	}
	childNS, err := os.Stat(filepath.Join(proc, "ns", "net"))
	if err != nil {
		return err
	}
	if !os.SameFile(parentNS, childNS) {
		return errors.New("child network namespace differs")
	}
	f, err := os.Open(filepath.Join(proc, "exe"))
	if err != nil {
		return fmt.Errorf("process executable unavailable: %w", err)
	}
	hash := sha256.New()
	buf := make([]byte, 64<<10)
	var readErr error
	for {
		if readErr = ctx.Err(); readErr != nil {
			break
		}
		n, err := f.Read(buf)
		if n > 0 {
			_, _ = hash.Write(buf[:n])
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			readErr = err
			break
		}
	}
	if err := errors.Join(readErr, f.Close()); err != nil {
		return err
	}
	if fmt.Sprintf("%x", hash.Sum(nil)) != digest {
		return errors.New("running executable digest mismatch")
	}
	cmdline, err := readMigrationProcFile(filepath.Join(proc, "cmdline"), 64<<10)
	if err != nil {
		return err
	}
	if !bytes.Equal(cmdline, []byte(strings.Join(args, "\x00")+"\x00")) {
		return errors.New("running process arguments mismatch")
	}
	table, err := readMigrationProcFile(filepath.Join(proc, "net", "tcp"), 4<<20)
	if err != nil {
		return err
	}
	inode, err := migrationListenerInode(table, port)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(filepath.Join(proc, "fd"))
	if err != nil {
		return err
	}
	for _, entry := range entries {
		link, err := os.Readlink(filepath.Join(proc, "fd", entry.Name()))
		if err == nil && link == "socket:["+inode+"]" {
			return ctx.Err()
		}
	}
	return errors.New("expected loopback listener not held by child process")
}

// Linux /proc/pid/stat field 22 (starttime) survives exec and distinguishes
// a direct child's PID from reuse. comm can contain spaces and parentheses.
func migrationProcessStart(pid int) (string, error) {
	raw, err := readMigrationProcFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"), 64<<10)
	if err != nil {
		return "", err
	}
	return parseMigrationProcessStart(raw)
}

func parseMigrationProcessStart(raw []byte) (string, error) {
	end := bytes.LastIndexByte(raw, ')')
	if end < 0 {
		return "", errors.New("invalid process stat")
	}
	fields := strings.Fields(string(raw[end+1:]))
	if len(fields) < 20 || fields[0] == "Z" || fields[0] == "X" || fields[0] == "x" {
		return "", errors.New("child process is not live")
	}
	start, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil || start == 0 {
		return "", errors.New("invalid process starttime")
	}
	return fields[19], nil
}

func readMigrationProcFile(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	raw, readErr := io.ReadAll(io.LimitReader(f, limit+1))
	if err := errors.Join(readErr, f.Close()); err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, errors.New("process observation exceeds byte budget")
	}
	return raw, nil
}

func migrationListenerInode(table []byte, port int) (string, error) {
	exact := fmt.Sprintf("0100007F:%04X", port)
	wildcard := fmt.Sprintf("00000000:%04X", port)
	var inode string
	for _, line := range strings.Split(string(table), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 || fields[3] != "0A" {
			continue
		}
		if fields[1] == wildcard {
			return "", errors.New("wildcard listener conflicts with isolated loopback endpoint")
		}
		if fields[1] != exact {
			continue
		}
		if len(fields) < 10 || inode != "" {
			return "", errors.New("ambiguous loopback listener")
		}
		v, err := strconv.ParseUint(fields[9], 10, 64)
		if err != nil || v == 0 {
			return "", errors.New("invalid loopback listener inode")
		}
		inode = fields[9]
	}
	if inode == "" {
		return "", errors.New("expected loopback listener missing")
	}
	return inode, nil
}

// The pinned direct child must retain the directory descriptors supplied by
// the launcher. Their inherited open-file descriptions keep flock held if the
// launcher disappears. This is not proof against a malicious child unlocking.
func verifyMigrationInheritedLocks(pid int, baseline, selected os.FileInfo) error {
	for i, want := range []os.FileInfo{baseline, selected} {
		got, err := os.Stat(filepath.Join("/proc", strconv.Itoa(pid), "fd", strconv.Itoa(i+3)))
		if err != nil || !os.SameFile(want, got) {
			return errors.New("migration child lost inherited root lock descriptor")
		}
	}
	return nil
}
