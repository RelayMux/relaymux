package api

func addAudioGenerationsOpenAPI(paths, schemas map[string]any) {
	schemas["AudioGenerationContentItem"] = map[string]any{
		"type":     "object",
		"required": []string{"type"},
		"properties": map[string]any{
			"type": map[string]any{
				"type":        "string",
				"enum":        []string{"text", "audio_url", "video_url"},
				"description": "Content item kind.",
			},
			"text": map[string]any{
				"type":        "string",
				"description": "Prompt text when type is text.",
			},
			"role": map[string]any{
				"type":        "string",
				"description": "Optional role hint for reference media items.",
			},
			"audio_url": map[string]any{
				"type":       "object",
				"required":   []string{"url"},
				"properties": map[string]any{"url": map[string]any{"type": "string", "format": "uri"}},
			},
			"video_url": map[string]any{
				"type":       "object",
				"required":   []string{"url"},
				"properties": map[string]any{"url": map[string]any{"type": "string", "format": "uri"}},
			},
		},
	}
	schemas["AudioGenerationRequest"] = map[string]any{
		"type":     "object",
		"required": []string{"model", "content"},
		"properties": map[string]any{
			"model": map[string]any{"$ref": "#/components/schemas/ModelID"},
			"content": map[string]any{
				"type":        "array",
				"minItems":    1,
				"description": "Non-empty array of multimodal prompt items (for example, [{\"type\":\"text\",\"text\":\"Soft rain on a window\"}]).",
				"items":       map[string]any{"$ref": "#/components/schemas/AudioGenerationContentItem"},
			},
			"output_format": map[string]any{
				"type":        "string",
				"enum":        []string{"mp3", "wav", "pcm", "ogg_opus"},
				"default":     "mp3",
				"description": "Output audio format. mp3 is recommended for compact size and faster hosted delivery.",
			},
			"audio_config": map[string]any{
				"type":        "object",
				"description": "Optional audio synthesis parameters supported by the selected model.",
			},
			"dubbing_config": map[string]any{
				"type":        "object",
				"description": "Optional dubbing or translation parameters supported by the selected model.",
			},
			"include": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string"},
				"description": "Optional extra outputs to include when supported by the selected model.",
			},
			"watermark": map[string]any{
				"type":        "boolean",
				"description": "Optional watermark setting supported by the selected model.",
			},
		},
	}

	methods, _ := paths["/v1/audio/generations"].(map[string]any)
	if methods == nil {
		methods = map[string]any{}
		paths["/v1/audio/generations"] = methods
	}
	methods["post"] = map[string]any{
		"summary":     "Submit an asynchronous audio generation task",
		"description": "Requires a non-empty content array and accepts optional output_format (mp3 recommended; wav, pcm, and ogg_opus supported). Poll GET /v1/tasks/{id} until completed and download outputs via /v1/media/{id}.",
		"security":    []map[string][]string{{"bearerAuth": {}}},
		"requestBody": map[string]any{
			"required": true,
			"content": map[string]any{
				"application/json": map[string]any{
					"schema": map[string]any{"$ref": "#/components/schemas/AudioGenerationRequest"},
					"example": map[string]any{
						"model":         "YOUR_AUDIO_GENERATION_MODEL",
						"content":       []map[string]any{{"type": "text", "text": "Soft rain on a window"}},
						"output_format": "mp3",
					},
				},
			},
		},
		"responses": map[string]any{
			"202": map[string]any{
				"description": "Asynchronous audio generation task accepted. Poll GET /v1/tasks/{id} for status and hosted /v1/media/{id} output URLs.",
				"content": map[string]any{
					"application/json": map[string]any{
						"schema": map[string]any{
							"type":     "object",
							"required": []string{"id", "status", "model", "modality"},
							"properties": map[string]any{
								"id":       map[string]any{"type": "string"},
								"status":   map[string]any{"type": "string"},
								"model":    map[string]any{"type": "string"},
								"modality": map[string]any{"type": "string", "const": "audio"},
							},
						},
					},
				},
			},
			"400": map[string]any{
				"description": "Invalid audio generation request (for example, missing or empty content array, invalid content item, or unsupported output_format; returns white-label error code invalid_audio_request and message).",
			},
		},
	}
}

