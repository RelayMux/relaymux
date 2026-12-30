var pollBase = "/v1/audio/music";
var fields = "prompt lyrics input caption instructions instrumental duration seconds duration_seconds audio_format response_format seed bpm key_scale vocal_language style tags cot abc abc_score include_abc_score cfg_scale abc_max_tokens ode_steps reference_audio reference_audio_url".split(" ");
var validScoreStatuses = { ready: true, disabled: true, missing: true, truncated: true, invalid: true };
var validCots = { full: true, melody: true, off: true };

function manifest() {
  return {
    "id": "managed-music",
    "version": "1.0.0",
    "modality": "audio",
    "endpoints": [
      "/v1/audio/music"
    ],
    "async": true,
    "poll_interval_ms": 3000,
    "timeout_sec": 1500
  };
}

function positiveInt(v) {
  var n = Number(v);
  return isFinite(n) && n > 0 ? Math.round(n) : 0;
}

function completed(ctx, data, path) {
  var fmt = data.audio_format || "mp3";
  var mime = { mp3: "audio/mpeg", wav: "audio/wav", flac: "audio/flac" }[fmt];
  if (typeof mime !== "string") return failure("unknown_audio_format");
  var srcMeta = (data.metadata && typeof data.metadata === "object") ? data.metadata : {};
  var durSec = Number(data.duration_seconds || 0);
  var durMs = positiveInt(srcMeta.duration_ms) || positiveInt(data.duration_ms) || positiveInt(durSec * 1000);
  if (durSec <= 0 && durMs > 0) durSec = Math.round(durMs) / 1000;

  // Strict white-label metadata whitelist: never forward upstream_repo, vae_repo, access_mode, or license governance fields.
  var safeMeta = {};
  if (typeof srcMeta.cot === "string" && validCots[srcMeta.cot]) safeMeta.cot = srcMeta.cot;
  var scoreStatus = typeof srcMeta.score_status === "string" && validScoreStatuses[srcMeta.score_status] ? srcMeta.score_status : "";
  if (scoreStatus) safeMeta.score_status = scoreStatus;
  if (typeof srcMeta.abc_score === "string" && srcMeta.abc_score.length > 0 &&
      (!scoreStatus || scoreStatus === "ready" || scoreStatus === "truncated")) {
    safeMeta.abc_score = srcMeta.abc_score;
  }
  if (durMs > 0) safeMeta.duration_ms = durMs;
  var sr = positiveInt(srcMeta.sample_rate);
  if (sr > 0) safeMeta.sample_rate = sr;
  var ch = positiveInt(srcMeta.channels);
  if (ch > 0) safeMeta.channels = ch;
  if (srcMeta.seed_used !== undefined && srcMeta.seed_used !== null && isFinite(Number(srcMeta.seed_used)) && Number(srcMeta.seed_used) >= 0) {
    safeMeta.seed_used = Math.trunc(Number(srcMeta.seed_used));
  }

  var result = { model: ctx.model, audio_format: fmt, duration_seconds: durSec };
  if (Object.keys(safeMeta).length > 0) result.metadata = safeMeta;
  var usage = { calls: 1 };
  if (durMs > 0) usage.audio_ms = durMs;
  return protectedContent(ctx, path, result, "audio", mime, fmt, usage);
}

function normalizeUsage(ctx) {
  var raw = (ctx && ctx.raw_usage) || {};
  var res = (ctx && ctx.result) || {};
  var meta = (res.metadata && typeof res.metadata === "object") ? res.metadata : {};
  var ms = positiveInt(raw.audio_ms) ||
           positiveInt(raw.duration_ms) ||
           positiveInt(meta.duration_ms) ||
           positiveInt(res.duration_ms) ||
           positiveInt(Number(res.duration_seconds || 0) * 1000);
  var out = { calls: 1 };
  if (ms > 0) out.audio_ms = ms;
  return out;
}

function transformPayload(ctx, payload) {
  var req = (ctx && ctx.request) || {};
  var hasCanonical = req.instrumental !== undefined && req.instrumental !== null;
  var hasAlias = req.is_instrumental !== undefined && req.is_instrumental !== null;
  if (hasCanonical && hasAlias && Boolean(req.instrumental) !== Boolean(req.is_instrumental)) {
    return {
      status: "failed",
      error_code: "invalid_audio_request",
      error_message: "conflicting instrumental and is_instrumental parameters"
    };
  }
  if (!hasCanonical && hasAlias) {
    payload.instrumental = Boolean(req.is_instrumental);
  }
  return payload;
}

// include managed.js
