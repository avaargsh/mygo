package model

import "testing"

func TestClientEndpointPortValidation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		endpoint string
		valid    bool
	}{
		{"https default", "https://example.org/v1/chat/completions", true},
		{"https custom", "https://example.org:8443/v1/chat/completions", true},
		{"IPv4 loopback", "http://127.0.0.1:8000/v1/chat/completions", true},
		{"IPv6 default", "http://[::1]/v1/chat/completions", true},
		{"IPv6 custom", "http://[::1]:8000/v1/chat/completions", true},
		{"minimum", "https://example.org:1/v1/chat/completions", true},
		{"maximum", "https://example.org:65535/v1/chat/completions", true},
		{"zero", "https://example.org:0/v1/chat/completions", false},
		{"out of range", "https://example.org:65536/v1/chat/completions", false},
		{"overflow", "https://example.org:99999999999999999999/v1/chat/completions", false},
		{"empty", "https://example.org:/v1/chat/completions", false},
		{"IPv6 empty", "http://[::1]:/v1/chat/completions", false},
		{"IPv6 out of range", "http://[::1]:65536/v1/chat/completions", false},
		{"nonnumeric", "https://example.org:abc/v1/chat/completions", false},
		{"negative", "https://example.org:-1/v1/chat/completions", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := NewClient(tc.endpoint, "test-model")
			if c != nil {
				defer c.Close()
			}
			if (err == nil) != tc.valid || (c != nil) != tc.valid {
				t.Fatalf("NewClient(%q) = %v, error %v; want valid=%v", tc.endpoint, c != nil, err, tc.valid)
			}
		})
	}
}
