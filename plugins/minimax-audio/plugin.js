function manifest() { return {"id":"minimax-audio","version":"1.0.0","modality":"audio","endpoints":["/v1/audio/speech","/v1/audio/music"],"async":false,"poll_interval_ms":3000,"timeout_sec":360,"submit_timeout_sec":240,"long_submit_endpoints":["/v1/audio/music"]}; }

function base(ctx) { return String(ctx.provider.base_url || "").replace(/\/+$/, ""); }
function versioned(ctx, version) {
  var root = base(ctx);
  return root.slice(-version.length) === version ? root : root + version;
}
function fields(source, keys) {
  var out = {};
  keys.forEach(function (key) { if (source[key] !== undefined) out[key] = source[key]; });
  return out;
}
function bad(code) { return {status: "failed", error_code: code}; }
function good(response) { return response.status >= 200 && response.status < 300; }
function call(method, url, headers, data, precise) {
  return host.http.request({method: method, url: url, headers: headers, preserve_json_numbers: !!precise,
    content_type: data === undefined ? "" : "application/json", body: data === undefined ? "" : JSON.stringify(data)});
}
function unpack(response) { return good(response) ? JSON.parse(response.body || "{}") : null; }
function bearer(ctx) { return {Authorization: "Bearer " + ctx.provider.api_key}; }
function pending(url, type, key, array, meta, mode) {
  return {url: url, content_type: type, result_key: key, array_mode: !!array, metadata: meta || {}, auth_mode: mode || ""};
}
function result(ctx, media, usage, extra) {
  if (!media.length) return bad("missing_media");
  var out = extra || {};
  out.model = ctx.model;
  return {status: "completed", result: out, pending_media: media, usage: usage};
}

function mini(ctx,method,path,body) {
  var payload=unpack(call(method,versioned(ctx,"/v1")+path,bearer(ctx),body));
  return payload && payload.base_resp && payload.base_resp.status_code === 0 ? payload : null;
}

function submit(ctx) {
  var req=ctx.request || {}, music=ctx.endpoint==="/v1/audio/music";
  var format=(music && req.audio_format) || req.response_format || "mp3", types={mp3:"audio/mpeg",wav:"audio/wav",pcm:"audio/pcm",flac:"audio/flac"};
  if (!types[format] || (!music && (!req.input || !req.voice))) return bad("invalid_audio_request");
  var body=music ? fields(req,["prompt","lyrics","is_instrumental","lyrics_optimizer","audio_url","audio_base64","cover_feature_id"]) :
    {text:req.input,stream:false,voice_setting:{voice_id:req.voice,speed:req.speed || 1}};
  if (music) {
    var hasInst = req.instrumental !== undefined && req.instrumental !== null;
    var hasAlias = req.is_instrumental !== undefined && req.is_instrumental !== null;
    if (hasInst && hasAlias && Boolean(req.instrumental) !== Boolean(req.is_instrumental)) {
      return bad("invalid_audio_request");
    }
    if (!hasAlias && hasInst) {
      body.is_instrumental = Boolean(req.instrumental);
    }
  }
  body.model=ctx.upstream_model;
  body.audio_setting={format:format};
  body.output_format=music ? "url" : "hex";
  var payload=mini(ctx,"POST",music ? "/music_generation" : "/t2a_v2",body);
  var audio=payload && payload.data && payload.data.audio;
  if (!audio) return bad("upstream_audio_failed");
  var info=payload.extra_info || {}, ms=Number(info.audio_length || (payload.data || {}).audio_length || 0);
  if (music) {
    return /^https?:\/\//.test(audio) ?
      result(ctx,[pending(audio,types[format],"audio")],ms>0 ? {audio_ms:ms} : {calls:1}) : bad("upstream_music_failed");
  }
  if (!/^[0-9a-f]+$/i.test(audio) || audio.length%2) return bad("upstream_audio_failed");
  var out=host.media.stage({data_hex:audio,content_type:types[format]});
  return {status:"completed",result:{model:ctx.model,audio:out},usage:{characters:Number(info.usage_characters || req.input.length)}};
}

module.exports = {manifest: manifest, submit: submit, poll: function () { return {status: 'failed'}; }, cancel: function () { return {cancelled: false}; }, normalizeUsage: function (ctx) { return ctx.raw_usage || {}; }};
