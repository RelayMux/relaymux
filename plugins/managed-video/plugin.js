var pollBase = "/v1/videos";
var fields = "prompt task aspect_ratio target seconds duration resolution size quality seed generate_audio num_inference_steps flow_shift audio_flow_shift conditions reference_conditions first_frame_url last_frame_url end_image_url image_url reference_image_urls reference_audio_urls reference_video_urls reference_resize_mode prompt_expansion_mode upscale_mode color_correction decode_every video_url source_video reference_videos variant target_resolution".split(" ");

function manifest() {
  return {
    "id": "managed-video",
    "version": "1.0.0",
    "modality": "video",
    "endpoints": [
      "/v1/videos"
    ],
    "async": true,
    "poll_interval_ms": 3000,
    "timeout_sec": 3000
  };
}

function completed(ctx, data, path) {
  var result = { model: ctx.model, duration_seconds: Number(data.seconds || data.duration_seconds || 0) };
  return protectedContent(ctx, path, result, "video", "video/mp4", "mp4");
}

// include managed.js
