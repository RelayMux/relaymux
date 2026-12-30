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
