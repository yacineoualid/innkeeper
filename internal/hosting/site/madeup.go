// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"crypto/rand"
	"math/big"
	"strconv"
)

// Made-up names for new sites (ADR-0051, decision 22), such as quiet-otter. Nobody chooses
// them, so nobody gets one that looks like a bank's. The words are short, plain, and mean no
// harm; none is a trade, a place or a brand that somebody could pretend to be.
var (
	kinds = [...]string{
		"amber", "autumn", "azure", "brave", "breezy", "bright", "brisk", "bronze", "calm", "cheerful", "clear", "clever",
		"cobalt", "copper", "coral", "cosy", "crimson", "crisp", "curious", "dapper", "daring", "eager", "early", "emerald",
		"evening", "fair", "fond", "fresh", "friendly", "frosty", "gentle", "glad", "golden", "green", "happy", "helpful",
		"honest", "humble", "indigo", "ivory", "jolly", "keen", "kind", "lively", "lunar", "mellow", "merry", "mild",
		"misty", "modest", "morning", "neat", "nimble", "noble", "olive", "orange", "patient", "playful", "plucky", "polite",
		"proud", "purple", "quick", "quiet", "rapid", "rosy", "ruby", "rustic", "sandy", "scarlet", "serene", "silent",
		"silver", "simple", "sleek", "sleepy", "smart", "smooth", "snowy", "soft", "solar", "spring", "steady", "summer",
		"sunny", "swift", "teal", "tidy", "tranquil", "velvet", "violet", "vivid", "warm", "winter", "wise", "witty",
	}
	things = [...]string{
		"acorn", "alder", "aspen", "aster", "badger", "bamboo", "basil", "beach", "beacon", "bear", "beech", "birch",
		"bison", "bloom", "bluebell", "breeze", "bridge", "brook", "canyon", "cedar", "cliff", "cloud", "clover", "comet",
		"cove", "crane", "creek", "cricket", "crocus", "curlew", "daisy", "dawn", "deer", "dolphin", "dove", "dune",
		"eagle", "elm", "falcon", "fern", "field", "finch", "fjord", "forest", "fox", "garden", "garnet", "glade",
		"glen", "grove", "gull", "harbour", "hare", "hawk", "hazel", "heath", "heron", "hill", "holly", "horizon",
		"iris", "island", "ivy", "jasmine", "juniper", "kestrel", "kite", "lagoon", "lake", "lantern", "lark", "laurel",
		"leaf", "lemon", "lilac", "lily", "linden", "lotus", "lynx", "magpie", "maple", "marten", "meadow", "mill",
		"moon", "moss", "mountain", "oak", "oasis", "ocean", "orchard", "orchid", "otter", "owl", "panda", "path",
		"pebble", "pelican", "penguin", "petal", "pine", "plum", "pond", "poplar", "poppy", "prairie", "puffin", "quail",
		"quartz", "rabbit", "raven", "reed", "reef", "ridge", "river", "robin", "rose", "saffron", "sage", "seal",
		"shore", "sparrow", "spruce", "squirrel", "star", "stone", "stork", "stream", "swan", "thistle", "tide", "tiger",
		"trail", "tulip", "turtle", "valley", "wave", "willow", "wren", "yew",
	}
)

// MadeUp returns two words at random. If the names without a number are taken, ask with a
// number: there are as many of those as anybody needs.
func MadeUp(number bool) (kind, thing string) {
	kind, thing = kinds[random(len(kinds))], things[random(len(things))]
	if number {
		thing += strconv.Itoa(10 + random(9990))
	}
	return kind, thing
}

func random(n int) int {
	i, _ := rand.Int(rand.Reader, big.NewInt(int64(n))) // it never fails (Go 1.24)
	return int(i.Int64())
}
