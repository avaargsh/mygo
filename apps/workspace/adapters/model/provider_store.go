package model

import (
	"errors"
	"os"
	"path/filepath"
)

// WorkspaceProviderStore owns one workspace's providers.json. Calls that
// mutate a store must be serialized by its UI owner; concurrent writers in
// different processes are not supported. Each mutation reloads the file so a
// malformed registry is never silently treated as an empty one.
type WorkspaceProviderStore struct {
	Directory string
}

func (s WorkspaceProviderStore) path() (string, error) {
	if s.Directory == "" {
		return "", errors.New("missing workspace directory")
	}
	info, err := os.Stat(s.Directory)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("workspace path is not a directory")
	}
	return filepath.Join(s.Directory, "providers.json"), nil
}

// Load returns an empty registry only when the workspace exists and the
// registry file is missing. No file is created by reading.
func (s WorkspaceProviderStore) Load() (*ProviderRegistry, error) {
	path, err := s.path()
	if err != nil {
		return nil, err
	}
	r, err := LoadProviderRegistry(path)
	if !errors.Is(err, os.ErrNotExist) {
		return r, err
	}
	// A missing target behind a dangling link is not a missing registry.
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("cannot read existing provider registry")
	}
	if _, err := s.path(); err != nil {
		return nil, err
	}
	return NewProviderRegistry(nil, "")
}

func (s WorkspaceProviderStore) save(profiles []ProviderProfile, defaultID string) (*ProviderRegistry, error) {
	r, err := NewProviderRegistry(profiles, defaultID)
	if err != nil {
		return nil, err
	}
	path, err := s.path()
	if err != nil {
		return nil, err
	}
	if err = SaveProviderRegistry(path, r); err != nil {
		return nil, err
	}
	return r, nil
}

// Put creates or replaces the profile with the supplied ID, retaining order.
// makeDefault must be true for the first profile; adding another profile does
// not implicitly change the default. No connection is made.
func (s WorkspaceProviderStore) Put(p ProviderProfile, makeDefault bool) (*ProviderRegistry, error) {
	r, err := s.Load()
	if err != nil {
		return nil, err
	}
	profiles := r.Profiles()
	found := false
	for i := range profiles {
		if profiles[i].ID == p.ID {
			profiles[i], found = p, true
			break
		}
	}
	if !found {
		profiles = append(profiles, p)
	}
	defaultID := r.defaultID
	if makeDefault {
		defaultID = p.ID
	}
	return s.save(profiles, defaultID)
}

func (s WorkspaceProviderStore) SetDefault(id string) (*ProviderRegistry, error) {
	r, err := s.Load()
	if err != nil {
		return nil, err
	}
	if _, ok := r.Profile(id); !ok {
		return nil, errors.New("unknown provider profile")
	}
	return s.save(r.Profiles(), id)
}

// Remove requires a different default to be explicitly selected before
// removing the current default when other profiles remain.
func (s WorkspaceProviderStore) Remove(id string) (*ProviderRegistry, error) {
	r, err := s.Load()
	if err != nil {
		return nil, err
	}
	profiles := r.Profiles()
	for i, p := range profiles {
		if p.ID != id {
			continue
		}
		defaultID := r.defaultID
		if id == defaultID {
			if len(profiles) > 1 {
				return nil, errors.New("select a different default first")
			}
			defaultID = ""
		}
		return s.save(append(profiles[:i], profiles[i+1:]...), defaultID)
	}
	return nil, errors.New("unknown provider profile")
}
