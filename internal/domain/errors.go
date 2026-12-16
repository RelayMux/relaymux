package domain

import "errors"

var (
	ErrNotFound            = errors.New("resource not found")
	ErrConflict            = errors.New("resource already exists or conflicts")
	ErrInvalidConfig       = errors.New("invalid configuration")
	ErrUnsupportedDriver   = errors.New("unsupported storage driver")
	ErrMarginInversion     = errors.New("route retail price violates gross margin floor")
	ErrUnauthorized        = errors.New("unauthorized")
	ErrForbidden           = errors.New("forbidden")
	ErrAccountDisabled     = errors.New("account disabled")
	ErrInsufficientBalance = errors.New("insufficient balance")
	ErrOutstandingDebt     = errors.New("outstanding account debt must be settled first")
	ErrRateLimited         = errors.New("rate limit exceeded")
	ErrConcurrencyLimited  = errors.New("concurrency limit exceeded")
	ErrNoRoutes            = errors.New("no routes configured for model")
	ErrUpstreamUnavailable = errors.New("upstream service unavailable")
	ErrEgressBlocked       = errors.New("egress request blocked")
	ErrUnsupportedProtocol = errors.New("unsupported protocol for model routes")
	ErrClientAborted       = errors.New("client disconnected")
)
