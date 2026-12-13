package xerj

import (
	"bufio"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Runs only as the explicitly spawned child of the process identity test.
func TestQualityIdentityChild(t *testing.T) {
	if os.Getenv("MYGO_QUALITY_IDENTITY_CHILD") != "1" || len(os.Args) != 2 || os.Args[1] != "-test.run=^TestQualityIdentityChild$" {
		return
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	fmt.Println(listener.Addr().(*net.TCPAddr).Port)
	if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
		t.Fatal(err)
	}
}

func TestQualityProcessIdentity(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(raw))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "-test.run=^TestQualityIdentityChild$")
	cmd.Env = append(os.Environ(), "MYGO_QUALITY_IDENTITY_CHILD=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		stdin.Close()
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	}()
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyQualityProcessIdentity(cmd.Process.Pid, digest, cmd.Args, port); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		pid  int
		hash string
		args []string
		port int
	}{
		{"wrong-executable", cmd.Process.Pid, strings.Repeat("0", 64), cmd.Args, port},
		{"wrong-arguments", cmd.Process.Pid, digest, []string{executable, "unexpected"}, port},
		{"foreign-listener", os.Getpid(), digest, os.Args, port},
		{"invalid-port", cmd.Process.Pid, digest, cmd.Args, 0},
		{"invalid-pid", 0, digest, cmd.Args, port},
		{"invalid-digest", cmd.Process.Pid, "bad", cmd.Args, port},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := verifyQualityProcessIdentity(tc.pid, tc.hash, tc.args, tc.port)
			if err == nil {
				t.Fatal("invalid identity accepted")
			}
			if tc.name == "foreign-listener" && !strings.Contains(err.Error(), "not held by child process") {
				t.Fatalf("wrong rejection: %v", err)
			}
		})
	}
}

func TestQualityListenerInodeRejectsAmbiguity(t *testing.T) {
	const row = "0: 0100007F:1F90 00000000:0000 0A 0 0 0 0 0 12345\n"
	const connected = "1: 0100007F:1F90 0100007F:1234 01 0 0 0 0 0 54321\n"
	if got, err := qualityListenerInode([]byte(row+connected), 8080); err != nil || got != "12345" {
		t.Fatalf("listener %q %v", got, err)
	}
	for _, tc := range []struct{ name, table string }{
		{"duplicate", row + row},
		{"wildcard", row + strings.Replace(row, "0100007F", "00000000", 1)},
		{"connected-only", connected},
		{"invalid-inode", strings.Replace(row, "12345", "0", 1)},
		{"truncated", "0: 0100007F:1F90 00000000:0000 0A\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := qualityListenerInode([]byte(tc.table), 8080); err == nil || got != "" {
				t.Fatalf("invalid listener %q %v", got, err)
			}
		})
	}
}
