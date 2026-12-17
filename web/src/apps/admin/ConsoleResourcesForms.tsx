import { type FormEvent, useEffect, useState } from "react";
import { Button, Drawer, Input } from "@/components/ui";
import { useAdminText } from "./i18n";
import { useAdminResourcesText, type AdminResourcesKey } from "./resources";

export interface FAQItem {
  question: string;
  answer: string;
}

export interface GatewayEndpoint {
  name: string;
  description: string;
  url: string;
}

const MAX_FAQ_QUESTION_RUNES = 400;
const MAX_FAQ_ANSWER_RUNES = 3000;
const MAX_ENDPOINT_NAME_RUNES = 100;
const MAX_ENDPOINT_DESCRIPTION_RUNES = 400;
const MAX_ENDPOINT_URL_BYTES = 2048;
const SENSITIVE_QUERY_MARKERS = [
  "secret",
  "token",
  "password",
  "passwd",
  "credential",
  "signature",
  "api_key",
  "apikey",
  "api-key",
  "access_key",
  "access-key",
  "private_key",
  "private-key",
];

type FieldName = "question" | "answer" | "name" | "description" | "url";

interface FieldIssue {
  field: FieldName;
  key: AdminResourcesKey;
  max?: string;
}

function issueMessage(issue: FieldIssue, tr: (key: AdminResourcesKey) => string): string {
  const text = tr(issue.key);
  return issue.max ? text.replace("{max}", issue.max) : text;
}

function runeCount(value: string): number {
  return Array.from(value).length;
}

function utf8ByteCount(value: string): number {
  return new TextEncoder().encode(value).length;
}

function hasForbiddenControl(value: string, allowLineBreaks: boolean): boolean {
  for (const ch of value) {
    const code = ch.codePointAt(0) ?? 0;
    const isControl = code <= 0x1f || (code >= 0x7f && code <= 0x9f);
    if (!isControl) continue;
    if (allowLineBreaks && (ch === "\n" || ch === "\r" || ch === "\t")) continue;
    return true;
  }
  return false;
}

function isSensitiveQueryParam(key: string): boolean {
  const normalized = key.trim().toLowerCase();
  if (!normalized) return false;
  if (normalized === "key" || normalized === "auth" || normalized === "authorization") {
    return true;
  }
  if (
    SENSITIVE_QUERY_MARKERS.some((marker) => normalized.includes(marker)) ||
    normalized.endsWith("_key") ||
    normalized.endsWith("-key")
  ) {
    return true;
  }
  return false;
}

function validateFAQItem(item: FAQItem): FieldIssue | null {
  const question = item.question.trim();
  const answer = item.answer.trim();
  if (!question) return { field: "question", key: "resourcesQuestionRequired" };
  if (runeCount(question) > MAX_FAQ_QUESTION_RUNES) {
    return { field: "question", key: "resourcesQuestionTooLong", max: "400" };
  }
  if (question.includes("<") || question.includes(">")) {
    return { field: "question", key: "resourcesPlainTextNoHtml" };
  }
  if (hasForbiddenControl(question, false)) {
    return { field: "question", key: "resourcesPlainTextSingleLine" };
  }
  if (!answer) return { field: "answer", key: "resourcesAnswerRequired" };
  if (runeCount(answer) > MAX_FAQ_ANSWER_RUNES) {
    return { field: "answer", key: "resourcesAnswerTooLong", max: "3000" };
  }
  if (answer.includes("<") || answer.includes(">")) {
    return { field: "answer", key: "resourcesPlainTextNoHtml" };
  }
  if (hasForbiddenControl(answer, true)) {
    return { field: "answer", key: "resourcesPlainTextControl" };
  }
  return null;
}

