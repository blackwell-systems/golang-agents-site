package main

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Site is what every template sees about the whole site.
type Site struct {
	URL, Name, Tagline, Author, Repo, Store, StdlibStore string
	BundleStore, BundleEnds, BundleEndsText              string
	CSS                                                  string // the stylesheet's path, with a version
	Pages                                                []*Page
	Sections                                             []*Section
	Guides                                               []*Page // every section's guides, in reading order
	Held                                                 []*Page // drafts this build holds back
	Paths                                                []*Path // the reading paths on the start page
}

// Section is a section with its own page and the pages in it.
type Section struct {
	Dir, Title, Nav, Art string
	Icon                 string  // its symbol in static/img/icons.svg
	Index                *Page   // the section's own page, content/<dir>/_index.md
	Pages                []*Page // the rest, by weight
	Held                 int     // drafts in the section, held back from this build
}

// Group is a run of a section's pages that share a group: line.
type Group struct {
	Name  string
	Pages []*Page
}

// Groups splits the section's pages, in order, into runs that share a
// group; a section whose pages name no group is one unnamed group.
func (s *Section) Groups() []Group {
	var out []Group
	for _, p := range s.Pages {
		if len(out) == 0 || out[len(out)-1].Name != p.Group {
			out = append(out, Group{Name: p.Group})
		}
		out[len(out)-1].Pages = append(out[len(out)-1].Pages, p)
	}
	return out
}

// Grouped reports whether the section's pages are in named groups.
func (s *Section) Grouped() bool {
	return len(s.Pages) > 0 && s.Pages[0].Group != ""
}

// newSite groups pages into sections and versions the stylesheet, so a
// new style.css is never served from a stale cache. Guides runs through
// the sections in nav order, so the last guide of one section leads to
// the first of the next.
func newSite(pages, held []*Page, paths []*Path, static string) (*Site, error) {
	css, err := os.ReadFile(filepath.Join(static, "style.css"))
	if err != nil {
		return nil, fmt.Errorf("stylesheet: %w", err)
	}
	sum := sha256.Sum256(css)
	s := &Site{
		URL: siteURL, Name: siteName, Tagline: siteTag, Author: author,
		Repo: repoURL, Store: storeURL, StdlibStore: stdlibStoreURL,
		BundleStore: bundleStoreURL, BundleEnds: bundleEnds, BundleEndsText: bundleEndsText,
		CSS:   "/style.css?v=" + hex.EncodeToString(sum[:4]),
		Pages: pages, Held: held, Paths: paths,
	}
	for _, sec := range sections {
		sv := &Section{Dir: sec.Dir, Title: sec.Title, Nav: cmp.Or(sec.Nav, sec.Title), Art: sec.Art, Icon: sec.Icon}
		for _, p := range pages {
			switch {
			case p.Section != sec.Dir:
			case p.Index():
				sv.Index = p
			default:
				sv.Pages = append(sv.Pages, p)
			}
		}
		if sv.Index == nil {
			return nil, fmt.Errorf("section %s has no _index.md", sec.Dir)
		}
		for _, p := range held {
			if p.Section == sec.Dir && !p.Index() {
				sv.Held++
			}
		}
		s.Sections = append(s.Sections, sv)
		s.Guides = append(s.Guides, sv.Pages...)
	}
	return s, nil
}

// StageItems are the loop's four stages, for the filter on the section
// pages and /guides/.
func (s *Site) StageItems() []StageItem {
	var out []StageItem
	for i, name := range stageNames {
		out = append(out, StageItem{N: i + 1, Name: name})
	}
	return out
}

// Others are the published pages outside the sections, other than the
// home page, the 404 page, and the search page: the start page, the
// glossary, the book, and the like, for the search page's full list.
func (s *Site) Others() []*Page {
	var out []*Page
	for _, p := range s.Pages {
		if p.Section == "" && p.URL != "/" && p.URL != "/404.html" && p.Layout != "search" {
			out = append(out, p)
		}
	}
	return out
}

// Findings is the number of published pages in the findings section,
// not counting its own page.
func (s *Site) Findings() int {
	for _, sec := range s.Sections {
		if sec.Dir == "findings" {
			return len(sec.Pages)
		}
	}
	return 0
}

// Examples is the number of rows in the examples catalog on the /run/
// page, counted from the table the build rendered there.
func (s *Site) Examples() int {
	for _, p := range s.Pages {
		if p.URL != "/run/" {
			continue
		}
		body := string(p.Body)
		_, tbl, ok := strings.Cut(body, `<table class="catalog">`)
		if !ok {
			return 0
		}
		tbl, _, _ = strings.Cut(tbl, "</table>")
		return strings.Count(tbl, `<th scope="row">`)
	}
	return 0
}