func addAudioMusicOpenAPI(paths, schemas map[string]any) {
	schemas["AudioMusicRequest"] = map[string]any{
		"type":     "object",
		"required": []string{"model"},
		"properties": map[string]any{
			"model": map[string]any{"$ref": "#/components/schemas/ModelID"},
			"prompt": map[string]any{
				"type":        "string",
				"maxLength":   2000,
				"description": "Style, genre, mood, or arrangement description (aliases: style, tags). Required unless lyrics is provided.",
			},
			"lyrics": map[string]any{
				"type":        "string",
				"maxLength":   8192,
				"description": "Optional song lyrics text. Omit with instrumental=true for pure instrumental tracks.",
			},
			"instrumental": map[string]any{
				"type":        "boolean",
				"default":     false,
				"description": "Canonical boolean flag requesting an instrumental-only track (compatible alias: is_instrumental; conflicting values return 400). Omitting lyrics also implies instrumental on models that support auto-instrumental detection.",
			},
			"is_instrumental": map[string]any{
				"type":        "boolean",
				"deprecated":  true,
				"description": "Compatible alias for instrumental. Prefer instrumental in new integrations.",
			},
			"duration": map[string]any{
				"type":        "number",
				"minimum":     10,
				"maximum":     480,
				"default":     60,
				"description": "Target audio duration in seconds (aliases: duration_seconds, seconds).",
			},
			"bpm": map[string]any{
				"type":        "integer",
				"minimum":     30,
				"maximum":     300,
				"description": "Optional target tempo in beats per minute.",
			},
			"key_scale": map[string]any{
				"type":        "string",
				"description": "Optional musical key and scale (for example, C major, A minor, or Am).",
			},
			"vocal_language": map[string]any{
				"type":        "string",
				"description": "Optional vocal language ISO code (for example, zh, en, ja, ko, or unknown).",
			},
			"audio_format": map[string]any{
				"type":        "string",
				"enum":        []string{"mp3", "wav", "flac"},
				"default":     "mp3",
				"description": "Output audio format (alias: response_format). wav or flac is recommended for zero-latency beat alignment.",
			},
			"cot": map[string]any{
				"type":        "string",
				"enum":        []string{"full", "melody", "off"},
				"description": "Optional symbolic score planning mode when supported by the selected model.",
			},
			"abc": map[string]any{
				"type":        "string",
				"maxLength":   32768,
				"description": "Optional custom ABC notation score input (alias: abc_score) when supported by the selected model.",
			},
			"include_abc_score": map[string]any{
				"type":        "boolean",
				"description": "Whether to return the generated ABC score in completed metadata when supported.",
			},
			"reference_audio": map[string]any{
				"type":        "string",
				"description": "Optional inline base64 or data:audio/...;base64 reference audio when supported by the selected model.",
			},
			"seed": map[string]any{
				"type":        "integer",
				"description": "Optional random seed (>= 0 for deterministic generation, -1 for random).",
			},
			"cfg_scale": map[string]any{
				"type":        "number",
				"minimum":     0,
				"maximum":     5,
				"description": "Optional guidance scale when supported by the selected model.",
			},
			"ode_steps": map[string]any{
				"type":        "integer",
				"minimum":     8,
				"maximum":     64,
				"description": "Optional sampling steps when supported by the selected model.",
			},
			"abc_max_tokens": map[string]any{
				"type":        "integer",
				"minimum":     64,
				"maximum":     4096,
				"description": "Optional maximum symbolic score tokens when supported by the selected model.",
			},
		},
	}

	methods, _ := paths["/v1/audio/music"].(map[string]any)
	if methods == nil {
		methods = map[string]any{}
		paths["/v1/audio/music"] = methods
	}
	methods["post"] = map[string]any{
		"summary":     "Submit an asynchronous music generation task",
		"description": "Creates an asynchronous music generation job using canonical instrumental (compatible alias: is_instrumental), duration (aliases: duration_seconds, seconds), and audio_format (mp3, wav, flac). Poll GET /v1/audio/music/{id} until completed and download audio from the signed /v1/media/{id} URL.",
		"security":    []map[string][]string{{"bearerAuth": {}}},
		"requestBody": map[string]any{
			"required": true,
			"content": map[string]any{
				"application/json": map[string]any{
					"schema": map[string]any{"$ref": "#/components/schemas/AudioMusicRequest"},
					"example": map[string]any{
						"model":        "YOUR_MUSIC_MODEL",
						"prompt":       "Quiet instrumental piano",
						"instrumental": true,
						"duration":     60,
						"audio_format": "mp3",
					},
				},
			},
		},
		"responses": map[string]any{
			"202": map[string]any{
				"description": "Asynchronous music generation task accepted. Poll GET /v1/audio/music/{id} for status, metadata, and freshly signed /v1/media/{id} output URLs.",
				"content": map[string]any{
					"application/json": map[string]any{
						"schema": map[string]any{
							"type":     "object",
							"required": []string{"id", "object", "model", "status", "created_at"},
							"properties": map[string]any{
								"id":         map[string]any{"type": "string"},
								"object":     map[string]any{"type": "string", "const": "audio.music"},
								"model":      map[string]any{"type": "string"},
								"status":     map[string]any{"type": "string"},
								"created_at": map[string]any{"type": "integer"},
							},
						},
					},
				},
			},
			"400": map[string]any{
				"description": "Invalid music generation request (for example, non-boolean or conflicting instrumental and is_instrumental values).",
			},
		},
	}
}

