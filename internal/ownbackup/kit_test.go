// SPDX-License-Identifier: AGPL-3.0-only

package ownbackup

import (
	"strings"
	"testing"
)

const testID = "0a1b2c3d-0000-4000-8000-0123456789ab"

// TestParseKit: package backups tests it with the kits that it writes.
func TestParseKit(t *testing.T) {
	key := NewKey()
	for _, tc := range []struct {
		name, text string
		want       Kit
	}{
		{
			"of a directory", "RECOVERY KEY\n\n    " + key + "\n\n    restic -r /mnt/b/control-plane/" + testID + " restore latest --target innkeeper-backup\n",
			Kit{Key: key, Repository: "/mnt/b/control-plane/" + testID},
		},
		{
			"with other line ends, and quotes", "\uFEFFX\r\n  " + key + "  \r\n    export AWS_ACCESS_KEY_ID='A'\\''B'\r\n    restic -r '/mnt/my disk/control-plane/x' restore latest --target innkeeper-backup\r\n",
			Kit{Key: key, Repository: "/mnt/my disk/control-plane/x", AccessKeyID: "A'B"},
		},
		{"only a key, as typed", strings.ToLower(strings.ReplaceAll(key, "-", " ")), Kit{Key: key}},
		{"something else", "# A recipe\n\nrestic -r\nrestic -r x\n", Kit{}},
	} {
		if got := ParseKit(tc.text); got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestParseAddress(t *testing.T) {
	for address, want := range map[string]Place{
		"/var/backups/innkeeper/control-plane/" + testID:                       {Directory: "/var/backups/innkeeper"},
		" /mnt/my disk/control-plane/" + testID + "/\n":                        {Directory: "/mnt/my disk"},
		"s3:https://s3.example.com/b-1/innkeeper/control-plane/" + testID:      {Endpoint: "https://s3.example.com", Bucket: "b-1"},
		"s3:https://s3.example.com:9000/b-1/innkeeper/control-plane/" + testID: {Endpoint: "https://s3.example.com:9000", Bucket: "b-1"},
	} {
		got, id, err := ParseAddress(address)
		if err != nil || got != want || id != testID || got.InBucket() != (want.Bucket != "") {
			t.Errorf("%q is %+v, %s, %v", address, got, id, err)
		}
	}
	for _, bad := range []string{
		"", "/mnt/b", "/control-plane/" + testID, "mnt/control-plane/" + testID, "/mnt/../etc/control-plane/" + testID, "/mnt/control-plane/" + strings.ToUpper(testID), "/mnt/projects/" + testID,
		"s3:http://s3.example.com/b/innkeeper/control-plane/" + testID, "s3:https://s3.example.com/innkeeper/control-plane/" + testID, "s3:https://s3.example.com/b/other/control-plane/" + testID,
		"s3:https://a:b@s3.example.com/b/innkeeper/control-plane/" + testID, "sftp:x/control-plane/" + testID,
	} {
		if got, _, err := ParseAddress(bad); err == nil {
			t.Errorf("%q is %+v", bad, got)
		}
	}
	if p, id, err := ParseProjectAddress("/mnt/b/projects/" + testID); err != nil || p.Directory != "/mnt/b" || id != testID {
		t.Errorf("a project's: %+v, %s, %v", p, id, err)
	}
	if got := (Place{Endpoint: "https://s3.example.com", Bucket: "b"}).String() + "; " + (Place{Directory: "/b"}).String(); got != "the bucket b at https://s3.example.com; /b" {
		t.Error(got)
	}
}
