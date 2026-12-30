// Common transport for private, same-origin asynchronous workers.
// The host appends each adapter's manifest, accepted fields and result converter.
function request(ctx, method, path, body) {
  return host.http.request({
    method: method,
    url: String(ctx.provider.base_url).replace(/\/+$/, "") + path,
    headers: {
      "Content-Type": "application/json",
      "Authorization": "Bearer " + ctx.provider.api_key
    },
    body: body === undefined ? "" : JSON.stringify(body)
  });
}

function failure(code) {
  return { status: "failed", error_code: code, error_message: "Media request failed" };
}

function jobPath(id) {
  if (!/^[A-Za-z0-9_-]{1,128}$/.test(id)) throw new Error("Invalid job identifier");
  return pollBase + "/" + id;
}

function submit(ctx) {
  if (manifest().endpoints.indexOf(ctx.endpoint) === -1 ||
      (ctx.route_config && ctx.route_config.endpoint && ctx.route_config.endpoint !== ctx.endpoint)) {
    return failure("unsupported_endpoint");
  }
  var payload = { model: ctx.upstream_model };
  var keys = typeof fields === "function" ? fields(ctx) : fields;
  if (typeof fields === "function" && ctx.request_id) payload.request_id = ctx.request_id;
  keys.forEach(function(k) {
    if (ctx.request[k] !== undefined) payload[k] = ctx.request[k];
  });
  if (typeof transformPayload === "function") payload = transformPayload(ctx, payload);
  if (payload && payload.status === "failed") return payload;
  // Private volume handles belong to the worker. No user-provided upload destinations.
  if (/(?:volume|staged|file):\/\//i.test(JSON.stringify(payload))) return failure("private_input");
  var resp = request(ctx, "POST", ctx.endpoint, payload);
  if (resp.status !== 202) return failure("submission_http_" + resp.status);
  var data = JSON.parse(resp.body);
  if (!data || typeof data.id !== "string") return failure("missing_job_id");
  jobPath(data.id);
  return { status: "in_progress", upstream_task_id: data.id, poll_after_ms: 3000 };
}

function poll(ctx) {
  var path = jobPath(ctx.upstream_task_id);
  var resp = request(ctx, "GET", path);
  if (resp.status !== 200) return failure("poll_http_" + resp.status);
  var data = JSON.parse(resp.body);
  if (["running", "queued", "in_progress"].indexOf(data.status) !== -1) {
    return { status: "in_progress", poll_after_ms: 3000 };
  }
  if (data.status !== "completed") {
    if (data.error && data.error.code === "reference_processing_failed") {
      return { status: "failed", error_code: "reference_processing_failed",
        error_message: "Reference transcription or dispatch failed" };
    }
    return failure("media_job_failed");
  }
  return completed(ctx, data, path);
}

function protectedContent(ctx, path, result, kind, mime, ext, usage) {
  return {
    status: "completed", result: result, usage: usage || { calls: 1 },
    pending_media: [{
      result_key: kind,
      url: String(ctx.provider.base_url).replace(/\/+$/, "") + path + "/content",
      filename_hint: ctx.upstream_task_id + "." + ext, content_type: mime,
      auth_mode: "provider_bearer"
    }]
  };
}

function cancel(ctx) {
  var resp = request(ctx, "POST", jobPath(ctx.upstream_task_id) + "/cancel");
  var ok = resp.status === 200 && JSON.parse(resp.body).status === "cancelled";
  return { cancelled: ok, message: ok ? "cancelled" : "cancellation unavailable" };
}

function defaultNormalizeUsage() {
  return { calls: 1 };
}

module.exports = {
  manifest: manifest,
  submit: submit,
  poll: poll,
  cancel: cancel,
  normalizeUsage: typeof normalizeUsage === "function" ? normalizeUsage : defaultNormalizeUsage
};
