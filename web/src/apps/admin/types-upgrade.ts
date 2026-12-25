export const UPDATE_API = "/api/v1/admin/ops/update";

export type DeployMode = "binary_systemd" | "docker_updater" | "docker_manual" | "dev";

export type UpdateStage =
  | "backing_up"
  | "downloading"
  | "verifying"
  | "preflight"
  | "preparing_layout"
  | "starting_launcher"
  | "checking_launcher"
  | "updating_updater"
  | "finalizing"
  | "rolling_back"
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
  failed_stage?: UpdateStage;
  rollback_status?: "not_needed" | "succeeded" | "failed";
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
  last_job?: UpdateJob;
  grouped_upgrade?: boolean;
  updater_self_upgrade?: boolean;
  manual_command?: string;
  check_error?: string;
}
