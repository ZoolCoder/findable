package site

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"time"
)

// Skip lists the files a static build writes that are not pages of their own:
// the not-found page and the SPA fallback.
var Skip = []string{"404.html", "200.html"}

// LoadDir reads a built site from dir. Every .html file is a page; dir/a.html
// and dir/a/index.html are both served as /a. When a site holds both, the file
// a.html is the page and the directory index is listed in Site.Shadowed.
func LoadDir(dir string, base *url.URL) (Site, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return Site{}, fmt.Errorf("read %s: %w", dir, err)
	}
	defer func() { _ = root.Close() }()
	s := Site{Base: base, Failed: map[string]string{}, Shadowed: map[string]string{}, Files: map[string]bool{}}
	s.Robots = cutRobots(readFile(root, "robots.txt"))
	s.LLMs = readFile(root, "llms.txt")
	s.LLMsFull = readFile(root, "llms-full.txt")
	s.Sitemap = dirSitemap(root, base, ParseRobots(s.Robots.Body).Sitemaps)

	// at is where each path's page stands in s.Pages until they are sorted.
	at := map[string]int{}
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() || slices.Contains(Skip, path.Base(name)) {
			return err
		}
		if !strings.HasSuffix(name, ".html") {
			s.Files[escapeControls("/"+name)] = true
			return nil
		}
		b, err := root.ReadFile(name)
		if err != nil {
			return err
		}
		page, err := Parse(bytes.NewReader(b), CleanPath("/"+name))
		if err != nil {
			s.Failed[servedPath(name)] = "could not be parsed: " + short(err.Error())
			return nil
		}
		page.Served = servedPath(name)
		s.addFilePage(at, page, name)
		return nil
	})
	slices.SortFunc(s.Pages, func(a, b Page) int { return strings.Compare(a.Path, b.Path) })
	return s, err
}

// addFilePage adds the page read from file name, keeping only one page per
// path: a.html wins over a/index.html.
func (s *Site) addFilePage(at map[string]int, page Page, name string) {
	i, found := at[page.Path]
	if !found {
		at[page.Path] = len(s.Pages)
		s.Pages = append(s.Pages, page)
		return
	}
	if strings.HasSuffix(name, "/index.html") {
		s.Shadowed[page.Path] = page.Served
		return
	}
	s.Shadowed[page.Path] = s.Pages[i].Served
	s.Pages[i] = page
}

// servedPath is the path a static server answers for the file name:
// blog/post/index.html is the directory /blog/post/.
func servedPath(name string) string {
	if name == "index.html" {
		return "/"
	}
	if dir, ok := strings.CutSuffix(name, "/index.html"); ok {
		return "/" + dir + "/"
	}
	return "/" + name
}

func readFile(root *os.Root, name string) File {
	b, err := root.ReadFile(name)
	if err != nil {
		return File{}
	}
	return File{Found: true, Body: string(b)}
}

// dirSitemap reads the sitemaps robots.txt names, or sitemap.xml when it
// names none, and for an index each child sitemap the build wrote next to it.
func dirSitemap(root *os.Root, base *url.URL, named []string) Sitemap {
	roots, optional := named, false
	if len(roots) == 0 {
		roots, optional = []string{"sitemap.xml"}, true
	}
	return collectSitemap(roots, optional, func(loc string) ([]byte, error) {
		name := strings.TrimPrefix(loc, "/")
		if u, err := url.Parse(loc); err == nil && u.Host != "" {
			if !sameHost(u.Host, base.Host) {
				return nil, errors.New("it is on another host")
			}
			name = strings.TrimPrefix(u.Path, "/")
		}
		b, err := root.ReadFile(name)
		// collectSitemap names the sitemap, quoted; the path error would
		// repeat it as written.
		if pathErr := (*fs.PathError)(nil); errors.As(err, &pathErr) {
			err = pathErr.Err
		}
		return b, err
	})
}

