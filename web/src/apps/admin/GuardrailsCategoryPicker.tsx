import { X } from "lucide-react";
import { useState } from "react";
import { Badge, Button, Input } from "@/components/ui";
import { Select, SelectOption } from "@/components/ui/form-controls";
import { ApiError } from "@/lib/api";
import { useAdminText } from "./i18n";

export function GuardrailsCategoryInput({
  id, disabled, onCreate,
}: {
  id: string;
  disabled?: boolean;
  onCreate: (category: string) => Promise<void>;
}) {
  const ta = useAdminText();
  const [draft, setDraft] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  async function addCategory() {
    const category = draft.trim();
    if (!category || busy || disabled) return;
    setBusy(true);
    setError("");
    try {
      await onCreate(category);
      setDraft("");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : ta("guardrailsSaveFailed"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="min-w-0 space-y-2">
      <div className="flex flex-wrap items-end gap-2">
        <Input
          id={id}
          label={ta("guardrailsNewCategory")}
          value={draft}
          disabled={busy || disabled}
          onChange={(event) => setDraft(event.target.value)}
          onKeyDown={(event) => {
            if (event.key !== "Enter" || event.nativeEvent.isComposing) return;
            event.preventDefault();
            void addCategory();
          }}
        />
        <Button type="button" variant="secondary" disabled={disabled || !draft.trim()} loading={busy} onClick={() => void addCategory()}>
          {ta("guardrailsAddCategory")}
        </Button>
      </div>
      {error ? <p role="alert" className="text-[13px] text-negative-fg">{error}</p> : null}
    </div>
  );
}

export function GuardrailsCategoryPicker({
  id, value, categories, savedCategory, disabled, readOnly, onChange, onCreate, onDelete,
}: {
  id: string;
  value: string;
  categories: string[];
  savedCategory?: string;
  disabled?: boolean;
  readOnly?: boolean;
  onChange: (category: string) => void;
  onCreate: (category: string) => Promise<void>;
  onDelete?: (category: string) => Promise<void>;
}) {
  const ta = useAdminText();
  const [removing, setRemoving] = useState<string | null>(null);
  const [deleteError, setDeleteError] = useState("");
  const options = value && !categories.includes(value) ? [...categories, value] : categories;

  async function handleDelete(category: string) {
    if (!onDelete || disabled || removing) return;
    setRemoving(category);
    setDeleteError("");
    try {
      await onDelete(category);
      if (value === category && category !== savedCategory) onChange("");
    } catch (err) {
      setDeleteError(err instanceof ApiError ? err.message : ta("guardrailsSaveFailed"));
    } finally {
      setRemoving(null);
    }
  }

  if (readOnly) {
    return <Input id={id} label={ta("categoryLabel")} value={value} readOnly />;
  }

  return (
    <div className="space-y-3">
      {options.length ? (
        <Select
          id={id}
          label={ta("categoryLabel")}
          value={value}
          disabled={disabled || Boolean(removing)}
          onChange={onChange}
        >
          <SelectOption value="">{ta("guardrailsCategoryNone")}</SelectOption>
          {options.map((category) => <SelectOption key={category} value={category}>{category}</SelectOption>)}
        </Select>
      ) : <p className="text-[13px] text-fg-2">{ta("guardrailsCategoryPickerEmpty")}</p>}
      {categories.length > 0 && onDelete ? (
        <div className="space-y-1.5">
          <p className="text-[12px] text-fg-2">{ta("guardrailsCategoryPresetsHint")}</p>
          <div className="flex max-h-24 flex-wrap items-center gap-1.5 overflow-y-auto">
            {categories.map((category) => (
              <Badge key={category} className="max-w-full" tone={category === value ? "accent" : "neutral"}>
                <span className="inline-flex max-w-full items-center gap-1">
                  <span className="break-all">{category}</span>
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    aria-disabled={disabled || Boolean(removing)}
                    aria-label={ta("ariaDeleteName").replace("{name}", category)}
                    data-testid="delete-category-preset"
                    onClick={async (event) => {
                      const button = event.currentTarget;
                      await handleDelete(category);
                      requestAnimationFrame(() => {
                        if (!button.isConnected && document.activeElement === document.body) {
                          document.getElementById(id + "-new")?.focus();
                        }
                      });
                    }}
                  >
                    <X aria-hidden="true" className="h-3 w-3" />
                  </Button>
                </span>
              </Badge>
            ))}
          </div>
        </div>
      ) : null}
      {deleteError ? <p role="alert" className="text-[12px] text-negative-fg">{deleteError}</p> : null}
      <GuardrailsCategoryInput id={id + "-new"} disabled={disabled || Boolean(removing)} onCreate={async (category) => {
        await onCreate(category);
        onChange(category);
      }} />
    </div>
  );
}
