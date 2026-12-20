function manifest() { return {"id":"kling-image","version":"1.0.0","modality":"image","endpoints":["/v1/images/generations","/v1/images/edits"],"async":true,"poll_interval_ms":3000,"timeout_sec":900}; }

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

function auth(ctx) {
  var parts=String(ctx.provider.api_key || "").split(":");
  var token=parts[0];
  if (parts.length===2) {
    var now=Math.floor(Date.now()/1000);
    token=host.crypto.jwtHS256(parts[1],{alg:"HS256",typ:"JWT"},{iss:parts[0],exp:now+1800,nbf:now-5});
  }
  return {Authorization:"Bearer "+token};
}
function submit(ctx) {
  var req=ctx.request || {};
  var body=fields(req,["prompt","negative_prompt","aspect_ratio","n","resolution","image","image_list","element_list","callback_url"]);
  delete body.callback_url;
  body.model_name=ctx.upstream_model;
  var data=unpack(call("POST",versioned(ctx,"/v1")+"/images/generations",auth(ctx),body));
  return data && !data.code && data.data && data.data.task_id ? working(data.data.task_id) : bad("upstream_submit");
}
function poll(ctx) {
  var data=unpack(call("GET",versioned(ctx,"/v1")+"/images/generations/"+encodeURIComponent(ctx.upstream_task_id),auth(ctx)));
  if (!data || data.code || !data.data) return bad("upstream_poll");
  data=data.data;
  if (data.task_status==="submitted" || data.task_status==="processing") return waiting();
  if (data.task_status!=="succeed") return bad("upstream_task_failed");
  var images=(data.task_result || {}).images || [];
  return result(ctx,images.map(function (v) {return pending(v.url,"image/png","data",true);}),{images:images.length});
}

module.exports = {manifest: manifest, submit: submit, poll: poll, cancel: function () { return {cancelled: false}; }, normalizeUsage: function (ctx) { return ctx.raw_usage || {}; }};
