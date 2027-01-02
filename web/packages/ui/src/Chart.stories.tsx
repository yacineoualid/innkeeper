// SPDX-License-Identifier: Apache-2.0

import type { Meta, StoryObj } from "@storybook/react-vite";
import { ColumnChart, LineChart } from "./Chart.tsx";

const minute = 60_000;
const until = Date.UTC(2026, 11, 24, 12, 0);
const from = until - 60 * minute;
const percent = (v: number) => `${Math.round(v * 100)}%`;
const mib = (v: number) => `${(v / 1024 / 1024).toFixed(1)} MiB/s`;

/** A wave that is the same each time. */
const wave = (i: number, size: number, shift = 0) =>
  size * (0.5 + 0.35 * Math.sin(i / 7 + shift) + 0.1 * Math.sin(i * 1.7 + shift));

const points = (n: number, series: number, size: number, scale = 1) =>
  Array.from({ length: n }, (_, i) => ({
    at: from + i * minute,
    values: Array.from({ length: series }, (_, s) => wave(i, size / (s * scale + 1), s * 2)),
  }));

const meta = {
  title: "Components/Chart",
  component: LineChart,
  args: { title: "Processor", series: [{ name: "In use" }], points: [], from, until, step: minute },
} satisfies Meta<typeof LineChart>;

export default meta;
type Story = StoryObj<typeof meta>;

export const OneLine: Story = {
  args: { points: points(60, 1, 0.8), format: percent, max: 1 },
};

export const ThreeLines: Story = {
  args: {
    description: "Shares of the time of all processors.",
    series: [{ name: "At work" }, { name: "Waiting for a disk" }, { name: "Taken by the host" }],
    points: points(60, 3, 0.9, 2),
    format: percent,
    max: 1,
  },
};

export const WithGapsAndALimit: Story = {
  args: {
    title: "Memory",
    points: points(60, 1, 300 * 1024 * 1024).filter((_, i) => i < 20 || i === 26 || i > 35),
    format: (v) => `${(v / 1024 / 1024).toFixed(0)} MiB`,
    base: 1024,
    limit: { name: "Allowance", value: 512 * 1024 * 1024 },
  },
};

export const Small: Story = {
  render: (args) => (
    <div className="max-w-64">
      <LineChart {...args} />
    </div>
  ),
  args: {
    title: "Network",
    series: [{ name: "Received" }, { name: "Sent" }],
    points: points(60, 2, 12 * 1024 * 1024),
    format: mib,
    base: 1024,
  },
};

export const Empty: Story = {};

const months = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

export const Columns: Story = {
  render: () => (
    <ColumnChart
      title="What comes in again each month"
      description="In December as it is now."
      head="Month"
      name="Each month"
      columns={months.map((m, i) => ({
        label: `${m} 2026`,
        short: m,
        value: i < 3 ? undefined : 180 + i * i * 4,
      }))}
      format={(v) => `€${v.toFixed(2)}`}
    />
  ),
};

export const ColumnsToNow: Story = {
  render: () => (
    <ColumnChart
      title="The last twelve months"
      head="Month"
      name="Each month"
      toNow
      columns={months.map((m, i) => ({
        label: `${m} 2026`,
        short: m,
        value: i < 2 ? undefined : 180 + i * i * 4,
      }))}
      format={(v) => `€${v.toFixed(2)}`}
    />
  ),
};

export const SmallColumns: Story = {
  render: () => <div className="max-w-64">{Columns.render?.({} as never, {} as never)}</div>,
};

export const NoColumns: Story = {
  render: () => <ColumnChart title="What is to come" head="Month" name="Billed" columns={[]} />,
};
