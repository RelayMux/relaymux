function manifest() {
  return {
    id: "openai-audio",
    version: "1.0.0",
    modality: "audio",
    endpoints: ["/v1/audio/speech", "/v1/audio/transcriptions"],
    async: false,
    poll_interval_ms: 2000,
    timeout_sec: 120
  };
}

function submit(ctx) {
  var req = ctx.request || {};
  var base = String(ctx.provider.base_url || "").replace(/\/+$/, "");
  var endpoint = String(ctx.endpoint || "/v1/audio/speech");

  if (endpoint === "/v1/audio/transcriptions") {
    var trResp = host.http.request({
      method: "POST",
      url: base + "/audio/transcriptions",
      headers: {
        "Authorization": "Bearer " + (ctx.provider.api_key || ""),
        "Content-Type": "application/json"
      },
      body: JSON.stringify({
        model: ctx.upstream_model,
        file_base64: req.file_base64 || "",
        language: req.language || "",
        response_format: "verbose_json"
      })
    });
    if (trResp.status < 200 || trResp.status >= 300) {
      return {
        status: "failed",
        error_code: "upstream_http_" + trResp.status,
        error_message: "audio transcription failed"
      };
    }
    var trParsed = JSON.parse(trResp.body || "{}");
    var dur = Number(trParsed.duration || 1);
    return {
      status: "completed",
      result: {
        model: ctx.model,
        text: String(trParsed.text || ""),
        duration: dur
      },
      usage: {
        seconds: Math.ceil(dur > 0 ? dur : 1)
      }
    };
  }

  var inputText = String(req.input || "");
  var format = String(req.response_format || "mp3");
  var spResp = host.http.request({
    method: "POST",
    url: base + "/audio/speech",
    headers: {
      "Authorization": "Bearer " + (ctx.provider.api_key || ""),
      "Content-Type": "application/json"
    },
    body: JSON.stringify({
      model: ctx.upstream_model,
      input: inputText,
      voice: req.voice || "alloy",
      response_format: format
    })
  });
  if (spResp.status < 200 || spResp.status >= 300) {
    return {
      status: "failed",
      error_code: "upstream_http_" + spResp.status,
      error_message: "audio speech synthesis failed"
    };
  }
  var ct = (spResp.headers && spResp.headers["content-type"]) || "audio/mpeg";
  var b64 = spResp.body_base64 || host.crypto.base64Encode(spResp.body || "");
  var staged = host.media.stage({
    data_base64: b64,
    content_type: ct
  });
  return {
    status: "completed",
    result: {
      model: ctx.model,
      audio: {
        asset_id: staged.asset_id,
        url: staged.url,
        content_type: staged.content_type,
        size_bytes: staged.size_bytes
      }
    },
    usage: {
      characters: inputText.length || 1
    }
  };
}

function poll() {
  return { status: "completed" };
}

function cancel() {
  return { cancelled: true, message: "synchronous audio request requires no upstream cancel" };
}

function normalizeUsage(ctx) {
  var raw = (ctx && ctx.raw_usage) || {};
  if (Number(raw.seconds || 0) > 0) {
    return { seconds: Math.ceil(Number(raw.seconds)) };
  }
  var chars = Number(raw.characters || 0);
  if (!chars && ctx && ctx.request && ctx.request.input) {
    chars = String(ctx.request.input).length;
  }
  return { characters: chars > 0 ? chars : 1 };
}

module.exports = {
  manifest: manifest,
  submit: submit,
  poll: poll,
  cancel: cancel,
  normalizeUsage: normalizeUsage
};