// FirstLive is the first published step of path, or nil.
func (s *Site) FirstLive(path *Path) *Page {
	for _, st := range path.Steps {
		if st.Live {
			return st.Page
		}
	}
	return nil
}

// section returns the section p belongs to, or nil.
func (s *Site) section(p *Page) *Section {
	for _, sec := range s.Sections {
		if sec.Dir == p.Section {
			return sec
		}
	}
	return nil
}

// view is the data one page's template gets.
type view struct {
	Site       *Site
	Page       *Page
	Section    *Section    // the page's section, or nil
	Prev, Next *Page       // neighbors within the page's section, for guides
	Places     []PathPlace // where the page stands on the reading paths
	Nav        []navItem
	Book       *Book // the book a book page is about
	Books      []*Book
	JSONLD     template.JS
}

type navItem struct {
	Title, URL string
	Current    bool
}

// templateFuncs are the helpers the templates use.
var templateFuncs = template.FuncMap{
	"date": func(s string) string {
		t, err := time.Parse(time.DateOnly, s)
		if err != nil {
			return s
		}
		return t.Format("January 2, 2006")
	},
	"chapters": chapterText,
	"add":      func(a, b int) int { return a + b },
	// before and after split a page's HTML at a marker comment, so a
	// template can put something of its own in the middle.
	"before": func(h template.HTML, marker string) template.HTML {
		b, _, _ := strings.Cut(string(h), marker)
		return template.HTML(b)
	},
	"after": func(h template.HTML, marker string) template.HTML {
		_, a, _ := strings.Cut(string(h), marker)
		return template.HTML(a)
	},
	"picture": picture,
	"slug":    slug,
	"icon":    icon,
	"sprite":  func() string { return iconSprite },
}

// slug turns a group's name into an ID for a link to it: "Go in depth"
// becomes "go-in-depth".
func slug(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.TrimSuffix(b.String(), "-")
}

// chapterText turns "1, 4" into "chapters 1 and 4".
func chapterText(s string) string {
	var cs []string
	for c := range strings.SplitSeq(s, ",") {
		if c = strings.TrimSpace(c); c != "" {
			cs = append(cs, c)
		}
	}
	switch len(cs) {
	case 0:
		return ""
	case 1:
		return "chapter " + cs[0]
	case 2:
		return "chapters " + cs[0] + " and " + cs[1]
	}
	return "chapters " + strings.Join(cs[:len(cs)-1], ", ") + ", and " + cs[len(cs)-1]
}

// loadTemplates parses base.html once for each layout, together with
// that layout's file, which defines "main".
func loadTemplates(dir string) (map[string]*template.Template, error) {
	base, err := template.New("base.html").Funcs(templateFuncs).
		ParseFiles(filepath.Join(dir, "base.html"))
	if err != nil {
		return nil, fmt.Errorf("templates: %w", err)
	}
	out := map[string]*template.Template{}
	for _, layout := range []string{"home", "section", "article", "book", "books", "glossary", "guides", "page", "work", "search"} {
		t, err := template.Must(base.Clone()).ParseFiles(filepath.Join(dir, layout+".html"))
		if err != nil {
			return nil, fmt.Errorf("templates: %w", err)
		}
		out[layout] = t
	}
	return out, nil
}

