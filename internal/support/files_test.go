// SPDX-License-Identifier: AGPL-3.0-only

package support

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/png"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	supportv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/support/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	fileIsWaiting  = supportv1.TicketFileState_TICKET_FILE_STATE_WAITS
	fileIsClean    = supportv1.TicketFileState_TICKET_FILE_STATE_CLEAN
	fileIsUnseen   = supportv1.TicketFileState_TICKET_FILE_STATE_UNSEEN
	fileWasHarmful = supportv1.TicketFileState_TICKET_FILE_STATE_HARMFUL
	fileIsGone     = supportv1.TicketFileState_TICKET_FILE_STATE_GONE
)

// scanner knows one virus.
type scanner struct {
	there bool
	err   error
	looks int
}

func (s *scanner) There(context.Context, *db.Queries) (bool, error) { return s.there, nil }

func (s *scanner) Look(_ context.Context, _ *db.Queries, files [][]byte) ([]string, error) {
	s.looks++
	out := make([]string, len(files))
	for i, f := range files {
		if bytes.Contains(f, []byte("EICAR")) {
			out[i] = "Eicar-Test"
		}
	}
	return out, s.err
}

// adds adds a file in parts of a size.
func (h *harness) adds(w who, name string, content []byte, part int) (*supportv1.TicketFile, error) {
	h.t.Helper()
	req := &supportv1.AddTicketFileRequest{Name: name, Size: uint64(len(content))}
	for {
		n := min(part, len(content))
		req.Content, content = content[:n], content[n:]
		res, err := h.s.AddTicketFile(w.ctx, req)
		if err != nil || res.GetComplete() {
			return res.GetFile(), err
		}
		if len(content) == 0 {
			h.t.Fatalf("%s does not end", name)
		}
		req = &supportv1.AddTicketFileRequest{Id: res.GetFile().GetId()}
	}
}

func (h *harness) file(w who, name, content string) string {
	h.t.Helper()
	f, err := h.adds(w, name, []byte(content), aFilePart)
	h.ok(err)
	return f.GetId()
}

func (h *harness) opens(w who, id string, picture bool) (string, error) {
	h.t.Helper()
	res, err := h.s.ReadTicketFile(w.ctx, &supportv1.ReadTicketFileRequest{Id: id, Picture: picture})
	return string(res.GetContent()), err
}

func aPicture(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 30, 20))); err != nil {
		t.Fatal(err)
	}
	// What is behind the picture is not in the one that is drawn.
	return append(b.Bytes(), "a secret behind it"...)
}

