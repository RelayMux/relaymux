var ENDPOINT = "/v1/audio/music/transcriptions";
var VALID_FORMATS = {
  beats: true,
  melody: true,
  chords: true,
  key: true,
  structure: true,
  abc: true,
  midi: true,
  events: true
};
var VALID_STATUS = { ready: true, empty: true, failed: true };
var OUTPUT_ORDER = ["analysis", "abc", "midi", "events"];
var OUTPUT_META = {
  analysis: { mime: "application/json", ext: ".json" },
  abc: { mime: "text/plain; charset=utf-8", ext: ".abc" },
  midi: { mime: "audio/midi", ext: ".mid" },
  events: { mime: "application/json", ext: ".json" }
};
var SAFE_ERROR_CODES = {
  audio_decode_failed: "Audio could not be decoded",
  duration_out_of_range: "Audio duration is outside the supported range",
  unsupported_audio_format: "Unsupported audio format",
  unsupported_output_format: "Unsupported output format",
  asset_not_found: "Referenced audio asset is no longer available",
  invalid_request: "Invalid music transcription request",
  abc_export_failed: "ABC notation export failed",
  midi_export_failed: "MIDI export failed",
  events_export_failed: "Events export failed",
  analysis_export_failed: "Analysis export failed",
  transcription_failed: "Music transcription failed",
  task_timeout: "Music transcription timed out"
};

