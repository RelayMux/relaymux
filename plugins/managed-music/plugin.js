var pollBase = "/v1/audio/music";
var fields = "prompt lyrics input caption instructions instrumental duration seconds duration_seconds audio_format response_format seed bpm key_scale vocal_language style tags cot abc abc_score include_abc_score cfg_scale abc_max_tokens ode_steps reference_audio reference_audio_url".split(" ");

function manifest() {
  return {
    "id": "managed-music",
    "version": "1.0.0",
    "modality": "audio",
    "endpoints": [
      "/v1/audio/music"
    ],
    "async": true,
    "poll_interval_ms": 3000,
    "timeout_sec": 1500
  };
}

function completed(ctx, data, path) {
  var fmt = data.audio_format || "mp3";
  var mime = { mp3: "audio/mpeg", wav: "audio/wav", flac: "audio/flac" }[fmt];
  if (typeof mime !== "string") return failure("unknown_audio_format");
  var result = { model: ctx.model, audio_format: fmt, duration_seconds: Number(data.duration_seconds || 0) };
  if (data.metadata && typeof data.metadata.abc_score === "string") result.abc_score = data.metadata.abc_score;
  return protectedContent(ctx, path, result, "audio", mime, fmt);
}

// include managed.js
