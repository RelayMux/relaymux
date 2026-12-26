package domain

import "errors"

var (
	ErrNotFound             = errors.New("resource not found")
	ErrConflict             = errors.New("resource already exists or conflicts")
	ErrSetupRequired        = errors.New("initial setup required")
	ErrInvalidConfig        = errors.New("invalid configuration")
	ErrUnsupportedDriver    = errors.New("unsupported storage driver")
	ErrMarginInversion      = errors.New("route retail price violates gross margin floor")
	ErrUnauthorized         = errors.New("unauthorized")
	ErrForbidden            = errors.New("forbidden")
	ErrIPNotAllowed         = errors.New("client IP is not allowed for this API key")
	ErrAccountDisabled      = errors.New("account disabled")
	ErrInsufficientBalance  = errors.New("insufficient balance")
	ErrLedgerMaintenance    = errors.New("ledger maintenance read only")
	ErrOutstandingDebt      = errors.New("outstanding account debt must be settled first")
	ErrRateLimited          = errors.New("rate limit exceeded")
	ErrConcurrencyLimited   = errors.New("concurrency limit exceeded")
	ErrRangeNotSatisfiable  = errors.New("range not satisfiable")
	ErrNoRoutes             = errors.New("no routes configured for model")
	ErrUpstreamUnavailable  = errors.New("upstream service unavailable")
	ErrEgressBlocked        = errors.New("egress request blocked")
	ErrUnsupportedProtocol  = errors.New("unsupported protocol for model routes")
	ErrClientAborted        = errors.New("client disconnected")
	ErrKeyBudgetExceeded    = errors.New("api key budget exceeded")
	ErrSubscriptionQuota    = errors.New("subscription quota exceeded")
	ErrInvalidRedeemCode    = errors.New("invalid redeem code")
	ErrRedeemRateLimited    = errors.New("redeem rate limit exceeded")
	ErrContentBlocked       = errors.New("content blocked by guardrails")
	ErrOrderAmountMismatch  = errors.New("payment order amount or currency mismatch")
	ErrWebhookSignature     = errors.New("invalid webhook signature")
	ErrTOTPRequired         = errors.New("totp verification code required")
	ErrInvalidTOTP          = errors.New("invalid totp verification code")
	ErrAsyncTaskLimit       = errors.New("active async task limit exceeded")
	ErrPluginError          = errors.New("plugin execution error")
	ErrMediaUnavailable     = errors.New("media storage unavailable")
	ErrInvalidSignature     = errors.New("invalid or expired signature")
	ErrRouteDraining        = errors.New("route is draining and cannot admit new tasks")
	ErrReferenceIncrease    = errors.New("verified supplier price increase awaiting procurement publication")
	ErrComputeDisabled      = errors.New("managed compute control plane is disabled")
	ErrUnsupportedAction    = errors.New("unsupported compute driver action")
	ErrDeploymentNotHealthy = errors.New("deployment has not passed health verification")
	ErrReconcileRequired    = errors.New("unconfirmed remote state requires reconciliation before retry")
)

// RequestValidationError represents a client request rejected before task admission or upstream billing.
type RequestValidationError struct {
	Code    string
	Message string
}

func (e *RequestValidationError) Error() string {
	if e == nil {
		return ErrInvalidConfig.Error()
	}
	if e.Message != "" {
		return e.Message
	}
	if e.Code != "" {
		return e.Code
	}
	return ErrInvalidConfig.Error()
}

func (e *RequestValidationError) Unwrap() error {
	return ErrInvalidConfig
}
