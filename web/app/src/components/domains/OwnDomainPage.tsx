// SPDX-License-Identifier: AGPL-3.0-only

import { timestampMs } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  AccountState,
  DomainKey,
  DomainRenewal,
  HolderProof,
  HostingService,
  type OwnDomain,
  OwnDomainService,
  OwnDomainState,
  type ReadOwnDomainResponse,
} from "@innkeeper/api";
import {
  Badge,
  Button,
  buttonClasses,
  Card,
  Checkbox,
  ChoiceGroup,
  Notice,
  SelectField,
  TextArea,
} from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { type FormEvent, type ReactNode, useRef, useState } from "react";
import { countriesIn } from "../../lib/countries.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate, formatTime, sentence } from "../../lib/format.ts";
import { HolderFields } from "../../shop/DomainParts.tsx";
import { domainWords } from "../../shop/domainWords.ts";
import { asked, holderDraft, holderOf, missingInHolder } from "../../shop/holder.ts";
import { addressesIn } from "../../shop/parts.tsx";
import { shopWords } from "../../shop/words.ts";
import { CopyField } from "../panel/CopyField.tsx";
import { Moving } from "./Moving.tsx";
import { AGAIN, badgeOf } from "./OwnDomains.tsx";
import { isMoving, serversOf, targetText } from "./target.ts";
import { useAction } from "./useAction.ts";

/** One domain that a customer has: where it leads, whose it is, and how it moves away. */
export function OwnDomainPage({
  customerId,
  domainId,
  canManage,
}: {
  customerId: string;
  domainId: string;
  canManage: boolean;
}) {
  const { data, error, refetch } = useQuery(
    OwnDomainService.method.readOwnDomain,
    { customerId, id: domainId },
    {
      refetchInterval: (q) =>
        q.state.data?.domain && isMoving(q.state.data.domain) ? AGAIN : false,
    },
  );
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  const d = data?.domain;
  if (!data || !d) return <p className="text-fg-muted">Loading…</p>;
  const badge = badgeOf(d);
  const part = { customerId, data, domain: d, canManage, onChange: refetch };
  return (
    <div className="flex max-w-3xl flex-col gap-6">
      <div className="flex flex-col gap-1">
        <div className="flex flex-wrap items-center gap-3">
          <h1 className="min-w-0 text-2xl font-semibold break-all">{d.name}</h1>
          <Badge tone={badge.tone}>{badge.text}</Badge>
        </div>
        <p className="text-fg-muted">{about(d, data.registrar)}</p>
      </div>
      {d.state === OwnDomainState.LEFT && d.leads?.projectId && (
        <p>
          Its DNS is still in <Target of={d.leads} name={d.name} />. It counts as long as the new
          provider leaves the name servers as they are.
        </p>
      )}
      <OwnNews {...part} />
      {d.state === OwnDomainState.THERE && (
        <Card title="Where it leads">
          <Leads {...part} />
        </Card>
      )}
      {hasHolder(d) && (
        <Card title="Whose it is" description={rights}>
          <Whose {...part} />
        </Card>
      )}
      {d.state === OwnDomainState.THERE && (
        <Card title="Moving it to another provider">
          <Away {...part} />
        </Card>
      )}
    </div>
  );
}

/** What the holder of a domain is. */
export const rights =
  "The holder has the rights to it. The registry and the registrar have these details.";

/** Whether its holder can be seen and changed. */
export const hasHolder = (d: OwnDomain) =>
  [OwnDomainState.COMING, OwnDomainState.THERE].includes(d.state) && !d.move;

/** What is going on with a domain, or wants its owners: nothing for one that is as it should be. */
export function OwnNews({
  says = true,
  ...p
}: PartProps & {
  /** Whether it says as well that all is in order. */
  says?: boolean;
}) {
  const { customerId, domain: d, canManage } = p;
  return (
    <>
      {d.move && <Moving {...p} move={d.move} />}
      {d.state === OwnDomainState.COMING && !d.move && (
        <Notice tone="info">
          {d.late
            ? "This takes longer than usual. We know of it, and see to it."
            : "It is being registered. That takes some minutes, and you get an email once it is there."}
        </Notice>
      )}
      {d.proof !== HolderProof.UNSPECIFIED && <Proof {...p} />}
      {d.state === OwnDomainState.THERE && (
        <NextYear customerId={customerId} domain={d} says={says} />
      )}
      {d.state === OwnDomainState.OUT && (
        <RanOut customerId={customerId} domain={d} canManage={canManage} />
      )}
    </>
  );
}

