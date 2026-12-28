// SPDX-License-Identifier: AGPL-3.0-only

import { type Timestamp, timestampDate } from "@bufbuild/protobuf/wkt";
import { useQuery } from "@connectrpc/connect-query";
import { type StatusEntry, StatusService, StatusState } from "@innkeeper/api";
import { Notice } from "@innkeeper/ui";
import { partsOf, statusStates, timesOf } from "../../lib/statusPage.ts";
import { helpLanguage } from "../support/Pages.tsx";

/**
 * What goes on with the servers of whoever is signed in, and what is planned for the next week (ADR-0055,
 * decision 15).
 */
export function StatusNotices() {
  const { data } = useQuery(
    StatusService.method.readStatus,
    {},
    { retry: false, refetchInterval: 60_000 },
  );
  const theirs = data?.entries.filter((e) => e.concernsYou) ?? [];
  if (theirs.length === 0) return null;
  return (
    <>
      {theirs.map((e) => (
        <Notice
          key={e.id}
          tone={e.work ? "info" : e.state === StatusState.AWAY ? "danger" : "warning"}
          title={titleOf(e, data?.now)}
        >
          <p>{timesOf(e)}</p>
          <LastWords entry={e} />
          <p>
            <a href={data?.url} className="underline underline-offset-4">
              Status page
            </a>
          </p>
        </Notice>
      ))}
    </>
  );
}

/** What it is about. The server says what time it is: the reader's clock may be wrong. */
function titleOf(e: StatusEntry, now: Timestamp | undefined): string {
  const what = `${partsOf(e)}: ${statusStates[e.state].label.toLowerCase()}`;
  if (!e.work) return what;
  const comes = e.beganAt && timestampDate(e.beganAt) > (now ? timestampDate(now) : new Date());
  return `${comes ? "Planned work" : "We are working on it"}: ${partsOf(e)}`;
}

/** The last that the staff said, in the language that somebody reads. */
function LastWords({ entry }: { entry: StatusEntry }) {
  const last = entry.words.at(-1);
  const text = last?.texts.find((t) => t.language === helpLanguage()) ?? last?.texts[0];
  if (!text) return null;
  return (
    <p lang={text.language} className="break-words whitespace-pre-line">
      {text.text}
    </p>
  );
}