const (
	maxSitemapFiles = 50
	maxSitemapURLs  = 50000
	// maxSitemapErrors is how many sitemaps that could not be read are
	// named: an index may list fifty that all fail.
	maxSitemapErrors = 5
	// maxSitemapDepth is how deep a sitemap's elements may nest. The
	// protocol and its image, video and news extensions stay within five.
	maxSitemapDepth = 16
)

// collectSitemap flattens the sitemaps at roots and their children. With
// optional, a root that does not exist is Found false and no error: the
// default /sitemap.xml may simply be absent. Every other failure, and any
// limit that cut the read short, is reported in Err.
func collectSitemap(roots []string, optional bool, read func(string) ([]byte, error)) Sitemap {
	var (
		sm        Sitemap
		errs      []error
		truncated bool
	)
	unnamed := 0
	failed := func(err error) {
		if len(errs) < maxSitemapErrors {
			errs = append(errs, err)
			return
		}
		unnamed++
	}
	var queue []string
	queued := map[string]bool{}
	// An index may name far more sitemaps than are read: past the number a
	// sitemap may hold, the names are counted as more and not kept.
	more := false
	enqueue := func(locs ...string) {
		for _, loc := range locs {
			switch {
			case queued[loc]:
			case len(queued) >= maxSitemapURLs:
				more = true
			default:
				queued[loc] = true
				queue = append(queue, loc)
			}
		}
	}
	enqueue(roots...)
	filesRead := 0
	for len(queue) > 0 && filesRead < maxSitemapFiles && len(sm.URLs) < maxSitemapURLs {
		loc := queue[0]
		queue = queue[1:]
		filesRead++
		b, err := read(loc)
		if err != nil {
			missing := errors.Is(err, errNotFound) || errors.Is(err, fs.ErrNotExist)
			if !optional || !missing || !slices.Contains(roots, loc) {
				failed(fmt.Errorf("%s: %s", Quote(loc), cause(err)))
			}
			continue
		}
		sm.Found = true
		urls, children, badDates, err := parseSitemap(b)
		if err != nil {
			failed(fmt.Errorf("%s: %w", Quote(loc), err))
			continue
		}
		sm.BadDates = append(sm.BadDates, badDates[:min(len(badDates), maxSitemapURLs-len(sm.BadDates))]...)
		if room := maxSitemapURLs - len(sm.URLs); len(urls) > room {
			urls, truncated = urls[:room], true
		}
		sm.URLs = append(sm.URLs, urls...)
		enqueue(children...)
	}
	if unnamed > 0 {
		errs = append(errs, fmt.Errorf("%d more sitemaps could not be read", unnamed))
	}
	switch {
	case truncated:
		errs = append(errs, fmt.Errorf("more than %d URLs; the rest are ignored", maxSitemapURLs))
	case more:
		errs = append(errs, fmt.Errorf("stopped after %d sitemaps; more than %d left unread", filesRead, len(queue)))
	case len(queue) > 0:
		errs = append(errs, fmt.Errorf("stopped after %d sitemaps; %d left unread", filesRead, len(queue)))
	}
	if len(errs) > 0 {
		sm.Err = errors.Join(errs...).Error()
	}
	return sm
}

// maxFollowPaths bounds the paths a link-following crawl remembers, so a
// page of endless distinct links cannot exhaust memory. A variable so a test
// can lower it.
var maxFollowPaths = 50000

// maxSitemap caps a gzipped sitemap once unpacked: the protocol allows 50 MB.
const maxSitemap = 50 << 20

// sitemapCharset reads a sitemap declared as Latin-1 or ASCII, which every
// reader copes with. The protocol asks for UTF-8, so any other encoding is an
// error that says so.
func sitemapCharset(label string, in io.Reader) (io.Reader, error) {
	switch strings.ToLower(strings.TrimSpace(label)) {
	case "iso-8859-1", "latin1", "latin-1", "us-ascii", "ascii":
		b, err := io.ReadAll(in)
		if err != nil {
			return nil, err
		}
		var utf8 strings.Builder
		utf8.Grow(len(b))
		for _, c := range b {
			utf8.WriteRune(rune(c))
		}
		return strings.NewReader(utf8.String()), nil
	}
	return nil, errors.New("a sitemap must be UTF-8")
}

