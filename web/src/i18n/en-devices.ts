export const devicesEn = {
  "devices.title": "Active Sessions",
  "devices.description":
    "Devices currently signed in to this account. Revoking a session signs it out immediately.",
  "devices.loading": "Loading active sessions...",
  "devices.loadFailed": "Failed to load active sessions.",
  "devices.empty": "No active sessions.",
  "devices.listAria": "Active sessions",
  "devices.current": "Current session",
  "devices.unknownDevice": "Unknown device",
  "devices.unknownIp": "Unknown IP",
  "devices.ipLabel": "IP",
  "devices.signedInLabel": "Signed in",
  "devices.expiresLabel": "Expires",
  "devices.refresh": "Refresh",
  "devices.refreshAria": "Refresh active sessions",
  "devices.revoke": "Revoke",
  "devices.revokeAria": "Revoke session {device}",
  "devices.revokeOthers": "Sign out other sessions",
  "devices.revokeOthersAria": "Sign out all other sessions",
  "devices.revokedMsg": "Session revoked.",
  "devices.revokeFailed": "Failed to revoke session.",
  "devices.revokedOthersMsg": "Signed out {count} other session(s).",
  "devices.revokeOthersFailed": "Failed to sign out other sessions.",
} as const;

export type DevicesKey = keyof typeof devicesEn;
