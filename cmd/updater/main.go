package main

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
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

var (
	imagePattern   = regexp.MustCompile("^ghcr\\.io/relaymux/relaymux:(v?[0-9]+\\.[0-9]+\\.[0-9]+(-[a-zA-Z0-9.]+)?)$")
	idPattern      = regexp.MustCompile("^[a-f0-9]{64}$")
	jobPattern     = regexp.MustCompile("^[a-f0-9]{24}$")
	projectPattern = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,62}$")
)

type job struct {
	ID            string    `json:"id"`
	TargetVersion string    `json:"target_version"`
	Stage         string    `json:"stage"`
	StartedAt     time.Time `json:"started_at"`
	Error         string    `json:"error,omitempty"`
}

type updater struct {
	docker        *http.Client
	secret        []byte
	project, name string
	probeTimeout  time.Duration
	mu            sync.Mutex
	seen          map[[32]byte]time.Time
	current       job
}

func main() {
	secret, project := os.Getenv("RELAYMUX_UPDATER_SECRET"), os.Getenv("RELAYMUX_UPDATER_PROJECT")
	if len(secret) < 32 || !projectPattern.MatchString(project) {
		log.Fatal("updater requires a secret of at least 32 bytes and its Compose project name")
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return dialer.DialContext(ctx, "unix", "/var/run/docker.sock")
	}}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	u := &updater{docker: client, secret: []byte(secret), project: project, name: project + "-relaymux-1",
		probeTimeout: 30 * time.Second, seen: make(map[[32]byte]time.Time)}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		if err := u.call(r.Context(), http.MethodGet, "/_ping", nil, nil); err != nil {
			http.Error(w, "Docker unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "{\"status\":\"ok\"}\n")
	})
	mux.HandleFunc("POST /update", u.handle)
	mux.HandleFunc("GET /job", u.handle)
	srv := &http.Server{Addr: ":8090", Handler: mux, ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 20 * time.Second, MaxHeaderBytes: 8 << 10}
	log.Fatal(srv.ListenAndServe())
}

func (u *updater) authenticate(r *http.Request, body []byte, now time.Time) bool {
	stamp := r.Header.Get("X-Updater-Timestamp")
	at, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil || now.Sub(at) > time.Minute || at.Sub(now) > time.Minute {
		return false
	}
	raw, err := hex.DecodeString(r.Header.Get("X-Updater-Signature"))
	if err != nil || len(raw) != sha256.Size {
		return false
	}
	h := hmac.New(sha256.New, u.secret)
	_, _ = fmt.Fprintf(h, "%s\n%s\n%s\n", stamp, r.Method, r.URL.Path)
	_, _ = h.Write(body)
	if !hmac.Equal(raw, h.Sum(nil)) {
		return false
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	for sig, deadline := range u.seen {
		if now.After(deadline) {
			delete(u.seen, sig)
		}
	}
	key := [32]byte(raw)
	if _, exists := u.seen[key]; exists || len(u.seen) >= 8192 {
		return false
	}
	u.seen[key] = at.Add(time.Minute)
	return true
}

func (u *updater) handle(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024))
	if err != nil || r.URL.RawQuery != "" || !u.authenticate(r, body, time.Now()) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodGet {
		_ = json.NewEncoder(w).Encode(u.current)
		return
	}
	var in struct{ ID, Image string }
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF ||
		!imagePattern.MatchString(in.Image) || len(in.Image) > 160 || !jobPattern.MatchString(in.ID) {
		http.Error(w, "invalid update request", http.StatusBadRequest)
		return
	}
	if u.current.ID == in.ID || (u.current.ID != "" && u.current.Stage != "failed" && u.current.Stage != "completed") {
		http.Error(w, "update in progress", http.StatusConflict)
		return
	}
	u.current = job{ID: in.ID, TargetVersion: strings.SplitN(in.Image, ":", 2)[1], Stage: "downloading", StartedAt: time.Now().UTC()}
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(u.current)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		err := u.update(ctx, in.Image)
		u.mu.Lock()
		defer u.mu.Unlock()
		u.current.Stage = "completed"
		if err != nil {
			u.current.Stage, u.current.Error = "failed", err.Error()
			log.Print(err)
		}
	}()
}

