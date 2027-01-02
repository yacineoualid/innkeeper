// SPDX-License-Identifier: AGPL-3.0-only

package maker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yacineoualid/innkeeper/internal/holes"
)

// Names are the plugins and themes of WordPress.org, by their folder's name.
type Names struct {
	Made    time.Time       `json:"made"`
	Plugins map[string]Name `json:"plugins"`
	Themes  map[string]Name `json:"themes"`
}

// Name is what one calls itself, and its newest version.
type Name struct {
	Title  string `json:"t"`
	Newest string `json:"v,omitempty"`
}

func (n *Names) has(folder string) bool {
	_, plugin := n.Plugins[folder]
	_, theme := n.Themes[folder]
	return plugin || theme
}

// titles are the folders by their title. Some share one.
func (n *Names) titles() map[string][]string {
	out := map[string][]string{}
	for _, all := range []map[string]Name{n.Plugins, n.Themes} {
		for f, x := range all {
			if t := holes.Title(x.Title); t != "" && !slices.Contains(out[t], f) {
				out[t] = append(out[t], f)
			}
		}
	}
	return out
}

// WordPress is WordPress.org's interface for programs.
type WordPress struct {
	Client *http.Client
	// API is https://api.wordpress.org but for tests.
	API string
	// Pause is how long each of the four askers waits between two questions.
	Pause time.Duration
}

// Safe returns the versions of WordPress in which WordPress.org knows of no hole.
func (w *WordPress) Safe(ctx context.Context) ([]string, error) {
	var in map[string]string
	if err := w.get(ctx, "/core/stable-check/1.0/", nil, &in); err != nil {
		return nil, err
	}
	var out []string
	for v, is := range in {
		if is == "latest" || is == "outdated" {
			out = append(out, v)
		}
	}
	if len(in) < 500 || len(out) == 0 || len(out) > len(in)/4 {
		return nil, fmt.Errorf("WordPress.org says that %d of %d versions of WordPress are safe, which cannot be", len(out), len(in))
	}
	slices.SortFunc(out, func(a, b string) int { return holes.Compare(b, a) })
	return out, nil
}

// Names asks for all plugins and themes: some 400 pages, in about two minutes.
func (w *WordPress) Names(ctx context.Context, now time.Time) (*Names, error) {
	out := &Names{Made: now.UTC().Truncate(time.Second)}
	var err error
	if out.Plugins, err = w.all(ctx, holes.Plugin); err != nil {
		return nil, err
	}
	if out.Themes, err = w.all(ctx, holes.Theme); err != nil {
		return nil, err
	}
	if len(out.Plugins) < 50_000 || len(out.Themes) < 5_000 {
		return nil, fmt.Errorf("WordPress.org names %d plugins and %d themes only", len(out.Plugins), len(out.Themes))
	}
	return out, nil
}

type listed struct {
	Info struct {
		Pages int `json:"pages"`
	} `json:"info"`
	Plugins json.RawMessage `json:"plugins"`
	Themes  json.RawMessage `json:"themes"`
}

type one struct {
	Name    string `json:"name"`
	Slug    string `json:"slug"`
	Version any    `json:"version"`
}

// left out are what makes an answer large.
var leftOut = []string{"description", "sections", "versions", "screenshots", "tags", "ratings", "icons", "banners", "contributors", "short_description"}

func (w *WordPress) page(ctx context.Context, kind holes.Kind, n int) (pages int, all []one, err error) {
	what := "plugins"
	if kind == holes.Theme {
		what = "themes"
	}
	q := url.Values{"action": {"query_" + what}, "request[browse]": {"new"}, "request[per_page]": {"250"}, "request[page]": {strconv.Itoa(n)}}
	for _, f := range leftOut {
		q.Set("request[fields]["+f+"]", "0")
	}
	var in listed
	if err := w.get(ctx, "/"+what+"/info/1.2/", q, &in); err != nil {
		return 0, nil, err
	}
	raw := in.Plugins
	if kind == holes.Theme {
		raw = in.Themes
	}
	if err := json.Unmarshal(raw, &all); err != nil {
		// PHP writes a list with a gap as an object.
		var odd map[string]one
		if json.Unmarshal(raw, &odd) != nil {
			return 0, nil, fmt.Errorf("page %d of the %s: %w", n, what, err)
		}
		for _, x := range odd {
			all = append(all, x)
		}
	}
	return in.Info.Pages, all, nil
}

func (w *WordPress) all(ctx context.Context, kind holes.Kind) (map[string]Name, error) {
	pages, first, err := w.page(ctx, kind, 1)
	if err != nil {
		return nil, err
	}
	out := map[string]Name{}
	var mu sync.Mutex
	var problems []error
	take := func(all []one, err error) {
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			problems = append(problems, err)
		}
		for _, x := range all {
			if f := strings.ToLower(x.Slug); folder.MatchString(f) {
				v, _ := x.Version.(string)
				out[f] = Name{Title: strings.TrimSpace(html.UnescapeString(x.Name)), Newest: clean(v)}
			}
		}
	}
	take(first, nil)
	next := make(chan int)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for n := range next {
				_, all, err := w.page(ctx, kind, n)
				take(all, err)
				select {
				case <-ctx.Done():
				case <-time.After(w.Pause):
				}
			}
		})
	}
	for n := 2; n <= min(pages, 2000); n++ {
		next <- n
	}
	close(next)
	wg.Wait()
	return out, errors.Join(problems...)
}

// Newest asks for the newest version of one; "" if it is not there.
func (w *WordPress) Newest(ctx context.Context, kind holes.Kind, name string) (string, error) {
	what := "plugin"
	if kind == holes.Theme {
		what = "theme"
	}
	q := url.Values{"action": {what + "_information"}, "request[slug]": {name}}
	for _, f := range leftOut {
		q.Set("request[fields]["+f+"]", "0")
	}
	var in struct {
		Version any `json:"version"`
	}
	if err := w.get(ctx, "/"+what+"s/info/1.2/", q, &in); err != nil && !errors.Is(err, errNotThere) {
		return "", err
	}
	v, _ := in.Version.(string)
	return clean(v), nil
}

var errNotThere = errors.New("not there")

// get asks up to three times.
func (w *WordPress) get(ctx context.Context, at string, q url.Values, into any) error {
	var err error
	for i := range 3 {
		if i > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(i) * 10 * w.Pause):
			}
		}
		if err = w.once(ctx, w.API+at+"?"+q.Encode(), into); err == nil || errors.Is(err, errNotThere) {
			return err
		}
	}
	return err
}

func (w *WordPress) once(ctx context.Context, address string, into any) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Innkeeper")
	resp, err := w.Client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return errNotThere
	default:
		return fmt.Errorf("WordPress.org answered %d to %s", resp.StatusCode, address)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(into)
}