// parseSitemap reads the entries of a sitemap or a sitemap index one at a
// time and stops one past the number a sitemap may hold: a file of millions
// of empty entries is a few bytes each on disk and far more once decoded.
func parseSitemap(b []byte) (urls, children []string, badDates []SitemapDate, err error) {
	if bytes.HasPrefix(b, []byte{0x1f, 0x8b}) {
		if b, err = gunzip(b); err != nil {
			return nil, nil, nil, err
		}
	}
	dec := xml.NewDecoder(bytes.NewReader(b))
	// The decoder asks for a reader at every <?xml?> declaration it meets,
	// and each conversion reads the rest of the file and can double it.
	declared := false
	// encoding is why the declared encoding was refused. The decoder reports
	// it behind the label as the sitemap wrote it, at any length.
	var encoding error
	dec.CharsetReader = func(label string, in io.Reader) (io.Reader, error) {
		if declared {
			encoding = errors.New("the sitemap declares its encoding more than once")
			return nil, encoding
		}
		declared = true
		r, err := sitemapCharset(label, in)
		if err != nil {
			encoding = fmt.Errorf("its encoding is %s: %w", Quote(label), err)
		}
		return r, err
	}
	fail := func(err error) ([]string, []string, []SitemapDate, error) {
		switch {
		case encoding != nil:
			err = encoding
		case errors.Is(err, io.EOF):
			err = errors.New("it has no root element")
		default:
			// The decoder's errors repeat the sitemap's own text.
			err = errors.New(Quote(err.Error()))
		}
		return nil, nil, nil, err
	}
	root, err := sitemapRoot(dec)
	if err != nil {
		return fail(err)
	}
	switch root.Name.Local {
	case "urlset", "sitemapindex":
	default:
		return nil, nil, nil, fmt.Errorf("root element is %s, not <urlset> or <sitemapindex>", Quote("<"+root.Name.Local+">"))
	}
	// The depths are the root's 1, an entry's 2 and its <loc>'s 3. The
	// decoder keeps every open element, so the tokens are counted here and
	// nothing is handed to it to decode or skip as a whole.
	var (
		depth   = 1
		into    *[]string // where the open entry goes
		field   string    // the open <loc> or <lastmod> of that entry
		text    strings.Builder
		loc     string
		lastmod *string
	)
	for depth > 0 && len(urls) <= maxSitemapURLs && len(children) <= maxSitemapURLs {
		tok, err := dec.Token()
		if err != nil {
			return fail(err)
		}
		switch tok := tok.(type) {
		case xml.StartElement:
			if depth++; depth > maxSitemapDepth {
				return nil, nil, nil, fmt.Errorf("its elements are nested more than %d deep", maxSitemapDepth)
			}
			switch name := tok.Name.Local; {
			case depth == 2 && name == "url":
				into, loc, lastmod = &urls, "", nil
			case depth == 2 && name == "sitemap":
				into, loc, lastmod = &children, "", nil
			case depth == 3 && into != nil && (name == "loc" || name == "lastmod"):
				field = name
				text.Reset()
			}
		case xml.CharData:
			if depth == 3 && field != "" {
				text.Write(tok)
			}
		case xml.EndElement:
			switch {
			case depth == 3 && field == "loc":
				loc = strings.TrimSpace(text.String())
			case depth == 3 && field == "lastmod":
				lastmod = new(strings.TrimSpace(text.String()))
			case depth == 2 && into != nil:
				*into = append(*into, loc)
				if lastmod != nil && !w3cDatetime(*lastmod) {
					badDates = append(badDates, SitemapDate{Loc: loc, Value: *lastmod})
				}
				into = nil
			}
			if depth == 3 {
				field = ""
			}
			depth--
		}
	}
	return urls, children, badDates, nil
}

// sitemapRoot skips the prolog of an XML document.
func sitemapRoot(dec *xml.Decoder) (xml.StartElement, error) {
	for {
		tok, err := dec.Token()
		if err != nil {
			return xml.StartElement{}, err
		}
		if start, ok := tok.(xml.StartElement); ok {
			return start, nil
		}
	}
}

