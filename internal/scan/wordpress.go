// SPDX-License-Identifier: AGPL-3.0-only

package scan

import (
	"archive/zip"
	"crypto/md5" //nolint:gosec // see Is
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
)

// ItemKind is what a maker published.
type ItemKind string

// The kinds.
const (
	Core   ItemKind = "core"
	Plugin ItemKind = "plugin"
	Theme  ItemKind = "theme"
)

// Item is a WordPress, a plugin or a theme, in one version.
type Item struct {
	Kind ItemKind `json:"kind"`
	// Slug is its name at WordPress.org, which is its folder's; empty for WordPress.
	Slug string `json:"slug,omitempty"`
	// Title is what it calls itself.
	Title   string `json:"title,omitempty"`
	Version string `json:"version"`
	// Locale is the language that a WordPress was downloaded in, such as de_DE.
	Locale string `json:"locale,omitempty"`
	// Folder is where it is, below the home.
	Folder string `json:"folder"`
	// Compared says that its files were compared with its makers'.
	Compared bool `json:"compared,omitempty"`
}

var (
	slugs    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,99}$`)
	versions = regexp.MustCompile(`^[0-9a-zA-Z][0-9a-zA-Z._+-]{0,39}$`)
	locales  = regexp.MustCompile(`^[a-z]{2,3}(_[A-Z]{2})?(_[a-z0-9]{1,20})?$`)
)

// Valid says whether one may ask the makers about it. What a project wrote is in it.
func (i Item) Valid() bool {
	if !versions.MatchString(i.Version) || strings.Contains(i.Version, "..") {
		return false
	}
	switch i.Kind {
	case Core:
		return locales.MatchString(i.Locale)
	case Plugin, Theme:
		return slugs.MatchString(i.Slug) && !strings.Contains(i.Slug, "..")
	}
	return false
}

// Key names it in one word, which is a file's name as well. It is empty if it is not valid.
func (i Item) Key() string {
	switch {
	case !i.Valid():
		return ""
	case i.Kind == Core:
		return "core@" + i.Version + "@" + i.Locale
	}
	return string(i.Kind) + "@" + i.Slug + "@" + i.Version
}

// Label is how people know it.
func (i Item) Label() string {
	title := i.Title
	switch {
	case i.Kind == Core:
		title = "WordPress"
	case title == "":
		title = i.Slug
	}
	return strings.TrimSpace(title + " " + i.Version)
}

// WordPress is one of a project's.
type WordPress struct {
	// Root is its folder, below the home.
	Root    string `json:"root"`
	Core    Item   `json:"core"`
	Plugins []Item `json:"plugins,omitempty"`
	Themes  []Item `json:"themes,omitempty"`
}

const (
	maxDepth     = 7
	maxWordPress = 50
	maxItems     = 500
	// headBytes is how much of a file WordPress itself reads to know a plugin.
	headBytes = 8 << 10
)

var (
	coreVersion = regexp.MustCompile(`(?m)^\s*\$wp_version\s*=\s*['"]([^'"]{1,40})['"]`)
	coreLocale  = regexp.MustCompile(`(?m)^\s*\$wp_local_package\s*=\s*['"]([^'"]{1,40})['"]`)
	headers     = regexp.MustCompile(`(?mi)^(?:[ \t]*<\?php)?[ \t/*#@]*(Plugin Name|Theme Name|Version)[ \t]*:[ \t]*(.{1,200})$`)
)

// Find returns the WordPresses in a home, without running anything of theirs.
func Find(home fs.FS) []WordPress {
	var out []WordPress
	var look func(dir string, depth int)
	look = func(dir string, depth int) {
		entries, err := fs.ReadDir(home, dir)
		if err != nil || len(out) >= maxWordPress {
			return
		}
		if slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return e.Name() == "wp-includes" && e.IsDir() }) {
			if w, ok := wordPress(home, dir); ok {
				out = append(out, w)
			}
		}
		if depth == maxDepth {
			return
		}
		for _, e := range entries {
			if e.IsDir() && !skipped[e.Name()] && e.Name() != "wp-includes" && e.Name() != "wp-admin" && e.Name() != "wp-content" {
				look(path.Join(dir, e.Name()), depth+1)
			}
		}
	}
	look(".", 0)
	return out
}

func wordPress(home fs.FS, root string) (WordPress, bool) {
	head := beginning(home, path.Join(root, "wp-includes/version.php"))
	m := coreVersion.FindStringSubmatch(head)
	if m == nil {
		return WordPress{}, false
	}
	w := WordPress{Root: root, Core: Item{Kind: Core, Version: m[1], Locale: "en_US", Folder: root}}
	if l := coreLocale.FindStringSubmatch(head); l != nil {
		w.Core.Locale = l[1]
	}
	plugins := path.Join(root, "wp-content/plugins")
	entries, _ := fs.ReadDir(home, plugins)
	for _, e := range entries {
		if len(w.Plugins) >= maxItems || !e.IsDir() {
			continue
		}
		dir := path.Join(plugins, e.Name())
		files, _ := fs.ReadDir(home, dir)
		for _, f := range files {
			if !f.Type().IsRegular() || path.Ext(f.Name()) != ".php" {
				continue
			}
			if title, version := header(beginning(home, path.Join(dir, f.Name())), "plugin name"); title != "" {
				w.Plugins = append(w.Plugins, Item{Kind: Plugin, Slug: e.Name(), Title: title, Version: version, Folder: dir})
				break
			}
		}
	}
	themes := path.Join(root, "wp-content/themes")
	entries, _ = fs.ReadDir(home, themes)
	for _, e := range entries {
		if len(w.Themes) >= maxItems || !e.IsDir() {
			continue
		}
		dir := path.Join(themes, e.Name())
		if title, version := header(beginning(home, path.Join(dir, "style.css")), "theme name"); title != "" {
			w.Themes = append(w.Themes, Item{Kind: Theme, Slug: e.Name(), Title: title, Version: version, Folder: dir})
		}
	}
	return w, true
}

// beginning reads as much of a file as WordPress does to know a plugin.
func beginning(home fs.FS, name string) string {
	f, err := home.Open(name)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	b, _ := io.ReadAll(io.LimitReader(f, headBytes))
	return strings.ReplaceAll(string(b), "\r", "\n")
}

func header(head, name string) (title, version string) {
	for _, m := range headers.FindAllStringSubmatch(head, -1) {
		value := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(m[2]), "*/"))
		switch {
		case strings.EqualFold(m[1], name) && title == "":
			title = plain(value, 100)
		case strings.EqualFold(m[1], "version") && version == "":
			version = plain(value, 40)
		}
	}
	return title, version
}

