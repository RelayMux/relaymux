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
  if (!/\/(?:v\d+|v\d+\/openai)$/.test(base)) base += "/v1";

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

  if (endpoint !== "/v1/audio/speech") return {status: "failed", error_code: "unsupported_endpoint"};
  var inputText = String(req.input || "");
  var format = String(req.response_format || "mp3");
  var audioTypes = {mp3: "audio/mpeg", opus: "audio/ogg", aac: "audio/aac",
    flac: "audio/flac", wav: "audio/wav", pcm: "audio/pcm"};
  if (!inputText || !audioTypes[format] || (req.stream_format && req.stream_format !== "audio")) {
    return {status: "failed", error_code: "invalid_speech_request"};
  }
  var body = {model: ctx.upstream_model, input: inputText, voice: req.voice || "alloy", response_format: format};
  ["speed", "instructions", "stream_format"].forEach(function (key) {
    if (req[key] !== undefined) body[key] = req[key];
  });
  var staged = host.media.stage({
    url: base + "/audio/speech",
    post_json: JSON.stringify(body),
    auth_mode: ctx.provider.api_key ? "provider_bearer" : "none",
    content_type: audioTypes[format]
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
