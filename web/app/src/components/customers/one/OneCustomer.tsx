// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type CustomerGlance, HostingService, type Ticket, TicketState } from "@innkeeper/api";
import {
  buttonClasses,
  Columns,
  Door,
  More,
  moreRow,
  type Need,
  NeedsYou,
  Notice,
  needButton,
} from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { LifeBuoy, PanelsTopLeft } from "lucide-react";
import { type ReactNode, useState } from "react";
import { sinceWhen, whoDecides } from "../../../lib/customers.ts";
import { errorMessage } from "../../../lib/errors.ts";
import { ForFirm } from "../../../lib/firm.tsx";
import { inWords } from "../../../lib/format.ts";
import { sinceWhen as waitsSince } from "../../../lib/needs.ts";
import { type CustomerPart, useOneCustomer } from "../../../lib/oneCustomer.ts";
import { Permission } from "../../../lib/session.ts";
import { useWide } from "../../../lib/wide.ts";
import { CustomerWarnings } from "../../billing/FraudWarnings.tsx";
import { useBrands } from "../../brands/CustomerBrand.tsx";
import { People } from "../../people/People.tsx";
import { CustomerNote } from "../CustomerNote.tsx";
import { LookIn } from "../LookIn.tsx";
import { Remove, Rename } from "./Ends.tsx";
import { LookCloser, Newcomer } from "./Known.tsx";
import {
  ForBills,
  TheirBills,
  TheirProducts,
  TheirProjects,
  TheirTickets,
  ToPart,
  useTheirTickets,
} from "./Sections.tsx";

/** All about one customer: what is wrong, what they have, pay and asked, and who they are (ADR-0083). */
export function OneCustomer({ id, myId }: { id: string; myId: string | undefined }) {
  const { side, all, customer: c, glance, hosts, sells, firm } = useOneCustomer(id);
  const { can } = side;
  const projects = useQuery(HostingService.method.listAccounts, {
    resellerId: side.resellerId,
  }).data?.accounts.filter((a) => a.customerId === id);
  const brands = useBrands(hosts);
  const wide = useWide();
  const tickets = useTheirTickets(id, can(Permission.SupportRead));
  if (all.error) return <Notice tone="danger">{errorMessage(all.error)}</Notice>;
  if (all.isPending) return <p className="text-fg-muted">Loading…</p>;
  if (!c) return <NoCustomer />;
  const canManage = can(Permission.CustomersManage);
  const canBill = can(Permission.BillingRead);
  const refetch = all.refetch;
  const since = sinceWhen(c.createdAt);
  return (
    <div className="flex flex-col gap-5">
      <header className="flex flex-wrap items-center justify-between gap-x-6 gap-y-4">
        <div className="flex min-w-0 items-center gap-4">
          <Door name={c.name} size="lg" />
          <div className="min-w-0">
            <p className="text-sm font-medium text-primary-fg underline underline-offset-4">
              <Link to="/console/customers">Customers</Link>
            </p>
            <h1 className="text-3xl font-semibold [overflow-wrap:anywhere]">{c.name}</h1>
            <p className="text-fg-muted [overflow-wrap:anywhere]">
              {since && `Since ${since.replace(/^(Today|Yesterday)$/, (d) => d.toLowerCase())}. `}
              {whoDecides(c)}
            </p>
          </div>
        </div>
        <div className="flex flex-wrap gap-2.5">
          <LookIn customer={c} />
          {can(Permission.SupportAnswer) && (
            <Link
              to="/console/support"
              search={{ to: c.id }}
              className={buttonClasses({ variant: "primary" })}
            >
              Write to them
            </Link>
          )}
        </div>
      </header>
      <NeedsYou needs={needsOf(glance, tickets, projects?.[0]?.id)} />
      {sells && (
        <ForFirm id={firm} resellerId={side.resellerId}>
          <CustomerWarnings customerId={id} />
        </ForFirm>
      )}
      {side.staff && c.newUntil && (
        <Newcomer customer={c} until={c.newUntil} canManage={canManage} onChange={refetch} />
      )}
      {/* One reads it before one writes or calls, also on a phone. */}
      {!wide && <CustomerNote customerId={id} />}
      <Columns
        beside={
          <>
            {wide && <CustomerNote customerId={id} />}
            {sells && canBill && (
              <ForFirm id={firm} resellerId={side.resellerId}>
                <ForBills customer={c} canChange={can(Permission.BillingManage)} />
              </ForFirm>
            )}
            <Rest>
              {can(Permission.ProgramsManage) && (
                <Row id={id} part="programs" title="Programs">
                  With keys of their own, such as one that puts a new version online
                </Row>
              )}
              <Row id={id} part="places" title="Places for projects">
                How many they can make themselves
              </Row>
              {sells && (
                <Row id={id} part="terms" title="What they agreed to">
                  Your terms, and since when
                </Row>
              )}
              {brands && (
                <Row id={id} part="brand" title="How the panel looks for them">
                  Your name, or one of your brands
                </Row>
              )}
              {side.staff && (
                <Row
                  id={id}
                  part="reseller"
                  title={c.reseller ? "They sell in turn" : "Let them sell in turn"}
                >
                  {c.reseller
                    ? `A reseller, with ${c.customers} ${c.customers === 1 ? "customer" : "customers"}`
                    : c.resellerId
                      ? "A reseller looks after them"
                      : "As a reseller, with customers of their own"}
                </Row>
              )}
              {canManage && (
                <>
                  <Opens title="Their name" says={c.name}>
                    <Rename key={c.name} customer={c} onChange={refetch} />
                  </Opens>
                  {side.staff && !c.newUntil && (
                    <Opens title="Look closer for 30 days" says="You know them">
                      <LookCloser customer={c} onChange={refetch} />
                    </Opens>
                  )}
                  <Opens
                    title="Remove this customer"
                    says={c.projects > 0 ? "Once they have no project" : "With all that is theirs"}
                    danger
                  >
                    <Remove customer={c} />
                  </Opens>
                </>
              )}
            </Rest>
          </>
        }
      >
        <TheirProjects
          customer={c}
          projects={projects}
          canCreate={can(Permission.ProjectsManage) || canManage}
        />
        {sells && (
          <ForFirm id={firm} resellerId={side.resellerId}>
            <TheirProducts customer={c} canSell={can(Permission.SalesManage)} />
            {canBill && <TheirBills customer={c} canBill={can(Permission.SalesManage)} />}
          </ForFirm>
        )}
        {can(Permission.SupportRead) && (
          <TheirTickets customer={c} tickets={tickets} canWrite={can(Permission.SupportAnswer)} />
        )}
        <section aria-label="People" className="flex flex-col gap-3">
          <People
            place={{ customerId: id }}
            head={(action) => (
              <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-2">
                <h2 className="text-lg font-semibold">People</h2>
                <div className="flex flex-wrap items-center gap-4">
                  {can(Permission.PeopleManage) && (
                    <ToPart customerId={id} part="people">
                      Lost passkeys, and who looked
                    </ToPart>
                  )}
                  {action}
                </div>
              </div>
            )}
            // What is decided for all of them is on their own page.
            below={(list) => list}
            quiet
            projects={projects ?? []}
            nobody="Nobody has accepted an invitation yet."
            canManage={can(Permission.PeopleManage)}
            myId={myId}
          />
        </section>
      </Columns>
    </div>
  );
}