func (u *updater) stage(value string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.current.Stage = value
}

type container struct {
	ID                 string `json:"Id"`
	Name               string
	Config, HostConfig map[string]json.RawMessage
	Mounts             []struct {
		Type, Name, Source, Destination string
		RW                              bool
	}
	State           struct{ Running bool }
	NetworkSettings struct {
		Networks map[string]struct {
			Aliases, Links         []string
			IPAMConfig, DriverOpts json.RawMessage
		}
	}
}

func configValue[T any](config map[string]json.RawMessage, key string) (value T) {
	_ = json.Unmarshal(config[key], &value)
	return value
}

func (u *updater) target(ctx context.Context) (container, error) {
	var target container
	if err := u.call(ctx, "GET", "/containers/"+u.name+"/json", nil, &target); err != nil {
		return target, err
	}
	labels := configValue[map[string]string](target.Config, "Labels")
	user := configValue[string](target.Config, "User")
	secure := false
	for _, opt := range configValue[[]string](target.HostConfig, "SecurityOpt") {
		if opt == "no-new-privileges" || opt == "no-new-privileges:true" || opt == "no-new-privileges=true" {
			secure = true
		}
	}
	if !idPattern.MatchString(target.ID) || target.Name != "/"+u.name || !target.State.Running ||
		labels["com.docker.compose.service"] != "relaymux" || labels["com.docker.compose.project"] != u.project ||
		!configValue[bool](target.HostConfig, "ReadonlyRootfs") || configValue[bool](target.HostConfig, "Privileged") ||
		configValue[string](target.HostConfig, "NetworkMode") == "host" ||
		(user != "65532:65532" && user != "65532") || !secure {
		return target, errors.New("candidate is not the hardened RelayMux Compose container")
	}
	for _, mount := range target.Mounts {
		if strings.HasSuffix(mount.Source, "/docker.sock") || strings.HasSuffix(mount.Destination, "/docker.sock") {
			return target, errors.New("gateway Docker socket mount is forbidden")
		}
	}
	return target, nil
}

func (old container) keepAnonymousVolumes() error {
	mounts := configValue[[]map[string]any](old.HostConfig, "Mounts")
	bound := make(map[string]bool)
	for _, bind := range configValue[[]string](old.HostConfig, "Binds") {
		if parts := strings.Split(bind, ":"); len(parts) >= 2 {
			bound[parts[1]] = true
		}
	}
	for _, mount := range mounts {
		if target, ok := mount["Target"].(string); ok {
			bound[target] = true
		}
	}
	for _, mount := range old.Mounts {
		if mount.Type == "volume" && mount.Name != "" && !bound[mount.Destination] {
			mounts = append(mounts, map[string]any{"Type": "volume", "Source": mount.Name, "Target": mount.Destination, "ReadOnly": !mount.RW})
		}
	}
	if len(mounts) > 0 {
		data, err := json.Marshal(mounts)
		if err != nil {
			return err
		}
		old.HostConfig["Mounts"] = data
	}
	return nil
}

