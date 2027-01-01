// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  GatewayService,
  type ReadTaxesResponse,
  type TaxRate,
  TaxService,
  TaxStatus,
} from "@innkeeper/api";
import {
  Button,
  Columns,
  NeedsYou,
  Notice,
  needButton,
  PageHead,
  Rule,
  Rules,
  textLink,
} from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate } from "../../lib/format.ts";
import {
  atHome,
  countryName,
  elsewhere,
  inSentence,
  inTheEu,
  placeOf,
  rateText,
  type TaxRule,
} from "../../lib/taxes.ts";
import { MissingInReport, UsTaxesWindow, usTaxes } from "./BuyersInUsa.tsx";
import { AddRate, AtHomeForm, ElsewhereForm, OneStopForm } from "./TaxForms.tsx";
import { TrySale } from "./TrySale.tsx";

type Window = "home" | "eu" | "elsewhere" | "usa" | "rate";

/** How sales are taxed: each rule as a sentence, and a sale to try beside them (ADR-0046, ADR-0084). */
export function TaxesPage({ canManage }: { canManage: boolean }) {
  const { data, error, isPending, refetch } = useQuery(TaxService.method.readTaxes);
  const gateway = useQuery(GatewayService.method.readGateway, {}, { retry: false }).data;
  const [window, setWindow] = useState<Window>();
  const close = () => setWindow(undefined);
  const done = async () => {
    await refetch();
    close();
  };
  // What else one could say hangs on how the seller stands at home.
  const said = !!data?.settings?.updatedAt;
  const rule = (name: string, r: TaxRule, opens: Window, can = canManage && said) => (
    <Rule
      name={name}
      holds={r.holds}
      action={
        can && (
          <Button aria-label={`Change… ${name}`} onClick={() => setWindow(opens)}>
            Change…
          </Button>
        )
      }
    >
      {r.means}
    </Rule>
  );
  return (
    <div className="flex flex-col gap-5">
      <PageHead title="Taxes">{data && headOf(data)}</PageHead>
      {error && <Notice tone="warning">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {data && !said && canManage && (
        <NeedsYou
          needs={[
            {
              id: "status",
              title: "Say how you stand with the tax office",
              children:
                "Until then, sales are taxed as those of somebody who is registered at home.",
              action: (
                <button type="button" className={needButton} onClick={() => setWindow("home")}>
                  Say it
                </button>
              ),
            },
          ]}
        />
      )}
      {gateway && gateway.missingReports.length > 0 && (
        <MissingInReport reports={gateway.missingReports} />
      )}
      {data && (
        <Columns beside={<TrySale taxes={data} />}>
          <Rules label="How your sales are taxed">
            {rule("At home", atHome(data), "home")}
            {rule(data.inEu ? "In the rest of the EU" : "In the EU", inTheEu(data), "eu")}
            {rule("Other countries", elsewhere(data), "elsewhere")}
            {gateway && rule("Buyers in the USA", usTaxes(gateway), "usa", canManage)}
            <Rule
              name="Rates of your own"
              holds={data.rates.length === 0 ? "None" : ownRates(data.rates.length)}
              action={
                canManage && (
                  <Button aria-label="Add one… Rates of your own" onClick={() => setWindow("rate")}>
                    Add one…
                  </Button>
                )
              }
            >
              They go before those that come with Innkeeper: for a country that it does not know,
              and for what changed since this version.
              {data.rates.length > 0 && (
                <OwnRates rates={data.rates} canManage={canManage} onChange={refetch} />
              )}
            </Rule>
          </Rules>
          <details className="text-sm">
            <summary className="cursor-pointer font-medium">
              The standard rates of Europe that come with Innkeeper
            </summary>
            <Known rates={data.known} />
          </details>
          <p className="text-sm text-fg-muted">
            You sell from {inSentence(data.country)}:{" "}
            <Link
              to="/console/sales/{-$section}"
              params={{ section: "seller" }}
              className={textLink}
            >
              that is the address of the seller
            </Link>
            . What changes here holds for what is billed from then on.
          </p>
        </Columns>
      )}
      {data && window === "home" && <AtHomeForm taxes={data} onDone={done} onClose={close} />}
      {data && window === "eu" && <OneStopForm taxes={data} onDone={done} onClose={close} />}
      {data && window === "elsewhere" && (
        <ElsewhereForm taxes={data} onDone={done} onClose={close} />
      )}
      {gateway && window === "usa" && (
        <UsTaxesWindow gateway={gateway} canManage={canManage} onClose={close} />
      )}
      {window === "rate" && <AddRate onDone={done} onClose={close} />}
    </div>
  );
}

const ownRates = (n: number) => (n === 1 ? "You entered one" : `You entered ${n}`);

function headOf(t: ReadTaxesResponse): string {
  switch (t.settings?.status) {
    case TaxStatus.SMALL:
      return "You charge no tax, as a small enterprise.";
    case TaxStatus.UNTAXED:
      return "You charge no tax, as there is none where you are.";
    default:
      return "You charge tax. It is worked out for each bill, by where the buyer is.";
  }
}

function OwnRates({
  rates,
  canManage,
  onChange,
}: {
  rates: TaxRate[];
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [busy, setBusy] = useState<string>();
  const [error, setError] = useState<string>();

  async function remove(id: string) {
    setBusy(id);
    setError(undefined);
    try {
      await createClient(TaxService, transport).removeTaxRate({ id });
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      await onChange();
      setBusy(undefined);
    }
  }

  return (
    <div className="flex flex-col gap-3 pt-2 text-fg">
      <ul aria-label="Rates of your own" className="divide-y divide-line border-t border-line">
        {rates.map((r) => (
          <li key={r.id} className="flex flex-wrap items-center justify-between gap-3 py-2">
            <span>
              <strong className="font-semibold">{placeOf(r)}</strong>: {rateText(r.rate)} {r.name}
              {r.holdsFrom && `, from ${formatDate(r.holdsFrom)} on`}
              {r.firms ? "" : ", for consumers only"}
            </span>
            {canManage && (
              <Button
                size="sm"
                aria-label={`Remove the rate of ${placeOf(r)}`}
                busy={busy === r.id}
                disabled={busy !== undefined}
                onClick={() => void remove(r.id)}
              >
                Remove
              </Button>
            )}
          </li>
        ))}
      </ul>
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}

/** All rates that come with the release: the last of each country, and what it was before. */
function Known({ rates }: { rates: TaxRate[] }) {
  const byName = [...new Set(rates.map((r) => r.country))]
    .map((code) => ({
      code,
      name: countryName(code),
      rates: rates.filter((r) => r.country === code),
    }))
    .sort((a, b) => a.name.localeCompare(b.name, "en"));
  return (
    <ul aria-label="The standard rates of Europe" className="mt-3 columns-1 sm:columns-2">
      {byName.map((c) => (
        <li key={c.code} className="break-inside-avoid py-1">
          {c.name}:{" "}
          {c.rates
            .map((r, i) =>
              i === 0 || !r.holdsFrom
                ? rateText(r.rate)
                : `from ${formatDate(r.holdsFrom)} on ${rateText(r.rate)}`,
            )
            .join(", ")}
        </li>
      ))}
    </ul>
  );
}
