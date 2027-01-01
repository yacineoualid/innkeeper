// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { NumbersService, SupportNumbersService } from "@innkeeper/api";
import { BigNumber } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { answersText, incomeText, newText, owedText } from "../../lib/overview.ts";
import { Permission } from "../../lib/session.ts";
import { Feature, useInstallation } from "../../lib/setup.ts";
import { useSide } from "../../lib/side.tsx";

/** All of the box leads there. */
const whole =
  "rounded-sm after:absolute after:inset-0 after:rounded-xl focus-visible:outline-none focus-visible:after:outline-2 focus-visible:after:outline-focus";

/** What comes in, and how the last twelve months were. The chart beside it has the same. */
export function useIncome() {
  const sells = useInstallation().data?.features.includes(Feature.Commerce) ?? false;
  const { can } = useSide();
  const { data } = useQuery(
    NumbersService.method.readNumbers,
    {},
    { enabled: sells && can(Permission.SalesRead), retry: false },
  );
  // The one in which most comes in. The others are on the page of the numbers.
  return data?.currencies.toSorted((a, b) => b.customers - a.customers)[0];
}

/** Four numbers of how the business is: each for those who may read it, and with the way to its page (ADR-0083). */
export function FourNumbers() {
  const { can } = useSide();
  const income = useIncome();
  const support = useQuery(
    SupportNumbersService.method.readSupportNumbers,
    {},
    { enabled: can(Permission.SupportRead), retry: false },
  ).data;
  const all: { key: string; link: ReactNode; value: string; note: string }[] = [];
  if (income) {
    const sales = (section: string | undefined, label: string) => (
      <Link to="/console/sales/{-$section}" params={{ section }} className={whole}>
        {label}
      </Link>
    );
    const fresh = newText(income);
    all.push(
      { key: "income", link: sales("numbers", "Comes in each month"), ...incomeText(income) },
      {
        key: "new",
        link: (
          <Link to="/console/customers" className={whole}>
            {fresh.label}
          </Link>
        ),
        ...fresh,
      },
      { key: "owed", link: sales("bills", "Not paid yet"), ...owedText(income) },
    );
  }
  const answers = support && answersText(support);
  if (answers) {
    all.push({
      key: "answers",
      link: (
        <Link to="/console/support/numbers" className={whole}>
          Half have an answer within
        </Link>
      ),
      ...answers,
    });
  }
  if (all.length === 0) return null;
  return (
    <div className="grid grid-cols-2 gap-3 sm:gap-4 xl:grid-cols-4">
      {all.map((n) => (
        <BigNumber key={n.key} label={n.link} value={n.value}>
          {n.note}
        </BigNumber>
      ))}
    </div>
  );
}
