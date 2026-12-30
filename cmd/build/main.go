// Command build renders golang-agents.com: the Markdown pages under
// content/, through the templates under templates/, into dist/, along
// with the files under static/, a sitemap, robots.txt, and an RSS feed.
// It then checks every internal link in the output.
//
// Run it from the repository root:
//
//	go run ./cmd/build
//
// Code excerpts come from the companion code, which -code names: the
// code/ directory of a clone of go-agents-book-code.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

func main() {
	var cfg config
	flag.StringVar(&cfg.content, "content", "content", "the Markdown pages")
	flag.StringVar(&cfg.templates, "templates", "templates", "the HTML templates")
	flag.StringVar(&cfg.static, "static", "static", "files copied as they are")
	flag.StringVar(&cfg.out, "out", "dist", "the output directory, replaced on each build")
	flag.StringVar(&cfg.code, "code", "../go-agents-book/code",
		"the companion code's code/ directory, for excerpts")
	flag.StringVar(&cfg.book, "book", "../go-agents-book/book/chapters",
		"the book's chapters, for the copy check; empty skips the check")
	flag.BoolVar(&cfg.drafts, "drafts", false,
		"build draft pages too, for review; never deploy such a build")
	flag.StringVar(&cfg.ogSpec, "og-spec", "",
		"write the share cards' descriptions as JSON to this file (- for stdout) and stop; tools/og renders them")
	flag.StringVar(&cfg.ogManifest, "og-manifest", "tools/og/manifest.json",
		"the share card renderer's manifest, to report cards that are out of date")
	flag.Parse()
	run := build
	if cfg.ogSpec != "" {
		run = shareSpec
	}
	if err := run(cfg); err != nil {
		fmt.Fprintln(os.Stderr, "build:", err)
		os.Exit(1)
	}
}

// config holds the build's directories.
type config struct {
	content, templates, static, out, code, book string
	drafts                                      bool   // build pages marked draft
	ogSpec                                      string // write the share cards' descriptions here, and build nothing
	ogManifest                                  string // tools/og's manifest of rendered cards
}

// shareSpec writes the share cards' descriptions for tools/og. It reads
// only the pages' front matter and Markdown, so it needs no companion
// code and runs in a moment.
func shareSpec(cfg config) error {
	pages, _, err := loadPages(cfg.content, cfg.drafts)
	if err != nil {
		return err
	}
	return writeShareSpec(cfg.ogSpec, shareCards(pages), pages)
}

// The site's fixed values.
const (
	siteURL  = "https://golang-agents.com"
	siteName = "AI Agents in Go"
	siteTag  = "Build AI agents with Go's standard library"
	author   = "Dayna Blackwell"
	ogImage  = "/og-v3.jpg"
	repoURL  = "https://github.com/blackwell-systems/go-agents-book-code"
	codeRef  = "v1.9" // the tag (or branch) code links point at: v1.9 fixed the tool scope check's body parsing
	storeURL = "https://blackwellsystems.gumroad.com/l/go-agents"
	// stdlibStoreURL sells The Go Standard Library.
	stdlibStoreURL = "https://blackwellsystems.gumroad.com/l/go-standard-library"
	// bundleStoreURL sells both released books together. The popup on
	// the book pages links to it until bundleEnds.
	bundleStoreURL = "https://blackwellsystems.gumroad.com/l/go-holiday-bundle"
	bundleEnds     = "2027-01-01T00:00:00-07:00"
	bundleEndsText = "December 31"
)

// section is one part of the site, with a directory under content/.
// Nav is the shorter name the header uses, when Title is too long, Art
// the illustration beside the section's introduction, and Icon its
// symbol in static/img/icons.svg.
type section struct {
	Dir, Title, Nav, Art, Icon string
}

// sections are the site's sections, in the order the nav lists them.
var sections = []section{
	{"basics", "Basics", "", "section-basics", "section-basics"},
	{"go", "Go in depth", "Go", "go-context", "section-go"},
	{"build", "Build", "", "section-build", "section-build"},
	{"production", "Production", "", "section-production", "section-production"},
	{"ecosystem", "Go ecosystem", "Ecosystem", "section-ecosystem", "section-ecosystem"},
	{"run", "Examples", "", "section-examples", "section-examples"},
	{"findings", "Research", "", "section-research", "section-research"},
}

