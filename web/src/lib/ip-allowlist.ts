export function parseAllowedIPsInput(raw: string): string[] {
  return raw.split(/[,\r\n]+/).map((entry) => entry.trim()).filter(Boolean);
}

export function formatAllowedIPsInput(list?: readonly string[]): string {
  return list?.join("\n") ?? "";
}
