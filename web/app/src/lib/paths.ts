// SPDX-License-Identifier: AGPL-3.0-only

/**
 * Whether path is a path on this site, so that redirecting to it cannot send
 * people elsewhere: "/console" yes; "//evil.example" and "https://…" no.
 */
export function isLocalPath(path: string): boolean {
  return path.startsWith("/") && !path.startsWith("//") && !path.startsWith("/\\");
}

/**
 * Where sign-in sends people afterwards: a local path other than the
 * sign-in page itself, or undefined for the console's start page.
 */
export function afterSignIn(path: unknown): string | undefined {
  if (typeof path !== "string" || !isLocalPath(path)) return undefined;
  const pathname = path.split(/[?#]/, 1)[0];
  return pathname === "/sign-in" || pathname?.startsWith("/sign-in/") ? undefined : path;
}
