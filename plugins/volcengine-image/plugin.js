function manifest() {
  return {id: "volcengine-image", version: "1.0.0", modality: "image",
    endpoints: ["/v1/images/generations", "/v1/images/edits"], async: false, timeout_sec: 180};
}

function submit(ctx) {
  var req = ctx.request || {};
  var edit = ctx.endpoint === "/v1/images/edits";
  if (req.mask != null) {
    return fail("unsupported_mask");
  }
  if (typeof req.prompt !== "string" || !req.prompt.trim() ||
      (req.response_format && req.response_format !== "url")) {
    return fail("invalid_image_request");
  }
  var body = {model: ctx.upstream_model, prompt: req.prompt, response_format: "url"};
  var images = req.image || req.images;
  if (edit && (!images || (Array.isArray(images) && !images.length))) {
    return fail("invalid_image_request");
  }
  if (images) {
    var list = Array.isArray(images) ? images : [images];
    if (list.length > 14 || list.some(function (v) { return typeof v !== "string" || !v; })) {
      return fail("invalid_image_request");
    }
    body.image = list.length === 1 ? list[0] : list;
  }
  if (req.size && req.size !== "auto") {
    body.size = String(req.size).replace(/X/g, "x").replace(/^([124])k$/i, "$1K");
  } else if (req.resolution) {
    body.size = String(req.resolution).toUpperCase();
  }
  if (typeof req.watermark === "boolean") {
    body.watermark = req.watermark;
  }
  if (req.seed !== undefined) {
    body.seed = req.seed;
  }
  var count = req.n == null ? 1 : Number(req.n);
  if (!Number.isInteger(count) || count < 1 || count > 15) {
    return fail("invalid_image_request");
  }
  if (count > 1) {
    body.sequential_image_generation = "auto";
    body.sequential_image_generation_options = {max_images: count};
  }
  var base = String(ctx.provider.base_url).replace(/\/+$/, "");
  if (!/\/api\/v3$/.test(base)) base += "/api/v3";
  var resp = host.http.request({method: "POST", url: base + "/images/generations",
    headers: {Authorization: "Bearer " + ctx.provider.api_key}, content_type: "application/json",
    body: JSON.stringify(body)});
  if (resp.status < 200 || resp.status >= 300) return fail("image_upstream_http");
  var wire = JSON.parse(resp.body || "{}");
  if (wire.error || !Array.isArray(wire.data)) return fail("image_upstream_error");
  var pending = [];
  wire.data.forEach(function (image) {
    if (!image || typeof image.url !== "string" || !image.url) return;
    var metadata = {};
    if (typeof image.revised_prompt === "string") metadata.revised_prompt = image.revised_prompt;
    if (typeof image.size === "string") metadata.size = image.size;
    pending.push({result_key: "data", array_mode: true, url: image.url, metadata: metadata});
  });
  if (!pending.length) return fail("image_upstream_empty");
  var created = Number.isSafeInteger(wire.created) ? wire.created : Math.floor(Date.now() / 1000);
  return {status: "completed", result: {created: created}, pending_media: pending,
    usage: {images: pending.length}};
}

function fail(code) { return {status: "failed", error_code: code}; }
function poll() { return fail("unsupported_poll"); }
function cancel() { return {cancelled: false}; }
function normalizeUsage(ctx) { return {images: ctx.raw_usage.images}; }

module.exports = {manifest: manifest, submit: submit, poll: poll, cancel: cancel, normalizeUsage: normalizeUsage};
