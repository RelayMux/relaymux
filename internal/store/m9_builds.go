package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

// RegisterBuild is only called with a build supplied by a trusted adapter.
// A released version cannot be silently replaced, even during gateway startup.
func (s *Store) RegisterBuild(ctx context.Context, actor domain.Actor, b domain.WorkloadBuild) error {
	bp, rt, build, err := b.Digests()
	if err != nil {
		return err
	}
	if b.Artifact.ID != "build-"+build {
		return fmt.Errorf("%w: build ID does not match content", domain.ErrInvalidConfig)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	blue, _ := json.Marshal(b.Blueprint)
	runtime, _ := json.Marshal(b.Runtime)
	target, _ := json.Marshal(b.Target)
	if _, err = tx.ExecContext(ctx, s.rebind(`INSERT INTO compute_blueprints(name,version,digest,definition) VALUES(?,?,?,?) ON CONFLICT(name,version) DO NOTHING`), b.Blueprint.Name, b.Blueprint.Version, bp, string(blue)); err != nil {
		return err
	}
	var stored string
	if err = tx.QueryRowContext(ctx, s.rebind(`SELECT digest FROM compute_blueprints WHERE name=? AND version=?`), b.Blueprint.Name, b.Blueprint.Version).Scan(&stored); err != nil {
		return err
	}
	if stored != bp {
		return domain.ErrConflict
	}
	if _, err = tx.ExecContext(ctx, s.rebind(`INSERT INTO compute_runtimes(digest,definition) VALUES(?,?) ON CONFLICT(digest) DO NOTHING`), rt, string(runtime)); err != nil {
		return err
	}
	if err = s.insertArtifact(ctx, tx, b.Artifact); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, s.rebind(`INSERT INTO compute_builds(artifact_id,blueprint_digest,runtime_digest,build_digest,target_json) VALUES(?,?,?,?,?) ON CONFLICT(artifact_id) DO NOTHING`), b.Artifact.ID, bp, rt, build, string(target)); err != nil {
		return err
	}
	if err = s.audit(ctx, tx, actor, "compute.build.register", b.Artifact.ID, map[string]string{"blueprint": bp, "runtime": rt}); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) WorkloadBuild(ctx context.Context, a domain.ComputeArtifact) (domain.WorkloadBuild, error) {
	b := domain.WorkloadBuild{Artifact: a}
	var blue, runtime, target, bp, rt, build string
	err := s.db.QueryRowContext(ctx, s.rebind(`SELECT w.definition,r.definition,b.target_json,b.blueprint_digest,b.runtime_digest,b.build_digest
 FROM compute_builds b JOIN compute_blueprints w ON w.digest=b.blueprint_digest JOIN compute_runtimes r ON r.digest=b.runtime_digest WHERE b.artifact_id=?`), a.ID).Scan(&blue, &runtime, &target, &bp, &rt, &build)
	if errors.Is(err, sql.ErrNoRows) {
		return b, domain.ErrNotFound
	}
	if err != nil {
		return b, err
	}
	decoder := json.NewDecoder(strings.NewReader(blue))
	decoder.UseNumber()
	if !json.Valid([]byte(blue)) || decoder.Decode(&b.Blueprint) != nil || json.Unmarshal([]byte(runtime), &b.Runtime) != nil || json.Unmarshal([]byte(target), &b.Target) != nil {
		return b, domain.ErrInvalidConfig
	}
	x, y, z, err := b.Digests()
	if err != nil {
		return b, err
	}
	if x != bp || y != rt || z != build || a.ID != "build-"+z {
		return b, domain.ErrInvalidConfig
	}
	return b, nil
}
