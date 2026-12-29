// SPDX-License-Identifier: AGPL-3.0-only

package landing

import (
	"maps"
	"slices"
)

// Rename gives names in a file other ones, wherever one stands by itself: with anna_shop,
// neither anna_shop2 nor anna_shop.sql changes. It returns the names that it found.
func Rename(content []byte, names map[string]string) (with []byte, found []string) {
	if len(names) == 0 {
		return content, nil
	}
	had := map[string]bool{}
	var out []byte
	done := 0
	for i := 0; i < len(content); {
		if !inName(content[i]) {
			i++
			continue
		}
		end := i + 1
		for end < len(content) && inName(content[end]) {
			end++
		}
		if to, is := names[string(content[i:end])]; is {
			out = append(append(out, content[done:i]...), to...)
			done = end
			had[string(content[i:end])] = true
		}
		i = end
	}
	if done == 0 {
		return content, nil
	}
	return append(out, content[done:]...), slices.Sorted(maps.Keys(had))
}
