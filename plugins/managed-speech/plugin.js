var ENDPOINT = "/v1/audio/speech";
var VALID_FORMATS = {
  mp3: "audio/mpeg",
  wav: "audio/wav",
  flac: "audio/flac"
};
var VALID_MODES = {
  voice_design: true,
  controllable_clone: true,
  zero_shot_clone: true,
  continuation_clone: true
};
var FORWARD_FIELDS = [
  "input",
  "text",
  "voice",
  "instructions",
  "style",
  "response_format",
  "audio_format",
  "speed",
  "cfg_value",
  "inference_timesteps",
  "reference_audio",
  "prompt_audio",
  "prompt_text",
  "emo_audio",
  "emo_text",
  "emo_vector",
  "emo_alpha",
  "duration_factor",
  "target_duration_ms",
  "slot_lock_min_factor",
  "slot_lock_max_factor",
  "slot_lock_tolerance_ms",
  "language",
  "pause_ms",
  "max_chunk_chars",
  "disable_chunking",
  "sanitize_style",
  "lock_chunk_timbre",
  "normalize_loudness",
  "target_lufs",
  "normalize_text",
  "retry_badcase",
  "retry_badcase_max_times",
  "temperature",
  "top_p",
  "top_k",
  "repetition_penalty",
  "num_beams",
  "interval_silence",
  "max_mel_tokens",
  "max_text_tokens_per_segment",
  "use_random",
  "seed"
];
var PRIVATE_URI_RE = /(?:volume|staged|file):\/\//i;