export interface PartProps {
  customerId: string;
  data: ReadOwnDomainResponse;
  domain: OwnDomain;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}

function about(d: OwnDomain, registrar: string): string {
  if (d.state === OwnDomainState.WENT_BACK) {
    return `Its contract is over, and it went back to its registry${d.leftAt ? ` on ${formatDate(d.leftAt)}` : ""}. Anybody can register it now.`;
  }
  if (d.state === OwnDomainState.LEFT) {
    return `It is with another provider${d.leftAt ? ` since ${formatDate(d.leftAt)}` : ""}. Its contract here has ended.`;
  }
  const ran = d.endsAt ? ` on ${formatDate(d.endsAt)}` : "";
  if (d.state === OwnDomainState.OUT) return `It ran out${ran}, and was with ${registrar}.`;
  if (d.state === OwnDomainState.GONE) {
    return `It ran out${ran}, and nobody had it back in time. The registry has it again, and anybody can register it.`;
  }
  if (d.move)
    return `You have it with another provider. It is to move to ${registrar}, where we look after it.`;
  if (d.state === OwnDomainState.COMING) return `It is ordered, and comes from ${registrar}.`;
  return `Registered${d.endsAt ? ` until ${formatDate(d.endsAt)}` : ""}, with ${registrar}.`;
}

/** The holder has to confirm their address. */
function Proof({ customerId, domain: d, canManage, onChange }: PartProps) {
  const client = createClient(OwnDomainService, useTransport());
  const { busy, error, run } = useAction(onChange);
  const [sent, setSent] = useState(false);
  const late = d.proof === HolderProof.LATE;
  return (
    <Notice
      tone={late ? "danger" : "warning"}
      title={late ? "It does not work now" : "Somebody has to confirm an email address"}
    >
      <div className="flex flex-col items-start gap-3">
        <p>
          The registrar wrote to {d.holderEmail || "the holder"}, and waits for an answer.{" "}
          {late
            ? "As soon as somebody clicks on the link in that email, the domain works again."
            : `Click on the link in that email${d.proofBy ? ` by ${formatDate(d.proofBy)}` : ""}, or the domain stops working.`}{" "}
          If the address is not right, change it below.
        </p>
        {error && <p className="font-medium">{error}</p>}
        {canManage &&
          (sent ? (
            <p role="status">It is on its way once more.</p>
          ) : (
            <Button
              busy={busy !== ""}
              onClick={async () => {
                const again = () => client.remindOwnHolder({ customerId, id: d.id });
                if (await run("remind", again)) setSent(true);
              }}
            >
              Have the email sent again
            </Button>
          ))}
      </div>
    </Notice>
  );
}

const plain = "underline underline-offset-4";

