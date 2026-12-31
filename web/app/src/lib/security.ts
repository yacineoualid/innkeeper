// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import {
  type Advice,
  AdviceGrade,
  FakesAdvice,
  type FoundFile,
  type GetFileCheckResponse,
  type ListBackupsResponse,
  type MailDomain,
  type PhpVersion,
  type Site,
} from "@innkeeper/api";
import type { CheckState } from "@innkeeper/ui";
import { looksHarmful } from "./filechecks.ts";
import { inWords } from "./format.ts";
import { lastBackup, thatNight, whichNight } from "./glance.ts";
import { dayIn } from "./people.ts";

/** One of the things that were looked at, and how it is. */
export interface Looked {
  id: string;
  state: CheckState;
  title: string;
  says?: string;
  /** What is not right, if that is why. It has more to say, and somebody can put it away. */
  advice?: Advice;
  /** The button for it, and the page where one does it. */
  button?: { label: string; to: string };
}

/** What is known of a project; undefined while it is asked for. */
export interface Known {
  /** The path of the project's page. */
  at: string;
  check?: GetFileCheckResponse;
  advice?: Advice[];
  sites?: Site[];
  versions?: PhpVersion[];
  backups?: ListBackupsResponse;
  /** What others report of the mail of its domains, as far as that is there. */
  mail?: { domain: MailDomain; fakes: FakesAdvice }[];
}

const kindOf = (a: Advice) => a.id.split(":")[0] ?? "";

const buttons: Record<string, string> = {
  "wordpress-updates": "Update it",
  "plugin-gone": "Look at them",
  php: "Take a newer one",
  "nightly-off": "Turn it on",
  dmarc: "See the record",
};

const states: Record<AdviceGrade, CheckState> = {
  [AdviceGrade.UNSPECIFIED]: "better",
  [AdviceGrade.NOW]: "bad",
  [AdviceGrade.SOON]: "better",
  [AdviceGrade.BETTER]: "better",
};

/** The first sentence of what is said of something. */
const first = (text: string) => /^.*?[.!?](?= |$)/.exec(text)?.[0].replace(/\.$/, "") ?? text;

/** A few of many, in words: "a", "a and b", "a, and two more". */
export function some(list: readonly string[]): string {
  const [a = "", b = ""] = list;
  if (list.length < 3) return list.length === 2 ? `${a} and ${b}` : a;
  return `${a}, and ${inWords(list.length - 1).toLowerCase()} more`;
}

function fromAdvice(a: Advice): Looked {
  return {
    id: a.id,
    state: states[a.grade] ?? "better",
    title: a.title,
    says: a.details.length > 0 ? some(a.details) : first(a.why),
    advice: a,
    button: a.link ? { label: buttons[kindOf(a)] ?? "Go there", to: a.link } : undefined,
  };
}

const night = (check: GetFileCheckResponse) => whichNight({ startedAt: check.lookedAt });

function files({ check }: Known): Looked[] {
  if (!check) return [];
  const row = (state: CheckState, says: string, title = "Harmful files"): Looked => ({
    id: "files",
    state,
    title,
    says,
  });
  // Those that look harmful are on the lamp, and those that somebody may have changed have a line of their own.
  if (check.found.some(looksHarmful)) return [];
  if (check.problem) return [row("unknown", check.problem)];
  if (!check.lookedAt) return [row("unknown", "Nobody has looked yet. It is done each night")];
  if (check.partial) {
    return [row("unknown", `None so far. There was no time for all files ${night(check)}`)];
  }
  const all = Number(check.files).toLocaleString("en");
  return [row("good", `None in ${all} ${check.files === 1n ? "file" : "files"}, ${night(check)}`)];
}

function changed({ check }: Known): Looked[] {
  const n = check?.found.filter((f) => !looksHarmful(f)).length ?? 0;
  if (n === 0) return [];
  return [
    {
      id: "changed",
      state: "better",
      title:
        n === 1
          ? "A file is not as its makers published it"
          : `${inWords(n)} files are not as their makers published them`,
      says: "Somebody may have done that on purpose. If nobody did, somebody broke in",
    },
  ];
}

function php({ sites = [], versions = [] }: Known): Looked[] {
  const used = [...new Set(sites.map((s) => s.phpVersion).filter(Boolean))].sort().reverse();
  if (used.length === 0) return [];
  const says = used.map((v) => {
    const until = versions.find((x) => x.version === v)?.securitySupportUntil;
    return until ? `${v}, which gets repairs until ${dayIn(timestampDate(until))}` : v;
  });
  return [
    {
      id: "php",
      state: "good",
      title: "PHP",
      says: `Version ${says.join(", and ")}`,
    },
  ];
}

/** How long a certificate still counts when it is time to worry: it is renewed a month before its end. */
const late = 7 * 86_400_000;

