// SPDX-License-Identifier: AGPL-3.0-only

package answers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	answersv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/answers/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/bucket"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/statuspage"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// The status page is in a bucket at another provider, too (ADR-0055, decisions 16 to 20): the page and
// its feed when something changes, and each minute the file that says that somebody is there. Everybody
// may read that bucket. Innkeeper does not make it so, as each provider has another way for that, and some
// have none for a single file. It reads the page as a stranger does, and says what is wrong.

const (
	// EventStatusMoved says that the address of the status page is another one.
	EventStatusMoved = "status.moved"

	// writeEvery is how often the page there hears that somebody is there. The page waits four minutes.
	writeEvery = time.Minute
	// aboutThen is how much too early that may be: somebody looks every 20 seconds, and never at the
	// very second.
	aboutThen = 5 * time.Second
	// wholeEvery is how often all of it is written, though nothing has changed: somebody could have
	// deleted or changed it there.
	wholeEvery = time.Hour
	// leftOutAfter is how long something is wrong there before links lead to the page on the server, and
	// the staff hear of it.
	leftOutAfter = time.Hour
	// oldCopy is how old what strangers read there may be.
	oldCopy = 2 * time.Minute
	// placeTime is how long one request may take, and maxRead is how much is read of an answer.
	placeTime, maxRead = 10 * time.Second, 4 << 20

	maxPlaceField = 512
	// ofBackups is the folder in which backups are in a bucket (package backup).
	ofBackups = "innkeeper/"
	// ourPage is in each status page of ours.
	ourPage = `<main data-version="`
)

var (
	errNoPlace    = connect.NewError(connect.CodeNotFound, "no bucket is connected")
	errNotShown   = connect.NewError(connect.CodeFailedPrecondition, "there is no status page yet: show one first")
	errOtherPlace = connect.NewError(connect.CodeFailedPrecondition, "another bucket is connected. Disconnect it first")
)

func statusPlaceAAD(id uuid.UUID) []byte {
	return []byte("innkeeper/answers/status-place/" + id.String())
}

// ownStatusURL is where the page is on the panel's address.
func ownStatusURL(publicURL string) string { return publicURL + statusPath }

// StatusURL is where visitors find the status page, or empty if there is none. If a bucket is connected and
// right, it is the page there, as that one is there when the server is not. That has the name of the first
// brand: another one has its own page alone.
func StatusURL(ctx context.Context, q *db.Queries, publicURL string) (string, error) {
	set, err := q.GetStatusSettings(ctx)
	if err != nil || !set.Shown {
		return "", err
	}
	if !brands.Here(ctx).IsFirst() {
		return ownStatusURL(brands.Address(ctx, publicURL)), nil
	}
	p, err := q.GetStatusPlace(ctx)
	if store.IsNotFound(err) || err == nil && p.LeftOut {
		return ownStatusURL(publicURL), nil
	}
	return p.Address + statuspage.IndexFile, err
}

func placeMessage(p db.StatusPlace) *answersv1.StatusPlace {
	return &answersv1.StatusPlace{
		Endpoint: p.Endpoint, Region: p.Region, Bucket: p.Bucket, AccessKeyId: p.AccessKeyID, Address: p.Address, ConnectedAt: timestamppb.New(p.ConnectedAt),
		RightAt: timestamppb.New(p.RightAt), Problem: p.Problem, ProblemSince: stamp(p.ProblemSince), LeftOut: p.LeftOut,
	}
}

// statusFiles are what is written there.
type statusFiles struct {
	html, feed []byte
	version    string
	// policy is what a browser may do on the page.
	policy string
}

func (s *Service) filesOf(ctx context.Context, q *db.Queries, k knownStatus, address string, now time.Time) (f statusFiles, err error) {
	p, err := s.statusPage(ctx, q, k)
	if err != nil {
		return f, err
	}
	if f.html, f.version, err = p.HTML(now); err != nil {
		return f, err
	}
	f.policy = p.Policy()
	f.feed, err = p.Feed(address+statuspage.IndexFile, now)
	return f, err
}

