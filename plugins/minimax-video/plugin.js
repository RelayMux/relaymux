function manifest() { return {"id":"minimax-video","version":"1.0.0","modality":"video","endpoints":["/v1/videos"],"async":true,"poll_interval_ms":3000,"timeout_sec":900}; }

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

function mini(ctx,method,path,body) {
  var payload=unpack(call(method,versioned(ctx,"/v1")+path,bearer(ctx),body));
  return payload && payload.base_resp && payload.base_resp.status_code === 0 ? payload : null;
}

function submit(ctx) {
  var req=ctx.request || {};
  var body=fields(req,["prompt","duration","resolution","first_frame_image","last_frame_image","subject_reference","prompt_optimizer","fast_pretreatment","image","video","audio"]);
  body.model=ctx.upstream_model;
  if (req.input_reference && !body.first_frame_image) body.first_frame_image=req.input_reference;
  var data=mini(ctx,"POST","/video_generation",body);
  return data && data.task_id ? working(data.task_id) : bad("upstream_submit");
}
function poll(ctx) {
  var data=mini(ctx,"GET","/query/video_generation?task_id="+encodeURIComponent(ctx.upstream_task_id));
  if (!data) return bad("upstream_poll");
  if (["Queueing","Preparing","Processing"].indexOf(data.status)>=0) return waiting();
  if (data.status!=="Success" || !data.file_id) return bad("upstream_task_failed");
  var file=mini(ctx,"GET","/files/retrieve?file_id="+encodeURIComponent(data.file_id));
  var url=file && file.file && file.file.download_url;
  var duration=Number(data.duration || 0);
  return url ? result(ctx,[pending(url,"video/mp4","video",false,{duration_sec:duration})],
    duration>0 ? {output_video_ms:Math.round(duration*1000)} : {calls:1}) : bad("missing_media");
}

module.exports = {manifest: manifest, submit: submit, poll: poll, cancel: function () { return {cancelled: false}; }, normalizeUsage: function (ctx) { return ctx.raw_usage || {}; }};
