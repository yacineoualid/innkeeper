// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { BillingSettingsService } from "@innkeeper/api";
import { Notice } from "@innkeeper/ui";

/** What the seller's country asks of bills, before the first one (ADR-0047, decision 17). */
export function CountryRuleNotice() {
  const rule = useQuery(BillingSettingsService.method.readBillingSettings).data?.rule;
  if (!rule) return null;
  return (
    <Notice
      tone={rule.enough ? "info" : "warning"}
      title={
        rule.enough ? "What your country asks for" : "These bills are not enough in your country"
      }
    >
      <p>
        {rule.text}{" "}
        <a
          href={rule.source}
          target="_blank"
          rel="noreferrer"
          className="font-medium underline underline-offset-4"
        >
          Read more
        </a>
      </p>
    </Notice>
  );
}
