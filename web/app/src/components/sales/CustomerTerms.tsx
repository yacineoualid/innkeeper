// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type Customer, TermsService } from "@innkeeper/api";
import { Card, Notice, textLink } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate, formatTime } from "../../lib/format.ts";
import { Permission } from "../../lib/session.ts";
import { Feature, useInstallation } from "../../lib/setup.ts";
import { useSide } from "../../lib/side.tsx";

/** To which of the host's texts a customer agreed, for the staff (ADR-0045, decision 19). */
export function CustomerTerms({ customer }: { customer: Customer }) {
  const sells = useInstallation().data?.features.includes(Feature.Commerce) ?? false;
  const { can } = useSide();
  const { data, error } = useQuery(
    TermsService.method.listAgreements,
    { customerId: customer.id },
    { enabled: sells && can(Permission.BillingRead) },
  );
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data) return null;
  if (data.terms.length === 0) {
    return (
      <Card title="Terms">
        <p>
          You ask nobody to agree to anything yet.{" "}
          <Link to="/console/sales/{-$section}" params={{ section: "terms" }} className={textLink}>
            Write your terms
          </Link>
        </p>
      </Card>
    );
  }
  return (
    <Card title="Terms" description={`To which of your texts ${customer.name} agreed.`}>
      <ul aria-label="Terms" className="divide-y divide-line text-sm">
        {data.terms.map((t) => (
          <li key={t.termsId} className="flex flex-col gap-1 py-3">
            <p className="font-medium break-words">{t.name}</p>
            {t.agreement && (
              <p>
                {t.agreement.by} ({t.agreement.email}) agreed to version {t.agreement.number} on{" "}
                {formatTime(t.agreement.at)}
                {t.agreement.ip && `, from ${t.agreement.ip}`}.
              </p>
            )}
            {t.asked ? (
              <p className="text-fg-muted">
                Version {t.asked.number}
                {t.asked.holdsFrom && `, from ${formatDate(t.asked.holdsFrom)} on`}: they are asked,
                and did not agree yet.
              </p>
            ) : (
              !t.agreement && <p className="text-fg-muted">Nobody is asked to agree.</p>
            )}
          </li>
        ))}
      </ul>
    </Card>
  );
}
