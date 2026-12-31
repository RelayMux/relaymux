import assert from "node:assert/strict";
import test from "node:test";
import {
  API_EXAMPLES,
  audioExampleIdForModel,
  buildModelRequestSnippets,
  resolveModelExample,
} from "../src/components/ui/model-request-examples.ts";

const baseUrl = "https://gateway.example.test/v1";

test("audio-generations example defaults to mp3 and uses dedicated format hint", () => {
  const op = API_EXAMPLES.find((entry) => entry.id === "audio-generations");
  assert.ok(op, "audio-generations example must exist");
  assert.equal(op.noteKey, "docs.apiAudioGenerationsHint");
  const payload = op.json?.("audio-gen-1");
  assert.deepEqual(payload, {
    model: "audio-gen-1",
    content: [{ type: "text", text: "Soft rain on a window" }],
    output_format: "mp3",
  });
});

test("buildModelRequestSnippets differentiates audio model capabilities instead of hardcoding transcriptions", () => {
  const cases = [
    {
      name: "TTS model uses /audio/speech",
      model: { id: "tts-hd-1", display_name: "Voice TTS HD", modality: "Audio" },
      wantId: "speech",
      wantPath: "/v1/audio/speech",
      wantBody: '"voice": "alloy"',
    },
    {
      name: "VoxCPM2 model uses /audio/speech",
      model: { id: "voxcpm2", display_name: "VoxCPM2 48kHz Speech & Dubbing", modality: "Audio" },
      wantId: "speech",
      wantPath: "/v1/audio/speech",
      wantBody: '"input": "Welcome to the gateway."',
    },
    {
      name: "Speech synthesis by display name",
      model: { id: "aura-v2", display_name: "Natural Speech Synthesis", modality: "Audio" },
      wantId: "speech",
      wantPath: "/v1/audio/speech",
      wantBody: '"input": "Welcome to the gateway."',
    },
    {
      name: "Music model uses /audio/music",
      model: { id: "ace-step-1.5", display_name: "Studio Music Generator", modality: "Audio" },
      wantId: "music",
      wantPath: "/v1/audio/music",
      wantBody: '"instrumental": true',
    },
    {
      name: "Transcription model by id uses /audio/transcriptions",
      model: { id: "whisper-large-v3", display_name: "Whisper Large", modality: "Audio" },
      wantId: "transcriptions",
      wantPath: "/v1/audio/transcriptions",
      wantBody: "recording.wav",
    },
    {
      name: "Transcription model by explicit modalities uses /audio/transcriptions",
      model: {
        id: "scribe-v1",
        display_name: "Scribe",
        modality: "Audio",
        input_modalities: ["audio"],
        output_modalities: ["text"],
      },
      wantId: "transcriptions",
      wantPath: "/v1/audio/transcriptions",
      wantBody: "recording.wav",
    },
    {
      name: "Generic audio generation model uses /audio/generations with mp3 default",
      model: {
        id: "audio-studio-v2",
        display_name: "Audio Studio",
        modality: "Audio",
        input_modalities: ["text"],
        output_modalities: ["audio"],
      },
      wantId: "audio-generations",
      wantPath: "/v1/audio/generations",
      wantBody: '"output_format": "mp3"',
    },
    {
      name: "Fallback audio model without hints uses /audio/generations",
      model: { id: "custom-audio-1", modality: "Audio" },
      wantId: "audio-generations",
      wantPath: "/v1/audio/generations",
      wantBody: '"content": [',
    },
  ];

  for (const tc of cases) {
    assert.equal(audioExampleIdForModel(tc.model), tc.wantId, tc.name);
    assert.equal(resolveModelExample(tc.model).id, tc.wantId, tc.name);
    const snippets = buildModelRequestSnippets(baseUrl, tc.model);
    for (const lang of ["curl", "python", "typescript"]) {
      assert.ok(snippets[lang].includes(tc.wantPath), `${tc.name}: ${lang} missing ${tc.wantPath}`);
      assert.ok(snippets[lang].includes(tc.model.id), `${tc.name}: ${lang} missing model id`);
    }
    assert.ok(snippets.curl.includes(tc.wantBody), `${tc.name}: curl missing ${tc.wantBody}`);
  }
});

test("buildModelRequestSnippets preserves non-audio modalities", () => {
  const llm = buildModelRequestSnippets(baseUrl, { id: "chat-1", modality: "LLM" });
  assert.ok(llm.curl.includes("/v1/chat/completions"));
  const img = buildModelRequestSnippets(baseUrl, { id: "img-1", modality: "Image" });
  assert.ok(img.curl.includes("/v1/images/generations"));
  const vid = buildModelRequestSnippets(baseUrl, { id: "vid-1", modality: "Video" });
  assert.ok(vid.curl.includes("/v1/videos"));
});
