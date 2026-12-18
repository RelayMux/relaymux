var pollBase = "/v1/image-jobs";

function manifest() {
  return { id: "workflow-image", version: "1.0.0", modality: "image", endpoints: ["/v1/images/generations"],
    async: true, poll_interval_ms: 2000, timeout_sec: 600 };
}

function fields(ctx) {
  return Object.keys((ctx.route_config && ctx.route_config.inputs) || {prompt: true});
}

function completed(ctx, data) {
  var image = data.result && data.result.image;
  if (!image || image.mime_type !== "image/png" || !image.b64_json) return failure("invalid_image");
  var media = host.media.stage({data_base64: image.b64_json, content_type: "image/png"});
  return {status: "completed", result: {model: ctx.model, image: media}, usage: {calls: 1}};
}

// include managed.js
