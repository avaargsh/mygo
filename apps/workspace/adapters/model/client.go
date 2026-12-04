// Package model provides an explicitly invoked text-only model transport.
package model

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const maxResponseBytes = 2 << 20
const maxRequestBytes = 1 << 20

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type Completion struct {
	Text         string
	FinishReason string
}

// Client has a fixed user-configured endpoint and model. Credentials are
// supplied per call, not persisted. No automatic requests or retries occur.
type Client struct {
	endpoint string
	model    string
	http     *http.Client
}

func NewClient(endpoint, model string) (*Client, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" || !strings.HasSuffix(u.Path, "/chat/completions") || strings.ContainsAny(endpoint, "\\\r\n\t ") {
		return nil, errors.New("invalid chat completions endpoint")
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return nil, errors.New("invalid model endpoint port")
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return nil, errors.New("invalid model endpoint port")
	}
	ip := net.ParseIP(u.Hostname())
	if u.Scheme != "https" && !(u.Scheme == "http" && ip != nil && ip.IsLoopback()) {
		return nil, errors.New("HTTPS required except literal loopback HTTP")
	}
	if strings.TrimSpace(model) == "" || len(model) > 256 || strings.ContainsFunc(model, unicode.IsControl) || !utf8.ValidString(model) {
		return nil, errors.New("invalid model name")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &Client{endpoint: u.String(), model: model, http: &http.Client{Transport: transport, Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

// Close releases idle HTTP connections. Active calls belong to their context.
func (c *Client) Close() { c.http.CloseIdleConnections() }

func (c *Client) request(ctx context.Context, apiKey string, messages []Message, stream bool, maxTokens int) (*http.Response, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.ContainsFunc(apiKey, func(r rune) bool { return r < 33 || r > 126 }) || len(apiKey) > 8192 {
		return nil, errors.New("invalid model credential")
	}
	if len(messages) == 0 || len(messages) > 256 {
		return nil, errors.New("invalid message count")
	}
	total := 0
	for _, m := range messages {
		if m.Role != "user" && m.Role != "assistant" && m.Role != "system" {
			return nil, errors.New("unsupported message role")
		}
		if !utf8.ValidString(m.Content) || len(m.Content) > maxRequestBytes-total {
			return nil, errors.New("invalid or oversized message content")
		}
		total += len(m.Content)
	}
	body, err := json.Marshal(struct {
		Model    string    `json:"model"`
		Messages []Message `json:"messages"`
		Stream   bool      `json:"stream"`
		MaxTokens int      `json:"max_tokens,omitempty"`
	}{c.model, messages, stream, maxTokens})
	if err != nil || len(body) > maxRequestBytes {
		return nil, errors.New("invalid or oversized model request")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("could not create model request")
	}
	req.Header.Set("Content-Type", "application/json")
	if stream {
		req.Header.Set("Accept", "text/event-stream")
	} else {
		req.Header.Set("Accept", "application/json")
	}
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, modelTransportError(ctx, err, "model request failed")
	}
	return resp, nil
}

// modelTransportError preserves cancellation and timeout identity without
// returning raw transport errors, which may contain sensitive endpoint details.
func modelTransportError(ctx context.Context, err error, fallback string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var networkError net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &networkError) && networkError.Timeout()) {
		return context.DeadlineExceeded
	}
	return errors.New(fallback)
}

func (c *Client) Complete(ctx context.Context, apiKey string, messages []Message) (Completion, error) {
	resp, err := c.request(ctx, apiKey, messages, false, 0)
	if err != nil {
		return Completion{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Completion{}, fmt.Errorf("model HTTP status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return Completion{}, modelTransportError(ctx, err, "could not read model response")
	}
	if len(data) > maxResponseBytes || !utf8.Valid(data) {
		return Completion{}, errors.New("invalid or oversized model response")
	}
	var result struct {
		Error   json.RawMessage `json:"error"`
		Choices []struct {
			Index   *int `json:"index"`
			Message struct {
				Role         string
				Content      *string
				ToolCalls    []json.RawMessage `json:"tool_calls"`
				FunctionCall json.RawMessage   `json:"function_call"`
			}
			FinishReason string `json:"finish_reason"`
		}
	}
	if json.Unmarshal(data, &result) != nil || len(result.Choices) != 1 || (len(result.Error) > 0 && string(result.Error) != "null") {
		return Completion{}, errors.New("invalid model response")
	}
	choice := result.Choices[0]
	if (choice.Index != nil && *choice.Index != 0) || choice.Message.Role != "assistant" || choice.Message.Content == nil || len(choice.Message.ToolCalls) > 0 || (len(choice.Message.FunctionCall) > 0 && string(choice.Message.FunctionCall) != "null") {
		return Completion{}, errors.New("unsupported model response")
	}
	switch choice.FinishReason {
	case "stop", "length", "content_filter":
	default:
		return Completion{}, errors.New("unsupported model finish reason")
	}
	return Completion{Text: *choice.Message.Content, FinishReason: choice.FinishReason}, nil
}
