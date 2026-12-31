var ENDPOINT = "/v1/videos/dubbing";
var VALID_ACTIONS = { prep: true, mix: true, lipsync: true };
var VALID_LIPSYNC_MODES = { fast: true, hq: true };
var BANNED_LIPSYNC_ENGINES = { wav2lip: true, insightface: true, heygem: true, duix: true };
var PRIVATE_URI_RE = /(?:volume|staged|file):\/\//i;

function manifest() {
  return {
    id: "managed-dubbing",
    version: "1.0.0",
    modality: "video",
    endpoints: [ENDPOINT],
    async: true,
    poll_interval_ms: 3000,
    timeout_sec: 1200
  };
}

function baseURL(ctx) {
  return String(ctx.provider.base_url || "").replace(/\/+$/, "");
}

function jobPath(id) {
  if (typeof id !== "string" || !/^[A-Za-z0-9_-]{1,128}$/.test(id)) {
    throw new Error("Invalid job identifier");
  }
  return ENDPOINT + "/" + id;
}

function positiveInt(v) {
  var n = Number(v);
  return isFinite(n) && n > 0 ? Math.round(n) : 0;
}

function parseJSONSafe(raw) {
  if (typeof raw !== "string" || !raw) return null;
  try {
    return JSON.parse(raw);
  } catch (e) {
    return null;
  }
}

function fail(code, msg) {
  return {
    status: "failed",
    error_code: code || "dubbing_failed",
    error_message: msg || "Video dubbing request failed"
  };
}

function request(ctx, method, path, body) {
  return host.http.request({
    method: method,
    url: baseURL(ctx) + path,
    headers: {
      "Content-Type": "application/json",
      "Authorization": "Bearer " + ctx.provider.api_key
    },
    body: body === undefined ? "" : JSON.stringify(body)
  });
}

function validateDubbingRequest(req) {
  req = req || {};
  var action = String(req.action || "prep").trim().toLowerCase();
  if (!VALID_ACTIONS[action]) {
    return {
      valid: false,
      error_code: "invalid_dubbing_request",
      error_message: "action must be prep, mix, or lipsync"
    };
  }
  if (PRIVATE_URI_RE.test(JSON.stringify(req))) {
    return {
      valid: false,
      error_code: "private_input",
      error_message: "private file or staged URIs are not allowed"
    };
  }
  if (action === "prep") {
    if (!req.source_video_b64 && !req.video_base64) {
      return {
        valid: false,
        error_code: "invalid_dubbing_request",
        error_message: "prep requires inline source_video_b64"
      };
    }
    if (req.max_speakers !== undefined) {
      var ms = Number(req.max_speakers);
      if (!isFinite(ms) || Math.floor(ms) !== ms || ms < 1 || ms > 12) {
        return {
          valid: false,
          error_code: "invalid_dubbing_request",
          error_message: "max_speakers must be an integer between 1 and 12"
        };
      }
    }
  } else if (action === "lipsync") {
    var mode = String(req.lip_sync_mode || req.engine || "fast").trim().toLowerCase();
    if (BANNED_LIPSYNC_ENGINES[mode]) {
      return {
        valid: false,
        error_code: "noncommercial_engine_blocked",
        error_message: "requested lip-sync engine is prohibited for commercial use; choose fast or hq"
      };
    }
    if (!VALID_LIPSYNC_MODES[mode]) {
      return {
        valid: false,
        error_code: "invalid_dubbing_request",
        error_message: "lip_sync_mode must be fast or hq"
      };
    }
    var hasMix = typeof req.mix_job_id === "string" && /^[A-Za-z0-9_-]{1,128}$/.test(req.mix_job_id);
    if (!hasMix && !req.source_video_b64 && !req.video_base64) {
      return {
        valid: false,
        error_code: "invalid_dubbing_request",
        error_message: "lipsync requires a valid mix_job_id or inline source_video_b64"
      };
    }
    if (req.max_yaw_deg !== undefined) {
      var yaw = Number(req.max_yaw_deg);
      if (!isFinite(yaw) || yaw < 10 || yaw > 75) {
        return {
          valid: false,
          error_code: "invalid_dubbing_request",
          error_message: "max_yaw_deg must be between 10 and 75"
        };
      }
    }
    if (req.min_face_px !== undefined) {
      var fpx = Number(req.min_face_px);
      if (!isFinite(fpx) || Math.floor(fpx) !== fpx || fpx < 32 || fpx > 512) {
        return {
          valid: false,
          error_code: "invalid_dubbing_request",
          error_message: "min_face_px must be an integer between 32 and 512"
        };
      }
    }
    if (req.min_asd_score !== undefined) {
      var asd = Number(req.min_asd_score);
      if (!isFinite(asd) || asd < 0 || asd > 1) {
        return {
          valid: false,
          error_code: "invalid_dubbing_request",
          error_message: "min_asd_score must be between 0 and 1"
        };
      }
    }
  } else {
    if (!req.prep_job_id || typeof req.prep_job_id !== "string" || !/^[A-Za-z0-9_-]{1,128}$/.test(req.prep_job_id)) {
      return {
        valid: false,
        error_code: "invalid_dubbing_request",
        error_message: "mix requires a valid prep_job_id"
      };
    }
    if (!Array.isArray(req.dubbed_segments) || req.dubbed_segments.length === 0) {
      return {
        valid: false,
        error_code: "invalid_dubbing_request",
        error_message: "mix requires a non-empty dubbed_segments array"
      };
    }
    for (var si = 0; si < req.dubbed_segments.length; si++) {
      var seg = req.dubbed_segments[si];
      if (!seg || typeof seg !== "object" || seg.start_s === undefined || seg.end_s === undefined || typeof seg.audio_b64 !== "string" || !seg.audio_b64.trim()) {
        return {
          valid: false,
          error_code: "invalid_dubbing_request",
          error_message: "each dubbed_segment requires start_s, end_s, and inline audio_b64"
        };
      }
    }
  }
  return { valid: true };
}

