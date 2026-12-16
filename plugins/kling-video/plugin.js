function manifest() {
  return {
    id: "kling-video",
    version: "1.0.0",
    modality: "video",
    endpoints: ["/v1/videos"],
    async: true,
    poll_interval_ms: 4000,
    timeout_sec: 900
  };
}

function buildAuthToken(apiKey) {
  var keyStr = String(apiKey || "");
  var idx = keyStr.indexOf(":");
  if (idx <= 0) return keyStr;
  var ak = keyStr.slice(0, idx);
  var sk = keyStr.slice(idx + 1);
  var nowSec = Math.floor(Date.now() / 1000);
  return host.crypto.jwtHS256(
    sk,
    { alg: "HS256", typ: "JWT" },
    { iss: ak, exp: nowSec + 1800, nbf: nowSec - 5 }
  );
}

function submit(ctx) {
  var req = ctx.request || {};
  var base = String(ctx.provider.base_url || "").replace(/\/+$/, "");
  var token = buildAuthToken(ctx.provider.api_key);
  var body = {
    model_name: ctx.upstream_model,
    prompt: req.prompt || "",
    duration: String(req.duration || 5),
    aspect_ratio: req.aspect_ratio || "16:9"
  };
  var resp = host.http.request({
    method: "POST",
    url: base + "/v1/videos/text2video",
    headers: {
      "Authorization": "Bearer " + token,
      "Content-Type": "application/json"
    },
    body: JSON.stringify(body)
  });
  if (resp.status < 200 || resp.status >= 300) {
    return {
      status: "failed",
      error_code: "upstream_http_" + resp.status,
      error_message: "video task creation failed"
    };
  }
  var parsed = JSON.parse(resp.body || "{}");
  var taskId = parsed.data && parsed.data.task_id;
  if (!taskId) {
    return {
      status: "failed",
      error_code: "invalid_upstream_response",
      error_message: "missing task_id in upstream response"
    };
  }
  return {
    status: "in_progress",
    upstream_task_id: String(taskId),
    poll_after_ms: 4000
  };
}

function poll(ctx) {
  var base = String(ctx.provider.base_url || "").replace(/\/+$/, "");
  var token = buildAuthToken(ctx.provider.api_key);
  var resp = host.http.request({
    method: "GET",
    url: base + "/v1/videos/text2video/" + ctx.upstream_task_id,
    headers: { "Authorization": "Bearer " + token }
  });
  if (resp.status < 200 || resp.status >= 300) {
    return {
      status: "failed",
      error_code: "upstream_poll_" + resp.status,
      error_message: "video task poll failed"
    };
  }
  var parsed = JSON.parse(resp.body || "{}");
  var data = parsed.data || {};
  var st = data.task_status;
  if (st === "submitted" || st === "processing") {
    return { status: "in_progress", poll_after_ms: 4000 };
  }
  if (st !== "succeed") {
    return {
      status: "failed",
      error_code: "upstream_task_failed",
      error_message: String(data.task_status_msg || "video task failed")
    };
  }
  var videos = (data.task_result && data.task_result.videos) || [];
  if (!videos.length || !videos[0].url) {
    return {
      status: "failed",
      error_code: "missing_media_url",
      error_message: "no video url in completed task"
    };
  }
  var v = videos[0];
  var staged = host.media.stage({
    url: v.url,
    content_type: "video/mp4",
    filename_hint: "kling.mp4"
  });
  var duration = Number(v.duration || 5);
  return {
    status: "completed",
    result: {
      model: ctx.model,
      video: {
        asset_id: staged.asset_id,
        url: staged.url,
        content_type: staged.content_type,
        duration_sec: duration
      }
    },
    usage: {
      seconds: duration
    }
  };
}

function cancel() {
  return { cancelled: true, message: "cancellation recorded locally" };
}

function normalizeUsage(ctx) {
  var raw = (ctx && ctx.raw_usage) || {};
  var secs = Number(raw.seconds || 0);
  if (!secs && ctx && ctx.result && ctx.result.video) {
    secs = Number(ctx.result.video.duration_sec || 0);
  }
  if (!secs && ctx && ctx.request) {
    secs = Number(ctx.request.duration || 5);
  }
  return { seconds: secs > 0 ? Math.ceil(secs) : 5 };
}

module.exports = {
  manifest: manifest,
  submit: submit,
  poll: poll,
  cancel: cancel,
  normalizeUsage: normalizeUsage
};
