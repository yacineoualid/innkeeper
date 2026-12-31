// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path"
	"sync"
	"time"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/ownfiles"
)

const (
	// maxOwnFiles is how many projects' files a server looks through at once, downloads of folders included.
	maxOwnFiles = 6
	// ownFilesLimit is how long a look may take, with the start of the helper.
	ownFilesLimit = 28 * time.Second
	// maxOwnFilesAnswer is how much is read of what the helper says, and maxPackLine of its line about a folder.
	maxOwnFilesAnswer = 2 << 20
	maxPackLine       = 4 << 10
)

// ownFiles looks through a project's files (ADR-0082). They are a customer's, so the agent does not do it
// itself: it runs itself anew as the project, in its cage, as it does to unpack.
type ownFiles struct {
	// run runs the helper as an account, and returns once it has ended. Tests replace it.
	run   func(ctx context.Context, uid uint32, args []string, in io.Reader, out io.Writer) error
	log   *slog.Logger
	slots chan struct{}
}

func newOwnFiles(sd Systemd, log *slog.Logger) *ownFiles {
	return &ownFiles{
		run: func(ctx context.Context, uid uint32, args []string, in io.Reader, out io.Writer) error {
			//nolint:contextcheck // it is stopped when ctx ends
			sh := inCage(sd, uid, "innkeeper-look-"+randomHex(6), "TERM=dumb", append([]string{"--", selfPath, ownfiles.Verb}, args...)...)
			return runUnpack(ctx, sh, in, out)
		},
		log: log, slots: make(chan struct{}, maxOwnFiles),
	}
}

// take has a look wait for no other: whoever asks tries again.
func (o *ownFiles) take() (free func(), ok bool) {
	select {
	case o.slots <- struct{}{}:
		return sync.OnceFunc(func() { <-o.slots }), true
	default:
		return nil, false
	}
}

func ownFilesBusy() *agentv1.AgentResponse {
	return refusal(agentv1.AgentError_CODE_BUSY, "this server looks through as many projects' files as it can; try again in a moment")
}

// ask runs the helper and reads its one answer.
func (o *ownFiles) ask(ctx context.Context, uid uint32, args []string, in io.Reader, answer any) error {
	ctx, cancel := context.WithTimeout(ctx, ownFilesLimit)
	defer cancel()
	var out capped
	out.left = maxOwnFilesAnswer
	if err := o.run(ctx, uid, args, in, &out); err != nil {
		return err
	}
	if out.left < 0 {
		return errors.New("the answer is too long")
	}
	return json.Unmarshal(out.Bytes(), answer)
}

// capped keeps what is written to it, up to a size.
type capped struct {
	bytes.Buffer
	left int
}

func (c *capped) Write(p []byte) (int, error) {
	if c.left -= len(p); c.left < 0 {
		return 0, errors.New("the answer is too long")
	}
	return c.Buffer.Write(p)
}

// find answers which files below a folder have a name with some words in it.
func (o *ownFiles) find(ctx context.Context, uid uint32, q *agentv1.FindFiles) *agentv1.AgentResponse {
	if n := q.GetName(); n == "" || len(n) > 400 || !utf8.ValidString(n) {
		return refusal(agentv1.AgentError_CODE_INVALID, "say what to look for")
	}
	free, ok := o.take()
	if !ok {
		return ownFilesBusy()
	}
	defer free()
	var got ownfiles.Finds
	if err := o.ask(ctx, uid, []string{"find", "-dir", q.GetPath(), "-name", q.GetName()}, nil, &got); err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, "the project's files could not be looked through: "+oneLine(err))
	}
	out := &agentv1.FileResponse{Truncated: got.More}
	// It runs as the project, whose programs may say anything.
	size := 0
	for _, f := range got.Files[:min(len(got.Files), ownfiles.MaxFound)] {
		if !utf8.ValidString(f.Path) || len(f.Path) > 4096 || path.IsAbs(f.Path) || path.Clean(f.Path) != f.Path || f.Path == ".." || len(f.Path) > 2 && f.Path[:3] == "../" {
			continue
		}
		e := &agentv1.FileEntry{
			Name: f.Path, Type: bounded(f.Type, 20), Size: uint64(max(0, f.Size)), Mode: f.Mode & 0o777, Modified: timestamppb.New(f.Modified), //nolint:gosec // not negative
		}
		if size += proto.Size(e) + 8; size > maxListAnswer {
			out.Truncated = true
			break
		}
		out.Found = append(out.Found, e)
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_File{File: out}}
}

