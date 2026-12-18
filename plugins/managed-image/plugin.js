var pollBase = "/v1/image-jobs";
var fields = "image_base64 task depth_encoding points box upscale_mode upscale_factor target_resolution noise_scale output_format seed layers prompt negative_prompt cfg_scale resolution steps num_inference_steps cfg_normalize enable_lightning_8steps use_en_prompt true_cfg_scale tight_crop alpha_threshold fbc_threshold size width height".split(" ");

function manifest() {
  return {
    "id": "managed-image",
    "version": "1.0.0",
    "modality": "image",
    "endpoints": [
      "/v1/images/upscale",
      "/v1/images/layer-split",
      "/v1/cv/infer",
      "/v1/images/generations"
    ],
    "async": true,
    "poll_interval_ms": 3000,
    "timeout_sec": 900
  };
}

function completed(ctx, data, path) {
  var r = data.result || {};
  var result = { model: ctx.model };
  ["width", "height", "task", "depth_encoding", "score", "box", "canvas"].forEach(function(k) {
    if (r[k] !== undefined) result[k] = r[k];
  });
  function stage(item) {
    if (!item.b64_json) throw new Error("Missing image data");
    var mime = item.mime_type || "image/png";
    if (["image/png", "image/jpeg", "image/webp"].indexOf(mime) === -1) throw new Error("Invalid image type");
    var media = host.media.stage({ data_base64: item.b64_json, content_type: mime });
    ["width", "height", "layer_index", "role", "bounds", "already_cropped"].forEach(function(k) {
      if (item[k] !== undefined) media[k] = item[k];
    });
    return media;
  }
  if (r.image) result.image = stage(r.image);
  else if (r.layers && r.layers.length) result.layers = r.layers.map(stage);
  else if (r.data && r.data.length) result.data = r.data.map(stage);
  else if (r.alpha_png_b64) result.alpha = stage({ b64_json: r.alpha_png_b64 });
  else if (r.depth_png_b64) result.depth = stage({ b64_json: r.depth_png_b64 });
  else if (r.mask_png_b64) result.mask = stage({ b64_json: r.mask_png_b64 });
  else if (r.task === "ocr" && Array.isArray(r.items)) result.items = r.items;
  else return failure("missing_image_result");
  return { status: "completed", result: result, usage: { calls: 1 } };
}

// include managed.js
