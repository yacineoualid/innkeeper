// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { useQuery } from "@connectrpc/connect-query";
import {
  HelpPageService,
  HelpService,
  type MyTicket,
  NewsService,
  StatusService,
  TicketState,
} from "@innkeeper/api";
import {
  Button,
  buttonClasses,
  Card,
  Columns,
  cx,
  Notice,
  PageHead,
  Thing,
  Things,
  textLink,
  thingLink,
} from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { capital, dayIn } from "../../../lib/format.ts";
import { atWhen } from "../../../lib/glance.ts";
import { myStates } from "../../../lib/support.ts";
import { StatusNotices } from "../../answers/Status.tsx";
import { helpLanguage } from "../Pages.tsx";
import { Ask } from "./Ask.tsx";

/** Asking the host for help, and what one has asked (ADR-0054 and ADR-0082). */
export function Help() {
  const help = useQuery(HelpService.method.readHelp, {});
  const mine = useQuery(HelpService.method.listMyTickets, {}, { refetchInterval: 60_000 });
  const error = help.error ?? mine.error;
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!help.data || !mine.data) return <p className="text-fg-muted">Loading…</p>;
  const { offered, places, host, address } = help.data;
  return (
    <div className="flex flex-col gap-6">
      <PageHead title="Help">
        {!offered && `Nobody answers here any more. Write to ${address || host || "your host"}.`}
      </PageHead>
      {/* What is wrong and known already need not be asked. */}
      <StatusNotices />
      <Columns
        beside={
          <>
            <OnlyMe />
            <LatestNews />
            <ReadOrWrite address={offered ? address : ""} />
          </>
        }
      >
        {offered && <Ask places={places} host={host} />}
        <Questions tickets={mine.data.tickets} />
      </Columns>
    </div>
  );
}

/** How many of those that are closed stand there at first. */
const closedAtFirst = 5;

function Questions({ tickets }: { tickets: MyTicket[] }) {
  const [all, setAll] = useState(false);
  const open = tickets.filter((t) => t.state !== TicketState.CLOSED);
  const closed = tickets.filter((t) => t.state === TicketState.CLOSED);
  const shown = [...open, ...(all ? closed : closed.slice(0, closedAtFirst))];
  const more = tickets.length - shown.length;
  return (
    <section aria-label="Your questions" className="flex flex-col gap-3">
      <h2 className="text-lg font-semibold">Your questions</h2>
      {tickets.length === 0 ? (
        <p className="rounded-xl border border-line bg-surface p-5 text-sm text-fg-muted">
          You have not asked anything yet. What you ask, and what you are answered, stands here.
        </p>
      ) : (
        <Things label="Your questions">
          {shown.map((t) => (
            <Thing
              key={t.id}
              opens
              title={
                <Link
                  to="/panel/help/$ticketId"
                  params={{ ticketId: t.id }}
                  className={cx(thingLink, t.state === TicketState.CLOSED && "font-medium")}
                >
                  {t.subject}
                </Link>
              }
              aside={<State state={t.state} />}
            >
              {[
                t.changedAt && capital(atWhen(timestampDate(t.changedAt))),
                t.about && `about ${t.about}`,
                !t.mine && t.askedBy && `asked by ${t.askedBy}`,
              ]
                .filter(Boolean)
                .join(", ")}
            </Thing>
          ))}
        </Things>
      )}
      {more > 0 && (
        <div>
          <Button size="sm" variant="ghost" onClick={() => setAll(true)}>
            Show {more} more
          </Button>
        </div>
      )}
    </section>
  );
}

const looks: Record<TicketState, string> = {
  [TicketState.UNSPECIFIED]: "",
  [TicketState.OPEN]: "text-info-fg",
  [TicketState.ANSWERED]: "text-success-fg",
  [TicketState.CLOSED]: "text-fg-muted",
};

function State({ state }: { state: TicketState }) {
  return (
    <span className={cx("flex items-center gap-2 sm:justify-end", looks[state])}>
      <span aria-hidden className="size-2 shrink-0 rounded-full bg-current" />
      {myStates[state].label}
    </span>
  );
}

/** Whether others have the same trouble, as far as the status page knows it. */
function OnlyMe() {
  const status = useQuery(
    StatusService.method.readStatus,
    {},
    { retry: false, refetchInterval: 60_000 },
  ).data;
  if (!status?.shown) return null;
  const wrong = status.entries.some((e) => e.concernsYou);
  return (
    <Card title="Is it only me?">
      <div className="flex flex-col gap-1.5 text-sm">
        <p className="flex items-center gap-2.5 font-medium">
          <span
            aria-hidden
            className={cx("size-2.5 shrink-0 rounded-full", wrong ? "bg-warning" : "bg-success")}
          />
          {wrong ? "No. Something is on at your host" : "Everything runs, as far as we know"}
        </p>
        <p className="text-fg-muted">
          <a href={status.url} className={textLink}>
            The status page
          </a>{" "}
          also works when this one does not.
        </p>
      </div>
    </Card>
  );
}

/** The latest that the host had to tell. */
function LatestNews() {
  const news = useQuery(NewsService.method.listNews, { language: helpLanguage() }, { retry: false })
    .data?.news;
  const last = news?.[0];
  if (!last) return null;
  return (
    <Card title="News">
      <div className="flex flex-col gap-3 text-sm">
        <div lang={last.language}>
          <p className="font-medium [overflow-wrap:anywhere]">{last.title}</p>
          {last.shownFrom && (
            <p lang="en" className="text-fg-muted">
              {dayIn(timestampDate(last.shownFrom))}
            </p>
          )}
        </div>
        <p>
          <Link to="/panel/news" className={textLink}>
            {news.length === 1 ? "Read it" : "All news"}
          </Link>
        </p>
      </div>
    </Card>
  );
}

/** For those who would rather look for themselves, or write an email. */
function ReadOrWrite({ address }: { address: string }) {
  const pages = useQuery(
    HelpPageService.method.listHelpPages,
    { language: helpLanguage() },
    { retry: false },
  ).data?.pages.length;
  if (!pages && !address) return null;
  return (
    <Card title={pages ? (address ? "Rather read, or write" : "Rather read") : "Rather write"}>
      <div className="flex flex-col gap-3 text-sm">
        <p className="text-fg-muted">
          {pages ? "All help pages, by subject." : ""}
          {address && (
            <>
              {pages ? " Or write to " : "Write to "}
              <a href={`mailto:${address}`} className={cx(textLink, "[overflow-wrap:anywhere]")}>
                {address}
              </a>
              .
            </>
          )}
        </p>
        {!!pages && (
          <div>
            <a href={`/store/help?language=${helpLanguage()}`} className={buttonClasses({})}>
              Look through the help pages
            </a>
          </div>
        )}
      </div>
    </Card>
  );
}
