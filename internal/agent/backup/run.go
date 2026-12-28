// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/yacineoualid/innkeeper/internal/agent/runtimes"
)

// service is the half of a backup that runs in its sandbox.
type service struct {
	// restic is the program; the others are where the sandbox has them, and
	// credentials where systemd put those.
	restic                               string
	files, databases, containers, config string
	mail                                 string
	own                                  string
	out, credentials, cache, tmp         string
	log                                  io.Writer
	// dir is where restic runs, if that matters.
	dir string
	// lacks says which part was not there to be backed up.
	lacks string
	// room is what the disk of a repository in a directory has left; nil asks
	// the disk.
	room func() (uint64, error)
}

// Podman keeps an account's volumes in volumesDir of storageDir, in the
// account's containers' folder. All of that belongs to the project, so any part
// may be a link: the kernel must be the one to walk through it, as the view of
// it follows none. systemd would look links up by itself.
const (
	storageDir = ".local/share/containers/storage"
	volumesDir = "volumes"
)

// ownersFlag comes before the folder that `innkeeperd backup unpack` unpacks
// into, with Owners.
const ownersFlag = "--owners="

// UnpackCommand is the agent's command that unpacks an archive from its input
// into a folder.
func UnpackCommand(dir string, how Unpacking) []string {
	args := []string{"/usr/bin/innkeeperd", "backup", "unpack"}
	if how.Owners != nil {
		args = append(args, ownersFlag+how.Owners.String())
	}
	return append(append(args, dir), how.Skip...)
}

// Main is `innkeeperd backup`. innkeeper-backup@.service pauses the project and
// lets it go on, and innkeeper-backup-copy@.service does each step in between,
// in its sandbox.
//
// `innkeeperd backup read` reads from a backup, in a sandbox as well, and
// `innkeeperd backup unpack` writes what was read, as the project.
func Main(ctx context.Context, args []string, log io.Writer) error {
	if len(args) >= 2 && args[0] == "unpack" {
		var how Unpacking
		args = args[1:]
		if args[0] == foreignFlag && len(args) == 2 {
			unix.Umask(0) // as below
			return unpackForeign(os.Stdin, os.Stdout, args[1])
		}
		if o, ok := strings.CutPrefix(args[0], ownersFlag); ok && len(args) > 1 {
			var err error
			if how.Owners, err = ParseOwners(o); err != nil {
				return err
			}
			args = args[1:]
		}
		how.Skip = args[1:]
		unix.Umask(0) // the archive says what each file's mode is
		return Unpack(os.Stdin, args[0], how)
	}
	if len(args) == 2 {
		p, step, acct := newPauser(log), args[0], args[1] //nolint:gosec // there are two
		switch step {
		case "pause":
			return p.pause(ctx, acct)
		case "resume":
			return p.resume(ctx, acct, false)
		case "release":
			return p.resume(ctx, acct, true)
		}
	}
	if len(args) != 1 || args[0] != "step" && args[0] != "read" {
		return errors.New("usage: innkeeperd backup step|read, pause|resume|release ACCOUNT, or unpack FOLDER [SKIP...] (systemd and the agent start these)")
	}
	s := &service{
		restic: runtimes.Restic, files: insideFiles, databases: insideDatabases, containers: insideContainers, config: insideConfig, mail: insideMail, own: insideOwn, out: insideOut,
		credentials: os.Getenv("CREDENTIALS_DIRECTORY"), cache: os.Getenv("CACHE_DIRECTORY"), tmp: os.TempDir(), log: log,
	}
	if s.credentials == "" {
		return errors.New("systemd starts this, with the backup's credentials")
	}
	if args[0] == "read" {
		s.log = io.Discard // what goes wrong is for the agent, on stderr
		return s.read(ctx, os.Stdout)
	}
	return s.steps(ctx)
}

// steps does the next step of a project's backup, as the project is paused and
// goes on in between. Of Innkeeper itself it does them all, for nothing pauses:
// systemd 252 has no credentials for a service's second command.
func (s *service) steps(ctx context.Context) error {
	t, err := s.task()
	if err != nil {
		return err
	}
	for {
		last := t.Account != Own || s.next(t) == "tidy"
		if err := s.step(ctx); err != nil || last {
			return err
		}
	}
}

func (s *service) task() (Task, error) {
	var t Task
	b, err := os.ReadFile(filepath.Join(s.credentials, TaskFile)) //nolint:gosec // systemd names the folder
	if err != nil {
		return t, err
	}
	if err := json.Unmarshal(b, &t); err != nil {
		return t, fmt.Errorf("read the task: %w", err)
	}
	return t, nil
}

