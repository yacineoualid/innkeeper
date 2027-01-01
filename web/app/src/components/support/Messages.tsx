// SPDX-License-Identifier: AGPL-3.0-only

import { type Timestamp, timestampDate } from "@bufbuild/protobuf/wkt";
import { cx } from "@innkeeper/ui";
import { StickyNote } from "lucide-react";
import { Fragment, type ReactNode } from "react";
import { atWhen } from "../../lib/glance.ts";

/** Whose words a message has, seen from whoever reads it. */
export type From = "me" | "them" | "note";

/** The sign of whoever wrote it: a door for those who answer, and a circle for whoever asks. */
const signs: Record<From, string> = {
  me: "rounded-t-full rounded-b-md bg-primary text-on-primary",
  them: "rounded-full bg-primary-soft text-primary-fg",
  note: "rounded-md bg-track text-fg-muted",
};

/** What was written in a ticket, from the first to the last. */
export function Messages({ children }: { children: ReactNode }) {
  return (
    <ol aria-label="What was written" className="flex flex-col gap-5 text-sm">
      {children}
    </ol>
  );
}

export function Message({
  from,
  name,
  about,
  at,
  text,
  links = false,
  children,
}: {
  from: From;
  name: string;
  /** Says who that is, such as "note" or the host. */
  about?: string;
  at: Timestamp | undefined;
  text: string;
  /**
   * Whether addresses in it can be clicked. Not in what strangers write: a click of the staff opens it
   * in the browser in which they are signed in.
   */
  links?: boolean;
  /** What else there is to say about it. */
  children?: ReactNode;
}) {
  return (
    <li className={cx("flex gap-3", from === "note" && "-mx-2 rounded-lg bg-track px-2 py-2.5")}>
      <span
        aria-hidden
        className={cx("grid size-9 shrink-0 place-items-center font-semibold", signs[from])}
      >
        {from === "note" ? <StickyNote size={17} /> : (name || "?").charAt(0).toUpperCase()}
      </span>
      <div className="flex min-w-0 flex-1 flex-col gap-1.5">
        <p className="flex flex-wrap items-baseline gap-x-2 text-fg-muted">
          <span className="font-semibold [overflow-wrap:anywhere] text-fg">{name}</span>
          {about && <span>{about}</span>}
          <span>{at && atWhen(timestampDate(at))}</span>
        </p>
        {text ? (
          <p className="[overflow-wrap:anywhere] whitespace-pre-line">
            {links ? <Linked text={text} /> : text}
          </p>
        ) : (
          <p className="text-fg-muted">Without words.</p>
        )}
        {children}
      </div>
    </li>
  );
}

const address = /https?:\/\/[^\s<>"]+/g;

/** A text whose web addresses can be clicked. What is not part of one, such as the last dot, is not. */
export function Linked({ text }: { text: string }) {
  const parts: { at: number; url: string }[] = [];
  for (const m of text.matchAll(address)) {
    parts.push({ at: m.index, url: m[0].replace(/[.,;:!?)\]}'’»]+$/, "") });
  }
  let done = 0;
  return (
    <>
      {parts.map(({ at, url }) => {
        const before = text.slice(done, at);
        done = at + url.length;
        return (
          <Fragment key={at}>
            {before}
            <a
              href={url}
              target="_blank"
              rel="noreferrer"
              className="break-all underline underline-offset-4"
            >
              {url}
            </a>
          </Fragment>
        );
      })}
      {text.slice(done)}
    </>
  );
}
