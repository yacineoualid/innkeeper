// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type TermsForCustomer, TermsService } from "@innkeeper/api";
import { Button, Card, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate, formatTime } from "../../lib/format.ts";
import { TermsText } from "./TermsText.tsx";

/** The host's texts for a customer's owners, who agree to them here (ADR-0045, decision 19). */
export function OwnTerms({ customerId, name }: { customerId: string; name?: string }) {
  const { data, error } = useQuery(TermsService.method.listAgreements, { customerId });
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data || data.terms.length === 0) return null;
  const title = name ? `Terms for ${name}` : "Terms";
  return (
    <Card title={title}>
      <ul aria-label={title} className="divide-y divide-line">
        {data.terms.map((t) => (
          <Item key={t.termsId} terms={t} customerId={customerId} />
        ))}
      </ul>
    </Card>
  );
}

function Item({ terms: t, customerId }: { terms: TermsForCustomer; customerId: string }) {
  const transport = useTransport();
  const queries = useQueryClient();
  const [open, setOpen] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const asked = t.asked;

  async function agree(versionId: string) {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(TermsService, transport).agree({ customerId, versionIds: [versionId] });
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      // Also after an error: there may be a newer version by now.
      await queries.invalidateQueries();
      setBusy(false);
    }
  }

  // What is asked for is open anyway.
  const readable = [t.holds, t.next].filter((v) => v !== undefined && v.id !== asked?.id);
  return (
    <li className="flex flex-col gap-3 py-3 text-sm">
      <div className="flex flex-col gap-1">
        <p className="text-base font-medium break-words">{t.name}</p>
        {t.agreement && (
          <p className="text-fg-muted">
            {t.agreement.by} agreed to version {t.agreement.number} on {formatTime(t.agreement.at)}.
          </p>
        )}
      </div>
      {readable.map(
        (v) =>
          v && (
            <div key={v.id} className="flex flex-col gap-2">
              <div className="flex flex-wrap gap-x-3">
                <span>
                  Version {v.number}
                  {v.holdsFrom && `, from ${formatDate(v.holdsFrom)} on`}
                </span>
                <button
                  type="button"
                  aria-expanded={open === v.id}
                  aria-label={`${open === v.id ? "Close" : "Read"} version ${v.number} of ${t.name}`}
                  onClick={() => setOpen(open === v.id ? undefined : v.id)}
                  className="font-medium underline underline-offset-4 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus"
                >
                  {open === v.id ? "Close" : "Read"}
                </button>
              </div>
              {open === v.id && <TermsText versionId={v.id} />}
            </div>
          ),
      )}
      {asked && (
        <div className="flex flex-col gap-3">
          <p>
            {t.agreement ? "There is a new version." : "Your host asks you to agree to this."}{" "}
            Please read it.
          </p>
          <TermsText versionId={asked.id} />
          <div>
            <Button
              variant="primary"
              busy={busy}
              onClick={() => void agree(asked.id)}
              aria-label={`I agree to ${t.name}, version ${asked.number}`}
            >
              I agree
            </Button>
          </div>
        </div>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </li>
  );
}

/** Tells a customer's owner that there is something to agree to, on the panel's first page. */
export function TermsAsked({ customerId, name }: { customerId: string; name?: string }) {
  const { data } = useQuery(TermsService.method.listAgreements, { customerId });
  const asked = data?.terms.filter((t) => t.asked) ?? [];
  if (asked.length === 0) return null;
  return (
    <Notice tone="info">
      Please read, and agree to{name && ` for ${name}`}: {asked.map((t) => t.name).join(", ")}.{" "}
      <Link to="/panel/products" className="font-medium underline underline-offset-4">
        Read
      </Link>
    </Notice>
  );
}
