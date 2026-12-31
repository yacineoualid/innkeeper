// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  AgainService,
  DomainFree,
  type FindRecordsResponse,
  type FoundDomain,
  HostingService,
  type Zone,
  ZoneService,
} from "@innkeeper/api";
import {
  Button,
  buttonClasses,
  CopyButton,
  Dialog,
  Field,
  lampButton,
  Notice,
  OnLamp,
} from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ChevronRight } from "lucide-react";
import { type FormEvent, Fragment, type ReactNode, useEffect, useRef, useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { moneyText } from "../../../lib/money.ts";
import { projectPath, sectionParams } from "../../../lib/projects.ts";
import { customersWith, Permission, useCurrentUser } from "../../../lib/session.ts";
import { Feature, useInstallation } from "../../../lib/setup.ts";
import { domainFound, readDomain } from "../../../lib/windows.ts";
import { atCloudflare } from "../../../lib/zones.ts";
import { DomainRefused } from "../DomainRefused.tsx";
import { LeftOut } from "../LeftOut.tsx";
import { Ends } from "./parts.tsx";

interface Made {
  zone: Zone;
  found: FindRecordsResponse;
}

/** How long somebody has to stop typing before anybody is asked about a name. */
const pause = 700;

/** What is asked once stays as it was: a registry does not like to be asked the same all the time. */
const once = {
  retry: false,
  staleTime: 60_000,
  refetchOnWindowFocus: false,
  refetchOnReconnect: false,
} as const;

/**
 * A domain, with one field for one that somebody has and for a new one (ADR-0081, decision 6): what it costs if it is
 * free, and if not, how it leads here.
 */
export function AddDomain({
  projectId,
  name,
  onClose,
}: {
  projectId: string;
  name?: string;
  onClose: () => void;
}) {
  const [made, setMade] = useState<Made>();
  return (
    <Dialog
      open
      keep
      onOpenChange={(open) => !open && onClose()}
      title={made ? `${made.zone.name} is here` : "Add a domain"}
      description={made ? undefined : "One that you have, or a new one."}
    >
      {made ? (
        <Here made={made} projectId={projectId} onClose={onClose} />
      ) : (
        <Look projectId={projectId} called={name} onMade={setMade} onClose={onClose} />
      )}
    </Dialog>
  );
}

function Look({
  projectId,
  called = "",
  onMade,
  onClose,
}: {
  projectId: string;
  called?: string;
  onMade: (made: Made) => void;
  onClose: () => void;
}) {
  const client = createClient(ZoneService, useTransport());
  const queries = useQueryClient();
  const field = useRef<HTMLInputElement>(null);
  useEffect(() => field.current?.focus(), []);
  const [typed, setTyped] = useState(called);
  const [name, setName] = useState(readDomain(called));
  useEffect(() => {
    const soon = setTimeout(() => setName(readDomain(typed)), pause);
    return () => clearTimeout(soon);
  }, [typed]);
  const now = readDomain(typed) === name;
  const whole = name.includes(".");

  const zones = useQuery(ZoneService.method.listZones, { projectId });
  const servers = (zones.data?.nameServers.length ?? 0) > 0;
  const here = zones.data?.zones.find((z) => name === z.name || name.endsWith(`.${z.name}`));

  // Whether whoever is here can order a domain, for the customer whose project it is.
  const me = useCurrentUser().data;
  const sells = useInstallation().data?.features.includes(Feature.Commerce) ?? false;
  const accounts = useQuery(HostingService.method.listAccounts, {});
  const customerId = accounts.data?.accounts.find((a) => a.id === projectId)?.customerId ?? "";
  const pays =
    sells && customersWith(me, Permission.BillingManage).some((c) => c.customerId === customerId);
  const goods = useQuery(AgainService.method.listGoods, { customerId }, { ...once, enabled: pays });
  const offered = pays && !!goods.data?.domains && !goods.data.problem;
  const find = useQuery(
    AgainService.method.findDomains,
    { customerId, text: name },
    { ...once, enabled: offered && name.length > 1 && !here },
  );
  const { exact, others } = domainFound(name, offered ? find.data?.found : undefined);
  const free = exact?.free === DomainFree.YES;

  // Its DNS is asked for only if it cannot be ordered: that takes a hundred questions.
  const known = !accounts.isLoading && !goods.isLoading && !find.isLoading && !zones.isLoading;
  const [beside, setBeside] = useState("");
  const besideOthers = beside === name;
  const records = useQuery(
    ZoneService.method.findRecords,
    { projectId, domain: name, besideOthers },
    { ...once, enabled: known && now && servers && whole && !here && !free },
  );
  const [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(false);

  async function lead(found: FindRecordsResponse, allowed: boolean) {
    setBusy(true);
    setError(undefined);
    try {
      const res = await client.createZone({
        projectId,
        name: found.domain,
        records: found.records,
        besideOthers: allowed,
      });
      if (!res.zone) throw new Error("The server did not say what it made.");
      // The page of the domain, which comes next, looks for it in the list.
      await zones.refetch();
      onMade({ zone: res.zone, found });
      void queries.invalidateQueries();
    } catch (e) {
      setError(e);
      setBusy(false);
    }
  }
  const choose = (d: FoundDomain) => {
    setTyped(d.name);
    setName(d.name);
    field.current?.focus();
  };

  const found = records.data;
  const nobody = !!found && found.nameServers.length === 0 && exact?.free !== DomainFree.NO;
  const looks =
    name !== "" && (!now || !known || (find.isFetching && offered) || records.isFetching);
  let says: ReactNode;
  if (!now || name === "") {
    says = name !== "" || typed.trim() !== "" ? <Quiet>Looking for it…</Quiet> : undefined;
  } else if (here) {
    says = (
      <p>
        {here.name === name
          ? "It is here already. "
          : `It belongs to ${here.name}, whose DNS is here: enter it when you add a site, and its record comes by itself. `}
        <ToDomain projectId={projectId} name={here.name} onClose={onClose}>
          To {here.name}
        </ToDomain>
      </p>
    );
  } else if (!known) {
    says = <Quiet>Looking for it…</Quiet>;
  } else if (free && exact) {
    says = <Free domain={exact} projectId={projectId} onClose={onClose} />;
  } else if (!whole) {
    says = offered ? (
      <p>{others.length > 0 ? undefined : "Enter it with its ending, such as example.com."}</p>
    ) : (
      <p>Enter the whole name, such as example.com.</p>
    );
  } else {
    says = (
      <>
        {exact?.free === DomainFree.PREMIUM ? (
          <p>
            It is free, and its registry wants more for it than for others. We do not sell such
            names. If it is yours, it can lead here.
          </p>
        ) : nobody ? (
          <p>
            Nobody has {name}, as far as its registry says. If you have registered it, check how it
            is written.
            {offered && !exact && " We do not sell names with this ending."}
          </p>
        ) : exact?.free === DomainFree.NO || found ? (
          <p className="text-base font-semibold">Somebody has it already. Is it you?</p>
        ) : null}
        {!servers ? (
          <p>
            Your host has no name servers, so the DNS of your domains stays where it is. Enter the
            domain when you add a site: that says which lines to change there.
          </p>
        ) : (
          !records.error &&
          !nobody && (
            <button
              type="button"
              disabled={!found || busy}
              aria-busy={busy}
              onClick={() => found && void lead(found, besideOthers)}
              className={`${tile} border-primary-fg bg-primary-soft`}
            >
              <span className="min-w-0 flex-1">
                <span className="block font-semibold">
                  {busy ? "Taking it in…" : "Yes: lead it here"}
                </span>
                <span className="mt-0.5 block text-fg-muted">{leads(found)}</span>
              </span>
              <ChevronRight aria-hidden size={18} className="shrink-0 text-fg-muted" />
            </button>
          )
        )}
        {exact?.canMove && (
          <Link
            to="/panel/order"
            search={{ customer: customerId, what: "domain" }}
            state={{ asked: { open: "order", which: exact.name, part: "move", projectId } }}
            onClick={onClose}
            className={`${tile} border-line bg-surface hover:border-line-strong`}
          >
            <span className="flex min-w-0 flex-1 flex-wrap items-center gap-x-3.5 gap-y-1">
              <span className="flex-[1_1_13rem]">
                <span className="block font-semibold">Yes: move it here altogether</span>
                <span className="mt-0.5 block text-fg-muted">
                  One bill less. It can take some days, and nothing is down meanwhile.
                </span>
              </span>
              {exact.each && (
                <span className="shrink-0 font-semibold">{moneyText(exact.each)} a year</span>
              )}
            </span>
            <ChevronRight aria-hidden size={18} className="shrink-0 text-fg-muted" />
          </Link>
        )}
        {nobody && found && (
          <div>
            <Button busy={busy} onClick={() => void lead(found, besideOthers)}>
              Add it all the same
            </Button>
          </div>
        )}
        <DomainRefused
          error={error ?? records.error}
          busy={busy || records.isFetching}
          onAllow={() => {
            setBeside(name);
            if (found) void lead(found, true);
          }}
        />
      </>
    );
  }
  return (
    <form
      aria-label="New domain"
      noValidate
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        setName(readDomain(typed));
      }}
      className="flex flex-col gap-4"
    >
      <Field
        ref={field}
        label="Which one?"
        value={typed}
        onChange={(e) => {
          setTyped(e.target.value);
          setError(undefined);
        }}
        autoCapitalize="none"
        autoComplete="off"
        spellCheck={false}
        inputMode="url"
        enterKeyHint="search"
        maxLength={253}
      />
      <div role="status" aria-busy={looks} className="flex flex-col gap-3 empty:hidden">
        {says}
      </div>
      {now && !here && find.error && offered && (
        <Notice tone="danger">{errorMessage(find.error)}</Notice>
      )}
      {now && !here && others.length > 0 && (
        <section aria-label="Free names" className="flex flex-wrap items-center gap-2">
          <span className="text-fg-muted">
            {free
              ? "Also free, for a year:"
              : whole
                ? "If not, these are free, for a year:"
                : "Free, for a year:"}
          </span>
          {others.map((d) => (
            <Button key={d.name} className="rounded-full" onClick={() => choose(d)}>
              <span className="font-semibold">{d.name}</span>
              {d.each && <span className="font-normal">{moneyText(d.each)}</span>}
            </Button>
          ))}
        </section>
      )}
      <Ends>
        <Button size="md" onClick={onClose}>
          Cancel
        </Button>
      </Ends>
    </form>
  );
}

