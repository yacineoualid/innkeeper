// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/agent/runtimes"
)

// service is the half of a backup that runs in its sandbox.
type service struct {
	// restic is the program; files, config, out and repository are where the
	// sandbox has them, and credentials where systemd put those.
	restic                                      string
	files, config, out, credentials, cache, tmp string
	log                                         io.Writer
}

// Main is `innkeeperd backup`, which innkeeper-backup@.service runs.
func Main(ctx context.Context, args []string, log io.Writer) error {
	if len(args) != 1 || args[0] != "run" {
		return errors.New("usage: innkeeperd backup run (systemd starts this)")
	}
	s := &service{
		restic: runtimes.Restic, files: insideFiles, config: insideConfig, out: insideOut,
		credentials: os.Getenv("CREDENTIALS_DIRECTORY"), cache: os.Getenv("CACHE_DIRECTORY"), tmp: os.TempDir(), log: log,
	}
	if s.credentials == "" {
		return errors.New("systemd starts this, with the backup's credentials")
	}
	return s.run(ctx)
}

// run does the task and leaves its result, also when that is a failure.
func (s *service) run(ctx context.Context) error {
	b, err := os.ReadFile(filepath.Join(s.credentials, TaskFile)) //nolint:gosec // systemd names the folder
	if err != nil {
		return err
	}
	var t Task
	if err := json.Unmarshal(b, &t); err != nil {
		return fmt.Errorf("read the task: %w", err)
	}
	r := s.do(ctx, t)
	if b, err = json.Marshal(r); err != nil {
		return err
	}
	name := filepath.Join(s.out, ResultFile)
	if err := os.WriteFile(name+".new", b, 0o600); err != nil { //nolint:gosec // the sandbox's own folder
		return err
	}
	if err := os.Rename(name+".new", name); err != nil { //nolint:gosec // as above
		return err
	}
	if r.Problem != "" {
		return errors.New(r.Problem)
	}
	return nil
}

// excluded are what a backup leaves out, besides folders that say themselves
// that they are caches (CACHEDIR.TAG).
var excluded = []string{
	".cache",
	".npm/_cacache",
	".npm/_logs",
	".composer/cache",
	// Copies that undo an update to WordPress (ADR-0027, decision 8).
	".innkeeper/wordpress/*/copy",
	// An app that is being installed.
	"sites/*/.innkeeper-new",
	"sites/*/public/wp-content/cache",
}

func (s *service) do(ctx context.Context, t Task) Result {
	r := Result{ID: t.ID}
	args := []string{
		"backup", "--json", "--quiet", "--host", t.Account, "--group-by", "host", "--exclude-caches",
		"--tag", "innkeeper", "--tag", "backup-" + t.ID,
	}
	if t.Nightly {
		args = append(args, "--tag", "nightly")
	}
	for _, e := range excluded {
		args = append(args, "--exclude", filepath.Join(s.files, e))
	}
	args = append(args, s.files, s.config)
	out := s.unlocked(ctx, t, args...)
	if out.code == exitNoRepository {
		if made := s.exec(ctx, t, "init"); made.code != 0 {
			r.Problem = made.problem("make the project's repository")
			return r
		}
		out = s.exec(ctx, t, args...)
	}
	if out.code != 0 && out.code != exitSomeUnread {
		r.Problem = out.problem("back the project up")
		return r
	}
	sum, err := summaryOf(out.stdout)
	if err != nil {
		r.Problem = "restic did not say what it backed up: " + err.Error()
		return r
	}
	r.Snapshot, r.Files, r.Bytes, r.Added = sum.SnapshotID, sum.Files, sum.Bytes, sum.Added
	r.Missing = s.missing(out)
	s.tidy(ctx, t, &r)
	return r
}

// Exit statuses of restic.
const (
	exitSomeUnread    = 3 // there is a backup, but not everything could be read
	exitNoRepository  = 10
	exitLocked        = 11
	exitWrongPassword = 12
)