// write puts the files there. The one that says which page is right comes last, so that an open page finds
// the new one once it hears of it.
func (f statusFiles) write(ctx context.Context, c *bucket.Client, now time.Time, whole bool) error {
	type file struct {
		name        string
		body        []byte
		what, cache string
	}
	files := []file{{statuspage.StateFile, statuspage.StateJSON(f.version, now), "application/json", "no-store"}}
	if whole {
		files = []file{
			{statuspage.IndexFile, f.html, "text/html; charset=utf-8", "no-cache"},
			{statuspage.FeedFile, f.feed, "application/atom+xml; charset=utf-8", "no-cache"},
			files[0],
		}
	}
	for _, v := range files {
		if err := c.Put(ctx, v.name, v.body, v.what, v.cache); err != nil {
			return fmt.Errorf("the page cannot be written there: %w", noAnswer(err))
		}
	}
	return nil
}

// noAnswer says in plain words that nobody answered in time.
func noAnswer(err error) error {
	var late net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &late) && late.Timeout() {
		return errors.New("nobody answers there")
	}
	return err
}

// asStranger reads a file as somebody without a key does. The error is for people.
func (s *Service) asStranger(ctx context.Context, address, name string) (body []byte, contentType string, err error) {
	at := address + name
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, at, nil)
	if err != nil {
		return nil, "", fmt.Errorf("%s is no address", at)
	}
	req.Header.Set("User-Agent", "Innkeeper")
	res, err := s.cfg.HTTP.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, "", fmt.Errorf("%s cannot be reached: %w", at, noAnswer(err))
	}
	defer func() { _ = res.Body.Close() }()
	switch {
	case res.StatusCode == http.StatusOK:
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return nil, "", fmt.Errorf("strangers may not read %s. Let everybody read the bucket: that is a setting on your provider's page", at)
	case res.StatusCode == http.StatusNotFound:
		return nil, "", fmt.Errorf("nothing is at %s. Is this the address at which visitors find this bucket?", at)
	case res.StatusCode/100 == 3 && res.Header.Get("Location") != "":
		return nil, "", fmt.Errorf("%s leads on to %s. Enter the address to which it leads", at, cutTo(res.Header.Get("Location"), 200))
	default:
		return nil, "", fmt.Errorf("%s answers with the error %d", at, res.StatusCode)
	}
	body, err = io.ReadAll(io.LimitReader(res.Body, maxRead))
	if err != nil {
		return nil, "", fmt.Errorf("%s cannot be read: %w", at, noAnswer(err))
	}
	return body, res.Header.Get("Content-Type"), nil
}

func cutTo(text string, most int) string {
	if text = strings.ToValidUTF8(text, "?"); len(text) > most {
		text = strings.ToValidUTF8(text[:most], "") + "…"
	}
	return text
}

// readBack says whether strangers find there what was written. The error is for people.
func (s *Service) readBack(ctx context.Context, f statusFiles, address string, now time.Time, whole bool) error {
	const old = "visitors get an old copy of %s: something before the bucket keeps it. Turn that off for this address"
	raw, _, err := s.asStranger(ctx, address, statuspage.StateFile)
	if err != nil {
		return err
	}
	var state struct {
		At   time.Time `json:"at"`
		Page string    `json:"page"`
	}
	if json.Unmarshal(raw, &state) != nil || state.Page == "" {
		return fmt.Errorf("something else is at %s. Is this the address at which visitors find this bucket?", address+statuspage.StateFile)
	}
	if now.Sub(state.At) > oldCopy {
		return fmt.Errorf(old, address+statuspage.StateFile)
	}
	if !whole {
		return nil
	}
	html, contentType, err := s.asStranger(ctx, address, statuspage.IndexFile)
	switch {
	case err != nil:
		return err
	case !strings.Contains(string(html), ourPage):
		return fmt.Errorf("something else is at %s. Is this the address at which visitors find this bucket?", address+statuspage.IndexFile)
	case !strings.Contains(string(html), ourPage+f.version+`"`):
		return fmt.Errorf(old, address+statuspage.IndexFile)
	case !strings.HasPrefix(contentType, "text/html"):
		return fmt.Errorf("browsers would not show the page: the storage says that it is %q, and not text/html", cutTo(contentType, 100))
	}
	return nil
}

func (s *Service) bucketOf(b bucket.Bucket) *bucket.Client {
	return &bucket.Client{Bucket: b, HTTP: s.cfg.HTTP, Now: s.cfg.Now, Agent: "Innkeeper"}
}

func (s *Service) clientOf(p db.StatusPlace) (*bucket.Client, error) {
	key, err := s.cfg.Keyring.Open(p.SecretSealed, statusPlaceAAD(p.ID))
	if err != nil {
		return nil, fmt.Errorf("open the key of the bucket with the status page: %w", err)
	}
	return s.bucketOf(bucket.Bucket{Endpoint: p.Endpoint, Region: p.Region, Name: p.Bucket, KeyID: p.AccessKeyID, Key: string(key)}), nil
}

