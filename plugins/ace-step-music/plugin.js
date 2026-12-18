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

function submit(ctx) {
  var req = ctx.request || {};
  var base = String(ctx.provider.base_url || "").replace(/\/+$/, "");
  var body = {
    prompt: String(req.prompt || ""),
    lyrics: String(req.lyrics || ""),
    instrumental: Boolean(req.instrumental),
    duration: Number(req.duration || 30),
    audio_format: String(req.audio_format || "mp3")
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
  var duration = Number(data.duration_seconds || 30);
  var resultObj = {
    model: ctx.model,
    audio_format: fmt,
    duration_seconds: duration
  };
  if (data.observation && typeof data.observation === "object") {
    resultObj.observation = {
      gpu_elapsed_sec: Number(data.observation.gpu_elapsed_sec || 0)
    };
  } else if (data.usage && typeof data.usage === "object") {
    resultObj.observation = {
      gpu_elapsed_sec: Number(data.usage.gpu_seconds || data.usage.total_seconds || data.usage.elapsed_seconds || 0)
    };
  }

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
    usage: {
      calls: 1
    }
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

function normalizeUsage() {
  // M8 V1 uses fixed per-call retail pricing; worker GPU elapsed seconds are observation only.
  return { calls: 1 };
}

module.exports = {
  manifest: manifest,
  submit: submit,
  poll: poll,
  cancel: cancel,
  normalizeUsage: normalizeUsage
};