// unlocked is exec that takes a lock away which a backup left that was cut
// short: only one runs at a time. Each run of restic takes half a second to
// open the repository, so nothing is asked beforehand.
func (s *service) unlocked(ctx context.Context, t Task, args ...string) output {
	out := s.exec(ctx, t, args...)
	if out.code == exitLocked && s.exec(ctx, t, "unlock", "--remove-all").code == 0 {
		return s.exec(ctx, t, args...)
	}
	return out
}

// tidy removes old backups, and checks the repository if that is asked for.
// The new backup is there already: what fails here does not undo it.
func (s *service) tidy(ctx context.Context, t Task, r *Result) {
	args := []string{
		"forget", "--json", "--quiet", "--group-by", "", "--tag", "innkeeper",
		// Counted from the newest, so the last ones stay when backups stop.
		"--keep-within", strconv.FormatUint(uint64(t.Keep.Days), 10) + "d",
	}
	if t.Keep.Weeks > 0 {
		args = append(args, "--keep-within-weekly", strconv.FormatUint(uint64(t.Keep.Weeks)*7, 10)+"d")
	}
	if t.Keep.Months > 0 {
		args = append(args, "--keep-within-monthly", strconv.FormatUint(uint64(t.Keep.Months), 10)+"m")
	}
	if t.Prune {
		args = append(args, "--prune")
	}
	if out := s.unlocked(ctx, t, args...); out.code == 0 {
		r.Snapshots = keptBy(out.stdout)
		r.Pruned = t.Prune
	}
	if out := s.exec(ctx, t, "stats", "--mode", "raw-data", "--json"); out.code == 0 {
		var st struct {
			Size uint64 `json:"total_size"`
		}
		if json.Unmarshal(out.stdout, &st) == nil {
			r.Stored = st.Size
		}
	}
	if t.CheckPart == 0 || ctx.Err() != nil {
		return
	}
	out := s.unlocked(ctx, t, "check", "--quiet", fmt.Sprintf("--read-data-subset=%d/%d", t.CheckPart, CheckParts))
	if ctx.Err() != nil {
		return
	}
	r.Checked = true
	if out.code != 0 {
		r.Damage = out.problem("read the backups back")
	}
}

// keptBy lists the snapshots that forget kept, or nil if it does not say. What
// it prints of removing data comes after.
func keptBy(stdout []byte) []string {
	var groups []struct {
		Keep []struct {
			ID string `json:"id"`
		} `json:"keep"`
	}
	if json.NewDecoder(bytes.NewReader(stdout)).Decode(&groups) != nil || len(groups) == 0 {
		return nil
	}
	var kept []string
	for _, g := range groups {
		for _, k := range g.Keep {
			kept = append(kept, k.ID)
		}
	}
	return kept
}

// output is what a run of restic came to.
type output struct {
	code   int
	stdout []byte
	stderr []string
	// ended is why it was ended, if it was.
	ended error
}

// maxOutput is how much of what restic prints is kept.
const maxOutput = 32 << 20

// exec runs restic. Its password and keys are in files, never in its
// arguments or environment.
func (s *service) exec(ctx context.Context, t Task, args ...string) output {
	fmt.Fprintln(s.log, "restic", args[0])
	if t.Repository == insideRepository {
		args = append([]string{"--no-cache"}, args...) // it is as near as a cache
	}
	cmd := exec.CommandContext(ctx, s.restic, args...) //nolint:gosec // the agent's own program and arguments
	cmd.Env = []string{
		"PATH=/usr/bin:/bin", "HOME=" + s.tmp, "TMPDIR=" + s.tmp, "LANG=C.UTF-8",
		"RESTIC_REPOSITORY=" + t.Repository,
		"RESTIC_PASSWORD_FILE=" + filepath.Join(s.credentials, PasswordFile),
		"RESTIC_CACHE_DIR=" + s.cache,
		"AWS_SHARED_CREDENTIALS_FILE=" + filepath.Join(s.credentials, S3File),
	}
	if t.Region != "" {
		cmd.Env = append(cmd.Env, "AWS_DEFAULT_REGION="+t.Region)
	}
	cmd.Env = append(cmd.Env, t.Proxy...)
	// Interrupted, restic removes its lock.
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 30 * time.Second
	stdout, stderr := &limited{n: maxOutput}, &limited{n: maxOutput}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err := cmd.Run()
	out := output{stdout: stdout.b.Bytes(), ended: ctx.Err()}
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		out.code = exit.ExitCode()
	case err != nil:
		out.code = -1
		out.stderr = []string{err.Error()}
	}
	for l := range strings.SplitSeq(stderr.b.String(), "\n") {
		if l = strings.TrimSpace(strings.ToValidUTF8(l, "?")); l != "" {
			out.stderr = append(out.stderr, l)
		}
	}
	// A few lines for the journal; there may be one for each file.
	for _, l := range out.stderr[:min(len(out.stderr), 20)] {
		fmt.Fprintln(s.log, l)
	}
	return out
}