// w3cDatetime reports whether s is a date as the sitemap protocol writes
// one: a year, a month or a day, or a day with a time and a zone offset.
func w3cDatetime(s string) bool {
	for _, layout := range []string{"2006", "2006-01", "2006-01-02", "2006-01-02T15:04Z07:00", "2006-01-02T15:04:05Z07:00"} {
		if _, err := time.Parse(layout, s); err == nil {
			return true
		}
	}
	return false
}

func gunzip(b []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	out, err := io.ReadAll(io.LimitReader(zr, maxSitemap+1))
	if err != nil {
		return nil, fmt.Errorf("gzip: %w", err)
	}
	if len(out) > maxSitemap {
		return nil, fmt.Errorf("unpacks to more than %d MB", maxSitemap>>20)
	}
	return out, nil
}

// Crawler reads a live site over HTTP. It stays on the site's host: a
// redirect or a sitemap that points elsewhere is reported, never followed.
type Crawler struct {
	Client    *http.Client
	UserAgent string
	// Max caps the pages fetched.
	Max int
	// Workers is how many pages are fetched at once.
	Workers int
}

const (
	maxBody = 5 << 20
	// MaxRobots is how much of robots.txt is read: RFC 9309 asks a crawler
	// for at least 500 KiB, and Google ignores what comes after.
	MaxRobots    = 500 << 10
	maxRedirects = 5
	// attemptsPerPage times Max, plus the sitemap's entries, bounds the
	// requests a crawl makes for pages.
	attemptsPerPage = 4
	// robotsToken is the product token findable obeys in robots.txt.
	robotsToken = "findable"
)

// Crawl reads robots.txt, llms.txt and the sitemap at base, then each page
// the sitemap lists on this host. With no sitemap it follows links from the
// home page instead. Pages robots.txt keeps findable out of are skipped.
func (c Crawler) Crawl(ctx context.Context, base *url.URL) (Site, error) {
	client := c.Client
	// robots.txt is read before any rule exists.
	c.Client = sameHostClient(client, base, AgentRules{})
	c.Max = cmpOr(c.Max, 300)
	c.Workers = cmpOr(c.Workers, 4)
	s := Site{Base: base, Live: true, Failed: map[string]string{}, Hops: map[string][]Hop{}, Files: map[string]bool{}}

	robots, err := c.fetch(ctx, s.URL("/robots.txt"), MaxRobots)
	if err != nil && !errors.Is(err, errNotFound) {
		if ctx.Err() != nil {
			return Site{}, fmt.Errorf("crawl %s: %w", base, ctx.Err())
		}
		return Site{}, fmt.Errorf("reach %s: %s", s.URL("/robots.txt"), cause(err))
	}
	s.Robots = cutRobots(robots)
	parsed := ParseRobots(s.Robots.Body)
	rules := parsed.For(robotsToken)
	c.Client = sameHostClient(client, base, rules)
	s.LLMs, _ = c.read(ctx, s.URL("/llms.txt"), maxBody)
	s.LLMsFull, _ = c.read(ctx, s.URL("/llms-full.txt"), maxBody)
	roots, optional := parsed.Sitemaps, false
	if len(roots) == 0 {
		roots, optional = []string{s.URL("/sitemap.xml")}, true
	}
	s.Sitemap = collectSitemap(roots, optional, func(loc string) ([]byte, error) {
		u, err := url.Parse(loc)
		if err != nil || !sameHost(u.Host, base.Host) {
			return nil, fmt.Errorf("it is not on %s; findable reads sitemaps on the site's own host only", base.Host)
		}
		f, err := c.read(ctx, loc, maxSitemap)
		return []byte(f.Body), err
	})

	var queue []fetch
	seen := map[string]bool{}
	for _, u := range s.Sitemap.URLs {
		abs := s.resolveURL("/", u)
		if abs == nil {
			continue
		}
		// Files (PDFs, images) are valid sitemap entries, not pages to read.
		if p := CleanPath(abs.Path); !seen[p] && !LooksLikeFile(p) {
			seen[p] = true
			queue = append(queue, fetch{path: p, url: u, raw: requestPath(abs)})
		}
	}
	if len(queue) == 0 {
		queue = []fetch{{path: "/", url: s.URL("/")}}
	}
	c.pages(ctx, &s, rules, queue, len(s.Sitemap.URLs) == 0)
	if err := ctx.Err(); err != nil {
		return Site{}, fmt.Errorf("crawl %s: %w", base, err)
	}
	slices.SortFunc(s.Pages, func(a, b Page) int { return strings.Compare(a.Path, b.Path) })
	slices.Sort(s.Skipped)
	return s, nil
}

