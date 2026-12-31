// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  AccountState,
  AgainService,
  DomainFree,
  type FoundDomain,
  HostingService,
  type ListGoodsResponse,
  type OrderAgainResponse,
  SiteService,
} from "@innkeeper/api";
import { Button, ChoiceGroup, Notice, SelectField, TextArea } from "@innkeeper/ui";
import { type ReactNode, useState } from "react";
import { useAsked } from "../../lib/asked.ts";
import { errorMessage } from "../../lib/errors.ts";
import { sentence } from "../../lib/format.ts";
import { domainFound } from "../../lib/windows.ts";
import { Finder, HolderPart } from "../../shop/DomainParts.tsx";
import { domainWords } from "../../shop/domainWords.ts";
import { asked, holderDraft, holderOf, missingInHolder } from "../../shop/holder.ts";
import { Part, Sum } from "../../shop/parts.tsx";
import { type Language, shopWords } from "../../shop/words.ts";
import { OrderIt, PAUSE, Placed, useOrdering } from "../sales/ordering.tsx";
import { MoveDomain } from "./MoveDomain.tsx";
import { serversOf } from "./target.ts";

/** Has a customer find a domain, and order it (ADR-0053, decisions 10 to 19). */
export function OrderDomain({ customerId, pause = PAUSE }: { customerId: string; pause?: number }) {
  const client = createClient(AgainService, useTransport());
  const { data, error } = useQuery(AgainService.method.listGoods, { customerId });
  const [chosen, setChosen] = useState<FoundDomain>();
  const [moves, setMoves] = useState<string>();
  const [placed, setPlaced] = useState<OrderAgainResponse>();
  // Somebody has chosen a domain already, in the small window of a project.
  const [comes, setComes] = useState<{ name: string; projectId?: string; looks: boolean }>();
  useAsked(
    "order",
    ({ which = "", part, projectId }) => {
      if (part === "move") {
        setComes({ name: which, projectId, looks: false });
        setMoves(which);
        return;
      }
      setComes({ name: which, projectId, looks: true });
      void client
        .findDomains({ customerId, text: which })
        .then(({ found }) => {
          const { exact } = domainFound(which, found);
          if (exact?.free === DomainFree.YES) setChosen(exact);
        })
        // It is looked for once more below, and that says why it does not work.
        .catch(() => {})
        .finally(() => setComes({ name: which, projectId, looks: false }));
    },
    !!data?.shop,
  );
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data?.shop) return <p className="text-fg-muted">Loading…</p>;
  const language: Language = data.shop.language === "de" ? "de" : "en";
  const w = domainWords[language];
  let page: ReactNode;
  if (placed) {
    page = (
      <Placed
        customerId={customerId}
        placed={placed}
        language={language}
        another={w.another}
        onAnother={() => {
          setPlaced(undefined);
          setChosen(undefined);
          setMoves(undefined);
        }}
      />
    );
  } else if (data.problem) {
    page = <Notice tone="warning">{sentence(data.problem)}</Notice>;
  } else if (!data.shop.open || !data.domains) {
    page = <p>{shopWords[language].nothing}</p>;
  } else if (moves) {
    page = (
      <MoveDomain
        key={moves}
        customerId={customerId}
        goods={data}
        name={moves}
        language={language}
        pause={pause}
        projectId={comes?.projectId}
        onOther={() => setMoves(undefined)}
        onPlaced={setPlaced}
      />
    );
  } else if (chosen) {
    page = (
      <Order
        key={chosen.name}
        customerId={customerId}
        goods={data}
        domain={chosen}
        language={language}
        pause={pause}
        projectId={comes?.projectId}
        onOther={() => setChosen(undefined)}
        onPlaced={setPlaced}
      />
    );
  } else if (comes?.looks) {
    page = <p role="status">{w.move.looking(comes.name)}</p>;
  } else {
    page = (
      <div className="max-w-3xl">
        <Finder
          begins={comes?.name}
          find={async (text, page) => (await client.findDomains({ customerId, text, page })).found}
          onChoose={setChosen}
          onMove={(d) => setMoves(d.name)}
          language={language}
        />
      </div>
    );
  }
  return (
    <div lang={language} className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">{moves ? w.move.title : w.title}</h1>
        {!placed && !chosen && !moves && data.domains && <p className="text-fg-muted">{w.intro}</p>}
      </div>
      {page}
    </div>
  );
}

