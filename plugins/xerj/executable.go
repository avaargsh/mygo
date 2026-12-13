package xerj

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func verifyExecutable(path, digest string) (string, error) {
	if !filepath.IsAbs(path) || len(digest) != 64 {
		return "", errors.New("absolute binary path and SHA-256 required")
	}
	if _, err := hex.DecodeString(digest); err != nil {
		return "", errors.New("invalid SHA-256")
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("binary must be a regular file")
	}
	f, err := os.Open(resolved)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), digest) {
		return "", errors.New("binary SHA-256 mismatch")
	}
	return resolved, nil
}
