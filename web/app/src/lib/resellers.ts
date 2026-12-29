// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { useQuery } from "@connectrpc/connect-query";
import {
  type Customer,
  type Limit,
  LimitSchema,
  type Reseller,
  type ResellerPlan,
  ResellerService,
} from "@innkeeper/api";
import { formatBytes } from "./nodes.ts";

const count = (n: number, one: string, many: string) =>
  `${n.toLocaleString("en")} ${n === 1 ? one : many}`;
export const howMany = count;

/** A size without a fraction where it has none, such as "10 GiB". */
export const size = (bytes: bigint) => formatBytes(bytes).replace(".0 ", " ");

/** What a plan for resellers allows, in one line. */
export function describeResellerPlan(p: ResellerPlan): string {
  return [
    p.customers === undefined
      ? "Any number of customers"
      : count(p.customers, "customer", "customers"),
    p.projects === undefined ? "any number of projects" : count(p.projects, "project", "projects"),
    p.diskBytes === undefined
      ? "as much disk space as there is"
      : `${size(p.diskBytes)} of disk space together${p.promiseMore ? ", and more may be promised" : ""}`,
    ...(p.largestPlanName ? [`no project above ${p.largestPlanName}`] : []),
    ...(p.ownBrand ? ["a name of their own"] : []),
    ...(p.sells ? ["and they may sell here"] : []),
  ].join(" · ");
}

/** Customers with the reseller who looks after them in their name, as two can have the same one. */
export const named = (all: Customer[]): Customer[] =>
  all.map((c) => {
    const reseller = all.find((r) => r.id === c.resellerId);
    return reseller ? { ...c, name: `${c.name}, of ${reseller.name}` } : c;
  });

/** What a reseller has, and may have; nothing for the host. */
export const useReseller = (id: string) =>
  useQuery(ResellerService.method.readReseller, { id }, { enabled: id !== "" });

/** What a reseller has of what they may have. */
export function resellerNumbers(r: Reseller): { label: string; has: string; full: boolean }[] {
  const p = r.plan;
  const of = (n: number, most: number | undefined) =>
    n.toLocaleString("en") + (most === undefined ? "" : ` of ${most.toLocaleString("en")}`);
  const disk = p?.diskBytes;
  const counted = p?.promiseMore ? r.usedBytes : r.promisedBytes;
  const without =
    r.projectsWithoutLimit > 0
      ? `, and ${count(r.projectsWithoutLimit, "project has", "projects have")} no limit`
      : "";
  const waits =
    r.waiting > 0 ? `, and ${count(r.waiting, "one", "ones")} sold and not made yet` : "";
  return [
    {
      label: "Customers",
      has: of(r.customers, p?.customers),
      full: p?.customers !== undefined && r.customers >= p.customers,
    },
    {
      label: "Projects",
      has: of(r.projects, p?.projects) + waits,
      full: p?.projects !== undefined && r.projects + r.waiting >= p.projects,
    },
    {
      label: "Disk space promised",
      has: size(r.promisedBytes) + (disk && !p?.promiseMore ? ` of ${size(disk)}` : "") + without,
      full: !!disk && !p?.promiseMore && counted >= disk,
    },
    {
      label: "Disk space used",
      has: size(r.usedBytes) + (disk && p?.promiseMore ? ` of ${size(disk)}` : ""),
      full: !!disk && !!p?.promiseMore && counted >= disk,
    },
  ];
}

/**
 * Limits with no more of anything than others have, such as those of the largest project that a
 * reseller can make. Every kind of the ceiling is in what comes out.
 */
export function within(limits: Limit[], ceiling: Limit[]): Limit[] {
  const of = (kind: number) => limits.find((l) => l.kind === kind);
  const kinds = new Set([...ceiling, ...limits].map((l) => l.kind));
  return [...kinds].map((kind) => {
    const most = ceiling.find((l) => l.kind === kind)?.most;
    const has = of(kind)?.most;
    const both = has === undefined ? most : most === undefined || has < most ? has : most;
    return create(LimitSchema, { kind, most: both });
  });
}
