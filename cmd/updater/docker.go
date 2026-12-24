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
