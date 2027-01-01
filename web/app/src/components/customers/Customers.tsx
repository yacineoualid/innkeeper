// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type Customer, CustomerService, FindService } from "@innkeeper/api";
import {
  Badge,
  Button,
  Door,
  EmptyState,
  Field,
  Notice,
  PageHead,
  SegmentedControl,
  SelectField,
  Thing,
  Things,
  thingLink,
} from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { Users } from "lucide-react";
import { useState } from "react";
import { useAsked } from "../../lib/asked.ts";
import {
  addUp,
  type By,
  hasWhat,
  isOne,
  pressing,
  type Row,
  rowsOf,
  sinceWhen,
  sorted,
  sums,
  together,
  type Which,
} from "../../lib/customers.ts";
import { errorMessage } from "../../lib/errors.ts";
import { Permission } from "../../lib/session.ts";
import { useSide } from "../../lib/side.tsx";
import { useWide } from "../../lib/wide.ts";
import { GiveCustomers } from "../resellers/GiveCustomers.tsx";
import { NewCustomer } from "./NewCustomer.tsx";

/** Whose customers are shown, as the staff see all. */
type Whose = "all" | "yours" | "resellers" | `of ${string}`;

/** So many are shown at once. Whoever has 2,000 looks for one by its name. */
const page = 50;

const words: Record<Which, string> = {
  all: "All",
  new: "New",
  owe: "Owe something",
  still: "Stand still",
};