const tile =
  "flex w-full items-center gap-3.5 rounded-lg border px-4 py-3.5 text-start transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus disabled:cursor-default disabled:opacity-70";

const Quiet = ({ children }: { children: ReactNode }) => (
  <p className="text-fg-muted">{children}</p>
);

const lines = (n: number) => (n === 1 ? "1 line" : `${n} lines`);

/** What becomes of a domain that leads here, with what was found of its DNS. */
function leads(found: FindRecordsResponse | undefined): string {
  if (!found) return "It stays where it is registered. We look for its DNS…";
  if (found.leadsHere) return "Its name servers are ours already: it works at once.";
  const has =
    found.records.length > 0
      ? `We found ${lines(found.records.length)} of its DNS, and take them along.`
      : "We found nothing in its DNS.";
  return `It stays where it is registered. ${has} Then you change one thing over there.`;
}

/** A name that nobody has, with what it costs. It is ordered on the next page, where all of it stands. */
function Free({
  domain: d,
  projectId,
  onClose,
}: {
  domain: FoundDomain;
  projectId: string;
  onClose: () => void;
}) {
  const price = d.each && moneyText(d.each);
  return (
    <>
      <div className="flex flex-wrap items-baseline gap-x-3.5 gap-y-1 rounded-xl bg-success-soft px-4.5 py-4">
        <span className="flex-[1_1_12rem] font-semibold text-success-fg [overflow-wrap:anywhere]">
          {d.name} is free
        </span>
        {price && (
          <span>
            <b className="text-xl font-semibold">{price}</b> a year, tax included
          </span>
        )}
      </div>
      <p className="text-fg-muted">
        It is registered in your name, and leads here by itself. It goes on each year until you end
        it.
      </p>
      <Link
        to="/panel/order"
        search={{ what: "domain" }}
        state={{ asked: { open: "order", which: d.name, part: "take", projectId } }}
        onClick={onClose}
        className={buttonClasses({ variant: "primary", size: "md" })}
      >
        {price ? `Take it for ${price}` : "Take it"}
      </Link>
      <p className="text-center text-xs text-fg-muted">
        You order it on the next page, not with this click.
      </p>
    </>
  );
}