// writePage renders p into its file under out.
func writePage(out string, tmpl map[string]*template.Template, s *Site, p *Page) error {
	v := view{Site: s, Page: p, Section: s.section(p), Places: places(s.Paths, p), Books: books}
	if p.Layout == "book" {
		v.Book = bookByID(p.BookID)
	}
	if len(s.Paths) > 0 {
		v.Nav = append(v.Nav, navItem{"Start here", "/start/", p.URL == "/start/"})
	}
	for _, sec := range s.Sections {
		v.Nav = append(v.Nav, navItem{sec.Nav, "/" + sec.Dir + "/", sec.Dir == p.Section})
	}
	v.Nav = append(v.Nav,
		navItem{"Glossary", "/glossary/", p.URL == "/glossary/"},
		navItem{"Books", "/books/", p.Layout == "books" || p.Layout == "book"},
		navItem{"Work with me", "/work-with-me/", p.URL == "/work-with-me/"})
	// Previous and Next stay inside the page's section; the reading
	// paths have their own links, so the two never point two ways.
	if sec := s.section(p); sec != nil {
		if i := slices.Index(sec.Pages, p); i >= 0 {
			if i > 0 {
				v.Prev = sec.Pages[i-1]
			}
			if i+1 < len(sec.Pages) {
				v.Next = sec.Pages[i+1]
			}
		}
	}
	ld, err := jsonLD(s, p)
	if err != nil {
		return fmt.Errorf("%s: %w", p.Source, err)
	}
	v.JSONLD = ld
	file := filepath.Join(out, filepath.FromSlash(p.URL))
	if strings.HasSuffix(p.URL, "/") {
		file = filepath.Join(file, "index.html")
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	f, err := os.Create(file)
	if err != nil {
		return err
	}
	if err := tmpl[p.Layout].ExecuteTemplate(f, "base", v); err != nil {
		f.Close()
		return fmt.Errorf("%s: %w", p.Source, err)
	}
	return f.Close()
}

// jsonLD is the page's structured data: Article for guides, Book for
// the book's page, WebSite for the home page, and a plain WebPage for
// the rest.
func jsonLD(s *Site, p *Page) (template.JS, error) {
	person := map[string]any{"@type": "Person", "name": s.Author}
	var d map[string]any
	switch {
	case p.Layout == "book" && p.BookID != "":
		b := bookByID(p.BookID)
		d = map[string]any{
			"@type":               "Book",
			"name":                b.Title,
			"alternativeHeadline": b.Subtitle,
			"author":              person,
			"inLanguage":          "en",
			"url":                 p.Abs(),
			"image":               s.URL + "/img/" + b.CoverPrefix + "-720.jpg",
			"creativeWorkStatus":  "In progress",
		}
	case p.Layout == "book":
		d = map[string]any{
			"@type":               "Book",
			"name":                "Building AI Agents in Go",
			"alternativeHeadline": "From the agent loop to production",
			"author":              person,
			"inLanguage":          "en",
			"bookFormat":          "https://schema.org/EBook",
			"url":                 p.Abs(),
			"image":               s.URL + ogImage,
			"offers": map[string]any{
				"@type":         "Offer",
				"price":         "29.00",
				"priceCurrency": "USD",
				"url":           s.Store,
				"availability":  "https://schema.org/InStock",
			},
		}
	case p.Guide():
		d = map[string]any{
			"@type":            "Article",
			"headline":         p.Title,
			"description":      p.Description,
			"author":           person,
			"datePublished":    p.Date,
			"dateModified":     p.Modified(),
			"mainEntityOfPage": p.Abs(),
			"image":            p.ShareImage(),
			"inLanguage":       "en",
			"isPartOf":         map[string]any{"@type": "WebSite", "name": s.Name, "url": s.URL + "/"},
		}
	case p.Layout == "work":
		d = map[string]any{
			"@type":       "ProfessionalService",
			"name":        "Blackwell Systems",
			"description": p.Description,
			"url":         p.Abs(),
			"founder":     person,
			"areaServed":  "Worldwide",
			"sameAs":      []string{"https://blackwell-systems.com/"},
			"contactPoint": map[string]any{
				"@type":       "ContactPoint",
				"contactType": "sales",
				"email":       "dayna@blackwell-systems.com",
				"url":         "https://blackwell-systems.com/contact/",
			},
		}
	case p.URL == "/":
		d = map[string]any{
			"@type":       "WebSite",
			"name":        s.Name,
			"description": p.Description,
			"url":         s.URL + "/",
			"inLanguage":  "en",
		}
	default:
		d = map[string]any{
			"@type":       "WebPage",
			"name":        p.Title,
			"description": p.Description,
			"url":         p.Abs(),
			"isPartOf":    map[string]any{"@type": "WebSite", "name": s.Name, "url": s.URL + "/"},
		}
	}
	d["@context"] = "https://schema.org"
	b, err := json.MarshalIndent(d, "", "  ") // escapes <, >, and & for a <script>
	if err != nil {
		return "", fmt.Errorf("json-ld: %w", err)
	}
	return template.JS(b), nil
}

// copyStatic copies the static files into out. Dotfiles are skipped.
func copyStatic(static, out string) error {
	err := filepath.WalkDir(static, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(static, file)
		if err != nil {
			return err
		}
		name := d.Name()
		if rel != "." && strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		dst := filepath.Join(out, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		return copyFile(file, dst)
	})
	if err != nil {
		return fmt.Errorf("copy static files: %w", err)
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