// sameHostClient copies client (a default one when nil) so that it follows
// at most maxRedirects redirects and never one to another host: the
// redirect response comes back instead, and the crawl reports it. A redirect
// to a path rules disallow is not followed either.
func sameHostClient(client *http.Client, base *url.URL, rules AgentRules) *http.Client {
	c := http.Client{Timeout: 20 * time.Second}
	if client != nil {
		c = *client
	}
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > maxRedirects || !sameHost(req.URL.Host, base.Host) || !rules.Allowed(requestPath(req.URL)) {
			return http.ErrUseLastResponse
		}
		return nil
	}
	return &c
}

// fetch is a page to read: its path on the site, the URL as listed and the
// path and query as requested, which robots.txt rules are tested against.
// raw is empty for the home page queued by default.
type fetch struct{ path, url, raw string }

// pages fetches the queue, and with follow also every same-site link the
// pages carry, until Max. A page that does not answer 200 with HTML goes in
// s.Failed with the reason.
func (c Crawler) pages(ctx context.Context, s *Site, rules AgentRules, queue []fetch, follow bool) {
	var mu sync.Mutex
	seen := map[string]bool{}
	capped := false
	for _, f := range queue {
		seen[f.path] = true
	}
	// Pages that fail never count towards Max, so the requests are budgeted
	// separately: a site of dead links or endless redirects cannot hold the
	// crawl.
	attempts, budget := 0, c.Max*attemptsPerPage+len(queue)
	for len(queue) > 0 && len(s.Pages) < c.Max && attempts < budget && ctx.Err() == nil {
		var batch []fetch
		// Passing over a page robots.txt disallows costs no request, and a
		// long robots.txt makes each one slow: an interrupt ends that too.
		for len(queue) > 0 && len(batch) < min(c.Workers, c.Max-len(s.Pages), budget-attempts) && ctx.Err() == nil {
			f := queue[0]
			queue = queue[1:]
			if rules.Allowed(cmp.Or(f.raw, f.path)) {
				batch = append(batch, f)
			} else {
				s.Skipped = append(s.Skipped, f.path)
			}
		}
		attempts += len(batch)
		var wg sync.WaitGroup
		for _, f := range batch {
			wg.Go(func() {
				r := c.page(ctx, f, rules)
				mu.Lock()
				defer mu.Unlock()
				if len(r.hops) > 1 {
					s.Hops[f.path] = r.hops
				}
				if r.disallowed {
					s.Skipped = append(s.Skipped, f.path)
					return
				}
				if r.file {
					s.Files[f.path] = true
					return
				}
				if r.why != "" {
					s.Failed[f.path] = r.why
					// A same-host redirect to another page: read that page.
					if r.final != "" && !seen[r.final] {
						if len(seen) >= maxFollowPaths {
							capped = true
							return
						}
						seen[r.final] = true
						queue = append(queue, fetch{path: r.final, url: s.asWritten(r.finalURL), raw: r.finalRaw})
					}
					return
				}
				page := r.page
				s.Pages = append(s.Pages, page)
				// The canonical is the URL search engines index, so its
				// status matters even when nothing else leads there.
				if abs := s.resolveOn(page, page.Canonical); abs != nil {
					if lp := CleanPath(abs.Path); !seen[lp] && !LooksLikeFile(lp) {
						if len(seen) >= maxFollowPaths {
							capped = true
						} else {
							seen[lp] = true
							queue = append(queue, fetch{path: lp, url: s.asWritten(abs), raw: requestPath(abs)})
						}
					}
				}
				if !follow {
					return
				}
				for _, href := range page.Links {
					abs := s.resolveOn(page, href)
					if abs == nil {
						continue
					}
					lp := CleanPath(abs.Path)
					if seen[lp] || LooksLikeFile(lp) {
						continue
					}
					if len(seen) >= maxFollowPaths {
						capped = true
						continue
					}
					seen[lp] = true
					// The fetch drops the query, so robots.txt is tested on the same URL.
					noQuery := *abs
					noQuery.RawQuery = ""
					queue = append(queue, fetch{path: lp, url: s.asWritten(abs), raw: requestPath(&noQuery)})
				}
			})
		}
		wg.Wait()
	}
	s.Truncated = capped || len(queue) > 0
}

