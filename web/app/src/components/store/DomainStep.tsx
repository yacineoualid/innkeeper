// SPDX-License-Identifier: AGPL-3.0-only

import { Button, ChoiceGroup, Field, SegmentedControl, Spinner } from "@innkeeper/ui";
import { Search } from "lucide-react";
import { type KeyboardEvent, useState } from "react";
import {
  type DomainResult,
  parseDomainQuery,
  searchDomains,
  suggestDomains,
} from "../../lib/checkout.ts";
import { formatMoney } from "../../lib/format.ts";

/** How long the prototype pretends a domain search takes. */
export const searchDelayMs = 400;

export type DomainChoice = "new" | "own" | "later";

/** The domain part of the checkout: search and pick, bring your own, or later. */
export function DomainStep({
  choice,
  onChoice,
  domain,
  onDomain,
  ownDomain,
  onOwnDomain,
  errors,
}: {
  choice: DomainChoice;
  onChoice: (choice: DomainChoice) => void;
  domain: DomainResult | null;
  onDomain: (domain: DomainResult | null) => void;
  ownDomain: string;
  onOwnDomain: (name: string) => void;
  errors: Record<string, string>;
}) {
  return (
    <div className="flex flex-col gap-4">
      <SegmentedControl
        legend="Which domain will your site use?"
        name="domain-choice"
        value={choice}
        onChange={(next) => {
          onChoice(next);
          if (next !== "new") onDomain(null);
        }}
        options={[
          { value: "new", label: "A new domain" },
          { value: "own", label: "One I own" },
          { value: "later", label: "Decide later" },
        ]}
      />
      {choice === "new" && <DomainSearch domain={domain} onDomain={onDomain} errors={errors} />}
      {choice === "own" && (
        <Field
          id="own-domain"
          label="Your domain"
          placeholder="example.com"
          autoComplete="off"
          spellCheck={false}
          hint="After the order, we show you which DNS records to change."
          error={errors["own-domain"]}
          value={ownDomain}
          onChange={(e) => onOwnDomain(e.target.value)}
        />
      )}
      {choice === "later" && (
        <p className="text-fg-muted">
          Your site gets a temporary address until you add a domain from your panel.
        </p>
      )}
    </div>
  );
}

function DomainSearch({
  domain,
  onDomain,
  errors,
}: {
  domain: DomainResult | null;
  onDomain: (domain: DomainResult | null) => void;
  errors: Record<string, string>;
}) {
  const [query, setQuery] = useState("");
  const [queryError, setQueryError] = useState<string | undefined>();
  const [busy, setBusy] = useState(false);
  const [results, setResults] = useState<{ label: string; found: DomainResult[] } | null>(null);

  function search() {
    const parsed = parseDomainQuery(query);
    const found = searchDomains(query);
    if (!parsed || !found) {
      setQueryError("Enter a name such as harbourbakery or harbourbakery.eu.");
      return;
    }
    setQueryError(undefined);
    setBusy(true);
    onDomain(null);
    setTimeout(() => {
      setBusy(false);
      const free = found.filter((r) => r.available);
      setResults({
        label: parsed.label,
        found: free.length > 0 ? found : [...found, ...suggestDomains(parsed.label)],
      });
      const first = found.find((r) => r.available);
      if (first) onDomain(first);
    }, searchDelayMs);
  }

  // Enter searches instead of sending the whole order.
  function onKeyDown(e: KeyboardEvent<HTMLInputElement>) {
    if (e.key === "Enter") {
      e.preventDefault();
      search();
    }
  }

  const error = queryError ?? errors["domain-query"];
  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-col gap-2 sm:flex-row sm:items-start">
        <Field
          id="domain-query"
          className="min-w-0 flex-1"
          label="Search for a domain"
          placeholder="harbourbakery"
          autoComplete="off"
          spellCheck={false}
          error={error}
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          onKeyDown={onKeyDown}
        />
        {/* Level with the input, below its label, on wider screens. */}
        <div className="sm:mt-[1.625rem]">
          <Button size="md" busy={busy} onClick={search}>
            <Search aria-hidden size={16} />
            Search
          </Button>
        </div>
      </div>
      {busy && <Spinner label="Searching…" />}
      {!busy && results && (
        <ChoiceGroup
          legend={
            results.found.some((r) => r.available && r.name.startsWith(`${results.label}.`))
              ? `Results for “${results.label}”`
              : `“${results.label}” is taken: other ideas`
          }
          name="domain"
          value={domain?.name ?? ""}
          onChange={(name) => onDomain(results.found.find((r) => r.name === name) ?? null)}
          choices={results.found.map((r) => ({
            value: r.name,
            label: r.name,
            disabled: !r.available,
            hint: r.available ? undefined : "Taken",
            aside: r.available && (
              <span className="tabular-nums">{formatMoney(r.yearlyCents)} a year</span>
            ),
          }))}
        />
      )}
    </div>
  );
}
