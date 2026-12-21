function manifest() {
  return {
    id: "openai-videos", version: "1.0.0", modality: "video", endpoints: ["/v1/videos"],
    async: true, poll_interval_ms: 3000, timeout_sec: 1200
  };
}

var requestFields = [
  "prompt", "seconds", "duration", "size", "resolution", "aspect_ratio", "quality", "seed",
  "watermark", "generate_audio", "negative_prompt", "style", "camera_movement", "prompt_extend",
  "face_mode", "face_split", "first_frame_url", "last_frame_url", "input_reference", "image_url",
  "video_url", "reference_images", "reference_videos", "reference_audios"
];

function submitPath(ctx) {
  switch ((ctx.route_config || {}).path_profile) {
    case undefined:
    case "openai_videos": return "/videos";
    case "videos_generations": return "/videos/generations";
    case "video_generations": return "/video/generations";
    default: return "";
  }
}

function baseURL(ctx) {
  var base = String(ctx.provider.base_url || "").replace(/\/+$/, "");
  return /\/v\d+(?:\/openai)?$/.test(base) ? base : base + "/v1";
}

function headers(ctx) {
  return ctx.provider.api_key ? {Authorization: "Bearer " + ctx.provider.api_key} : {};
}

function validTaskID(id) {
  return typeof id === "string" && /^[A-Za-z0-9][A-Za-z0-9_.:-]{0,191}$/.test(id) && id.indexOf("..") === -1;
}

function fail(code) {
  return {status: "failed", error_code: code};
}

function submit(ctx) {
  var path = submitPath(ctx);
  if (!path) return fail("invalid_path_profile");
  var req = ctx.request || {};
  var outgoing = {method: "POST", url: baseURL(ctx) + path, headers: headers(ctx)};
  if (req._multipart) {
    var fields = req._multipart.fields || {};
    fields.model = [ctx.upstream_model];
    delete fields.async;
    outgoing.multipart = {fields: fields, files: req._multipart.files || []};
  } else {
    var body = {model: ctx.upstream_model};
    requestFields.forEach(function (key) {
      if (req[key] !== undefined) body[key] = req[key];
    });
    outgoing.content_type = "application/json";
    outgoing.body = JSON.stringify(body);
  }
  var response = host.http.request(outgoing);
  if (response.status < 200 || response.status >= 300) return fail("upstream_http_" + response.status);
  var wire = JSON.parse(response.body || "{}");
  if (!wire || wire.error) return fail("video_upstream_error");
  var data = wire.data || {};
  var id = wire.id || wire.task_id || data.id || data.task_id;
  if (!validTaskID(id)) return fail("invalid_task_id");
  return finish(ctx, id, wire, "queued");
}

function poll(ctx) {
  if (!submitPath(ctx)) return fail("invalid_path_profile");
  var id = ctx.upstream_task_id;
  if (!validTaskID(id)) return fail("invalid_task_id");
  var response = host.http.request({method: "GET", url: baseURL(ctx) + "/videos/" + encodeURIComponent(id), headers: headers(ctx)});
  if (response.status < 200 || response.status >= 300) return fail("upstream_http_" + response.status);
  var wire = JSON.parse(response.body || "{}");
  if (!wire || wire.error) return fail("video_upstream_error");
  return finish(ctx, id, wire, "");
}

function finish(ctx, id, wire, defaultStatus) {
  var data = Array.isArray(wire.data) ? wire.data[0] || {} : wire.data || {};
  var output = Array.isArray(wire.output) ? wire.output[0] || {} : wire.output || {};
  var status = String(wire.status || data.status || defaultStatus).toLowerCase();
  switch (status) {
    case "queued": case "submitted": case "pending": case "in_progress": case "running": case "processing":
      return {status: "in_progress", upstream_task_id: id};
    case "completed": case "succeeded": case "success":
      break;
    default:
      return fail("video_upstream_failed");
  }

  var direct = [wire, data, output, data.output, wire.result].map(function (item) {
    return item && (item.video_url || item.url);
  }).find(function (value) { return typeof value === "string" && value !== ""; });
  if (direct && !/^https?:\/\//i.test(direct)) return fail("invalid_video_url");
  var media = {
    result_key: "video", url: direct || baseURL(ctx) + "/videos/" + encodeURIComponent(id) + "/content",
    filename_hint: "video.mp4", auth_mode: direct ? "none" : "provider_bearer"
  };
  if (!direct) media.content_type = "video/mp4";
  var usage = measuredUsage(wire, data, output);
  var result = {model: ctx.model};
  if (usage.output_video_ms > 0) result.seconds = String(usage.output_video_ms / 1000);
  return {status: "completed", result: result, pending_media: [media], usage: usage};
}

function cancel(ctx) {
  if (!submitPath(ctx)) return {cancelled: false, message: "invalid_path_profile"};
  var id = ctx.upstream_task_id;
  if (!validTaskID(id)) return {cancelled: false, message: "invalid_task_id"};
  var response = host.http.request({method: "DELETE", url: baseURL(ctx) + "/videos/" + encodeURIComponent(id), headers: headers(ctx)});
  if (response.status < 200 || response.status >= 300) return {cancelled: false};
  var wire = JSON.parse(response.body || "{}");
  return {cancelled: !!wire && !wire.error && wire.deleted !== false && wire.cancelled !== false};
}

function count(value) {
  if (typeof value === "string" && /^\d+$/.test(value)) value = Number(value);
  return Number.isSafeInteger(value) && value >= 0 ? value : 0;
}

function milliseconds(value) {
  if (typeof value === "string" && /^\d+(?:\.\d+)?$/.test(value)) value = Number(value);
  return typeof value === "number" ? count(Math.round(value * 1000)) : 0;
}

function videoMilliseconds(source) {
  return count(source.output_video_ms) || count(source.duration_ms) || milliseconds(source.seconds) || milliseconds(source.duration);
}

function measuredUsage(wire, data, output) {
  var upstream = wire.usage || data.usage || output.usage || {};
  var duration = videoMilliseconds(upstream) || videoMilliseconds(wire) || videoMilliseconds(data) || videoMilliseconds(output);
  var usage = {calls: 1};
  if (duration > 0) usage.output_video_ms = duration;
  var input = count(upstream.input_video_ms) || count(wire.input_video_ms);
  if (input > 0) usage.input_video_ms = input;
  var tokens = count(upstream.output_tokens) || count(upstream.completion_tokens) || count(wire.output_tokens);
  if (tokens > 0) usage.output_tokens = tokens;
  return usage;
}

function normalizeUsage(ctx) {
  var raw = ctx.raw_usage || {};
  var req = ctx.request || {};
  var usage = measuredUsage(raw, {}, {});
  if (!usage.output_video_ms) {
    var requested = milliseconds(req.duration) || milliseconds(req.seconds);
    if (requested > 0) usage.output_video_ms = requested;
  }
  return usage;
}

module.exports = {manifest: manifest, submit: submit, poll: poll, cancel: cancel, normalizeUsage: normalizeUsage};
