// SPDX-License-Identifier: AGPL-3.0-only

import type { MessageInitShape } from "@bufbuild/protobuf";
import {
  AdviceGrade,
  AdviceService,
  FileCheckService,
  FoundFileKind,
  type FoundFileSchema,
  FoundFileSign,
  GuardService,
  SiteFilterMode,
  SiteService,
} from "@innkeeper/api";
import { ago, day, hour, night } from "../house.ts";
import { type Made, made } from "../transport.ts";

/** The one into whose website somebody has broken. */
const broken = "harbour-books";

type Found = MessageInitShape<typeof FoundFileSchema>;

/** What was looked at in a project, and what keeps others out of its sites. */
export function safe(): Made[] {
  const found = new Map<string, Found[]>([
    [
      broken,
      [
        {
          path: "sites/website/public/wp-content/uploads/2026/12/cache.php",
          sha256: "a1",
          kind: FoundFileKind.OUT_OF_PLACE,
          signs: [FoundFileSign.RUNS_REQUEST],
          sizeBytes: 2140n,
          changedAt: ago(5 * day),
        },
        {
          path: "sites/website/public/wp-includes/load.php",
          sha256: "a2",
          kind: FoundFileKind.CHANGED,
          of: "WordPress 7.1",
          signs: [FoundFileSign.RUNS_HIDDEN],
          original: true,
          sizeBytes: 58_210n,
          changedAt: ago(4 * day + 7 * hour),
        },
        {
          path: "sites/website/public/wp-content/themes/harbour/footer.php",
          sha256: "a3",
          kind: FoundFileKind.CHANGED,
          of: "Harbour 2.4",
          original: true,
          sizeBytes: 3200n,
          changedAt: ago(230 * day),
        },
      ],
    ],
  ]);
  const accepted: { path: string; sha256?: string; by: string; at: ReturnType<typeof ago> }[] = [];
  let aside: {
    id: string;
    path: string;
    sizeBytes?: bigint;
    at: ReturnType<typeof ago>;
    deletedAt: ReturnType<typeof ago>;
  }[] = [];
  const take = (project: string, path: string) => {
    const all = found.get(project) ?? [];
    found.set(
      project,
      all.filter((f) => f.path !== path),
    );
    return all.find((f) => f.path === path);
  };
  const putAside = (project: string, path: string) => {
    const f = take(project, path);
    aside = [
      ...aside,
      { id: path, path, sizeBytes: f?.sizeBytes, at: ago(0), deletedAt: ago(-90 * day) },
    ];
    return {};
  };
  let away: string | undefined;
  const modes = new Map<string, SiteFilterMode>([
    ["annas-tulips-journal", SiteFilterMode.UNSPECIFIED],
  ]);
  const modeOf = (id: string) => modes.get(id) ?? SiteFilterMode.REFUSE;
  const slow = new Map<string, boolean>();
  return [
    made(FileCheckService, {
      getFileCheck: (r) => ({
        lookedAt: night(),
        files: 41_200n,
        found: found.get(r.projectId) ?? [],
        accepted: accepted.filter((f) => f.path.includes("website") === (r.projectId === broken)),
        unknown: r.projectId === "annas-tulips" ? ["Tulips"] : [],
      }),
      startFileCheck: () => ({}),
      setFileAside: (r) => putAside(r.projectId, r.path),
      putOriginalBack: (r) => putAside(r.projectId, r.path),
      acceptFile: (r) => {
        take(r.projectId, r.path);
        accepted.push({ path: r.path, sha256: r.sha256, by: "Tom Ashby", at: ago(0) });
        return {};
      },
      listFilesAside: (r) => ({ files: r.projectId === broken ? aside : [] }),
    }),
    made(AdviceService, {
      listProjectAdvice: (r) => ({
        advice:
          r.projectId === "annas-tulips" || r.projectId === broken
            ? [
                {
                  id: `wordpress-updates:${r.projectId}:1`,
                  grade: AdviceGrade.SOON,
                  title: `The WordPress of ${r.projectId === broken ? "website" : "shop"} has updates`,
                  why: "Most sites that are broken into fall to a hole for which there was an update.",
                  what: "Install them with the button on the site's page. The old state is put back if the site does not work then.",
                  link: `/panel/projects/${r.projectId}/sites/${r.projectId === broken ? "website" : "shop"}`,
                  projectId: r.projectId,
                  projectName: r.projectId,
                  details: ["Contact Form 7 6.1 → 6.2"],
                  putAway:
                    away === undefined
                      ? undefined
                      : { by: "Anna Berg", reason: away, at: ago(0), until: ago(-365 * day) },
                },
              ]
            : [],
      }),
      putProjectAdviceAway: (r) => {
        away = r.reason;
        return {};
      },
      takeProjectAdviceBack: () => {
        away = undefined;
        return {};
      },
    }),
    made(GuardService, {
      getSiteSignIns: (r) => ({ applies: true, limited: slow.get(r.siteId) ?? true }),
      setSiteSignIns: (r) => {
        slow.set(r.siteId, r.limited);
        return {};
      },
    }),
    made(SiteService, {
      getSiteRules: (r) => ({
        rules: {
          filter: { mode: modeOf(r.siteId) },
          redirects: r.siteId.endsWith("shop")
            ? ["/tulips", "/bulbs/*", "/2024/*"].map((from) => ({ from, to: "/flowers" }))
            : [],
        },
        version: 1n,
      }),
      setSiteRules: (r) => {
        modes.set(r.siteId, r.rules?.filter?.mode ?? SiteFilterMode.UNSPECIFIED);
        return {};
      },
      listSiteAttacks: (r) => ({
        attacks: r.siteId.endsWith("shop")
          ? [
              {
                method: "GET",
                path: "/wp-content/plugins/old-slider/download.php",
                rule: 930100,
                times: 96,
              },
              { method: "POST", path: "/xmlrpc.php", rule: 942100, times: 32 },
            ].map(({ rule, ...a }, i) => ({
              ...a,
              at: ago((3 + i * 20) * hour),
              from: `198.51.100.${23 + i}`,
              refused: modeOf(r.siteId) === SiteFilterMode.REFUSE,
              signs: [{ rule, where: "field file" }],
            }))
          : [],
      }),
    }),
  ];
}
