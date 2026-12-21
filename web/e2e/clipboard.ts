import type { BrowserContext } from "@playwright/test";

export async function grantClipboardAccess(context: BrowserContext, browserName: string, origin: string) {
  // WebKit grants read access and relies on the actual click for write activation.
  const permissions = browserName === "webkit" ? ["clipboard-read"] : ["clipboard-read", "clipboard-write"];
  await context.grantPermissions(permissions, { origin });
}
