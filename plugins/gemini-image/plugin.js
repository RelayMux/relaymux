function manifest() { return {"id":"gemini-image","version":"1.0.0","modality":"image","endpoints":["/v1/images/generations","/v1/images/edits"],"async":false,"poll_interval_ms":3000,"timeout_sec":120}; }

function base(ctx) { return String(ctx.provider.base_url || "").replace(/\/+$/, ""); }
function versioned(ctx, version) {
  var root = base(ctx);
  return root.slice(-version.length) === version ? root : root + version;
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
  var req=ctx.request || {}, images=[], data, parts=[{text:String(req.prompt || "")}];
  var imagen=(ctx.route_config || {}).api==="imagen" || /^imagen-/i.test(ctx.upstream_model);
  if (req.mask) return bad("unsupported_mask");
  if (imagen) {
    if (ctx.endpoint==="/v1/images/edits") return bad("imagen_generate_only");
    data=google(ctx,"POST",model(ctx)+":predict",{instances:[{prompt:req.prompt}],parameters:{
      sampleCount:req.n || 1, aspectRatio:req.aspect_ratio, imageSize:req.image_size, outputOptions:{mimeType:req.mime_type || "image/png"}
    }});
    images=((data || {}).predictions || []).map(function (v) {return {data:v.bytesBase64Encoded,mimeType:v.mimeType};});
  } else {
    var refs=req.image || req.images || [];
    if (!Array.isArray(refs)) refs=[refs];
    for (var i=0;i<refs.length;i++) {
      var item=inline(refs[i]);
      if (!item) return bad("inline_image_required");
      parts.push({inlineData:item});
    }
    if (ctx.endpoint==="/v1/images/edits" && !refs.length) return bad("missing_image");
    var imageConfig={aspectRatio:req.aspect_ratio,imageSize:req.image_size};
    data=google(ctx,"POST",model(ctx)+":generateContent",{contents:[{role:"user",parts:parts}],generationConfig:{
      responseModalities:["TEXT","IMAGE"],imageConfig:imageConfig
    }});
    ((data || {}).candidates || []).forEach(function (c) {
      ((c.content || {}).parts || []).forEach(function (part) {if (part.inlineData) images.push(part.inlineData);});
    });
  }
  var staged=images.filter(function (v) {return v.data;}).map(function (v) {
    return host.media.stage({data_base64:v.data,content_type:v.mimeType || "image/png"});
  });
  if (!staged.length) return bad("missing_media");
  var usage={images:staged.length};
  var meta=(data || {}).usageMetadata || {};
  if (Number.isSafeInteger(meta.promptTokenCount) && meta.promptTokenCount >= 0) usage.input_tokens=meta.promptTokenCount;
  if (Number.isSafeInteger(meta.candidatesTokenCount) && meta.candidatesTokenCount >= 0) usage.output_tokens=meta.candidatesTokenCount;
  else if (Number.isSafeInteger(meta.totalTokenCount) && meta.totalTokenCount >= 0) usage.output_tokens=meta.totalTokenCount;
  return {status:"completed",result:{model:ctx.model,data:staged},usage:usage};
}

module.exports = {manifest: manifest, submit: submit, poll: function () { return {status: 'failed'}; }, cancel: function () { return {cancelled: false}; }, normalizeUsage: function (ctx) { return ctx.raw_usage || {}; }};
