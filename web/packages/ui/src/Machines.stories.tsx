// SPDX-License-Identifier: Apache-2.0

import type { Meta, StoryObj } from "@storybook/react-vite";
import { BigNumber, Button, LineChart, Notice, Rule, Rules, Switch, Tally, Used } from "./index.ts";

export default { title: "Pages/Servers and moves" } satisfies Meta;

export const OnTheirWay: StoryObj = {
  render: () => (
    <Tally
      label="Where they are on their way"
      all={[
        { id: "live", name: "Live here", n: 64, tone: "success" },
        { id: "ready", name: "Ready to switch over", n: 116, tone: "primary" },
        { id: "need", name: "Need you", n: 3, tone: "danger" },
        { id: "there", name: "Still to come", n: 29, tone: "neutral" },
      ]}
    />
  ),
};

/** How full each of some machines is: the word is seen on a phone, where there is no head above it. */
export const HowFull: StoryObj = {
  render: () => (
    <div className="grid max-w-md grid-cols-3 gap-5">
      <Used label="Busy" value={31} max={100} words="31%" shows />
      <Used label="Memory" value={62} max={100} words="62%" shows />
      <Used label="Disk" value={91} max={100} words="91%" shows nearly={0.9} />
    </div>
  ),
};

export const InNumbers: StoryObj = {
  render: () => (
    <div className="grid gap-4 sm:grid-cols-2">
      <BigNumber label="Memory" value="62%" share={0.62}>
        39.7 of 64 GiB
      </BigNumber>
      <BigNumber label="The fullest disk" value="93%" share={0.93}>
        / · full in nine days
      </BigNumber>
    </div>
  ),
};

export const WithWhatItIsNow: StoryObj = {
  render: () => (
    <LineChart
      title="Memory"
      aside="39.7 GiB now"
      series={[{ name: "Used" }]}
      points={Array.from({ length: 24 }, (_, i) => ({
        at: Date.UTC(2027, 0, 1, i),
        values: [36 + Math.sin(i / 3) * 4],
      }))}
      from={Date.UTC(2027, 0, 1)}
      until={Date.UTC(2027, 0, 2)}
      step={3_600_000}
      format={(gib) => `${gib.toFixed(0)} GiB`}
    />
  ),
};

/** What needs all of the width stands below the sentence that it is about. */
export const WithMoreBelow: StoryObj = {
  render: () => (
    <Rules label="Name servers">
      <Rule
        name="Name servers"
        holds="ns1.example.com and ns2.example.com"
        action={<Button aria-label="Change… Name servers">Change…</Button>}
        below={<Notice tone="warning">ns2.example.com does not lead here.</Notice>}
      >
        Your customers enter them where their domain is registered.
      </Rule>
      <Rule
        name="Each night"
        holds="What has changed there is fetched"
        action={<Switch label="Each night" hideLabel checked onChange={() => undefined} />}
      />
    </Rules>
  ),
};
