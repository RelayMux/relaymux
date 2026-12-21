import { useState } from "react";
import { Button, Input } from "@/components/ui";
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
      {error ? <p role="alert" className="text-[13px] text-arco-danger-6">{error}</p> : null}
    </div>
  );
}

export function GuardrailsCategoryPicker({
  id, value, categories, disabled, readOnly, onChange, onCreate,
}: {
  id: string;
  value: string;
  categories: string[];
  disabled?: boolean;
  readOnly?: boolean;
  onChange: (category: string) => void;
  onCreate: (category: string) => Promise<void>;
}) {
  const ta = useAdminText();
  const options = value && !categories.includes(value) ? [...categories, value] : categories;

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
          disabled={disabled}
          onChange={onChange}
        >
          <SelectOption value="">{ta("guardrailsCategoryNone")}</SelectOption>
          {options.map((category) => <SelectOption key={category} value={category}>{category}</SelectOption>)}
        </Select>
      ) : <p className="text-[13px] text-arco-text-2">{ta("guardrailsCategoryPickerEmpty")}</p>}
      <GuardrailsCategoryInput id={id + "-new"} disabled={disabled} onCreate={async (category) => {
        await onCreate(category);
        onChange(category);
      }} />
    </div>
  );
}