/** Whether it goes on for another year (ADR-0053, decisions 24 and 30). */
function NextYear({
  customerId,
  domain: d,
  says,
}: {
  customerId: string;
  domain: OwnDomain;
  says: boolean;
}) {
  const until = d.endsAt ? formatDate(d.endsAt) : "the end of its year";
  const have = (
    <Link to="/panel/products" className={plain}>
      What you have
    </Link>
  );
  if (d.goesBackAt) {
    return (
      <Notice tone="warning" title={`It goes back to its registry on ${formatTime(d.goesBackAt)}`}>
        Its contract is over, as you withdrew from it. Then your site and your mail stop working
        there, and anybody can register it. If you want to keep it, get the code below before that.
        Then it stays until you have moved it to another provider.
      </Notice>
    );
  }
  if (d.renewal === DomainRenewal.ENDS) {
    const over = !!d.contractEndsOn && timestampMs(d.contractEndsOn) < Date.now();
    return (
      <Notice tone="warning" title={`It is not renewed, and runs out on ${until}`}>
        Its contract {over ? "has ended" : "ends"}
        {d.contractEndsOn && ` on ${formatDate(d.contractEndsOn)}`}. Once it has run out, your site
        and your mail stop working there, and later anybody can take it. If you want to keep it,{" "}
        {over ? (
          "ask us, or move it to another provider before."
        ) : (
          <>let it go on under {have}, or move it to another provider before.</>
        )}
      </Notice>
    );
  }
  if (!d.billId) {
    return says && d.renewal === DomainRenewal.RENEWS ? (
      <p className="text-sm text-fg-muted">
        It renews by itself each year. You can end that under {have}.
      </p>
    ) : null;
  }
  const strict = d.renewal === DomainRenewal.UNPAID;
  return (
    <Notice
      tone={strict ? "warning" : "info"}
      title={`Its next year is not paid yet${d.payBy ? `: please do that by ${formatDate(d.payBy)}` : ""}`}
    >
      <div className="flex flex-col items-start gap-3">
        <p>
          {strict
            ? `Otherwise it runs out on ${until}. Then your site and your mail stop working there, and later anybody can take it.`
            : `It is registered until ${until} for now.`}
        </p>
        <Link
          to="/panel/bills/$customerId/$invoiceId"
          params={{ customerId, invoiceId: d.billId }}
          className={buttonClasses({ variant: "secondary" })}
        >
          See the bill
        </Link>
      </div>
    </Notice>
  );
}

/** One that ran out, and how it comes back (ADR-0053, decision 25). */
function RanOut({
  customerId,
  domain: d,
  canManage,
}: {
  customerId: string;
  domain: OwnDomain;
  canManage: boolean;
}) {
  const over = "Your site and your mail do not work there now.";
  if (d.comesBack && d.late) {
    return (
      <Notice tone="warning" title="We are looking into it">
        {over} Its next year is paid, so this should not have happened. You get an email as soon as
        we know more.
      </Notice>
    );
  }
  if (d.comesBack) {
    return (
      <Notice tone="info" title="We are getting it back">
        {over} You get an email once it is there again.
      </Notice>
    );
  }
  const until = d.backUntil && `It is possible until ${formatDate(d.backUntil)}.`;
  const after = "After that, anybody can take it.";
  if (d.billId) {
    return (
      <Notice tone="danger" title="You can still have it back">
        <div className="flex flex-col items-start gap-3">
          <p>
            {over} Pay its bill
            {d.backEarly && d.backEarlyUntil && ` by ${formatDate(d.backEarlyUntil)}`}, and it comes
            back by itself. {!d.backEarly && until}
          </p>
          <Link
            to="/panel/bills/$customerId/$invoiceId"
            params={{ customerId, invoiceId: d.billId }}
            className={buttonClasses({ variant: "secondary" })}
          >
            See the bill
          </Link>
        </div>
      </Notice>
    );
  }
  return (
    <Notice tone="danger" title="You can still have it back">
      <div className="flex flex-col items-start gap-3">
        <p>
          {over}{" "}
          {d.backEarly
            ? `${d.backEarlyUntil ? `Until ${formatDate(d.backEarlyUntil)}` : "For now"}, that costs what a year costs. Later, the registry wants more for it.`
            : "The registry wants more for that by now than for a year."}{" "}
          {until && `${until} ${after}`}
        </p>
        {canManage && (
          <Link
            to="/panel/order"
            search={{ customer: customerId, back: d.id }}
            className={buttonClasses({ variant: "primary" })}
          >
            Have it back…
          </Link>
        )}
      </div>
    </Notice>
  );
}

