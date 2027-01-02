// SPDX-License-Identifier: AGPL-3.0-only

import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { cx } from "@innkeeper/ui";
import { Fragment, type ReactNode } from "react";
import { formatTime } from "../../lib/format.ts";

/** Whose words a message has, seen from whoever reads it. */
export type From = "me" | "them" | "note";

const looks: Record<From, string> = {
  me: "border-line bg-canvas",
  them: "border-line bg-surface",
  note: "border-warning bg-warning-soft",
};

/** What was written in a ticket, from the first to the last. */
export function Messages({ children }: { children: ReactNode }) {
  return (
    <ol aria-label="What was written" className="flex flex-col gap-3">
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
    <li className={cx("flex flex-col gap-1.5 rounded-lg border p-4 text-sm", looks[from])}>
      <p className="flex flex-wrap items-baseline gap-x-2 text-fg-muted">
        <span className="font-medium break-words text-fg">{name}</span>
        {about && <span>{about}</span>}
        <span>{formatTime(at)}</span>
      </p>
      {text ? (
        <p className="whitespace-pre-line break-words">{links ? <Linked text={text} /> : text}</p>
      ) : (
        <p className="text-fg-muted">Without words.</p>
      )}
      {children}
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
