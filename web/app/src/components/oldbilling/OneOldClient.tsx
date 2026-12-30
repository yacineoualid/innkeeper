// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate, timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  OldBillingService,
  type OldClient,
  type OldMeant,
  OldQuestion,
  type OldThing,
  OldThingKind,
  OldWord,
} from "@innkeeper/api";
import { Badge, Button, Field, Notice, SelectField } from "@innkeeper/ui";
import { keepPreviousData } from "@tanstack/react-query";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDay } from "../../lib/format.ts";
import { oldAmount, oldThings, oldWords } from "../../lib/oldBilling.ts";
import { useAction } from "../domains/useAction.ts";

/** One client with all that they have, and what somebody has to say about it. */
export function OneOldClient({
  number,
  canManage,
  onChange,
}: {
  number: bigint;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const { data, error, refetch } = useQuery(
    OldBillingService.method.readOldClient,
    { number },
    { placeholderData: keepPreviousData },
  );
  if (!data?.client) {
    return error ? (
      <Notice tone="danger">{errorMessage(error)}</Notice>
    ) : (
      <p className="text-fg-muted">Loading…</p>
    );
  }
  const c = data.client;
  const again = () => Promise.all([refetch(), onChange()]);
  const besides = [
    data.users > 1 && `${data.users} people can sign in there`,
    data.contacts > 0 && `${data.contacts} ${data.contacts === 1 ? "contact" : "contacts"}`,
    data.tickets > 0 && `${data.tickets} ${data.tickets === 1 ? "ticket" : "tickets"}`,
  ].filter(Boolean);
  return (
    <section
      aria-label={c.name}
      className="flex flex-col gap-4 rounded-md border border-line p-3 text-sm"
    >
      {canManage && c.word !== OldWord.MOVED && (
        <Who client={c} meant={data.customers} onChange={again} />
      )}
      {data.things.length === 0 ? (
        <p className="text-fg-muted">They have nothing any more.</p>
      ) : (
        <ul aria-label={`What ${c.name} has`} className="divide-y divide-line">
          {data.things.map((t) => (
            <Thing
              key={`${t.kind} ${t.number}`}
              thing={t}
              currency={c.currency}
              canManage={canManage}
              onChange={again}
            />
          ))}
        </ul>
      )}
      {besides.length > 0 && <p className="text-fg-muted">Besides: {besides.join(", ")}.</p>}
    </section>
  );
}

/** Who the client is here. */
function Who({
  client: c,
  meant,
  onChange,
}: {
  client: OldClient;
  meant: OldMeant[];
  onChange: () => Promise<unknown>;
}) {
  const service = createClient(OldBillingService, useTransport());
  const { busy, error, run } = useAction(onChange);
  const value =
    c.word === OldWord.BEHIND ? "behind" : c.customerId || (c.word === OldWord.DECIDE ? "" : "new");
  const decide = (to: string) =>
    void run("who", () =>
      service.decideOldClient({
        number: c.number,
        answer:
          to === "proposed"
            ? { case: undefined }
            : to === "new" || to === "behind"
              ? { case: to, value: true }
              : { case: "customerId", value: to },
      }),
    );
  return (
    <div className="flex max-w-sm flex-col gap-2">
      <SelectField
        label={`Who ${c.name || "this client"} becomes`}
        value={value}
        disabled={busy !== ""}
        onChange={(e) => decide(e.target.value)}
      >
        {value === "" && <option value="">Choose…</option>}
        <option value="new">A new customer</option>
        {meant.length > 0 && (
          <optgroup label="A customer who is here">
            {meant.map((m) => (
              <option key={m.id} value={m.id}>
                {m.name}
              </option>
            ))}
          </optgroup>
        )}
        <option value="behind">Nobody: they stay behind</option>
        <option value="proposed">As Innkeeper proposes</option>
      </SelectField>
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}

const day = (t: OldThing) => (t.next ? timestampDate(t.next).toISOString().slice(0, 10) : "");

function Thing({
  thing: t,
  currency,
  canManage,
  onChange,
}: {
  thing: OldThing;
  currency: string;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const service = createClient(OldBillingService, useTransport());
  const { busy, error, run } = useAction(onChange);
  const [project, setProject] = useState("");
  const [from, setFrom] = useState("");
  const name = t.domain && t.kind !== OldThingKind.DOMAIN ? `${t.name}, ${t.domain}` : t.name;
  const decide = (
    what: string,
    answer?: {
      projectId?: string;
      noProject?: boolean;
      behind?: boolean;
      unbilled?: boolean;
      from?: string;
    },
  ) =>
    void run(what, () =>
      service.decideOldThing({
        kind: t.kind,
        number: t.number,
        answer: answer && {
          ...answer,
          from: answer.from ? timestampFromDate(new Date(`${answer.from}T00:00:00Z`)) : undefined,
        },
      }),
    );
  return (
    <li className="flex flex-col gap-2 py-3 first:pt-0 last:pb-0">
      <p className="flex flex-wrap items-center gap-2">
        <span className="break-words font-medium">{name}</span>
        <Badge tone={oldWords[t.word].tone}>{oldWords[t.word].label}</Badge>
      </p>
      <p className="text-fg-muted">
        {oldThings[t.kind]} {String(t.number)}
        {t.status && t.status !== "Active" && ` · ${t.status} there`}
        {t.price && ` · ${oldAmount(t.price, currency)}, ${t.cycle}`}
        {day(t) && ` · next on ${formatDay(day(t))}`}
        {t.projectName && ` · project ${t.projectName}`}
      </p>
      {t.text && <p className="break-words">{t.text}</p>}
      {canManage && t.question === OldQuestion.PROJECT && (
        <div className="flex flex-wrap items-end gap-3">
          {t.projects.length > 0 && (
            <>
              <div className="min-w-0 basis-56">
                <SelectField
                  label={`Project of ${name}`}
                  value={project}
                  onChange={(e) => setProject(e.target.value)}
                >
                  <option value="">Choose…</option>
                  {t.projects.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                    </option>
                  ))}
                </SelectField>
              </div>
              <Button
                disabled={project === ""}
                busy={busy === "project"}
                onClick={() => decide("project", { projectId: project })}
              >
                It is this one
              </Button>
            </>
          )}
          <Button
            busy={busy === "none"}
            aria-label={`It has no project: ${name}`}
            onClick={() => decide("none", { noProject: true })}
          >
            It has no project
          </Button>
        </div>
      )}
      {canManage && t.question === OldQuestion.FROM && (
        <div className="flex flex-wrap items-end gap-3">
          <div className="basis-44">
            <Field
              label={`Billed from, ${name}`}
              type="date"
              value={from}
              onChange={(e) => setFrom(e.target.value)}
            />
          </div>
          <Button
            disabled={from === ""}
            busy={busy === "from"}
            onClick={() => decide("from", { from })}
          >
            Bill it from then on
          </Button>
          <Button
            busy={busy === "unbilled"}
            aria-label={`It costs nothing: ${name}`}
            onClick={() => decide("unbilled", { unbilled: true })}
          >
            It costs nothing
          </Button>
        </div>
      )}
      {canManage && (
        <div className="flex flex-wrap gap-3">
          {t.answer ? (
            <Button
              size="sm"
              busy={busy === "back"}
              aria-label={`Take my answer back: ${name}`}
              onClick={() => decide("back")}
            >
              Take my answer back
            </Button>
          ) : (
            t.word !== OldWord.BEHIND && (
              <Button
                size="sm"
                busy={busy === "behind"}
                aria-label={`Leave it behind: ${name}`}
                onClick={() => decide("behind", { behind: true })}
              >
                Leave it behind
              </Button>
            )
          )}
        </div>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </li>
  );
}