// fetched is what reading one URL gave: the page on success, else why it
// could not be read and, for a same-host redirect to another page, the path
// it led to. hops is the redirect chain, when the client followed one.
type fetched struct {
	page  Page
	final string
	// finalURL is the URL the final response came from, requested again
	// as it is: the server may not answer its clean path.
	finalURL *url.URL
	// finalRaw is the path as the final response was requested, which
	// robots.txt rules are tested against when that page is fetched.
	finalRaw string
	hops     []Hop
	why      string
	// file is set when the URL answers 200 with a file that is not HTML.
	file bool
	// disallowed is set when the page redirects to a path robots.txt keeps
	// findable out of: the page is skipped, not failed.
	disallowed bool
}

func (c Crawler) page(ctx context.Context, f fetch, rules AgentRules) fetched {
	resp, err := c.get(ctx, f.url)
	if err != nil {
		return fetched{why: "did not answer: " + cause(err)}
	}
	defer func() { _ = resp.Body.Close() }()
	r := fetched{hops: hops(resp)}
	if loc := resp.Header.Get("Location"); resp.StatusCode >= 300 && resp.StatusCode < 400 {
		if next, err := resp.Request.URL.Parse(loc); err == nil && sameHost(next.Host, resp.Request.URL.Host) && !rules.Allowed(requestPath(next)) {
			r.why, r.disallowed = fmt.Sprintf("redirects (%d) to %s, which robots.txt disallows", resp.StatusCode, Quote(loc)), true
			return r
		}
		r.why = fmt.Sprintf("redirects (%d) to %s, off the site or past %d hops", resp.StatusCode, Quote(loc), maxRedirects)
		return r
	}
	if resp.StatusCode != http.StatusOK {
		r.why = fmt.Sprintf("answers %d", resp.StatusCode)
		return r
	}
	if got := CleanPath(resp.Request.URL.Path); got != f.path {
		r.final, r.finalURL, r.finalRaw, r.why = got, resp.Request.URL, requestPath(resp.Request.URL), "redirects to "+Quote(got)
		return r
	}
	if !strings.Contains(resp.Header.Get("Content-Type"), "html") {
		// A document, a feed or a calendar file a page links to is not a
		// page that failed. Without an extension, it was meant as a page.
		r.file = path.Ext(f.path) != ""
		r.why = "is not HTML (" + Quote(resp.Header.Get("Content-Type")) + ")"
		return r
	}
	page, err := Parse(io.LimitReader(resp.Body, maxBody), f.path)
	if err != nil {
		r.why = "does not parse: " + cause(sent{err})
		return r
	}
	page.Served = escapeControls(resp.Request.URL.Path)
	page.XRobots = robotsHeader(resp.Header.Values("X-Robots-Tag"))
	served := *resp.Request.URL
	served.Fragment = ""
	page.URL = served.String()
	page.Redirects = redirectCodes(r.hops)
	r.page = page
	return r
}