function Order({
  customerId,
  goods,
  domain,
  language,
  pause,
  projectId,
  onOther,
  onPlaced,
}: {
  customerId: string;
  goods: ListGoodsResponse;
  domain: FoundDomain;
  /** The project from which they came. */
  projectId?: string;
  language: Language;
  pause: number;
  onOther: () => void;
  onPlaced: (placed: OrderAgainResponse) => void;
}) {
  const w = domainWords[language];
  // Whoever only pays the bills sees no projects.
  const projects = useQuery(HostingService.method.listAccounts, {});
  const mine =
    projects.data?.accounts.filter(
      (p) => p.customerId === customerId && !p.suspension && p.state !== AccountState.REMOVING,
    ) ?? [];
  const [wantsAway, setAway] = useState(false);
  const away = wantsAway || !goods.leadsHere;
  const [wanted, setWanted] = useState(projectId);
  const project = away ? undefined : (mine.find((p) => p.id === wanted) ?? mine[0]);
  const sites = useQuery(
    SiteService.method.listSites,
    { projectId: project?.id ?? "" },
    { enabled: !!project },
  );
  const [chosenSite, setChosenSite] = useState<string>();
  const known = sites.data?.sites ?? [];
  const siteId =
    chosenSite === "" || known.some((s) => s.id === chosenSite)
      ? (chosenSite ?? "")
      : (known[0]?.id ?? "");
  const [servers, setServers] = useState("");
  const [holder, setHolder] = useState(() =>
    holderDraft(goods.holder, goods.shop?.country || "DE"),
  );
  const missing = missingInHolder(holder, w, shopWords[language].required);
  const unanswered = asked(holder, domain.asks).some((q) => !holder.answers[q]);
  const fewServers = !project && serversOf(servers).length < 2;
  const ordering = useOrdering({
    customerId,
    what: domain.priceId,
    asks: { priceId: domain.priceId, wish: { name: domain.name } },
    more: () => ({
      wish: {
        name: domain.name,
        holder: holderOf(holder, domain.asks),
        projectId: project?.id ?? "",
        siteId: project ? siteId : "",
        nameServers: project ? [] : serversOf(servers),
      },
    }),
    isBad: Object.keys(missing).length > 0 || unanswered || fewServers,
    language,
    pause,
    onPlaced,
  });
  if (projects.isPending) return <p className="text-fg-muted">{shopWords[language].loading}</p>;
  return (
    <form
      ref={ordering.form}
      onSubmit={ordering.submit}
      noValidate
      aria-label={w.title}
      className="grid items-start gap-8 lg:grid-cols-[minmax(0,1fr)_20rem]"
    >
      <div className="flex min-w-0 flex-col gap-8">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <h2 className="min-w-0 text-xl font-semibold break-all">{domain.name}</h2>
          <Button disabled={ordering.busy} onClick={onOther}>
            {w.otherName}
          </Button>
        </div>
        {goods.leadsHere && mine.length > 0 ? (
          <ChoiceGroup
            legend={w.leads}
            name="leads"
            value={away ? "away" : "here"}
            onChange={(v) => setAway(v === "away")}
            choices={[
              {
                value: "here",
                label: w.here(mine.length === 1 ? (mine[0]?.name ?? "") : ""),
                hint: w.hereHint,
              },
              { value: "away", label: w.elsewhere, hint: w.elsewhereHint },
            ]}
          />
        ) : (
          <Part title={w.leads}>
            <p className="text-sm text-fg-muted">{goods.leadsHere ? w.noProject : w.notHere}</p>
          </Part>
        )}
        {project && (
          <div className="flex flex-col gap-4">
            {mine.length > 1 && (
              <SelectField
                label={w.project}
                value={project.id}
                onChange={(e) => {
                  setWanted(e.target.value);
                  setChosenSite(undefined);
                }}
              >
                {mine.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
              </SelectField>
            )}
            <SelectField
              label={w.site}
              hint={w.siteHint}
              value={siteId}
              onChange={(e) => setChosenSite(e.target.value)}
            >
              {known.map((s) => (
                <option key={s.id} value={s.id}>
                  {[s.name, s.domains[0] && `(${s.domains[0].name})`].filter(Boolean).join(" ")}
                </option>
              ))}
              <option value="">{w.noSite}</option>
            </SelectField>
          </div>
        )}
        {!project && (
          <TextArea
            label={w.servers}
            hint={w.serversHint}
            error={ordering.tried && fewServers ? w.twoServers : undefined}
            rows={3}
            autoCapitalize="none"
            autoComplete="off"
            spellCheck={false}
            value={servers}
            onChange={(e) => setServers(e.target.value)}
          />
        )}
        <HolderPart
          draft={holder}
          onChange={setHolder}
          asks={domain.asks}
          missing={missing}
          tried={ordering.tried}
          language={language}
        />
        <OrderIt ordering={ordering} language={language} />
      </div>
      <Sum quote={ordering.quote} asking={ordering.asking} language={language} />
    </form>
  );
}
