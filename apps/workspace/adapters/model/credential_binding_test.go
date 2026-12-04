package model

import "testing"

func TestCredentialBindingClearsOnEndpointOrModelChange(t *testing.T) {
	for _, tc := range []struct {
		name, endpoint, model string
	}{
		{"endpoint", "https://b.invalid/v1/chat/completions", "model-a"},
		{"model", "https://a.invalid/v1/chat/completions", "model-b"},
		{"empty endpoint", "", "model-a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var binding CredentialBinding
			key := ""
			binding.Observe("https://a.invalid/v1/chat/completions", "model-a", &key)
			key = "fixture-a-key"
			if !binding.Observe(tc.endpoint, tc.model, &key) || key != "" {
				t.Fatal("old credential survived binding change")
			}
			key = "fixture-b-key"
			if binding.Observe(tc.endpoint, tc.model, &key) || key != "fixture-b-key" {
				t.Fatal("unchanged binding discarded newly entered credential")
			}
			if !binding.Observe("https://a.invalid/v1/chat/completions", "model-a", &key) || key != "" {
				t.Fatal("returning to previous binding reused a credential")
			}
		})
	}
}

func TestCredentialBindingInitialAndUnchangedBinding(t *testing.T) {
	var binding CredentialBinding
	key := "fixture-key"
	if binding.Observe("https://a.invalid/v1/chat/completions", "model-a", &key) || key != "fixture-key" {
		t.Fatal("initial binding changed its credential")
	}
	if binding.Observe("https://a.invalid/v1/chat/completions", "model-a", &key) || key != "fixture-key" {
		t.Fatal("unchanged binding changed its credential")
	}
}
