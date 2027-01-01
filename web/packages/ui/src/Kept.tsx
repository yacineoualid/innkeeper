// SPDX-License-Identifier: Apache-2.0

import {
  createContext,
  type ReactNode,
  useContext,
  useEffect,
  useEffectEvent,
  useState,
} from "react";

const Seen = createContext(true);

/**
 * What is kept while somebody looks elsewhere, such as a half-typed form or an upload. A window that was opened in
 * it closes once it is out of sight: it belongs to the whole page, and would stand over what one has gone to.
 */
export function Kept({ seen, children }: { seen: boolean; children: ReactNode }) {
  return <Seen value={useContext(Seen) && seen}>{children}</Seen>;
}

/**
 * Whether a window is open, which it is only as long as what it belongs to is seen. It can be opened by itself, or
 * from outside, with open and onChange.
 */
export function useWindow(
  open: boolean | undefined,
  onChange: ((open: boolean) => void) | undefined,
): [open: boolean, change: (open: boolean) => void] {
  const seen = useContext(Seen);
  const [own, setOwn] = useState(false);
  const is = open ?? own;
  const change = (to: boolean) => {
    setOwn(to);
    onChange?.(to);
  };
  const close = useEffectEvent(() => change(false));
  useEffect(() => {
    if (is && !seen) close();
  }, [is, seen]);
  return [is && seen, change];
}
