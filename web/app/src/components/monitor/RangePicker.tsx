// SPDX-License-Identifier: AGPL-3.0-only

import { SegmentedControl } from "@innkeeper/ui";
import { type RangeName, ranges } from "../../lib/monitor.ts";

/** Chooses the time that the charts below it cover. */
export function RangePicker({
  value,
  onChange,
}: {
  value: RangeName;
  onChange: (value: RangeName) => void;
}) {
  return (
    <SegmentedControl
      legend="Time shown"
      hideLegend
      name="range"
      options={ranges.map(({ value, label }) => ({ value, label }))}
      value={value}
      onChange={onChange}
    />
  );
}
