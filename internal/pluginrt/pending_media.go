package pluginrt

import (
	"fmt"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

// AddPendingAsset projects a staged artifact into a plugin result in arrival order.
func AddPendingAsset(out map[string]any, item PendingMediaItem, staged StageMediaOutput) error {
	key := strings.TrimSpace(item.ResultKey)
	if key == "" {
		key = "media"
	}
	target := out
	if parent, child, nested := strings.Cut(key, "."); nested {
		if parent == "" || child == "" || strings.Contains(child, ".") {
			return fmt.Errorf("%w: invalid media result key", domain.ErrPluginError)
		}
		if out[parent] == nil {
			out[parent] = map[string]any{}
		}
		var ok bool
		if target, ok = out[parent].(map[string]any); !ok {
			return fmt.Errorf("%w: conflicting media result key", domain.ErrPluginError)
		}
		key = child
	}
	asset := make(map[string]any, len(item.Metadata)+5)
	for k, v := range item.Metadata {
		asset[k] = v
	}
	asset["asset_id"], asset["url"] = staged.AssetID, staged.URL
	asset["content_type"], asset["size_bytes"] = staged.ContentType, staged.SizeBytes
	asset["sha256"] = staged.SHA256
	if item.URLOnly {
		if item.ArrayMode || len(item.Metadata) != 0 {
			return fmt.Errorf("%w: conflicting media URL projection", domain.ErrPluginError)
		}
		target[key] = staged.URL
	} else if item.ArrayMode {
		list, ok := target[key].([]any)
		if !ok && target[key] != nil {
			return fmt.Errorf("%w: conflicting media result array", domain.ErrPluginError)
		}
		target[key] = append(list, asset)
	} else {
		target[key] = asset
	}
	return nil
}