// next is the step to do: each leaves a file behind. Nothing changes what is
// backed up of Innkeeper itself, so one pass is enough.
func (s *service) next(t Task) string {
	steps := []struct{ leaves, name string }{{firstFile, "first"}, {ResultFile, "second"}}
	if t.Account == Own {
		steps = steps[1:]
	}
	for _, step := range steps {
		if _, err := os.Stat(filepath.Join(s.out, step.leaves)); err != nil { //nolint:gosec // the sandbox's own folder
			return step.name
		}
	}
	return "tidy"
}

// step does the next step, and leaves the result as it is then, also when that
// is a failure. After one, systemd starts no further step.
func (s *service) step(ctx context.Context) error {
	t, err := s.task()
	if err != nil {
		return err
	}
	r := Result{ID: t.ID}
	switch s.next(t) {
	case "first":
		// It does most of the work, while the project runs. Only what is
		// wrong with the repository is of interest here.
		var out output
		if out, r.Problem = s.backup(ctx, t, "--tag", firstPass); r.Problem == "" {
			if sum, err := summaryOf(out.stdout); err == nil {
				r.Added = sum.Added
			}
			return s.leave(firstFile, r)
		}
	case "second":
		var out output
		if out, r.Problem = s.backup(ctx, t, tagsOf(t)...); r.Problem != "" {
			break
		}
		sum, err := summaryOf(out.stdout)
		if err != nil {
			r.Problem = "restic did not say what it backed up: " + err.Error()
			break
		}
		var first Result
		if b, err := os.ReadFile(filepath.Join(s.out, firstFile)); err == nil { //nolint:gosec // the sandbox's own folder
			_ = json.Unmarshal(b, &first)
		}
		r.Snapshot, r.Files, r.Bytes, r.Added = sum.SnapshotID, sum.Files, sum.Bytes, first.Added+sum.Added
		r.Missing = s.missing(out)
		if s.lacks != "" {
			r.Missing = strings.TrimPrefix(r.Missing+". "+s.lacks, ". ")
		}
	case "tidy":
		// The new backup is there already: what fails here does not undo it.
		b, err := os.ReadFile(filepath.Join(s.out, ResultFile)) //nolint:gosec // the sandbox's own folder
		if err != nil {
			return err
		}
		if err := json.Unmarshal(b, &r); err != nil {
			return err
		}
		s.tidy(ctx, t, &r)
	}
	if err := s.leave(ResultFile, r); err != nil {
		return err
	}
	if r.Problem != "" {
		return errors.New(r.Problem)
	}
	return nil
}

// onlyDeletes has restic's prune remove files of which nothing is needed any
// longer, and write no others, as when the disk is full.
const onlyDeletes = "--max-repack-size=0"

// firstFile is what the first pass came to. It is no result: there is no
// backup until the second.
const firstFile = "first.json"

// leave writes a result down: ResultFile is for the agent.
func (s *service) leave(file string, r Result) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	name := filepath.Join(s.out, file)
	if err := os.WriteFile(name+".new", b, 0o600); err != nil { //nolint:gosec // the sandbox's own folder
		return err
	}
	return os.Rename(name+".new", name) //nolint:gosec // as above
}

// The tags of snapshots: ours, those of a first pass, which are no backups and
// go once the second is done, and what a backup is.
const (
	ourTag     = "innkeeper"
	backupTag  = "backup-" // and the backup's ID
	firstPass  = "innkeeper-first-pass"
	nightlyTag = "nightly"
	beforeTag  = "before-restore"
)

func tagsOf(t Task) []string {
	tags := []string{"--tag", ourTag, "--tag", backupTag + t.ID}
	if t.Nightly {
		tags = append(tags, "--tag", nightlyTag)
	}
	if t.BeforeRestore {
		tags = append(tags, "--tag", beforeTag)
	}
	return tags
}

// excluded are what a backup leaves out. Folders that say of themselves that
// they are caches (CACHEDIR.TAG) are not: with such a file, a program that broke
// into a site could have it left out without anybody noticing.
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

// RestoreFolder starts the names of the folders in which a restore gathers
// what it puts in place. They may be anywhere in the home.
const RestoreFolder = ".innkeeper-restore-"

