export const UPDATE_API = "/api/v1/admin/ops/update";

export type DeployMode = "binary_systemd" | "docker_updater" | "docker_manual" | "dev";

export type UpdateStage =
  | "backing_up"
  | "downloading"
  | "verifying"
  | "preflight"
  | "swapping"
  | "restarting"
  | "completed"
  | "failed";

export interface UpdateJob {
  id: string;
  target_version: string;
  stage: UpdateStage;
  started_at: string;
  error?: string;
}

export interface UpdateStatus {
  current_version: string;
  current_commit: string;
  latest_version: string;
  has_update: boolean;
  release_notes: string;
  deploy_mode: DeployMode;
  can_one_click_upgrade: boolean;
  can_rollback: boolean;
  has_new_migrations: boolean;
  active_job: UpdateJob | null;
  manual_command?: string;
  check_error?: string;
}
