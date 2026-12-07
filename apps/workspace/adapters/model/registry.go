package model

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxProviderProfiles = 64
const maxProviderRegistryBytes = 512 << 10

// ProviderProfile is an explicitly configured text model binding. It has no
// credential field. Names, endpoint paths and model names are plaintext; do
// not put secrets in these fields.
type ProviderProfile struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Endpoint string `json:"endpoint"`
	Model    string `json:"model"`
}

// ProviderRegistry is an immutable, validated snapshot in caller-supplied
// order. Reconfigure by constructing a new snapshot. A nonempty registry
// requires an explicit default; no fallback or network request is implicit.
type ProviderRegistry struct {
	profiles  []ProviderProfile
	defaultID string
}

func NewProviderRegistry(profiles []ProviderProfile, defaultID string) (*ProviderRegistry, error) {
	if len(profiles) > maxProviderProfiles {
		return nil, errors.New("too many provider profiles")
	}
	seen := make(map[string]bool, len(profiles))
	for _, p := range profiles {
		if !validProviderID(p.ID) || seen[p.ID] {
			return nil, errors.New("invalid or duplicate provider ID")
		}
		if strings.TrimSpace(p.Name) == "" || len(p.Name) > 128 || !utf8.ValidString(p.Name) || strings.ContainsFunc(p.Name, unicode.IsControl) {
			return nil, errors.New("invalid provider name")
		}
		if len(p.Endpoint) > 2048 || !utf8.ValidString(p.Endpoint) {
			return nil, errors.New("invalid provider endpoint")
		}
		client, err := NewClient(p.Endpoint, p.Model)
		if err != nil {
			return nil, err
		}
		client.Close()
		seen[p.ID] = true
	}
	if len(profiles) == 0 {
		if defaultID != "" {
			return nil, errors.New("empty registry cannot have default")
		}
	} else if !seen[defaultID] {
		return nil, errors.New("default provider must exist")
	}
	return &ProviderRegistry{profiles: append([]ProviderProfile(nil), profiles...), defaultID: defaultID}, nil
}

func validProviderID(id string) bool {
	if len(id) == 0 || len(id) > 64 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// Profiles returns a detached copy of the ordered configuration.
func (r *ProviderRegistry) Profiles() []ProviderProfile {
	return append([]ProviderProfile(nil), r.profiles...)
}

func (r *ProviderRegistry) Profile(id string) (ProviderProfile, bool) {
	for _, p := range r.profiles {
		if p.ID == id {
			return p, true
		}
	}
	return ProviderProfile{}, false
}

func (r *ProviderRegistry) Default() (ProviderProfile, bool) { return r.Profile(r.defaultID) }

type providerRegistryFile struct {
	Version   int               `json:"version"`
	DefaultID string            `json:"default_id"`
	Profiles  []ProviderProfile `json:"profiles"`
}

// registryFileInfo rejects links and special files before opening or replacing
// a registry. A FIFO, for example, can block the UI in os.Open indefinitely.
func registryFileInfo(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("provider registry is not a regular file")
	}
	return info, nil
}

// SaveProviderRegistry writes the complete snapshot to a private temporary
// file and replaces the destination on success. Callers serialize writes to
// the same path. Cross-platform crash durability is not established.
func SaveProviderRegistry(path string, r *ProviderRegistry) error {
	if r == nil {
		return errors.New("missing provider registry")
	}
	data, err := json.Marshal(providerRegistryFile{Version: 1, DefaultID: r.defaultID, Profiles: r.profiles})
	if err != nil {
		return err
	}
	if len(data) > maxProviderRegistryBytes {
		return errors.New("provider registry exceeds size limit")
	}
	if _, err := registryFileInfo(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".providers-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// LoadProviderRegistry validates the whole file before returning a snapshot.
// Missing and malformed files return errors; no default is silently chosen.
func LoadProviderRegistry(path string) (*ProviderRegistry, error) {
	info, err := registryFileInfo(path)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return nil, errors.New("provider registry changed during open")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxProviderRegistryBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxProviderRegistryBytes || !utf8.Valid(data) {
		return nil, errors.New("invalid or oversized provider registry")
	}
	var stored providerRegistryFile
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err = d.Decode(&stored); err != nil {
		return nil, errors.New("invalid provider registry")
	}
	if err = d.Decode(new(any)); err != io.EOF {
		return nil, errors.New("trailing provider registry data")
	}
	if stored.Version != 1 {
		return nil, errors.New("unsupported provider registry version")
	}
	return NewProviderRegistry(stored.Profiles, stored.DefaultID)
}
