package model

import (
	"context"
	"errors"
)

// FailureKind is a stable, machine-readable classification. It never contains
// provider-supplied text, credentials, or endpoint details.
type FailureKind string

const (
	FailureNone        FailureKind = ""
	FailureTimeout     FailureKind = "timeout"
	FailureCanceled    FailureKind = "canceled"
	FailureAuth        FailureKind = "authentication"
	FailurePermission  FailureKind = "permission"
	FailureNotFound    FailureKind = "not_found"
	FailureRateLimit   FailureKind = "rate_limit"
	FailureUnavailable FailureKind = "unavailable"
	FailureRequest     FailureKind = "request"
	FailureRedirect    FailureKind = "redirect"
	FailureTransport   FailureKind = "transport"
	FailureProtocol    FailureKind = "protocol"
	FailureUnknown     FailureKind = "unknown"
)

// ProviderFailure contains only sanitized metadata. The zero value means no
// recorded failure. HTTPStatus is zero when no typed HTTP status is known.
type ProviderFailure struct {
	Kind       FailureKind
	HTTPStatus int
}

type providerFailureError struct {
	kind    FailureKind
	message string
}

func (e providerFailureError) Error() string { return e.message }

func ClassifyProviderFailure(err error) ProviderFailure {
	if err == nil {
		return ProviderFailure{}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return ProviderFailure{Kind: FailureTimeout}
	}
	if errors.Is(err, context.Canceled) {
		return ProviderFailure{Kind: FailureCanceled}
	}
	var status modelHTTPStatusError
	if errors.As(err, &status) {
		kind := FailureUnknown
		switch {
		case status == 401:
			kind = FailureAuth
		case status == 403:
			kind = FailurePermission
		case status == 404:
			kind = FailureNotFound
		case status == 429:
			kind = FailureRateLimit
		case status >= 500 && status <= 599:
			kind = FailureUnavailable
		case status >= 400 && status <= 499:
			kind = FailureRequest
		case status >= 300 && status <= 399:
			kind = FailureRedirect
		}
		return ProviderFailure{Kind: kind, HTTPStatus: int(status)}
	}
	var classified providerFailureError
	if errors.As(err, &classified) {
		return ProviderFailure{Kind: classified.kind}
	}
	return ProviderFailure{Kind: FailureUnknown}
}
