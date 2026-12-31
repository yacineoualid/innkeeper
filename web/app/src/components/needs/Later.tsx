// SPDX-License-Identifier: AGPL-3.0-only

import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { NeedService, type OpenNeed } from "@innkeeper/api";
import { Menu, MenuItem, MenuLabel, Sheet } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { AlarmClock } from "lucide-react";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { type Later, laterTimes, urgent, useWhoseNeeds } from "../../lib/needs.ts";
import { useWide } from "../../lib/wide.ts";

/** Puts something away for whoever is signed in, and brings it back. */
export function usePutAway() {
  const transport = useTransport();
  const queries = useQueryClient();
  const resellerId = useWhoseNeeds();
  const [error, setError] = useState<string>();
  async function run(what: () => Promise<unknown>) {
    setError(undefined);
    try {
      await what();
    } catch (e) {
      setError(errorMessage(e));
    }
    // Also if it was settled meanwhile, and so is not there any more.
    await queries.invalidateQueries();
  }
  const needs = createClient(NeedService, transport);
  return {
    error,
    put: (n: OpenNeed, until: Date) =>
      run(() => needs.putNeedAway({ id: n.id, resellerId, until: timestampFromDate(until) })),
    back: (n: OpenNeed) => run(() => needs.bringNeedBack({ id: n.id })),
  };
}

const why = (n: OpenNeed) =>
  urgent(n)
    ? "Somebody is harmed or waits, so it comes back soon."
    : "Only for you. Others still see it.";

/** The clock beside something that waits: when it is to come back. */
export function RemindLater({
  need,
  onChoose,
  lit = false,
}: {
  need: OpenNeed;
  onChoose: (until: Date) => void;
  /** It stands on the lamp. */
  lit?: boolean;
}) {
  const wide = useWide();
  const [open, setOpen] = useState(false);
  const button = (
    <button
      type="button"
      aria-label={`Remind me later: ${need.title}`}
      className={`grid size-11 shrink-0 place-items-center rounded-md focus-visible:outline-2 ${
        lit
          ? "text-on-lamp hover:bg-on-lamp/10 focus-visible:outline-on-lamp"
          : "text-fg-muted hover:bg-track hover:text-fg focus-visible:outline-focus"
      }`}
    >
      <AlarmClock aria-hidden size={21} />
    </button>
  );
  if (wide) {
    return (
      <Menu align="end" trigger={button}>
        <MenuLabel>Remind me</MenuLabel>
        {laterTimes(need).map((t) => (
          <MenuItem key={t.name} onSelect={() => onChoose(t.at)}>
            {t.name}
            <span className="ms-auto ps-6 text-xs text-fg-muted">{t.detail}</span>
          </MenuItem>
        ))}
        <p className="max-w-60 border-t border-line px-3 pt-2 pb-1 text-xs text-fg-muted">
          {why(need)}
        </p>
      </Menu>
    );
  }
  const choose = (t: Later) => {
    setOpen(false);
    onChoose(t.at);
  };
  return (
    <Sheet title="When shall it come back?" open={open} onOpenChange={setOpen} trigger={button}>
      <p className="px-2 pb-2 text-sm text-fg-muted">{need.title}</p>
      <ul className="divide-y divide-line">
        {laterTimes(need).map((t) => (
          <li key={t.name}>
            <button
              type="button"
              onClick={() => choose(t)}
              className="flex min-h-13 w-full items-center justify-between gap-4 rounded-md px-2 text-start font-medium hover:bg-track focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus"
            >
              {t.name}
              <span className="text-sm font-normal text-fg-muted">{t.detail}</span>
            </button>
          </li>
        ))}
      </ul>
      <p className="px-2 pt-2 text-sm text-fg-muted">{why(need)}</p>
    </Sheet>
  );
}
