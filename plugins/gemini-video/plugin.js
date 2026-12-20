function manifest() { return {"id":"gemini-video","version":"1.0.0","modality":"video","endpoints":["/v1/videos"],"async":true,"poll_interval_ms":3000,"timeout_sec":900}; }

function base(ctx) { return String(ctx.provider.base_url || "").replace(/\/+$/, ""); }
function versioned(ctx, version) {
  var root = base(ctx);
  return root.slice(-version.length) === version ? root : root + version;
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

function google(ctx,method,path,body) {
  var headers={"x-goog-api-key":ctx.provider.api_key};
  var data=unpack(call(method,versioned(ctx,"/v1beta")+path,headers,body));
  return data && !data.error ? data : null;
}
function model(ctx) {return "/models/"+encodeURIComponent(String(ctx.upstream_model).replace(/^models\//,""));}
function inline(ref) {
  var match=/^data:(image\/(?:png|jpeg|webp));base64,(.+)$/.exec(String(ref));
  return match ? {mimeType:match[1],data:match[2]} : null;
}

function submit(ctx) {
  var req=ctx.request || {};
  var instance={prompt:req.prompt};
  if (req.input_reference || req.image) {
    var image=inline(req.input_reference || req.image);
    if (!image) return bad("inline_image_required");
    instance.image={bytesBase64Encoded:image.data,mimeType:image.mimeType};
  }
  var body={instances:[instance],parameters:{aspectRatio:req.aspect_ratio,resolution:req.resolution,durationSeconds:req.duration}};
  var data=google(ctx,"POST",model(ctx)+":predictLongRunning",body);
  return data && /^models\/[A-Za-z0-9_.-]+\/operations\/[A-Za-z0-9_.-]+$/.test(data.name || "") ? working(data.name) : bad("upstream_submit");
}
function poll(ctx) {
  var id=String(ctx.upstream_task_id || "");
  if (!/^models\/[A-Za-z0-9_.-]+\/operations\/[A-Za-z0-9_.-]+$/.test(id)) return bad("invalid_task");
  var data=google(ctx,"GET","/"+id);
  if (!data) return bad("upstream_poll");
  if (!data.done) return waiting();
  var response=(data.response || {}).generateVideoResponse || {};
  var video=((response.generatedSamples || [])[0] || {}).video;
  if (!video || !video.uri) return bad("missing_media");
  var duration=Number(video.durationSeconds || 0);
  return result(ctx,[pending(video.uri,"video/mp4","video",false,{duration_sec:duration},"x-goog-api-key")],duration>0 ? {output_video_ms:Math.round(duration*1000)} : {calls:1});
}

module.exports = {manifest: manifest, submit: submit, poll: poll, cancel: function () { return {cancelled: false}; }, normalizeUsage: function (ctx) { return ctx.raw_usage || {}; }};
