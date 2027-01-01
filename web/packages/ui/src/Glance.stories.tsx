// SPDX-License-Identifier: Apache-2.0

import type { Meta, StoryObj } from "@storybook/react-vite";
import { Folder } from "lucide-react";
import {
  Bars,
  Card,
  DarkDoor,
  LastRuns,
  Nights,
  Setting,
  Settings,
  settingClasses,
  Trend,
  tileClasses,
} from "./index.ts";

export default { title: "Pages/At a glance" } satisfies Meta;

const views = [104, 98, 121, 142, 110, 118, 126, 131, 139, 171, 148, 160, 182, 41];

export const Line: StoryObj = {
  render: () => (
    <div className="flex w-80 items-end justify-between gap-4">
      <p className="text-3xl font-semibold">182</p>
      <Trend values={views} label="Page views of the last 14 days, from 104 to 182" />
    </div>
  ),
};

export const Columns: StoryObj = {
  render: () => (
    <Card title="Page views">
      <Bars
        label="Page views by day"
        head={["Day", "Page views"]}
        bars={views.map((value, i) => ({ name: `${i + 18} December`, value }))}
      />
    </Card>
  ),
};

export const LastTimes: StoryObj = {
  render: () => (
    <Card title="Jobs" className="max-w-sm">
      <LastRuns
        label="Of the last twenty runs, one failed"
        runs={Array.from({ length: 20 }, (_, i) => ({
          name: `Run ${i + 1}`,
          value: 40 + ((i * 7) % 20),
          failed: i === 8,
        }))}
      />
    </Card>
  ),
};

export const SevenNights: StoryObj = {
  render: () => (
    <Card title="Kept safe" className="max-w-sm">
      <Nights
        nights={["Wed", "Thu", "Fri", "Sat", "Sun", "Mon", "Tue"].map((day, i) => ({
          day,
          kept: i > 1,
        }))}
      />
    </Card>
  ),
};

export const WithoutLight: StoryObj = {
  render: () => (
    <div className="h-44 w-80 overflow-hidden rounded-xl">
      <DarkDoor label="The shop does not work" />
    </div>
  ),
};

export const TilesAndSettings: StoryObj = {
  render: () => (
    <div className="flex flex-col gap-6">
      <div className="max-w-xs">
        <a href="#files" className={tileClasses}>
          <Folder aria-hidden size={20} /> Open its files
        </a>
      </div>
      <Settings label="How it is set up">
        <li>
          <a href="#address" className={settingClasses}>
            <Setting name="Address">annas-tulips.example, and with www.</Setting>
          </a>
        </li>
        <li>
          <a href="#runs" className={settingClasses}>
            <Setting name="What it runs">WordPress, on PHP 8.4</Setting>
          </a>
        </li>
      </Settings>
    </div>
  ),
};