// limited keeps the first n bytes that are written to it.
type limited struct {
	b bytes.Buffer
	n int
}

func (l *limited) Write(p []byte) (int, error) {
	if room := l.n - l.b.Len(); room > 0 {
		l.b.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// problem says for people why restic failed at something.
func (o output) problem(at string) string {
	why := "restic ended with exit status " + strconv.Itoa(o.code)
	switch {
	case o.ended != nil:
		why = "it was stopped"
	case o.code == exitWrongPassword:
		why = "it was made with another password"
	default:
		// The last line that says something.
		for _, l := range o.stderr {
			if m := messageOf(l); m != "" {
				why = m
			}
		}
	}
	if len(why) > 500 {
		why = strings.ToValidUTF8(why[:500], "") + "…"
	}
	return "Could not " + at + ": " + why
}

// messageOf takes the message out of a line, which is text or JSON.
func messageOf(l string) string {
	if !strings.HasPrefix(l, "{") {
		return strings.TrimPrefix(l, "Fatal: ")
	}
	var m struct {
		Type    string `json:"message_type"`
		Message string `json:"message"`
	}
	if json.Unmarshal([]byte(l), &m) == nil && m.Type == "exit_error" {
		return strings.TrimPrefix(m.Message, "Fatal: ")
	}
	return ""
}

// summary is what restic says of a backup at its end.
type summary struct {
	Type       string `json:"message_type"`
	SnapshotID string `json:"snapshot_id"`
	Files      uint64 `json:"total_files_processed"`
	Bytes      uint64 `json:"total_bytes_processed"`
	Added      uint64 `json:"data_added_packed"`
}

func summaryOf(stdout []byte) (summary, error) {
	for l := range bytes.SplitSeq(stdout, []byte("\n")) {
		var s summary
		if json.Unmarshal(l, &s) == nil && s.Type == "summary" && s.SnapshotID != "" {
			return s, nil
		}
	}
	return summary{}, errors.New("there is no summary")
}

// maxNamed is how many of the files that could not be read are named.
const maxNamed = 5

// missing says which of the project's files a backup could not read. Files
// that went away while it ran are not missed: programs come and go with them.
func (s *service) missing(o output) string {
	var names []string
	n, why := 0, ""
	for _, l := range o.stderr {
		var m struct {
			Type  string `json:"message_type"`
			Item  string `json:"item"`
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(l), &m) != nil || m.Type != "error" || strings.HasSuffix(m.Error.Message, "no such file or directory") {
			continue
		}
		n++
		if why == "" {
			why = m.Error.Message
		}
		if rel, err := filepath.Rel(s.files, m.Item); err == nil && len(names) < maxNamed {
			names = append(names, strconv.Quote(rel))
		}
	}
	if n == 0 {
		return ""
	}
	what := strings.Join(names, ", ")
	if n > len(names) {
		what = strings.TrimPrefix(fmt.Sprintf("%s and %d more", what, n-len(names)), " and ")
	}
	why = strings.ReplaceAll(why, s.files+"/", "")
	if len(why) > 300 {
		why = strings.ToValidUTF8(why[:300], "") + "…"
	}
	return "Could not read " + what + ": " + why
}
