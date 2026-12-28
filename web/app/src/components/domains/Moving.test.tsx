// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  type DomainMoveSchema,
  MoveNeeds,
  type MoveOwnDomainAgainRequest,
  OwnDomainSchema,
  OwnDomainService,
  OwnDomainState,
  ReadOwnDomainResponseSchema,
} from "@innkeeper/api";
import { useLocation } from "@tanstack/react-router";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { OwnDomainPage } from "./OwnDomainPage.tsx";
import { badgeOf, OwnDomains } from "./OwnDomains.tsx";
import { isMoving } from "./target.ts";

type Move = MessageInitShape<typeof DomainMoveSchema>;

const until = timestampFromMs(Date.UTC(2027, 1, 3, 12));
const one = (move: Move) =>
  create(OwnDomainSchema, {
    id: "d1",
    name: "tulips.com",
    state: OwnDomainState.COMING,
    move: { until, ...move },
  });

function server(move: Move) {
  const calls = { again: [] as MoveOwnDomainAgainRequest[], stopped: 0 };
  const now = { move, refuse: undefined as ConnectError | undefined };
  const transport = createRouterTransport(({ service }) => {
    service(OwnDomainService, {
      listOwnDomains: () => ({ domains: calls.stopped ? [] : [one(now.move)] }),
      readOwnDomain: () =>
        create(ReadOwnDomainResponseSchema, { domain: one(now.move), registrar: "OpenSRS" }),
      moveOwnDomainAgain: (r) => {
        calls.again.push(r);
        if (now.refuse) throw now.refuse;
        now.move = {};
        return { domain: one(now.move) };
      },
      stopOwnMove: () => {
        if (now.refuse) throw now.refuse;
        calls.stopped++;
        return {};
      },
    });
  });
  return { transport, calls, now };
}

/** The page on which they are, with the list that they have seen before, and see on the next one. */
function Where() {
  const { pathname } = useLocation();
  return (
    <section aria-label={pathname}>
      <OwnDomains key={pathname} customerId="c1" title="Your domains" canManage={false} />
    </section>
  );
}

const show = (s: ReturnType<typeof server>, canManage = true, withList = false) =>
  renderWithApi(
    <StepUpProvider>
      <OwnDomainPage customerId="c1" domainId="d1" canManage={canManage} />
      {withList && <Where />}
    </StepUpProvider>,
    s.transport,
  );

describe("a domain that moves here", () => {
  it("says what it waits for", async () => {
    const onItsWay = show(server({ onItsWay: true }));
    expect(await screen.findByText("It is on its way here")).toBeVisible();
    expect(screen.getByText("Moves here")).toBeVisible();
    expect(screen.getByText(/It is to move to OpenSRS/)).toBeVisible();
    expect(screen.getByText(/others some days/)).toBeVisible();
    expect(screen.queryByText(/being registered/)).toBeNull();
    expect(screen.queryByRole("button")).toBeNull();
    onItsWay.unmount();
    const { container } = show(server({ onItsWay: true, waitsForHolder: true }));
    expect(await screen.findByText("Its holder has to say yes")).toBeVisible();
    await expectAccessible(container);
  });

  it("wants another code, and goes on with it", async () => {
    const s = server({ needs: MoveNeeds.CODE });
    const { container } = show(s);
    expect(await screen.findByText("The code is not right")).toBeVisible();
    expect(screen.getByText("Needs you")).toBeVisible();
    expect(screen.getByText(/You can try it until February 3, 2027/)).toBeVisible();
    await expectAccessible(container);
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByText("Enter the new code.")).toBeVisible();
    expect(s.calls.again).toHaveLength(0);
    fireEvent.change(screen.getByLabelText("Code for moving"), { target: { value: " new1 " } });
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByText("It is on its way here")).toBeVisible();
    expect(s.calls.again[0]).toMatchObject({ customerId: "c1", id: "d1", code: "new1" });
  });

  it("tries the same code again once something else is mended", async () => {
    const s = server({ needs: MoveNeeds.AGAIN, why: "Owner declined" });
    show(s);
    expect(await screen.findByText("Its present provider did not let it go")).toBeVisible();
    expect(screen.getByText("The registry says: Owner declined.")).toBeVisible();
    s.now.refuse = new ConnectError("this domain is on its way", Code.FailedPrecondition);
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByText("This domain is on its way.")).toBeVisible();
    s.now.refuse = undefined;
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(s.calls.again).toHaveLength(2));
    expect(s.calls.again[1]?.code).toBe("");
  });

  it("stays where it is if somebody says so twice", async () => {
    const s = server({ needs: MoveNeeds.UNLOCK });
    show(s, true, true);
    expect(await screen.findByRole("list", { name: "Your domains" })).toBeVisible();
    expect(await screen.findByText("It is locked, or too young to move")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Leave it where it is…" }));
    const sure = await screen.findByRole("dialog", { name: "Leave tulips.com where it is?" });
    await expectAccessible(sure);
    fireEvent.click(within(sure).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(s.calls.stopped).toBe(0);

    fireEvent.click(screen.getByRole("button", { name: "Leave it where it is…" }));
    s.now.refuse = new ConnectError("it is there by now", Code.FailedPrecondition);
    fireEvent.click(await screen.findByRole("button", { name: "End the order" }));
    expect(await screen.findByText("It is there by now.")).toBeVisible();
    s.now.refuse = undefined;
    fireEvent.click(screen.getByRole("button", { name: "End the order" }));
    // The page of these tests is still there, and so is the dialog, which hides the rest.
    expect(
      await screen.findByRole("region", { name: "/panel/domains", hidden: true }),
    ).toBeVisible();
    expect(s.calls.stopped).toBe(1);
    // The list does not have it any more.
    expect(await screen.findByText(/^None yet\./)).toBeVisible();
  });

  it("shows no buttons to those who may not order", async () => {
    show(server({ needs: MoveNeeds.CODE }), false);
    expect(await screen.findByText("The code is not right")).toBeVisible();
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("has a word of its own in the list", () => {
    expect(
      [one({}), one({ onItsWay: true }), one({ needs: MoveNeeds.CODE })].map(isMoving),
    ).toEqual([true, true, false]);
    expect(badgeOf(one({})).text).toBe("Moves here");
    expect(badgeOf(one({ needs: MoveNeeds.UNLOCK })).text).toBe("Needs you");
    expect(badgeOf(one({ waitsForHolder: true })).text).toBe("Holder has to agree");
    expect(badgeOf(create(OwnDomainSchema, { state: OwnDomainState.COMING })).text).toBe(
      "On its way",
    );
  });
});
