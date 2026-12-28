import { Input } from "@/components/ui";
import { Select, SelectOption, TextArea } from "@/components/ui/form-controls";
import { useAdminCatalogText } from "./catalogText";
import { PATH_OPTIONS, PROVIDER_PRESETS } from "./providerProfiles";
import type { ProviderOutboundProfile } from "./types";

type AuthMode = NonNullable<ProviderOutboundProfile["auth_mode"]>;

const CLOUD_AUTH: Record<NonNullable<ProviderOutboundProfile["cloud_provider"]>, readonly AuthMode[]> = {
  azure: ["api_key", "entra", "bearer"],
  aws: ["sigv4", "api_key"],
  vertex: ["service_account", "api_key"],
};

const AUTH_FIELDS: Record<AuthMode, string> = {
  api_key: "api_key",
  entra: "access_token",
  bearer: "access_token",
  sigv4: "access_key_id, secret_access_key, session_token",
  service_account: "client_email, private_key, token_uri",
};

export function ProviderProfileFields({
  presetId,
  profile,
  operationPaths,
  authConfig,
  hasAuthConfig,
  onPreset,
  onProfile,
  onOperationPaths,
  onAuthConfig,
}: {
  presetId: string;
  profile: ProviderOutboundProfile;
  operationPaths: string;
  authConfig: string;
  hasAuthConfig: boolean;
  onPreset: (id: string) => void;
  onProfile: (profile: ProviderOutboundProfile) => void;
  onOperationPaths: (value: string) => void;
  onAuthConfig: (value: string) => void;
}) {
  const t = useAdminCatalogText();
  const { cloud_provider: cloud, azure, aws, vertex, auth_mode: authMode } = profile;
  const sessionEnabled = Boolean(profile.session_id_mode && profile.session_id_mode !== "off");
  const isAzureDeployment = azure?.api === "deployment" || (!azure?.api && Boolean(azure?.deployment));

  return (
    <fieldset className="grid min-w-0 grid-cols-1 gap-3 rounded-md border border-border p-3 sm:col-span-2 sm:grid-cols-2">
      <legend className="px-1 text-[14px] font-medium text-fg">{t("catalogOutboundProfile")}</legend>
      <div className="sm:col-span-2">
        <Select
          id="provider-outbound-preset"
          label={t("catalogOutboundPreset")}
          value={presetId}
          onChange={onPreset}
          data-testid="provider-outbound-preset"
        >
          <SelectOption value="custom">{t("catalogProfileCustom")}</SelectOption>
          {PROVIDER_PRESETS.map((preset) => (
            <SelectOption key={preset.id} value={preset.id}>{preset.label}</SelectOption>
          ))}
        </Select>
      </div>
      {!cloud ? (
        <>
          <Select
            label={t("catalogPathMode")}
            value={profile.path_mode || "auto"}
            onChange={(value) => {
              const path_mode = value as ProviderOutboundProfile["path_mode"];
              onProfile({
                ...profile,
                path_mode,
                ...(path_mode === "legacy" || path_mode === "base_path" ? { version_prefix: undefined } : {}),
              });
            }}
          >
            {PATH_OPTIONS.map(({ value, key }) => <SelectOption key={value} value={value}>{t(key)}</SelectOption>)}
          </Select>
          <Input
            id="provider-version-prefix"
            label={t("catalogVersionPrefix")}
            value={profile.version_prefix ?? ""}
            onChange={(e) => onProfile({ ...profile, version_prefix: e.target.value })}
            placeholder="/v1"
            required={profile.path_mode === "prefix"}
            disabled={profile.path_mode === "legacy" || profile.path_mode === "base_path"}
            className="tabular-mono"
          />
          <Select
            label={t("catalogRerankFormat")}
            value={profile.rerank_format || ""}
            onChange={(value) => onProfile({ ...profile, rerank_format: value as ProviderOutboundProfile["rerank_format"] })}
          >
            <SelectOption value="">{t("catalogRerankFlat")}</SelectOption>
            <SelectOption value="cohere">Cohere</SelectOption>
            <SelectOption value="dashscope">DashScope</SelectOption>
          </Select>
          <Select
            id="provider-reasoning-dialect"
            label={t("catalogReasoningDialect")}
            value={profile.reasoning_dialect || ""}
            onChange={(value) => onProfile({ ...profile, reasoning_dialect: value as ProviderOutboundProfile["reasoning_dialect"] })}
          >
            <SelectOption value="">{t("catalogReasoningDialectAuto")}</SelectOption>
            <SelectOption value="thinking_object">{t("catalogReasoningDialectThinkingObject")}</SelectOption>
            <SelectOption value="enable_thinking">{t("catalogReasoningDialectEnableThinking")}</SelectOption>
            <SelectOption value="chat_template">{t("catalogReasoningDialectChatTemplate")}</SelectOption>
            <SelectOption value="omit">{t("catalogReasoningDialectOmit")}</SelectOption>
          </Select>
        </>
      ) : (
        <Select
          label={t("catalogCloudAuth")}
          value={authMode ?? CLOUD_AUTH[cloud][0]}
          onChange={(value) => onProfile({ ...profile, auth_mode: value as AuthMode })}
        >
          {CLOUD_AUTH[cloud].map((mode) => <SelectOption key={mode} value={mode}>{mode}</SelectOption>)}
        </Select>
      )}

      <Select
        label={t("catalogStreamUsage")}
        value={profile.stream_include_usage_policy || "auto"}
        onChange={(value) => onProfile({ ...profile, stream_include_usage_policy: value as ProviderOutboundProfile["stream_include_usage_policy"] })}
      >
        <SelectOption value="auto">{t("catalogStreamAuto")}</SelectOption>
        <SelectOption value="always">{t("catalogStreamAlways")}</SelectOption>
        <SelectOption value="omit">{t("catalogStreamOmit")}</SelectOption>
      </Select>

      {!cloud ? (
        <>
          <Select
            id="provider-session-mode"
            label={t("catalogSessionMode")}
            value={profile.session_id_mode || "off"}
            onChange={(value) => onProfile({
              ...profile,
              session_id_mode: value as ProviderOutboundProfile["session_id_mode"],
              session_id_header: value === "off" ? undefined : profile.session_id_header,
            })}
          >
            <SelectOption value="off">{t("catalogSessionOff")}</SelectOption>
            <SelectOption value="forward">{t("catalogSessionForward")}</SelectOption>
            <SelectOption value="auto_fingerprint">{t("catalogSessionFingerprint")}</SelectOption>
            <SelectOption value="auto_random">{t("catalogSessionRandom")}</SelectOption>
          </Select>
          <Input
            id="provider-session-header"
            label={t("catalogSessionHeader")}
            value={profile.session_id_header ?? ""}
            onChange={(event) => onProfile({ ...profile, session_id_header: event.target.value })}
            placeholder="X-Session-Id"
            className="tabular-mono"
            disabled={!sessionEnabled}
            required={sessionEnabled}
            maxLength={64}
            pattern="[A-Za-z0-9\-]{1,64}"
          />
        </>
      ) : null}
      <Select
        id="provider-session-body"
        label={t("catalogSessionBody")}
        value={profile.session_body_isolation || "preserve"}
        onChange={(value) => onProfile({ ...profile, session_body_isolation: value as ProviderOutboundProfile["session_body_isolation"] })}
      >
        <SelectOption value="preserve">{t("catalogSessionPreserve")}</SelectOption>
        <SelectOption value="rewrite">{t("catalogSessionRewrite")}</SelectOption>
        <SelectOption value="strip">{t("catalogSessionStrip")}</SelectOption>
      </Select>

      {cloud === "azure" ? (
        <>
          <Select
            label={t("catalogAzureApi")}
            value={isAzureDeployment ? "deployment" : "v1"}
            onChange={(value) => onProfile({ ...profile, azure: { ...azure, api: value as "v1" | "deployment" } })}
          >
            <SelectOption value="v1">/openai/v1</SelectOption>
            <SelectOption value="deployment">/openai/deployments</SelectOption>
          </Select>
          <Input id="provider-azure-deployment" label={t("catalogAzureDeployment")} value={azure?.deployment ?? ""}
            onChange={(e) => onProfile({ ...profile, azure: { ...azure, deployment: e.target.value } })} />
          <Input id="provider-azure-version" label={t("catalogApiVersion")} value={azure?.api_version ?? ""}
            required={isAzureDeployment} onChange={(e) => onProfile({ ...profile, azure: { ...azure, api_version: e.target.value } })} />
        </>
      ) : null}

      {cloud === "aws" ? (
        <>
          <Input id="provider-aws-region" label={t("catalogAwsRegion")} value={aws?.region ?? ""}
            required={authMode === "sigv4"} placeholder="us-east-1"
            onChange={(e) => onProfile({ ...profile, aws: { ...aws, region: e.target.value } })} />
          <Select label={t("catalogAwsApi")} value={aws?.api || "converse"}
            onChange={(value) => onProfile({ ...profile, aws: { ...aws, api: value as NonNullable<ProviderOutboundProfile["aws"]>["api"] } })}>
            {["converse", "invoke", "invoke_model", "mantle", "runtime_openai"].map((api) => (
              <SelectOption key={api} value={api}>{api}</SelectOption>
            ))}
          </Select>
          {authMode === "sigv4" ? (
            <Select label={t("catalogAwsSigningPath")} value={aws?.signing_path || "double"}
              onChange={(value) => onProfile({ ...profile, aws: { ...aws, signing_path: value as "standard" | "double" } })}>
              <SelectOption value="double">{t("catalogSigningDouble")}</SelectOption>
              <SelectOption value="standard">{t("catalogSigningStandard")}</SelectOption>
            </Select>
          ) : null}
        </>
      ) : null}

      {cloud === "vertex" ? (
        <>
          <Input id="provider-vertex-project" label={t("catalogVertexProject")} value={vertex?.project ?? ""}
            required={authMode === "service_account" || vertex?.publisher === "anthropic"}
            onChange={(e) => onProfile({ ...profile, vertex: { ...vertex, project: e.target.value } })} />
          <Input id="provider-vertex-location" label={t("catalogVertexLocation")} value={vertex?.location ?? ""}
            placeholder="global" onChange={(e) => onProfile({ ...profile, vertex: { ...vertex, location: e.target.value } })} />
          <Input id="provider-vertex-publisher" label={t("catalogVertexPublisher")} value={vertex?.publisher ?? ""}
            placeholder="google" onChange={(e) => onProfile({ ...profile, vertex: { ...vertex, publisher: e.target.value } })} />
          {authMode === "service_account" ? (
            <Input id="provider-vertex-scope" label={t("catalogVertexScope")} value={vertex?.scope ?? ""}
              onChange={(e) => onProfile({ ...profile, vertex: { ...vertex, scope: e.target.value } })} />
          ) : null}
        </>
      ) : null}

      {!cloud || cloud === "azure" ? (
        <div className="sm:col-span-2">
          <TextArea id="provider-operation-paths" label={t("catalogOperationPaths")} value={operationPaths}
            onChange={(e) => onOperationPaths(e.target.value)} rows={2}
            placeholder={'{"rerank":"/rerank"}'} className="tabular-mono" spellCheck={false} />
        </div>
      ) : null}

      {cloud && authMode ? (
        <div className="space-y-1.5 sm:col-span-2">
          <Input id="provider-auth-config" label={t("catalogAuthConfig")} value={authConfig}
            onChange={(e) => onAuthConfig(e.target.value)} type="password" autoComplete="new-password"
            required={!hasAuthConfig} aria-describedby="provider-auth-config-hint" />
          <p id="provider-auth-config-hint" className="m-0 break-words text-[12px] text-fg-2">
            {t(hasAuthConfig ? "catalogAuthKeep" : "catalogAuthWriteOnly")}{" "}
            <code>{AUTH_FIELDS[authMode]}</code>
          </p>
        </div>
      ) : null}
    </fieldset>
  );
}
