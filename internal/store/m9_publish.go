package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type RevisionBinding struct {
	Deployment     domain.ComputeDeployment
	ReplaceID      string
	RetailRevision int64
}

// Both the new route and the admission fence on its predecessor commit together.
// In-flight work still resolves the predecessor's immutable route and provider.
func (s *Store) activateRevision(ctx context.Context, tx *sql.Tx, a domain.Actor, r domain.ModelRoute, b RevisionBinding) error {
	d := b.Deployment
	now := s.nowParam(time.Now().UTC())
	exec := func(q string, args ...any) error {
		result, err := tx.ExecContext(ctx, s.rebind(q), args...)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return errors.Join(domain.ErrConflict, err)
		}
		return nil
	}
	if err := exec(`UPDATE models SET retail_revision=retail_revision WHERE id=? AND retail_revision=?`, r.ModelID, b.RetailRevision); err != nil {
		return err
	}
	if err := exec(`UPDATE compute_deployments SET published_route_id=?,published_model_id=?,published_provider_id=?,lifecycle_state='published',updated_at=?,last_error=''
 WHERE id=? AND revision=? AND health_status='healthy' AND lifecycle_state IN ('healthy','published')
 AND (published_route_id IS NULL OR published_route_id=?)
 AND NOT EXISTS (SELECT 1 FROM compute_jobs WHERE deployment_id=? AND status IN ('running','needs_reconcile') AND action IN ('stop','deploy'))`,
		r.ID, r.ModelID, r.ProviderID, now, d.ID, d.Revision, r.ID, d.ID); err != nil {
		return err
	}
	var raw string
	err := tx.QueryRowContext(ctx, s.rebind(`SELECT target_json FROM compute_builds WHERE artifact_id=?`), d.ArtifactID).Scan(&raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil {
		var t domain.DeploymentTarget
		if json.Unmarshal([]byte(raw), &t) != nil {
			return domain.ErrInvalidConfig
		}
		if t.Durable() {
			var ok int
			err = tx.QueryRowContext(ctx, s.rebind(`SELECT COUNT(*) FROM compute_executions x
          JOIN compute_jobs j ON j.id=x.owner_id JOIN compute_deployments d ON d.id=x.deployment_id
          JOIN compute_connections c ON c.id=d.connection_id
          WHERE x.deployment_id=? AND d.artifact_id=? AND x.revision=d.revision AND x.artifact_id=d.artifact_id AND c.enabled=?
          AND x.route_id='' AND x.phase='completed' AND j.status='succeeded' AND j.remote_ref=d.remote_app_id
          AND NOT EXISTS (SELECT 1 FROM compute_jobs pending WHERE pending.deployment_id=d.id AND pending.idempotency_key LIKE 'trial-%'
          AND pending.status IN ('running','needs_reconcile'))`), d.ID, d.ArtifactID, true).Scan(&ok)
			if err != nil || ok == 0 {
				return errors.Join(domain.ErrDeploymentNotHealthy, err)
			}
		}
	}
	if err := exec(`UPDATE compute_revisions SET provider_id=?,route_id=?,state='published' WHERE deployment_id=? AND revision=?`, r.ProviderID, r.ID, d.ID, d.Revision); err != nil {
		return err
	}
	if r.PluginID != "" {
		if _, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO compute_route_plugins(route_id,plugin_id,version,modality,manifest_json,source_js,sha256)
 SELECT ?,id,version,modality,manifest_json,source_js,sha256 FROM plugin_bundles WHERE id=? ON CONFLICT(route_id) DO NOTHING`), r.ID, r.PluginID); err != nil {
			return err
		}
	}
	if b.ReplaceID != "" {
		if b.ReplaceID == d.ID {
			return domain.ErrConflict
		}
		if err := exec(`UPDATE compute_deployments SET lifecycle_state='healthy',updated_at=? WHERE id=? AND lifecycle_state='published' AND published_model_id=?`, now, b.ReplaceID, r.ModelID); err != nil {
			return err
		}
		if err := exec(`UPDATE model_routes SET enabled=?,drain_state='draining',updated_at=? WHERE id=(SELECT published_route_id FROM compute_deployments WHERE id=?) AND drain_state='active'`, false, now, b.ReplaceID); err != nil {
			return err
		}
		if err := exec(`UPDATE compute_revisions SET state='healthy' WHERE deployment_id=? AND revision=(SELECT revision FROM compute_deployments WHERE id=?)`, b.ReplaceID, b.ReplaceID); err != nil {
			return err
		}
	}
	return s.audit(ctx, tx, a, "compute.deployment.publish", d.ID, map[string]string{"route": r.ID, "replaced": b.ReplaceID})
}

func (s *Store) DeleteUnusedModel(ctx context.Context, m domain.Model) error {
	_, err := s.db.ExecContext(ctx, s.rebind(`DELETE FROM models WHERE id=? AND retail_revision=? AND NOT EXISTS (SELECT 1 FROM model_routes WHERE model_id=models.id)`), m.ID, m.RetailRevision)
	if err == nil {
		s.invalidateHot(hotModel, hotRoutes, hotTierTrafficCeilings)
	}
	return err
}

func (s *Store) BoundArtifactIDs(ctx context.Context, modelID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, s.rebind(`SELECT DISTINCT artifact_id FROM compute_deployments WHERE published_model_id=? AND lifecycle_state<>'stopped'`), modelID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// RoutePlugin keeps the published adapter version available after a catalog upgrade.
// Admission still checks the current plugin's enabled flag before selecting a route.
func (s *Store) RoutePlugin(ctx context.Context, routeID, pluginID string) (domain.PluginBundle, error) {
	var p domain.PluginBundle
	err := s.db.QueryRowContext(ctx, s.rebind(`SELECT plugin_id,version,modality,manifest_json,source_js,sha256 FROM compute_route_plugins WHERE route_id=?`), routeID).Scan(&p.ID, &p.Version, &p.Modality, &p.ManifestJSON, &p.SourceJS, &p.SHA256)
	if errors.Is(err, sql.ErrNoRows) {
		return s.GetPlugin(ctx, pluginID)
	}
	if err != nil {
		return p, err
	}
	if p.ID != pluginID || p.SHA256 != HashPluginSource(p.SourceJS) {
		return domain.PluginBundle{}, domain.ErrInvalidConfig
	}
	p.Enabled = true
	return p, nil
}
