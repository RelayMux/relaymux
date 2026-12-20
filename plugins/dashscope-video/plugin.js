function manifest() { return {"id":"dashscope-video","version":"1.0.0","modality":"video","endpoints":["/v1/videos"],"async":true,"poll_interval_ms":3000,"timeout_sec":900}; }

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
function dash(ctx,method,path,body,async) {
  var headers=bearer(ctx);
  if (async) headers["X-DashScope-Async"]="enable";
  var data=unpack(call(method,endpoint(ctx)+path,headers,body));
  return data && !data.code ? data : null;
}
function task(ctx,suffix) { return "/tasks/"+encodeURIComponent(ctx.upstream_task_id)+(suffix || ""); }
function cancel(ctx) { return {cancelled: !!dash(ctx,"POST",task(ctx,"/cancel"))}; }

function submit(ctx) {
  var req=ctx.request || {};
  var input=fields(req,["prompt","negative_prompt","img_url","first_frame_url","last_frame_url","audio_url","reference_urls","media"]);
  if (req.input_reference && !input.img_url) input.img_url=req.input_reference;
  var body={model:ctx.upstream_model,input:input,parameters:fields(req,["duration","resolution","size","seed","prompt_extend","watermark"])};
  var data=dash(ctx,"POST","/services/aigc/video-generation/video-synthesis",body,true);
  return data && data.output && data.output.task_id ? working(data.output.task_id) : bad("upstream_submit");
}
function poll(ctx) {
  var data=dash(ctx,"GET",task(ctx));
  if (!data || !data.output) return bad("upstream_poll");
  var out=data.output;
  if (out.task_status==="PENDING" || out.task_status==="RUNNING") return waiting();
  if (out.task_status!=="SUCCEEDED" || !out.video_url) return bad("upstream_task_failed");
  var seconds=Number((data.usage || {}).duration || out.duration || 0);
  return result(ctx,[pending(out.video_url,"video/mp4","video",false,{duration_sec:seconds})],seconds>0 ? {output_video_ms:Math.round(seconds*1000)} : {calls:1});
}

module.exports = {manifest: manifest, submit: submit, poll: poll, cancel: cancel, normalizeUsage: function (ctx) { return ctx.raw_usage || {}; }};
