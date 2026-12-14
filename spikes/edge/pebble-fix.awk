# SPDX-License-Identifier: AGPL-3.0-only
#
# Rewrites Pebble's MemoryStore.FindValidAuthorization (db/memorystore.go,
# v2.10.3) so that it releases the store's lock before it takes each
# authorisation's lock. As released, it holds the store's read lock while
# waiting for an authorisation that the Authz handler has locked; that
# handler waits for the store's read lock, which a queued writer blocks:
# a deadlock under concurrent orders. See README.md.
/^func \(m \*MemoryStore\) FindValidAuthorization\(/ { infn = 1 }
infn && /^\tm\.RLock\(\)$/ {
	print "\tm.RLock()"
	print "\tauthzs := make([]*core.Authorization, 0, len(m.authorizationsByID))"
	print "\tfor _, authz := range m.authorizationsByID {"
	print "\t\tauthzs = append(authzs, authz)"
	print "\t}"
	print "\tm.RUnlock()"
	next
}
infn && /^\tdefer m\.RUnlock\(\)$/ { next }
infn && /^\tfor _, authz := range m\.authorizationsByID \{$/ {
	print "\tfor _, authz := range authzs {"
	infn = 0
	patched = 1
	next
}
{ print }
END { if (!patched) exit 1 }
