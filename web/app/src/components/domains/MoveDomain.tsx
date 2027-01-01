// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import {
  AccountState,
  AgainService,
  type FindRecordsResponse,
  HostingService,
  type ListGoodsResponse,
  type MovableDomain,
  type OrderAgainResponse,
  SiteService,
  ZoneService,
} from "@innkeeper/api";
import { Button, ChoiceGroup, Field, Notice, SelectField, TextArea } from "@innkeeper/ui";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { sentence } from "../../lib/format.ts";
import { HolderPart } from "../../shop/DomainParts.tsx";
import { domainWords } from "../../shop/domainWords.ts";
import { asked, holderDraft, holderOf, missingInHolder } from "../../shop/holder.ts";
import { Part, Sum } from "../../shop/parts.tsx";
import { type Language, shopWords } from "../../shop/words.ts";
import { OrderIt, useOrdering } from "../sales/ordering.tsx";
import { serversOf } from "./target.ts";

interface MoveProps {
  customerId: string;
  goods: ListGoodsResponse;
  name: string;
  language: Language;
  pause: number;
  /** The project from which they came. */
  projectId?: string;
  onOther: () => void;
  onPlaced: (placed: OrderAgainResponse) => void;
}

/** What is asked once stays as it was: somebody fills in a form with it. */
const once = {
  retry: false,
  staleTime: Number.POSITIVE_INFINITY,
  refetchOnWindowFocus: false,
} as const;

/** Has a customer move a domain here that they have with somebody else (ADR-0053, decision 28). */
export function MoveDomain(p: MoveProps) {
  const w = domainWords[p.language].move;
  const { data, error } = useQuery(
    AgainService.method.lookAtMove,
    { customerId: p.customerId, name: p.name },
    once,
  );
  if (error) {
    return (
      <div className="flex flex-col items-start gap-4">
        <Notice tone="danger">{errorMessage(error)}</Notice>
        <Button onClick={p.onOther}>{domainWords[p.language].otherName}</Button>
      </div>
    );
  }
  if (!data?.domain?.domain) return <p role="status">{w.looking(p.name)}</p>;
  return <Move {...p} at={data.domain} />;
}

