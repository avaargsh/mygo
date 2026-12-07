package xerj

import (
	"bytes"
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

// verifyQualityProcessIdentity is a narrow Linux IPv4 observation for an
// exclusively owned child of the disposable acceptance harness. It measures
// /proc/pid/exe, exact argv, and a unique 127.0.0.1 TCP listener inode held
// by that PID. It neither authenticates HTTP responses nor pins a process
// across later requests. The caller checks child liveness and owns the node.
// No arbitrary process discovery, signaling, or runtime binding is performed.
func verifyQualityProcessIdentity(pid int, digest string, args []string, port int) error {
	if pid <= 0 || port < 1 || port > 65535 || len(args) == 0 || len(digest) != 64 || strings.ToLower(digest) != digest {
		return errors.New("invalid process identity expectation")
	}
	if _, err := hex.DecodeString(digest); err != nil {
		return errors.New("invalid executable digest")
	}
	proc := filepath.Join("/proc", strconv.Itoa(pid))
	f, err := os.Open(filepath.Join(proc, "exe"))
	if err != nil {
		return fmt.Errorf("process executable unavailable: %w", err)
	}
	hash := sha256.New()
	_, readErr := io.Copy(hash, f)
	if err := errors.Join(readErr, f.Close()); err != nil {
		return err
	}
	if fmt.Sprintf("%x", hash.Sum(nil)) != digest {
		return errors.New("running executable digest mismatch")
	}
	cmdline, err := readQualityProcFile(filepath.Join(proc, "cmdline"), 64<<10)
	if err != nil {
		return err
	}
	if !bytes.Equal(cmdline, []byte(strings.Join(args, "\x00")+"\x00")) {
		return errors.New("running process arguments mismatch")
	}
	table, err := readQualityProcFile(filepath.Join(proc, "net", "tcp"), 4<<20)
	if err != nil {
		return err
	}
	inode, err := qualityListenerInode(table, port)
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
			return nil
		}
	}
	return errors.New("expected loopback listener not held by child process")
}

func readQualityProcFile(path string, limit int64) ([]byte, error) {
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

func qualityListenerInode(table []byte, port int) (string, error) {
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