func addAudioSpeechOpenAPI(paths, schemas map[string]any) {
	schemas["AudioSpeechRequest"] = map[string]any{
		"type":     "object",
		"required": []string{"model", "input"},
		"properties": map[string]any{
			"model":           map[string]any{"$ref": "#/components/schemas/ModelID"},
			"input":           map[string]any{"type": "string", "maxLength": 10000, "description": "Text script to synthesize (alias: text)."},
			"voice":           map[string]any{"type": "string", "description": "Preset voice name (for example, alloy, zh_anchor_male, zh_drama_female, zh_promo_male) or natural-language voice description."},
			"instructions":    map[string]any{"type": "string", "description": "Optional speaking style, cadence, or emotional delivery instructions (alias: style)."},
			"response_format": map[string]any{"type": "string", "enum": []string{"mp3", "wav", "flac"}, "default": "mp3", "description": "Output audio format (alias: audio_format)."},
			"speed":           map[string]any{"type": "number", "minimum": 0.5, "maximum": 2.0, "default": 1.0},
			"language":        map[string]any{"type": "string", "enum": []string{"AUTO", "ZH", "EN", "JA", "KO"}, "default": "AUTO"},
			"reference_audio": map[string]any{"type": "string", "description": "Optional inline base64 or data:audio/...;base64 speaker reference clip (<= 10 MiB; required on cloning-only speech models)."},
			"prompt_text":     map[string]any{"type": "string", "description": "Optional verbatim transcript of reference_audio for continuation cloning."},
			"emo_audio":       map[string]any{"type": "string", "description": "Optional inline base64 emotion reference audio clip for direct acoustic emotion transfer."},
			"emo_vector":      map[string]any{"type": "array", "minItems": 8, "maxItems": 8, "items": map[string]any{"type": "number", "minimum": 0.0, "maximum": 1.2}},
			"emo_alpha":       map[string]any{"type": "number", "minimum": 0.0, "maximum": 1.0, "default": 0.85},
			"duration_factor": map[string]any{"type": "number", "minimum": 0.5, "maximum": 2.0, "default": 1.0},
			"target_duration_ms": map[string]any{
				"type": "integer", "minimum": 500, "maximum": 120000,
				"description": "Optional target dialogue slot duration in milliseconds for closed-loop duration locking.",
			},
			"slot_lock_min_factor":   map[string]any{"type": "number", "minimum": 0.5, "maximum": 1.0, "default": 0.8},
			"slot_lock_max_factor":   map[string]any{"type": "number", "minimum": 1.0, "maximum": 2.0, "default": 1.45},
			"slot_lock_tolerance_ms": map[string]any{"type": "integer", "minimum": 50, "maximum": 2000, "default": 180},
			"cfg_value":              map[string]any{"type": "number", "minimum": 1.0, "maximum": 5.0, "default": 2.0},
			"inference_timesteps":    map[string]any{"type": "integer", "minimum": 4, "maximum": 30, "default": 10},
			"pause_ms":               map[string]any{"type": "integer", "minimum": 0, "maximum": 2000, "description": "Inter-chunk silence duration in milliseconds."},
			"max_chunk_chars":        map[string]any{"type": "integer", "minimum": 20, "maximum": 400},
			"disable_chunking":       map[string]any{"type": "boolean", "default": false},
			"sanitize_style":         map[string]any{"type": "boolean", "default": true},
			"lock_chunk_timbre":      map[string]any{"type": "boolean", "default": true},
			"normalize_loudness":     map[string]any{"type": "boolean", "default": true},
			"target_lufs":            map[string]any{"type": "number", "minimum": -24.0, "maximum": -10.0, "default": -16.0},
			"temperature":            map[string]any{"type": "number", "minimum": 0.1, "maximum": 1.5},
			"top_p":                  map[string]any{"type": "number", "minimum": 0.1, "maximum": 1.0},
			"top_k":                  map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
			"repetition_penalty":     map[string]any{"type": "number", "minimum": 1.0, "maximum": 20.0},
			"num_beams":              map[string]any{"type": "integer", "minimum": 1, "maximum": 5},
			"seed":                   map[string]any{"type": "integer", "minimum": 0},
		},
	}

	methods, _ := paths["/v1/audio/speech"].(map[string]any)
	if methods == nil {
		methods = map[string]any{}
		paths["/v1/audio/speech"] = methods
	}
	methods["post"] = map[string]any{
		"summary":     "Synthesize speech audio (sync or asynchronous)",
		"description": "Synchronous TTS models return raw audio bytes (or JSON with Accept: application/json). Asynchronous managed speech models return 202 Accepted with an async task ID; poll GET /v1/tasks/{id} and download via /v1/media/{id}.",
		"security":    []map[string][]string{{"bearerAuth": {}}},
		"requestBody": map[string]any{
			"required": true,
			"content": map[string]any{
				"application/json": map[string]any{
					"schema": map[string]any{"$ref": "#/components/schemas/AudioSpeechRequest"},
					"example": map[string]any{
						"model":           "YOUR_TTS_MODEL",
						"input":           "Welcome to the gateway.",
						"voice":           "zh_anchor_male",
						"response_format": "mp3",
						"speed":           1.0,
						"pause_ms":        320,
					},
				},
			},
		},
		"responses": map[string]any{
			"200": map[string]any{"description": "Raw audio bytes (or JSON metadata when Accept: application/json is sent) for synchronous TTS models."},
			"202": map[string]any{"description": "Asynchronous speech task accepted. Poll GET /v1/tasks/{id} and fetch the hosted /v1/media/{id} URL."},
			"400": map[string]any{"description": "Invalid speech parameters or missing required reference_audio."},
		},
	}
}

