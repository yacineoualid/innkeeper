// SPDX-License-Identifier: AGPL-3.0-only

// How somebody finds a domain, and says whose it is to be. Nothing here knows whether that is in the
// panel or in the shop.

import { DomainFree, DomainQuestion, type FoundDomain, type FoundDomains } from "@innkeeper/api";
import { Badge, Button, Checkbox, Field, Notice, SelectField } from "@innkeeper/ui";
import { useEffect, useId, useMemo, useRef, useState } from "react";
import { countriesIn } from "../lib/countries.ts";
import { errorMessage } from "../lib/errors.ts";
import { moneyText } from "../lib/money.ts";
import { hasRegion } from "./buyer.ts";
import { domainWords } from "./domainWords.ts";
import { answersTo, asked, type HolderDraft, type HolderField, inEurope } from "./holder.ts";
import { Part } from "./parts.tsx";
import { type Language, shopWords } from "./words.ts";

/** Looks for names, and has somebody choose one. */
export function Finder({
  find,
  onChoose,
  onMove,
  quiet = false,
  begins = "",
  atOnce = false,
  error: missing,
  language,
}: {
  find: (text: string, page: number) => Promise<FoundDomains | undefined>;
  onChoose: (domain: FoundDomain) => void;
  /** For one that they have with somebody else, where that is possible. */
  onMove?: (domain: FoundDomain) => void;
  /** There is another button on the page that matters more. */
  quiet?: boolean;
  /** What stands in the field at first. */
  begins?: string;
  /** Looks for it without a click: they have clicked on another page. */
  atOnce?: boolean;
  /** Said at the field, if nothing was chosen that has to be. */
  error?: string;
  language: Language;
}) {
  const w = domainWords[language];
  const [text, setText] = useState(begins);
  const [found, setFound] = useState<FoundDomains>();
  const [busy, setBusy] = useState<"new" | "more">();
  const [error, setError] = useState<string>();
  // What the names are about that stand there, and the last page of them.
  const at = useRef({ text: "", page: 0 });

  async function look(next: { text: string; page: number }) {
    setBusy(next.page === 0 ? "new" : "more");
    setError(undefined);
    try {
      const got = await find(next.text, next.page);
      if (!got) return;
      at.current = next;
      setFound((old) =>
        next.page > 0 && old ? { ...got, domains: [...old.domains, ...got.domains] } : got,
      );
    } catch (e) {
      setError(errorMessage(e));
      if (next.page === 0) setFound(undefined);
    } finally {
      setBusy(undefined);
    }
  }
  function begin() {
    if (text.trim() && !busy) void look({ text: text.trim(), page: 0 });
  }

  const began = useRef(false);
  useEffect(() => {
    if (began.current || !atOnce) return;
    began.current = true;
    begin();
  });

  const free = found?.domains.filter((d) => d.free === DomainFree.YES).length ?? 0;
  return (
    <div className="flex flex-col gap-6">
      {/* No form of its own: in the shop, it stands within that of the order. */}
      <search className="grid items-start gap-3 sm:grid-cols-[minmax(0,1fr)_max-content]">
        <Field
          label={w.search}
          hint={w.searchHint}
          error={missing}
          autoCapitalize="none"
          autoComplete="off"
          spellCheck={false}
          inputMode="url"
          enterKeyHint="search"
          maxLength={253}
          value={text}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => {
            if (e.key !== "Enter") return;
            e.preventDefault(); // it looks, and does not order
            begin();
          }}
        />
        <div className="sm:mt-7">
          <Button
            variant={quiet ? "secondary" : "primary"}
            onClick={begin}
            busy={busy === "new"}
            disabled={!text.trim() || busy === "more"}
          >
            {w.look}
          </Button>
        </div>
      </search>
      <div className="flex flex-col gap-4" aria-busy={!!busy}>
        <p role="status" className="text-fg-muted empty:hidden">
          {busy === "new"
            ? w.looking
            : found && found.domains.length > 0 && w.sum(free, found.domains.length)}
        </p>
        {error && <Notice tone="danger">{error}</Notice>}
        {found && !found.label && <Notice tone="warning">{w.noName}</Notice>}
        {found?.label && found.changed && <Notice tone="info">{w.changed(found.label)}</Notice>}
        {found?.otherEnding && <Notice tone="info">{w.otherEnding(found.otherEnding)}</Notice>}
        {found && found.domains.length > 0 && (
          <ul
            aria-label={w.found}
            className="divide-y divide-line rounded-xl border border-line bg-surface px-5"
          >
            {found.domains.map((d) => (
              <Found
                key={d.name}
                domain={d}
                onChoose={onChoose}
                onMove={onMove}
                language={language}
              />
            ))}
          </ul>
        )}
        {found?.more && (
          <div>
            <Button
              busy={busy === "more"}
              onClick={() => void look({ text: at.current.text, page: at.current.page + 1 })}
            >
              {w.more}
            </Button>
          </div>
        )}
      </div>
    </div>
  );
}

