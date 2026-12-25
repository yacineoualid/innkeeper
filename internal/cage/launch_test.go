// SPDX-License-Identifier: AGPL-3.0-only

package cage

import (
	"bytes"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoginShell(t *testing.T) {
	f := filepath.Join(t.TempDir(), "passwd")
	data := "root:x:0:0:root:/root:/bin/bash\n" +
		"jdoe:x:100001:100001:Innkeeper account:/home/jdoe:/bin/bash\n" +
		"shop:x:100002:100002:Innkeeper account:/home/shop:/usr/sbin/nologin\n" +
		"odd:x:100003:100003::/home/odd:bash\n" +
		"caged:x:100004:100004:Innkeeper account:/home/caged:/usr/libexec/innkeeper/ik-cage\n" +
		"zsh:x:100005:100005::/home/zsh:/usr/bin/zsh\n"
	if err := os.WriteFile(f, []byte(data), 0o644); err != nil { //nolint:gosec // test file
		t.Fatal(err)
	}
	old := passwdFile
	passwdFile = f
	t.Cleanup(func() { passwdFile = old })
	// Bash where the login shell is the cage, nologin, odd or missing (or
	// /bin/sh on a system without bash).
	fallback := Shell
	if _, err := os.Stat(Shell); err != nil {
		fallback = "/bin/sh"
	}
	for name, want := range map[string]string{
		"jdoe":    "/bin/bash",
		"zsh":     "/usr/bin/zsh",
		"caged":   fallback, // the cage itself
		"shop":    fallback, // nologin
		"odd":     fallback, // not an absolute path
		"missing": fallback,
	} {
		if got := loginShell(name); got != want {
			t.Errorf("loginShell(%q) = %q, want %q", name, got, want)
		}
	}
}

// TestLaunch runs the launcher with a stand-in for bubblewrap that prints
// its arguments, the first file it was given and its options, then exits
// with 7.
func TestLaunch(t *testing.T) {
	fake := filepath.Join(t.TempDir(), "bwrap")
	script := "#!/bin/sh\necho \"$@\"\ncat <&3\ntr '\\000' ' ' <&6\nexit 7\n"
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil { //nolint:gosec // a test program
		t.Fatal(err)
	}
	if a, err := Current(); err == nil && os.Geteuid() != 0 && a.check() != nil {
		t.Skipf("this user cannot have a cage: %v", a.check())
	}
	var out, errs bytes.Buffer
	code, err := Launch([]string{"/bin/true"}, LaunchOptions{Bwrap: fake, Stdout: &out, Stderr: &errs})
	if os.Geteuid() == 0 {
		if err == nil || !strings.Contains(err.Error(), "root") {
			t.Errorf("Launch as root = %d, %v; want a refusal", code, err)
		}
		return
	}
	if err != nil {
		t.Fatalf("Launch = %v (stderr %q)", err, errs.String())
	}
	if code != 7 {
		t.Errorf("exit status %d, want bubblewrap's 7", code)
	}
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitN(out.String(), "\n", 2)
	// The options come through a file: only the command is on the command
	// line, which other users may read.
	if lines[0] != "--args 6 -- /bin/true" {
		t.Errorf("bubblewrap's arguments: %q", lines[0])
	}
	if !strings.Contains(out.String(), "--unshare-user") || !strings.Contains(out.String(), "--clearenv") {
		t.Errorf("bubblewrap's options: %q", out.String())
	}
	if len(lines) < 2 || !strings.Contains(lines[1], me.Username+":x:"+me.Uid+":") {
		t.Errorf("the cage's /etc/passwd does not list %s: %q", me.Username, out.String())
	}
}