// moved maps a section's old directory to its new one. The build writes
// a redirect page at the old one and at every page under it
// (writeRedirects), so links and search results that predate a rename
// keep working. Each entry points at a section's current directory,
// never at another old one.
var moved = []struct{ From, To string }{
	{"foundations", "basics"},
	{"loop", "basics"},
	{"patterns", "build"},
	{"design", "build"},
	{"examples", "run"},
	{"providers", "ecosystem"},
}

// movedPages are pages that left their section for another one. Their
// redirect pages are written after the sections', so they replace the
// section's guess at the same address.
var movedPages = []struct{ From, To string }{
	{"/loop/why-go/", "/ecosystem/why-go/"},
	{"/foundations/why-go/", "/ecosystem/why-go/"},
	{"/loop/streaming/", "/build/streaming/"},
	{"/foundations/streaming/", "/build/streaming/"},
	{"/basics/context/", "/go/context/"},
	{"/basics/errors/", "/go/errors/"},
	{"/basics/json-v2/", "/go/json-v2/"},
	{"/basics/http-client/", "/go/http-client/"},
	{"/basics/goroutines/", "/go/goroutines/"},
	{"/basics/iterators/", "/go/iterators/"},
	{"/basics/streams/", "/go/streams/"},
	{"/basics/commands-and-files/", "/go/commands-and-files/"},
}

func build(cfg config) error {
	diagramDir = filepath.Join(cfg.static, "img", "diagrams")
	if err := loadIcons(cfg.static); err != nil {
		return err
	}
	code, err := openCode(cfg.code)
	if err != nil {
		return err
	}
	pages, held, err := loadPages(cfg.content, cfg.drafts)
	if err != nil {
		return err
	}
	if cfg.book == "" {
		fmt.Fprintln(os.Stderr, "build: copy check skipped (-book is empty)")
	} else {
		runs, err := loadBook(cfg.book)
		if err != nil {
			return err
		}
		if err := checkCopy(runs, pages); err != nil {
			return err
		}
	}
	cards := shareCards(pages) // from the Markdown, before it renders
	if err := attachShareCards(cfg.static, cfg.ogManifest, cards, pages); err != nil {
		return err
	}
	ix := newPageIndex(pages, held)
	paths, err := sitePaths(pages, ix) // from the start page's Markdown, before it renders
	if err != nil {
		return err
	}
	md := newMarkdown(code, ix)
	for _, p := range pages {
		if err := p.render(md, code); err != nil {
			return err
		}
		if p.Layout == "glossary" {
			p.Body = glossaryCards(p.Body)
		}
	}
	site, err := newSite(pages, held, paths, cfg.static)
	if err != nil {
		return err
	}
	var used []string
	for _, p := range pages {
		if p.Art != "" {
			used = append(used, p.Art)
		}
	}
	for _, sec := range sections {
		used = append(used, sec.Art)
	}
	used = append(used, bodyArt...)
	if err := checkArt(cfg.static, used...); err != nil {
		return err
	}
	tmpl, err := loadTemplates(cfg.templates)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(cfg.out); err != nil {
		return fmt.Errorf("clear output: %w", err)
	}
	if err := copyStatic(cfg.static, cfg.out); err != nil {
		return err
	}
	for _, p := range pages {
		if err := writePage(cfg.out, tmpl, site, p); err != nil {
			return err
		}
	}
	if err := writeFeeds(cfg.out, site); err != nil {
		return err
	}
	if err := writeSearchIndex(cfg.out, site); err != nil {
		return err
	}
	if err := writeRedirects(cfg.out); err != nil {
		return err
	}
	n, err := checkLinks(cfg.out, code)
	if err != nil {
		return err
	}
	fmt.Printf("built %d pages into %s (%d drafts held back); %d internal links checked\n",
		len(pages), cfg.out, len(held), n)
	return nil
}
