function manifest() {
  return {
    id: "ace-step-music",
    version: "1.0.0",
    modality: "audio",
    endpoints: ["/v1/audio/music"],
    async: true,
    poll_interval_ms: 3000,
    // First request after deploy may include GPU snapshot creation on a cold container.
    timeout_sec: 600
  };
}

function positiveInt(v) {
  var n = Number(v);
  return isFinite(n) && n > 0 ? Math.round(n) : 0;
}

function resolveInstrumental(req) {
  var hasCanonical = req.instrumental !== undefined && req.instrumental !== null;
  var hasAlias = req.is_instrumental !== undefined && req.is_instrumental !== null;
  if (hasCanonical && hasAlias && Boolean(req.instrumental) !== Boolean(req.is_instrumental)) {
    return null;
  }
  if (hasCanonical) return Boolean(req.instrumental);
  if (hasAlias) return Boolean(req.is_instrumental);
  return false;
}

function submit(ctx) {
  var req = ctx.request || {};
  var base = String(ctx.provider.base_url || "").replace(/\/+$/, "");
  var instrumental = resolveInstrumental(req);
  if (instrumental === null) {
    return {
      status: "failed",
      error_code: "invalid_audio_request",
      error_message: "conflicting instrumental and is_instrumental parameters"
    };
  }
  var rawDuration = req.duration !== undefined && req.duration !== null ? req.duration :
    (req.duration_seconds !== undefined && req.duration_seconds !== null ? req.duration_seconds : req.seconds);
  var body = {
    prompt: String(req.prompt || ""),
    lyrics: String(req.lyrics || ""),
    instrumental: instrumental,
    duration: Number(rawDuration || 30),
    audio_format: String(req.audio_format || req.response_format || "mp3")
  };
  if (req.bpm !== undefined && req.bpm !== null) body.bpm = Number(req.bpm);
  if (req.key_scale) body.key_scale = String(req.key_scale);
  if (req.vocal_language) body.vocal_language = String(req.vocal_language);
  if (req.seed !== undefined && req.seed !== null) body.seed = Number(req.seed);

  var resp = host.http.request({
    method: "POST",
    url: base + "/v1/audio/music",
    headers: {
      "Authorization": "Bearer " + (ctx.provider.api_key || ""),
      "Content-Type": "application/json"
    },
    body: JSON.stringify(body)
  });
  if (resp.status !== 202 && (resp.status < 200 || resp.status >= 300)) {
    return {
      status: "failed",
      error_code: "upstream_http_" + resp.status,
      error_message: "music generation submission failed"
    };
  }
  var parsed = JSON.parse(resp.body || "{}");
  if (!parsed.id) {
    return {
      status: "failed",
      error_code: "invalid_upstream_response",
      error_message: "upstream did not return music job id"
    };
  }
  return {
    status: "in_progress",
    upstream_task_id: String(parsed.id),
    poll_after_ms: 3000
  };
}

function poll(ctx) {
  var base = String(ctx.provider.base_url || "").replace(/\/+$/, "");
  var jobId = String(ctx.upstream_task_id || "");
  var resp = host.http.request({
    method: "GET",
    url: base + "/v1/audio/music/" + jobId,
    headers: {
      "Authorization": "Bearer " + (ctx.provider.api_key || "")
    }
  });
  if (resp.status < 200 || resp.status >= 300) {
    return {
      status: "failed",
      error_code: "upstream_poll_" + resp.status,
      error_message: "music job poll failed"
    };
  }
  var data = JSON.parse(resp.body || "{}");
  var st = String(data.status || "").toLowerCase();
  if (st === "queued" || st === "running" || st === "in_progress") {
    return { status: "in_progress", poll_after_ms: 3000 };
  }
  if (st !== "completed") {
    var errMsg = (data.error && data.error.message) || "music generation failed";
    return {
      status: "failed",
      error_code: "upstream_task_failed",
      error_message: String(errMsg)
    };
  }

  var fmt = String(data.audio_format || "mp3").toLowerCase();
  var mime = String(data.mime_type || (fmt === "wav" ? "audio/wav" : fmt === "flac" ? "audio/flac" : "audio/mpeg"));
  var duration = Number(data.duration_seconds || 0);
  var durMs = positiveInt(data.duration_ms) || positiveInt(duration * 1000);
  if (duration <= 0 && durMs > 0) duration = Math.round(durMs) / 1000;
  if (duration <= 0) duration = Number((ctx.request && ctx.request.duration) || 30);
  if (durMs <= 0 && duration > 0) durMs = positiveInt(duration * 1000);
  var resultObj = {
    model: ctx.model,
    audio_format: fmt,
    duration_seconds: duration
  };
  if (durMs > 0) resultObj.duration_ms = durMs;
  if (data.observation && typeof data.observation === "object") {
    resultObj.observation = {
      gpu_elapsed_sec: Number(data.observation.gpu_elapsed_sec || 0)
    };
  } else if (data.usage && typeof data.usage === "object") {
    resultObj.observation = {
      gpu_elapsed_sec: Number(data.usage.gpu_seconds || data.usage.total_seconds || data.usage.elapsed_seconds || 0)
    };
  }

  var usage = { calls: 1 };
  if (durMs > 0) usage.audio_ms = durMs;

  // Defer large protected audio streaming to Go (outside the 5s Goja hook interrupt window).
  return {
    status: "completed",
    result: resultObj,
    pending_media: [
      {
        result_key: "audio",
        url: base + "/v1/audio/music/" + jobId + "/content",
        content_type: mime,
        filename_hint: jobId + "." + fmt,
        auth_mode: "provider_bearer"
      }
    ],
    usage: usage
  };
}

function cancel(ctx) {
  var base = String(ctx.provider.base_url || "").replace(/\/+$/, "");
  var jobId = String(ctx.upstream_task_id || "");
  var resp = host.http.request({
    method: "POST",
    url: base + "/v1/audio/music/" + jobId + "/cancel",
    headers: {
      "Authorization": "Bearer " + (ctx.provider.api_key || "")
    }
  });
  return {
    cancelled: resp.status >= 200 && resp.status < 400,
    message: resp.status < 400 ? "cancel requested (applies to queued jobs only)" : "cancel rejected"
  };
}

function normalizeUsage(ctx) {
  var raw = (ctx && ctx.raw_usage) || {};
  var res = (ctx && ctx.result) || {};
  var req = (ctx && ctx.request) || {};
  var ms = positiveInt(raw.audio_ms) ||
    positiveInt(raw.duration_ms) ||
    positiveInt(res.duration_ms) ||
    positiveInt(Number(res.duration_seconds || 0) * 1000) ||
    positiveInt(Number(req.duration || req.duration_seconds || req.seconds || 0) * 1000);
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
