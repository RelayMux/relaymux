import { expect, type Locator, type Page } from "@playwright/test";

/**
 * Chooses an option from the rendered combobox listbox.
 */
export async function chooseSelectOption(
  page: Page,
  combobox: Locator,
  optionName: string | RegExp,
): Promise<void> {
  await expect(combobox).toHaveAttribute("role", "combobox");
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
