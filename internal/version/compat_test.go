// SPDX-License-Identifier: AGPL-3.0-only

package version

import "testing"

func TestCheckAgent(t *testing.T) {
	tests := []struct {
		agent, cp string
		ok        bool
	}{
		{"1.4.2", "1.4.2", true},
		{"1.4.0", "1.4.9", true},
		{"1.3.7", "1.4.0", true},
		{"v1.3.7", "v1.4.0", true},
		{"1.2.9", "1.4.0", false},
		{"1.4.3", "1.4.2", false},
		{"1.5.0", "1.4.9", false},
		{"0.9.0", "1.0.0", false},
		{"dev", "1.4.0", true},
		{"1.4.0", "0.0.0-dev", true},
		{"9.9.9-dev", "1.0.0", true},
		{"banana", "1.0.0", false},
		{"1.0.0", "1.0", false},
		{"1.0.0-rc.1", "1.0.0", true},
	}
	for _, tt := range tests {
		if err := CheckAgent(tt.agent, tt.cp); (err == nil) != tt.ok {
			t.Errorf("CheckAgent(%q, %q) = %v, want ok=%v", tt.agent, tt.cp, err, tt.ok)
		}
	}
}