/** All customers whom somebody looks after: those with trouble first (ADR-0083). */
export function Customers() {
  const side = useSide();
  const canManage = side.can(Permission.CustomersManage);
  const wide = useWide();
  const of = { resellerId: side.resellerId };
  const { data, error, isPending, refetch } = useQuery(CustomerService.method.listCustomers, of);
  const glances = useQuery(FindService.method.glanceAtCustomers, of, {
    retry: false,
    refetchInterval: 60_000,
  });
  const [typed, setTyped] = useState("");
  const [which, setWhich] = useState<Which>("all");
  const [whose, setWhose] = useState<Whose>("all");
  const [by, setBy] = useState<{ column: By; turned: boolean }>({
    column: "pressing",
    turned: false,
  });
  const [most, setMost] = useState(page);
  const [adds, setAdds] = useState<{ fill: string }>();
  useAsked("customer", ({ fill = "" }) => setAdds({ fill }), canManage);
  // Some are given to a reseller.
  const [chosen, setChosen] = useState<ReadonlySet<string>>();
  const all = rowsOf(data?.customers ?? [], glances.data?.customers);
  const resellers = all.map((r) => r.customer).filter((c) => c.reseller);
  const nameOf = (id: string) => resellers.find((r) => r.id === id)?.name ?? "";
  const seesMoney = side.can(Permission.SalesRead);
  const looked = typed.trim().toLowerCase();
  const found = all.filter(
    ({ customer: c }) =>
      (looked === "" || [c.name, ...c.owners].some((t) => t.toLowerCase().includes(looked))) &&
      (whose === "all" ||
        (whose === "yours" && c.resellerId === "") ||
        (whose === "resellers" && c.reseller) ||
        whose === `of ${c.resellerId}`),
  );
  const kinds = (["all", "new", "owe", "still"] as const)
    .map((k) => ({ k, n: found.filter((r) => isOne(r, k)).length }))
    // Whoever may not see money has nobody who owes something.
    .filter(({ k, n }) => k === "all" || n > 0);
  const now = kinds.some(({ k }) => k === which) ? which : "all";
  const here = sorted(
    found.filter((r) => isOne(r, now)),
    by.column,
    by.turned,
  );
  const shown = here.slice(0, most);
  const pays = addUp(all.map((r) => r.glance?.monthly ?? []));
  // The staff can give them to somebody, once there is a reseller.
  const gives = side.staff && canManage && resellers.length > 0;
  const choose = (c: Customer, yes: boolean) =>
    setChosen((was) => {
      const next = new Set(was);
      if (yes) next.add(c.id);
      else next.delete(c.id);
      return next;
    });
  const parts = {
    rows: shown,
    nameOf: (c: Customer) => (side.staff && c.resellerId ? nameOf(c.resellerId) : ""),
    chosen,
    choose,
  };
  return (
    <div className="flex flex-col gap-5">
      <PageHead
        title="Customers"
        actions={
          <>
            {gives && (
              <Button onClick={() => setChosen(chosen ? undefined : new Set())}>
                {chosen ? "Give nobody away" : "Give some to a reseller…"}
              </Button>
            )}
            {canManage && (
              <Button variant="primary" onClick={() => setAdds({ fill: "" })}>
                New customer
              </Button>
            )}
          </>
        }
      >
        {data && together(all.length, pays)}
      </PageHead>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {glances.error && (
        <Notice tone="warning">
          What they have and owe is not known for now: {errorMessage(glances.error)}
        </Notice>
      )}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {data && all.length === 0 && (
        <EmptyState icon={<Users size={28} />} title="No customers yet">
          A customer has projects of its own, and people who sign in and see these and no others.
        </EmptyState>
      )}
      {all.length > 1 && (
        <div className="flex flex-wrap items-end justify-between gap-3">
          {kinds.length > 1 ? (
            <SegmentedControl
              legend="Which customers"
              hideLegend
              name="which"
              value={now}
              onChange={(k) => {
                setWhich(k);
                setMost(page);
              }}
              options={kinds.map(({ k, n }) => ({
                value: k,
                label: words[k],
                aside: <span className="font-normal text-fg-muted tabular-nums">{n}</span>,
              }))}
            />
          ) : (
            <span />
          )}
          <div className="flex flex-[0_1_34rem] flex-wrap items-end justify-end gap-3">
            {resellers.length > 0 && (
              <div className="min-w-44 flex-1">
                <SelectField
                  label="Show"
                  value={whose}
                  onChange={(e) => setWhose(e.target.value as Whose)}
                >
                  <option value="all">All</option>
                  <option value="yours">Those whom you look after</option>
                  <option value="resellers">Resellers</option>
                  {resellers.map((r) => (
                    <option key={r.id} value={`of ${r.id}`}>
                      Customers of {r.name}
                    </option>
                  ))}
                </SelectField>
              </div>
            )}
            <div className="min-w-52 flex-1">
              <Field
                label="Find a customer"
                type="search"
                placeholder="A name, or who decides there"
                autoComplete="off"
                value={typed}
                onChange={(e) => {
                  setTyped(e.target.value);
                  setMost(page);
                }}
              />
            </div>
          </div>
        </div>
      )}
      {all.length > 0 && here.length === 0 && (
        <p className="text-fg-muted">None of the customers is like that.</p>
      )}
      {chosen && shown.length > 0 && (
        <GiveCustomers
          shown={shown.map((r) => r.customer)}
          chosen={chosen}
          onChoose={setChosen}
          resellers={resellers}
          onDone={refetch}
        />
      )}
      {shown.length > 0 &&
        (wide ? (
          <Table {...parts} by={by} onBy={setBy} seesMoney={seesMoney} />
        ) : (
          <List {...parts} />
        ))}
      {here.length > 0 && (
        <div className="flex flex-wrap items-center justify-between gap-3 text-sm text-fg-muted">
          <p>
            {shown.length} of {all.length}
            {by.column === "pressing" && ", those who need you first"}
          </p>
          {here.length > shown.length && (
            <Button onClick={() => setMost(most + page)}>
              Show {Math.min(page, here.length - shown.length)} more
            </Button>
          )}
        </div>
      )}
      {adds && (
        <NewCustomer fill={adds.fill} onClose={() => setAdds(undefined)} onCreated={refetch} />
      )}
    </div>
  );
}

interface Parts {
  rows: Row[];
  /** The reseller who looks after one, for the staff. */
  nameOf: (c: Customer) => string;
  /** Undefined while nobody chooses. */
  chosen: ReadonlySet<string> | undefined;
  choose: (c: Customer, yes: boolean) => void;
}

function Choose({ customer: c, chosen, choose }: { customer: Customer } & Parts) {
  if (!chosen) return null;
  return (
    <input
      type="checkbox"
      aria-label={`Choose ${c.name}`}
      checked={chosen.has(c.id)}
      onChange={(e) => choose(c, e.target.checked)}
      className="relative z-10 size-4.5 shrink-0 accent-primary focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus"
    />
  );
}