/**
 * Names for whoever has none yet (ADR-0056, decision 19). A language model thinks of them, and only what is free
 * comes here.
 */
export function Ideas({
  suggest,
  onChoose,
  language,
}: {
  suggest: (about: string) => Promise<FoundDomain[]>;
  onChoose: (domain: FoundDomain) => void;
  language: Language;
}) {
  const w = domainWords[language];
  const [open, setOpen] = useState(false);
  const [about, setAbout] = useState("");
  const [names, setNames] = useState<FoundDomain[]>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function think() {
    if (!about.trim() || busy) return;
    setBusy(true);
    setError(undefined);
    setNames(undefined);
    try {
      setNames(await suggest(about.trim()));
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  if (!open) {
    return (
      <div>
        <Button onClick={() => setOpen(true)}>{w.ideas.title}</Button>
      </div>
    );
  }
  return (
    <section aria-label={w.ideas.title} className="flex flex-col gap-4">
      <div className="grid items-start gap-3 sm:grid-cols-[minmax(0,1fr)_max-content]">
        <Field
          label={w.ideas.about}
          hint={w.ideas.hint}
          autoComplete="off"
          enterKeyHint="go"
          maxLength={100}
          value={about}
          onChange={(e) => setAbout(e.target.value)}
          onKeyDown={(e) => {
            if (e.key !== "Enter") return;
            e.preventDefault(); // it thinks, and does not order
            void think();
          }}
        />
        <div className="sm:mt-7">
          <Button busy={busy} disabled={!about.trim()} onClick={() => void think()}>
            {w.ideas.button}
          </Button>
        </div>
      </div>
      <p role="status" className="text-fg-muted empty:hidden">
        {busy ? w.ideas.thinking : names?.length === 0 && w.ideas.none}
      </p>
      {error && <Notice tone="danger">{error}</Notice>}
      {names && names.length > 0 && (
        <>
          <ul
            aria-label={w.ideas.found}
            className="divide-y divide-line rounded-xl border border-line bg-surface px-5"
          >
            {names.map((d) => (
              <Found key={d.name} domain={d} onChoose={onChoose} language={language} />
            ))}
          </ul>
          <p className="text-sm text-fg-muted">{w.ideas.note}</p>
        </>
      )}
    </section>
  );
}

function Found({
  domain: d,
  onChoose,
  onMove,
  language,
}: {
  domain: FoundDomain;
  onChoose: (domain: FoundDomain) => void;
  onMove?: (domain: FoundDomain) => void;
  language: Language;
}) {
  const w = domainWords[language];
  const free = d.free === DomainFree.YES;
  return (
    <li className="flex flex-wrap items-center gap-x-4 gap-y-2 py-3">
      <span
        className={`min-w-0 flex-1 basis-40 break-all ${free ? "font-medium" : "text-fg-muted"}`}
      >
        {d.name}
      </span>{" "}
      <Badge tone={free ? "success" : "neutral"}>{w.free[d.free]}</Badge>{" "}
      {free && d.each && <span className="text-sm">{w.aYear(moneyText(d.each, language))}</span>}{" "}
      {free && (
        <Button aria-label={`${w.choose}: ${d.name}`} onClick={() => onChoose(d)}>
          {w.choose}
        </Button>
      )}{" "}
      {onMove && d.canMove && (
        <Button aria-label={`${w.move.button}: ${d.name}`} onClick={() => onMove(d)}>
          {w.move.button}
        </Button>
      )}
    </li>
  );
}

interface HolderProps {
  draft: HolderDraft;
  onChange: (draft: HolderDraft) => void;
  asks: DomainQuestion[];
  /** What is wrong, by field. It is shown once somebody clicked on the button. */
  missing: Partial<Record<HolderField, string>>;
  tried: boolean;
  language: Language;
}

/** Whose it is to be. The registry learns all of this. */
export function HolderPart(p: HolderProps) {
  const w = domainWords[p.language];
  return (
    <Part title={w.holder}>
      <p className="text-sm text-fg-muted">{w.holderText}</p>
      <HolderFields {...p} />
    </Part>
  );
}

/**
 * Whose it is to be, for somebody who has just said who they are: it is theirs, unless they say
 * something else. Only what is missing is asked for.
 */
export function BuyerHolder({
  other,
  onOther,
  ...p
}: HolderProps & { other: boolean; onOther: (other: boolean) => void }) {
  const w = domainWords[p.language];
  return (
    <section aria-label={w.holder} className="flex flex-col gap-4 border-t border-line pt-5">
      <h3 className="font-semibold">{w.holder}</h3>
      <p className="text-sm text-fg-muted">{other ? w.holderText : w.holderYou}</p>
      <Checkbox
        label={w.somebodyElse}
        checked={other}
        onChange={(e) => onOther(e.target.checked)}
      />
      <HolderFields {...p} short={!other} />
    </section>
  );
}

/** The fields for a holder, without a heading. */
export function HolderFields({
  draft: d,
  onChange,
  asks,
  missing,
  tried,
  short = false,
  language,
}: HolderProps & {
  /** The address stands above already. */
  short?: boolean;
}) {
  const w = domainWords[language];
  const countries = useMemo(() => countriesIn(language), [language]);
  // The page has other addresses, and browsers keep them apart by this.
  const section = `section-${useId().replace(/\W/g, "")}`;
  const field = (name: HolderField, autoComplete: string, maxLength = 100) => ({
    label: w.fields[name],
    error: tried ? missing[name] : undefined,
    autoComplete: `${section} ${autoComplete}`,
    maxLength,
    value: d[name],
    onChange: (e: { target: { value: string } }) => onChange({ ...d, [name]: e.target.value }),
  });
  return (
    <>
      {!short && (
        <Checkbox
          label={w.forFirm}
          checked={d.forFirm}
          onChange={(e) => onChange({ ...d, forFirm: e.target.checked })}
        />
      )}
      {!short && d.forFirm && <Field required {...field("firm", "organization")} />}
      <div className="grid items-start gap-4 sm:grid-cols-2">
        <Field required {...field("firstName", "given-name", 60)} />
        <Field required {...field("lastName", "family-name", 60)} />
      </div>
      {!short && (
        <>
          <Field required hint={w.streetHint} {...field("street", "address-line1")} />
          <div className="grid items-start gap-4 sm:grid-cols-[8rem_1fr]">
            <Field required {...field("postcode", "postal-code", 20)} />
            <Field required {...field("city", "address-level2")} />
          </div>
          {hasRegion(d.country) && <Field required {...field("region", "address-level1")} />}
          <SelectField
            label={w.fields.country}
            autoComplete={`${section} country`}
            value={d.country}
            onChange={(e) => onChange({ ...d, country: e.target.value })}
          >
            {countries.map((c) => (
              <option key={c.code} value={c.code}>
                {c.name}
              </option>
            ))}
          </SelectField>
          <Field required type="email" hint={w.emailHint} {...field("email", "email", 254)} />
        </>
      )}
      <Field required type="tel" hint={w.phoneHint} {...field("phone", "tel", 30)} />
      {asked(d, asks).map((q) => (
        <SelectField
          key={q}
          label={w.questions[q]}
          value={d.answers[q] ?? ""}
          error={tried && !d.answers[q] ? shopWords[language].required(w.questions[q]) : undefined}
          onChange={(e) => onChange({ ...d, answers: { ...d.answers, [q]: e.target.value } })}
        >
          <option value="">{w.choice}</option>
          {q === DomainQuestion.EU_CITIZENSHIP
            ? countries
                .filter((c) => inEurope.includes(c.code))
                .map((c) => (
                  <option key={c.code} value={c.code}>
                    {c.name}
                  </option>
                ))
            : answersTo[q]?.map((a) => (
                <option key={a} value={a}>
                  {w.choices[a]}
                </option>
              ))}
        </SelectField>
      ))}
    </>
  );
}