function validate(ctx) {
  if (ctx && ctx.endpoint && ctx.endpoint !== ENDPOINT) {
    return { valid: false, error_code: "unsupported_endpoint", error_message: "unsupported endpoint" };
  }
  return validateDubbingRequest(ctx && ctx.request);
}

function submit(ctx) {
  if (ctx.endpoint !== ENDPOINT ||
      (ctx.route_config && ctx.route_config.endpoint && ctx.route_config.endpoint !== ctx.endpoint)) {
    return fail("unsupported_endpoint", "Unsupported dubbing endpoint");
  }
  var req = (ctx && ctx.request) || {};
  var check = validateDubbingRequest(req);
  if (!check.valid) return fail(check.error_code, check.error_message);

  var fields = [
    "action", "source_video_b64", "video_base64", "source_language",
    "max_speakers", "prep_job_id", "dubbed_segments",
    "ducking_db", "target_lufs", "max_atempo", "emit_srt",
    "mix_job_id", "audio_b64", "lip_sync_mode", "max_yaw_deg",
    "min_face_px", "min_asd_score", "min_mouth_visibility", "force_all_frames"
  ];
  var payload = { model: ctx.upstream_model };
  for (var i = 0; i < fields.length; i++) {
    var k = fields[i];
    if (req[k] !== undefined) payload[k] = req[k];
  }
  var resp = request(ctx, "POST", ENDPOINT, payload);
  if (resp.status !== 202) {
    return fail("submission_http_" + resp.status, "Video dubbing submission failed");
  }
  var data = parseJSONSafe(resp.body);
  if (!data || typeof data.id !== "string") {
    return fail("missing_job_id", "Dubbing worker did not return a job identifier");
  }
  jobPath(data.id);
  return { status: "in_progress", upstream_task_id: data.id, poll_after_ms: 3000 };
}