function certificates({ at, sites = [] }: Known, now: Date): Looked[] {
  const all = sites.flatMap((site) => site.domains.map((d) => ({ d, site })));
  const has = all.flatMap(({ d, site }) =>
    d.certificateNotAfter ? [{ d, site, until: timestampDate(d.certificateNotAfter) }] : [],
  );
  const ends = has.find(({ until }) => until.getTime() - now.getTime() < late);
  if (ends) {
    return [
      {
        id: "certificates",
        state: "bad",
        title: `The certificate of ${ends.d.name} was not renewed`,
        says: `It runs out on ${dayIn(ends.until, now)}. Then browsers warn of the site`,
        button: { label: "See why", to: `${at}/sites/${ends.site.name}/address` },
      },
    ];
  }
  const without = all.filter(({ d }) => !d.certificateNotAfter);
  const none = without[0];
  if (has.length === 0 && !none) return [];
  if (none) {
    return [
      {
        id: "certificates",
        state: "unknown",
        title: "Certificates",
        says: `${some(without.map(({ d }) => d.name))} ${without.length === 1 ? "has" : "have"} none yet. It comes with the first visit, once the domain leads here`,
        button: { label: "See where it leads", to: `${at}/sites/${none.site.name}/address` },
      },
    ];
  }
  return [
    {
      id: "certificates",
      state: "good",
      title: "Certificates",
      says:
        has.length === 1
          ? "One, and it renews by itself"
          : `${inWords(has.length)}, and they renew by themselves`,
    },
  ];
}

/** After how long without a good backup something is wrong: one each night, and one that is tried again. */
const overdue = 26 * 3_600_000;

function backups({ at, backups: b }: Known, now: Date): Looked[] {
  if (!b) return [];
  const row = (state: CheckState, says: string): Looked => ({
    id: "backups",
    state,
    title: "Backups",
    says,
    button: state === "good" ? undefined : { label: "Look at them", to: `${at}/backups` },
  });
  if (!b.place) return [row("bad", "This project is not backed up")];
  const last = lastBackup(b.backups);
  if (!last?.startedAt) return [row("unknown", "There is none yet. It is done each night")];
  const says = `The last good one is from ${thatNight(last, now)}`;
  return [
    row(now.getTime() - timestampDate(last.startedAt).getTime() > overdue ? "bad" : "good", says),
  ];
}

function mail({ at, mail: all = [] }: Known): Looked[] {
  const of = (fakes: FakesAdvice) => all.filter((m) => m.fakes === fakes).map((m) => m.domain.name);
  const row = (state: CheckState, says: string, names: string[], label: string): Looked => ({
    id: "mail",
    state,
    title: "Mail in your name",
    says,
    button: names[0] && label ? { label, to: `${at}/email/${names[0]}` } : undefined,
  });
  const own = of(FakesAdvice.OWN_FAIL);
  if (own.length > 0) {
    return [
      row(
        "better",
        `Some of what ${some(own)} sent could not prove that it is from you`,
        own,
        "See which",
      ),
    ];
  }
  const ready = of(FakesAdvice.READY);
  if (ready.length > 0) {
    return [row("better", `Others can still write as ${some(ready)}`, ready, "Have fakes refused")];
  }
  const done = of(FakesAdvice.DONE);
  return done.length > 0 && done.length === all.length
    ? [row("good", "Others refuse fakes", [], "")]
    : [];
}

/** All that was looked at in a project, in an order that stays. What is not right comes in place of what is. */
export function looked(k: Known, now = new Date()): Looked[] {
  const open = k.advice?.filter((a) => !a.putAway) ?? [];
  const is = (...kinds: string[]) => open.filter((a) => kinds.includes(kindOf(a))).map(fromAdvice);
  const or = (found: Looked[], good: Looked[]) => (found.length > 0 || !k.advice ? found : good);
  const wordpress = k.sites?.some((s) => s.wordpress);
  const rest = open.filter((a) => kindOf(a) !== "files" && !(kindOf(a) in buttons));
  return [
    ...files(k),
    ...changed(k),
    ...or(
      is("plugin-gone", "wordpress-updates"),
      wordpress && k.check?.lookedAt
        ? [
            {
              id: "wordpress",
              state: "good",
              title: "WordPress, plugins and themes",
              says: `As new as can be, ${night(k.check)}`,
            },
          ]
        : [],
    ),
    ...or(is("php"), php(k)),
    ...certificates(k, now),
    ...or(is("nightly-off"), backups(k, now)),
    ...or(is("dmarc"), mail(k)),
    ...rest.map(fromAdvice),
  ];
}

/** The heading over all of it. just says that harmful files were set aside a short time ago. */
export function howSafe(rows: readonly Looked[], just = false): { title: string; light: number } {
  if (just) return { title: "The harmful files are set aside. Now close the hole", light: 0.35 };
  const bad = rows.filter((r) => r.state === "bad").length;
  const better = rows.filter((r) => r.state === "better").length;
  const things = (n: number) => `${inWords(n)} ${n === 1 ? "thing" : "things"}`;
  if (bad > 0) return { title: `${things(bad)} should not wait`, light: 0.35 };
  if (better > 0) return { title: `Nothing is wrong. ${things(better)} could be better`, light: 1 };
  return { title: "All is as it should be", light: 1 };
}

/** The site in whose folder a file is, by its path from the home. */
export const siteOfPath = (path: string) => /^sites\/([^/]+)\//.exec(path)?.[1];

/** What the lamp says of files that look harmful. */
export function foundTitle(found: readonly FoundFile[]): string {
  const sites = new Set(found.map((f) => siteOfPath(f.path)));
  const [site] = sites;
  const where = sites.size === 1 && site ? ` in ${site}` : "";
  return found.length === 1
    ? `A file${where} does not belong there`
    : `${inWords(found.length)} files${where} do not belong there`;
}
