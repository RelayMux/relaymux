package compute

import "github.com/RelayMux/relaymux/internal/domain"

// Pre-M16 deployments keep these names so reconcile, stop and redeploy reach the same remote objects.
const (
	legacySharedVolume = "relaymux-shared-models"
	legacyFlashVSRApp  = "rm-flashvsr-video"
)

// modalNames are the per-account remote resource names of one Modal deployment.
type modalNames struct {
	App        string `json:"app_name"`
	Secret     string `json:"secret_name"`
	Volume     string `json:"volume_name"`
	FlashVSR   string `json:"flashvsr_app_name"`
	ProxyToken string `json:"proxy_token_name"`
}

// modalResourceNames derives every remote name from the namespace snapshotted on the deployment,
// so editing a connection's namespace never orphans resources that already exist.
func modalResourceNames(dep domain.ComputeDeployment) modalNames {
	app := modalRemoteName(dep)
	ns := dep.ResourceNamespace
	if ns == "" {
		return modalNames{
			App: app, Secret: clipName("rm-auth-"+app, 62), Volume: legacySharedVolume,
			FlashVSR: legacyFlashVSRApp, ProxyToken: clipName(app+"-edge", 60),
		}
	}
	return modalNames{
		App:        app,
		Secret:     clipName(ns+"-auth-"+app, 62),
		Volume:     ns + "-models",
		FlashVSR:   ns + "-flashvsr-video",
		ProxyToken: clipName(ns+"-edge-"+sourceHash([]byte(app))[:8], 60),
	}
}