function poll(ctx) {
  var path = jobPath(ctx.upstream_task_id);
  var resp = request(ctx, "GET", path);
  if (resp.status >= 500 || resp.status === 429) {
    throw new Error("Transient dubbing poll status " + resp.status);
  }
  if (resp.status !== 200) {
    return fail("poll_http_" + resp.status, "Video dubbing status check failed");
  }
  var data = parseJSONSafe(resp.body);
  if (!data || typeof data !== "object") {
    return fail("dubbing_failed", "Invalid dubbing status response");
  }
  if (data.status === "queued" || data.status === "running" || data.status === "in_progress") {
    return { status: "in_progress", poll_after_ms: 3000 };
  }
  if (data.status !== "completed") {
    return fail("dubbing_failed", "Video dubbing failed");
  }

  var srcMeta = (data.metadata && typeof data.metadata === "object") ? data.metadata : {};
  var durMs = positiveInt(srcMeta.duration_ms) || positiveInt(data.duration_ms) || positiveInt(Number(data.duration_seconds || 0) * 1000);
  var action = String(data.action || srcMeta.action || "mix");
  var safeMeta = { action: action };
  if (durMs > 0) safeMeta.duration_ms = durMs;
  if (typeof srcMeta.max_abs_drift_ms === "number") safeMeta.max_abs_drift_ms = srcMeta.max_abs_drift_ms;
  if (typeof srcMeta.all_fit_slot === "boolean") safeMeta.all_fit_slot = srcMeta.all_fit_slot;
  if (typeof srcMeta.speaker_count === "number") safeMeta.speaker_count = srcMeta.speaker_count;
  if (typeof srcMeta.segment_count === "number") safeMeta.segment_count = srcMeta.segment_count;
  if (typeof srcMeta.lip_sync_mode === "string" && VALID_LIPSYNC_MODES[srcMeta.lip_sync_mode]) {
    safeMeta.lip_sync_mode = srcMeta.lip_sync_mode;
  }
  if (typeof srcMeta.gated_in_count === "number") safeMeta.gated_in_count = srcMeta.gated_in_count;
  if (typeof srcMeta.passthrough_count === "number") safeMeta.passthrough_count = srcMeta.passthrough_count;
  if (typeof srcMeta.gpu_frames_saved_pct === "number") safeMeta.gpu_frames_saved_pct = srcMeta.gpu_frames_saved_pct;

  var result = {
    model: ctx.model,
    action: action,
    duration_seconds: durMs > 0 ? Math.round(durMs) / 1000 : 0,
    metadata: safeMeta
  };
  var usage = { calls: 1 };
  if (durMs > 0) usage.output_video_ms = durMs;

  if (action === "prep") {
    if (data.prep && typeof data.prep === "object") {
      var safeSpeakers = [];
      if (Array.isArray(data.prep.speakers)) {
        for (var spIdx = 0; spIdx < data.prep.speakers.length; spIdx++) {
          var sp = data.prep.speakers[spIdx] || {};
          safeSpeakers.push({
            speaker_id: String(sp.speaker_id || ""),
            ref_asset: String(sp.ref_asset || ""),
            sample_duration_s: Number(sp.sample_duration_s || 0),
            sample_text: String(sp.sample_text || "")
          });
        }
      }
      var safeSegments = [];
      if (Array.isArray(data.prep.segments)) {
        for (var sgIdx = 0; sgIdx < data.prep.segments.length; sgIdx++) {
          var sg = data.prep.segments[sgIdx] || {};
          safeSegments.push({
            idx: Number(sg.idx || sgIdx),
            start_s: Number(sg.start_s || 0),
            end_s: Number(sg.end_s || 0),
            slot_ms: positiveInt(sg.slot_ms),
            speaker_id: String(sg.speaker_id || ""),
            text: String(sg.text || ""),
            seg_asset: String(sg.seg_asset || "")
          });
        }
      }
      result.prep = {
        prep_job_id: String(data.prep.prep_job_id || ""),
        duration_ms: positiveInt(data.prep.duration_ms),
        detected_language: String(data.prep.detected_language || "unknown"),
        speakers: safeSpeakers,
        segments: safeSegments
      };
    }
    return { status: "completed", result: result, usage: usage };
  }

  return {
    status: "completed",
    result: result,
    usage: usage,
    pending_media: [{
      result_key: "video",
      url: baseURL(ctx) + path + "/content",
      filename_hint: ctx.upstream_task_id + ".mp4",
      content_type: "video/mp4",
      auth_mode: "provider_bearer"
    }]
  };
}

function cancel(ctx) {
  var resp = request(ctx, "POST", jobPath(ctx.upstream_task_id) + "/cancel");
  var data = parseJSONSafe(resp.body);
  var ok = resp.status === 200 && data && data.status === "cancelled";
  return { cancelled: !!ok, message: ok ? "cancelled" : "cancellation unavailable" };
}

function normalizeUsage(ctx) {
  var raw = (ctx && ctx.raw_usage) || {};
  var res = (ctx && ctx.result) || {};
  var meta = (res.metadata && typeof res.metadata === "object") ? res.metadata : {};
  var ms = positiveInt(raw.output_video_ms) ||
    positiveInt(raw.audio_ms) ||
    positiveInt(meta.duration_ms) ||
    positiveInt(Number(res.duration_seconds || 0) * 1000);
  var out = { calls: 1 };
  if (ms > 0) out.output_video_ms = ms;
  return out;
}

module.exports = {
  manifest: manifest,
  validate: validate,
  submit: submit,
  poll: poll,
  cancel: cancel,
  normalizeUsage: normalizeUsage
};
