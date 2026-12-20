function manifest() {
  return {
    id: "openai-images",
    version: "1.1.0",
    modality: "image",
    endpoints: ["/v1/images/generations", "/v1/images/edits"],
    async: false,
    poll_interval_ms: 2000,
    timeout_sec: 120
  };
}

function submit(ctx) {
  var req = ctx.request || {};
  var base = String(ctx.provider.base_url || "").replace(/\/+$/, "");
  if (!/\/(?:v\d+|v\d+\/openai)$/.test(base)) base += "/v1";
  var headers = {
    "Authorization": "Bearer " + (ctx.provider.api_key || ""),
    "Content-Type": "application/json"
  };
  var payload = {
    model: ctx.upstream_model,
    prompt: req.prompt || "",
    n: req.n || 1
  };
  if (req.size) payload.size = req.size;
  if (req.quality) payload.quality = req.quality;
  if (req.style) payload.style = req.style;

  var edit = ctx.endpoint === "/v1/images/edits";
  var outgoing = {method: "POST", url: base + (edit ? "/images/edits" : "/images/generations"), headers: headers};
  if (edit) {
    if (!req._multipart) {
      var refs = req.images || req.image || [];
      if (!Array.isArray(refs)) refs = [refs];
      if (!refs.length && !req.previous_request_id) return {status: "failed", error_code: "missing_image"};
      payload.images = refs.map(imageRef);
      if (req.mask) payload.mask = imageRef(req.mask);
      ["background", "input_fidelity", "output_format", "output_compression", "response_format", "user",
        "previous_request_id", "encrypted_edit_state"].forEach(function (key) {
        if (req[key] !== undefined) payload[key] = req[key];
      });
      outgoing.body = JSON.stringify(payload);
    } else {
      var form = req._multipart;
      if (!form.files.some(function (part) {return part.field_name === "image" || part.field_name === "image[]";})) {
        return {status: "failed", error_code: "missing_image"};
      }
      form.fields.model = [ctx.upstream_model];
      delete form.fields.async;
      outgoing.multipart = form;
    }
  } else {
    outgoing.body = JSON.stringify(payload);
  }
  var resp = host.http.request(outgoing);
  if (resp.status < 200 || resp.status >= 300) {
    return {
      status: "failed",
      error_code: "upstream_http_" + resp.status,
      error_message: "image generation request failed"
    };
  }
  var parsed = JSON.parse(resp.body || "{}");
  var items = parsed.data || [];
  var outData = [];
  for (var i = 0; i < items.length; i++) {
    var item = items[i] || {};
    var staged;
    if (item.b64_json) {
      staged = host.media.stage({
        data_base64: item.b64_json,
        content_type: "image/png"
      });
    } else if (item.url) {
      staged = host.media.stage({
        url: item.url,
        content_type: "image/png",
        filename_hint: "image.png"
      });
    } else {
      continue;
    }
    var entry = {
      asset_id: staged.asset_id,
      url: staged.url,
      content_type: staged.content_type
    };
    if (item.revised_prompt) entry.revised_prompt = item.revised_prompt;
    outData.push(entry);
  }
  if (!outData.length) return {status: "failed", error_code: "missing_image"};
  return {
    status: "completed",
    result: {
      created: parsed.created || Math.floor(Date.now() / 1000),
      model: ctx.model,
      data: outData
    },
    usage: {
      images: outData.length || 1
    }
  };
}

function imageRef(ref) {
  if (typeof ref === "string") return {image_url: ref};
  if (ref && typeof ref.image_url === "string" && !ref.file_id) return {image_url: ref.image_url};
  if (ref && typeof ref.file_id === "string" && !ref.image_url) return {file_id: ref.file_id};
  throw new Error("invalid image reference");
}

function poll() {
  return { status: "completed" };
}

function cancel() {
  return { cancelled: true, message: "synchronous image request requires no upstream cancel" };
}

function normalizeUsage(ctx) {
  var raw = (ctx && ctx.raw_usage) || {};
  var count = Number(raw.images || 0);
  if (!count && ctx && ctx.result && ctx.result.data && ctx.result.data.length) {
    count = ctx.result.data.length;
  }
  if (!count) count = Number((ctx && ctx.request && ctx.request.n) || 1);
  return { images: count > 0 ? count : 1 };
}

module.exports = {
  manifest: manifest,
  submit: submit,
  poll: poll,
  cancel: cancel,
  normalizeUsage: normalizeUsage
};
