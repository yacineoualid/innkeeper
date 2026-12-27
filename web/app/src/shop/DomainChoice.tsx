// SPDX-License-Identifier: AGPL-3.0-only

import type { FoundDomains, Money } from "@innkeeper/api";
import { Button, ChoiceGroup, Notice } from "@innkeeper/ui";
import { sentence } from "../lib/format.ts";
import { moneyText } from "../lib/money.ts";
import { Finder } from "./DomainParts.tsx";
import { domainWords } from "./domainWords.ts";
import { isBadDomain, OwnDomain, Part } from "./parts.tsx";
import type { Language } from "./words.ts";

/** Whether they register a domain, have one, or decide that later. */
export type Which = "new" | "mine" | "later";

/** A name that they found. If it came with the link, its price is only known from the order. */
export interface Chosen {
  name: string;
  each?: Money;
}

/** Whoever says that they have a domain has to say which. */
export const isNoDomain = (domain: string) => !domain.trim() || isBadDomain(domain);

/** Which domain the new site gets (ADR-0053, decision 14). */
export function DomainChoice({
  find,
  which,
  onWhich,
  chosen,
  onChosen,
  problem,
  domain,
  onDomain,
  tried,
  language,
}: {
  find: (text: string, page: number) => Promise<FoundDomains | undefined>;
  which: Which;
  onWhich: (which: Which) => void;
  chosen?: Chosen;
  onChosen: (domain?: Chosen) => void;
  /** Why they cannot have it. */
  problem?: string;
  domain: string;
  onDomain: (domain: string) => void;
  tried: boolean;
  language: Language;
}) {
  const w = domainWords[language];
  return (
    <Part>
      <ChoiceGroup<Which>
        legend={w.yours}
        name="which"
        value={which}
        onChange={onWhich}
        choices={[
          { value: "new", label: w.register, hint: w.registerHint },
          { value: "mine", label: w.mine, hint: w.mineHint },
          { value: "later", label: w.later, hint: w.laterHint },
        ]}
      />
      {which === "mine" && (
        <OwnDomain
          value={domain}
          onChange={onDomain}
          bad={tried && isNoDomain(domain)}
          label={w.mineName}
          wrong={w.mineMissing}
          language={language}
        />
      )}
      {which === "new" && chosen && (
        <div className="flex flex-col gap-3">
          <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-line bg-surface p-5">
            <p className="min-w-0 break-all">
              <strong className="font-semibold">{chosen.name}</strong>
              {chosen.each && `, ${w.aYear(moneyText(chosen.each, language))}`}
            </p>
            <Button onClick={() => onChosen(undefined)}>{w.otherName}</Button>
          </div>
          {problem ? (
            <Notice tone="danger">{sentence(problem)}</Notice>
          ) : (
            <p className="text-sm text-fg-muted">{w.goesWith}</p>
          )}
        </div>
      )}
      {which === "new" && !chosen && (
        <Finder
          find={find}
          onChoose={onChosen}
          quiet
          error={tried ? w.chooseOne : undefined}
          language={language}
        />
      )}
    </Part>
  );
}
