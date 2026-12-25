package main

import (
	"context"
	"errors"
	"slices"
	"strings"
)

type dockerImage struct {
	ID     string `json:"Id"`
	Config *struct {
		Env    []string
		Labels map[string]string
	}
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
