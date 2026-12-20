function manifest() { return {"id":"fal-audio","version":"1.0.0","modality":"audio","endpoints":["/v1/audio/generations","/v1/audio/music"],"async":true,"poll_interval_ms":3000,"timeout_sec":900}; }

function base(ctx) { return String(ctx.provider.base_url || "").replace(/\/+$/, ""); }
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

function model(ctx) { return String(ctx.upstream_model).replace(/^\/+/, ""); }
function path(ctx) {
  var route=ctx.route_config || {};
  return base(ctx)+"/"+(route.queue_model || model(ctx).split("/").slice(0,2).join("/"))+"/requests/"+encodeURIComponent(ctx.upstream_task_id);
}
function key(ctx) { return {Authorization:"Key "+ctx.provider.api_key}; }
function cancel(ctx) { return {cancelled:good(call("PUT",path(ctx)+"/cancel",key(ctx)))}; }
function submit(ctx) {
  var req=ctx.request || {};
  var body=fields(req,["prompt","input","text","voice","duration","duration_seconds","image_size","num_images","seed","negative_prompt","output_format","image_url","image_urls","mask_url","audio_url"]);
  if (req.input && !body.text) {body.text=req.input; delete body.input;}
  if (req.n && !body.num_images) body.num_images=req.n;
  var ref=req.image || req.images;
  if (ref && !body.image_url && !body.image_urls) {
    if (Array.isArray(ref)) body.image_urls=ref; else body.image_url=ref;
  }
  if (req.mask && !body.mask_url) body.mask_url=req.mask;
  var data=unpack(call("POST",base(ctx)+"/"+model(ctx),key(ctx),body));
  return data && data.request_id ? working(data.request_id) : bad("upstream_submit");
}
function poll(ctx) {
  var url=path(ctx), headers=key(ctx);
  var status=unpack(call("GET",url+"/status",headers));
  if (!status) return bad("upstream_poll");
  if (status.status==="IN_QUEUE" || status.status==="IN_PROGRESS") return waiting();
  if (status.status!=="COMPLETED") return bad("upstream_task_failed");
  var data=unpack(call("GET",url,headers));
  if (!data) return bad("upstream_result");
  return output(ctx,data);
}

function output(ctx,data) {
  var item=data.audio || {};
  var url=item.url || data.audio_url;
  var seconds=Number(item.duration || data.duration || 0);
  return url ? result(ctx,[pending(url,item.content_type || "audio/mpeg","audio")],seconds>0 ? {audio_ms:Math.round(seconds*1000)} : {calls:1}) : bad("missing_media");
}

module.exports = {manifest: manifest, submit: submit, poll: poll, cancel: cancel, normalizeUsage: function (ctx) { return ctx.raw_usage || {}; }};
