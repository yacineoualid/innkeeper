// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type NewSiteDomain, SiteAddressService } from "@innkeeper/api";
import { Badge, Button, Card, Field, Notice } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { ForFirm, firmName, useFirms } from "../../lib/firm.tsx";
import { formatTime, sentence } from "../../lib/format.ts";
import { Feature, useInstallation } from "../../lib/setup.ts";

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
  ofReseller,
}: {
  canManage: boolean;
  of?: string;
  ofReseller?: boolean;
}) {
  const { data, error, refetch } = useQuery(SiteAddressService.method.getNewSiteDomain, {});
  return (
    <Card
      title={of ? `Addresses for new sites of ${of}` : "Addresses for new sites"}
      description="Until a site has a domain of its own, it is at one that Innkeeper gives it."
    >
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {data && (
        <Domain
          domain={data.domain}
          canManage={canManage}
          first={ofReseller}
          onChange={async () => void refetch()}
        />
      )}
    </Card>
  );
}

function Domain({
  domain: d,
  canManage,
  first,
  onChange,
}: {
  domain?: NewSiteDomain;
  canManage: boolean;
  /** It has to lead here before it can be entered. */
  first?: boolean;
  onChange: () => Promise<void>;
}) {
  const transport = useTransport();
  const [draft, setDraft] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const client = createClient(SiteAddressService, transport);

  async function run(what: () => Promise<unknown>) {
    setBusy(true);
    setError(undefined);
    try {
      await what();
      await onChange();
      setDraft(undefined);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="flex flex-col gap-4">
      {d?.domain ? (
        <State domain={d} />
      ) : (
        <p>
          Now that is a name at sslip.io, a free service that somebody else runs. With a domain of
          yours, it is a made-up name below that, such as quiet-otter.sites.example.com.
        </p>
      )}
      {canManage && draft === undefined && (
        <div className="flex flex-wrap gap-3">
          <Button onClick={() => setDraft(d?.domain ?? "")}>
            {d?.domain ? "Change the domain" : "Use a domain of yours"}
          </Button>
          {d?.domain && (
            <Button busy={busy} onClick={() => void run(() => client.lookAtNewSiteDomain({}))}>
              Look again
            </Button>
          )}
        </div>
      )}
      {draft !== undefined && (
        <form
          aria-label="Domain for new sites"
          noValidate
          className="flex flex-col gap-4"
          onSubmit={(e: FormEvent) => {
            e.preventDefault();
            void run(() => client.setNewSiteDomain({ domain: draft }));
          }}
        >
          <Field
            label="Domain"
            hint={`Best one that is used for nothing else: what strangers put on their sites falls back on it.${first ? " It has to lead here already, with all names below it." : ""} Empty for none. Sites that are there keep their address.`}
            placeholder="sites.example.com"
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            autoCapitalize="none"
            autoComplete="off"
            spellCheck={false}
          />
          <div className="flex gap-3">
            <Button type="submit" variant="primary" busy={busy}>
              Save
            </Button>
            <Button disabled={busy} onClick={() => setDraft(undefined)}>
              Cancel
            </Button>
          </div>
        </form>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}

function State({ domain: d }: { domain: NewSiteDomain }) {
  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-2">
        <span className="font-medium break-all">*.{d.domain}</span>
        <Badge tone={d.leadsHere ? "success" : "warning"}>
          {d.leadsHere ? "Leads here" : "Does not lead here"}
        </Badge>
      </div>
      {!d.leadsHere && (
        <div className="flex flex-col gap-2">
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
        </div>
      )}
      {d.problem && <Notice tone="warning">{sentence(d.problem)}</Notice>}
      <p className="text-sm text-fg-muted">
        {d.sites === 1 ? "One site has" : `${d.sites} sites have`} an address there.{" "}
        {d.oneCertificate
          ? "One certificate is for all of them, as the domain’s DNS is here."
          : "Each gets a certificate of its own, of which there can be 50 a week."}
        {d.lookedAt && ` Looked at ${formatTime(d.lookedAt)}.`}
      </p>
    </div>
  );
}
