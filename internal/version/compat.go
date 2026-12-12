// SPDX-License-Identifier: AGPL-3.0-only

package version

import (
	"fmt"
	"strconv"
	"strings"
)

// CheckAgent reports whether an agent at version agent may connect to a
// control plane at version controlPlane (ADR-0004): the agent may be on the
// same minor version or one older, never newer. Development builds ("dev",
// or a version with a "-dev" suffix) are always accepted, on either side.
func CheckAgent(agent, controlPlane string) error {
	a, aDev, aErr := parse(agent)
	c, cDev, cErr := parse(controlPlane)
	if aDev || cDev {
		return nil
	}
	if aErr != nil {
		return fmt.Errorf("agent version %q: %w", agent, aErr)
	}
	if cErr != nil {
		return fmt.Errorf("control plane version %q: %w", controlPlane, cErr)
	}
	switch {
	case a[0] != c[0]:
		return fmt.Errorf("agent %s and control plane %s have different major versions; update the agent", agent, controlPlane)
	case a[1] > c[1] || (a[1] == c[1] && a[2] > c[2]):
		return fmt.Errorf("agent %s is newer than the control plane %s; update the control plane first", agent, controlPlane)
	case c[1]-a[1] > 1:
		return fmt.Errorf("agent %s is more than one minor version behind the control plane %s; update the agent", agent, controlPlane)
	}
	return nil
}

// parse reads "1.2.3", with an optional "v" and a pre-release suffix.
func parse(v string) (parts [3]int, dev bool, err error) {
	v = strings.TrimPrefix(v, "v")
	if v == "dev" || v == "" {
		return parts, true, nil
	}
	core, pre, _ := strings.Cut(v, "-")
	if pre == "dev" || strings.HasPrefix(pre, "dev.") {
		dev = true
	}
	fields := strings.Split(core, ".")
	if len(fields) != 3 {
		return parts, dev, fmt.Errorf("not a version of the form 1.2.3")
	}
	for i, f := range fields {
		n, err := strconv.Atoi(f)
		if err != nil || n < 0 {
			return parts, dev, fmt.Errorf("not a version of the form 1.2.3")
		}
		parts[i] = n
	}
	return parts, dev, nil
}
