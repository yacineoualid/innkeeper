// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { BackupService } from "@innkeeper/api";
import { Bars, Card, textLink } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { monthShort } from "../../lib/numbers.ts";
import { wholeText } from "../../lib/overview.ts";
import { Permission, useCurrentUser } from "../../lib/session.ts";
import { useSide } from "../../lib/side.tsx";
import { BackupHealth } from "../backups/BackupHealth.tsx";
import { Morning } from "../needs/Morning.tsx";
import { Beginning } from "./Beginning.tsx";
import { Begins } from "./Begins.tsx";
import { FourNumbers, useIncome } from "./FourNumbers.tsx";
import { NewHere } from "./NewHere.tsx";
import { ServersNow } from "./ServersNow.tsx";

/** What a host reads first: who waits, and how the business and the servers are (ADR-0083). */
export function HostDay() {
  return (
    <div className="flex flex-col gap-5">
      <Morning actions={<Begins />} />
      <FourNumbers />
      <div className="flex flex-wrap items-start gap-4.5">
        <div className="flex min-w-0 flex-[3_1_30rem] flex-col gap-4.5">
          <ServersNow />
          <WrongBackups />
          <Beginning />
        </div>
        <div className="flex min-w-0 flex-[2_1_20rem] flex-col gap-4.5">
          <Paid />
          <NewHere />
        </div>
      </div>
    </div>
  );
}

/** What came in, in each of the last twelve months. */
function Paid() {
  const income = useIncome();
  const months = income?.months ?? [];
  if (!months.some((m) => (m.received?.units ?? 0n) > 0n)) return null;
  return (
    <Card
      title="Paid, month by month"
      actions={
        <Link
          to="/console/sales/{-$section}"
          params={{ section: "numbers" }}
          className={`text-sm ${textLink}`}
        >
          Numbers
        </Link>
      }
    >
      <Bars
        label="Paid in each of the last twelve months"
        head={["Month", "Paid"]}
        bars={months.map((m) => ({
          name: monthShort(m.month),
          // For the picture only: what is written out is worked out from the whole number.
          value: Number(m.received?.units ?? 0n),
        }))}
        format={(units) => wholeText(units, months)}
      />
    </Card>
  );
}

/** Which backups are not as they should be. With all well, the line about the servers says so. */
function WrongBackups() {
  const me = useCurrentUser().data;
  const { can } = useSide();
  const enabled = can(Permission.ProjectsRead);
  const { data } = useQuery(
    BackupService.method.listBackupProblems,
    {},
    { enabled, refetchInterval: 60_000, retry: false },
  );
  if (!enabled || !data || data.problems.length === 0) return null;
  return <BackupHealth me={me} />;
}
