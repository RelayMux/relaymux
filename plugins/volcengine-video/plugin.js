function manifest() {
  return {id: "volcengine-video", version: "1.0.0", modality: "video", endpoints: ["/v1/videos"],
    async: true, poll_interval_ms: 2000, timeout_sec: 900};
}

function taskRequest(ctx, method, id, payload) {
  var base = String(ctx.provider.base_url).replace(/\/+$/, "");
  if (!/\/api\/v3$/.test(base)) base += "/api/v3";
  return host.http.request({
    method: method, url: base + "/contents/generations/tasks" + (id ? "/" + encodeURIComponent(id) : ""),
    headers: {Authorization: "Bearer " + ctx.provider.api_key},
    content_type: "application/json", body: payload ? JSON.stringify(payload) : ""
  });
}

function submit(ctx) {
  var req = ctx.request || {};
  var content = Array.isArray(req.content) ? req.content.slice() : [];
  if (typeof req.prompt === "string" && req.prompt.trim()) {
    content.unshift({type: "text", text: req.prompt});
  }
  [["first_frame", req.first_frame_url || req.input_reference],
    ["last_frame", req.last_frame_url]].forEach(function (ref) {
    if (typeof ref[1] === "string" && ref[1]) {
      content.push({type: "image_url", image_url: {url: ref[1]}, role: ref[0]});
    }
  });
  [["image", req.reference_images], ["video", req.reference_videos],
    ["audio", req.reference_audios]].forEach(function (group) {
    if (!Array.isArray(group[1])) return;
    group[1].forEach(function (value) {
      if (typeof value !== "string" || !value) return;
      var kind = group[0] + "_url";
      var entry = {type: kind, role: "reference_" + group[0]};
      entry[kind] = {url: value};
      content.push(entry);
    });
  });
  if (!content.length) return fail("invalid_video_request");
  var body = {model: ctx.upstream_model, content: content};
  ["resolution", "ratio", "seed", "watermark", "generate_audio", "return_last_frame", "service_tier"].forEach(function (key) {
    if (req[key] !== undefined) body[key] = req[key];
  });
  if (req.seconds !== undefined || req.duration !== undefined) {
    var duration = Number(req.seconds !== undefined ? req.seconds : req.duration);
    if (!Number.isSafeInteger(duration) || duration < -1 || duration === 0) return fail("invalid_video_request");
    body.duration = duration;
  }
  var sizes = {"1280x720": ["720p", "16:9"], "720x1280": ["720p", "9:16"],
    "1920x1080": ["1080p", "16:9"], "1080x1920": ["1080p", "9:16"]};
  if (req.size) {
    var size = sizes[req.size];
    if (!size) return fail("unsupported_video_size");
    body.resolution = size[0];
    body.ratio = size[1];
  }
  var resp = taskRequest(ctx, "POST", "", body);
  if (resp.status < 200 || resp.status >= 300) return fail("video_upstream_http");
  var wire = JSON.parse(resp.body || "{}");
  if (wire.error || typeof wire.id !== "string" || !wire.id) return fail("video_upstream_error");
  return {status: "in_progress", upstream_task_id: wire.id, poll_after_ms: 2000};
}

function poll(ctx) {
  var resp = taskRequest(ctx, "GET", ctx.upstream_task_id);
  if (resp.status === 429 || resp.status >= 500) return {status: "in_progress"};
  if (resp.status < 200 || resp.status >= 300) return fail("video_poll_http");
  var wire = JSON.parse(resp.body || "{}");
  if (wire.status === "queued" || wire.status === "running") return {status: "in_progress"};
  if (wire.status !== "succeeded" || !wire.content || !wire.content.video_url) return fail("video_upstream_failed");
  var raw = wire.usage || {};
  var tokens = raw.completion_tokens !== undefined ? raw.completion_tokens : raw.total_tokens;
  var duration = wire.duration_ms != null ? wire.duration_ms : Number(wire.duration) * 1000;
  var usage = {};
  if (Number.isSafeInteger(tokens) && tokens >= 0) usage.output_tokens = tokens;
  if (Number.isSafeInteger(duration) && duration > 0) usage.output_video_ms = duration;
  if (Number.isSafeInteger(raw.input_video_ms) && raw.input_video_ms >= 0) usage.input_video_ms = raw.input_video_ms;
  if (!Object.keys(usage).length) return fail("video_upstream_usage");
  var meta = {};
  if (duration > 0) meta.duration_sec = duration / 1000;
  if (typeof wire.resolution === "string") meta.resolution = wire.resolution;
  if (typeof wire.ratio === "string") meta.ratio = wire.ratio;
  var assets = [{result_key: "video", url: wire.content.video_url, content_type: "video/mp4", metadata: meta}];
  if (wire.content.last_frame_url) assets.push({result_key: "last_frame", url: wire.content.last_frame_url});
  return {status: "completed", result: {model: ctx.model}, pending_media: assets, usage: usage};
}

function cancel(ctx) {
  var resp = taskRequest(ctx, "DELETE", ctx.upstream_task_id);
  if (resp.status < 200 || resp.status >= 300) return {cancelled: false};
  var wire = JSON.parse(resp.body || "{}");
  return {cancelled: !wire.error && !(wire.ResponseMetadata && wire.ResponseMetadata.Error)};
}

function fail(code) { return {status: "failed", error_code: code}; }
function normalizeUsage(ctx) { return ctx.raw_usage; }

module.exports = {manifest: manifest, submit: submit, poll: poll, cancel: cancel, normalizeUsage: normalizeUsage};