export function NoCustomer() {
  return (
    <div className="flex flex-col items-start gap-4">
      <Link to="/console/customers" className={buttonClasses()}>
        All customers
      </Link>
      <Notice tone="warning">This customer does not exist, or it was removed.</Notice>
    </div>
  );
}

/** What waits for whoever looks after them. What they owe says its part of the page. */
function needsOf(
  g: CustomerGlance | undefined,
  tickets: Ticket[] | undefined,
  projectId: string | undefined,
): Need[] {
  const needs: Need[] = [];
  if (g && g.down > 0 && projectId) {
    needs.push({
      id: "down",
      icon: <PanelsTopLeft size={26} strokeWidth={1.8} />,
      title:
        g.down === 1
          ? "One of their sites does not work"
          : `${inWords(g.down)} of their sites do not work`,
      when: waitsSince(g.downSince),
      action: (
        <Link
          to="/panel/projects/$projectId/{-$section}/{-$item}/{-$part}"
          params={{ projectId, section: "sites" }}
          className={needButton}
        >
          Look at it
        </Link>
      ),
    });
  }
  const waits = tickets?.filter((t) => t.state === TicketState.OPEN).at(-1);
  if (waits && g && g.waiting > 0) {
    needs.push({
      id: "ticket",
      icon: <LifeBuoy size={26} strokeWidth={1.8} />,
      title:
        g.waiting === 1
          ? "They wait for an answer"
          : `${inWords(g.waiting)} questions wait for an answer`,
      children: `“${waits.subject}”`,
      when: waitsSince(g.waitingSince),
      action: (
        <Link
          to="/console/support/$ticketId"
          params={{ ticketId: waits.id }}
          className={needButton}
        >
          Answer
        </Link>
      ),
    });
  }
  return needs;
}

function Rest({ children }: { children: ReactNode }) {
  return (
    <section
      aria-label="More about them"
      className="divide-y divide-line rounded-xl border border-line bg-surface px-5 py-1"
    >
      {children}
    </section>
  );
}

/** A way to what only some need. */
function Row({
  id,
  part,
  title,
  children,
}: {
  id: string;
  part: CustomerPart;
  title: string;
  children: ReactNode;
}) {
  return (
    <Link
      to="/console/customers/$customerId/$part"
      params={{ customerId: id, part }}
      className={moreRow}
    >
      <More title={title}>{children}</More>
    </Link>
  );
}

/** Something small that opens where it stands. */
function Opens({
  title,
  says,
  danger = false,
  children,
}: {
  title: string;
  says: string;
  danger?: boolean;
  children: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  return (
    <div>
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className={`${moreRow} ${danger ? "text-danger-fg" : ""}`}
      >
        <More title={title}>{says}</More>
      </button>
      {open && <div className="pb-4 text-sm">{children}</div>}
    </div>
  );
}
