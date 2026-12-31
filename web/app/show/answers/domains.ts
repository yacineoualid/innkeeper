// SPDX-License-Identifier: AGPL-3.0-only

import type { MessageInitShape } from "@bufbuild/protobuf";
import {
  DnssecState,
  DomainKey,
  DomainRenewal,
  type OwnDomainSchema,
  OwnDomainService,
  OwnDomainState,
  type RecordSchema,
  ZoneService,
  ZoneState,
  ZoneUse,
} from "@innkeeper/api";
import { ago, type CustomerOfHouse, customers, day, minute } from "../house.ts";
import { type Made, made } from "../transport.ts";
import { asCustomer } from "../visitor.ts";

type Zone = ReturnType<typeof zone> & { foundServers?: string[] };
type Line = MessageInitShape<typeof RecordSchema>;

const record = (name: string, type: string, data: string): Line => ({
  name,
  type,
  ttl: 3600,
  data,
});

/** Another domain of Anna's, whose site leads on to the first. */
export const alias = "annas-tulpen.example";

const signed = {
  state: DnssecState.PROTECTED,
  keyTag: 14003,
  algorithm: 13,
  digestType: 2,
  digest: "C252A6B7",
  ds: "14003 13 2 C252A6B7",
  dnskey: "257 3 13 PLHYyjGI W4yhrpU9",
  registry: ["14003 13 2 C252A6B7"],
};

const zone = (c: CustomerOfHouse, name = `${c.id}.example`) => ({
  id: `z-${name.replace(/\.example$/, "")}`,
  projectId: c.project,
  name,
  version: 4,
  records: 4,
  state: ZoneState.READY,
  createdAt: ago(c.days * day),
  updatedAt: ago(19 * day),
  use: ZoneUse.USED,
  lookedAt: ago(40 * minute),
  dnssec: name === alias ? { state: DnssecState.OFF } : signed,
});

/** What whoever looks around has added, with what was found of each. */
const added: Zone[] = [];

/** What somebody has entered themselves, with each version that there was. */
const till = record("till", "A", "203.0.113.80");
const sends = (more = "") =>
  record("@", "TXT", `v=spf1 a:mail.nordlicht.example${more && ` include:${more}`} -all`);
const google = record("@", "TXT", "google-site-verification=6hQx2mR8tVbW1nKfJ0pZsLcY7aDgE4uT");
const first: Line[][] = [
  [sends()],
  [sends(), google],
  [sends("servers.mcsv.net"), google],
  [sends("servers.mcsv.net"), google, till],
];
const versions = new Map<string, Line[][]>();
/** When each of the first versions was made, and by whom. */
const when: [days: number, by: string][] = [
  [1000, ""],
  [72, "Anna Berg"],
  [58, "Anna Berg"],
  [19, "Tom Berg"],
];

const versionsOf = (id: string): Line[][] => {
  const all = versions.get(id) ?? (id === "z-annas-tulpen" ? [[]] : first);
  versions.set(id, all);
  return all;
};

const zonesOf = (projectId: string): Zone[] => {
  const c = customers.find((x) => x.project === projectId);
  if (!c) return [];
  return [
    zone(c),
    ...(c === customers[0] ? [zone(c, alias)] : []),
    ...added.filter((z) => z.projectId === projectId),
  ].map((z) => ({
    ...z,
    version: versionsOf(z.id).length,
    records: versionsOf(z.id).at(-1)?.length ?? 0,
  }));
};
const allZones = () => customers.flatMap((c) => zonesOf(c.project));

const mail = "mail.nordlicht.example.";

/** What is entered by itself in a customer's own domain. */
function bySelf(z: Zone) {
  const site = (at: string, name: string) => ({
    record: record(at, "A", "203.0.113.10"),
    site: name,
    project: z.projectId,
  });
  if (z.name === alias) return { siteRecords: [site("@", "shop")], mailRecords: [] };
  if (added.includes(z)) return {};
  return {
    siteRecords:
      z.projectId === customers[0]?.project
        ? [site("@", "shop"), site("www", "shop"), site("journal", "journal")]
        : [site("@", "website"), site("www", "website")],
    mailRecords: [
      record("@", "MX", `10 ${mail}`),
      record("webmail", "CNAME", mail),
      record("autoconfig", "CNAME", mail),
      record("ik1._domainkey", "TXT", "v=DKIM1; k=rsa; p=MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8A"),
      record("_dmarc", "TXT", "v=DMARC1; p=quarantine; rua=mailto:dmarc@nordlicht.example"),
    ],
  };
}

/** What a customer has registered here: for how long it is theirs yet, and what a year costs. */
export const owned = (c: CustomerOfHouse) => [
  { name: `${c.id}.example`, days: 73, cents: 1490 },
  ...(c === customers[0] ? [{ name: alias, days: 153, cents: 990 }] : []),
];

