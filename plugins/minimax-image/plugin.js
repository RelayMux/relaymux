function manifest() { return {"id":"minimax-image","version":"1.0.0","modality":"image","endpoints":["/v1/images/generations"],"async":false,"poll_interval_ms":3000,"timeout_sec":120}; }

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
  var req=ctx.request || {}, body=fields(req,["prompt","aspect_ratio","n","seed","prompt_optimizer","subject_reference"]);
  body.model=ctx.upstream_model;
  body.response_format="url";
  var data=mini(ctx,"POST","/image_generation",body);
  if (!data) return bad("upstream_image_failed");
  var urls=(data.data || {}).image_urls || [];
  return result(ctx,urls.map(function (url) {return pending(url,"image/jpeg","data",true);}),{images:urls.length});
}

module.exports = {manifest: manifest, submit: submit, poll: function () { return {status: 'failed'}; }, cancel: function () { return {cancelled: false}; }, normalizeUsage: function (ctx) { return ctx.raw_usage || {}; }};
