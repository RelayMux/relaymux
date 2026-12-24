package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type dockerImage struct {
	ID     string `json:"Id"`
	Config *struct{ Env []string }
}

func gatewayRelease(image string) bool {
	return len(image) <= 160 && imagePattern.MatchString(image) &&
		!strings.HasSuffix(image, "-compute") && !strings.HasSuffix(image, "-updater")
}

// Read image defaults, not the environment overridden by Compose. Released
// Compute images already carry this Modal executable path, including v0.1.3.
func (image dockerImage) compute() bool {
	return slices.Contains(image.Config.Env, "RELAYMUX_IMAGE_VARIANT=compute") ||
		slices.Contains(image.Config.Env, "RELAYMUX_COMPUTE_MODAL_BIN=/opt/relaymux/venv/bin/modal")
}

func (u *updater) inspectImage(ctx context.Context, ref string) (dockerImage, error) {
	var image dockerImage
	if err := u.call(ctx, "GET", "/images/"+ref+"/json", nil, &image); err != nil {
		return image, err
	}
	digest, ok := strings.CutPrefix(image.ID, "sha256:")
	if !ok || !idPattern.MatchString(digest) || image.Config == nil {
		return image, errors.New("Docker returned incomplete image metadata")
	}
	return image, nil
}

// The optional Compose override contains only the release image. Keep the
// operator's current pin until the replacement has passed its health check.
func stageComposeImage(dir, image string) (string, error) {
	if dir == "" {
		return "", nil
	}
	f, err := os.CreateTemp(dir, ".gateway-image-*")
	if err != nil {
		return "", err
	}
	_, writeErr := fmt.Fprintf(f, "services:\n  relaymux:\n    image: %s\n", image)
	err = errors.Join(writeErr, f.Chmod(0644), f.Sync(), f.Close())
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

func commitComposeImage(pin string) error {
	if pin == "" {
		return nil
	}
	return os.Rename(pin, filepath.Join(filepath.Dir(pin), "gateway-image.yml"))
}
