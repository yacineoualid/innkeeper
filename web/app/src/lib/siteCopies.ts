// SPDX-License-Identifier: AGPL-3.0-only

import {
  type Site,
  type WordPressChange,
  WordPressChangeKind,
  WordPressChangeState,
  type WordPressSince,
} from "@innkeeper/api";
import type { SiteStatus } from "./glance.ts";

/** Copies of WordPress sites, to try things on (ADR-0087). */

/** The copies of a site, by name. */
export const copiesOf = <S extends { site: Site; is: SiteStatus }>(all: readonly S[], site: Site) =>
  all
    .filter((s) => s.site.copy?.ofSiteId === site.id)
    .sort((a, b) => a.site.name.localeCompare(b.site.name));

/** "a", "a and b", "a, b and c". */
export function listed(words: readonly string[]): string {
  const last = words.at(-1) ?? "";
  return words.length < 2 ? last : `${words.slice(0, -1).join(", ")} and ${last}`;
}

const some = (n: number, one: string, many: string) => (n === 1 ? `1 ${one}` : `${n} ${many}`);

/** What a site has got since its copy was made, such as "3 orders and 12 comments"; empty for nothing. */
export function sinceText(since: WordPressSince | undefined): string {
  if (!since) return "";
  return listed(
    (
      [
        [since.orders, "order", "orders"],
        [since.comments, "comment", "comments"],
        [since.people, "person with an account", "people with an account"],
        [since.posts, "changed page", "changed pages"],
      ] as const
    ).flatMap(([n, one, many]) => (n > 0 ? [some(n, one, many)] : [])),
  );
}

/** What changes belong to, in the order in which they are shown. */
export const changeGroups = [
  {
    title: "WordPress, plugins and themes",
    kinds: [
      WordPressChangeKind.CORE,
      WordPressChangeKind.THEME,
      WordPressChangeKind.PLUGIN,
      WordPressChangeKind.TRANSLATIONS,
    ],
  },
  {
    title: "Pages and what is on them",
    kinds: [
      WordPressChangeKind.LOOK,
      WordPressChangeKind.POST,
      WordPressChangeKind.TERMS,
      WordPressChangeKind.PICTURES,
    ],
  },
  {
    title: "Other things",
    hint: "Much of this changes by itself, when a plugin runs in the copy. Choose it if you know what it is.",
    kinds: [
      WordPressChangeKind.SETTINGS,
      WordPressChangeKind.FILES,
      WordPressChangeKind.TABLE,
      WordPressChangeKind.UNSPECIFIED,
    ],
  },
] as const satisfies { title: string; hint?: string; kinds: WordPressChangeKind[] }[];

/** Whether somebody most likely wants it on the live site: what they worked on, and nobody else has changed. */
export const isChosenFirst = (c: WordPressChange) =>
  !c.liveChanged && !(changeGroups[2].kinds as readonly WordPressChangeKind[]).includes(c.kind);

const postTypes: Record<string, string> = {
  page: "page",
  post: "post",
  product: "product",
  shop_coupon: "coupon",
  wp_block: "block",
  wpcf7_contact_form: "form",
  elementor_library: "template",
};

/** What a change is called, such as "WooCommerce (plugin)" or "Summer sale (page)". */
export function changeName(c: WordPressChange): string {
  const title = c.title.trim();
  switch (c.kind) {
    case WordPressChangeKind.CORE:
      return "WordPress";
    case WordPressChangeKind.PLUGIN:
      return `${title} (plugin)`;
    case WordPressChangeKind.THEME:
      return `${title} (theme)`;
    case WordPressChangeKind.TRANSLATIONS:
      return "Translations";
    case WordPressChangeKind.PICTURES:
      return "Pictures and other uploads";
    case WordPressChangeKind.LOOK:
      return "How the site looks: theme settings, menus, templates and its name";
    case WordPressChangeKind.POST:
      return `${title || "Without a title"} (${postTypes[c.type] ?? c.type.replaceAll(/[_-]+/g, " ")})`;
    case WordPressChangeKind.TERMS:
      return "Categories and tags";
    case WordPressChangeKind.SETTINGS:
      return "Other settings, of WordPress and of plugins";
    case WordPressChangeKind.FILES:
      return `Files in ${title}`;
    case WordPressChangeKind.TABLE:
      return `What a plugin keeps in ${title}`;
    default:
      return title || c.id;
  }
}

/** What happened to it, in a word or two: "new", "7.0 to 7.1", "turned off". */
export function changeText(c: WordPressChange): string {
  if (c.state === WordPressChangeState.REMOVED) return "removed";
  const versions =
    c.fromVersion && c.toVersion && c.fromVersion !== c.toVersion
      ? `${c.fromVersion} to ${c.toVersion}`
      : "";
  const counted =
    c.kind === WordPressChangeKind.PICTURES && c.count > 0
      ? some(c.count, "file", "files")
      : c.kind === WordPressChangeKind.SETTINGS
        ? some(c.count, "setting", "settings")
        : "";
  // What was only turned on or off has no other change.
  const only = (c.turnedOn || c.turnedOff) && c.count === 0;
  const first =
    versions || counted || (c.state === WordPressChangeState.ADDED ? "new" : only ? "" : "changed");
  const turned = c.turnedOn ? "turned on" : c.turnedOff ? "turned off" : "";
  return [first, turned].filter(Boolean).join(", ");
}

/** What holds money back in a copy, as sentences. */
export function paymentsText(inTest: readonly string[], held: readonly string[]): string[] {
  return [
    ...(inTest.length > 0
      ? [`${listed(inTest)} ${inTest.length === 1 ? "is" : "are"} in test mode.`]
      : []),
    ...(held.length > 0
      ? [
          `It does not offer ${listed(held)}: we do not know how to try ${held.length === 1 ? "that" : "those"} without real money.`,
        ]
      : []),
  ];
}
