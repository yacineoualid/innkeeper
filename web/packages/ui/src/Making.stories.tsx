// SPDX-License-Identifier: Apache-2.0

import type { Meta, StoryObj } from "@storybook/react-vite";
import {
  Button,
  DropZone,
  LitDoor,
  lampButton,
  needButton,
  OnLamp,
  Progress,
  type Step,
  Steps,
} from "./index.ts";

export default { title: "Pages/Being made" } satisfies Meta;

const steps: Step[] = [
  { id: "place", name: "A place of its own", state: "done", note: "sites/events" },
  { id: "address", name: "Its address", state: "done", note: "events.annas-tulips.example" },
  { id: "app", name: "WordPress", state: "now", note: "Setting up WordPress." },
  { id: "certificate", name: "A certificate", state: "later", note: "so that the address is safe" },
  { id: "open", name: "Open to everybody", state: "later" },
];

export const Made: StoryObj = {
  render: () => (
    <div className="flex max-w-3xl flex-wrap items-center gap-10">
      <LitDoor light={0.4} label="A door. Its light comes on when the site is there" />
      <div className="min-w-0 flex-1">
        <Steps label="How far it is" steps={steps} />
      </div>
    </div>
  ),
};

export const Lit: StoryObj = {
  render: () => <LitDoor light={1} label="A door, and its light is on" />,
};

export const WaitsForSomebody: StoryObj = {
  render: () => (
    <div className="flex max-w-3xl flex-col gap-5">
      <OnLamp title="Let tulip-fair.example lead here">
        <p>Where you registered it, change these two lines.</p>
        <div className="flex flex-wrap gap-2.5">
          <button type="button" className={needButton}>
            Look now
          </button>
          <button type="button" className={lampButton}>
            Copy
          </button>
        </div>
      </OnLamp>
      <Steps
        label="How far it is"
        steps={steps.map((s, i) => ({
          ...s,
          state: i === 1 ? "waits" : i === 0 || i === 2 ? "done" : "later",
          note: i === 1 ? "waits for you" : undefined,
        }))}
      />
    </div>
  ),
};

export const OnItsWay: StoryObj = {
  render: () => (
    <div className="max-w-xl">
      <Progress label="Sending" done={12} all={40}>
        12 of 40 MB
      </Progress>
    </div>
  ),
};

export const Files: StoryObj = {
  render: () => (
    <div className="max-w-xl">
      <DropZone
        title="Drop a folder or a ZIP file here"
        hint="We unpack it, and find the first page by ourselves."
        onDrop={() => {}}
      >
        <Button variant="primary">Choose a ZIP file</Button>
        <Button>Choose a folder</Button>
      </DropZone>
    </div>
  ),
};
