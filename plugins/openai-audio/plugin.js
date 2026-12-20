function manifest() {
  return {
    id: "openai-audio",
    version: "1.1.0",
    modality: "audio",
    endpoints: ["/v1/audio/speech", "/v1/audio/transcriptions", "/v1/audio/translations"],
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

  if (endpoint === "/v1/audio/transcriptions" || endpoint === "/v1/audio/translations") {
    var format = req.response_format || "json";
    var form = req._multipart || {fields: {}, files: []};
    if (!form.files.length && req.file_base64) form.files.push({
      field_name: "file", filename: req.filename || "audio.wav", content_type: req.content_type || "audio/wav",
      data_base64: req.file_base64
    });
    if (!form.files.length) return {status: "failed", error_code: "missing_audio_file"};
    form.fields.model = [ctx.upstream_model];
    form.fields.response_format = [format];
    ["language", "prompt", "temperature", "timestamp_granularities[]"].forEach(function (key) {
      if (req[key] !== undefined && !form.fields[key]) {
        form.fields[key] = Array.isArray(req[key]) ? req[key].map(String) : [String(req[key])];
      }
    });
    delete form.fields.async;
    if (endpoint === "/v1/audio/translations") delete form.fields.language;
    var reply = host.http.request({
      method: "POST", url: base + endpoint.slice(3),
      headers: {"Authorization": "Bearer " + (ctx.provider.api_key || "")}, multipart: form
    });
    if (reply.status < 200 || reply.status >= 300) return {status: "failed", error_code: "upstream_audio_error"};
    var contentType = (reply.headers || {})["content-type"] || "";
    var parsed = format === "text" && !/^application\/json/i.test(contentType) ? {text: reply.body} : JSON.parse(reply.body || "{}");
    if (typeof parsed.text !== "string") return {status: "failed", error_code: "invalid_upstream_transcript"};
    var result = {text: parsed.text};
    ["task", "language", "duration", "segments", "words"].forEach(function (key) {
      if (parsed[key] !== undefined) result[key] = parsed[key];
    });
    var duration = Number(parsed.duration || 0);
    return {status: "completed", result: result, usage: duration > 0 ? {audio_ms: Math.round(duration * 1000)} : {calls: 1}};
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
  if (raw.audio_ms > 0) return {audio_ms: raw.audio_ms};
  if (raw.calls) return {calls: 1};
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
