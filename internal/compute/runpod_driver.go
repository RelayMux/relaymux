package compute

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
)

const rpAPI = "https://api.runpod.io/v2/"

var rpID = regexp.MustCompile(`^[a-zA-Z0-9_-]{3,80}$`)
var rpRegion = regexp.MustCompile(`^[a-zA-Z0-9-]{3,80}$`)
var rpLabel = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,56}[a-z0-9]$`)
var rpAbsent = errors.New("resource absent")

type resourceHTTPError int

func (e resourceHTTPError) Error() string { return fmt.Sprintf("resource request HTTP %d", e) }

type RunpodDriver struct {
	PodLifetime  time.Duration
	billingRetry billingRetry
	// Unexported so only protocol fixtures can replace the guarded egress call.
	transport func(*http.Request, egress.RequestOptions) (*http.Response, error)
}

func NewRunpodDriver() *RunpodDriver { return &RunpodDriver{} }

func (*RunpodDriver) Type() domain.ComputeDriverType { return domain.ComputeDriverRunpod }

func (d *RunpodDriver) Capabilities() domain.ComputeCapabilities {
	return domain.ComputeCapabilities{Driver: d.Type(), VerifyConnection: true, Deploy: true, Observe: true, HealthCheck: true, Stop: true}
}

func (d *RunpodDriver) Target(mode domain.ComputeMode, region string) (domain.DeploymentTarget, error) {
	return d.TargetGPU(mode, region, "")
}

func (*RunpodDriver) TargetGPU(mode domain.ComputeMode, region, gpu string) (domain.DeploymentTarget, error) {
	t := domain.DeploymentTarget{Mode: mode, Region: region, GPU: "ADA_24", Capabilities: []string{"https", "private-inference", "sse", "image-runtime"}}
	if mode == domain.Serverless {
		t.Capabilities = append(t.Capabilities, "flashboot")
	}
	if mode == domain.Dedicated {
		t.GPU = "RTX4090"
	} else if mode != domain.Serverless {
		return t, domain.ErrUnsupportedAction
	}
	if !rpRegion.MatchString(region) {
		return t, fmt.Errorf("%w: specify a data center ID", domain.ErrInvalidConfig)
	}
	return gpuTarget(t, string(mode), gpu)
}

type rpKeys struct {
	API      string `json:"api_key"`
	Invoke   string `json:"inference_key"`
	Registry string `json:"registry_id,omitempty"`
}

func keys(dc DriverContext) (rpKeys, error) {
	var k rpKeys
	if json.Unmarshal([]byte(dc.Connection.CredentialJSON), &k) != nil || len(k.API) < 12 || k.API == k.Invoke || strings.ContainsAny(k.API+k.Invoke, " \t\r\n") {
		return rpKeys{}, fmt.Errorf("%w: check separate API credentials", domain.ErrInvalidConfig)
	}
	return k, nil
}

type rpResource struct {
	FlashBoot                     string `json:"flashboot"`
	Workers                       struct{ Min, Max, IdleTimeout, InitTimeout int }
	Timeout                       int
	ID, Name, Image, Status, Type string
	RequestURLs                   struct{ Base string }
	Env                           map[string]string
	GPU                           struct {
		ID    string
		Pools []string
		Count int
	}
}

func (d *RunpodDriver) call(ctx context.Context, dc DriverContext, method, path, token string, body, out any) error {
	return d.callWithTimeout(ctx, dc, method, path, token, body, out, 40*time.Second)
}

func (d *RunpodDriver) callWithTimeout(ctx context.Context, dc DriverContext, method, path, token string, body, out any, timeout time.Duration) error {
	if token == "" || (dc.Pool == nil && d.transport == nil) {
		return domain.ErrInvalidConfig
	}
	if !strings.HasPrefix(path, "https://") {
		path = rpAPI + path
	}
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, path, &buf)
	if err != nil {
		return domain.ErrInvalidConfig
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	send := dc.Pool.Do
	if d.transport != nil {
		send = d.transport
	}
	resp, err := send(req, egress.RequestOptions{Mode: dc.Connection.EgressMode, ProxyRecord: dc.ProxyRecord, ExtraSecrets: append(dc.Secrets, token)})
	if err != nil {
		return fmt.Errorf("resource request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return rpAbsent
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resourceHTTPError(resp.StatusCode)
	}
	if out != nil {
		if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out); err != nil {
			return fmt.Errorf("invalid resource response: %w", err)
		}
	}
	return nil
}

func (d *RunpodDriver) billingRead(dc DriverContext, token string) billingReader {
	return func(ctx context.Context, path string, out any) error {
		return d.billingRetry.run(ctx, func(attempt context.Context) error {
			return d.callWithTimeout(attempt, dc, "GET", path, token, nil, out, 125*time.Second)
		})
	}
}

func (d *RunpodDriver) readComputeBill(ctx context.Context, dc DriverContext, month, now time.Time) (domain.ComputeBillingPeriodSnapshot, error) {
	k, err := keys(dc)
	if err != nil {
		return domain.ComputeBillingPeriodSnapshot{}, err
	}
	return readUsageBilling(ctx, month, now, d.billingRead(dc, k.API))
}

func (d *RunpodDriver) VerifyConnection(ctx context.Context, dc DriverContext) (VerifyResult, error) {
	k, err := keys(dc)
	if err != nil {
		return VerifyResult{}, err
	}
	if err = d.call(ctx, dc, "GET", "account", k.API, nil, nil); err != nil {
		return VerifyResult{}, err
	}
	if k.Registry != "" {
		if !rpID.MatchString(k.Registry) {
			return VerifyResult{}, domain.ErrInvalidConfig
		}
		var reg struct{ ID string }
		if err = d.call(ctx, dc, "GET", "registries/"+k.Registry, k.API, nil, &reg); err != nil || reg.ID != k.Registry {
			return VerifyResult{}, fmt.Errorf("%w: private registry unavailable", domain.ErrInvalidConfig)
		}
	}
	return VerifyResult{Summary: "Runpod account verified"}, nil
}

func (d *RunpodDriver) Preflight(ctx context.Context, dc DriverContext, b domain.WorkloadBuild) error {
	k, err := keys(dc)
	if err != nil {
		return err
	}
	t := b.Target
	expected, err := d.TargetGPU(t.Mode, t.Region, t.GPU)
	if err != nil || !t.Durable() || t.Validate() != nil || !verifiedGPU(t, expected, requiredVRAM(b)) || !imagePin.MatchString(t.Image) {
		return domain.ErrUnsupportedAction
	}
	product := "POD"
	if t.Mode == domain.Serverless {
		product = "SERVERLESS"
		if len(k.Invoke) < 12 {
			return fmt.Errorf("%w: endpoint-only inference key required", domain.ErrInvalidConfig)
		}
	}
	if _, err = d.VerifyConnection(ctx, dc); err != nil {
		return err
	}
	if p := t.Prepared; p != nil {
		if p.Account != accountDigest(dc.Connection.ID, k.API) || !rpID.MatchString(p.Volume) {
			return domain.ErrInvalidConfig
		}
		var v struct{ ID string }
		if err = d.call(ctx, dc, "GET", "global-volumes/"+p.Volume, k.API, nil, &v); err != nil || v.ID != p.Volume {
			return fmt.Errorf("%w: prepared volume unavailable", domain.ErrInvalidConfig)
		}
	}
	// Check the rented Pod directly. The lease may have taken the last GPU.
	if t.Mode == domain.Dedicated && dc.Lease != nil {
		l := dc.Lease
		if l.State != "active" || l.PendingAction != "" || l.RemoteID == "" || l.ConnectionID != dc.Connection.ID || l.Target.GPU != t.GPU {
			return domain.ErrConflict
		}
		_, err = d.ObserveLease(ctx, dc, *l)
		return err
	}
	var catalog struct {
		GPUs []struct {
			ID, Pool, Availability string
			Secure                 bool
			Memory                 int
			DataCenters            []struct{ ID, Availability string }
		}
	}
	if err = d.call(ctx, dc, "GET", "catalog/gpus?include=AVAILABILITY&product="+product, k.API, nil, &catalog); err != nil {
		return err
	}
	for _, g := range catalog.GPUs {
		if g.Memory*1024 < t.VRAMMiB || (t.Mode == domain.Dedicated && (!g.Secure || g.ID != podGPUIDs[t.GPU])) || (t.Mode == domain.Serverless && g.Pool != t.GPU) {
			continue
		}
		for _, dc := range g.DataCenters {
			if dc.ID == t.Region && (dc.Availability == "HIGH" || dc.Availability == "MEDIUM" || dc.Availability == "LOW") {
				return nil
			}
		}
	}
	return fmt.Errorf("%w: GPU or data center unavailable", domain.ErrUnsupportedAction)
}

func rpToken(dc DriverContext, purpose, id string) string {
	mac := hmac.New(sha256.New, dc.workerKey)
	mac.Write([]byte(purpose + "/" + id))
	return hex.EncodeToString(mac.Sum(nil))
}

func owner(dc DriverContext, id string) string { return "rm-" + rpToken(dc, "owner", id)[:24] }

func (d *RunpodDriver) find(ctx context.Context, dc DriverContext, kind, id, name string) (rpResource, error) {
	k, err := keys(dc)
	if err != nil {
		return rpResource{}, err
	}
	var found rpResource
	if id != "" {
		if !rpID.MatchString(id) {
			return found, domain.ErrInvalidConfig
		}
		if err = d.call(ctx, dc, "GET", kind+"/"+id, k.API, nil, &found); err != nil {
			return found, err
		}
		if found.ID != id || found.Name != name {
			return found, ErrUncertainOutcome
		}
		if kind == "serverless" && dc.Build != nil && dc.Build.Target.Durable() {
			p := dc.Build.Target.Prepared
			if found.Env["RM_ARCHIVE"] != p.Archive || found.Env["RM_IMAGE_RUNTIME"] != p.ImageRuntime ||
				found.Env["RM_MANIFEST"] != p.Manifest || found.Env["RM_ENGINE"] != p.Engine {
				return found, ErrUncertainOutcome
			}
		}
		return found, nil
	}
	cursor := ""
	for page := 0; page < 100; page++ {
		var list struct {
			Pods, Endpoints []rpResource
			Pagination      *struct {
				HasNextPage bool
				NextCursor  string
			}
		}
		if err = d.call(ctx, dc, "GET", kind+cursor, k.API, nil, &list); err != nil {
			return found, err
		}
		if list.Pagination == nil || (kind == "pods" && list.Pods == nil) || (kind == "serverless" && list.Endpoints == nil) {
			return found, ErrUncertainOutcome
		}
		for _, r := range append(list.Pods, list.Endpoints...) {
			if r.Name == name {
				if found.ID != "" || !rpID.MatchString(r.ID) {
					return found, ErrUncertainOutcome
				}
				found = r
			}
		}
		if !list.Pagination.HasNextPage {
			if found.ID == "" {
				return found, rpAbsent
			}
			return found, nil
		}
		if list.Pagination.NextCursor == "" {
			return found, ErrUncertainOutcome
		}
		cursor = "?cursor=" + url.QueryEscape(list.Pagination.NextCursor)
	}
	return found, ErrUncertainOutcome
}

func (d *RunpodDriver) create(ctx context.Context, dc DriverContext, kind, id string, t domain.DeploymentTarget, env map[string]string, cfg domain.DeploymentConfig) (rpResource, error) {
	var r rpResource
	if !t.Durable() {
		return r, domain.ErrInvalidConfig
	}
	expected, err := d.TargetGPU(t.Mode, t.Region, t.GPU)
	if err != nil || !verifiedGPU(t, expected, portableCatalog.Models[t.Prepared.Engine].VRAM) {
		return r, domain.ErrUnsupportedAction
	}
	k, err := keys(dc)
	if err != nil {
		return r, err
	}
	name := owner(dc, id)
	if _, err = d.find(ctx, dc, kind, "", name); !errors.Is(err, rpAbsent) {
		return r, ErrUncertainOutcome
	}
	if _, present := env["RM_ARCHIVE"]; present {
		return r, domain.ErrInvalidConfig
	}
	if _, present := env["RM_IMAGE_RUNTIME"]; present {
		return r, domain.ErrInvalidConfig
	}
	env["PORT"] = "8000"
	env["PORT_HEALTH"] = "8001"
	env["HEALTH_CHECK_PATH"] = "/ping"
	body := map[string]any{"name": name, "image": t.Image, "disk": 60, "env": env, "ports": []string{"8000/http"}, "dataCenterIds": []string{t.Region}}
	if k.Registry != "" {
		body["registry"] = k.Registry
	}
	if p := t.Prepared; p != nil {
		if t.Validate() != nil || p.Account != accountDigest(dc.Connection.ID, k.API) || !rpID.MatchString(p.Volume) {
			return r, domain.ErrInvalidConfig
		}
		mount := map[string]string{"volumeId": p.Volume}
		if kind == "pods" {
			mount["path"] = "/runpod-volume"
		}
		body["mounts"] = map[string]any{"global": []any{mount}}
		if p.ImageRuntime != "" {
			env["RM_IMAGE_RUNTIME"] = p.ImageRuntime
		} else {
			env["RM_ARCHIVE"] = p.Archive
		}
		env["RM_MANIFEST"] = p.Manifest
		env["RM_ENGINE"] = p.Engine
		env["RM_CACHE_ROOT"] = "/runpod-volume"
		if _, portable := portableCatalog.Models[p.Engine]; portable {
			const gib = 1 << 30
			body["disk"] = max(60, 20+(p.WeightBytes+gib-1)/gib)
		}
	}
	if kind == "pods" {
		body["cloud"] = "SECURE"
		body["gpu"] = map[string]any{"id": podGPUIDs[t.GPU], "count": 1}
		if d.PodLifetime > 0 {
			body["stopAt"] = time.Now().UTC().Add(d.PodLifetime).Format(time.RFC3339)
		}
	} else {
		body["gpu"] = map[string]any{"pools": []string{t.GPU}, "count": 1}
		body["type"] = "LOAD_BALANCER"
		body["scaling"] = map[string]any{"type": "REQUEST_COUNT", "requestCount": 1}
		body["flashboot"] = cfg.FlashBoot
		body["workers"] = map[string]int{"min": cfg.MinWorkers, "max": cfg.MaxWorkers, "idleTimeout": cfg.IdleSeconds, "initTimeout": 600}
		body["timeout"] = 300000
	}
	if err = d.call(ctx, dc, "POST", kind, k.API, body, &r); err != nil || !rpID.MatchString(r.ID) || r.Name != name {
		return r, errors.Join(ErrUncertainOutcome, err)
	}
	return r, nil
}

func (d *RunpodDriver) remove(ctx context.Context, dc DriverContext, kind, id, name string) error {
	k, err := keys(dc)
	if err != nil {
		return err
	}
	if id == "" {
		return domain.ErrInvalidConfig
	}
	// A drifted runtime still needs cleanup after confirming the remote ID and owner.
	dc.Build = nil
	_, err = d.find(ctx, dc, kind, id, name)
	if errors.Is(err, rpAbsent) {
		return nil
	}
	if err != nil {
		return err
	}
	err = d.call(ctx, dc, "DELETE", kind+"/"+id, k.API, nil, nil)
	if err != nil {
		return errors.Join(ErrUncertainOutcome, err)
	}
	return nil
}