function Move({
  customerId,
  goods,
  at,
  language,
  pause,
  projectId,
  onOther,
  onPlaced,
}: MoveProps & { at: MovableDomain }) {
  const words = domainWords[language];
  const w = words.move;
  const name = at.domain?.name ?? "";
  const priceId = at.domain?.priceId ?? "";
  const asks = at.domain?.asks ?? [];
  // Whoever only pays the bills sees no projects.
  const projects = useQuery(HostingService.method.listAccounts, {});
  const mine =
    projects.data?.accounts.filter(
      (p) => p.customerId === customerId && !p.suspension && p.state !== AccountState.REMOVING,
    ) ?? [];
  const has = mine.find((p) => p.id === at.projectId);
  const couldLeadHere = goods.leadsHere && mine.length > 0 && (at.leadsHere || !at.signed);
  const [wantsHere, setHere] = useState<boolean>();
  const here = couldLeadHere && (wantsHere ?? true);
  const [wanted, setWanted] = useState(projectId);
  const project = here ? (has ?? mine.find((p) => p.id === wanted) ?? mine[0]) : undefined;

  const sites = useQuery(
    SiteService.method.listSites,
    { projectId: project?.id ?? "" },
    { enabled: !!project },
  );
  const known = sites.data?.sites ?? [];
  const [chosenSite, setChosenSite] = useState<string>();
  // One that has the domain already goes on with it. Otherwise its site stays where it is, unless they
  // say something else: nobody wants to see it replaced by an empty one.
  const siteId = known.some((s) => s.id === chosenSite)
    ? (chosenSite ?? "")
    : chosenSite === ""
      ? ""
      : (known.find((s) => s.domains.some((d) => d.name === name))?.id ?? "");

  const needsRecords = !!project && !has;
  const found = useQuery(
    ZoneService.method.findRecords,
    { projectId: project?.id ?? "", domain: name },
    { ...once, enabled: needsRecords },
  );
  const [servers, setServers] = useState(() => at.nameServers.join("\n"));
  const [code, setCode] = useState("");
  const [holder, setHolder] = useState(() =>
    holderDraft(goods.holder, goods.shop?.country || "DE"),
  );
  const missing = missingInHolder(holder, words, shopWords[language].required);
  const unanswered = asked(holder, asks).some((q) => !holder.answers[q]);
  const fewServers = !project && serversOf(servers).length < 2;
  const ordering = useOrdering({
    customerId,
    what: priceId,
    asks: { priceId, wish: { name, move: true } },
    more: () => ({
      wish: {
        name,
        move: true,
        code: code.trim(),
        holder: holderOf(holder, asks),
        projectId: project?.id ?? "",
        siteId: project ? siteId : "",
        nameServers: project ? [] : serversOf(servers),
        records: needsRecords ? found.data?.records : [],
      },
    }),
    isBad:
      Object.keys(missing).length > 0 ||
      unanswered ||
      fewServers ||
      !code.trim() ||
      (needsRecords && !found.data),
    language,
    pause,
    onPlaced,
  });
  if (projects.isPending) return <p className="text-fg-muted">{shopWords[language].loading}</p>;
  const manyYears = (name.split(".").at(-1)?.length ?? 0) > 2;
  return (
    <form
      ref={ordering.form}
      onSubmit={ordering.submit}
      noValidate
      aria-label={w.title}
      className="grid items-start gap-8 lg:grid-cols-[minmax(0,1fr)_20rem]"
    >
      <div className="flex min-w-0 flex-col gap-8">
        <div className="flex flex-col gap-2">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <h2 className="min-w-0 text-xl font-semibold break-all">{name}</h2>
            <Button disabled={ordering.busy} onClick={onOther}>
              {words.otherName}
            </Button>
          </div>
          <p className="text-fg-muted">
            {w.intro} {manyYears ? w.yearAdded : w.yearUnsure}
          </p>
        </div>
        <Field
          label={w.code}
          hint={w.codeHint}
          error={ordering.tried && !code.trim() ? w.codeMissing : undefined}
          autoCapitalize="none"
          autoComplete="off"
          autoCorrect="off"
          spellCheck={false}
          maxLength={100}
          value={code}
          onChange={(e) => setCode(e.target.value)}
        />
        {couldLeadHere ? (
          <ChoiceGroup
            legend={words.leads}
            name="leads"
            value={here ? "here" : "stays"}
            onChange={(v) => setHere(v === "here")}
            choices={[
              {
                value: "here",
                label: words.here(has?.name ?? (mine.length === 1 ? (mine[0]?.name ?? "") : "")),
                hint: has ? w.inProject : w.hereHint,
              },
              { value: "stays", label: w.stays, hint: w.staysHint },
            ]}
          />
        ) : (
          <Part title={words.leads}>
            <p className="text-sm text-fg-muted">
              {goods.leadsHere && mine.length > 0 ? w.signed : w.staysHint}
            </p>
          </Part>
        )}
        {project && (
          <div className="flex flex-col gap-4">
            {!has && mine.length > 1 && (
              <SelectField
                label={words.project}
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
              label={words.site}
              hint={w.siteHint}
              value={siteId}
              onChange={(e) => setChosenSite(e.target.value)}
            >
              <option value="">{w.noSite}</option>
              {known.map((s) => (
                <option key={s.id} value={s.id}>
                  {[s.name, s.domains[0] && `(${s.domains[0].name})`].filter(Boolean).join(" ")}
                </option>
              ))}
            </SelectField>
            {needsRecords && found.error && (
              <Notice tone="danger" title={w.recordsFailed}>
                <div className="flex flex-col items-start gap-3">
                  <p>{errorMessage(found.error)}</p>
                  <Button busy={found.isFetching} onClick={() => void found.refetch()}>
                    {w.recordsAgain}
                  </Button>
                </div>
              </Notice>
            )}
            {needsRecords && !found.error && !found.data && (
              <p role="status" className="text-fg-muted">
                {w.recordsLooking}
              </p>
            )}
            {needsRecords && found.data && <GoAlong found={found.data} language={language} />}
          </div>
        )}
        {!project && (
          <TextArea
            label={words.servers}
            hint={w.serversHint}
            error={ordering.tried && fewServers ? words.twoServers : undefined}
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
          asks={asks}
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

/** What of its DNS goes along. They can change it in the project, as soon as it is ordered. */
function GoAlong({ found, language }: { found: FindRecordsResponse; language: Language }) {
  const w = domainWords[language].move;
  return (
    <div className="flex flex-col gap-3">
      <p>{w.records(found.records.length)}</p>
      {found.records.length > 0 && (
        <details>
          <summary className="cursor-pointer font-medium">{w.showRecords}</summary>
          <div className="mt-2 overflow-x-auto">
            <table aria-label={w.recordsTable} className="w-full text-start text-sm">
              <thead className="text-fg-muted">
                <tr>
                  {[w.recordName, w.recordType, w.recordData].map((title) => (
                    <th key={title} scope="col" className="py-2 pe-4 text-start font-medium">
                      {title}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {found.records.map((r) => (
                  <tr key={`${r.name} ${r.type} ${r.data}`} className="border-t border-line">
                    <td className="py-2 pe-4 align-top">{r.name}</td>
                    <td className="py-2 pe-4 align-top">{r.type}</td>
                    <td className="py-2 align-top break-all">{r.data}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </details>
      )}
      {found.leftOut.length > 0 && (
        <Notice tone="warning" title={w.leftBehind}>
          <ul className="list-disc ps-5">
            {found.leftOut.map((text) => (
              <li key={text}>{sentence(text)}</li>
            ))}
          </ul>
        </Notice>
      )}
      {found.incomplete && <Notice tone="warning">{w.incomplete}</Notice>}
    </div>
  );
}
