// SPDX-License-Identifier: AGPL-3.0-only

import { type Foot as FootFacts, TermsRole } from "@innkeeper/api";
import { buttonClasses, Door, Menu, MenuItem, MenuSeparator } from "@innkeeper/ui";
import { Menu as MenuIcon } from "lucide-react";
import type { ReactNode } from "react";
import { useFace } from "../../lib/brand.ts";
import { at, type FrontLanguage, frontLanguages, frontWords } from "../../lib/frontWords.ts";
import { ownName } from "../../lib/languages.ts";
import { Logo } from "../Logo.tsx";
import { RunsOn } from "../RunsOn.tsx";
import { ThemeChoice, ThemeToggle } from "../ThemeToggle.tsx";

const room = "mx-auto w-full max-w-6xl px-4 sm:px-6";
const link = "underline underline-offset-4 hover:text-primary-fg";

/**
 * What is around every page that strangers see (ADR-0086): who the host is, the ways to the other pages,
 * the other language, light or dark, and at the foot what the law wants on each of them.
 */
export function Front({
  foot,
  language,
  onLanguage,
  ways = false,
  signIn = false,
  children,
}: {
  /** Unset until it is known. */
  foot?: FootFacts;
  language: FrontLanguage;
  /** Without it, the page is in this language alone. */
  onLanguage?: (language: FrontLanguage) => void;
  /** It is a page of the shop: with the ways to domains, news, help and the status page. */
  ways?: boolean;
  /** With the way into the panel. */
  signIn?: boolean;
  children: ReactNode;
}) {
  const w = frontWords[language];
  const all: [string, string][] =
    ways && foot
      ? [
          foot.domains && ([at("/store/domains", language), w.domains] as [string, string]),
          foot.news && ([at("/store/news", language), w.news] as [string, string]),
          foot.helpPages && ([at("/store/help", language), w.help] as [string, string]),
          foot.statusUrl && ([foot.statusUrl, w.status] as [string, string]),
        ].filter((x): x is [string, string] => !!x)
      : [];
  const others = onLanguage ? frontLanguages.filter((l) => l !== language) : [];
  const mark = <HostMark name={foot?.host ?? ""} />;
  return (
    <div className="flex min-h-dvh flex-col">
      <header className="border-b border-line bg-surface">
        <div className={`${room} flex min-h-16 items-center gap-x-5 py-3`}>
          {ways || foot?.shop ? (
            <a href={at("/store", language)} className="min-w-0 rounded-md">
              {mark}
            </a>
          ) : (
            <span className="min-w-0">{mark}</span>
          )}
          <div className="ms-auto hidden items-center gap-5 text-sm md:flex">
            {(all.length > 0 || signIn) && (
              <nav aria-label={w.menu} className="flex items-center gap-5">
                {all.map(([href, label]) => (
                  <a key={href} href={href} className={link}>
                    {label}
                  </a>
                ))}
                {signIn && (
                  <a href="/sign-in" className={buttonClasses({ size: "md" })}>
                    {w.signIn}
                  </a>
                )}
              </nav>
            )}
            {others.map((l) => (
              <button
                key={l}
                type="button"
                lang={l}
                onClick={() => onLanguage?.(l)}
                className={`${link} min-h-8`}
              >
                {ownName(l)}
              </button>
            ))}
            <ThemeToggle language={language} />
          </div>
          <div className="ms-auto md:hidden">
            <Menu
              align="end"
              trigger={
                <button
                  type="button"
                  aria-label={w.menu}
                  className="-me-2.5 grid size-11 place-items-center rounded-lg focus-visible:outline-2 focus-visible:outline-focus"
                >
                  <MenuIcon aria-hidden size={22} />
                </button>
              }
            >
              {all.map(([href, label]) => (
                <MenuItem key={href} href={href}>
                  {label}
                </MenuItem>
              ))}
              {signIn && <MenuItem href="/sign-in">{w.signIn}</MenuItem>}
              {others.map((l) => (
                <MenuItem key={l} lang={l} onSelect={() => onLanguage?.(l)}>
                  {ownName(l)}
                </MenuItem>
              ))}
              {(all.length > 0 || signIn || others.length > 0) && <MenuSeparator />}
              <ThemeChoice language={language} />
            </Menu>
          </div>
        </div>
      </header>
      <main className={`${room} flex flex-1 flex-col gap-6 py-8 sm:py-11`}>{children}</main>
      <Foot foot={foot} language={language} />
    </div>
  );
}

/** The host's logo, or a door in their colour and their name. As long as nobody has said who they are, it is ours. */
function HostMark({ name }: { name: string }) {
  const face = useFace();
  const named = face?.name || name;
  if (face?.logo || face?.logoDark || !named) return <Logo />;
  return (
    <span className="flex min-w-0 items-center gap-2.5">
      <Door name={[...named][0] ?? ""} />
      <span className="min-w-0 text-lg leading-tight font-semibold tracking-tight [overflow-wrap:anywhere]">
        {named}
      </span>
    </span>
  );
}

// The order in which people look for them.
const order = [
  TermsRole.PROVIDER,
  TermsRole.PRIVACY,
  TermsRole.TERMS,
  TermsRole.WITHDRAWAL,
  TermsRole.ACCESSIBILITY,
  TermsRole.DATA,
  TermsRole.OTHER,
];

/** The host's texts, and how to end a contract or withdraw: the law wants them on every page. */
function Foot({ foot, language }: { foot?: FootFacts; language: FrontLanguage }) {
  const w = frontWords[language];
  const texts = [...(foot?.texts ?? [])].sort(
    (a, b) => order.indexOf(a.role) - order.indexOf(b.role),
  );
  // These two stand out from the links beside them, as the law wants it.
  const strong =
    "rounded-lg border border-line-strong px-3.5 py-2 font-medium hover:bg-track pointer-coarse:min-h-11 pointer-coarse:inline-flex pointer-coarse:items-center";
  return (
    <footer className="border-t border-line bg-surface">
      <nav
        aria-label={w.foot}
        className={`${room} flex flex-wrap items-center gap-x-5 gap-y-3 py-6 text-sm`}
      >
        {texts.map((t) => (
          <a
            key={t.versionId}
            href={at(`/store/text/${t.versionId}`, language)}
            className={`${link} pointer-coarse:py-2.5`}
          >
            {t.name}
          </a>
        ))}
        {foot?.cancel && (
          <a href={at("/cancel", language)} className={strong}>
            {w.cancel}
          </a>
        )}
        {foot?.withdraw && (
          <a href={at("/withdraw", language)} className={strong}>
            {w.withdraw}
          </a>
        )}
        {foot?.report && (
          <a href={at("/report", language)} className={`${link} pointer-coarse:py-2.5`}>
            {w.report}
          </a>
        )}
        <span className="flex flex-wrap items-center gap-x-5 gap-y-2 text-fg-muted md:ms-auto">
          {foot?.helpEmail && (
            <span>
              {w.questions}{" "}
              <a href={`mailto:${foot.helpEmail}`} className={`${link} text-fg`}>
                {foot.helpEmail}
              </a>
            </span>
          )}
          <RunsOn before={w.runsOn} />
        </span>
      </nav>
    </footer>
  );
}
