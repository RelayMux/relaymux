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
	"os"
	"path/filepath"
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
	FailedStage   string    `json:"failed_stage,omitempty"`
	Rollback      string    `json:"rollback_status,omitempty"`
}

type updater struct {
	docker        *http.Client
	secret        []byte
	project, name string
	pinDir        string
	probeTimeout  time.Duration
	mu            sync.Mutex
	seen          map[[32]byte]time.Time
	preparing     bool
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
		pinDir: os.Getenv("RELAYMUX_UPDATER_PIN_DIR"), probeTimeout: 30 * time.Second, seen: make(map[[32]byte]time.Time)}
	if len(os.Args) == 2 && os.Args[1] == "probe" {
		if err := u.probeHTTP(); err != nil {
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "handoff" {
		if err := u.runHandoff(os.Args[2]); err != nil {
			log.Fatal("upgrade worker could not persist or recover its state")
		}
		return
	}
	if len(os.Args) != 1 {
		log.Fatal("invalid updater command")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", u.health)
	mux.HandleFunc("POST /update", u.handle)
	mux.HandleFunc("GET /job", u.handle)
	srv := &http.Server{Addr: ":8090", Handler: mux, ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 20 * time.Second, MaxHeaderBytes: 8 << 10}
	go u.resumePreparation()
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
	current, err := u.readJob()
	if err != nil {
		http.Error(w, "updater state unavailable", http.StatusServiceUnavailable)
		return
	}
	if r.Method == http.MethodGet {
		_ = json.NewEncoder(w).Encode(current)
		return
	}
	var in struct{ ID, Image string }
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF ||
		!gatewayRelease(in.Image) || !jobPattern.MatchString(in.ID) {
		http.Error(w, "invalid update request", http.StatusBadRequest)
		return
	}
	if !filepath.IsAbs(u.pinDir) {
		http.Error(w, "durable upgrade state unavailable", http.StatusServiceUnavailable)
		return
	}
	_, txErr := os.Stat(filepath.Join(u.pinDir, transactionFile))
	if txErr != nil && !errors.Is(txErr, os.ErrNotExist) {
		http.Error(w, "updater state unavailable", http.StatusServiceUnavailable)
		return
	}
	if u.preparing || txErr == nil || current.ID == in.ID || current.active() || current.Rollback == "failed" {
		http.Error(w, "update in progress or rollback needs recovery", http.StatusConflict)
		return
	}
	next := job{ID: in.ID, TargetVersion: strings.SplitN(in.Image, ":", 2)[1], Stage: "downloading", StartedAt: time.Now().UTC()}
	if err := u.writeJob(next); err != nil {
		http.Error(w, "could not save upgrade state", http.StatusServiceUnavailable)
		return
	}
	u.preparing = true
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(next)
	go u.prepareHandoff(next)
}

func (j job) active() bool {
	return j.ID != "" && j.Stage != "failed" && j.Stage != "completed"
}

type container struct {
	ID                 string `json:"Id"`
	Image              string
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