const registered = (c: CustomerOfHouse): MessageInitShape<typeof OwnDomainSchema>[] =>
  owned(c).map(({ name, days }) => ({
    id: `o-${name}`,
    name,
    state: OwnDomainState.THERE,
    leads: { projectId: c.project, projectName: c.project },
    endsAt: ago(-days * day),
    registeredAt: ago((365 - days) * day),
    renewal: DomainRenewal.RENEWS,
    locked: true,
    lockable: true,
    key: DomainKey.THERE,
    subscriptionId: `s-${name}`,
  }));

export function domains(): Made[] {
  return [
    made(ZoneService, {
      listZones: (r) => ({
        zones: zonesOf(r.projectId),
        nameServers: ["ns1.nordlicht.example", "ns2.nordlicht.example"],
      }),
      getZone: (r) => {
        const z = allZones().find((x) => x.id === r.zoneId);
        if (!z) return {};
        return {
          zone: z,
          records: versionsOf(z.id).at(-1),
          ...bySelf(added.find((a) => a.id === z.id) ?? z),
        };
      },
      saveRecords: (r) => {
        versionsOf(r.zoneId).push(
          r.records.map(({ name, type, ttl, data }) => ({ name, type, ttl, data })),
        );
        return { zone: allZones().find((x) => x.id === r.zoneId) };
      },
      listZoneVersions: (r) => {
        const all = versionsOf(r.zoneId);
        return {
          versions: all
            .map((records, i) => {
              const before = all[i - 1] ?? [];
              const has = (list: Line[], x: Line) =>
                list.some((y) => y.name === x.name && y.type === x.type && y.data === x.data);
              const [days, by] = (all[0] === first[0] && when[i]) || [0, "Anna Berg"];
              return {
                number: i + 1,
                createdAt: ago(days * day),
                by,
                records: records.length,
                added: records.filter((x) => !has(before, x)).length,
                removed: before.filter((x) => !has(records, x)).length,
              };
            })
            .reverse(),
        };
      },
      getZoneVersion: (r) => ({ records: versionsOf(r.zoneId)[r.number - 1] }),
      findRecords: (r) => ({
        domain: r.domain,
        nameServers: ["ns1.other-host.example", "ns2.other-host.example"],
        records: [
          record("@", "A", "198.51.100.7"),
          record("www", "CNAME", `${r.domain}.`),
          record("@", "MX", "10 mail.other-host.example."),
          record("@", "TXT", "v=spf1 include:other-host.example -all"),
          record("mail", "A", "198.51.100.7"),
        ],
      }),
      createZone: (r) => {
        const c = customers.find((x) => x.project === r.projectId) ?? customers[0];
        const made: Zone = {
          ...zone(c as CustomerOfHouse, r.name),
          createdAt: ago(0),
          updatedAt: ago(0),
          use: ZoneUse.NOT_YET,
          foundServers: ["ns1.other-host.example", "ns2.other-host.example"],
          dnssec: { state: DnssecState.OFF },
        };
        versions.set(made.id, [
          r.records.map(({ name, type, ttl, data }) => ({ name, type, ttl, data })),
        ]);
        added.push(made);
        return { zone: made };
      },
      lookAtZone: (r) => ({ zone: allZones().find((x) => x.id === r.zoneId) }),
      listAllZones: () => {
        const c = asCustomer();
        return {
          zones: (c ? [c] : customers).flatMap((x) =>
            zonesOf(x.project).map((z) => ({
              id: z.id,
              name: z.name,
              version: z.version,
              records: z.records,
              use: z.use,
              addresses: ["203.0.113.10"],
              projectId: x.project,
              projectName: x.project,
              customerId: x.id,
              customerName: x.name,
              canChange: true,
            })),
          ),
        };
      },
    }),
    made(OwnDomainService, {
      listOwnDomains: (r) => {
        const c = customers.find((x) => x.id === r.customerId);
        return { domains: c ? registered(c) : [] };
      },
      readOwnDomain: (r) => {
        const c = customers.find((x) => x.id === r.customerId);
        const [firstName = "", lastName = ""] = c?.owner.split(" ") ?? [];
        return {
          domain: c && registered(c).find((d) => d.id === r.id),
          holder: {
            firstName,
            lastName,
            street: "Tulpenweg 5",
            postcode: "10115",
            city: "Berlin",
            country: "DE",
            email: c?.email ?? "",
            phone: "+49 30 5550123",
          },
          agreement: "I am the holder of it, and agree to the terms of the registrar.",
          registrar: "Openprovider",
          leadsHere: true,
        };
      },
    }),
  ];
}