func (u *updater) update(ctx context.Context, image string) error {
	if !imagePattern.MatchString(image) {
		return errors.New("image outside release allowlist")
	}
	old, err := u.target(ctx)
	if err != nil {
		return err
	}
	if err := old.keepAnonymousVolumes(); err != nil {
		return err
	}
	if err := u.call(ctx, "POST", "/images/create?fromImage="+url.QueryEscape(image), nil, nil); err != nil {
		return err
	}
	var pinned struct {
		ID string `json:"Id"`
	}
	if err := u.call(ctx, "GET", "/images/"+image+"/json", nil, &pinned); err != nil {
		return err
	}
	if !strings.HasPrefix(pinned.ID, "sha256:") || !idPattern.MatchString(strings.TrimPrefix(pinned.ID, "sha256:")) {
		return errors.New("pulled release has no valid content digest")
	}

	body := make(map[string]any, len(old.Config)+2)
	for key, val := range old.Config {
		body[key] = val
	}
	body["Image"] = pinned.ID
	body["HostConfig"] = old.HostConfig
	body["NetworkingConfig"] = map[string]any{"EndpointsConfig": old.NetworkSettings.Networks}
	u.stage("swapping")
	base := "/containers/" + old.ID
	if err := u.call(ctx, "POST", base+"/stop", nil, nil); err != nil {
		return err
	}

	var replacement struct {
		ID string `json:"Id"`
	}
	restore := func(cause error) error { return errors.Join(cause, u.restore(old.ID, replacement.ID)) }
	if err := u.call(ctx, "POST", base+"/rename?name="+u.name+"-previous-"+old.ID[:12], nil, nil); err != nil {
		return restore(err)
	}
	if err := u.call(ctx, "POST", "/containers/create?name="+u.name, body, &replacement); err != nil {
		return restore(err)
	}
	if !idPattern.MatchString(replacement.ID) {
		return restore(errors.New("invalid replacement container ID"))
	}
	u.stage("restarting")
	if err := u.call(ctx, "POST", "/containers/"+replacement.ID+"/start", nil, nil); err != nil {
		return restore(err)
	}
	if err := u.waitHealthy(ctx, replacement.ID); err != nil {
		return restore(err)
	}
	return u.call(ctx, "DELETE", base, nil, nil)
}

func (u *updater) restore(oldID, replacementID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 70*time.Second)
	defer cancel()
	if idPattern.MatchString(replacementID) {
		if err := u.call(ctx, "DELETE", "/containers/"+replacementID+"?force=true", nil, nil); err != nil {
			return fmt.Errorf("remove unhealthy replacement: %w", err)
		}
	}
	base := "/containers/" + oldID
	var state struct{ Name string }
	if err := u.call(ctx, "GET", base+"/json", nil, &state); err != nil {
		return err
	}
	if state.Name != "/"+u.name {
		if err := u.call(ctx, "POST", base+"/rename?name="+u.name, nil, nil); err != nil {
			return err
		}
	}
	if err := u.call(ctx, "POST", base+"/start", nil, nil); err != nil {
		return err
	}
	return u.waitHealthy(ctx, oldID)
}

func (u *updater) waitHealthy(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(ctx, u.probeTimeout)
	defer cancel()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		var check struct {
			ID string `json:"Id"`
		}
		cmd := map[string]any{"Cmd": []string{"/usr/local/bin/relaymux", "healthcheck", "--timeout", "2s"}}
		if u.call(ctx, "POST", "/containers/"+id+"/exec", cmd, &check) == nil &&
			idPattern.MatchString(check.ID) &&
			u.call(ctx, "POST", "/exec/"+check.ID+"/start", map[string]bool{"Detach": false, "Tty": false}, nil) == nil {
			var state struct {
				Running  bool
				ExitCode int
			}
			if u.call(ctx, "GET", "/exec/"+check.ID+"/json", nil, &state) == nil && !state.Running && state.ExitCode == 0 {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return errors.New("gateway did not pass its health check")
		case <-ticker.C:
		}
	}
}

func (u *updater) call(ctx context.Context, method, path string, payload, result any) error {
	var body io.Reader
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://docker/v1.44"+path, body)
	if err != nil {
		return err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := u.docker.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotModified && (strings.HasSuffix(path, "/start") || strings.HasSuffix(path, "/stop")) {
		return nil
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("Docker %s %s returned %d", method, strings.SplitN(path, "?", 2)[0], res.StatusCode)
	}
	if strings.HasPrefix(path, "/images/create?") {
		dec := json.NewDecoder(res.Body)
		for {
			var event struct{ Error string }
			err := dec.Decode(&event)
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
			if event.Error != "" {
				return errors.New("Docker release image pull failed")
			}
		}
	}
	if result == nil {
		_, err := io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
		return err
	}
	return json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(result)
}
