function manifest() {
  return {
    id: "fal-video",
    version: "1.1.0",
    modality: "video",
    endpoints: ["/v1/videos"],
    async: true,
    poll_interval_ms: 3000,
    timeout_sec: 900
  };
}

function submit(ctx) {
  var req = ctx.request || {};
  var base = String(ctx.provider.base_url || "").replace(/\/+$/, "");
  var modelPath = String(ctx.upstream_model || "").replace(/^\/+/, "");
  var body = {
    prompt: req.prompt || "",
    duration: req.duration || 5
  };
  ["image_url","start_image_url","end_image_url","video_url","audio_url","negative_prompt","generate_audio","seed"].forEach(function (k) {
    if (req[k] !== undefined) body[k] = req[k];
  });
  if (req.input_reference && !body.image_url) body.image_url = req.input_reference;
  if (req.aspect_ratio) body.aspect_ratio = req.aspect_ratio;
  if (req.resolution) body.resolution = req.resolution;

  var resp = host.http.request({
    method: "POST",
    url: base + "/" + modelPath,
    headers: {
      "Authorization": "Key " + (ctx.provider.api_key || ""),
      "Content-Type": "application/json"
    },
    body: JSON.stringify(body)
  });
  if (resp.status < 200 || resp.status >= 300) {
    return {
      status: "failed",
      error_code: "upstream_http_" + resp.status,
      error_message: "video queue submission failed"
    };
  }
  var parsed = JSON.parse(resp.body || "{}");
  if (!parsed.request_id) {
    return {
      status: "failed",
      error_code: "invalid_upstream_response",
      error_message: "upstream did not return request_id"
    };
  }
  return {
    status: "in_progress",
    upstream_task_id: String(parsed.request_id),
    poll_after_ms: 3000
  };
}

function poll(ctx) {
  var base = String(ctx.provider.base_url || "").replace(/\/+$/, "");
  var modelPath = queueModel(ctx);
  var headers = { "Authorization": "Key " + (ctx.provider.api_key || "") };

  var statusResp = host.http.request({
    method: "GET",
    url: base + "/" + modelPath + "/requests/" + encodeURIComponent(ctx.upstream_task_id) + "/status",
    headers: headers
  });
  if (statusResp.status < 200 || statusResp.status >= 300) {
    return {
      status: "failed",
      error_code: "upstream_poll_" + statusResp.status,
      error_message: "status poll failed"
    };
  }
  var st = JSON.parse(statusResp.body || "{}");
  if (st.status === "IN_QUEUE" || st.status === "IN_PROGRESS") {
    return { status: "in_progress", poll_after_ms: 3000 };
  }
  if (st.status !== "COMPLETED") {
    return {
      status: "failed",
      error_code: "upstream_task_failed",
      error_message: String(st.error || "video generation failed")
    };
  }

  var resResp = host.http.request({
    method: "GET",
    url: base + "/" + modelPath + "/requests/" + encodeURIComponent(ctx.upstream_task_id),
    headers: headers
  });
  if (resResp.status < 200 || resResp.status >= 300) {
    return {
      status: "failed",
      error_code: "upstream_result_" + resResp.status,
      error_message: "failed to retrieve completed video"
    };
  }
  var payload = JSON.parse(resResp.body || "{}");
  var videoUrl = (payload.video && payload.video.url) || "";
  if (!videoUrl) {
    return {
      status: "failed",
      error_code: "missing_media_url",
      error_message: "completed job contained no video output"
    };
  }
  var staged = host.media.stage({
    url: videoUrl,
    content_type: (payload.video && payload.video.content_type) || "video/mp4",
    filename_hint: "output.mp4"
  });
  var duration = Number(payload.duration || (payload.video && payload.video.duration) || 5);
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

function cancel(ctx) {
  var base = String(ctx.provider.base_url || "").replace(/\/+$/, "");
  var modelPath = queueModel(ctx);
  var resp = host.http.request({
    method: "PUT",
    url: base + "/" + modelPath + "/requests/" + encodeURIComponent(ctx.upstream_task_id) + "/cancel",
    headers: { "Authorization": "Key " + (ctx.provider.api_key || "") }
  });
  return {
    cancelled: resp.status >= 200 && resp.status < 300,
    message: resp.status < 300 ? "cancelled upstream" : "cancel rejected"
  };
}

function queueModel(ctx) {
  return String((ctx.route_config || {}).queue_model || ctx.upstream_model || "").replace(/^\/+/, "").split("/").slice(0, 2).join("/");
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