// takeAway deletes the files there, and returns those that are left.
func takeAway(ctx context.Context, c *bucket.Client) (left []string, err error) {
	for _, name := range []string{statuspage.StateFile, statuspage.FeedFile, statuspage.IndexFile} {
		if e := c.Delete(ctx, name); e != nil {
			left, err = append(left, name), fmt.Errorf("the page cannot be deleted there: %w", noAnswer(e))
		}
	}
	return left, err
}

// placePage brings the page in the bucket up to date, if it is time for that or asked for.
func (s *Service) placePage(ctx context.Context, asked bool) error {
	s.placing.Lock()
	defer s.placing.Unlock()
	q, now := s.store.Queries(), s.cfg.Now()
	p, err := q.GetStatusPlace(ctx)
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	k, err := readStatus(ctx, q, now)
	if err != nil {
		return err
	}
	var f statusFiles
	if k.settings.Shown {
		if f, err = s.filesOf(ctx, q, k, p.Address, now); err != nil {
			return err
		}
	}
	// What has changed goes there at once. All else, and what did not work, has a minute.
	changed := f.version != p.Version && p.Problem == ""
	if !asked && !changed && (f.version+p.Version == "" || now.Sub(s.placedAt) < writeEvery-aboutThen) {
		return nil
	}
	s.placedAt = now
	c, err := s.clientOf(p)
	if err != nil {
		return err
	}
	var wrong error
	pageAt := p.PageAt
	if k.settings.Shown {
		whole := f.version != p.Version || now.Sub(p.PageAt) >= wholeEvery
		if wrong = f.write(ctx, c, now, whole); wrong == nil {
			wrong = s.readBack(ctx, f, p.Address, now, whole)
		}
		if whole {
			pageAt = now
		}
	} else {
		_, wrong = takeAway(ctx, c)
	}
	if ctx.Err() != nil {
		return nil //nolint:nilerr // the control plane stops, and nothing is wrong there
	}
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if wrong == nil {
			again, err := q.StatusPlaceIsRight(ctx, db.StatusPlaceIsRightParams{ID: p.ID, Version: f.version, PageAt: pageAt, Now: now})
			if store.IsNotFound(err) {
				return nil // it was disconnected, or has another key
			}
			if err != nil || !again {
				return err
			}
			return s.cfg.Publish(ctx, tx, jobs.Event{Type: EventStatusMoved})
		}
		version := f.version
		if version == "" {
			version = p.Version // it has to go yet
		}
		at, err := q.StatusPlaceIsWrong(ctx, db.StatusPlaceIsWrongParams{ID: p.ID, Problem: cutTo(wrong.Error(), maxPlaceField), Version: version, Now: now})
		if store.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if p.Problem == "" {
			s.log.WarnContext(ctx, "the status page in the bucket is not right", "bucket", p.Bucket, "problem", wrong)
		}
		if at.LeftOut || now.Sub(*at.ProblemSince) < leftOutAfter {
			return nil
		}
		return s.leaveOut(ctx, tx, q, p, *at.ProblemSince, wrong)
	})
}

// leaveOut has links lead to the page on the server, and tells the staff.
func (s *Service) leaveOut(ctx context.Context, tx pgx.Tx, q *db.Queries, p db.StatusPlace, since time.Time, wrong error) error {
	if err := q.LeaveStatusPlaceOut(ctx, p.ID); err != nil {
		return err
	}
	if err := s.cfg.Publish(ctx, tx, jobs.Event{Type: EventStatusMoved}); err != nil {
		return err
	}
	zone, err := s.cfg.Zone(ctx, q)
	if err != nil {
		return err
	}
	_, err = s.cfg.TellStaff(ctx, tx, q, "Something is wrong with the status page in the bucket "+p.Bucket, fmt.Sprintf(
		"The status page is in the bucket %s, too, so that visitors can read it when your server is away. Since %s that does not work:\n\n%s.\n\n"+
			"Innkeeper goes on trying each minute. Until it works again, links lead to the page on your own server.\n\nYou find it here: %s/console/answers/status\n",
		p.Bucket, clockIn(since.In(zone), "en"), strings.TrimSuffix(wrong.Error(), "."), s.cfg.PublicURL))
	return err
}