/** Where it leads (ADR-0053, decision 21). */
export function Leads(p: PartProps) {
  const { customerId, domain: d, canManage, onChange } = p;
  const client = createClient(OwnDomainService, useTransport());
  const { busy, error, run } = useAction(onChange);
  const [open, setOpen] = useState(false);
  const back = () =>
    client.leadOwnDomain({
      customerId,
      id: d.id,
      projectId: d.leads?.projectId ?? "",
      nameServers: d.leads?.nameServers ?? [],
    });
  return (
    <div className="flex flex-col items-start gap-4">
      {d.nowhere ? (
        <Notice tone="warning">
          It leads to {d.leads && targetText(d.leads)}, which has no DNS for it any more. Nobody
          finds it. Choose where it is to lead.
        </Notice>
      ) : (
        d.leads && (
          <p className="break-words">
            To <Target of={d.leads} name={d.name} />
            {d.leads.projectId ? ". Its records are there, under Domains." : "."}
          </p>
        )
      )}
      {d.key === DomainKey.REFUSED && d.leads?.projectId && (
        <p className="text-sm text-fg-muted">
          Its DNS is not signed, as the registrar does not take the key for that. It works all the
          same.
        </p>
      )}
      {d.to && (
        <Notice
          tone={d.late ? "warning" : "info"}
          title={sentence(`it is to lead to ${targetText(d.to)}`)}
        >
          <div className="flex flex-col items-start gap-3">
            <p>
              {d.late
                ? "This takes longer than usual. We know of it, and see to it."
                : d.toBy
                  ? `Its DNS is signed, and everybody has to forget that first. It is done about ${formatTime(d.toBy)}. Until then, all stays as it is.`
                  : "This takes some minutes. It can take up to two days until everybody in the world has it."}
            </p>
            {canManage && !d.nowhere && (
              <Button busy={busy === "back"} onClick={() => void run("back", back)}>
                Leave it where it is
              </Button>
            )}
          </div>
        </Notice>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      {canManage && !open && !d.to && (
        <Button onClick={() => setOpen(true)}>Have it lead elsewhere…</Button>
      )}
      {open && !d.to && <LeadForm {...p} onClose={() => setOpen(false)} />}
    </div>
  );
}

function Target({ of: t, name }: { of: NonNullable<OwnDomain["leads"]>; name: string }) {
  if (!t.projectId) return <strong className="font-medium">{t.nameServers.join(", ")}</strong>;
  return (
    <>
      the project{" "}
      <Link
        to="/panel/projects/$projectId/{-$section}/{-$item}/{-$part}"
        params={{ projectId: t.projectId, section: "domains", item: name }}
        className="font-medium underline underline-offset-4"
      >
        {t.projectName}
      </Link>
    </>
  );
}

function LeadForm({
  customerId,
  data,
  domain: d,
  onChange,
  onClose,
}: PartProps & { onClose: () => void }) {
  const client = createClient(OwnDomainService, useTransport());
  const { busy, error, run } = useAction(onChange);
  const projects = useQuery(HostingService.method.listAccounts, {});
  // Its DNS can be in one of them. With DNS in one already, that is the one.
  const others =
    projects.data?.accounts.filter(
      (a) =>
        a.customerId === customerId &&
        !a.suspension &&
        a.state !== AccountState.REMOVING &&
        (d.nowhere || a.id !== d.leads?.projectId),
    ) ?? [];
  const hasHere = !!d.leads?.projectId && !d.nowhere;
  const canHere = data.leadsHere && others.length > 0 && !hasHere;
  const [wantsAway, setAway] = useState(false);
  const away = wantsAway || !canHere;
  const [wanted, setWanted] = useState("");
  const project = others.find((a) => a.id === wanted) ?? others[0];
  const [text, setText] = useState("");
  const [tried, setTried] = useState(false);
  const servers = serversOf(text);
  const few = away && servers.length < 2;
  if (projects.isPending) return <p className="text-fg-muted">Loading…</p>;
  async function submit(event: FormEvent) {
    event.preventDefault();
    setTried(true);
    if (few) return;
    const done = await run("lead", () =>
      client.leadOwnDomain({
        customerId,
        id: d.id,
        projectId: away ? "" : (project?.id ?? ""),
        nameServers: away ? servers : [],
      }),
    );
    if (done) onClose();
  }
  return (
    <form
      onSubmit={submit}
      noValidate
      aria-label="Have it lead elsewhere"
      className="flex w-full flex-col gap-5 border-t border-line pt-5"
    >
      {canHere && (
        <ChoiceGroup
          legend="To where"
          name="to"
          value={away ? "away" : "here"}
          onChange={(v) => setAway(v === "away")}
          choices={[
            { value: "here", label: "To a project here", hint: "Its DNS is made there." },
            { value: "away", label: "To name servers elsewhere" },
          ]}
        />
      )}
      {!away && project && (
        <SelectField label="Project" value={project.id} onChange={(e) => setWanted(e.target.value)}>
          {others.map((a) => (
            <option key={a.id} value={a.id}>
              {a.name}
            </option>
          ))}
        </SelectField>
      )}
      {away && (
        <>
          <TextArea
            label="Name servers"
            hint="At least two, such as ns1.example.com. Whoever has its DNS then tells you theirs."
            error={tried && few ? "Enter at least two name servers" : undefined}
            rows={3}
            autoCapitalize="none"
            autoComplete="off"
            spellCheck={false}
            value={text}
            onChange={(e) => setText(e.target.value)}
          />
          {hasHere && (
            <Notice tone="warning">
              From then on, only what is entered there counts. If your site or your mail is to stay
              here, take its records along: they are in the project {d.leads?.projectName}, under
              Domains.
            </Notice>
          )}
        </>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      <Buttons busy={busy !== ""} onClose={onClose}>
        Have it lead there
      </Buttons>
    </form>
  );
}

function Buttons({
  busy,
  onClose,
  children,
}: {
  busy: boolean;
  onClose: () => void;
  children: ReactNode;
}) {
  return (
    <div className="flex flex-wrap gap-3">
      <Button type="submit" variant="primary" busy={busy}>
        {children}
      </Button>
      <Button disabled={busy} onClick={onClose}>
        Cancel
      </Button>
    </div>
  );
}

const countries = countriesIn("en");

/** Whose it is. */
export function Whose(p: PartProps) {
  const { data, domain: d, canManage } = p;
  const [open, setOpen] = useState(false);
  const h = data.holder;
  const country = countries.find((c) => c.code === h?.country)?.name ?? h?.country;
  const lines = [
    h?.firm,
    `${h?.firstName} ${h?.lastName}`.trim(),
    h?.street,
    [h?.postcode, h?.city].filter(Boolean).join(" "),
    h?.region,
    country,
    h?.email,
    h?.phone,
  ].filter(Boolean);
  return (
    <div className="flex flex-col items-start gap-4">
      {!open && (
        <address className="text-sm break-words not-italic">
          {lines.map((line) => (
            <span key={line} className="block">
              {line}
            </span>
          ))}
        </address>
      )}
      {canManage && !open && <Button onClick={() => setOpen(true)}>Change the holder…</Button>}
      {open && <HolderForm key={d.id} {...p} onClose={() => setOpen(false)} />}
    </div>
  );
}

function HolderForm({
  customerId,
  data,
  domain: d,
  onChange,
  onClose,
}: PartProps & { onClose: () => void }) {
  const client = createClient(OwnDomainService, useTransport());
  const { busy, error, run } = useAction(onChange);
  const [holder, setHolder] = useState(() => holderDraft(data.holder, "DE"));
  const [ticked, setTicked] = useState("");
  const [tried, setTried] = useState(false);
  const form = useRef<HTMLFormElement>(null);
  const w = domainWords.en;
  const missing = missingInHolder(holder, w, shopWords.en.required);
  const agreed = ticked === data.agreement;
  const other = holder.email.trim() !== data.holder?.email;
  async function submit(event: FormEvent) {
    event.preventDefault();
    setTried(true);
    const open = asked(holder, data.asks).some((q) => !holder.answers[q]);
    if (Object.keys(missing).length > 0 || open || !agreed) {
      requestAnimationFrame(() =>
        form.current?.querySelector<HTMLElement>("[aria-invalid=true]")?.focus(),
      );
      return;
    }
    const done = await run("holder", () =>
      client.changeOwnHolder({
        customerId,
        id: d.id,
        holder: holderOf(holder, data.asks),
        agreed: data.agreement,
      }),
    );
    if (done) onClose();
  }
  return (
    <form
      ref={form}
      onSubmit={submit}
      noValidate
      aria-label="Change the holder"
      className="flex w-full flex-col gap-6"
    >
      <div className="flex flex-col gap-4">
        <HolderFields
          draft={holder}
          onChange={setHolder}
          asks={data.asks}
          missing={missing}
          tried={tried}
          language="en"
        />
      </div>
      {other && d.state === OwnDomainState.THERE && (
        <Notice tone="info">
          The registrar may write to {holder.email.trim() || "the new address"}, and want an answer
          within some days. Without one, the domain stops working.
        </Notice>
      )}
      <div className="flex flex-col gap-2">
        <Checkbox
          label={data.agreement}
          checked={agreed}
          aria-invalid={tried && !agreed}
          error={tried && !agreed ? "It cannot be changed without this." : undefined}
          onChange={(e) => setTicked(e.target.checked ? data.agreement : "")}
        />
        <p className="flex flex-wrap gap-x-4 gap-y-1 text-sm">
          {addressesIn(data.agreement).map((url) => (
            <a
              key={url}
              href={url}
              target="_blank"
              rel="noreferrer"
              className="underline underline-offset-4"
            >
              {new URL(url).hostname.replace(/^www\./, "")}
            </a>
          ))}
        </p>
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
      <Buttons busy={busy !== ""} onClose={onClose}>
        Change the holder
      </Buttons>
    </form>
  );
}

/** The rule about a change of the holder is ICANN's, and countries have their own. */
const hasRule = (name: string) => name.slice(name.lastIndexOf(".") + 1).length > 2;

/** Its lock, and how it moves to another provider (ADR-0053, decision 29). */
export function Away({ customerId, domain: d, canManage, onChange }: PartProps) {
  const client = createClient(OwnDomainService, useTransport());
  const { busy, error, run } = useAction(onChange);
  const [asked, setAsked] = useState(false);
  const [code, setCode] = useState("");
  const lock = (locked: boolean) => () => client.lockOwnDomain({ customerId, id: d.id, locked });
  return (
    <div className="flex flex-col items-start gap-4">
      <p>
        {d.locked
          ? "It is locked: nobody can move it away."
          : d.lockable
            ? "It is not locked: whoever has its code can move it away."
            : "Its registry has no lock: whoever has its code can move it away."}
      </p>
      {d.codeReadAt && !code && (
        <p>
          Somebody got its code on {formatTime(d.codeReadAt)}. Once it has moved, its contract here
          ends by itself.
        </p>
      )}
      {d.staysUntil && (
        <p className="text-sm text-fg-muted">
          It is new. Until {formatDate(d.staysUntil)}, a move can be refused.
        </p>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      {code && (
        <div className="flex w-full flex-col gap-3" role="status">
          <CopyField label="Code" value={code} caption={`The code of ${d.name}`} />
          <p className="text-sm">
            Enter it with your new provider, and nowhere else: whoever has it can take the domain.
            We do not keep it.{" "}
            {d.leads?.projectId &&
              "If your site or your mail is to stay here, have them leave the name servers as they are."}
          </p>
        </div>
      )}
      {canManage && asked && (
        <div className="flex flex-col items-start gap-3">
          <p>
            {d.locked && "Its lock goes, and "}
            {d.locked ? "all" : "All"} owners get an email. It costs nothing, and the rest of its
            year moves along.
            {hasRule(d.name) &&
              " If you want to change its holder, do that once it has moved: a change just before can keep it here for 60 days."}
          </p>
          <div className="flex flex-wrap gap-3">
            <Button
              variant="primary"
              busy={busy === "code"}
              onClick={async () => {
                const read = async () =>
                  setCode((await client.readMovingCode({ customerId, id: d.id })).code);
                if (await run("code", read)) setAsked(false);
              }}
            >
              Show me the code
            </Button>
            <Button disabled={busy !== ""} onClick={() => setAsked(false)}>
              Cancel
            </Button>
          </div>
        </div>
      )}
      {canManage && !asked && (
        <div className="flex flex-wrap gap-3">
          {!code && <Button onClick={() => setAsked(true)}>Get the code…</Button>}
          {!d.locked && d.lockable && (
            <Button
              busy={busy === "lock"}
              onClick={async () => {
                if (await run("lock", lock(true))) setCode("");
              }}
            >
              Lock it
            </Button>
          )}
          {d.locked && (
            <Button busy={busy === "unlock"} onClick={() => void run("unlock", lock(false))}>
              Unlock it
            </Button>
          )}
        </div>
      )}
    </div>
  );
}
