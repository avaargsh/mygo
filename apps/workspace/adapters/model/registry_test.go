package model

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func fixtureProfiles() []ProviderProfile {
	return []ProviderProfile{
		{ID: "local", Name: "Local model", Endpoint: "http://127.0.0.1:8000/v1/chat/completions", Model: "qwen"},
		{ID: "remote", Name: "Remote model", Endpoint: "https://example.invalid/v1/chat/completions", Model: "text-model"},
	}
}

func TestProviderRegistrySelectionAndIsolation(t *testing.T) {
	profiles := fixtureProfiles()
	r, err := NewProviderRegistry(profiles, "remote")
	if err != nil {
		t.Fatal(err)
	}
	want := profiles[1]
	profiles[1].Model = "changed"
	copyOf := r.Profiles()
	copyOf[1].Model = "also changed"
	if got, ok := r.Default(); !ok || got != want {
		t.Fatalf("default = %+v, %v", got, ok)
	}
	if got, ok := r.Profile("local"); !ok || got != fixtureProfiles()[0] {
		t.Fatalf("local = %+v, %v", got, ok)
	}
	if _, ok := r.Profile("missing"); ok {
		t.Fatal("unknown profile found")
	}
	empty, err := NewProviderRegistry(nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := empty.Default(); ok {
		t.Fatal("empty registry has default")
	}
}

func TestProviderRegistryRejectsInvalidConfiguration(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func([]ProviderProfile) ([]ProviderProfile, string)
	}{
		{"duplicate ID", func(p []ProviderProfile) ([]ProviderProfile, string) { p[1].ID = p[0].ID; return p, "local" }},
		{"missing default", func(p []ProviderProfile) ([]ProviderProfile, string) { return p, "missing" }},
		{"empty default", func(p []ProviderProfile) ([]ProviderProfile, string) { return p, "" }},
		{"dangling empty default", func(p []ProviderProfile) ([]ProviderProfile, string) { return nil, "local" }},
		{"invalid ID", func(p []ProviderProfile) ([]ProviderProfile, string) { p[0].ID = "bad id"; return p, "bad id" }},
		{"blank name", func(p []ProviderProfile) ([]ProviderProfile, string) { p[0].Name = " "; return p, "local" }},
		{"invalid port", func(p []ProviderProfile) ([]ProviderProfile, string) {
			p[0].Endpoint = "http://127.0.0.1:0/v1/chat/completions"
			return p, "local"
		}},
		{"credential URL", func(p []ProviderProfile) ([]ProviderProfile, string) {
			p[0].Endpoint = "https://example.invalid/v1/chat/completions?token=fixture"
			return p, "local"
		}},
		{"empty model", func(p []ProviderProfile) ([]ProviderProfile, string) { p[0].Model = ""; return p, "local" }},
		{"too many profiles", func(p []ProviderProfile) ([]ProviderProfile, string) { return make([]ProviderProfile, 65), "local" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, id := tc.change(fixtureProfiles())
			if r, err := NewProviderRegistry(p, id); err == nil || r != nil {
				t.Fatal("invalid configuration accepted")
			}
		})
	}
}

func TestProviderRegistryPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "providers.json")
	r, err := NewProviderRegistry(fixtureProfiles(), "remote")
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveProviderRegistry(path, r); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := LoadProviderRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(r.Profiles(), restored.Profiles()) {
		t.Fatal("profiles changed")
	}
	if p, ok := restored.Default(); !ok || p.ID != "remote" {
		t.Fatal("default changed")
	}
	if err := SaveProviderRegistry(path, nil); err == nil {
		t.Fatal("nil registry saved")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(original, after) {
		t.Fatal("invalid save changed file")
	}
	for _, bad := range []string{`null`, strings.Replace(string(original), `"version":1`, `"version":2`, 1), strings.Replace(string(original), `"version":1`, `"version":1,"apiKey":"fixture"`, 1), string(original) + `{}`, strings.Repeat(" ", maxProviderRegistryBytes+1)} {
		if err := os.WriteFile(path, []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if got, err := LoadProviderRegistry(path); err == nil || got != nil {
			t.Fatal("invalid registry loaded")
		}
	}
}