// backup runs one pass, and makes the repository if there is none. The second
// value says why there is no snapshot, or is empty.
func (s *service) backup(ctx context.Context, t Task, tags ...string) (output, string) {
	if t.Account == Own {
		args := append([]string{"backup", "--json", "--quiet", "--host", "innkeeper", "--group-by", "host"}, tags...)
		return s.store(ctx, t, append(args, s.own)...)
	}
	args := []string{"backup", "--json", "--quiet", "--host", t.Account, "--group-by", "host"}
	args = append(args, tags...)
	for _, e := range excluded {
		args = append(args, "--exclude", filepath.Join(s.files, e))
	}
	args = append(args, "--exclude", RestoreFolder+"*", s.files, s.config)
	if _, err := os.Stat(s.databases); err == nil { // a project may have none
		args = append(args, s.databases)
	}
	if _, err := os.Stat(s.mail); err == nil {
		// What Dovecot can make again, and what is on its way or put away.
		for _, e := range []string{".*", "*/Maildir/tmp", "*/Maildir/*/tmp", "**/dovecot.index*", "**/dovecot.list.index*"} {
			args = append(args, "--exclude", filepath.Join(s.mail, e))
		}
		args = append(args, s.mail)
	}
	storage := filepath.Join(s.containers, storageDir)
	if fi, err := os.Lstat(filepath.Join(storage, volumesDir)); err == nil && fi.IsDir() {
		// restic runs in storage, so that they are /volumes in the backup.
		s.dir = storage
		defer func() { s.dir = "" }()
		args = append(args, volumesDir)
	} else if !errors.Is(err, fs.ErrNotExist) {
		s.lacks = "The data of the project's container apps could not be read: it is not where it should be"
	}
	return s.store(ctx, t, args...)
}

