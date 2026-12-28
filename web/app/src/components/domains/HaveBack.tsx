// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { AgainService, type OrderAgainResponse, OwnDomainService } from "@innkeeper/api";
import { Notice } from "@innkeeper/ui";
import { useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { sentence } from "../../lib/format.ts";
import { domainWords } from "../../shop/domainWords.ts";
import { Sum } from "../../shop/parts.tsx";
import { type Language, shopWords } from "../../shop/words.ts";
import { OrderIt, PAUSE, Placed, useOrdering } from "../sales/ordering.tsx";

/** Has a customer order a domain back that ran out (ADR-0053, decision 25). */
export function HaveBack({
  customerId,
  domainId,
  pause = PAUSE,
}: {
  customerId: string;
  domainId: string;
  pause?: number;
}) {
  const goods = useQuery(AgainService.method.listGoods, { customerId });
  const domain = useQuery(OwnDomainService.method.readOwnDomain, { customerId, id: domainId });
  const [placed, setPlaced] = useState<OrderAgainResponse>();
  const navigate = useNavigate();
  const error = goods.error ?? domain.error;
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  const name = domain.data?.domain?.name;
  if (!goods.data?.shop || !name) return <p className="text-fg-muted">Loading…</p>;
  const { shop, problem } = goods.data;
  const language: Language = shop.language === "de" ? "de" : "en";
  const w = domainWords[language].hadBack;
  return (
    <div lang={language} className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold break-words">{w.title(name)}</h1>
        {!placed && !problem && shop.open && <p className="text-fg-muted">{w.intro}</p>}
      </div>
      {placed ? (
        <Placed
          customerId={customerId}
          placed={placed}
          language={language}
          another={w.toIt}
          onAnother={() =>
            void navigate({
              to: "/panel/domains/$customerId/$domainId",
              params: { customerId, domainId },
            })
          }
        />
      ) : problem ? (
        <Notice tone="warning">{sentence(problem)}</Notice>
      ) : !shop.open ? (
        <p>{shopWords[language].nothing}</p>
      ) : (
        <Order
          customerId={customerId}
          domainId={domainId}
          title={w.title(name)}
          language={language}
          pause={pause}
          onPlaced={setPlaced}
        />
      )}
    </div>
  );
}

function Order({
  customerId,
  domainId,
  title,
  language,
  pause,
  onPlaced,
}: {
  customerId: string;
  domainId: string;
  title: string;
  language: Language;
  pause: number;
  onPlaced: (placed: OrderAgainResponse) => void;
}) {
  const ordering = useOrdering({
    customerId,
    what: domainId,
    // What it costs is the control plane's to say: it depends on the day.
    asks: { priceId: "", wish: { backId: domainId } },
    more: () => ({}),
    isBad: false,
    language,
    pause,
    onPlaced,
  });
  return (
    <form
      ref={ordering.form}
      onSubmit={ordering.submit}
      noValidate
      aria-label={title}
      className="grid items-start gap-6 lg:grid-cols-[minmax(0,1fr)_20rem]"
    >
      <div className="flex min-w-0 flex-col gap-6">
        <OrderIt ordering={ordering} language={language} />
      </div>
      <Sum quote={ordering.quote} asking={ordering.asking} language={language} />
    </form>
  );
}
