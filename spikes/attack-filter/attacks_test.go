// SPDX-License-Identifier: AGPL-3.0-only

package attackfilter

import (
	"io/fs"
	"path"
	"strings"
	"testing"

	"github.com/corazawaf/coraza-coreruleset/v4/tests"
	"gopkg.in/yaml.v3"
)

type ftw struct {
	RuleID int `yaml:"rule_id"`
	Tests  []struct {
		ID     int    `yaml:"test_id"`
		Desc   string `yaml:"desc"`
		Stages []struct {
			Input struct {
				Headers map[string]string `yaml:"headers"`
				Method  string            `yaml:"method"`
				URI     string            `yaml:"uri"`
				Data    string            `yaml:"data"`
				Encoded string            `yaml:"encoded_request"`
			} `yaml:"input"`
			Output struct {
				Log struct {
					Expect []int `yaml:"expect_ids"`
					No     []int `yaml:"no_expect_ids"`
				} `yaml:"log"`
			} `yaml:"output"`
		} `yaml:"stages"`
	} `yaml:"tests"`
}

// strictest has the rules at their fourth level.
const strictest = `SecAction "id:900000,phase:1,pass,t:none,nolog,setvar:tx.blocking_paranoia_level=4"`

// TestAttacks: which part of the attacks in the rules' own tests is refused, and which part
// of their samples of what is harmless.
func TestAttacks(t *testing.T) {
	for name, more := range map[string]string{"the first level": "", "the strictest level": strictest} {
		w := build(t, more)
		var attacks, refused, harmless, wrong int
		err := fs.WalkDir(tests.FS, ".", func(p string, _ fs.DirEntry, err error) error {
			group := path.Base(path.Dir(p))
			if err != nil || !strings.HasSuffix(p, ".yaml") || !strings.Contains(group, "ATTACK") && !strings.Contains(group, "PROTOCOL") {
				return err
			}
			b, err := fs.ReadFile(tests.FS, p)
			if err != nil {
				return err
			}
			var f ftw
			if yaml.Unmarshal(b, &f) != nil {
				return nil // a few use what this does not read
			}
			for _, x := range f.Tests {
				for _, s := range x.Stages {
					in := s.Input
					if in.Encoded != "" || in.Method == "" {
						continue
					}
					h := map[string]string{"Accept": "*/*", "User-Agent": "Mozilla/5.0"}
					for k, v := range in.Headers {
						h[k] = v
					}
					if in.Data != "" && h["Content-Type"] == "" {
						h["Content-Type"] = "application/x-www-form-urlencoded"
					}
					no := run(w, req{"", in.Method, in.URI, h, []byte(in.Data)}, strings.NewReader(in.Data)) != nil
					switch {
					case len(s.Output.Log.Expect) > 0:
						if attacks++; no {
							refused++
						}
					case len(s.Output.Log.No) > 0:
						if harmless++; no {
							wrong++
						}
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: refused %d of %d attacks, and %d of %d harmless ones", name, refused, attacks, wrong, harmless)
	}
}
