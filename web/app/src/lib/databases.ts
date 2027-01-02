// SPDX-License-Identifier: AGPL-3.0-only

import {
  type Database,
  DatabaseEngine,
  DatabasePreset,
  DatabaseState,
  type DatabaseUser,
} from "@innkeeper/api";
import type { Tone } from "@innkeeper/ui";
import { sentence } from "./format.ts";

/**
 * The part of a database's or user's name after the project's name and an
 * underscore: 1 to 32 lowercase letters, digits and underscores (ADR-0023).
 */
export const databaseNamePattern = /^[a-z][a-z0-9_]{0,31}$/;

/** Why name cannot follow the project's prefix, or undefined if it can. */
export function checkDatabaseName(name: string, what: "database" | "user"): string | undefined {
  if (name === "") return `Enter a name for the ${what}.`;
  if (!databaseNamePattern.test(name)) {
    return "Use 1 to 32 lowercase letters, digits and underscores, starting with a letter.";
  }
  return undefined;
}

export const engineLabels: Record<DatabaseEngine, string> = {
  [DatabaseEngine.UNSPECIFIED]: "Unknown",
  [DatabaseEngine.MARIADB]: "MariaDB",
  [DatabaseEngine.POSTGRESQL]: "PostgreSQL",
};

/**
 * The user that comes with a new database. In MariaDB it has the same name, as on cPanel. In PostgreSQL that is the
 * name of the role to which the database belongs.
 */
export function userNameFor(name: string, engine: DatabaseEngine): string {
  if (name === "") return "";
  return engine === DatabaseEngine.POSTGRESQL ? `${name.slice(0, 28)}_app` : name;
}

/** The tool that opens an engine's databases in the browser. */
export const databaseToolLabels: Record<DatabaseEngine, string> = {
  [DatabaseEngine.UNSPECIFIED]: "the tool",
  [DatabaseEngine.MARIADB]: "phpMyAdmin",
  [DatabaseEngine.POSTGRESQL]: "Adminer",
};

export const presetLabels: Record<DatabasePreset, string> = {
  [DatabasePreset.UNSPECIFIED]: "No access",
  [DatabasePreset.ALL]: "All",
  [DatabasePreset.READ_WRITE]: "Read and write",
  [DatabasePreset.READ_ONLY]: "Read only",
};

const states: Record<DatabaseState, { label: string; tone: Tone; detail: string }> = {
  [DatabaseState.UNSPECIFIED]: { label: "Unknown", tone: "neutral", detail: "" },
  [DatabaseState.WAITING]: {
    label: "Waiting",
    tone: "neutral",
    detail: "It is about to be sent to the project's server.",
  },
  [DatabaseState.APPLYING]: {
    label: "Applying",
    tone: "info",
    detail: "Waiting for the server to apply the latest change.",
  },
  [DatabaseState.READY]: { label: "Ready", tone: "success", detail: "" },
  [DatabaseState.DEGRADED]: { label: "Degraded", tone: "warning", detail: "" },
  [DatabaseState.FAILED]: { label: "Failed", tone: "danger", detail: "" },
};

const moving = new Set([DatabaseState.WAITING, DatabaseState.APPLYING]);

/** How often to refresh a project's databases: often while one is being applied. */
export function databaseRefreshInterval(items: Pick<Database, "state">[]): number {
  return items.some((d) => moving.has(d.state)) ? 3_000 : 15_000;
}

/** A label, a tone and a sentence for a database's or user's state. */
export function describeDatabaseState(item: Pick<Database, "state" | "reason" | "message">): {
  label: string;
  tone: Tone;
  detail: string;
} {
  const s = states[item.state] ?? states[DatabaseState.UNSPECIFIED];
  if (item.state === DatabaseState.DEGRADED || item.state === DatabaseState.FAILED) {
    const msg = item.message ? sentence(item.message) : "The server gave no details.";
    return { ...s, detail: item.reason ? `${msg} (${item.reason})` : msg };
  }
  return s;
}

/** A user's grants in words: "alice_shop: All, alice_logs: Read only". */
export function grantsLabel(user: Pick<DatabaseUser, "grants">): string {
  if (user.grants.length === 0) return "No database yet";
  return user.grants.map((g) => `${g.databaseName}: ${presetLabels[g.preset]}`).join(", ");
}

const doing: Record<DatabasePreset, string> = {
  [DatabasePreset.UNSPECIFIED]: "Nothing in",
  [DatabasePreset.ALL]: "Everything in",
  [DatabasePreset.READ_WRITE]: "Reads and writes in",
  [DatabasePreset.READ_ONLY]: "Only reads",
};

/** The same in a sentence: "Everything in alice_shop. Only reads alice_logs and alice_old". */
export function mayDoIn(user: Pick<DatabaseUser, "grants">): string {
  const parts = [DatabasePreset.ALL, DatabasePreset.READ_WRITE, DatabasePreset.READ_ONLY].flatMap(
    (preset) => {
      const names = user.grants.filter((g) => g.preset === preset).map((g) => g.databaseName);
      const last = names.pop();
      if (!last) return [];
      return `${doing[preset]} ${names.length > 0 ? `${names.join(", ")} and ${last}` : last}`;
    },
  );
  return parts.join(". ") || "Gets into none yet";
}

/**
 * A URL for apps that take one, such as DATABASE_URL. It uses 127.0.0.1:
 * clients that read a URL connect over TCP, and some try ::1 first for
 * localhost.
 */
export function connectionUrl(
  engine: DatabaseEngine,
  user: string,
  password: string,
  port: number,
  database?: string,
): string {
  const scheme = engine === DatabaseEngine.POSTGRESQL ? "postgresql" : "mysql";
  return `${scheme}://${user}:${password}@127.0.0.1:${port}/${database ?? ""}`;
}
