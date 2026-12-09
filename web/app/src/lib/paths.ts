// SPDX-License-Identifier: AGPL-3.0-only

/**
 * Whether path is a path on this site, so that redirecting to it cannot send
 * people elsewhere: "/console" yes; "//evil.example" and "https://…" no.
 */
export function isLocalPath(path: string): boolean {
  return path.startsWith("/") && !path.startsWith("//") && !path.startsWith("/\\");
}
