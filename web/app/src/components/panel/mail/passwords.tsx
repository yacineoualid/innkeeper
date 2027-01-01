// SPDX-License-Identifier: AGPL-3.0-only

import { Button, Checkbox, Field, Notice } from "@innkeeper/ui";
import { CopyField } from "../CopyField.tsx";

/** A password that is shown once. */
export interface NewPassword {
  address: string;
  password: string;
}

/** What is asked for each new password: what it is for, and whether one types it. */
export function PasswordFields({
  name,
  onName,
  own,
  onOwn,
  password,
  onPassword,
}: {
  name: string;
  onName: (v: string) => void;
  own: boolean;
  onOwn: (v: boolean) => void;
  password: string;
  onPassword: (v: string) => void;
}) {
  return (
    <>
      <Field
        label="Which one?"
        value={name}
        onChange={(e) => onName(e.target.value)}
        hint="Such as Anna's phone. If it is lost, take back its password alone."
        maxLength={60}
        autoComplete="off"
      />
      <Checkbox
        label="Type a password of your own"
        hint="Otherwise we make one that nobody guesses, and show it once."
        checked={own}
        onChange={(e) => onOwn(e.target.checked)}
      />
      {own && (
        <Field
          label="Password"
          type="password"
          value={password}
          onChange={(e) => onPassword(e.target.value)}
          hint="At least 12 characters, and one that is used nowhere else."
          autoComplete="new-password"
        />
      )}
    </>
  );
}

/** A new password, with all that a mail program asks for. */
export function PasswordNotice({
  made,
  server,
  onDone,
}: {
  made: NewPassword;
  server: string;
  onDone: () => void;
}) {
  return (
    <Notice tone="info" title={`The password for ${made.address}`}>
      <div className="flex flex-col gap-3">
        <p>
          It is shown only now: we keep only what it is checked against. Enter it in the mail
          program, or give it to whoever has the mailbox. If it is lost, make another one.
        </p>
        <CopyField caption="User name and address" label="Address" value={made.address} />
        <CopyField caption="Password" label="Password" value={made.password} />
        <p className="text-xs">
          Many programs ask for nothing else. Others want the server too, which is {server}.
        </p>
        <div>
          <Button onClick={onDone}>Done</Button>
        </div>
      </div>
    </Notice>
  );
}
