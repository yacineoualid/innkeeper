// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from "react";

/** A value once it has stayed the same for a while, such as what someone types. */
export function useDebounced<T>(value: T, ms: number): T {
  const [settled, setSettled] = useState(value);
  useEffect(() => {
    const timer = setTimeout(() => setSettled(value), ms);
    return () => clearTimeout(timer);
  }, [value, ms]);
  return settled;
}