function Pressing({ row }: { row: Row }) {
  const what = pressing(row);
  return what ? <Badge tone={what.tone}>{what.label}</Badge> : null;
}

/** The lists of the staff stay dense: a line for each. */
function Table({
  by,
  onBy,
  seesMoney,
  ...parts
}: Parts & {
  by: { column: By; turned: boolean };
  onBy: (by: { column: By; turned: boolean }) => void;
  seesMoney: boolean;
}) {
  const heads: { column?: By; label: string; end?: boolean }[] = [
    { column: "name", label: "Customer" },
    { label: "Has" },
    ...(seesMoney ? [{ column: "pays" as const, label: "A month", end: true }] : []),
    { column: "sites", label: "Sites", end: true },
    { column: "since", label: "Since" },
    { column: "pressing", label: "Needs you" },
  ];
  return (
    <div className="overflow-x-auto rounded-xl border border-line bg-surface px-5 pt-1 pb-2 text-sm">
      <table className="w-full border-collapse">
        <caption className="sr-only">Customers</caption>
        <thead>
          <tr>
            {heads.map(({ column, label, end }) => {
              const on = column === by.column;
              return (
                <th
                  key={label}
                  scope="col"
                  aria-sort={on ? (by.turned ? "descending" : "ascending") : undefined}
                  className={`py-1 pe-4 font-medium whitespace-nowrap text-fg-muted last:pe-0 ${end ? "text-end" : "text-start"}`}
                >
                  {column ? (
                    <button
                      type="button"
                      onClick={() => onBy({ column, turned: on && !by.turned })}
                      className={`min-h-9 rounded-sm underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-focus ${on ? "font-semibold text-fg" : ""}`}
                    >
                      {label}
                      {on && <span aria-hidden>{by.turned ? " ↑" : " ↓"}</span>}
                    </button>
                  ) : (
                    label
                  )}
                </th>
              );
            })}
          </tr>
        </thead>
        <tbody className="divide-y divide-line border-t border-line">
          {parts.rows.map((row) => {
            const { customer: c, glance: g } = row;
            const reseller = parts.nameOf(c);
            return (
              <tr key={c.id}>
                <th scope="row" className="py-1.5 pe-4 text-start font-normal">
                  <span className="flex items-center gap-3">
                    <Choose customer={c} {...parts} />
                    <Door name={c.name} size="sm" quiet />
                    <span className="min-w-0">
                      <Link
                        to="/console/customers/$customerId"
                        params={{ customerId: c.id }}
                        className="font-semibold underline-offset-4 [overflow-wrap:anywhere] hover:underline"
                      >
                        {c.name}
                      </Link>
                      <span className="ms-2 text-fg-muted">
                        {c.owners[0] ?? "Nobody has accepted yet"}
                        {c.reseller && " · Reseller"}
                        {reseller && ` · With ${reseller}`}
                      </span>
                    </span>
                  </span>
                </th>
                <td className="py-1.5 pe-4">{hasWhat(g)}</td>
                {seesMoney && (
                  <td className="py-1.5 pe-4 text-end whitespace-nowrap tabular-nums">
                    {g && g.monthly.length > 0 ? sums(g.monthly) : "–"}
                  </td>
                )}
                <td className="py-1.5 pe-4 text-end tabular-nums">{g?.sites ?? ""}</td>
                <td className="py-1.5 pe-4 whitespace-nowrap text-fg-muted">
                  {sinceWhen(c.createdAt)}
                </td>
                <td className="py-1.5">
                  <Pressing row={row} />
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

function List(parts: Parts) {
  return (
    <Things label="Customers">
      {parts.rows.map((row) => {
        const { customer: c, glance } = row;
        const reseller = parts.nameOf(c);
        return (
          <Thing
            key={c.id}
            icon={parts.chosen ? <Choose customer={c} {...parts} /> : <Door name={c.name} quiet />}
            title={
              <Link
                to="/console/customers/$customerId"
                params={{ customerId: c.id }}
                className={thingLink}
              >
                {c.name}
              </Link>
            }
            status={<Pressing row={row} />}
            opens
          >
            {[c.reseller && "Reseller", reseller && `With ${reseller}`, hasWhat(glance)]
              .filter(Boolean)
              .join(" · ")}
          </Thing>
        );
      })}
    </Things>
  );
}