// RunStatusPlace keeps the page in the bucket right, until ctx is done.
func (s *Service) RunStatusPlace(ctx context.Context) {
	tick := time.NewTicker(statusEvery)
	defer tick.Stop()
	for {
		if err := s.placePage(ctx, false); err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "could not keep the status page in the bucket", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-s.changed:
		case <-tick.C:
		}
	}
}

// statusChanged has the page made anew, here and in the bucket, and letters about work sent.
func (s *Service) statusChanged() {
	s.served.forget()
	for _, c := range []chan struct{}{s.changed, s.planned} {
		select {
		case c <- struct{}{}:
		default:
		}
	}
}

// placeAddress reads where visitors find what is in a bucket. If nobody says it, it is where most storages
// have it.
func placeAddress(raw, publicURL string, b bucket.Bucket) (string, error) {
	end, err := url.Parse(b.Endpoint)
	if err != nil {
		return "", form.Invalid("the endpoint is no address")
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		if strings.HasSuffix(end.Hostname(), ".r2.cloudflarestorage.com") {
			return "", form.Invalid("say where visitors find the bucket: at Cloudflare that is another address than the endpoint. Give the bucket a domain of its own there")
		}
		// In the host's name, but for a name with a dot, which no certificate fits.
		if strings.Contains(b.Name, ".") {
			return "https://" + end.Host + "/" + b.Name + "/", nil
		}
		return "https://" + b.Name + "." + end.Host + "/", nil
	}
	u, err := url.Parse(strings.TrimSuffix(raw, statuspage.IndexFile))
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || len(raw) > maxPlaceField {
		return "", form.Invalid("the address for visitors must be one such as https://status.example.com/")
	}
	if own, err := url.Parse(publicURL); err == nil && strings.EqualFold(own.Hostname(), u.Hostname()) {
		return "", form.Invalid("this is the panel's own address, which is away when the server is")
	}
	u.Path = strings.TrimSuffix(u.Path, "/") + "/"
	return u.String(), nil
}

// noBackups refuses a bucket that has backups, as everybody will read this one, and one with a page of
// somebody else's.
func (s *Service) noBackups(ctx context.Context, q *db.Queries, c *bucket.Client, address string) error {
	b := c.Bucket
	has, err := q.BucketHasBackups(ctx, db.BucketHasBackupsParams{Endpoint: b.Endpoint, Bucket: b.Name})
	if err != nil {
		return err
	}
	answers, err := setup.BackupAnswers(ctx, q)
	if err != nil {
		return err
	}
	s3 := answers.GetS3()
	has = has || strings.EqualFold(strings.TrimSuffix(s3.GetEndpoint(), "/"), b.Endpoint) && s3.GetBucket() == b.Name
	if !has {
		// Also those of another installation, or of one that was here before. A key that may only write
		// does not say.
		files, err := c.List(ctx, ofBackups, 1)
		has = err == nil && len(files) > 0
	}
	if has {
		return form.Invalid("this bucket has backups in it, and everybody can read the one with the status page. Make another bucket for it")
	}
	page, err := c.Get(ctx, statuspage.IndexFile, "")
	if err != nil {
		page, _, err = s.asStranger(ctx, address, statuspage.IndexFile)
	}
	if err == nil && !strings.Contains(string(page), ourPage) {
		return form.Invalid("there is an index.html in this bucket that is not Innkeeper's. Take an empty bucket")
	}
	return nil
}

