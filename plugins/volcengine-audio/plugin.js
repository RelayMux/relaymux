function manifest() {
  return {id: "volcengine-audio", version: "1.0.0", modality: "audio",
    endpoints: ["/v1/audio/generations"], async: true, long_submit: true,
    submit_timeout_sec: 240, timeout_sec: 360};
}

function submit(ctx) {
  var req = ctx.request || {};
  if (!Array.isArray(req.content) || !req.content.length) return fail("invalid_audio_request");
  var body = {model: ctx.upstream_model, content: req.content};
  ["output_format", "audio_config", "dubbing_config", "include", "watermark"].forEach(function (key) {
    if (req[key] !== undefined) body[key] = req[key];
  });
  var base = String(ctx.provider.base_url).replace(/\/+$/, "");
  if (!/\/api\/v3$/.test(base)) base += "/api/v3";
  var resp = host.http.request({method: "POST", url: base + "/contents/generations",
    headers: {Authorization: "Bearer " + ctx.provider.api_key},
    content_type: "application/json", timeout_ms: 240000, body: JSON.stringify(body)});
  if (resp.status < 200 || resp.status >= 300) return fail("audio_upstream_http");
  var wire = JSON.parse(resp.body || "{}");
  if (wire.error) return fail("audio_upstream_error");
  var source = wire.content || wire;
  var result = {model: ctx.model, content: {}};
  ["created", "output_format", "audio_config", "dubbing_config"].forEach(function (key) {
    if (wire[key] !== undefined) result[key] = wire[key];
  });
  var pending = [];
  var groups = ["audios", "videos", "subtitles", "subtitles_source"];
  for (var i = 0; i < groups.length; i++) {
    var group = groups[i];
    var rows = source[group];
    if (!rows) continue;
    if (!Array.isArray(rows)) return fail("audio_upstream_media");
    if (!rows.length) result.content[group] = [];
    for (var j = 0; j < rows.length; j++) {
      var row = rows[j];
      if (!row || typeof row.url !== "string" || !row.url) return fail("audio_upstream_media");
      var metadata = {};
      Object.keys(row).forEach(function (key) {
        if (key !== "url" && key !== "id") metadata[key] = row[key];
      });
      var audioTypes = {wav: "audio/wav", mp3: "audio/mpeg", pcm: "audio/pcm", ogg_opus: "audio/ogg"};
      var contentType = group === "audios" ? audioTypes[wire.output_format || req.output_format || "wav"] : "";
      pending.push({result_key: "content." + group, array_mode: true, url: row.url,
        content_type: contentType || "", metadata: metadata});
    }
  }
  if (typeof source.video_url === "string" && source.video_url) {
    pending.push({result_key: "content.video_url", url_only: true, url: source.video_url});
  }
  if (!pending.length) return fail("audio_upstream_empty");
  var usage = wire.usage || {};
  var ms = usage.final_duration_ms != null ? usage.final_duration_ms : usage.duration_ms;
  if (!Number.isSafeInteger(ms) || ms < 0) return fail("audio_upstream_usage");
  result.usage = {};
  ["duration_ms", "final_duration_ms"].forEach(function (key) {
    if (Number.isSafeInteger(usage[key]) && usage[key] >= 0) result.usage[key] = usage[key];
  });
  return {status: "completed", result: result, pending_media: pending, usage: {audio_ms: ms}};
}

function fail(code) { return {status: "failed", error_code: code}; }
function poll() { return fail("unsupported_poll"); }
function cancel() { return {cancelled: false}; }
function normalizeUsage(ctx) { return {audio_ms: ctx.raw_usage.audio_ms}; }

module.exports = {manifest: manifest, submit: submit, poll: poll, cancel: cancel, normalizeUsage: normalizeUsage};