func addVideoDubbingOpenAPI(paths, schemas map[string]any) {
	schemas["VideoDubbingSegment"] = map[string]any{
		"type":     "object",
		"required": []string{"start_s", "end_s", "audio_b64"},
		"properties": map[string]any{
			"idx":       map[string]any{"type": "integer", "minimum": 0},
			"start_s":   map[string]any{"type": "number", "minimum": 0},
			"end_s":     map[string]any{"type": "number", "minimum": 0},
			"text":      map[string]any{"type": "string", "description": "Optional subtitle text for SRT export."},
			"audio_b64": map[string]any{"type": "string", "description": "Inline base64 WAV/MP3 audio for this dialogue slot."},
		},
	}
	schemas["VideoDubbingRequest"] = map[string]any{
		"type":     "object",
		"required": []string{"model", "action"},
		"properties": map[string]any{
			"model":                      map[string]any{"$ref": "#/components/schemas/ModelID"},
			"action":                     map[string]any{"type": "string", "enum": []string{"prep", "mix", "lipsync"}, "description": "prep: stem separation + ASR + speaker diarization; mix: lossless -c:v copy sidechain BGM mix; lipsync: shot-gated visual lip synchronization."},
			"source_video_b64":           map[string]any{"type": "string", "description": "Inline base64 source video (for prep or lipsync)."},
			"driving_audio_b64":          map[string]any{"type": "string", "description": "Optional inline base64 driving audio for lipsync (omitting uses the video's embedded audio track)."},
			"source_language":            map[string]any{"type": "string", "default": "auto"},
			"max_speakers":               map[string]any{"type": "integer", "minimum": 1, "maximum": 12, "default": 6},
			"prep_job_id":                map[string]any{"type": "string", "description": "Completed prep job ID required by action=mix."},
			"dubbed_segments":            map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/VideoDubbingSegment"}},
			"ducking_db":                 map[string]any{"type": "number", "minimum": -18.0, "maximum": 0.0, "default": -3.5},
			"target_lufs":                map[string]any{"type": "number", "minimum": -24.0, "maximum": -8.0, "default": -14.0},
			"max_atempo":                 map[string]any{"type": "number", "minimum": 1.0, "maximum": 1.35, "default": 1.15},
			"emit_srt":                   map[string]any{"type": "boolean", "default": true},
			"inference_mode":             map[string]any{"type": "string", "enum": []string{"student", "teacher"}, "default": "student", "description": "Lip-sync speed/quality tier: student (fast 2-step) or teacher (30-step close-up)."},
			"num_steps":                  map[string]any{"type": "integer", "minimum": 1, "maximum": 50},
			"sigma_shift":                map[string]any{"type": "number", "minimum": 0.1, "maximum": 10.0},
			"ref_cfg_scale":              map[string]any{"type": "number", "minimum": 1.0, "maximum": 6.0, "default": 2.0},
			"audio_cfg_scale":            map[string]any{"type": "number", "minimum": 1.0, "maximum": 15.0, "default": 6.0},
			"motion_from_latents":        map[string]any{"type": "boolean"},
			"student_first_clip_padding": map[string]any{"type": "boolean", "default": true},
			"per_chunk_audio":            map[string]any{"type": "boolean", "default": false},
			"cropped_input":              map[string]any{"type": "boolean", "default": false},
			"cpu_offload":                map[string]any{"type": "boolean", "default": false},
			"seed":                       map[string]any{"type": "integer", "minimum": 0, "default": 42},
			"output_crf":                 map[string]any{"type": "integer", "minimum": 10, "maximum": 28, "default": 16},
			"face_gate_enabled":          map[string]any{"type": "boolean", "default": true, "description": "When true, runs lip-sync only on eligible close-up face windows and passes non-face shots through losslessly."},
			"min_face_ratio":             map[string]any{"type": "number", "minimum": 0.02, "maximum": 0.5, "default": 0.08},
			"max_yaw_deg":                map[string]any{"type": "number", "minimum": 10.0, "maximum": 85.0, "default": 42.0},
			"min_window_sec":             map[string]any{"type": "number", "minimum": 0.4, "maximum": 5.0, "default": 0.8},
			"window_merge_gap_sec":       map[string]any{"type": "number", "minimum": 0.0, "maximum": 2.0, "default": 0.4},
			"audio_preserve_mix":         map[string]any{"type": "boolean", "default": true, "description": "Preserve full-bandwidth 48kHz audio in the final remuxed MP4."},
		},
	}

	methods, _ := paths["/v1/videos/dubbing"].(map[string]any)
	if methods == nil {
		methods = map[string]any{}
		paths["/v1/videos/dubbing"] = methods
	}
	methods["post"] = map[string]any{
		"summary":     "Submit an asynchronous video dubbing or lip-sync task",
		"description": "Supports three actions: prep (stem separation, ASR, speaker diarization), mix (sidechain-ducked BGM mixing + lossless -c:v copy MP4 remux), and lipsync (shot-gated visual lip synchronization). Poll GET /v1/tasks/{id} until completed.",
		"security":    []map[string][]string{{"bearerAuth": {}}},
		"requestBody": map[string]any{
			"required": true,
			"content": map[string]any{
				"application/json": map[string]any{
					"schema": map[string]any{"$ref": "#/components/schemas/VideoDubbingRequest"},
					"example": map[string]any{
						"model":              "YOUR_LIPSYNC_MODEL",
						"action":             "lipsync",
						"source_video_b64":   "<base64-mp4>",
						"inference_mode":     "student",
						"face_gate_enabled":  true,
						"audio_preserve_mix": true,
					},
				},
			},
		},
		"responses": map[string]any{
			"202": map[string]any{"description": "Asynchronous dubbing or lip-sync task accepted. Poll GET /v1/tasks/{id} and download via /v1/media/{id}."},
			"400": map[string]any{"description": "Invalid dubbing or lip-sync parameters."},
		},
	}
}