// pack answers with what is in a folder, and sends it as a ZIP file.
func (o *ownFiles) pack(ctx context.Context, req *agentv1.AgentRequest, acct string, uid uint32, dir string) *agentv1.AgentResponse { //nolint:contextcheck // the packing lasts as long as the stream
	free, ok := o.take()
	if !ok {
		return ownFilesBusy()
	}
	opener, ok := tunnelsFrom(ctx)
	if !ok {
		free()
		return refusal(agentv1.AgentError_CODE_FAILED, "the agent cannot open a tunnel")
	}
	// It lasts as long as the stream, not the request.
	work, stop := context.WithCancel(opener.base)
	r, w := io.Pipe()
	ended := make(chan error, 1)
	go func() {
		err := o.run(work, uid, []string{"pack", "-dir", dir}, nil, w)
		ended <- err
		_ = w.CloseWithError(err) // the end of the file, without one
	}()
	giveUp := func(resp *agentv1.AgentResponse) *agentv1.AgentResponse {
		stop()
		_ = r.Close()
		free()
		return resp
	}
	// Whoever asked waits no longer than this for its first line.
	late := context.AfterFunc(ctx, stop)
	from := bufio.NewReaderSize(r, maxPackLine)
	line, err := from.ReadSlice('\n')
	if !late() && err == nil {
		err = ctx.Err()
	}
	var p ownfiles.Packing
	if err == nil {
		err = json.Unmarshal(line, &p)
	}
	if err != nil {
		select {
		case e := <-ended:
			if e != nil {
				err = e
			}
		case <-time.After(time.Second):
		}
		return giveUp(refusal(agentv1.AgentError_CODE_FAILED, "the folder could not be packed: "+oneLine(err)))
	}
	if p.Problem != "" {
		return giveUp(refusal(agentv1.AgentError_CODE_INVALID, bounded(p.Problem, 300)))
	}
	tun, err := openTunnel(ctx, req)
	if err != nil {
		return giveUp(refusal(agentv1.AgentError_CODE_FAILED, oneLine(err)))
	}
	go func() {
		over := drainTunnel(tun)
		go func() {
			select {
			case <-over: // nobody takes it any longer
				stop()
			case <-work.Done():
			}
		}()
		_, err := io.CopyBuffer(tunnelWriter{tun}, struct{ io.Reader }{from}, make([]byte, terminalChunk))
		_ = r.Close()
		end := &agentv1.TunnelEnd{}
		if err = errors.Join(err, <-ended); err != nil {
			end = &agentv1.TunnelEnd{ExitCode: 1, Reason: oneLine(err)}
			if work.Err() == nil {
				o.log.Warn("the download of a folder broke off", "account", acct, "error", err)
			}
		}
		stop()
		free()
		endTunnel(tun, end, over, tunnelLinger)
	}()
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_File{File: &agentv1.FileResponse{
		Entry: &agentv1.FileEntry{Name: path.Base(dir), Type: "directory", Size: uint64(max(0, p.Bytes))}, //nolint:gosec // not negative
	}}}
}

// uses answers which of a project's sites have which of its databases in their settings.
func (o *ownFiles) uses(ctx context.Context, objects func(kind string) []*agentv1.DesiredObject, q *agentv1.FindDatabaseUsesRequest) *agentv1.AgentResponse {
	acct, uid := q.GetAccount(), q.GetUid()
	if account.CheckName(acct) != nil || account.CheckUID(uid) != nil || len(q.GetDatabases()) > 500 {
		return refusal(agentv1.AgentError_CODE_INVALID, "the project is not valid")
	}
	for _, d := range q.GetDatabases() {
		if err := database.CheckFullName(acct, d); err != nil {
			return refusal(agentv1.AgentError_CODE_INVALID, err.Error())
		}
	}
	ask := ownfiles.Question{Databases: q.GetDatabases()}
	if objects != nil {
		for _, x := range objects(site.Kind) {
			spec, bad := siteOf(x)
			if bad != nil || x.GetDeleted() || spec.GetAccount() != acct || spec.GetUid() != uid || spec.GetKind() == site.KindApp {
				continue
			}
			// Its settings can lie beside what visitors see.
			root := spec.GetDocumentRoot()
			if root == site.DocumentRoot(acct, spec.GetName(), "") {
				root = path.Dir(root)
			}
			ask.Sites = append(ask.Sites, ownfiles.Site{Name: spec.GetName(), Root: root})
		}
	}
	out := &agentv1.FindDatabaseUsesResponse{}
	done := &agentv1.AgentResponse{Result: &agentv1.AgentResponse_FindDatabaseUses{FindDatabaseUses: out}}
	if len(ask.Sites) == 0 || len(ask.Databases) == 0 {
		return done
	}
	free, ok := o.take()
	if !ok {
		return ownFilesBusy()
	}
	defer free()
	in, err := json.Marshal(ask)
	if err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
	}
	var uses []ownfiles.Use
	if err := o.ask(ctx, uid, []string{"uses"}, bytes.NewReader(in), &uses); err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, "the project's settings could not be read: "+oneLine(err))
	}
	// It can only say what was asked: whatever else it says is left out.
	known := map[string]bool{}
	for _, s := range ask.Sites {
		known["site "+s.Name] = true
	}
	for _, d := range ask.Databases {
		known["database "+d] = true
	}
	said := map[string]bool{}
	for _, u := range uses {
		if key := fmt.Sprintf("%s %s", u.Site, u.Database); known["site "+u.Site] && known["database "+u.Database] && !said[key] {
			said[key] = true
			out.Uses = append(out.Uses, &agentv1.DatabaseUse{Site: u.Site, Database: u.Database})
		}
	}
	return done
}
