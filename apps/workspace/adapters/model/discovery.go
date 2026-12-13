package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxDiscoveredModels = 1024

// ModelDiscovery reports a successfully decoded model catalog, not proof of
// inference availability or authorization to generate with a particular model.
// IDs preserve server order. A missing configured model is not a request error.
type ModelDiscovery struct {
	IDs                      []string
	ConfiguredModelAvailable bool
}

// DiscoverModels explicitly requests the sibling models endpoint. It uses the
// client's existing transport, timeout and redirect rules. It never generates
// text, switches the configured model or stores credentials. Servers without
// this optional endpoint may still support chat completions.
func (c *Client) DiscoverModels(ctx context.Context, apiKey string) (ModelDiscovery, error) {
	if err := ctx.Err(); err != nil {
		return ModelDiscovery{}, err
	}
	if strings.ContainsFunc(apiKey, func(r rune) bool { return r < 33 || r > 126 }) || len(apiKey) > 8192 {
		return ModelDiscovery{}, errors.New("invalid model credential")
	}
	u, err := url.Parse(c.endpoint)
	if err != nil || !strings.HasSuffix(u.EscapedPath(), "/chat/completions") {
		return ModelDiscovery{}, errors.New("cannot derive model catalog endpoint")
	}
	escaped := strings.TrimSuffix(u.EscapedPath(), "/chat/completions") + "/models"
	u.Path, err = url.PathUnescape(escaped)
	if err != nil {
		return ModelDiscovery{}, errors.New("cannot derive model catalog endpoint")
	}
	u.RawPath = escaped
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return ModelDiscovery{}, errors.New("could not create model catalog request")
	}
	req.Header.Set("Accept", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ModelDiscovery{}, ctx.Err()
		}
		return ModelDiscovery{}, errors.New("model catalog request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ModelDiscovery{}, fmt.Errorf("model catalog HTTP status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return ModelDiscovery{}, ctx.Err()
		}
		return ModelDiscovery{}, errors.New("could not read model catalog")
	}
	if err := ctx.Err(); err != nil {
		return ModelDiscovery{}, err
	}
	if len(data) > maxResponseBytes || !utf8.Valid(data) {
		return ModelDiscovery{}, errors.New("invalid or oversized model catalog")
	}
	var catalog struct {
		Object string
		Data   []struct{ ID string }
		Error  json.RawMessage `json:"error"`
	}
	if json.Unmarshal(data, &catalog) != nil || catalog.Object != "list" || catalog.Data == nil || len(catalog.Data) > maxDiscoveredModels || (len(catalog.Error) > 0 && string(catalog.Error) != "null") {
		return ModelDiscovery{}, errors.New("invalid model catalog")
	}
	result := ModelDiscovery{IDs: make([]string, 0, len(catalog.Data))}
	seen := make(map[string]bool, len(catalog.Data))
	for _, item := range catalog.Data {
		if strings.TrimSpace(item.ID) == "" || len(item.ID) > 256 || strings.ContainsFunc(item.ID, unicode.IsControl) || !utf8.ValidString(item.ID) || seen[item.ID] {
			return ModelDiscovery{}, errors.New("invalid or duplicate model ID")
		}
		seen[item.ID] = true
		result.IDs = append(result.IDs, item.ID)
	}
	result.ConfiguredModelAvailable = seen[c.model]
	return result, nil
}
