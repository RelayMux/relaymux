package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Docker can acknowledge exec start before the probe exits. Inspect that
// same process until its exit code is final before starting another probe.
func (u *updater) probeSucceeded(ctx context.Context, id string) bool {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		var state struct {
			Running  bool
			ExitCode *int
		}
		if u.call(ctx, "GET", "/exec/"+id+"/json", nil, &state) != nil {
			return false
		}
		if !state.Running && state.ExitCode != nil {
			return *state.ExitCode == 0
		}
		select {
		case <-ctx.Done():
			return false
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
		return &dockerError{method, strings.SplitN(path, "?", 2)[0], res.StatusCode}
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

type dockerError struct {
	method, path string
	status       int
}

func (e *dockerError) Error() string {
	return fmt.Sprintf("Docker %s %s returned %d", e.method, e.path, e.status)
}

func missing(err error) bool {
	var status *dockerError
	return errors.As(err, &status) && status.status == http.StatusNotFound
}

func (u *updater) inspectContainer(ctx context.Context, ref string) (container, error) {
	var result container
	err := u.call(ctx, "GET", "/containers/"+ref+"/json", nil, &result)
	if err == nil && !idPattern.MatchString(result.ID) {
		err = errors.New("Docker returned incomplete container metadata")
	}
	return result, err
}

func (u *updater) create(ctx context.Context, name string, config map[string]any) (string, error) {
	var result struct {
		ID string `json:"Id"`
	}
	if err := u.call(ctx, "POST", "/containers/create?name="+name, config, &result); err != nil {
		return "", err
	}
	if !idPattern.MatchString(result.ID) {
		return "", errors.New("Docker returned an invalid replacement ID")
	}
	return result.ID, nil
}

func (u *updater) remove(ctx context.Context, path string) error {
	err := u.call(ctx, "DELETE", path, nil, nil)
	if missing(err) {
		return nil
	}
	return err
}

func (u *updater) waitProbe(ctx context.Context, id string, cmd []string) error {
	ctx, cancel := context.WithTimeout(ctx, u.probeTimeout)
	defer cancel()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		var check struct {
			ID string `json:"Id"`
		}
		if u.call(ctx, "POST", "/containers/"+id+"/exec", map[string]any{"Cmd": cmd}, &check) == nil &&
			idPattern.MatchString(check.ID) &&
			u.call(ctx, "POST", "/exec/"+check.ID+"/start", map[string]bool{"Detach": true}, nil) == nil &&
			u.probeSucceeded(ctx, check.ID) {
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.New("container probe did not pass")
		case <-ticker.C:
		}
	}
}

func (u *updater) gatewayProbe(ctx context.Context, id, version string) error {
	cmd := []string{"/usr/local/bin/relaymux", "healthcheck", "--timeout", "2s"}
	if version != "" {
		cmd = append(cmd, "--expect-version", version)
	}
	return u.waitProbe(ctx, id, cmd)
}