// TestFiles: somebody adds files and sends them, and only those have them who read the ticket.
func TestFiles(t *testing.T) {
	h := newHarness(t)
	olga, max, eve, ben, ada := h.person("Olga", ""), h.person("Max", ""), h.person("Eve", ""), h.person("Ben", auth.RoleSupport), h.person("Ada", auth.RoleAuditor)
	tulips := h.customer("Tulips")
	h.joins(olga, tulips, auth.CustomerOwner)
	h.joins(max, tulips, auth.CustomerMember)

	log := strings.Repeat("a line\n", 1000)
	first, err := h.adds(max, `C:\logs\error.log`, []byte(log), 3000)
	h.ok(err)
	if first.GetName() != "error.log" || first.GetSize() != uint64(len(log)) || first.GetState() != fileIsUnseen || first.GetPicture() {
		t.Errorf("the first is %v", first)
	}
	second, err := h.adds(max, "screen.png", aPicture(t), aFilePart)
	h.ok(err)
	if !second.GetPicture() {
		t.Errorf("the second is %v", second)
	}
	if got, err := h.opens(max, first.GetId(), false); err != nil || got != log {
		t.Errorf("he does not have his own: %v", err)
	}
	_, err = h.opens(ben, first.GetId(), false)
	h.refuses("one that is not sent, for the staff", err, connect.CodeNotFound, "no such file")

	for name, c := range map[string]struct {
		content []byte
		size    uint64
		want    string
	}{
		"tool.exe":  {[]byte("x"), 1, "tool.exe is not taken: it is a program or a script. If it is about your site, put it into your project"},
		"bill.pdf":  {[]byte("MZ and more"), 11, "bill.pdf is not taken: it is a program or a script"},
		"large.txt": {nil, maxFile + 1, "larger than 10 MB"},
		"empty.txt": {nil, 0, "is empty"},
		"  ":        {[]byte("x"), 1, "has a name"},
		"parts.txt": {make([]byte, aFilePart+1), aFilePart + 1, "in parts of 2 MB"},
	} {
		_, err := h.s.AddTicketFile(max.ctx, &supportv1.AddTicketFileRequest{Name: name, Size: c.size, Content: c.content})
		h.refuses(name, err, connect.CodeInvalidArgument, c.want)
	}
	if n := h.number(`SELECT count(*) FROM ticket_files`); n != 2 {
		t.Errorf("%d files are kept", n)
	}
	part, err := h.s.AddTicketFile(max.ctx, &supportv1.AddTicketFileRequest{Name: "a.txt", Size: 5, Content: []byte("abc")})
	h.ok(err)
	for what, c := range map[string]struct {
		w  who
		in string
	}{"more than it said": {max, "def"}, "somebody else's": {eve, "de"}} {
		_, err = h.s.AddTicketFile(c.w.ctx, &supportv1.AddTicketFileRequest{Id: part.GetFile().GetId(), Content: []byte(c.in)})
		h.refuses(what, err, connect.CodeNotFound, "no such file")
	}

	ask := &supportv1.AskForHelpRequest{CustomerId: tulips.String(), Topic: trouble, Subject: "s", Text: "t", FileIds: []string{first.GetId(), second.GetId(), first.GetId()}}
	bad := []string{part.GetFile().GetId(), h.file(eve, "hers.txt", "x"), "x"}
	for _, id := range bad {
		ask.FileIds[2] = id
		_, err = h.s.AskForHelp(max.ctx, ask)
		h.refuses("half of one, hers, and none", err, connect.CodeFailedPrecondition, "add it again")
	}
	ask.FileIds[2] = first.GetId()
	id := h.asks(max, ask)
	files := h.mine(olga, id).GetMessages()[0].GetFiles()
	if len(files) != 2 || files[0].GetName() != "error.log" || !files[1].GetPicture() || len(h.reads(ben, id).GetMessages()[0].GetFiles()) != 2 {
		t.Errorf("the ticket has %v", files)
	}
	_, err = h.s.AnswerMyTicket(max.ctx, &supportv1.AnswerMyTicketRequest{Id: id, Text: "Again", FileIds: []string{first.GetId()}})
	h.refuses("one that is sent already", err, connect.CodeFailedPrecondition, "add it again")
	for _, w := range []who{olga, max, ben} {
		if got, err := h.opens(w, first.GetId(), false); err != nil || got != log {
			t.Errorf("%s does not have it: %v", h.names[w.id], err)
		}
	}
	for _, w := range []who{eve, ada} {
		_, err := h.opens(w, first.GetId(), false)
		h.refuses(h.names[w.id]+" has it", err, connect.CodeNotFound, "no such file")
	}
	drawn, err := h.opens(olga, second.GetId(), true)
	if _, _, derr := image.Decode(strings.NewReader(drawn)); err != nil || derr != nil || strings.Contains(drawn, "secret") {
		t.Errorf("the picture: %v, %v", err, derr)
	}
	_, err = h.opens(olga, first.GetId(), true)
	h.refuses("a log as a picture", err, connect.CodeNotFound, "no such file")
	_, err = h.s.RemoveTicketFile(max.ctx, &supportv1.RemoveTicketFileRequest{Id: first.GetId()})
	h.ok(err)
	if _, err := h.opens(ben, first.GetId(), false); err != nil {
		t.Error("he has taken back what he had sent")
	}
	// What the staff only note, and what nobody is sure of, others do not have either.
	h.exec(`UPDATE ticket_messages SET hidden = true`)
	_, err = h.opens(olga, first.GetId(), false)
	h.refuses("a file of a hidden message", err, connect.CodeNotFound, "no such file")

	// Of what is not sent, as much stays as one message can have.
	var last []string
	for range maxFiles + 2 {
		last = append(last, h.file(olga, "a.txt", "x"))
	}
	if n := h.number(`SELECT count(*) FROM ticket_files WHERE user_id = $1`, olga.id); n != maxFiles {
		t.Errorf("%d are kept", n)
	}
	if _, err := h.opens(olga, last[1], false); err == nil {
		t.Error("the oldest stays")
	}
	_, err = h.s.RemoveTicketFile(olga.ctx, &supportv1.RemoveTicketFileRequest{Id: last[5]})
	h.ok(err)
	h.now = h.now.Add(25 * time.Hour)
	h.ok(h.s.clear(t.Context()))
	if n := h.number(`SELECT count(*) FROM ticket_files WHERE message_id IS NULL`); n != 0 {
		t.Errorf("%d are there after a day", n)
	}

	// Half a year after a ticket was closed, its files are gone, and their names are not.
	h.exec(`UPDATE ticket_messages SET hidden = false`)
	h.answers(ben, id, "Done", true)
	h.now = h.now.AddDate(0, filesFor, -1)
	h.ok(h.s.clear(t.Context()))
	if _, err := h.opens(ben, first.GetId(), false); err != nil {
		t.Errorf("a day before: %v", err)
	}
	h.now = h.now.AddDate(0, 0, 2)
	h.ok(h.s.clear(t.Context()))
	if f := h.reads(ben, id).GetMessages()[0].GetFiles(); f[0].GetState() != fileIsGone || f[1].GetPicture() || f[0].GetName() != "error.log" || h.number(`SELECT sum(octet_length(content)) FROM ticket_files`) != 0 {
		t.Errorf("after half a year: %v", f)
	}
	_, err = h.opens(ben, first.GetId(), false)
	h.refuses("one that is gone", err, connect.CodeFailedPrecondition, "half a year")
}

