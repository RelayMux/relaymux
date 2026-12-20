function manifest() { return {"id":"vidu-video","version":"1.0.0","modality":"video","endpoints":["/v1/videos"],"async":true,"poll_interval_ms":3000,"timeout_sec":900}; }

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
function pending(url, type, key, array, meta, mode) {
  return {url: url, content_type: type, result_key: key, array_mode: !!array, metadata: meta || {}, auth_mode: mode || ""};
}
function result(ctx, media, usage, extra) {
  if (!media.length) return bad("missing_media");
  var out = extra || {};
  out.model = ctx.model;
  return {status: "completed", result: out, pending_media: media, usage: usage};
}

function vidu(ctx,method,path,body) {
  var data=unpack(call(method,versioned(ctx,"/ent/v2")+path,{Authorization:"Token "+ctx.provider.api_key},body));
  return data && !(data.code && data.code!==200) ? data : null;
}
function submit(ctx) {
  var req=ctx.request || {};
  var body=fields(req,["prompt","duration","seed","resolution","aspect_ratio","movement_amplitude","images","subjects","audio"]);
  body.model=ctx.upstream_model;
  if (!body.images && req.input_reference) body.images=[req.input_reference];
  var op=(ctx.route_config || {}).operation;
  if (!op) op=body.subjects ? "reference2video" : body.images && body.images.length===2 ? "start-end2video" : body.images ? "img2video" : "text2video";
  if (["text2video","img2video","start-end2video","reference2video"].indexOf(op)<0) return bad("invalid_operation");
  var data=vidu(ctx,"POST","/"+op,body);
  return data && data.task_id ? working(data.task_id) : bad("upstream_submit");
}
function poll(ctx) {
  var data=vidu(ctx,"GET","/tasks/"+encodeURIComponent(ctx.upstream_task_id)+"/creations");
  if (!data) return bad("upstream_poll");
  if (["created","queueing","processing","running"].indexOf(data.state)>=0) return waiting();
  var item=(data.creations || [])[0];
  if (data.state!=="success" || !item || !item.url) return bad("upstream_task_failed");
  var duration=Number(item.duration || data.duration || 0);
  return result(ctx,[pending(item.url,"video/mp4","video",false,{duration_sec:duration})],duration>0 ? {output_video_ms:Math.round(duration*1000)} : {calls:1});
}

module.exports = {manifest: manifest, submit: submit, poll: poll, cancel: function () { return {cancelled: false}; }, normalizeUsage: function (ctx) { return ctx.raw_usage || {}; }};
