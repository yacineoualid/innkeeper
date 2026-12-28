// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type ReadSupportNumbersResponse, SupportNumbersService } from "@innkeeper/api";
import { Card, ColumnChart, Notice } from "@innkeeper/ui";
import { errorMessage } from "../../lib/errors.ts";
import { monthShort, monthText, shareText, supportTable, withinText } from "../../lib/numbers.ts";
import { topicLabels, topics } from "../../lib/support.ts";
import { Cell, Fact, Head, SaveTable, Table } from "../numbers/Table.tsx";

/** How the support desk does, for the team and not for each person (ADR-0058). */
export function SupportNumbers() {
  const { data, error, isPending } = useQuery(SupportNumbersService.method.readSupportNumbers, {});
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (isPending || !data) return <p className="text-fg-muted">Loading…</p>;
  const all = data.year;
  if (!all || all.asked + all.written === 0) {
    return (
      <Card title="Numbers">
        <p className="text-fg-muted text-sm">
          Nobody has asked anything in the last twelve months. Once they have, this page says how
          many tickets came, and how soon they were answered.
        </p>
      </Card>
    );
  }
  return (
    <>
      <Year numbers={data} />
      <EachMonth numbers={data} />
      <Drafts numbers={data} />
    </>
  );
}

const within = (n: number, seconds: number) => (n > 0 ? withinText(seconds) : "–");

function Year({ numbers }: { numbers: ReadSupportNumbersResponse }) {
  const y = numbers.year;
  if (!y) return null;
  const rated = y.helped + y.notHelped;
  return (
    <Card
      title="The last twelve months"
      description="For the team, and never for one person. Nights and weekends count."
      actions={<SaveTable name="support.csv" rows={() => supportTable(numbers.months)} />}
    >
      <div className="flex flex-col gap-5">
        <dl className="flex flex-wrap gap-x-10 gap-y-4">
          <Fact name="Half have an answer within" big>
            {within(y.answered, y.halfAnswered)}
          </Fact>
          <Fact name="Nine of ten within">{within(y.answered, y.mostAnswered)}</Fact>
          <Fact name="Tickets">{y.asked}</Fact>
          <Fact name="Wait for a first answer">{y.waiting}</Fact>
          <Fact name="Said that it helped">
            {rated > 0 ? `${shareText(y.helped, rated)} of ${rated}` : "–"}
          </Fact>
        </dl>
        <ColumnChart
          title="New tickets"
          description="Those that customers and strangers began."
          head="Month"
          name="Tickets"
          columns={numbers.months.map((m) => ({
            label: monthText(m.month),
            short: monthShort(m.month),
            value: m.asked,
          }))}
        />
      </div>
    </Card>
  );
}

function EachMonth({ numbers }: { numbers: ReadSupportNumbersResponse }) {
  return (
    <Card
      title="Each month"
      description="By the month in which a ticket began. The last answer is that of the tickets that are closed."
    >
      <Table
        name="Each month"
        heads={[
          "Month",
          "Tickets",
          "By email",
          ...topics.map((t) => topicLabels[t]),
          "First answer, half within",
          "Nine of ten within",
          "Last answer, half within",
          "It helped",
          "You began",
        ]}
      >
        {numbers.months.toReversed().map((m) => (
          <tr key={String(m.month?.seconds)} className="border-line border-b">
            <Head>{monthText(m.month)}</Head>
            <Cell>{m.asked || "–"}</Cell>
            <Cell>{m.byEmail || "–"}</Cell>
            <Cell>{m.trouble || "–"}</Cell>
            <Cell>{m.billing || "–"}</Cell>
            <Cell>{m.other || "–"}</Cell>
            <Cell>{within(m.answered, m.halfAnswered)}</Cell>
            <Cell>{within(m.answered, m.mostAnswered)}</Cell>
            <Cell>{within(m.halfDone, m.halfDone)}</Cell>
            <Cell>
              {m.helped + m.notHelped > 0 ? `${m.helped} of ${m.helped + m.notHelped}` : "–"}
            </Cell>
            <Cell>{m.written || "–"}</Cell>
          </tr>
        ))}
      </Table>
    </Card>
  );
}

function Drafts({ numbers }: { numbers: ReadSupportNumbersResponse }) {
  const y = numbers.year;
  if (!y) return null;
  const all = y.draftsAsTheyWere + y.draftsChangedALittle + y.draftsChangedALot + y.draftsNotUsed;
  if (all === 0) return null;
  return (
    <Card
      title="Drafts of the model"
      description="What became of what it wrote. Few that are sent as they were are no bad sign: somebody read them."
    >
      <Table
        name="Drafts of the model"
        heads={["", "Drafts", "Share"]}
        unseen="What became of them"
      >
        {(
          [
            ["Sent as it was", y.draftsAsTheyWere],
            ["Changed a little", y.draftsChangedALittle],
            ["Changed a lot", y.draftsChangedALot],
            ["Not used", y.draftsNotUsed],
          ] as const
        ).map(([what, n]) => (
          <tr key={what} className="border-line border-b">
            <Head>{what}</Head>
            <Cell>{n}</Cell>
            <Cell>{shareText(n, all)}</Cell>
          </tr>
        ))}
      </Table>
    </Card>
  );
}
