// SPDX-License-Identifier: AGPL-3.0-only

import { execFileSync } from "node:child_process";
import { settings } from "./settings.ts";

/** Whether IK_SYSTEM_CHECK is set, so the tests can check the server. */
export const canCheckSystem = settings.systemCheck !== "";

/**
 * Runs test/server/account.sh with the given arguments through
 * IK_SYSTEM_CHECK and returns what it printed. It throws with the script's
 * output when a check fails.
 */
export function systemCheck(...args: string[]): string {
  // Long enough for the edge to get a certificate and for the attacks, some
  // of which wait for the agent to look again, to run.
  return systemCheckFor(5, ...args);
}

/** systemCheck for what may take some minutes more. */
export function systemCheckFor(minutes: number, ...args: string[]): string {
  return run("account.sh", settings.systemCheck, minutes, args);
}

/** Runs test/server/second.sh through IK_SECOND_SERVER, as systemCheck does. */
export function secondServer(...args: string[]): string {
  return run("second.sh", settings.secondServer, 8, args);
}

function run(name: string, how: string, minutes: number, args: string[]): string {
  const [command, ...prefix] = how.split(/\s+/);
  if (!command) throw new Error(`there is no way to run ${name}`);
  try {
    return execFileSync(command, [...prefix, ...args], {
      encoding: "utf8",
      stdio: ["ignore", "pipe", "pipe"],
      timeout: minutes * 60_000,
    });
  } catch (e) {
    const out = e as { stdout?: string; stderr?: string; message: string };
    throw new Error(
      `${name} ${args.join(" ")} failed:\n${out.stdout ?? ""}${out.stderr ?? ""}`.trim() ||
        out.message,
    );
  }
}
