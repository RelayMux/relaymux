function manifest() { return {"id":"gemini-image","version":"1.0.1","modality":"image","endpoints":["/v1/images/generations","/v1/images/edits"],"async":false,"poll_interval_ms":3000,"timeout_sec":120,"submit_timeout_sec":90}; }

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

var squareTiers = {"512": "512", "1024": "1K", "2048": "2K", "4096": "4K", "8192": "8K"};
var compatibilitySizes = {
  "1024x1536": "2:3", "1536x1024": "3:2", "768x1024": "3:4", "1024x768": "4:3",
  "768x1344": "9:16", "1344x768": "16:9", "768x1376": "9:16", "1376x768": "16:9",
  "756x1344": "9:16", "1344x756": "16:9"
};
var geminiRatios = ["1:1", "2:3", "3:2", "3:4", "4:3", "4:5", "5:4", "9:16", "16:9", "21:9"];
var imagenRatios = ["1:1", "3:4", "4:3", "9:16", "16:9"];

function normalizeSize(req, name, imagen) {
  var modelName = String(name).toLowerCase().replace(/^models\//, "");
  var flash25 = /^gemini-2\.5-flash-image/.test(modelName);
  var flash31 = /^gemini-3\.1-flash-image/.test(modelName);
  var banana21 = /^(?:gemini-)?nano-banana-2\.1/.test(modelName);
  var banana3 = /^(?:gemini-)?nano-banana-3/.test(modelName);
  var fixedTier = imagen ? !/^imagen-4\.0-(?:generate|ultra)-/.test(modelName) : flash25;
  var tiers = fixedTier ? ["1K"] : imagen ? ["1K", "2K"] : ["1K", "2K", "4K"];
  var ratios = imagen ? imagenRatios : geminiRatios;
  if (!imagen && (flash31 || banana21 || banana3)) {
    ratios = ratios.concat(["1:4", "4:1", "1:8", "8:1"]);
  }
  if (!imagen && flash31) tiers.push("512");
  if (!imagen && banana3) tiers.push("8K");
  var ratio = req.aspect_ratio;
  var tier = req.image_size;
  if (ratio !== undefined && (typeof ratio !== "string" || ratios.indexOf(ratio) < 0)) return null;
  if (tier !== undefined) {
    if (typeof tier !== "string") return null;
    tier = tier.toUpperCase();
    if (tiers.indexOf(tier) < 0) return null;
  }
  var size = req.size;
  if (size !== undefined && typeof size !== "string") return null;
  if (size !== undefined && size !== "auto") {
    size = size.toLowerCase();
    var match = /^(\d{3,4})x\1$/.exec(size);
    var mappedRatio = match ? "1:1" : compatibilitySizes[size];
    var mappedTier = match ? squareTiers[match[1]] : "1K";
    if (ratios.indexOf(mappedRatio) < 0 || tiers.indexOf(mappedTier) < 0 ||
        (ratio !== undefined && ratio !== mappedRatio) || (tier !== undefined && tier !== mappedTier)) return null;
    ratio = mappedRatio;
    tier = mappedTier;
  }
  var config = {}, dimensions = {guarantee: "observed"};
  if (size !== undefined && size !== "auto") dimensions.requested_size = size;
  if (ratio !== undefined) {
    config.aspectRatio = ratio;
    dimensions.aspect_ratio = ratio;
    dimensions.guarantee = "aspect_ratio";
    // These documented pixel grids can fall outside normal aspect rounding.
    var rounded;
    if (/^imagen-4\.0-/.test(modelName)) rounded = {"3:4": "7:10", "4:3": "10:7", "9:16": "6:11", "16:9": "11:6"}[ratio];
    if (flash25 && !imagen) rounded = {"4:5": "7:9", "5:4": "9:7", "21:9": "16:7"}[ratio];
    if (rounded) dimensions.rounded_aspect_ratio = rounded;
  }
  if (tier !== undefined) {
    if (!fixedTier) config[imagen ? "sampleImageSize" : "imageSize"] = tier;
    dimensions.requested_image_size = tier;
  }
  if (ratio === "1:1" && (tier !== undefined || fixedTier)) {
    var edge = {"512": 512, "1K": 1024, "2K": 2048, "4K": 4096, "8K": 8192}[tier || "1K"];
    dimensions.guarantee = "exact_pixels";
    dimensions.width = dimensions.height = edge;
  }
  return {config: config, dimensions: dimensions};
}

function submit(ctx) {
  var req=ctx.request || {}, images=[], data, parts=[{text:String(req.prompt || "")}];
  var imagen=(ctx.route_config || {}).api==="imagen" || /^(?:models\/)?imagen-/i.test(ctx.upstream_model);
  if (req.mask) return bad("unsupported_mask");
  var sizing = normalizeSize(req, ctx.upstream_model, imagen);
  if (!sizing) return bad("invalid_image_request");
  if (imagen) {
    if (ctx.endpoint==="/v1/images/edits") return bad("imagen_generate_only");
    var parameters = sizing.config;
    parameters.sampleCount = req.n || 1;
    parameters.outputOptions = {mimeType: req.mime_type || "image/png"};
    data=google(ctx,"POST",model(ctx)+":predict",{instances:[{prompt:req.prompt}],parameters:parameters});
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
    var generationConfig = {responseModalities: ["TEXT", "IMAGE"]};
    if (Object.keys(sizing.config).length) generationConfig.imageConfig = sizing.config;
    data=google(ctx,"POST",model(ctx)+":generateContent",{contents:[{role:"user",parts:parts}],generationConfig:generationConfig});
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
  return {status:"completed",result:{model:ctx.model,data:staged,image_dimensions:sizing.dimensions},usage:usage};
}

module.exports = {manifest: manifest, submit: submit, poll: function () { return {status: 'failed'}; }, cancel: function () { return {cancelled: false}; }, normalizeUsage: function (ctx) { return ctx.raw_usage || {}; }};