// store runs restic's backup, and makes the repository if there is none.
func (s *service) store(ctx context.Context, t Task, args ...string) (output, string) {
	out := s.unlocked(ctx, t, args...)
	if out.code == exitNoRepository {
		if made := s.exec(ctx, t, "init"); made.code != 0 {
			return made, made.problem("make the repository")
		}
		out = s.exec(ctx, t, args...)
	}
	if errors.Is(out.ended, errNoRoom) {
		// What was copied until then is in no backup, and would keep the disk
		// full. Nothing is written for this.
		if swept := s.exec(ctx, t, "prune", "--quiet", onlyDeletes); swept.code != 0 {
			fmt.Fprintln(s.log, "what a backup that was stopped had copied could not be removed:", swept.problem("make room"))
		}
	}
	if out.code != 0 && out.code != exitSomeUnread {
		what := "back the project up"
		if t.Account == Own {
			what = "back Innkeeper up"
		}
		return out, out.problem(what)
	}
	return out, ""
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
func (s *service) tidy(ctx context.Context, t Task, r *Result) {
	if t.Account != Own {
		// The first pass, and those of backups that were cut short.
		s.unlocked(ctx, t, "forget", "--quiet", "--group-by", "", "--tag", firstPass, "--unsafe-allow-remove-all")
	}
	if t.BeforeRestore {
		return // the backup that is put back may be the oldest
	}
	if len(t.Forget) > 0 && s.unlocked(ctx, t, append([]string{"forget", "--quiet"}, t.Forget...)...).code == 0 {
		r.Removed = slices.Clone(t.Forget)
	}
	args := []string{
		"forget", "--json", "--quiet", "--group-by", "", "--tag", ourTag, "--keep-tag", beforeTag,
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
	out := s.unlocked(ctx, t, args...)
	if errors.Is(out.ended, errNoRoom) {
		out = s.unlocked(ctx, t, append(args, onlyDeletes)...)
	}
	if out.code == 0 {
		kept, removed := forgotten(out.stdout)
		r.Snapshots, r.Removed = kept, append(r.Removed, removed...)
		r.Pruned = t.Prune
		// What follows may take long, and be cut short. What was removed must
		// be known all the same, or it would seem that somebody else did it.
		if err := s.leave(ResultFile, *r); err != nil {
			fmt.Fprintln(s.log, "write down which backups were removed:", err)
		}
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
	out = s.unlocked(ctx, t, "check", "--quiet", fmt.Sprintf("--read-data-subset=%d/%d", t.CheckPart, CheckParts))
	if ctx.Err() != nil {
		return
	}
	r.Checked = true
	if out.code != 0 {
		r.Damage = out.problem("read the backups back")
	}
}

// forgotten lists the snapshots that forget kept, and those that it removed;
// nothing if it does not say. What it prints of removing data comes after.
func forgotten(stdout []byte) (kept, removed []string) {
	type snapshot struct {
		ID string `json:"id"`
	}
	var groups []struct {
		Keep   []snapshot `json:"keep"`
		Remove []snapshot `json:"remove"`
	}
	if json.NewDecoder(bytes.NewReader(stdout)).Decode(&groups) != nil {
		return nil, nil
	}
	for _, g := range groups {
		for _, k := range g.Keep {
			kept = append(kept, k.ID)
		}
		for _, k := range g.Remove {
			removed = append(removed, k.ID)
		}
	}
	return kept, removed
}

// output is what a run of restic came to.
type output struct {
	code   int
	stdout []byte
	stderr []string
	// ended is why it was ended, if it was, and killed says that somebody else
	// did that, such as the kernel.
	ended  error
	killed bool
}

// maxOutput is how much of what restic prints is kept.
const maxOutput = 32 << 20

// exec runs restic. Its password and keys are in files, never in its
// arguments or environment.
func (s *service) exec(ctx context.Context, t Task, args ...string) output {
	stdout := &limited{n: maxOutput}
	out := s.execTo(ctx, t, stdout, args...)
	out.stdout = stdout.b.Bytes()
	return out
}

// execTo is exec that writes what restic prints to w.
func (s *service) execTo(ctx context.Context, t Task, w io.Writer, args ...string) output {
	fmt.Fprintln(s.log, "restic", args[0])
	if t.Repository == insideRepository {
		args = append([]string{"--no-cache"}, args...) // it is as near as a cache
	}
	if (t.Repository == insideRepository || s.room != nil) && t.Read == nil && !slices.Contains(args, onlyDeletes) {
		watched, stop := context.WithCancelCause(ctx)
		defer stop(nil)
		go s.watchRoom(watched, stop)
		ctx = watched
	}
	cmd := exec.CommandContext(ctx, s.restic, args...) //nolint:gosec // the agent's own program and arguments
	cmd.Dir = s.dir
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
	stderr := &limited{n: maxOutput}
	cmd.Stdout, cmd.Stderr = w, stderr
	err := cmd.Run()
	out := output{ended: context.Cause(ctx)}
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		out.code = exit.ExitCode()
		if st, ok := exit.Sys().(syscall.WaitStatus); ok {
			out.killed = st.Signaled() && st.Signal() == syscall.SIGKILL
		}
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

// leastFree is the room at which a backup that runs is stopped: the disk may be
// the one that the projects and their databases write to. It is less than what a
// backup needs to start (minFree), so that one that adds little still ends.
const leastFree = minFree / 2

var errNoRoom = errors.New("The disk where the backups go is nearly full: when less than 500 MB was left, the backup was stopped, and what it had copied was removed") //nolint:staticcheck // it is shown to people

// watchRoom stops restic when the repository's disk is nearly full. In between,
// a fast disk takes some 200 MB.
func (s *service) watchRoom(ctx context.Context, stop context.CancelCauseFunc) {
	room := s.room
	if room == nil {
		room = func() (uint64, error) { return freeSpace(insideRepository) }
	}
	for every := time.NewTicker(100 * time.Millisecond); ; {
		if free, err := room(); err == nil && free < leastFree {
			stop(errNoRoom)
			return
		}
		select {
		case <-ctx.Done():
			every.Stop()
			return
		case <-every.C:
		}
	}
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
	case errors.Is(o.ended, errNoRoom):
		return errNoRoom.Error()
	case o.ended != nil:
		why = "it was stopped"
	case o.killed:
		why = "restic was killed, probably because the server had no memory left"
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
		if len(names) < maxNamed {
			names = append(names, strconv.Quote(s.shown(m.Item)))
		}
	}
	if n == 0 {
		return ""
	}
	what := strings.Join(names, ", ")
	if n > len(names) {
		what = strings.TrimPrefix(fmt.Sprintf("%s and %d more", what, n-len(names)), " and ")
	}
	for _, dir := range []string{s.files, filepath.Join(s.containers, storageDir)} {
		why = strings.ReplaceAll(why, dir+"/", "")
	}
	if len(why) > 300 {
		why = strings.ToValidUTF8(why[:300], "") + "…"
	}
	return "Could not read " + what + ": " + why
}

// shown is a file's name for people: as it is in the project's home, or for
// the others such as volumes/shop_data/_data/x.
func (s *service) shown(name string) string {
	for _, dir := range []string{s.files, filepath.Join(s.containers, storageDir), filepath.Dir(s.files)} {
		if rel, ok := strings.CutPrefix(name, strings.TrimSuffix(dir, "/")+"/"); ok {
			return rel
		}
	}
	return name
}
