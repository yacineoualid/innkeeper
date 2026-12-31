// SPDX-License-Identifier: AGPL-3.0-only

/** Where the browser keeps what somebody opened lately (opened.ts). */
export const openedKey = "innkeeper.opened";

/** For signing out, which should not have to load all that knows what is kept. */
export const forgetOpened = () => localStorage.removeItem(openedKey);
