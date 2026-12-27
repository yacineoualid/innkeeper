// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { type Discount, Period, type Voucher, VoucherKind } from "@innkeeper/api";
import { moneyText } from "./money.ts";

/** Hundredths of a percent as people read them: 1250 is "12.5%". */
export const percentText = (hundredths: number) => `${Number((hundredths / 100).toFixed(2))}%`;

/** Reads percent into hundredths, or undefined for what is none. */
export function parsePercent(text: string): number | undefined {
  const m = /^(\d{1,3})(?:[.,](\d{1,2}))?$/.exec(text.trim().replace(/\s*%$/, ""));
  if (!m?.[1]) return undefined;
  const n = Number(m[1]) * 100 + Number((m[2] ?? "").padEnd(2, "0"));
  return n >= 1 && n <= 10_000 ? n : undefined;
}

/** What a voucher takes off, such as "25% off". */
export function offText(v: Pick<Voucher | Discount, "kind" | "percent" | "amount">): string {
  if (v.kind === VoucherKind.PERCENT) return `${percentText(v.percent)} off`;
  if (v.kind === VoucherKind.AMOUNT) return `${v.amount ? moneyText(v.amount) : "Something"} off`;
  return "No fee at the beginning";
}

const one: Partial<Record<Period, [string, string]>> = {
  [Period.MONTH]: ["month", "months"],
  [Period.QUARTER]: ["quarter", "quarters"],
  [Period.HALF_YEAR]: ["half-year", "half-years"],
  [Period.YEAR]: ["year", "years"],
};

/** For how many periods more it holds, in words. 0 is for as long as they have it. */
export function forHowLong(left: number, period?: Period): string {
  if (left === 0) return "for as long as they have it";
  if (period === Period.ONCE) return "once";
  const [single, many] = (period !== undefined && one[period]) || ["period", "periods"];
  return left === 1 ? `for one more ${single}` : `for ${left} more ${many}`;
}

/** Whether nobody can use it any more. */
export function isOver(v: Voucher, now = new Date()): boolean {
  if (v.stoppedAt) return true;
  if (v.mostUses > 0 && v.uses >= v.mostUses) return true;
  return !!v.holdsTo && timestampDate(v.holdsTo).getTime() + 86_400_000 <= now.getTime();
}
