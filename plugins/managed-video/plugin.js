var pollBase = "/v1/videos";
var fields = "prompt task aspect_ratio target seconds duration resolution size quality seed generate_audio num_inference_steps flow_shift audio_flow_shift conditions reference_conditions first_frame_url last_frame_url end_image_url image_url reference_image_urls reference_audio_urls reference_video_urls reference_resize_mode prompt_expansion_mode upscale_mode color_correction decode_every video_url source_video reference_videos variant target_resolution".split(" ");

function manifest() {
  return {
    "id": "managed-video",
    "version": "1.0.0",
    "modality": "video",
    "endpoints": [
      "/v1/videos"
    ],
    "async": true,
    "poll_interval_ms": 3000,
    "timeout_sec": 3000
  };
}

function positiveInt(v) {
  var n = Number(v);
  return isFinite(n) && n > 0 ? Math.round(n) : 0;
}

function videoMs(src) {
  if (!src || typeof src !== "object") return 0;
  return positiveInt(src.output_video_ms) ||
    positiveInt(src.duration_ms) ||
    positiveInt(Number(src.duration_seconds || src.seconds || src.duration || 0) * 1000);
}

function transformPayload(ctx, payload) {
  var model = String((ctx && ctx.upstream_model) || "").toLowerCase();
  if (model.indexOf("minimax-h3") === 0) {
    var res = String(payload.resolution || "").trim().toLowerCase();
    if (res === "720p" || res === "720" || res === "hd" || res === "1280x720" || res === "720x1280") {
      payload.resolution = "768p";
    }
    if (payload.target && typeof payload.target === "object") {
      var edge = String(payload.target.short_edge || "").trim().toLowerCase();
      if (edge === "720p" || edge === "720") {
        var nextTarget = {};
        Object.keys(payload.target).forEach(function(k) { nextTarget[k] = payload.target[k]; });
        nextTarget.short_edge = 768;
        payload.target = nextTarget;
      }
    }
  }
  return payload;
}

function completed(ctx, data, path) {
  var upUsage = (data.usage && typeof data.usage === "object") ? data.usage : {};
  var ms = videoMs(upUsage) || videoMs(data);
  var sec = ms > 0 ? Math.round(ms) / 1000 : Number(data.seconds || data.duration_seconds || 0);
  var result = { model: ctx.model, duration_seconds: sec };
  if (ms > 0) result.duration_ms = ms;
  var usage = { calls: 1 };
  if (ms > 0) usage.output_video_ms = ms;
  return protectedContent(ctx, path, result, "video", "video/mp4", "mp4", usage);
}

function normalizeUsage(ctx) {
  var raw = (ctx && ctx.raw_usage) || {};
  var res = (ctx && ctx.result) || {};
  var req = (ctx && ctx.request) || {};
  var ms = videoMs(raw) || videoMs(res) || videoMs(req);
  var out = { calls: 1 };
  if (ms > 0) out.output_video_ms = ms;
  return out;
}

// include managed.js