function ToDomain({
  projectId,
  name,
  onClose,
  look,
  children,
}: {
  projectId: string;
  name: string;
  onClose: () => void;
  look?: string;
  children: ReactNode;
}) {
  return (
    <Link
      to={projectPath}
      params={sectionParams(projectId, "domains")}
      state={{ asked: { open: "domain", which: name } }}
      onClick={onClose}
      className={look ?? "font-medium underline underline-offset-4"}
    >
      {children}
    </Link>
  );
}

/** A long name that goes on in the next line behind a dot, and not within a word. */
function Breaks({ name }: { name: string }) {
  const parts = name.split(".");
  return parts.map((part, i) => (
    <Fragment key={parts.slice(0, i + 1).join(".")}>
      {part}
      {i < parts.length - 1 && "."}
      <wbr />
    </Fragment>
  ));
}

/** The domain is here, and one thing is left to do at its registrar. */
function Here({
  made: { zone, found },
  projectId,
  onClose,
}: {
  made: Made;
  projectId: string;
  onClose: () => void;
}) {
  const zones = useQuery(ZoneService.method.listZones, { projectId });
  const servers = zones.data?.nameServers ?? [];
  const nobody = found.nameServers.length === 0;
  const n = found.records.length;
  return (
    <div className="flex flex-col gap-4">
      <p role="status">
        {found.leadsHere
          ? "It leads here already, so people get its records from here now."
          : n > 0
            ? `With the ${n === 1 ? "one line" : lines(n)} of its DNS that we found. Nothing changes for anybody yet.`
            : "It has no records yet."}
      </p>
      {found.leftOut.length > 0 && <LeftOut lines={found.leftOut} />}
      {atCloudflare(found.nameServers) && (
        <Notice tone="warning" title="Its DNS is at Cloudflare">
          For names with the orange cloud, Cloudflare gives its own addresses in place of your
          server's, and these do not work from here. Change them to those that Cloudflare's own list
          shows, before you go on.
        </Notice>
      )}
      {found.registrySigned && (
        <Notice tone="warning" title="First: this domain is signed (DNSSEC)">
          Turn DNSSEC off at your present provider or registrar, and wait for two days, before you
          change anything. Otherwise large parts of the internet do not find it any more.
        </Notice>
      )}
      {!found.leadsHere && servers.length > 0 && (
        <OnLamp
          title={nobody ? "Register it with these name servers" : "Change one thing over there"}
        >
          <p className="-mt-3">
            {nobody
              ? "As soon as somebody has registered it with them, it leads here."
              : "Where you registered it, enter these name servers in place of those that are there:"}
          </p>
          <ul aria-label="Name servers" className="border-b border-on-lamp/30">
            {servers.map((s) => (
              <li
                key={s}
                className="flex items-center justify-between gap-2 border-t border-on-lamp/30 py-2"
              >
                <span className="min-w-0 font-mono font-semibold [overflow-wrap:anywhere]">
                  <Breaks name={s} />
                </span>
                <CopyButton value={s} label={`Copy ${s}`} look={lampButton} />
              </li>
            ))}
          </ul>
          {!nobody && (
            <p>
              Compare its records first with the list over there: nobody can ask for all of them
              {found.incomplete && ", and this time some questions had no answer"}. We look every
              hour whether it leads here.
            </p>
          )}
        </OnLamp>
      )}
      {zones.data?.oneAddress && zone.name.endsWith(".de") && !found.leadsHere && (
        <Notice tone="warning">
          Both name servers are one server, with one address. The registry of .de does not take a
          domain then. Leave its DNS where it is, and enter this server's address there.
        </Notice>
      )}
      <Ends>
        <ToDomain
          projectId={projectId}
          name={zone.name}
          onClose={onClose}
          look={`${buttonClasses({ variant: "primary", size: "md" })} flex-1 text-center`}
        >
          Look through its records
        </ToDomain>
        <Button size="md" onClick={onClose}>
          Done
        </Button>
      </Ends>
    </div>
  );
}
