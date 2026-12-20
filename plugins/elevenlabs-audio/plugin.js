function manifest() { return {"id":"elevenlabs-audio","version":"1.0.0","modality":"audio","endpoints":["/v1/audio/speech","/v1/audio/transcriptions","/v1/audio/generations"],"async":false,"poll_interval_ms":3000,"timeout_sec":120}; }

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
function result(ctx, media, usage, extra) {
  if (!media.length) return bad("missing_media");
  var out = extra || {};
  out.model = ctx.model;
  return {status: "completed", result: out, pending_media: media, usage: usage};
}

function normalizeSpeech(req, route) {
  var aliases=route.voices || {};
  var name=String(req.voice || "default");
  var preset=Object.prototype.hasOwnProperty.call(aliases,name) && aliases[name];
  if (preset) return preset;
  if (name==="default" || name==="alloy") return route.default_voice_id || "21m00Tcm4TlvDq8ikWAM";
  return route.allow_voice_cloning===true ? name : "";
}
function media(ctx,path,body,type,usage) {
  var output=host.media.stage({url:versioned(ctx,"/v1")+path,auth_mode:"xi-api-key",post_json:JSON.stringify(body),content_type:type});
  return {status:"completed",result:{model:ctx.model,audio:output},usage:usage};
}
function upload(ctx,path,form) {
  return unpack(host.http.request({method:"POST",url:versioned(ctx,"/v1")+path,multipart:form,
    headers:{"xi-api-key":ctx.provider.api_key}}));
}
function audioFile(req) {
  var files=(req._multipart || {}).files || [];
  if (!files.length && req.file_base64) files=[{field_name:"file",filename:req.filename || "audio.wav",content_type:req.content_type || "audio/wav",data_base64:req.file_base64}];
  return files;
}
function submit(ctx) {
  var req=ctx.request || {}, route=ctx.route_config || {};
  if (ctx.endpoint==="/v1/audio/speech") {
    var voice=normalizeSpeech(req,route);
    if (!voice || req.voice_cloning===true && route.allow_voice_cloning!==true) return bad("voice_cloning_not_allowed");
    var format=req.response_format || "mp3";
    var formats={mp3:["mp3_44100_128","audio/mpeg"],pcm:["pcm_24000","audio/pcm"],opus:["opus_48000_64","audio/ogg"]};
    if (!req.input || !formats[format]) return bad("invalid_speech_request");
    var body={text:req.input,model_id:ctx.upstream_model};
    if (req.speed) body.voice_settings={speed:req.speed};
    return media(ctx,"/text-to-speech/"+encodeURIComponent(voice)+"?output_format="+formats[format][0],body,formats[format][1],{characters:req.input.length});
  }
  if (ctx.endpoint==="/v1/audio/transcriptions") {
    var form={fields:{model_id:[ctx.upstream_model]},files:audioFile(req)};
    if (!form.files.length) return bad("missing_audio_file");
    if (req.language) form.fields.language_code=[req.language];
    ["tag_audio_events","diarize","timestamps_granularity"].forEach(function (key) {
      if (req[key]!==undefined) form.fields[key]=[String(req[key])];
    });
    var data=upload(ctx,"/speech-to-text",form);
    if (!data || typeof data.text!=="string") return bad("upstream_transcription_failed");
    var words=(data.words || []).filter(function (w) {return w.type==="word";});
    var ms=words.reduce(function (end,w) {return Math.max(end,Math.round(Number(w.end || 0)*1000));},0);
    var result={text:data.text,language:data.language_code,words:words.map(function(w) {return {word:w.text,start:w.start,end:w.end};})};
    if (ms>0) result.duration=ms/1000;
    return {status:"completed",result:result,usage:ms>0 ? {audio_ms:ms} : {calls:1}};
  }
  if (req.task_type==="voice_cloning") {
    if (route.allow_voice_cloning!==true) return bad("voice_cloning_not_allowed");
    var samples=audioFile(req).map(function (part) {
      return {field_name:"files",filename:part.filename,content_type:part.content_type,data_base64:part.data_base64};
    });
    if (!req.name || !samples.length) return bad("invalid_voice_sample");
    var cloned=upload(ctx,"/voices/add",{fields:{name:[req.name]},files:samples});
    return cloned && cloned.voice_id ? {status:"completed",result:{voice_id:cloned.voice_id},usage:{calls:1}} : bad("voice_cloning_failed");
  }
  if (!req.input && !req.prompt && !req.text) return bad("invalid_sound_request");
  var effects={text:req.input || req.prompt || req.text,model_id:ctx.upstream_model};
  if (req.duration_seconds) effects.duration_seconds=req.duration_seconds;
  if (req.prompt_influence!==undefined) effects.prompt_influence=req.prompt_influence;
  return media(ctx,"/sound-generation",effects,"audio/mpeg",
    req.duration_seconds>0 ? {audio_ms:Math.round(req.duration_seconds*1000)} : {calls:1});
}

module.exports = {manifest: manifest, submit: submit, poll: function () { return {status: 'failed'}; }, cancel: function () { return {cancelled: false}; }, normalizeUsage: function (ctx) { return ctx.raw_usage || {}; }};
