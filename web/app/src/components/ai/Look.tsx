// SPDX-License-Identifier: AGPL-3.0-only

import type { AskSaw } from "@innkeeper/api";
import { Spinner } from "@innkeeper/ui";
import { Check, CircleAlert } from "lucide-react";
import { Scrolling } from "./Scrolling.tsx";

export interface Looked {
  id: string;
  title: string;
  /** What it got to see; nothing as long as it looks. */
  seen?: string;
  failed: boolean;
}

/** A look, once the model saw something. */
export function seenIn<T extends Looked>(look: T, saw: AskSaw): T {
  return look.id === saw.id ? { ...look, seen: saw.text, failed: saw.failed } : look;
}

/** Something that the model looked at, with what it got to see. */
export function Look({ look, over }: { look: Looked; over: boolean }) {
  const name = (
    <span className="flex items-center gap-2">
      {look.failed ? (
        <CircleAlert aria-hidden size={14} className="text-warning-fg" />
      ) : look.seen !== undefined ? (
        <Check aria-hidden size={14} className="text-success-fg" />
      ) : (
        !over && <Spinner size={14} />
      )}
      {look.failed ? "Could not look at: " : "Looked at: "}
      {look.title}
    </span>
  );
  if (look.seen === undefined) return <p className="text-sm text-fg-muted">{name}</p>;
  return (
    <details className="text-sm text-fg-muted">
      <summary className="cursor-pointer rounded focus-visible:outline-2 focus-visible:outline-focus">
        <span className="inline-block align-middle">{name}</span>
      </summary>
      <Scrolling label={look.title} className="mt-2 max-h-72">
        {pretty(look.seen)}
      </Scrolling>
    </details>
  );
}

function pretty(text: string): string {
  try {
    return JSON.stringify(JSON.parse(text), null, 2);
  } catch {
    return text;
  }
}