// plain is a text of a project's that people read.
func plain(s string, most int) string {
	s = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f || r == 0xfffd {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	if r := []rune(s); len(r) > most {
		s = string(r[:most])
	}
	return s
}

// Original is a maker's list of an item's files.
type Original struct {
	// Files are the sums that a file may have, by its path in the item.
	Files map[string][]string `json:"files"`
	// id changes with the list.
	id uint64
}

const (
	maxOriginal     = 60_000
	maxOriginalSize = 32 << 20
	// maxArchive is how much an archive may unpack to.
	maxArchive = 1 << 30
)

func original(files map[string][]string) (*Original, error) {
	if len(files) == 0 || len(files) > maxOriginal {
		return nil, fmt.Errorf("a list of %d files", len(files))
	}
	h := fnv.New64a()
	for _, name := range slices.Sorted(maps.Keys(files)) {
		_, _ = io.WriteString(h, name)
		for _, s := range files[name] {
			_, _ = io.WriteString(h, s)
		}
	}
	return &Original{Files: files, id: h.Sum64()}, nil
}

// ReadOriginal reads a list as Original is written.
func ReadOriginal(r io.Reader) (*Original, error) {
	var o Original
	if err := json.NewDecoder(io.LimitReader(r, maxOriginalSize)).Decode(&o); err != nil {
		return nil, err
	}
	return original(o.Files)
}

// CoreList reads what WordPress.org says of a version of WordPress. Its lists have the
// plugins and themes that came with it, too.
func CoreList(r io.Reader) (*Original, error) {
	var in struct {
		Checksums json.RawMessage `json:"checksums"`
	}
	if err := json.NewDecoder(io.LimitReader(r, maxOriginalSize)).Decode(&in); err != nil {
		return nil, err
	}
	sums := map[string]string{}
	if json.Unmarshal(in.Checksums, &sums) != nil { // "false" for what it does not know
		return nil, ErrUnknown
	}
	files := map[string][]string{}
	for name, sum := range sums {
		files[name] = []string{strings.ToLower(sum)}
	}
	return original(files)
}

// Bundled is the part of a WordPress's list with a plugin or a theme that came with it;
// nil if none did.
func (o *Original) Bundled(i Item) *Original {
	folder := map[ItemKind]string{Plugin: "wp-content/plugins/", Theme: "wp-content/themes/"}[i.Kind]
	if o == nil || folder == "" {
		return nil
	}
	files := map[string][]string{}
	for name, sums := range o.Files {
		if in, ok := strings.CutPrefix(name, folder+i.Slug+"/"); ok {
			files[in] = sums
		}
	}
	if len(files) == 0 {
		return nil
	}
	out, err := original(files)
	if err != nil {
		return nil
	}
	return out
}

// ErrUnknown says that WordPress.org does not know an item.
var ErrUnknown = errors.New("WordPress.org does not know it")

// PluginList reads what WordPress.org says of a version of a plugin. A file can have several
// sums, as some makers change a version after they published it.
func PluginList(r io.Reader) (*Original, error) {
	type some []string
	var in struct {
		Files map[string]struct {
			MD5    json.RawMessage `json:"md5"`
			SHA256 json.RawMessage `json:"sha256"`
		} `json:"files"`
	}
	if err := json.NewDecoder(io.LimitReader(r, maxOriginalSize)).Decode(&in); err != nil {
		return nil, err
	}
	files := map[string][]string{}
	for name, f := range in.Files {
		var sums some
		raw := f.SHA256
		if len(raw) == 0 {
			raw = f.MD5
		}
		one := ""
		if json.Unmarshal(raw, &one) == nil {
			sums = some{one}
		} else if err := json.Unmarshal(raw, &sums); err != nil {
			return nil, err
		}
		for i := range sums {
			sums[i] = strings.ToLower(sums[i])
		}
		files[name] = sums
	}
	return original(files)
}

// ArchiveList makes a list from a maker's archive, whose files are in one folder.
func ArchiveList(r io.ReaderAt, size int64) (*Original, error) {
	z, err := zip.NewReader(r, size)
	if err != nil {
		return nil, err
	}
	files, left := map[string][]string{}, int64(maxArchive)
	for _, f := range z.File {
		_, name, ok := strings.Cut(f.Name, "/")
		if !ok || name == "" || strings.HasSuffix(name, "/") {
			continue
		}
		if len(files) >= maxOriginal {
			return nil, errors.New("too many files")
		}
		sum := sha256.New()
		n, err := copyFrom(sum, f, left)
		if err != nil {
			return nil, err
		}
		left -= n
		files[name] = []string{hex.EncodeToString(sum.Sum(nil))}
	}
	return original(files)
}

// FromArchive writes one file of an item from its maker's archive.
func FromArchive(w io.Writer, r io.ReaderAt, size int64, name string, most int64) error {
	z, err := zip.NewReader(r, size)
	if err != nil {
		return err
	}
	for _, f := range z.File {
		if _, in, _ := strings.Cut(f.Name, "/"); in == name && !strings.HasSuffix(f.Name, "/") {
			_, err := copyFrom(w, f, most)
			return err
		}
	}
	return ErrUnknown
}

func copyFrom(w io.Writer, f *zip.File, most int64) (int64, error) {
	in, err := f.Open()
	if err != nil {
		return 0, err
	}
	defer func() { _ = in.Close() }()
	n, err := io.Copy(w, io.LimitReader(in, most+1))
	if err == nil && n > most {
		err = errors.New("it unpacks to too much")
	}
	return n, err
}

// Is says whether a file is one that the list has.
func (o *Original) Is(name string, content []byte) bool {
	a, b := sha256.Sum256(content), md5.Sum(content) //nolint:gosec // WordPress.org publishes no other sums of WordPress's own files
	return slices.Contains(o.Files[name], hex.EncodeToString(a[:])) || slices.Contains(o.Files[name], hex.EncodeToString(b[:]))
}

// LocateCore says in which WordPress a path is, and what it is called there, whoever's file
// it is.
func LocateCore(all []WordPress, name string) (Item, string, bool) {
	best, rest := Item{}, ""
	for _, w := range all {
		if in, ok := strings.CutPrefix(name, w.Root+"/"); ok && len(w.Root) > len(best.Folder) && w.Core.Valid() {
			best, rest = w.Core, in
		}
	}
	return best, rest, rest != ""
}

// Locate says whose file a path is, and what it is called there.
func Locate(all []WordPress, name string) (Item, string, bool) {
	best, rest := Item{}, ""
	for _, i := range Items(all) {
		in, ok := strings.CutPrefix(name, i.Folder+"/")
		if !ok || len(i.Folder) <= len(best.Folder) || i.Kind == Core && strings.HasPrefix(in, "wp-content/") {
			continue
		}
		best, rest = i, in
	}
	return best, rest, rest != ""
}
