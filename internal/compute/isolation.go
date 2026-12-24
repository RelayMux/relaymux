package compute

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

func clipName(name string, limit int) string {
	if len(name) > limit {
		name = name[:limit]
	}
	return strings.TrimRight(name, "-._")
}

// managedProviderName includes the owning account name in Admin lists; existing providers keep their stored name.
func managedProviderName(conn domain.ComputeConnection, dep domain.ComputeDeployment) string {
	var b strings.Builder
	for _, r := range strings.ToLower(conn.Name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	account := clipName(b.String(), 32)
	if account == "" {
		account = clipName(conn.NamespacePrefix, 32)
	}
	if account == "" {
		return fmt.Sprintf("managed-%s-r%d", dep.Slug, dep.Revision)
	}
	return fmt.Sprintf("managed-%s-%s-r%d", account, dep.Slug, dep.Revision)
}

// IPCollisionWarning reports other accounts of the same platform that egress from the same public IP.
type IPCollisionWarning struct {
	EgressIP string            `json:"egress_ip"`
	Accounts []domain.OwnerRef `json:"accounts"`
}

// finishVerified records a successful verification, its measured egress IP and any cross-account IP collision.
func (s *Service) finishVerified(ctx context.Context, actor domain.Actor, conn domain.ComputeConnection, job domain.ComputeJob, res VerifyResult, cleanLog string, secrets []string) (domain.ComputeJob, error) {
	now := s.nowFn()
	result := map[string]any{
		"summary":   scrubLog(res.Summary, secrets...),
		"egress_ip": res.EgressIP,
		"details":   res.Details,
	}
	collisions, err := s.store.RecordComputeConnectionEgressIP(ctx, conn.ID, res.EgressIP)
	if err != nil {
		s.logger.Warn("record compute egress ip failed", "connection_id", conn.ID, "error", err)
	}
	if len(collisions) > 0 {
		result["ip_collision_warning"] = IPCollisionWarning{EgressIP: res.EgressIP, Accounts: collisions}
	}
	resBytes, _ := json.Marshal(result)
	_ = s.store.FinishComputeJob(ctx, job.ID, domain.ComputeJobSucceeded, "", cleanLog, string(resBytes), "")
	_ = s.store.RecordComputeConnectionStatus(ctx, actor, conn.ID, "verified", "", &now)
	return s.store.GetComputeJob(ctx, job.ID)
}
