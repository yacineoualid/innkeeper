// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { BringService, type NewSiteDomain, SiteAddressService } from "@innkeeper/api";
import { Button, Dialog, Field, Notice, Rule, Switch } from "@innkeeper/ui";
import { type FormEvent, useId, useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { ForFirm, firmName, useFirms } from "../../../lib/firm.tsx";
import { formatTime, sentence } from "../../../lib/format.ts";
import { settingNames } from "../../../lib/settings.ts";
import { Feature, useInstallation } from "../../../lib/setup.ts";

/** The domains below which new sites have their first address, one for each firm that sells here. */
export function NewSites({
  canManage,
  ofReseller = false,
}: {
  canManage: boolean;
  /** It is inside ForFirm with the firm of a reseller, who has one domain. */
  ofReseller?: boolean;
}) {
  const sells = useInstallation().data?.features.includes(Feature.Commerce) ?? false;
  const { firms } = useFirms(sells && !ofReseller);
  if (firms.length === 0) return <NewSitesOf canManage={canManage} ofReseller={ofReseller} />;
  return firms.map((f) => (
    <ForFirm key={f.id} id={f.id}>
      <NewSitesOf canManage={canManage} of={firmName(f)} />
    </ForFirm>
  ));
}

/** The domain below which new sites have their first address (ADR-0051, decision 22). */
function NewSitesOf({
  canManage,
  of,
  ofReseller = false,
}: {
  canManage: boolean;
  of?: string;
  /** It has to lead here before it can be entered. */
  ofReseller?: boolean;
}) {
  const transport = useTransport();
  const form = useId();
  const { data, error, refetch } = useQuery(SiteAddressService.method.getNewSiteDomain, {});
  const [draft, setDraft] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [wrong, setWrong] = useState<string>();
  const client = createClient(SiteAddressService, transport);
  const d = data?.domain;
  const name = of ? `${settingNames.newSites[0]} of ${of}` : settingNames.newSites[0];

  async function run(what: () => Promise<unknown>) {
    setBusy(true);
    setWrong(undefined);
    try {
      await what();
      await refetch();
      setDraft(undefined);
    } catch (e) {
      setWrong(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  const open = draft !== undefined;
  return (
    <Rule
      name={name}
      holds={
        !data
          ? "…"
          : d?.domain
            ? d.leadsHere
              ? `Get a name below ${d.domain}`
              : `Shall get a name below ${d.domain}, which does not lead here yet`
            : "Get a name at sslip.io"
      }
      action={
        canManage &&
        data && (
          <div className="flex flex-wrap gap-2">
            {d?.domain && !d.leadsHere && (
              <Button
                busy={busy && !open}
                onClick={() => void run(() => client.lookAtNewSiteDomain({}))}
              >
                Look again
              </Button>
            )}
            <Button
              aria-label={`${d?.domain ? "Change…" : "Use a domain of yours…"} ${name}`}
              onClick={() => {
                setWrong(undefined);
                setDraft(d?.domain ?? "");
              }}
            >
              {d?.domain ? "Change…" : "Use a domain of yours…"}
            </Button>
          </div>
        )
      }
      below={
        error || (wrong && !open) ? (
          <Notice tone="danger">{wrong ?? errorMessage(error)}</Notice>
        ) : (
          d?.domain && (!d.leadsHere || d.problem) && <Lacks domain={d} />
        )
      }
    >
      {d?.domain
        ? about(d)
        : "That is a free service which somebody else runs. With a domain of yours, they get a made-up name below that, such as quiet-otter.sites.example.com, until they have a domain of their own."}
      <Dialog
        open={open}
        onOpenChange={(now) => !now && !busy && setDraft(undefined)}
        title={name}
        description="Until a site has a domain of its own, it is at a name that Innkeeper makes up."
        footer={
          <>
            <Button disabled={busy} onClick={() => setDraft(undefined)}>
              Cancel
            </Button>
            <Button type="submit" form={form} variant="primary" busy={busy}>
              Save
            </Button>
          </>
        }
      >
        <form
          id={form}
          aria-label={name}
          noValidate
          className="flex flex-col gap-4"
          onSubmit={(e: FormEvent) => {
            e.preventDefault();
            void run(() => client.setNewSiteDomain({ domain: draft ?? "" }));
          }}
        >
          <Field
            label="Domain"
            hint={`Best one that is used for nothing else: what strangers put on their sites falls back on it.${ofReseller ? " It has to lead here already, with all names below it." : ""} Empty for none. Sites that are there keep their address.`}
            placeholder="sites.example.com"
            value={draft ?? ""}
            onChange={(e) => setDraft(e.target.value)}
            autoCapitalize="none"
            autoComplete="off"
            spellCheck={false}
          />
          {wrong && <Notice tone="danger">{wrong}</Notice>}
        </form>
      </Dialog>
    </Rule>
  );
}

const about = (d: NewSiteDomain) =>
  [
    "Until they have a domain of their own.",
    d.sites === 0
      ? ""
      : d.sites === 1
        ? "One has an address there."
        : `${d.sites} have an address there.`,
    d.oneCertificate
      ? "One certificate is for all of them, as the domain’s DNS is here."
      : "Each gets a certificate of its own, of which there can be 50 a week.",
  ]
    .filter(Boolean)
    .join(" ");

/** What its DNS needs, if it does not lead here. */
function Lacks({ domain: d }: { domain: NewSiteDomain }) {
  return (
    <div className="flex flex-col gap-2">
      {!d.leadsHere && (
        <>
          <p>
            {d.found.length > 0 && `It leads to ${d.found.join(" and ")} now. `}
            Enter {d.records.length > 1 ? "these" : "this"} where the DNS of the domain is. Until it
            leads here, new sites are at sslip.io.
          </p>
          <ul aria-label="Records to enter" className="flex flex-col gap-1 font-mono text-sm">
            {d.records.map((r) => (
              <li key={r.type} className="break-all">
                {r.name} {r.type} {r.value}
              </li>
            ))}
          </ul>
          {d.lookedAt && <p className="text-fg-muted">Looked at {formatTime(d.lookedAt)}.</p>}
        </>
      )}
      {d.problem && <Notice tone="warning">{sentence(d.problem)}</Notice>}
    </div>
  );
}

/** Whether customers bring their sites here themselves, or the host does it (ADR-0066). */
export function BringSites({ canManage }: { canManage: boolean }) {
  const { data, error, refetch } = useQuery(BringService.method.readBringSettings);
  const client = createClient(BringService, useTransport());
  const [busy, setBusy] = useState(false);
  const [wrong, setWrong] = useState<string>();
  const [name] = settingNames.bring;

  async function set(customers: boolean) {
    setBusy(true);
    setWrong(undefined);
    try {
      await client.setBringSettings({ customers });
      await refetch();
    } catch (e) {
      setWrong(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  const trouble = wrong ?? (error && errorMessage(error));

  return (
    <Rule
      name={name}
      holds={
        !data
          ? "…"
          : data.customers
            ? "They can, with the backup of their account"
            : "You do it for them"
      }
      action={
        canManage &&
        data && (
          <Switch
            label={name}
            hideLabel
            checked={data.customers}
            disabled={busy}
            onChange={(on) => void set(on)}
          />
        )
      }
      below={trouble && <Notice tone="danger">{trouble}</Notice>}
    >
      {data?.customers
        ? "Whoever has an empty project uploads the backup of their cPanel account, and it fills the project. You see it under Moves. It takes no more than the project may have."
        : data &&
          "They read that they should ask you, and you bring their accounts here under Moves."}
    </Rule>
  );
}
