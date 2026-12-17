import { expect, type Locator, type Page } from "@playwright/test";

/**
 * Opens an Arco Select combobox and chooses an option through the real
 * role="option" listbox popup instead of a native <select>/selectOption call.
 */
export async function chooseSelectOption(
  page: Page,
  combobox: Locator,
  optionName: string | RegExp,
): Promise<void> {
  await expect(combobox).toBeVisible();
  await combobox.click();
  const listbox = page.getByRole("listbox").last();
  await expect(listbox).toBeVisible();
  const option = listbox.getByRole("option", {
    name: optionName,
    exact: typeof optionName === "string",
  });
  await expect(option).toBeVisible();
  await option.click();
  await expect(listbox).toBeHidden();
}
