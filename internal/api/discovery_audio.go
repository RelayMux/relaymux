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
