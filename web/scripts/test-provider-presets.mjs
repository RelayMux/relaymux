import assert from "node:assert/strict";
import test from "node:test";
import { PROVIDER_PRESETS, resolvePresetProtocol } from "../src/apps/admin/providerProfiles.ts";

const preset = (id) => {
  const match = PROVIDER_PRESETS.find((item) => item.id === id);
  assert.ok(match, id);
  return match;
};

test("generic presets preserve an edited or manually selected protocol", () => {
  for (const editing of [false, true]) {
    for (const protocolTouched of [false, true]) {
      const context = { editing, protocolTouched };
      for (const profile of PROVIDER_PRESETS.filter((item) => !item.allowedProtocols)) {
        assert.equal(resolvePresetProtocol(profile, "openai_responses", context),
          editing || protocolTouched ? "openai_responses" : "openai_chat", profile.id);
      }
    }
  }
});

test("cloud presets enforce their supported protocols", () => {
  const context = { editing: true, protocolTouched: true };
  assert.equal(resolvePresetProtocol(preset("bedrock"), "openai_responses", context), "anthropic");
  assert.equal(resolvePresetProtocol(preset("vertex"), "openai_responses", context), "gemini");
  for (const id of ["azure-v1", "azure-deployment"]) {
    assert.equal(resolvePresetProtocol(preset(id), "openai_responses", context), "openai_responses");
    assert.equal(resolvePresetProtocol(preset(id), "openai_chat", context), "openai_chat");
    assert.equal(resolvePresetProtocol(preset(id), "gemini", context), "openai_chat");
  }
});
