package domain

import (
	"fmt"
	"net/url"
	"strings"
	"time"
)

// AsyncTaskStatus represents the 6-state async multimodal lifecycle.
type AsyncTaskStatus string

const (
	TaskQueued     AsyncTaskStatus = "queued"
	TaskSubmitting AsyncTaskStatus = "submitting"
	TaskInProgress AsyncTaskStatus = "in_progress"
	TaskCompleted  AsyncTaskStatus = "completed"
	TaskFailed     AsyncTaskStatus = "failed"
	TaskCancelled  AsyncTaskStatus = "cancelled"
)

func (s AsyncTaskStatus) IsActive() bool {
	return s == TaskQueued || s == TaskSubmitting || s == TaskInProgress
}

func (s AsyncTaskStatus) IsTerminal() bool {
	return s == TaskCompleted || s == TaskFailed || s == TaskCancelled
}

// AllowedTaskTransition checks the M3 6-state finite state machine contract.
func AllowedTaskTransition(from, to AsyncTaskStatus) bool {
	switch from {
	case TaskQueued:
		return to == TaskSubmitting || to == TaskCancelled || to == TaskFailed
	case TaskSubmitting:
		return to == TaskInProgress || to == TaskCompleted || to == TaskFailed || to == TaskCancelled
	case TaskInProgress:
		return to == TaskCompleted || to == TaskFailed || to == TaskCancelled
	default:
		return false
	}
}

type MediaAssetStatus string

const (
	MediaStaging MediaAssetStatus = "staging"
	MediaReady   MediaAssetStatus = "ready"
	MediaExpired MediaAssetStatus = "expired"
	MediaDeleted MediaAssetStatus = "deleted"
)

// S3Config stores S3/R2 SigV4 bucket configuration for white-label media custody or backups.
type S3Config struct {
	Enabled         bool   `json:"enabled"`
	Endpoint        string `json:"endpoint"`
	Region          string `json:"region"`
	Bucket          string `json:"bucket"`
	Prefix          string `json:"prefix"`
	AccessKeyID     string `json:"access_key_id"`
	SecretAccessKey string `json:"-"`
	HasSecret       bool   `json:"has_secret"`
	ForcePathStyle  bool   `json:"force_path_style"`
	SignedURLTTLSec int    `json:"signed_url_ttl_sec,omitempty"`
	RetentionDays   int    `json:"retention_days,omitempty"`
	MaxStageBytes   int64  `json:"max_stage_bytes,omitempty"`
	ScheduleHours   int    `json:"schedule_hours,omitempty"`
}

func (c S3Config) Normalized() S3Config {
	out := c
	out.Endpoint = strings.TrimRight(strings.TrimSpace(out.Endpoint), "/")
	out.Region = strings.TrimSpace(out.Region)
	if out.Region == "" {
		out.Region = "auto"
	}
	out.Bucket = strings.Trim(strings.TrimSpace(out.Bucket), "/")
	out.Prefix = strings.Trim(strings.TrimSpace(out.Prefix), "/")
	out.AccessKeyID = strings.TrimSpace(out.AccessKeyID)
	if out.SignedURLTTLSec <= 0 {
		out.SignedURLTTLSec = 900
	}
	if out.SignedURLTTLSec > 86400 {
		out.SignedURLTTLSec = 86400
	}
	if out.RetentionDays <= 0 {
		out.RetentionDays = 7
	}
	if out.MaxStageBytes <= 0 {
		out.MaxStageBytes = 256 << 20 // 256 MiB
	}
	if out.ScheduleHours < 0 {
		out.ScheduleHours = 0
	}
	return out
}

func (c S3Config) Validate() error {
	if !c.Enabled && strings.TrimSpace(c.Endpoint) == "" && strings.TrimSpace(c.Bucket) == "" {
		return nil
	}
	n := c.Normalized()
	u, err := url.Parse(n.Endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%w: valid http/https S3 endpoint is required", ErrInvalidConfig)
	}
	if n.Bucket == "" {
		return fmt.Errorf("%w: S3 bucket is required", ErrInvalidConfig)
	}
	if c.Enabled && (n.AccessKeyID == "" || strings.TrimSpace(c.SecretAccessKey) == "") {
		return fmt.Errorf("%w: S3 access_key_id and secret_access_key are required when enabled", ErrInvalidConfig)
	}
	return nil
}