func (h *harness) number(sql string, args ...any) (n int) {
	h.t.Helper()
	h.ok(h.st.Pool().QueryRow(h.t.Context(), sql, args...).Scan(&n))
	return n
}

// TestScanner: nobody has a file before the scanner has looked, and a harmful one is deleted.
func TestScanner(t *testing.T) {
	h := newHarness(t)
	h.scanner.there = true
	olga, ben := h.person("Olga", ""), h.person("Ben", auth.RoleSupport)
	tulips := h.customer("Tulips")
	h.joins(olga, tulips, auth.CustomerOwner)
	good, bad := h.file(olga, "good.txt", "good"), h.file(olga, "bad.txt", "an EICAR")
	id := h.asks(olga, &supportv1.AskForHelpRequest{CustomerId: tulips.String(), Topic: trouble, Subject: "s", Text: "t", FileIds: []string{good, bad}})
	states := func(message int) (out []supportv1.TicketFileState) {
		for _, f := range h.reads(ben, id).GetMessages()[message].GetFiles() {
			out = append(out, f.GetState())
		}
		return out
	}
	is := func(what string, message int, want ...supportv1.TicketFileState) {
		t.Helper()
		if got := states(message); !slices.Equal(got, want) {
			t.Errorf("%s: %v", what, got)
		}
	}
	is("at first", 0, fileIsWaiting, fileIsWaiting)
	_, err := h.opens(ben, good, false)
	h.refuses("one that waits", err, connect.CodeFailedPrecondition, "looks at this file")
	h.scanner.err = errors.New("no memory left")
	if err := h.s.scanFiles(t.Context()); err == nil {
		t.Error("nobody hears that the scanner fails")
	}
	is("the scanner fails", 0, fileIsWaiting, fileIsWaiting)
	h.scanner.err = nil
	h.ok(h.s.scanFiles(t.Context()))
	is("then", 0, fileIsClean, fileWasHarmful)
	if f := h.mine(olga, id).GetMessages()[0].GetFiles()[1]; f.GetVirus() != "Eicar-Test" {
		t.Errorf("she sees %v", f)
	}
	_, err = h.opens(ben, bad, false)
	h.refuses("the harmful one", err, connect.CodeFailedPrecondition, "was harmful")
	if n := h.number(`SELECT count(*) FROM ticket_files WHERE content LIKE '%EICAR%'`); n != 0 {
		t.Error("it is there still")
	}

	// An answer with files leaves once the scanner has looked, without what is harmful.
	h.emails()
	answer := func(files ...string) {
		all := h.reads(ben, id).GetMessages()
		_, err := h.s.AnswerTicket(ben.ctx, &supportv1.AnswerTicketRequest{Id: id, Text: "Here", SeenId: all[len(all)-1].GetId(), FileIds: files})
		h.ok(err)
	}
	answer(h.file(ben, "how.pdf", "%PDF"), h.file(ben, "oh.txt", "EICAR"))
	if len(h.emails()) != 0 || len(h.events) != 1 {
		t.Error("the answer leaves before the scanner has looked")
	}
	looks := h.scanner.looks
	h.ok(h.s.scanFiles(t.Context()))
	if h.scanner.looks != looks+1 {
		t.Error("it does not look at both together")
	}
	if e := h.emails(); len(e) != 1 || len(e[0].Files) != 1 || e[0].Files[0].Name != "how.pdf" || string(e[0].Files[0].Data) != "%PDF" || e[0].Files[0].Type != "application/octet-stream" {
		t.Errorf("she gets %+v", e)
	}

	// If it does not answer for an hour, the page says that nobody has looked.
	h.scanner.err = errors.New("no server looks")
	answer(h.file(ben, "late.txt", "x"))
	h.now = h.now.Add(59 * time.Minute)
	_ = h.s.scanFiles(t.Context())
	is("after 59 minutes", 2, fileIsWaiting)
	h.now = h.now.Add(2 * time.Minute)
	_ = h.s.scanFiles(t.Context())
	is("after an hour", 2, fileIsUnseen)
	if set, err := h.s.ReadDeskSettings(ben.ctx, nil); err != nil || !set.GetScanner() || set.GetBytes() != uint64(len("good%PDFx")) {
		t.Errorf("the settings say %v, %v", set, err)
	}
}

