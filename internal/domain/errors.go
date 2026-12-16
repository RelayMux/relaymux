package domain

import "errors"

var (
	ErrNotFound          = errors.New("resource not found")
	ErrInvalidConfig     = errors.New("invalid configuration")
	ErrUnsupportedDriver = errors.New("unsupported storage driver")
	ErrMarginInversion   = errors.New("route retail price violates gross margin floor")
	ErrUnauthorized      = errors.New("unauthorized")
)
