// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { OldBillingService, OldOddKind, type OldTrust } from "@innkeeper/api";
import { Button, Card, Notice } from "@innkeeper/ui";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { oldTests } from "../../lib/oldBilling.ts";

/** How far the sums can be believed: what Innkeeper has tested on the host's own data. */
export function OldTrustCard({ trust: t, unbilled }: { trust: OldTrust; unbilled: number }) {
  return (
    <Card
      title="How far you can believe it"
      description="Nobody of us may run WHMCS, so Innkeeper tests on your own bills whether it has understood yours. For the last twelve months, it works them out anew."
    >
      <div className="flex flex-col gap-4">
        {t.known ? (
          <Notice tone="success">
            Innkeeper understands how your WHMCS reckons: its taxes are{" "}
            {t.taxesIncluded ? "in the prices" : "added to the prices"}, and rounded for each{" "}
            {t.roundedPerLine ? "line" : "bill"}
            {t.taxOnTax && ", and the second one counts the first one in"}
            {t.goesOnUnpaid && ". Bills go on although the last one is not paid"}.
          </Notice>
        ) : (
          <Notice tone="danger" title="Innkeeper does not understand how your WHMCS reckons">
            So it does not say what will be billed. What is owed, and the credit, are as they stand
            in the database. Please tell us of it, without names.
          </Notice>
        )}
        {t.against.map((a) => (
          <Notice key={a} tone="info">
            A setting of WHMCS says something else than its bills: {a}. Innkeeper goes by the bills.
          </Notice>
        ))}
        {t.missing.length > 0 && (
          <Notice
            tone={t.sumsNeedThem ? "danger" : "warning"}
            title={t.sumsNeedThem ? "The dump lacks something" : "Something is not in the dump"}
          >
            <p>{t.missing.join(", ")}.</p>
            {t.sumsNeedThem && <p>Take all of the tables that the command names.</p>}
          </Notice>
        )}
        {t.unknown.length > 0 && (
          <Notice tone="warning" title="Words that Innkeeper does not know">
            <ul className="list-disc pl-5">
              {t.unknown.map((u) => (
                <li key={u.word} className="break-words">
                  {u.word} ({u.times === 1 ? "once" : `${u.times} times`})
                </li>
              ))}
            </ul>
          </Notice>
        )}
        <ul aria-label="Tests" className="divide-y divide-line">
          {oldTests.map((x) => {
            const test = t[x.of];
            if (!test || test.all === 0) return null;
            return (
              <Tested
                key={x.kind}
                kind={x.kind}
                wrong={test.all - test.good}
                what={x.text}
              >{`${test.good} of ${test.all} ${x.text}`}</Tested>
            );
          })}
          {unbilled > 0 && (
            <Tested
              kind={OldOddKind.UNBILLED}
              wrong={unbilled}
              what="what clients have and WHMCS does not bill"
            >{`${unbilled} ${unbilled === 1 ? "thing that a client has is" : "things that clients have are"} not billed by WHMCS any more. That may be right, or you give something away.`}</Tested>
          )}
        </ul>
      </div>
    </Card>
  );
}

export function Tested({
  kind,
  wrong,
  what,
  children,
}: {
  kind: OldOddKind;
  wrong: number;
  what: string;
  children: string;
}) {
  const [open, setOpen] = useState(false);
  return (
    <li className="flex flex-col gap-2 py-2 text-sm">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <span className="min-w-0 flex-1 basis-56">{children}</span>
        {wrong > 0 && (
          <Button
            size="sm"
            aria-expanded={open}
            aria-label={`${open ? "Hide" : "Show"} them: ${what}`}
            onClick={() => setOpen(!open)}
          >
            {open ? "Hide them" : "Show them"}
          </Button>
        )}
      </div>
      {open && <Odds kind={kind} what={what} />}
    </li>
  );
}

function Odds({ kind, what }: { kind: OldOddKind; what: string }) {
  const { data, error, isPending } = useQuery(
    OldBillingService.method.listOldOdds,
    { kind },
    { staleTime: 0 }, // a newer dump has others
  );
  if (isPending) return <p className="text-fg-muted">Loading…</p>;
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  return (
    <>
      <ul aria-label={`Not so: ${what}`} className="max-h-96 divide-y divide-line overflow-y-auto">
        {data.odds.map((o) => (
          <li
            key={`${o.client} ${o.invoice} ${o.service} ${o.addon} ${o.domain} ${o.item} ${o.text}`}
            className="py-2"
          >
            <p className="break-words">
              {o.clientName || "Somebody"} (client {String(o.client)}
              {o.invoice > 0n && `, bill ${o.invoice}`}
              {o.service > 0n && `, service ${o.service}`}
              {o.addon > 0n && `, addon ${o.addon}`}
              {o.domain > 0n && `, domain ${o.domain}`}
              {o.item > 0n && `, item ${o.item}`})
            </p>
            <p className="break-words text-fg-muted">
              {o.text}
              {o.is && `: ${o.is}, and we expect ${o.should}`}
            </p>
          </li>
        ))}
      </ul>
      {data.all > data.odds.length && (
        <p className="text-fg-muted">
          These are {data.odds.length} of {data.all}. The command <code>ik whmcs sums -all</code>{" "}
          shows more.
        </p>
      )}
    </>
  );
}