// TestLargeFiles: what is too large for an email is in the panel, and nobody without one gets less than all.
func TestLargeFiles(t *testing.T) {
	h := newHarness(t)
	olga, ben := h.person("Olga", ""), h.person("Ben", auth.RoleSupport)
	tulips := h.customer("Tulips")
	h.joins(olga, tulips, auth.CustomerOwner)
	id := h.asks(olga, &supportv1.AskForHelpRequest{CustomerId: tulips.String(), Topic: trouble, Subject: "s", Text: "t"})
	large := func() []string {
		h.now = h.now.Add(time.Hour) // so that it is not too often
		var out []string
		for range 2 {
			f, err := h.adds(ben, "a.txt", bytes.Repeat([]byte("x"), 8<<20), aFilePart)
			h.ok(err)
			out = append(out, f.GetId())
		}
		return out
	}
	answer := func(files []string) error {
		all := h.reads(ben, id).GetMessages()
		_, err := h.s.AnswerTicket(ben.ctx, &supportv1.AnswerTicketRequest{Id: id, Text: "Here", SeenId: all[len(all)-1].GetId(), FileIds: files})
		return err
	}
	h.ok(answer(large()))
	if e := h.emails(); len(e) != 1 || len(e[0].Files) != 0 || !strings.Contains(e[0].Text, "too large for an email. You find them in your panel") {
		t.Errorf("she gets %d files, %q", len(e[0].Files), e[0].Text)
	}
	_, err := h.s.AddTicketWriter(ben.ctx, &supportv1.AddTicketWriterRequest{Id: id, Address: "x@evil.example"})
	h.ok(err)
	h.refuses("large ones to somebody without a panel", answer(large()), connect.CodeInvalidArgument, "x@evil.example has no panel")
	h.ok(answer([]string{h.file(ben, "small.txt", "x")}))
	if e := h.emails(); len(e) != 2 || len(e[0].Files) != 1 || len(e[1].Files) != 1 {
		t.Errorf("they get %+v", e)
	}
}

// TestFilesByEmail: what comes with an email is looked at like all else, and the ticket says what is missing.
func TestFilesByEmail(t *testing.T) {
	p := newPost(t)
	p.connect()
	var packed bytes.Buffer
	z := zip.NewWriter(&packed)
	w, err := z.Create("x/run.js")
	p.ok(err)
	_, err = w.Write([]byte("alert(1)"))
	p.ok(errors.Join(err, z.Close()))
	mail := "MIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=b\r\n"
	body := "--b\nContent-Type: text/plain\n\nSee there\n"
	add := func(name string, content []byte) {
		body += "--b\nContent-Type: application/octet-stream\nContent-Disposition: attachment; filename=\"" + name + "\"\nContent-Transfer-Encoding: base64\n\n" + base64.StdEncoding.EncodeToString(content) + "\n"
	}
	add("screen.png", aPicture(t))
	add("tool.exe", []byte("x"))
	add("all.zip", packed.Bytes())
	add("large.txt", make([]byte, maxFile+1))
	add("notes.txt", []byte("words"))
	p.writes(letter{from: "anna@example.org", subject: "Files", header: mail, text: body + "--b--"})
	p.visit()
	id, _ := p.last()
	m := p.reads(p.ada, id).GetMessages()[0]
	if m.GetText() != "See there" || len(m.GetFiles()) != 3 || m.GetFiles()[0].GetState() != fileIsWaiting || !slices.Equal(m.GetLeftOut(), []string{"tool.exe (a program or a script)", "large.txt (larger than 10 MB)"}) {
		t.Errorf("at first it has %v", m)
	}
	_, err = p.opens(p.ada, m.GetFiles()[0].GetId(), false)
	p.refuses("one that nobody has looked at", err, connect.CodeFailedPrecondition, "looks at this file")
	p.ok(p.s.scanFiles(t.Context()))
	m = p.reads(p.ada, id).GetMessages()[0]
	if f := m.GetFiles(); len(f) != 2 || !f[0].GetPicture() || f[0].GetState() != fileIsUnseen || f[1].GetName() != "notes.txt" || len(m.GetLeftOut()) != 3 || m.GetLeftOut()[2] != "all.zip (a program or a script)" {
		t.Errorf("then it has %v", m)
	}
	if got, err := p.opens(p.ada, m.GetFiles()[1].GetId(), false); err != nil || got != "words" {
		t.Errorf("the words are %q, %v", got, err)
	}

	body = "--b\nContent-Type: text/plain\n\nMany\n"
	for range maxFiles + 1 {
		add("a.txt", []byte("x"))
	}
	p.writes(letter{from: "b@evil.example", subject: "Many", header: mail, text: body + "--b--"})
	p.visit()
	id, _ = p.last()
	if m = p.reads(p.ada, id).GetMessages()[0]; len(m.GetFiles()) != maxFiles || !slices.Equal(m.GetLeftOut(), []string{"a.txt (more than ten files)"}) {
		t.Errorf("of many it has %d files, and %v", len(m.GetFiles()), m.GetLeftOut())
	}
}