// hops lists the responses from the URL requested to resp, first first: every
// redirect the client followed and the response that ended the chain.
// CleanPath hides a redirect that only adds or drops a trailing slash, so
// this is the only record of it.
func hops(resp *http.Response) []Hop {
	chain := []Hop{{URL: resp.Request.URL.String(), Code: resp.StatusCode}}
	for r := resp.Request.Response; r != nil; r = r.Request.Response {
		chain = append([]Hop{{URL: r.Request.URL.String(), Code: r.StatusCode}}, chain...)
	}
	return chain
}

// redirectCodes are the statuses of the redirects in a chain, the final
// response left out.
func redirectCodes(chain []Hop) []int {
	var codes []int
	for _, h := range chain[:len(chain)-1] {
		codes = append(codes, h.Code)
	}
	return codes
}

var errNotFound = errors.New("not found")

// sent is an error from the exchange with the site. The client words it
// partly as the server chose: the names in a certificate, a status line.
type sent struct{ error }

func (e sent) Unwrap() error { return e.error }

// cause is why a request failed, cut. What came from the exchange is quoted
// as the site's own text, without the address a client error repeats: the
// message names the address already.
func cause(err error) string {
	var theirs sent
	if !errors.As(err, &theirs) {
		return short(err.Error())
	}
	err = theirs.error
	if client := (*url.Error)(nil); errors.As(err, &client) {
		err = client.Err
	}
	return Quote(err.Error())
}

// cutRobots keeps the whole lines of the first MaxRobots bytes: half a rule
// is another rule.
func cutRobots(f File) File {
	if len(f.Body) <= MaxRobots {
		return f
	}
	f.Body, f.Cut = f.Body[:strings.LastIndexByte(f.Body[:MaxRobots+1], '\n')+1], true
	return f
}

// read reads a text file of at most limit bytes; a larger one is an error.
func (c Crawler) read(ctx context.Context, u string, limit int64) (File, error) {
	f, err := c.fetch(ctx, u, limit)
	if err != nil {
		return File{}, err
	}
	if int64(len(f.Body)) > limit {
		return File{}, fmt.Errorf("larger than %d MB", limit>>20)
	}
	return f, nil
}

// fetch reads a text file up to one byte past limit, which is how the caller
// tells a file that is larger. A 5xx or 429 answer is an error, not a missing
// file: RFC 9309 treats an unreachable robots.txt as disallowing everything,
// so the crawl must not go on as if there were none. The error does not name
// u: a sitemap's address is the site's own text, and the caller quotes it.
func (c Crawler) fetch(ctx context.Context, u string, limit int64) (File, error) {
	resp, err := c.get(ctx, u)
	if err != nil {
		return File{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
		return File{}, fmt.Errorf("unreachable (%d)", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return File{}, fmt.Errorf("%w (%d)", errNotFound, resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return File{}, sent{err}
	}
	// A single-page app answers 200 with its HTML shell for any path: that
	// is not a robots.txt or a sitemap.
	if strings.Contains(resp.Header.Get("Content-Type"), "text/html") && !strings.HasSuffix(u, ".html") {
		return File{}, fmt.Errorf("%w (an HTML page answered)", errNotFound)
	}
	return File{Found: true, Body: string(b)}, nil
}

func (c Crawler) get(ctx context.Context, u string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.UserAgent)
	resp, err := c.Client.Do(req)
	if err != nil {
		return nil, sent{err}
	}
	return resp, nil
}

// assetExtensions are the file types a site links to that are not pages. A
// dotted page name such as /docs/v2.0 is not among them.
var assetExtensions = []string{
	".pdf", ".png", ".jpg", ".jpeg", ".gif", ".webp", ".avif", ".svg", ".ico",
	".css", ".js", ".json", ".xml", ".txt", ".zip", ".gz", ".mp4", ".webm",
	".mp3", ".woff", ".woff2", ".csv", ".map", ".wasm",
}

// LooksLikeFile reports whether a path names a file (an image, a PDF) rather
// than a page.
func LooksLikeFile(p string) bool {
	return slices.Contains(assetExtensions, strings.ToLower(path.Ext(p)))
}

func cmpOr(v, def int) int {
	if v > 0 {
		return v
	}
	return def
}