function validateEndpointUrl(raw: string): FieldIssue | null {
  const url = raw.trim();
  if (!url) return { field: "url", key: "resourcesUrlRequired" };
  if (utf8ByteCount(url) > MAX_ENDPOINT_URL_BYTES) {
    return { field: "url", key: "resourcesUrlTooLong", max: "2048" };
  }
  if (/\s/u.test(url) || hasForbiddenControl(url, false)) {
    return { field: "url", key: "resourcesUrlWhitespace" };
  }
  if (/[<>"\\]/.test(url)) {
    return { field: "url", key: "resourcesUrlForbiddenChars" };
  }
  if (/%(?![0-9a-fA-F]{2})/.test(url)) {
    return { field: "url", key: "resourcesUrlInvalid" };
  }
  if (!/^https?:\/\//i.test(url)) {
    return { field: "url", key: "resourcesUrlScheme" };
  }
  let parsed: URL;
  try {
    parsed = new URL(url);
  } catch {
    return { field: "url", key: "resourcesUrlInvalid" };
  }
  if ((parsed.protocol !== "http:" && parsed.protocol !== "https:") || !parsed.hostname) {
    return { field: "url", key: "resourcesUrlInvalid" };
  }
  const authority = url.replace(/^[a-z][a-z0-9+.-]*:\/\//i, "").split(/[/?#]/, 1)[0] ?? "";
  if (!authority) return { field: "url", key: "resourcesUrlInvalid" };
  if (authority.includes("@") || parsed.username !== "" || parsed.password !== "") {
    return { field: "url", key: "resourcesUrlCredentials" };
  }
  const query = parsed.search.replace(/^\?/, "");
  if (query.includes(";")) return { field: "url", key: "resourcesUrlInvalid" };
  for (const key of parsed.searchParams.keys()) {
    if (isSensitiveQueryParam(key)) {
      return { field: "url", key: "resourcesUrlSecretQuery" };
    }
  }
  return null;
}

function validateGatewayEndpoint(item: GatewayEndpoint): FieldIssue | null {
  const name = item.name.trim();
  const description = item.description.trim();
  if (!name) return { field: "name", key: "resourcesNameRequired" };
  if (runeCount(name) > MAX_ENDPOINT_NAME_RUNES) {
    return { field: "name", key: "resourcesNameTooLong", max: "100" };
  }
  if (name.includes("<") || name.includes(">")) {
    return { field: "name", key: "resourcesPlainTextNoHtml" };
  }
  if (hasForbiddenControl(name, false)) {
    return { field: "name", key: "resourcesPlainTextSingleLine" };
  }
  if (description) {
    if (runeCount(description) > MAX_ENDPOINT_DESCRIPTION_RUNES) {
      return { field: "description", key: "resourcesDescriptionTooLong", max: "400" };
    }
    if (description.includes("<") || description.includes(">")) {
      return { field: "description", key: "resourcesPlainTextNoHtml" };
    }
    if (hasForbiddenControl(description, true)) {
      return { field: "description", key: "resourcesPlainTextControl" };
    }
  }
  return validateEndpointUrl(item.url);
}

export function FAQItemDrawer({
  open,
  initial,
  busy,
  onClose,
  onSubmit,
}: {
  open: boolean;
  initial: FAQItem | null;
  busy: boolean;
  onClose: () => void;
  onSubmit: (item: FAQItem) => Promise<void>;
}) {
  const ta = useAdminText();
  const tr = useAdminResourcesText();
  const [question, setQuestion] = useState("");
  const [answer, setAnswer] = useState("");
  const [formErr, setFormErr] = useState("");
  const [submitting, setSubmitting] = useState(false);

  useEffect(() => {
    if (!open) return;
    setQuestion(initial?.question ?? "");
    setAnswer(initial?.answer ?? "");
    setFormErr("");
  }, [open, initial]);

  const pending = busy || submitting;

  async function handleSubmit(event: FormEvent) {
    event.preventDefault();
    if (pending) return;
    setFormErr("");
    const item: FAQItem = { question: question.trim(), answer: answer.trim() };
    const issue = validateFAQItem(item);
    if (issue) {
      setFormErr(issueMessage(issue, tr));
      return;
    }
    setSubmitting(true);
    try {
      await onSubmit(item);
    } catch (error) {
      setFormErr(error instanceof Error ? error.message : tr("resourcesSaveFailed"));
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <Drawer
      open={open}
      onOpenChange={(next) => {
        if (!next && !pending) onClose();
      }}
      title={tr(initial ? "resourcesEditFaqTitle" : "resourcesNewFaqTitle")}
      footer={
        <>
          <Button type="button" variant="ghost" onClick={onClose} disabled={pending}>
            {ta("cancel")}
          </Button>
          <Button
            type="submit"
            form="console-faq-form"
            variant="primary"
            loading={pending}
            disabled={pending}
            data-testid="save-faq-item"
          >
            {pending ? ta("saving") : ta("save")}
          </Button>
        </>
      }
    >
      {formErr ? (
        <div
          role="alert"
          className="mb-3 rounded-control border border-danger-border bg-danger-subtle px-3 py-1.5 text-[13px] text-danger"
        >
          {formErr}
        </div>
      ) : null}
      <form
        id="console-faq-form"
        onSubmit={handleSubmit}
        noValidate
        className="space-y-4"
        data-testid="console-faq-form"
      >
        <Input
          id="console-faq-question"
          label={tr("resourcesQuestionLabel")}
          placeholder={tr("resourcesQuestionPlaceholder")}
          value={question}
          onChange={(event) => setQuestion(event.target.value)}
          aria-invalid={Boolean(formErr)}
        />
        <div className="flex flex-col gap-1.5">
          <label htmlFor="console-faq-answer" className="text-[12px] font-medium text-secondary">
            {tr("resourcesAnswerLabel")}
          </label>
          <textarea
            id="console-faq-answer"
            rows={6}
            value={answer}
            onChange={(event) => setAnswer(event.target.value)}
            placeholder={tr("resourcesAnswerPlaceholder")}
            aria-invalid={Boolean(formErr)}
            className="rounded-control border border-hairline bg-panel p-2.5 text-[14px] text-primary placeholder:text-tertiary focus:border-accent focus:outline-none"
          />
        </div>
      </form>
    </Drawer>
  );
}

export function GatewayEndpointDrawer({
  open,
  initial,
  busy,
  onClose,
  onSubmit,
}: {
  open: boolean;
  initial: GatewayEndpoint | null;
  busy: boolean;
  onClose: () => void;
  onSubmit: (endpoint: GatewayEndpoint) => Promise<void>;
}) {
  const ta = useAdminText();
  const tr = useAdminResourcesText();
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [url, setUrl] = useState("");
  const [formErr, setFormErr] = useState("");
  const [submitting, setSubmitting] = useState(false);

  useEffect(() => {
    if (!open) return;
    setName(initial?.name ?? "");
    setDescription(initial?.description ?? "");
    setUrl(initial?.url ?? "");
    setFormErr("");
  }, [open, initial]);

  const pending = busy || submitting;

  async function handleSubmit(event: FormEvent) {
    event.preventDefault();
    if (pending) return;
    setFormErr("");
    const endpoint: GatewayEndpoint = {
      name: name.trim(),
      description: description.trim(),
      url: url.trim(),
    };
    const issue = validateGatewayEndpoint(endpoint);
    if (issue) {
      setFormErr(issueMessage(issue, tr));
      return;
    }
    setSubmitting(true);
    try {
      await onSubmit(endpoint);
    } catch (error) {
      setFormErr(error instanceof Error ? error.message : tr("resourcesSaveFailed"));
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <Drawer
      open={open}
      onOpenChange={(next) => {
        if (!next && !pending) onClose();
      }}
      title={tr(initial ? "resourcesEditEndpointTitle" : "resourcesNewEndpointTitle")}
      footer={
        <>
          <Button type="button" variant="ghost" onClick={onClose} disabled={pending}>
            {ta("cancel")}
          </Button>
          <Button
            type="submit"
            form="console-endpoint-form"
            variant="primary"
            loading={pending}
            disabled={pending}
            data-testid="save-gateway-endpoint"
          >
            {pending ? ta("saving") : ta("save")}
          </Button>
        </>
      }
    >
      {formErr ? (
        <div
          role="alert"
          className="mb-3 rounded-control border border-danger-border bg-danger-subtle px-3 py-1.5 text-[13px] text-danger"
        >
          {formErr}
        </div>
      ) : null}
      <form
        id="console-endpoint-form"
        onSubmit={handleSubmit}
        noValidate
        className="space-y-4"
        data-testid="console-endpoint-form"
      >
        <Input
          id="console-endpoint-name"
          label={tr("resourcesEndpointNameLabel")}
          placeholder={tr("resourcesEndpointNamePlaceholder")}
          value={name}
          onChange={(event) => setName(event.target.value)}
          aria-invalid={Boolean(formErr)}
        />
        <div className="flex flex-col gap-1.5">
          <label
            htmlFor="console-endpoint-description"
            className="text-[12px] font-medium text-secondary"
          >
            {tr("resourcesEndpointDescriptionLabel")}
          </label>
          <textarea
            id="console-endpoint-description"
            rows={3}
            value={description}
            onChange={(event) => setDescription(event.target.value)}
            placeholder={tr("resourcesEndpointDescriptionPlaceholder")}
            aria-invalid={Boolean(formErr)}
            className="rounded-control border border-hairline bg-panel p-2.5 text-[14px] text-primary placeholder:text-tertiary focus:border-accent focus:outline-none"
          />
        </div>
        <Input
          id="console-endpoint-url"
          label={tr("resourcesEndpointUrlLabel")}
          placeholder={tr("resourcesEndpointUrlPlaceholder")}
          value={url}
          onChange={(event) => setUrl(event.target.value)}
          spellCheck={false}
          aria-invalid={Boolean(formErr)}
        />
      </form>
    </Drawer>
  );
}
