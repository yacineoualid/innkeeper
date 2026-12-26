// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type ListMailRecordsResponse,
  type MailDomain,
  type MailRecord,
  MailRecordPurpose,
  MailRecordState,
  MailService,
  MailUse,
} from "@innkeeper/api";
import { Badge, Button, Card, Notice } from "@innkeeper/ui";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { describeRecordState, isNeeded, recordPurposes } from "../../lib/mail.ts";
import { CopyField } from "./CopyField.tsx";
import { SectionLink } from "./ProjectNav.tsx";

/** Where a domain's mail goes, and the records that it needs for that. */
export function MailRecords({
  domain: d,
  canManage,
  onChange,
}: {
  domain: MailDomain;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const records = useQuery(
    MailService.method.listMailRecords,
    { domainId: d.id },
    // It asks the DNS eight questions, so not all the time.
    { refetchOnWindowFocus: false, retry: false },
  );
  const [busy, setBusy] = useState<"look" | "mx" | "spf">();
  const [asking, setAsking] = useState(false);
  const [error, setError] = useState<string>();
  const client = createClient(MailService, transport);

  async function run(what: "look" | "mx" | "spf", work: () => Promise<unknown>) {
    setBusy(what);
    setError(undefined);
    try {
      await work();
      await Promise.all([records.refetch(), onChange()]);
      setAsking(false);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(undefined);
    }
  }

  const data = records.data;
  const of = (p: MailRecordPurpose) => data?.records.find((r) => r.purpose === p);
  const mx = of(MailRecordPurpose.MX);
  const spf = of(MailRecordPurpose.SPF);
  const inTheWay = !!mx && mx.inTheWay.length > 0;
  const now = d.foundServers.join(", ");
  return (
    <Card title={d.use === MailUse.USED ? "Its mail comes here" : "Let its mail come here"}>
      <div className="flex flex-col gap-4">
        {d.use === MailUse.NO_LONGER && (
          <Notice tone="warning">
            The mail of {d.name} came here, and {now ? `goes to ${now} now` : "goes nowhere now"}.
            What is sent from here to its addresses goes there, too. What is in the mailboxes stays.
          </Notice>
        )}
        {d.use === MailUse.NOT_YET && (
          <p>
            {now ? (
              <>
                Its mail goes to <span className="wrap-anywhere">{now}</span> now. Make all
                mailboxes first, and then let it come here.
              </>
            ) : (
              "Nobody finds where its mail goes yet."
            )}
          </p>
        )}
        {inTheWay &&
          canManage &&
          (asking ? (
            <section
              aria-label="Let the mail come here"
              className="flex flex-col gap-3 rounded-md border border-line p-4"
            >
              <p>
                From then on, new mail for {d.name} arrives here, and is refused where there is no
                mailbox and no address for it. It takes up to an hour until everybody knows. Mail
                that is in the old mailboxes stays there: move it with a mail program that has both.
              </p>
              <p className="text-fg-muted">
                What goes is <span className="wrap-anywhere">{mx.inTheWay.join(", ")}</span> The
                history of the domain's records can bring it back.
              </p>
              <div className="flex flex-wrap gap-2">
                <Button
                  variant="primary"
                  busy={busy === "mx"}
                  onClick={() =>
                    void run("mx", () =>
                      client.changeMailRecords({
                        domainId: d.id,
                        mx: true,
                        spf: (spf?.inTheWay.length ?? 0) > 0,
                      }),
                    )
                  }
                >
                  Let it come here
                </Button>
                <Button disabled={!!busy} onClick={() => setAsking(false)}>
                  Not now
                </Button>
              </div>
            </section>
          ) : (
            <div>
              <Button variant="primary" onClick={() => setAsking(true)}>
                Let the mail come here…
              </Button>
            </div>
          ))}
        {records.isPending && <p className="text-fg-muted">Looking for its records…</p>}
        {records.error && <Notice tone="danger">{errorMessage(records.error)}</Notice>}
        {data && (
          <Records
            domain={d}
            data={data}
            onAddSpf={
              canManage
                ? () =>
                    void run("spf", () =>
                      client.changeMailRecords({ domainId: d.id, spf: true, mx: false }),
                    )
                : undefined
            }
            busy={busy === "spf"}
          />
        )}
        {error && <Notice tone="danger">{error}</Notice>}
        <div className="flex flex-wrap items-center gap-3">
          {canManage && (
            <Button
              busy={busy === "look"}
              onClick={() => void run("look", () => client.lookAtMailDomain({ domainId: d.id }))}
            >
              Look again
            </Button>
          )}
          <p className="text-xs text-fg-muted">
            {d.lookedAt
              ? `Innkeeper last looked where its mail goes ${formatTime(d.lookedAt)}, and does so by itself.`
              : "Innkeeper is about to look where its mail goes."}
          </p>
        </div>
      </div>
    </Card>
  );
}

function Records({
  domain: d,
  data,
  onAddSpf,
  busy,
}: {
  domain: MailDomain;
  data: ListMailRecordsResponse;
  onAddSpf?: () => void;
  busy: boolean;
}) {
  const good = (r: MailRecord) => r.state === MailRecordState.THERE;
  const main = data.records.filter(isNeeded);
  const more = data.records.filter((r) => !isNeeded(r));
  const missing = data.records.filter((r) => !good(r));
  const item = (r: MailRecord) => (
    <RecordItem
      key={r.purpose}
      record={r}
      zone={data.zone}
      zoneUsed={data.zoneUsed}
      onAddSpf={onAddSpf}
      busy={busy}
    />
  );
  return (
    <div className="flex flex-col gap-3">
      <p>
        {missing.length === 0 ? (
          "All records are there."
        ) : data.zone ? (
          <>
            The DNS of {data.zone} is here, so Innkeeper keeps these records by itself, beside your
            own under <SectionLinkToDomains projectId={d.projectId} />.
            {!data.zoneUsed && (
              <strong className="font-medium">
                {" "}
                They have no effect until {data.zone} leads here.
              </strong>
            )}
          </>
        ) : (
          <>
            The DNS of {d.name} is at another provider. Enter there what is missing below. The first
            four matter: without them, others refuse your mail or take it for spam.
          </>
        )}
      </p>
      <ul aria-label="Records for mail" className="divide-y divide-line">
        {main.map(item)}
      </ul>
      <details>
        <summary className="cursor-pointer text-sm underline-offset-4 hover:underline">
          For mail programs: {more.filter(good).length} of {more.length} found
        </summary>
        <ul aria-label="Records for mail programs" className="divide-y divide-line">
          {more.map(item)}
        </ul>
      </details>
    </div>
  );
}

function SectionLinkToDomains({ projectId }: { projectId: string }) {
  return (
    <SectionLink projectId={projectId} section="domains">
      Domains
    </SectionLink>
  );
}

function RecordItem({
  record: r,
  zone,
  zoneUsed,
  onAddSpf,
  busy,
}: {
  record: MailRecord;
  zone: string;
  zoneUsed: boolean;
  onAddSpf?: () => void;
  busy: boolean;
}) {
  const { label, about } = recordPurposes[r.purpose];
  const state = describeRecordState(r.state);
  const there = r.state === MailRecordState.THERE;
  const isSpf = r.purpose === MailRecordPurpose.SPF;
  const own = r.inTheWay.length > 0;
  return (
    <li className="flex flex-col gap-2 py-3">
      <div className="flex flex-wrap items-center gap-2">
        <h4 className="font-medium">{label}</h4>
        <Badge tone={state.tone}>{state.label}</Badge>
      </div>
      {!there && (
        <>
          <p className="text-fg-muted">{about}</p>
          {r.found.length > 0 && (
            <p className="text-fg-muted">
              Others find <span className="font-mono text-xs break-all">{r.found.join(", ")}</span>
              {isSpf ? ", which does not let all mail from here go out." : "."}
            </p>
          )}
          {zone && r.byItself && (
            <p>
              Innkeeper has set it.{" "}
              {zoneUsed
                ? "Others see it within an hour."
                : `Others see it once ${zone} leads here.`}
            </p>
          )}
          {zone && own && r.purpose !== MailRecordPurpose.MX && (
            <div className="flex flex-col gap-2">
              <p>
                A record of your own is in its place:{" "}
                <span className="font-mono text-xs break-all">{r.inTheWay.join(", ")}</span>.
              </p>
              {isSpf && onAddSpf && (
                <div>
                  <Button busy={busy} onClick={onAddSpf}>
                    Add what is missing
                  </Button>
                </div>
              )}
            </div>
          )}
          {!zone && (
            <div className="flex max-w-2xl flex-col gap-2">
              <CopyField
                caption={`${r.type} record, name`}
                label={`Name of the ${r.type} record`}
                value={r.name}
              />
              <CopyField
                caption={isSpf && r.found.length > 0 ? "Change its value to" : "Value"}
                label={
                  isSpf && r.found.length > 0
                    ? "New value of the TXT record that is there"
                    : `Value of the ${r.type} record`
                }
                value={r.data}
              />
            </div>
          )}
        </>
      )}
    </li>
  );
}
