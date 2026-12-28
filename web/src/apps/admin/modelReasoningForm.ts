export interface ReasoningFormState {
  mode: "passthrough" | "disabled";
  supportsReasoning: boolean;
  allowNoThinkingSuffix: boolean;
}

const KNOWN_REASONING_MODEL_RE =
  /(^|[/:_-])(o1|o3|o4|gpt-5|deepseek-r1|deepseek-reasoner|deepseek-v4|claude-(3-7|4|5|sonnet-4|opus-4)|gemini-(2\.5|3|4)|qwen3|qwq|glm-(z1|4\.5)|kimi-k2-thinking|seed-1-6)([.:/_-]|$)/i;

export function detectKnownReasoningModelId(modelId: string): boolean {
  const trimmed = modelId.trim();
  if (!trimmed) return false;
  return KNOWN_REASONING_MODEL_RE.test(trimmed);
}

function parseCapabilitiesObject(raw?: string): Record<string, unknown> {
  if (!raw || !raw.trim()) return {};
  try {
    const parsed: unknown = JSON.parse(raw);
    if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
      return { ...(parsed as Record<string, unknown>) };
    }
  } catch {
    return {};
  }
  return {};
}

export function isModelReasoningDisabled(capabilitiesJSON?: string): boolean {
  const obj = parseCapabilitiesObject(capabilitiesJSON);
  const rp = obj.reasoning_policy;
  if (rp && typeof rp === "object" && !Array.isArray(rp)) {
    return (rp as Record<string, unknown>).mode === "disabled";
  }
  return false;
}

export function parseModelReasoningForm(capabilitiesJSON?: string): ReasoningFormState {
  const obj = parseCapabilitiesObject(capabilitiesJSON);
  const supportsReasoning = obj.reasoning === true;
  const rp =
    obj.reasoning_policy && typeof obj.reasoning_policy === "object" && !Array.isArray(obj.reasoning_policy)
      ? (obj.reasoning_policy as Record<string, unknown>)
      : null;
  const mode = rp?.mode === "disabled" ? "disabled" : "passthrough";
  const allowNoThinkingSuffix =
    mode === "disabled"
      ? false
      : typeof rp?.allow_nothinking_suffix === "boolean"
        ? rp.allow_nothinking_suffix
        : supportsReasoning;
  return { mode, supportsReasoning, allowNoThinkingSuffix };
}

export function mergeCapabilitiesJSON(baseJSON: string | undefined, state: ReasoningFormState): string {
  const obj = parseCapabilitiesObject(baseJSON);
  if (state.mode === "disabled") {
    obj.reasoning = false;
    obj.reasoning_policy = { mode: "disabled" };
    return JSON.stringify(obj);
  }
  obj.reasoning = state.supportsReasoning;
  if (state.supportsReasoning) {
    obj.reasoning_policy = {
      mode: "passthrough",
      allow_nothinking_suffix: state.allowNoThinkingSuffix,
    };
  } else {
    delete obj.reasoning_policy;
  }
  return JSON.stringify(obj);
}