// ConnectStatusPlace implements the StatusEditorService.
func (s *Service) ConnectStatusPlace(ctx context.Context, req *answersv1.ConnectStatusPlaceRequest) (*answersv1.ConnectStatusPlaceResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	// People copy these with what stands around them.
	b := bucket.Bucket{
		Endpoint: strings.TrimSuffix(strings.TrimSpace(req.GetEndpoint()), "/"), Region: strings.TrimSpace(req.GetRegion()), Name: strings.TrimSpace(req.GetBucket()),
		KeyID: strings.TrimSpace(req.GetAccessKeyId()), Key: strings.TrimSpace(req.GetSecretAccessKey()),
	}
	if err := b.Check(); err != nil {
		return nil, form.Invalid("%s", err.Error())
	}
	address, err := placeAddress(req.GetAddress(), s.cfg.PublicURL, b)
	if err != nil {
		return nil, err
	}
	s.placing.Lock()
	defer s.placing.Unlock()
	q, now := s.store.Queries(), s.cfg.Now()
	k, err := readStatus(ctx, q, now)
	if err != nil {
		return nil, s.fail(ctx, "read how the servers are", err)
	}
	if !k.settings.Shown {
		return nil, errNotShown
	}
	was, err := q.GetStatusPlace(ctx)
	connected := err == nil
	if err != nil && !store.IsNotFound(err) {
		return nil, s.fail(ctx, "read which bucket has the status page", err)
	}
	if connected && (!strings.EqualFold(was.Endpoint, b.Endpoint) || was.Bucket != b.Name) {
		return nil, errOtherPlace
	}
	c := s.bucketOf(b)
	if err := s.noBackups(ctx, q, c, address); err != nil {
		return nil, s.fail(ctx, "look what is in a bucket", err)
	}
	f, err := s.filesOf(ctx, q, k, address, now)
	if err != nil {
		return nil, s.fail(ctx, "make the status page", err)
	}
	if err = f.write(ctx, c, now, true); err == nil {
		err = s.readBack(ctx, f, address, now, true)
	}
	if err != nil {
		if !connected {
			// A page that nobody keeps up to date is worse than none.
			_, _ = takeAway(ctx, c)
		}
		return nil, form.Invalid("%s", strings.TrimSuffix(err.Error(), "."))
	}
	p := db.StatusPlace{ID: uuid.New()}
	if p.SecretSealed, err = s.cfg.Keyring.Seal([]byte(b.Key), statusPlaceAAD(p.ID)); err != nil {
		return nil, s.fail(ctx, "seal the key of a bucket", err)
	}
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if err := q.PutStatusPlace(ctx, db.PutStatusPlaceParams{
			ID: p.ID, Endpoint: b.Endpoint, Region: b.Region, Bucket: b.Name, AccessKeyID: b.KeyID, SecretSealed: p.SecretSealed, Address: address, Version: f.version, Now: now,
		}); err != nil {
			return err
		}
		if err := s.cfg.Publish(ctx, tx, jobs.Event{Type: EventStatusMoved}); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionStatusPlaceConnected, "status_place", p.ID, now, map[string]string{"endpoint": b.Endpoint, "bucket": b.Name, "address": address})
	})
	if err != nil {
		return nil, s.fail(ctx, "connect a bucket for the status page", err)
	}
	s.placedAt = now
	if p, err = q.GetStatusPlace(ctx); err != nil {
		return nil, s.fail(ctx, "read which bucket has the status page", err)
	}
	return &answersv1.ConnectStatusPlaceResponse{Place: placeMessage(p)}, nil
}

// DisconnectStatusPlace implements the StatusEditorService.
func (s *Service) DisconnectStatusPlace(ctx context.Context, _ *answersv1.DisconnectStatusPlaceRequest) (*answersv1.DisconnectStatusPlaceResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	s.placing.Lock()
	defer s.placing.Unlock()
	p, err := s.store.Queries().GetStatusPlace(ctx)
	if store.IsNotFound(err) {
		return nil, errNoPlace
	}
	if err != nil {
		return nil, s.fail(ctx, "read which bucket has the status page", err)
	}
	// Whoever cannot reach the bucket any more has to get rid of it all the same.
	left := []string{statuspage.StateFile, statuspage.FeedFile, statuspage.IndexFile}
	if c, err := s.clientOf(p); err == nil {
		left, _ = takeAway(ctx, c)
	}
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if err := q.ForgetStatusPlace(ctx); err != nil {
			return err
		}
		if err := s.cfg.Publish(ctx, tx, jobs.Event{Type: EventStatusMoved}); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionStatusPlaceDisconnected, "status_place", p.ID, s.cfg.Now(), map[string]string{"endpoint": p.Endpoint, "bucket": p.Bucket, "left": strings.Join(left, ", ")})
	})
	if err != nil {
		return nil, s.fail(ctx, "disconnect the bucket of the status page", err)
	}
	return &answersv1.DisconnectStatusPlaceResponse{Left: left}, nil
}

// TryStatusPlace implements the StatusEditorService.
func (s *Service) TryStatusPlace(ctx context.Context, _ *answersv1.TryStatusPlaceRequest) (*answersv1.TryStatusPlaceResponse, error) {
	if err := s.placePage(ctx, true); err != nil {
		return nil, s.fail(ctx, "keep the status page in the bucket", err)
	}
	p, err := s.store.Queries().GetStatusPlace(ctx)
	if store.IsNotFound(err) {
		return nil, errNoPlace
	}
	if err != nil {
		return nil, s.fail(ctx, "read which bucket has the status page", err)
	}
	return &answersv1.TryStatusPlaceResponse{Place: placeMessage(p)}, nil
}