type MediaAsset struct {
	ID          string           `json:"id"`
	TaskID      *string          `json:"task_id,omitempty"`
	UserID      string           `json:"user_id"`
	StorageKey  string           `json:"storage_key"`
	ContentType string           `json:"content_type"`
	SizeBytes   int64            `json:"size_bytes"`
	SHA256      string           `json:"sha256"`
	Status      MediaAssetStatus `json:"status"`
	ExpiresAt   time.Time        `json:"expires_at"`
	CreatedAt   time.Time        `json:"created_at"`
	UpdatedAt   time.Time        `json:"updated_at"`
}

type PluginBundle struct {
	ID           string    `json:"id"`
	Version      string    `json:"version"`
	Modality     Modality  `json:"modality"`
	ManifestJSON string    `json:"manifest_json"`
	SourceJS     string    `json:"source_js"`
	SHA256       string    `json:"sha256"`
	Enabled      bool      `json:"enabled"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type AsyncTask struct {
	ID               string          `json:"id"`
	RequestID        string          `json:"request_id"`
	UserID           string          `json:"user_id"`
	APIKeyID         string          `json:"api_key_id"`
	ModelID          string          `json:"model_id"`
	ProviderID       string          `json:"provider_id"`
	RouteID          string          `json:"route_id"`
	PluginID         string          `json:"plugin_id"`
	Modality         Modality        `json:"modality"`
	Endpoint         string          `json:"endpoint"`
	Status           AsyncTaskStatus `json:"status"`
	RequestJSON      string          `json:"request_json,omitempty"`
	UpstreamTaskID   string          `json:"upstream_task_id,omitempty"`
	ResultJSON       string          `json:"result_json"`
	ErrorCode        string          `json:"error_code,omitempty"`
	ErrorMessage     string          `json:"error_message,omitempty"`
	WebhookURL       string          `json:"webhook_url,omitempty"`
	WebhookSecret    string          `json:"-"`
	HasWebhookSecret bool            `json:"has_webhook_secret,omitempty"`
	PollAttempts     int             `json:"poll_attempts"`
	NextPollAt       *time.Time      `json:"next_poll_at,omitempty"`
	LeaseUntil       *time.Time      `json:"lease_until,omitempty"`
	TimeoutAt        time.Time       `json:"timeout_at"`
	CreatedAt        time.Time       `json:"created_at"`
	UpdatedAt        time.Time       `json:"updated_at"`
	CompletedAt      *time.Time      `json:"completed_at,omitempty"`
}

type TaskWebhookDelivery struct {
	EventID        string    `json:"event_id"`
	TaskID         string    `json:"task_id"`
	URL            string    `json:"url"`
	PayloadJSON    string    `json:"payload_json"`
	Status         string    `json:"status"`
	Attempts       int       `json:"attempts"`
	NextRetryAt    time.Time `json:"next_retry_at"`
	LastHTTPStatus int       `json:"last_http_status"`
	LastError      string    `json:"last_error"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type GuardrailRule struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Kind      string    `json:"kind"` // keyword | regex
	Pattern   string    `json:"pattern"`
	Category  string    `json:"category"`
	Scope     string    `json:"scope"`  // pre | post | both
	Action    string    `json:"action"` // shadow | enforce
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type BackupRun struct {
	ID          string     `json:"id"`
	Trigger     string     `json:"trigger"` // manual | scheduled
	StorageKey  string     `json:"storage_key"`
	SizeBytes   int64      `json:"size_bytes"`
	SHA256      string     `json:"sha256"`
	Status      string     `json:"status"` // running | completed | failed
	Error       string     `json:"error,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
}
