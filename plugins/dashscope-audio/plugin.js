function manifest() { return {"id":"dashscope-audio","version":"1.0.0","modality":"audio","endpoints":["/v1/audio/speech","/v1/audio/transcriptions"],"async":false,"poll_interval_ms":3000,"timeout_sec":120}; }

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
function working(id) { return {status: "in_progress", upstream_task_id: String(id)}; }
function waiting() { return {status: "in_progress"}; }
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

function endpoint(ctx) { return versioned(ctx, "/api/v1"); }
function dash(ctx,method,path,body,async,temporary) {
  var headers=bearer(ctx);
  if (async) headers["X-DashScope-Async"]="enable";
  if (temporary) headers["X-DashScope-OssResourceResolve"]="enable";
  var data=unpack(call(method,endpoint(ctx)+path,headers,body));
  return data && !data.code ? data : null;
}
function task(ctx,suffix) { return "/tasks/"+encodeURIComponent(ctx.upstream_task_id)+(suffix || ""); }
function cancel(ctx) { return {cancelled: !!dash(ctx,"POST",task(ctx,"/cancel"))}; }

function uploadRecording(ctx,req) {
  var uploads=(req._multipart || {}).files || [];
  var file=uploads.filter(function (part) {return part.field_name==="file";})[0];
  if (!file && req.file_base64) file={field_name:"file",filename:req.filename || "audio.wav",
    content_type:req.content_type || "audio/wav",data_base64:req.file_base64};
  if (!file) return "";
  var reply=dash(ctx,"GET","/uploads?action=getPolicy&model="+encodeURIComponent(ctx.upstream_model));
  var data=reply && reply.data;
  var allowed=data && /^https:\/\/[a-z0-9-]+\.oss-[a-z0-9-]+\.aliyuncs\.com\/?$/i.test(data.upload_host || "");
  // Operators may pin their workspace's upload origin in the route configuration.
  if (!allowed && data && (ctx.route_config || {}).oss_upload_origin===data.upload_host) allowed=true;
  if (!allowed || !data.policy || !data.signature || !data.upload_dir) return "";
  var objectKey=data.upload_dir+"/"+file.filename;
  var response=host.http.request({method:"POST",url:data.upload_host,multipart:{fields:{
    OSSAccessKeyId:[data.oss_access_key_id],Signature:[data.signature],policy:[data.policy],
    "x-oss-object-acl":[data.x_oss_object_acl],"x-oss-forbid-overwrite":[data.x_oss_forbid_overwrite],
    key:[objectKey],success_action_status:["200"]
  },files:[file]}});
  return good(response) ? "oss://"+objectKey : "";
}
function submit(ctx) {
  var req=ctx.request || {};
  if (ctx.endpoint==="/v1/audio/transcriptions") {
    var url=req.file_url, temporary=false;
    if (!url) {url=uploadRecording(ctx,req);temporary=true;}
    if (!url || (!temporary && !/^https?:\/\//.test(url))) return bad("asr_requires_audio");
    var asr=dash(ctx,"POST","/services/audio/asr/transcription",
      {model:ctx.upstream_model,input:{file_urls:[url]},parameters:fields(req,["language_hints","channel_id","diarization_enabled"])},true,temporary);
    return asr && asr.output && asr.output.task_id ? working(asr.output.task_id) : bad("upstream_submit");
  }
  if (!req.input || !req.voice) return bad("invalid_speech_request");
  var cosy=/^cosyvoice/i.test(ctx.upstream_model);
  var format=req.response_format || (cosy ? "mp3" : "wav");
  var kinds={mp3:"audio/mpeg",wav:"audio/wav",pcm:"audio/pcm",opus:"audio/ogg"};
  if (!kinds[format] || (!cosy && format!=="wav")) return bad("unsupported_audio_format");
  var input={text:req.input,voice:req.voice};
  if (cosy) {input.format=format; if (req.speed) input.rate=req.speed;}
  else if (req.language_type) input.language_type=req.language_type;
  var data=dash(ctx,"POST",cosy ? "/services/audio/tts/SpeechSynthesizer" : "/services/aigc/multimodal-generation/generation",{model:ctx.upstream_model,input:input});
  var audio=data && data.output && data.output.audio;
  if (!audio || !audio.url) return bad("upstream_speech_failed");
  return result(ctx,[pending(audio.url,kinds[format],"audio")],{characters:Number((data.usage || {}).characters || req.input.length)});
}
function poll(ctx) {
  var data=dash(ctx,"GET",task(ctx));
  if (!data || !data.output) return bad("upstream_poll");
  var out=data.output;
  if (out.task_status==="PENDING" || out.task_status==="RUNNING") return waiting();
  var item=(out.results || [])[0];
  if (out.task_status!=="SUCCEEDED" || !item || !item.transcription_url) return bad("upstream_transcription_failed");
  var detail=unpack(call("GET",item.transcription_url,{}));
  var transcripts=detail && detail.transcripts;
  if (!transcripts || !transcripts.length) return bad("missing_transcript");
  var ms=Number((data.usage || {}).duration || 0)*1000;
  return {status:"completed",result:{text:transcripts.map(function (v) {return v.text || "";}).join("\n"),duration:ms/1000},usage:ms>0 ? {audio_ms:Math.round(ms)} : {calls:1}};
}

module.exports = {manifest: manifest, submit: submit, poll: poll, cancel: cancel, normalizeUsage: function (ctx) { return ctx.raw_usage || {}; }};