// TestSecret: something secret is sealed, somebody can say who read it, and it goes when the ticket is closed.
func TestSecret(t *testing.T) {
	h := newHarness(t)
	olga, ben := h.person("Olga", ""), h.person("Ben", auth.RoleSupport)
	tulips := h.customer("Tulips")
	h.joins(olga, tulips, auth.CustomerOwner)
	const secret = " pass word\t"
	ask := func() string {
		return h.asks(olga, &supportv1.AskForHelpRequest{CustomerId: tulips.String(), Topic: trouble, Subject: "s", Text: "t", Secret: secret})
	}
	read := func(id string, message int) (string, error) {
		res, err := h.s.ReadTicketSecret(ben.ctx, &supportv1.ReadTicketSecretRequest{MessageId: h.reads(ben, id).GetMessages()[message].GetId()})
		return res.GetSecret(), err
	}
	id := ask()
	if m := h.mine(olga, id).GetMessages()[0]; !m.GetHadSecret() || !m.GetSecretThere() || strings.Contains(m.String(), "pass word") {
		t.Errorf("she sees %v", m)
	}
	if m := h.reads(ben, id).GetMessages()[0]; !m.GetHadSecret() || !m.GetSecretThere() || strings.Contains(m.String(), "pass word") || strings.Contains(strings.Join(h.told, ""), "pass word") {
		t.Errorf("he sees %v, and reads %v", m, h.told)
	}
	if n := h.number(`SELECT count(*) FROM ticket_messages WHERE position('pass word'::bytea IN secret_sealed) > 0`); n != 0 {
		t.Error("it is not sealed")
	}
	if got, err := read(id, 0); err != nil || got != secret {
		t.Errorf("he reads %q, %v", got, err)
	}
	if n := h.number(`SELECT count(*) FROM audit_events WHERE action = 'support.secret_read' AND actor_user_id = $1 AND details::text NOT LIKE '%pass%'`, ben.id); n != 1 {
		t.Errorf("%d entries in the log", n)
	}
	_, err := h.s.AnswerMyTicket(olga.ctx, &supportv1.AnswerMyTicketRequest{Id: id, Text: "And this", Secret: "another"})
	h.ok(err)
	if got, _ := read(id, 1); got != "another" {
		t.Errorf("the second is %q", got)
	}

	gone := func(what, id string) {
		t.Helper()
		_, err := read(id, 0)
		h.refuses(what, err, connect.CodeNotFound, "erased when a ticket is closed")
		if m := h.reads(ben, id).GetMessages()[0]; !m.GetHadSecret() || m.GetSecretThere() {
			t.Errorf("%s: %v", what, m)
		}
	}
	h.answers(ben, id, "Done", true)
	gone("closed with an answer", id)
	id = ask()
	_, err = h.s.CloseMyTicket(olga.ctx, &supportv1.CloseMyTicketRequest{Id: id})
	h.ok(err)
	gone("closed by her", id)
	id = ask()
	h.answers(ben, id, "Look", false)
	if _, err := read(id, 0); err != nil {
		t.Errorf("after an answer: %v", err)
	}
	h.now = h.now.Add(silentFor + time.Hour)
	h.ok(h.s.clear(t.Context()))
	gone("closed by itself", id)
	if n := h.number(`SELECT count(*) FROM ticket_messages WHERE secret_sealed IS NOT NULL`); n != 0 {
		t.Errorf("%d are there still", n)
	}
	_, err = h.s.AskForHelp(olga.ctx, &supportv1.AskForHelpRequest{CustomerId: tulips.String(), Topic: trouble, Subject: "s", Text: "t", Secret: strings.Repeat("x", maxSecret+1)})
	h.refuses("a very long one", err, connect.CodeInvalidArgument, "secret")
}
