var pollBase = "/v1/videos";
var fields = "prompt preset task aspect_ratio target seconds duration resolution size quality seed generate_audio num_inference_steps flow_shift audio_flow_shift conditions reference_conditions first_frame_url last_frame_url end_image_url image_url reference_image_urls reference_audio_urls reference_video_urls reference_resize_mode prompt_expansion_mode upscale_mode color_correction decode_every video_url source_video reference_videos variant target_resolution".split(" ");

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

function positiveInt(v) {
  var n = Number(v);
  return isFinite(n) && n > 0 ? Math.round(n) : 0;
}

function videoMs(src) {
  if (!src || typeof src !== "object") return 0;
  return positiveInt(src.output_video_ms) ||
    positiveInt(src.duration_ms) ||
    positiveInt(Number(src.duration_seconds || src.seconds || src.duration || 0) * 1000);
}

function hasNonEmptyList(v) {
  return Array.isArray(v) && v.length > 0;
}

function buildH3CharacterSwapPrompt(userNote, hasAudio) {
  var extra = String(userNote || "").trim();
  var subj = [
    "<Subject 1> is the target performer whose face, hairstyle, skin tone, and clothing are shown in <Picture 1>.",
    "<Video 1> is the motion, camera movement, framing, and lighting reference video."
  ];
  var ret = [
    "<Subject 1>: fully_preserved",
    "<Video 1>: motion_camera_and_lighting_preserved_performer_replaced"
  ];
  if (hasAudio) {
    subj.push("<Audio 1> is the target voice or soundtrack reference.");
    ret.push("<Audio 1>: reference");
  }
  var desc = "Live-action, photorealistic cinematography with consistent natural lighting and crisp facial detail.\n" +
    "[Shot 1] Replace the original performer in <Video 1> seamlessly with <Subject 1> from <Picture 1>. " +
    "Preserve the exact body pose, hand gestures, head movement, camera trajectory, framing, background environment, and lighting cadence of <Video 1> while keeping <Subject 1>'s facial identity and outfit faithful to <Picture 1>.";
  if (extra) desc += " " + extra;
  var soundscape = hasAudio
    ? "Clean synchronized audio aligned to <Audio 1> with restrained natural room ambience."
    : "Clean, restrained natural physical foley matching the movement of <Video 1>. No human voices, no speech, no whispering, no dialogue.";
  return "subject_definitions:\n" + subj.join("\n") +
    "\n\nsummary:\n[reference generation] Seamless character swap placing <Subject 1> from <Picture 1> into the choreography and camera framing of <Video 1>." +
    "\n\nretention_analysis:\n" + ret.join("\n") +
    "\n\ndetailed_description:\n" + desc +
    "\n\noverall_soundscape:\n" + soundscape +
    "\n\nnon_diegetic_music:\nN/A";
}

function buildH3DigitalHumanBasePrompt(userNote) {
  var extra = String(userNote || "").trim();
  var desc = "[Shot 1] Starting directly from <Picture 1>, static medium close-up studio framing of the presenter facing the camera directly. " +
    "Natural gentle breathing, occasional relaxed eye blinks, subtle micro head sway, and poised posture with a calm neutral closed-mouth expression suitable for downstream lip-sync. " +
    "Stable soft studio lighting, locked tripod camera, zero sudden cuts or face occlusion.";
  if (extra) desc += " " + extra;
  return "For the target video, at 0.00 seconds into the target video, <Picture 1> (from [Shot 1]) is fully referenced.\n\n" +
    "integrated_multimodal_description: " + desc + "\n\n" +
    "overall_soundscape: Quiet, clean indoor studio room tone. No human voices, no speech, no whispering, no dialogue.\n\n" +
    "non_diegetic_music: N/A";
}

function transformPayload(ctx, payload) {
  var model = String((ctx && ctx.upstream_model) || "").toLowerCase();
  if (model.indexOf("minimax-h3") === 0) {
    var preset = String(payload.preset || "").trim().toLowerCase();
    delete payload.preset;
    if (preset === "character_swap") {
      var hasImg = hasNonEmptyList(payload.reference_image_urls) || !!payload.image_url;
      var hasVid = hasNonEmptyList(payload.reference_video_urls) || hasNonEmptyList(payload.reference_videos) || !!payload.video_url || !!payload.source_video;
      if (!hasImg || !hasVid) {
        return failure("invalid_character_swap_preset");
      }
      var hasAud = hasNonEmptyList(payload.reference_audio_urls);
      payload.prompt = buildH3CharacterSwapPrompt(payload.prompt, hasAud);
      if (!payload.aspect_ratio && !(payload.target && payload.target.aspect_ratio)) {
        payload.aspect_ratio = "9:16";
      }
      if (!payload.prompt_expansion_mode) payload.prompt_expansion_mode = "disabled";
    } else if (preset === "digital_human_base") {
      var hasPortrait = !!payload.first_frame_url || !!payload.image_url || hasNonEmptyList(payload.reference_image_urls);
      if (!hasPortrait) {
        return failure("invalid_digital_human_preset");
      }
      payload.prompt = buildH3DigitalHumanBasePrompt(payload.prompt);
      if (!payload.aspect_ratio && !(payload.target && payload.target.aspect_ratio)) {
        payload.aspect_ratio = "auto";
      }
      if (payload.generate_audio === undefined) payload.generate_audio = false;
      if (payload.seconds === undefined && payload.duration === undefined) payload.seconds = 8;
      if (!payload.prompt_expansion_mode) payload.prompt_expansion_mode = "disabled";
    } else if (preset) {
      return failure("unsupported_video_preset");
    }

    var res = String(payload.resolution || "").trim().toLowerCase();
    if (res === "720p" || res === "720" || res === "hd" || res === "1280x720" || res === "720x1280") {
      payload.resolution = "768p";
    }
    if (payload.target && typeof payload.target === "object") {
      var edge = String(payload.target.short_edge || "").trim().toLowerCase();
      if (edge === "720p" || edge === "720") {
        var nextTarget = {};
        Object.keys(payload.target).forEach(function(k) { nextTarget[k] = payload.target[k]; });
        nextTarget.short_edge = 768;
        payload.target = nextTarget;
      }
    }
  } else if (payload.preset !== undefined) {
    delete payload.preset;
  }
  return payload;
}

function completed(ctx, data, path) {
  var upUsage = (data.usage && typeof data.usage === "object") ? data.usage : {};
  var ms = videoMs(upUsage) || videoMs(data);
  var sec = ms > 0 ? Math.round(ms) / 1000 : Number(data.seconds || data.duration_seconds || 0);
  var result = { model: ctx.model, duration_seconds: sec };
  if (ms > 0) result.duration_ms = ms;
  var usage = { calls: 1 };
  if (ms > 0) usage.output_video_ms = ms;
  return protectedContent(ctx, path, result, "video", "video/mp4", "mp4", usage);
}

function normalizeUsage(ctx) {
  var raw = (ctx && ctx.raw_usage) || {};
  var res = (ctx && ctx.result) || {};
  var req = (ctx && ctx.request) || {};
  var ms = videoMs(raw) || videoMs(res) || videoMs(req);
  var out = { calls: 1 };
  if (ms > 0) out.output_video_ms = ms;
  return out;
}

// include managed.js