function manifest() {
  return {
    id: "managed-speech",
    version: "1.0.0",
    modality: "audio",
    endpoints: [ENDPOINT],
    async: true,
    poll_interval_ms: 2000,
    timeout_sec: 420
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
    error_code: code || "speech_failed",
    error_message: msg || "Speech synthesis request failed"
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

function validateSpeechRequest(req, ctx) {
  req = req || {};
  var rawText = req.input !== undefined ? req.input : req.text;
  if (typeof rawText !== "string" || !rawText.trim()) {
    return {
      valid: false,
      error_code: "invalid_speech_request",
      error_message: "input must be a non-empty text string"
    };
  }
  var modelHint = String((ctx && (ctx.upstream_model || ctx.model)) || req.model || "").toLowerCase();
  if (modelHint.indexOf("indextts") !== -1 && req.reference_audio === undefined && req.prompt_audio === undefined) {
    return {
      valid: false,
      error_code: "invalid_speech_request",
      error_message: "reference_audio is required for this speech model"
    };
  }
  if (rawText.trim().length > 10000) {
    return {
      valid: false,
      error_code: "invalid_speech_request",
      error_message: "input exceeds maximum length of 10000 characters"
    };
  }
  if (req.reference_audio_url !== undefined || req.prompt_audio_url !== undefined || req.emo_audio_url !== undefined) {
    return {
      valid: false,
      error_code: "invalid_speech_request",
      error_message: "send inline base64 reference_audio/emo_audio instead of a URL"
    };
  }
  var rawRF = req.response_format;
  var rawAF = req.audio_format;
  var rf = rawRF !== undefined && rawRF !== null ? String(rawRF).trim().toLowerCase() : "";
  var af = rawAF !== undefined && rawAF !== null ? String(rawAF).trim().toLowerCase() : "";
  if (rf && !VALID_FORMATS[rf]) {
    return {
      valid: false,
      error_code: "invalid_speech_request",
      error_message: "response_format must be one of mp3, wav, or flac"
    };
  }
  if (af && !VALID_FORMATS[af]) {
    return {
      valid: false,
      error_code: "invalid_speech_request",
      error_message: "audio_format must be one of mp3, wav, or flac"
    };
  }
  if (rf && af && rf !== af) {
    return {
      valid: false,
      error_code: "invalid_speech_request",
      error_message: "conflicting response_format and audio_format values"
    };
  }
  if (req.speed !== undefined && req.speed !== null && String(req.speed).trim() !== "") {
    var sp = Number(req.speed);
    if (!isFinite(sp) || sp < 0.5 || sp > 2.0) {
      return {
        valid: false,
        error_code: "invalid_speech_request",
        error_message: "speed must be between 0.5 and 2.0"
      };
    }
  }
  if (req.cfg_value !== undefined && req.cfg_value !== null && String(req.cfg_value).trim() !== "") {
    var cfg = Number(req.cfg_value);
    if (!isFinite(cfg) || cfg < 1.0 || cfg > 5.0) {
      return {
        valid: false,
        error_code: "invalid_speech_request",
        error_message: "cfg_value must be between 1.0 and 5.0"
      };
    }
  }
  if (req.inference_timesteps !== undefined && req.inference_timesteps !== null && String(req.inference_timesteps).trim() !== "") {
    var steps = Number(req.inference_timesteps);
    if (!isFinite(steps) || Math.floor(steps) !== steps || steps < 4 || steps > 30) {
      return {
        valid: false,
        error_code: "invalid_speech_request",
        error_message: "inference_timesteps must be an integer between 4 and 30"
      };
    }
  }
  if (req.duration_factor !== undefined && req.duration_factor !== null && String(req.duration_factor).trim() !== "") {
    var df = Number(req.duration_factor);
    if (!isFinite(df) || df < 0.5 || df > 2.0) {
      return {
        valid: false,
        error_code: "invalid_speech_request",
        error_message: "duration_factor must be between 0.5 and 2.0"
      };
    }
  }
  if (req.target_duration_ms !== undefined && req.target_duration_ms !== null && String(req.target_duration_ms).trim() !== "") {
    var td = Number(req.target_duration_ms);
    if (!isFinite(td) || Math.floor(td) !== td || td < 500 || td > 120000) {
      return {
        valid: false,
        error_code: "invalid_speech_request",
        error_message: "target_duration_ms must be an integer between 500 and 120000"
      };
    }
  }
  if (req.emo_alpha !== undefined && req.emo_alpha !== null && String(req.emo_alpha).trim() !== "") {
    var ea = Number(req.emo_alpha);
    if (!isFinite(ea) || ea < 0.0 || ea > 1.0) {
      return {
        valid: false,
        error_code: "invalid_speech_request",
        error_message: "emo_alpha must be between 0.0 and 1.0"
      };
    }
  }
  if (req.emo_vector !== undefined && req.emo_vector !== null) {
    if (!Array.isArray(req.emo_vector) || req.emo_vector.length !== 8) {
      return {
        valid: false,
        error_code: "invalid_speech_request",
        error_message: "emo_vector must be an 8-element float array"
      };
    }
    for (var vi = 0; vi < 8; vi++) {
      var vv = Number(req.emo_vector[vi]);
      if (!isFinite(vv) || vv < 0.0 || vv > 1.2) {
        return {
          valid: false,
          error_code: "invalid_speech_request",
          error_message: "emo_vector elements must be between 0.0 and 1.2"
        };
      }
    }
  }
  if (req.emo_audio !== undefined && req.emo_audio !== null) {
    if (typeof req.emo_audio !== "string" || !req.emo_audio.trim() || /^https?:\/\//i.test(req.emo_audio.trim())) {
      return {
        valid: false,
        error_code: "invalid_speech_request",
        error_message: "emo_audio must be inline base64 or a data:audio/...;base64 URI"
      };
    }
  }
  if (req.normalize_loudness !== undefined && typeof req.normalize_loudness !== "boolean") {
    return {
      valid: false,
      error_code: "invalid_speech_request",
      error_message: "normalize_loudness must be a boolean"
    };
  }
  var boolFields = ["disable_chunking", "sanitize_style", "lock_chunk_timbre", "normalize_text", "retry_badcase", "use_random"];
  for (var bi = 0; bi < boolFields.length; bi++) {
    var bk = boolFields[bi];
    if (req[bk] !== undefined && typeof req[bk] !== "boolean") {
      return {
        valid: false,
        error_code: "invalid_speech_request",
        error_message: bk + " must be a boolean"
      };
    }
  }
  var floatRanges = [
    ["target_lufs", -24.0, -10.0],
    ["slot_lock_min_factor", 0.5, 1.0],
    ["slot_lock_max_factor", 1.0, 2.0],
    ["temperature", 0.1, 1.5],
    ["top_p", 0.1, 1.0],
    ["repetition_penalty", 1.0, 20.0]
  ];
  for (var fi = 0; fi < floatRanges.length; fi++) {
    var fk = floatRanges[fi][0];
    if (req[fk] !== undefined && req[fk] !== null && String(req[fk]).trim() !== "") {
      var fv = Number(req[fk]);
      if (!isFinite(fv) || fv < floatRanges[fi][1] || fv > floatRanges[fi][2]) {
        return {
          valid: false,
          error_code: "invalid_speech_request",
          error_message: fk + " must be between " + floatRanges[fi][1] + " and " + floatRanges[fi][2]
        };
      }
    }
  }
  var intRanges = [
    ["pause_ms", 0, 2000],
    ["max_chunk_chars", 20, 400],
    ["slot_lock_tolerance_ms", 50, 2000],
    ["retry_badcase_max_times", 1, 10],
    ["top_k", 1, 100],
    ["num_beams", 1, 5],
    ["interval_silence", 0, 2000],
    ["max_mel_tokens", 100, 3000],
    ["max_text_tokens_per_segment", 40, 300]
  ];
  for (var ii = 0; ii < intRanges.length; ii++) {
    var ik = intRanges[ii][0];
    if (req[ik] !== undefined && req[ik] !== null && String(req[ik]).trim() !== "") {
      var iv = Number(req[ik]);
      if (!isFinite(iv) || Math.floor(iv) !== iv || iv < intRanges[ii][1] || iv > intRanges[ii][2]) {
        return {
          valid: false,
          error_code: "invalid_speech_request",
          error_message: ik + " must be an integer between " + intRanges[ii][1] + " and " + intRanges[ii][2]
        };
      }
    }
  }
  var hasRef = req.reference_audio !== undefined || req.prompt_audio !== undefined;
  if (req.prompt_text !== undefined && String(req.prompt_text).trim() !== "" && !hasRef) {
    return {
      valid: false,
      error_code: "invalid_speech_request",
      error_message: "prompt_text requires reference_audio"
    };
  }
  if (hasRef) {
    var refVal = req.reference_audio !== undefined ? req.reference_audio : req.prompt_audio;
    if (typeof refVal !== "string" || !refVal.trim() || /^https?:\/\//i.test(refVal.trim())) {
      return {
        valid: false,
        error_code: "invalid_speech_request",
        error_message: "reference_audio must be inline base64 or a data:audio/...;base64 URI"
      };
    }
  }
  if (PRIVATE_URI_RE.test(JSON.stringify(req))) {
    return {
      valid: false,
      error_code: "private_input",
      error_message: "private volume or file URIs are not allowed"
    };
  }
  return { valid: true };
}

function validate(ctx) {
  if (ctx && ctx.endpoint && ctx.endpoint !== ENDPOINT) {
    return {
      valid: false,
      error_code: "unsupported_endpoint",
      error_message: "managed-speech supports only /v1/audio/speech"
    };
  }
  return validateSpeechRequest(ctx && ctx.request, ctx);
}

function submit(ctx) {
  if (ctx.endpoint !== ENDPOINT ||
      (ctx.route_config && ctx.route_config.endpoint && ctx.route_config.endpoint !== ctx.endpoint)) {
    return fail("unsupported_endpoint", "Unsupported speech endpoint");
  }
  var req = (ctx && ctx.request) || {};
  var check = validateSpeechRequest(req, ctx);
  if (!check.valid) return fail(check.error_code, check.error_message);

  var payload = { model: ctx.upstream_model };
  for (var i = 0; i < FORWARD_FIELDS.length; i++) {
    var k = FORWARD_FIELDS[i];
    if (req[k] !== undefined) payload[k] = req[k];
  }
  if (payload.input === undefined && payload.text !== undefined) {
    payload.input = payload.text;
  }
  if (payload.response_format === undefined && payload.audio_format !== undefined) {
    payload.response_format = payload.audio_format;
  }
  if (PRIVATE_URI_RE.test(JSON.stringify(payload))) {
    return fail("private_input", "Private input URIs are not allowed");
  }

  var resp = request(ctx, "POST", ENDPOINT, payload);
  if (resp.status !== 202) {
    return fail("submission_http_" + resp.status, "Speech synthesis submission failed");
  }
  var data = parseJSONSafe(resp.body);
  if (!data || typeof data.id !== "string") {
    return fail("missing_job_id", "Speech worker did not return a job identifier");
  }
  jobPath(data.id);
  return { status: "in_progress", upstream_task_id: data.id, poll_after_ms: 2000 };
}

function poll(ctx) {
  var path = jobPath(ctx.upstream_task_id);
  var resp = request(ctx, "GET", path);
  if (resp.status >= 500 || resp.status === 429) {
    throw new Error("Transient speech poll status " + resp.status);
  }
  if (resp.status !== 200) {
    return fail("poll_http_" + resp.status, "Speech synthesis status check failed");
  }
  var data = parseJSONSafe(resp.body);
  if (!data || typeof data !== "object") {
    return fail("speech_failed", "Invalid speech status response");
  }
  if (data.status === "queued" || data.status === "running" || data.status === "in_progress") {
    return { status: "in_progress", poll_after_ms: 2000 };
  }
  if (data.status !== "completed") {
    return fail("speech_failed", "Speech synthesis failed");
  }

  var fmt = String(data.audio_format || "mp3").trim().toLowerCase();
  var mime = VALID_FORMATS[fmt];
  if (!mime) return fail("unknown_audio_format", "Unsupported audio format returned");

  var srcMeta = (data.metadata && typeof data.metadata === "object") ? data.metadata : {};
  var durSec = Number(data.duration_seconds || 0);
  var durMs = positiveInt(srcMeta.duration_ms) || positiveInt(data.duration_ms) || positiveInt(durSec * 1000);
  if (durSec <= 0 && durMs > 0) durSec = Math.round(durMs) / 1000;

  // Strict white-label metadata whitelist: never forward upstream_repo, license, or access_mode.
  var safeMeta = {};
  if (durMs > 0) safeMeta.duration_ms = durMs;
  var sr = positiveInt(srcMeta.sample_rate);
  if (sr > 0) safeMeta.sample_rate = sr;
  var ch = positiveInt(srcMeta.channels);
  if (ch > 0) safeMeta.channels = ch;
  var chunks = positiveInt(srcMeta.chunks);
  if (chunks > 0) safeMeta.chunks = chunks;
  if (typeof srcMeta.mode === "string" && VALID_MODES[srcMeta.mode]) {
    safeMeta.mode = srcMeta.mode;
  }
  if (srcMeta.duration_factor_used !== undefined && isFinite(Number(srcMeta.duration_factor_used)) && Number(srcMeta.duration_factor_used) > 0) {
    safeMeta.duration_factor_used = Number(srcMeta.duration_factor_used);
  }
  if (typeof srcMeta.slot_locked === "boolean") {
    safeMeta.slot_locked = srcMeta.slot_locked;
  }
  if (srcMeta.seed_used !== undefined && srcMeta.seed_used !== null && isFinite(Number(srcMeta.seed_used)) && Number(srcMeta.seed_used) >= 0) {
    safeMeta.seed_used = Math.trunc(Number(srcMeta.seed_used));
  }

  var result = {
    model: ctx.model,
    audio_format: fmt,
    duration_seconds: durSec
  };
  if (Object.keys(safeMeta).length > 0) result.metadata = safeMeta;

  var rawUsage = (data.usage && typeof data.usage === "object") ? data.usage : {};
  var chars = positiveInt(rawUsage.characters);
  if (!chars && ctx && ctx.request) {
    var reqText = ctx.request.input !== undefined ? ctx.request.input : ctx.request.text;
    if (typeof reqText === "string") chars = reqText.trim().length;
  }
  var usage = { calls: 1 };
  if (durMs > 0) usage.audio_ms = durMs;
  if (chars > 0) usage.characters = chars;

  return {
    status: "completed",
    result: result,
    usage: usage,
    pending_media: [{
      result_key: "audio",
      url: baseURL(ctx) + path + "/content",
      filename_hint: ctx.upstream_task_id + "." + fmt,
      content_type: mime,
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
  var ms = positiveInt(raw.audio_ms) ||
    positiveInt(raw.duration_ms) ||
    positiveInt(meta.duration_ms) ||
    positiveInt(res.duration_ms) ||
    positiveInt(Number(res.duration_seconds || 0) * 1000);
  var chars = positiveInt(raw.characters);
  if (!chars && ctx && ctx.request) {
    var reqText = ctx.request.input !== undefined ? ctx.request.input : ctx.request.text;
    if (typeof reqText === "string") chars = reqText.trim().length;
  }
  var out = { calls: 1 };
  if (ms > 0) out.audio_ms = ms;
  if (chars > 0) out.characters = chars;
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
