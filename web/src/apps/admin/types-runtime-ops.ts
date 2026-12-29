export interface RuntimeOpsErrors {
  gateway_429_total: number;
  gateway_429_concurrency: number;
  gateway_429_rpm: number;
  gateway_429_tpm: number;
  gateway_429_queue_timeout: number;
  upstream_429: number;
  upstream_5xx: number;
  upstream_network_err: number;
  client_4xx: number;
  client_aborted_499: number;
}

export interface RuntimeOpsWindow {
  total_requests: number;
  success_2xx: number;
  sla_bps: number | null;
  rpm_current_1m: number;
  ttft_p50_ms: number | null;
  ttft_p95_ms: number | null;
  ttft_p99_ms: number | null;
  ttft_samples: number;
  errors: RuntimeOpsErrors;
  proactive_shaping_switches: number;
  pre_first_byte_retries: number;
}

export interface RuntimeOpsSeriesPoint {
  ts: string;
  requests: number;
  success_2xx: number;
  gateway_429: number;
  upstream_429: number;
  upstream_5xx: number;
  upstream_network_err: number;
  client_499: number;
  shaping_switches: number;
  retries: number;
  ttft_p95_ms: number | null;
}

export interface RuntimeOpsScopeDenials {
  user: number;
  key: number;
  model: number;
}

export interface RuntimeOpsQueueCounts {
  admitted: number;
  timed_out: number;
  queue_full: number;
  canceled: number;
}

export interface RuntimeOpsRateLimit {
  active_in_flight: number;
  queued_waiters: number;
  denials: {
    concurrency: RuntimeOpsScopeDenials;
    rpm: RuntimeOpsScopeDenials;
    tpm: { model: number };
    async_task: number;
  };
  queue: RuntimeOpsQueueCounts;
}

export interface RuntimeOpsRouter {
  open_circuits_count: number;
  circuit_trips: number;
  shaping_rate_saturated: number;
  shaping_slot_saturated: number;
  queue: RuntimeOpsQueueCounts;
}

export interface RuntimeOpsProviderRow {
  provider_id: string;
  provider_name: string;
  enabled: boolean;
  in_flight: number;
  max_concurrency: number;
  queue_depth: number;
  max_queue_depth: number;
  rpm_1m: number;
  rpm_limit: number;
  tpm_1m: number;
  tpm_limit: number;
  circuit_open: boolean;
  circuit_remaining_sec: number;
  circuit_reason: string;
  err_429_5m: number;
  err_5xx_5m: number;
  net_err_5m: number;
  shaping_5m: number;
}

export interface RuntimeOpsDBPool {
  driver: string;
  open_connections: number;
  in_use: number;
  idle: number;
  max_open_conns: number;
  max_idle_conns: number;
  conn_max_lifetime_sec: number;
  wait_count: number;
  wait_duration_ms: number;
  max_idle_closed: number;
  max_idle_time_closed: number;
  max_lifetime_closed: number;
}

export interface RuntimeOpsEgressPool {
  active_proxy_pools: number;
  max_pooled_proxies: number;
  max_idle_conns: number;
  max_idle_conns_per_host: number;
  idle_conn_timeout_sec: number;
}

export interface RuntimeOpsProcess {
  uptime_sec: number;
  goroutines: number;
  gomaxprocs: number;
  num_cpu: number;
  heap_alloc_bytes: number;
  heap_inuse_bytes: number;
  heap_sys_bytes: number;
  gc_cycles: number;
  last_gc_pause_ms: number;
}

export interface RuntimeOpsResponse {
  generated_at: string;
  status: "healthy" | "degraded" | "critical";
  meta_degraded: boolean;
  windows: {
    last_5m: RuntimeOpsWindow;
    last_60m: RuntimeOpsWindow;
  };
  series_60m: RuntimeOpsSeriesPoint[];
  ratelimit: RuntimeOpsRateLimit;
  router: RuntimeOpsRouter;
  providers: RuntimeOpsProviderRow[];
  db_pool: RuntimeOpsDBPool;
  egress_pool: RuntimeOpsEgressPool;
  process: RuntimeOpsProcess;
}