function manifest() {
  return {
    id: "managed-transcription",
    version: "1.0.0",
    modality: "audio",
    endpoints: [ENDPOINT],
    async: true,
    long_submit: true,
    submit_timeout_sec: 120,
    poll_interval_ms: 2000,
    timeout_sec: 480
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

function safeFailure(code, fallbackMsg) {
  var cleanCode = typeof code === "string" && SAFE_ERROR_CODES[code] ? code : "transcription_failed";
  var msg = SAFE_ERROR_CODES[cleanCode] || fallbackMsg || "Music transcription failed";
  return { status: "failed", error_code: cleanCode, error_message: msg };
}

function parseJSONSafe(raw) {
  if (typeof raw !== "string" || !raw) return null;
  try {
    return JSON.parse(raw);
  } catch (e) {
    return null;
  }
}

function extractWorkerErrorCode(data) {
  if (!data || typeof data !== "object") return "";
  if (data.error && typeof data.error === "object" && typeof data.error.code === "string") {
    return data.error.code;
  }
  if (typeof data.error_code === "string") return data.error_code;
  if (data.detail && typeof data.detail === "object" && typeof data.detail.code === "string") {
    return data.detail.code;
  }
  return "";
}

function sanitizeRevision(raw) {
  if (typeof raw !== "string") return "";
  var s = raw.trim();
  if (!s || s.length > 128) return "";
  if (/https?:\/\/|\/models\/|\/tmp\/|\s{2,}|[\r\n]/i.test(s)) return "";
  if (!/^[A-Za-z0-9._:@/+ -]+$/.test(s)) return "";
  return s;
}

function sanitizeFormatErrorMessage(code, rawMsg) {
  var fallback = SAFE_ERROR_CODES[code] || "Output format export failed";
  if (typeof rawMsg !== "string") return fallback;
  var clean = rawMsg.replace(/https?:\/\/\S+/gi, "").replace(/\/(?:models|tmp|opt|root)\/\S+/gi, "").trim();
  if (!clean) return fallback;
  return clean.slice(0, 200);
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

function submit(ctx) {
  if (ctx.endpoint !== ENDPOINT ||
      (ctx.route_config && ctx.route_config.endpoint && ctx.route_config.endpoint !== ctx.endpoint)) {
    return safeFailure("invalid_request");
  }
  var req = (ctx && ctx.request) || {};
  var outFormats = Array.isArray(req.output_formats) ? req.output_formats : [];
  var payload = {
    model: ctx.upstream_model,
    output_formats: outFormats
  };
  var resp = request(ctx, "POST", ENDPOINT, payload);
  var data = parseJSONSafe(resp.body);
  if (resp.status !== 202) {
    var code = extractWorkerErrorCode(data);
    if (code && SAFE_ERROR_CODES[code]) return safeFailure(code);
    return {
      status: "failed",
      error_code: "submission_http_" + resp.status,
      error_message: "Music transcription submission failed"
    };
  }
  if (!data || typeof data.id !== "string") {
    return safeFailure("transcription_failed");
  }
  jobPath(data.id);
  return { status: "in_progress", upstream_task_id: data.id, poll_after_ms: 2000 };
}

function collectOutputKinds(rawOutputs) {
  var present = {};
  if (Array.isArray(rawOutputs)) {
    for (var i = 0; i < rawOutputs.length; i++) {
      var item = rawOutputs[i];
      var kind = typeof item === "string" ? item : (item && typeof item === "object" ? item.type : "");
      if (typeof kind === "string" && OUTPUT_META[kind]) {
        present[kind] = true;
      }
    }
  }
  var ordered = [];
  for (var j = 0; j < OUTPUT_ORDER.length; j++) {
    if (present[OUTPUT_ORDER[j]]) ordered.push(OUTPUT_ORDER[j]);
  }
  return ordered;
}

function poll(ctx) {
  var path = jobPath(ctx.upstream_task_id);
  var resp = request(ctx, "GET", path);
  if (resp.status >= 500 || resp.status === 429) {
    throw new Error("Transient transcription poll status " + resp.status);
  }
  if (resp.status !== 200) {
    return {
      status: "failed",
      error_code: "poll_http_" + resp.status,
      error_message: "Music transcription status check failed"
    };
  }
  var data = parseJSONSafe(resp.body);
  if (!data || typeof data !== "object") {
    return safeFailure("transcription_failed");
  }
  if (data.status === "queued" || data.status === "running" || data.status === "in_progress" || data.status === "submitting") {
    return { status: "in_progress", poll_after_ms: 2000 };
  }
  if (data.status !== "completed") {
    return safeFailure(extractWorkerErrorCode(data));
  }

  var srcMeta = (data.metadata && typeof data.metadata === "object") ? data.metadata : {};
  var durMs = positiveInt(srcMeta.duration_ms) || positiveInt(data.duration_ms);
  if (durMs <= 0) {
    return safeFailure("audio_decode_failed");
  }

  var rawStatus = (srcMeta.format_status && typeof srcMeta.format_status === "object")
    ? srcMeta.format_status
    : ((data.format_status && typeof data.format_status === "object") ? data.format_status : {});
  var rawErrors = (srcMeta.format_errors && typeof srcMeta.format_errors === "object")
    ? srcMeta.format_errors
    : ((data.format_errors && typeof data.format_errors === "object") ? data.format_errors : {});

  var formatStatus = {};
  var formatErrors = {};
  var hasFailure = false;
  var firstFailCode = "";
  var keys = Object.keys(rawStatus);
  for (var i = 0; i < keys.length; i++) {
    var k = keys[i];
    if (!VALID_FORMATS[k]) continue;
    var st = rawStatus[k];
    if (!VALID_STATUS[st]) continue;
    formatStatus[k] = st;
    if (st === "failed") {
      hasFailure = true;
      var errObj = rawErrors[k];
      var errCode = (errObj && typeof errObj === "object" && typeof errObj.code === "string" && SAFE_ERROR_CODES[errObj.code])
        ? errObj.code
        : (k === "abc" ? "abc_export_failed" : k === "midi" ? "midi_export_failed" : k === "events" ? "events_export_failed" : "analysis_export_failed");
      if (!firstFailCode) firstFailCode = errCode;
      formatErrors[k] = {
        code: errCode,
        message: sanitizeFormatErrorMessage(errCode, errObj && errObj.message)
      };
    }
  }

  var kinds = collectOutputKinds(data.outputs);
  if (kinds.length === 0) {
    return safeFailure(firstFailCode || "transcription_failed");
  }

  var pending = [];
  var base = baseURL(ctx);
  for (var m = 0; m < kinds.length; m++) {
    var kind = kinds[m];
    var spec = OUTPUT_META[kind];
    pending.push({
      result_key: "outputs",
      array_mode: true,
      url: base + path + "/outputs/" + kind,
      filename_hint: ctx.upstream_task_id + "-" + kind + spec.ext,
      content_type: spec.mime,
      auth_mode: "provider_bearer",
      metadata: { type: kind }
    });
  }

  var safeMeta = {
    duration_ms: durMs,
    format_status: formatStatus,
    partial: hasFailure
  };
  var rev = sanitizeRevision(srcMeta.model_revision || data.model_revision || "");
  if (rev) safeMeta.model_revision = rev;
  if (hasFailure && Object.keys(formatErrors).length > 0) {
    safeMeta.format_errors = formatErrors;
  }

  return {
    status: "completed",
    result: {
      model: ctx.model,
      metadata: safeMeta
    },
    usage: { calls: 1, audio_ms: durMs },
    pending_media: pending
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
    positiveInt(res.duration_ms);
  var out = { calls: 1 };
  if (ms > 0) out.audio_ms = ms;
  return out;
}

module.exports = {
  manifest: manifest,
  submit: submit,
  poll: poll,
  cancel: cancel,
  normalizeUsage: normalizeUsage
};
