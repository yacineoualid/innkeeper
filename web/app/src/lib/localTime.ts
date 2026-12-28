// SPDX-License-Identifier: AGPL-3.0-only

import { type Timestamp, timestampDate, timestampFromDate } from "@bufbuild/protobuf/wkt";

const two = (n: number) => String(n).padStart(2, "0");

/** A time as a field for one has it, in the time zone of whoever looks. Empty for none. */
export function toField(ts: Timestamp | undefined): string {
  if (!ts) return "";
  const d = timestampDate(ts);
  return `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}T${two(d.getHours())}:${two(d.getMinutes())}`;
}

/** What somebody entered into such a field. Undefined for nothing. */
export function fromField(value: string): Timestamp | undefined {
  const d = new Date(value);
  return value === "" || Number.isNaN(d.getTime()) ? undefined : timestampFromDate(d);
}
