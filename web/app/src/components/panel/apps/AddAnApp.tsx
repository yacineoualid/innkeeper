// SPDX-License-Identifier: AGPL-3.0-only

import type { Runtime } from "@innkeeper/api";
import { Aside } from "@innkeeper/ui";
import { AppWindow, Container, LayoutGrid } from "lucide-react";
import { useRef, useState } from "react";
import { some } from "../../../lib/format.ts";
import { Opens } from "../../Opens.tsx";
import { Catalogue, useCatalogue } from "../Catalogue.tsx";
import { ContainerAppForm } from "../ContainerAppForm.tsx";
import { ProcessForm } from "./ProcessForm.tsx";

type Way = "list" | "own" | "containers";

/** The ways to have an app: one that we set up, one of one's own, or one whose maker has a Compose file. */
export function AddAnApp({
  projectId,
  runtimes,
  open,
  onClose,
  onDone,
}: {
  projectId: string;
  runtimes: Runtime[];
  open: boolean;
  onClose: () => void;
  onDone: () => Promise<unknown>;
}) {
  const [way, setWay] = useState<Way | undefined>("list");
  const names = useCatalogue(projectId).data?.apps.map((a) => a.name) ?? [];
  // The form with a file knows whether something would be lost.
  const leave = useRef<() => void>(undefined);
  const toggle = (to: Way) => () => setWay(way === to ? undefined : to);
  const close = () => {
    setWay("list");
    onClose();
  };
  const done = async () => {
    await onDone();
    close();
  };
  return (
    <Aside
      open={open}
      wide={way === "containers"}
      title="Add an app"
      description="A website is under Sites. This is for all else that runs."
      onClose={() => (leave.current ?? close)()}
    >
      <div className="divide-y divide-line border-y border-line">
        <Opens
          icon={<LayoutGrid size={20} />}
          title="One from our list"
          says={some(names) || "Set up for you in a minute"}
          open={way === "list"}
          onToggle={toggle("list")}
        >
          <Catalogue projectId={projectId} />
        </Opens>
        <Opens
          icon={<AppWindow size={20} />}
          title="Your own app, a worker or a job"
          says="Node.js, Python or PHP, from the files that are here"
          open={way === "own"}
          onToggle={toggle("own")}
        >
          <ProcessForm
            projectId={projectId}
            runtimes={runtimes}
            onClose={() => setWay(undefined)}
            onDone={() => void done()}
          />
        </Opens>
        <Opens
          icon={<Container size={20} />}
          title="One with a Compose file"
          says="Its parts run in containers"
          open={way === "containers"}
          onToggle={toggle("containers")}
        >
          <ContainerAppForm
            projectId={projectId}
            leave={leave}
            onClose={() => setWay(undefined)}
            onDone={done}
          />
        </Opens>
      </div>
    </Aside>
  );
}
