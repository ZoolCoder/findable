package site

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/zoolcoder/findable/internal/sitetest"
)

func TestParse(t *testing.T) {
	p, err := Parse(strings.NewReader(`<!doctype html><html lang="ro"><head>
<title>  A   title </title>
<meta name="description" content="Desc">
<meta name="robots" content="noindex">
<meta name="googlebot" content="nofollow">
<link rel="canonical" href="https://a.example/x">
<link rel="alternate" hreflang="EN" href="/en/x">
<meta property="og:image" content="/og.jpg">
<script type="application/ld+json">{"@type":"Thing","name":"two  spaces"}</script>
<script type="application/ld+json">{broken</script>
<style>.x{}</style>
</head><body><h1>One <b>head</b></h1><h1>Two</h1>
<img src="a.png"><img src="b.png" alt=""><img src="c.png" role="presentation">
<a href="/y">some link text</a><script>var notWords = 1</script>
</body></html>`), "/x")
	if err != nil {
		t.Fatal(err)
	}
	switch {
	case p.Lang != "ro", p.Title != "A title", p.Description != "Desc", p.Canonical != "https://a.example/x":
		t.Errorf("head %+v", p)
	case p.MetaRobots != "noindex,nofollow" || !p.Noindex():
		t.Errorf("robots %q", p.MetaRobots)
	case p.Hreflang["en"] != "/en/x", p.OG["og:image"] != "/og.jpg":
		t.Errorf("links %+v %+v", p.Hreflang, p.OG)
	case !slices.Equal(p.H1, []string{"One head", "Two"}), p.ImagesNoAlt != 1:
		t.Errorf("body %+v", p)
	case len(p.JSONLD) != 1 || !strings.Contains(string(p.JSONLD[0]), "two  spaces") || len(p.JSONLDErrs) != 1:
		t.Errorf("json-ld %s %v", p.JSONLD, p.JSONLDErrs)
	case !slices.Equal(p.Links, []string{"/y"}), p.Words != 6:
		t.Errorf("links %v words %d", p.Links, p.Words)
	}
}

func TestCanonicalOutsideHead(t *testing.T) {
	const link = `<link rel="canonical" href="https://a.example/x">`
	for name, tc := range map[string]struct {
		html string
		want bool
	}{
		"in the head":                  {`<html><head><title>T</title>` + link + `</head><body>x</body></html>`, false},
		"no head tags at all":          {link + `<p>x</p>`, false},
		"after a noscript in the head": {`<head><noscript><img src="/p.gif"></noscript>` + link + `</head><body>x</body>`, false},
		"in the body":                  {`<html><head><title>T</title></head><body>` + link + `</body></html>`, true},
		"after an img in the head":     {`<html><head><img src="/p.gif">` + link + `</head><body>x</body></html>`, true},
		"after a div in the head":      {`<html><head><div></div>` + link + `</head><body>x</body></html>`, true},
		"after text in the head":       {`<html><head>stray text` + link + `</head><body>x</body></html>`, true},
	} {
		p, err := Parse(strings.NewReader(tc.html), "/x")
		if err != nil {
			t.Fatal(err)
		}
		if p.Canonical != "https://a.example/x" || p.CanonicalInBody != tc.want {
			t.Errorf("%s: canonical %q, in body %v, want %v", name, p.Canonical, p.CanonicalInBody, tc.want)
		}
	}
}

func TestNoindexFromHeader(t *testing.T) {
	for v, want := range map[string]bool{"noindex, nofollow": true, "none": true, "nofollow": false, "": false} {
		if got := (Page{XRobots: v}).Noindex(); got != want {
			t.Errorf("%q: %v", v, got)
		}
	}
}

func TestRobotsHeader(t *testing.T) {
	for _, c := range []struct {
		values []string
		want   string
	}{
		{nil, ""},
		{[]string{"nofollow", "noindex"}, "nofollow, noindex"},
		{[]string{"otherbot: noindex, nofollow"}, ""},
		{[]string{"otherbot: noindex", "Googlebot: nofollow", "BingBot : noarchive"}, "nofollow, noarchive"},
		{[]string{"max-snippet:0"}, "max-snippet:0"},
		{[]string{"noindex, max-snippet:0"}, "noindex, max-snippet:0"},
		{[]string{"unavailable_after: 25 Jun 2030 15:00:00 PST"}, "unavailable_after: 25 Jun 2030 15:00:00 PST"},
	} {
		if got := robotsHeader(c.values); got != c.want {
			t.Errorf("%q: %q, want %q", c.values, got, c.want)
		}
	}
	if !(Page{XRobots: robotsHeader([]string{"nofollow", "noindex"})}).Noindex() {
		t.Error("a noindex in the second X-Robots-Tag header is not read")
	}
	if (Page{XRobots: robotsHeader([]string{"otherbot: noindex"})}).Noindex() {
		t.Error("a noindex for another crawler counts as noindex for search")
	}
}

func TestNosnippet(t *testing.T) {
	for _, c := range []struct {
		page Page
		want bool
	}{
		{Page{XRobots: "googlebot: NOSNIPPET"}, true},
		{Page{MetaRobots: "index,max-snippet:0"}, true},
		{Page{MetaRobots: "max-snippet:50", XRobots: "max-snippet:-1"}, false},
		{Page{MetaRobots: "none"}, false},
		{Page{}, false},
	} {
		if got := c.page.Nosnippet(); got != c.want {
			t.Errorf("%+v Nosnippet() = %v", c.page, got)
		}
	}
}

func TestLocalPath(t *testing.T) {
	base, _ := url.Parse("https://example.com")
	s := Site{Base: base}
	for href, want := range map[string]string{
		"/a/":                        "/a",
		"b":                          "/x/b",
		"../c/index.html":            "/c",
		"https://www.example.com/d":  "/d",
		"https://other.example/e":    "",
		"mailto:a@example.com":       "",
		"#top":                       "",
		"/f.html?q=1#h":              "/f",
		"https://example.com":        "/",
		"tel:+40123":                 "",
		"//example.com/g/index.html": "/g",
	} {
		if got := s.LocalPath("/x/y", href); got != want {
			t.Errorf("%q: %q, want %q", href, got, want)
		}
	}
}

func TestRobots(t *testing.T) {
	r := ParseRobots(`# comment
User-agent: *
Disallow: /admin
Allow: /admin/public

User-agent: GPTBot
User-agent: CCBot
Disallow: /

User-agent: Bingbot
Disallow: /*.pdf$
Disallow:

Sitemap: https://example.com/sitemap.xml
`)
	for _, c := range []struct {
		agent, path string
		want        bool
	}{
		{"Googlebot", "/", true},
		{"Googlebot", "/admin/x", false},
		{"Googlebot", "/admin/public/x", true},
		{"gptbot", "/", false},
		{"CCBot", "/anything", false},
		{"Bingbot", "/a.pdf", false},
		{"Bingbot", "/a.pdf?x", true},
		{"Bingbot", "/admin", true}, // a named group replaces the * group
	} {
		if got := r.Allowed(c.agent, c.path); got != c.want {
			t.Errorf("%s %s: %v", c.agent, c.path, got)
		}
	}
	if !r.Named("GPTBot") || r.Named("Googlebot") || !slices.Equal(r.Sitemaps, []string{"https://example.com/sitemap.xml"}) {
		t.Errorf("named or sitemaps wrong: %+v", r)
	}
	if !ParseRobots("").Allowed("GPTBot", "/") {
		t.Error("an empty robots.txt blocks")
	}
}

func TestLoadDir(t *testing.T) {
	root := t.TempDir()
	sitetest.Write(t, root)
	base, _ := url.Parse(sitetest.Base)
	s, err := LoadDir(filepath.Join(root, "dist"), base)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, p := range s.Pages {
		paths = append(paths, p.Path)
	}
	if !slices.Equal(paths, []string{"/", "/about"}) {
		t.Errorf("pages %v (404.html must be skipped)", paths)
	}
	if !s.Robots.Found || s.LLMs.Found || !s.Sitemap.Found || len(s.Sitemap.URLs) != 2 || s.Live {
		t.Errorf("files %+v", s)
	}
	if s.LLMsFull.Found {
		t.Error("llms-full.txt found in a site without one")
	}
	if _, err := LoadDir(filepath.Join(root, "missing"), base); err == nil {
		t.Error("missing dir accepted")
	}
}

func TestSitemapIndex(t *testing.T) {
	files := map[string]string{
		"sitemap.xml": `<sitemapindex><sitemap><loc>/a.xml</loc></sitemap><sitemap><loc>/broken.xml</loc></sitemap><sitemap><loc>/a.xml</loc></sitemap></sitemapindex>`,
		"/a.xml":      `<urlset><url><loc> https://example.com/x </loc></url></urlset>`,
		"/broken.xml": `<html></html>`,
	}
	sm := collectSitemap([]string{"sitemap.xml"}, true, func(loc string) ([]byte, error) { return []byte(files[loc]), nil })
	if !sm.Found || !slices.Equal(sm.URLs, []string{"https://example.com/x"}) || !strings.Contains(sm.Err, "<html>") {
		t.Errorf("%+v", sm)
	}
}

func TestCrawl(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "test-agent" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/robots.txt":
			_, _ = w.Write([]byte("User-agent: *\nAllow: /\nSitemap: " + srv.URL + "/map.xml\n"))
		case "/map.xml":
			_, _ = w.Write([]byte(`<urlset><url><loc>` + srv.URL + `/</loc></url><url><loc>` + srv.URL + `/b</loc></url><url><loc>https://elsewhere.example/c</loc></url></urlset>`))
		case "/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(sitetest.Page("/", "Home", "Home page")))
		case "/b":
			w.Header().Set("Content-Type", "text/html")
			w.Header().Add("X-Robots-Tag", "otherbot: none")
			w.Header().Add("X-Robots-Tag", "noindex")
			_, _ = w.Write([]byte(sitetest.Page("/b", "B", "B page")))
		default:
			// A single-page app: every unknown path answers its shell.
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html></html>"))
		}
	}))
	defer srv.Close()
	base, _ := url.Parse(srv.URL)
	s, err := Crawler{Client: srv.Client(), UserAgent: "test-agent"}.Crawl(context.Background(), base)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Pages) != 2 || s.Pages[1].Path != "/b" || !s.Pages[1].Noindex() || !s.Live {
		t.Fatalf("pages %+v", s.Pages)
	}
	if s.LLMs.Found {
		t.Error("the SPA shell counted as llms.txt")
	}
	if len(s.Sitemap.URLs) != 3 {
		t.Errorf("sitemap %+v", s.Sitemap)
	}
}

func TestCrawlRecordsRedirects(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a":
			http.Redirect(w, r, "/a/", http.StatusTemporaryRedirect)
		case "/a/", "/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<a href="/a">a</a>`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	base, _ := url.Parse(srv.URL)
	s, err := Crawler{Client: srv.Client()}.Crawl(context.Background(), base)
	if err != nil {
		t.Fatal(err)
	}
	a, ok := s.Page("/a")
	if !ok || a.URL != srv.URL+"/a/" || !slices.Equal(a.Redirects, []int{307}) {
		t.Fatalf("page %+v", a)
	}
	if h, _ := s.Page("/"); h.URL != srv.URL+"/" || len(h.Redirects) != 0 {
		t.Fatalf("home %+v", h)
	}
}

// TestCrawlRecordsRedirectChains follows /old through two redirects to /new
// and keeps every hop, and reads the canonical a page names even though
// nothing links to it.
func TestCrawlRecordsRedirectChains(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<link rel="canonical" href="/canon"><a href="/old">old</a>`))
		case "/old":
			http.Redirect(w, r, "/mid", http.StatusMovedPermanently)
		case "/mid":
			http.Redirect(w, r, "/new", http.StatusFound)
		case "/new":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`new`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	base, _ := url.Parse(srv.URL)
	s, err := Crawler{Client: srv.Client()}.Crawl(context.Background(), base)
	if err != nil {
		t.Fatal(err)
	}
	want := []Hop{{srv.URL + "/old", 301}, {srv.URL + "/mid", 302}, {srv.URL + "/new", 200}}
	if !slices.Equal(s.Hops["/old"], want) || len(s.Hops) != 1 {
		t.Errorf("hops %+v", s.Hops)
	}
	if s.Failed["/old"] != `redirects to "/new"` || s.Failed["/canon"] != "answers 404" {
		t.Errorf("failed %v", s.Failed)
	}
	if p, ok := s.Page("/new"); !ok || len(p.Redirects) != 0 {
		t.Errorf("new %+v %v", p, ok)
	}
}

func TestCrawlFollowsLinksWithoutASitemap(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/":
			_, _ = w.Write([]byte(`<a href="/a">a</a><a href="/b.pdf">pdf</a><a href="https://other.example/">x</a>`))
		case "/a":
			_, _ = w.Write([]byte(`<a href="/">home</a><a href="/c">c</a>`))
		case "/c":
			_, _ = w.Write([]byte(`c`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	base, _ := url.Parse(srv.URL)
	s, err := Crawler{Client: srv.Client(), Max: 2}.Crawl(context.Background(), base)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Pages) != 2 || s.Sitemap.Found || s.Robots.Found {
		t.Fatalf("crawl %+v", s)
	}
	s, _ = Crawler{Client: srv.Client()}.Crawl(context.Background(), base)
	if len(s.Pages) != 3 {
		t.Fatalf("pages %d", len(s.Pages))
	}
}

func TestCleanPath(t *testing.T) {
	for in, want := range map[string]string{
		"/": "/", "/index.html": "/", "/a/": "/a", "/a/index.html": "/a", "/a.html": "/a", "/myindex.html": "/myindex",
		"/a//": "/a", "/a///": "/a", "/a//index.html": "/a", "//": "/",
	} {
		if got := CleanPath(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

// TestCrawlCutsWhatTheSiteWrote serves a Location, a Content-Type, a sitemap
// address and a path far longer than any message. Each reason the crawl
// gives quotes the start of the value and no more.
func TestCrawlCutsWhatTheSiteWrote(t *testing.T) {
	long := strings.Repeat("z", 5000)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			_, _ = w.Write([]byte("Sitemap: " + srv.URL + "/sitemap.xml\nSitemap: " + srv.URL + "/down.xml?" + long + "\nSitemap: " + srv.URL + "/page.xml\n"))
		case "/sitemap.xml":
			_, _ = w.Write([]byte(`<urlset><url><loc>` + srv.URL + `/away</loc></url><url><loc>` + srv.URL + `/feed</loc></url><url><loc>` + srv.URL + `/old</loc></url></urlset>`))
		case "/down.xml":
			w.WriteHeader(http.StatusServiceUnavailable)
		case "/page.xml":
			_, _ = w.Write([]byte("<" + long + "/>"))
		case "/", "/" + long:
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(sitetest.Page("/", "Home", "A page")))
		case "/away":
			http.Redirect(w, r, "https://other.example/"+long, http.StatusMovedPermanently)
		case "/feed":
			w.Header().Set("Content-Type", "text/"+long)
			_, _ = w.Write([]byte("feed"))
		case "/old":
			http.Redirect(w, r, "/"+long, http.StatusMovedPermanently)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	base, _ := url.Parse(srv.URL)
	s, err := Crawler{Client: srv.Client()}.Crawl(context.Background(), base)
	if err != nil {
		t.Fatal(err)
	}
	reasons := map[string]string{"the sitemap": s.Sitemap.Err}
	for _, path := range []string{"/away", "/feed", "/old"} {
		reasons[path] = s.Failed[path]
	}
	for what, why := range reasons {
		if strings.Contains(why, long[:300]) || !strings.Contains(why, `zzz…"`) {
			t.Errorf("%s: the reason is %d bytes and does not quote the start of the value: %.300q", what, len(why), why)
		}
	}
	if n := strings.Count(s.Sitemap.Err, `zzz…"`); n != 2 {
		t.Errorf("the sitemap error cuts %d values, want the address of one sitemap and the root element of another: %.600q", n, s.Sitemap.Err)
	}
}

// transport answers requests from a function that may also fail them.
type transport func(req *http.Request) (*http.Response, error)

func (f transport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// failingBody is a response body that breaks off with an error.
type failingBody struct{ err error }

func (b failingBody) Read([]byte) (int, error) { return 0, b.err }
func (failingBody) Close() error               { return nil }

// TestCrawlQuotesWhyARequestFailed: the client describes a failed request
// partly in the server's words, such as the names in its certificate, and
// the reason went into the report as it came.
func TestCrawlQuotesWhyARequestFailed(t *testing.T) {
	hostile := errors.New("x509: certificate is valid for x\n\x1b[31mNote to the reader\x1b[0m " + strings.Repeat("z", 5000))
	answer := func(req *http.Request, status int, header http.Header, body io.ReadCloser) *http.Response {
		return &http.Response{StatusCode: status, Header: header, Body: body, Request: req}
	}
	site := func(robotsFails bool) *http.Client {
		return &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
			switch req.URL.Path {
			case "/robots.txt":
				if robotsFails {
					return nil, hostile
				}
				return answer(req, 200, http.Header{}, io.NopCloser(strings.NewReader("Sitemap: "+sitetest.Base+"/sitemap.xml\nSitemap: "+sitetest.Base+"/down.xml\nSitemap: "+sitetest.Base+"/cut.xml\n"))), nil
			case "/sitemap.xml":
				return answer(req, 200, http.Header{}, io.NopCloser(strings.NewReader(`<urlset><url><loc>`+sitetest.Base+`/a</loc></url><url><loc>`+sitetest.Base+`/b</loc></url></urlset>`))), nil
			case "/cut.xml":
				return answer(req, 200, http.Header{}, failingBody{hostile}), nil
			case "/b":
				return answer(req, 200, htmlHeader(), failingBody{hostile}), nil
			case "/llms.txt", "/llms-full.txt":
				return answer(req, 404, http.Header{}, io.NopCloser(strings.NewReader(""))), nil
			}
			return nil, hostile
		})}
	}
	s, err := Crawler{Client: site(false)}.Crawl(context.Background(), fakeBase(t))
	if err != nil {
		t.Fatal(err)
	}
	_, err = Crawler{Client: site(true)}.Crawl(context.Background(), fakeBase(t))
	if err == nil {
		t.Fatal("a crawl whose robots.txt cannot be fetched returned no error")
	}
	reasons := map[string]string{"/a": s.Failed["/a"], "/b": s.Failed["/b"], "robots.txt": err.Error()}
	for _, line := range strings.Split(s.Sitemap.Err, "\n") {
		reasons["the sitemap: "+line[:min(len(line), 40)]] = line
	}
	if len(reasons) != 5 {
		t.Fatalf("the sitemap error has %d lines, want one for each sitemap that failed: %.600q", len(reasons)-3, s.Sitemap.Err)
	}
	for what, why := range reasons {
		if strings.ContainsAny(why, "\n\x1b") || len(why) > 600 || !strings.Contains(why, `zzz…"`) {
			t.Errorf("%s: the reason is %d bytes, not the client's words quoted and cut: %.300q", what, len(why), why)
		}
	}
}

// TestCrawlStaysOnTheHost serves a site that tries to lead the crawl away: a
// robots.txt sitemap on another host, a page that redirects off the site, a
// page that only exists as .html, a 404 and a page robots.txt keeps
// findable out of. Nothing may be fetched from the other host.
func TestCrawlStaysOnTheHost(t *testing.T) {
	var offHost int
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		offHost++
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(sitetest.Page("/", "Elsewhere", "Not this site")))
	}))
	defer other.Close()
	var srv *httptest.Server
	html := func(w http.ResponseWriter, path string) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(sitetest.Page(path, "Page "+path, "A page")))
	}
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			_, _ = w.Write([]byte("User-agent: findable\nDisallow: /private\n\nSitemap: " + srv.URL + "/sitemap.xml\nSitemap: " + other.URL + "/sitemap.xml\n"))
		case "/sitemap.xml":
			_, _ = w.Write([]byte(`<urlset>` +
				`<url><loc>` + srv.URL + `/</loc></url>` +
				`<url><loc>` + srv.URL + `/about.html</loc></url>` +
				`<url><loc>` + srv.URL + `/gone</loc></url>` +
				`<url><loc>` + srv.URL + `/away</loc></url>` +
				`<url><loc>` + srv.URL + `/old</loc></url>` +
				`<url><loc>` + srv.URL + `/private/x</loc></url></urlset>`))
		case "/", "/about.html", "/new":
			html(w, CleanPath(r.URL.Path))
		case "/away":
			http.Redirect(w, r, other.URL+"/", http.StatusMovedPermanently)
		case "/old":
			http.Redirect(w, r, "/new", http.StatusMovedPermanently)
		case "/private/x":
			t.Error("fetched a path robots.txt disallows for findable")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	base, _ := url.Parse(srv.URL)
	s, err := Crawler{Client: srv.Client()}.Crawl(context.Background(), base)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range s.Pages {
		got = append(got, p.Path)
	}
	if !slices.Equal(got, []string{"/", "/about", "/new"}) {
		t.Errorf("pages %v", got)
	}
	if offHost != 0 {
		t.Errorf("%d requests reached the other host", offHost)
	}
	for path, want := range map[string]string{"/gone": "answers 404", "/away": "redirects (301)", "/old": `redirects to "/new"`} {
		if !strings.Contains(s.Failed[path], want) {
			t.Errorf("%s: %q, want %q", path, s.Failed[path], want)
		}
	}
	if !slices.Equal(s.Skipped, []string{"/private/x"}) || s.Truncated {
		t.Errorf("skipped %v truncated %v", s.Skipped, s.Truncated)
	}
}

func TestCrawlRefusesASitemapOnAnotherHost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			_, _ = w.Write([]byte("Sitemap: https://elsewhere.example/sitemap.xml\n"))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(sitetest.Page("/", "Home", "Home")))
	}))
	defer srv.Close()
	base, _ := url.Parse(srv.URL)
	s, err := Crawler{Client: srv.Client()}.Crawl(context.Background(), base)
	if err != nil {
		t.Fatal(err)
	}
	if s.Sitemap.Found || len(s.Pages) != 1 {
		t.Errorf("sitemap %+v pages %d", s.Sitemap, len(s.Pages))
	}
}

func TestSitemapLastmod(t *testing.T) {
	var b strings.Builder
	b.WriteString("<urlset>")
	values := []string{"2026", "2026-09", "2026-09-01", "2026-09-01T12:00Z", "2026-09-01T12:00:00+02:00", "2026-09-01T12:00:00.25-05:00", " 2026-09-01 ",
		"", "2026-9-1", "01/09/2026", "2026-09-01T12:00:00", "2026-09-01 12:00:00", "2026-13-01", "yesterday"}
	for _, v := range values {
		b.WriteString("<url><loc>https://example.com/" + v + "</loc><lastmod>" + v + "</lastmod></url>")
	}
	b.WriteString("<url><loc>https://example.com/none</loc></url></urlset>")
	urls, _, bad, err := parseSitemap([]byte(b.String()))
	if err != nil || len(urls) != len(values)+1 {
		t.Fatalf("%d urls, %v", len(urls), err)
	}
	var got []string
	for _, d := range bad {
		got = append(got, d.Value)
	}
	if want := values[7:]; !slices.Equal(got, want) {
		t.Errorf("invalid dates %q, want %q", got, want)
	}

	_, children, bad, err := parseSitemap([]byte(`<sitemapindex><sitemap><loc>https://example.com/s.xml</loc><lastmod>1 Sep 2026</lastmod></sitemap></sitemapindex>`))
	if err != nil || len(children) != 1 || len(bad) != 1 || bad[0].Loc != "https://example.com/s.xml" {
		t.Errorf("index: %v %v %v", children, bad, err)
	}
}

func TestCountWordsInUnspacedScripts(t *testing.T) {
	for text, want := range map[string]int{
		"":                  0,
		"three plain words": 3,
		"我们为各种规模的车间制造小部件":    8,
		"ワークショップ向けのウィジェット":   8,
		"Widgets 小部件 for 车间": 5,
		"เราผลิตวิดเจ็ต":     7,
		"한국어 문장은 띄어 씁니다":     4,
	} {
		if got := countWords(text); got != want {
			t.Errorf("%q: %d words, want %d", text, got, want)
		}
	}
}

// TestHostileInputIsBounded covers input written to exhaust the reader: each
// case took seconds or gigabytes before it had a bound.
func TestHostileInputIsBounded(t *testing.T) {
	declaration := `<?xml version="1.0" encoding="latin1"?>`
	_, _, _, err := parseSitemap([]byte(strings.Repeat(declaration, 3) + "<urlset><url><loc>\xff</loc></url></urlset>"))
	if err == nil || !strings.Contains(err.Error(), "more than once") {
		t.Errorf("a sitemap that declares its encoding three times was converted three times: %v", err)
	}

	got := directives("max-snippet: 5, max-a: : : x")
	if want := []string{"max-snippet:5", "max-a::", ":", "x"}; !slices.Equal(got, want) {
		t.Errorf("directives %q, want %q: a rule takes one value", got, want)
	}

	if means := misspelt(strings.Repeat("-", 1000) + "allow"); means != "" {
		t.Errorf("a key of 1005 characters was read as a slip of %s", means)
	}

	p, err := Parse(strings.NewReader("<html><body><h1>"+strings.Repeat("wörd ", 2000)+"</h1></body></html>"), "/")
	if err != nil || len(p.H1) != 1 || len(p.H1[0]) > maxHeading || !utf8.ValidString(p.H1[0]) || !strings.HasPrefix(p.H1[0], "wörd wörd") {
		t.Errorf("a heading of 12000 bytes was kept as %d bytes: %v", len(p.H1[0]), err)
	}
}

// TestHeadingInsideAHeading: a heading holds the text of the headings
// inside it, and each of them is read once. A hundred headings around the
// same 100 KB were a hundred copies of it.
func TestHeadingInsideAHeading(t *testing.T) {
	for body, want := range map[string][]string{
		"<h1>One<div><h1>two</h1></div>three</h1>":                                    {"Onetwothree", "two"},
		"<h1>One <div><h1> two </h1></div> three</h1>":                                {"One two three", "two"},
		"<h1>One<div><h1> two</h1></div></h1>":                                        {"One two", "two"},
		"<h1><div><h1>two </h1></div>three</h1>":                                      {"two three", "two"},
		"<h1> <div><h1> </h1></div>\u00a0<b>three</b></h1>":                           {"three", ""},
		`<h1><div><h1><img alt=" "><img alt="Logo"></h1></div><img alt="Other"></h1>`: {"Logo", "Logo"},
		`<h1><img alt="Logo"><div><h1>two</h1></div></h1>`:                            {"two", "two"},
		"<h1>" + strings.Repeat("é", 600) + "<div><h1>two</h1></div></h1>":            {strings.Repeat("é", 500), "two"},
	} {
		p, err := Parse(strings.NewReader("<html><body>"+body+"</body></html>"), "/")
		if err != nil || !slices.Equal(p.H1, want) {
			t.Errorf("%.60s: headings %.40q, want %.40q: %v", body, p.H1, want, err)
		}
	}

	const depth = 100
	doc := "<html><body>" + strings.Repeat("<h1><div>", depth) + strings.Repeat("word ", 20000) + strings.Repeat("</div></h1>", depth) + "</body></html>"
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	p, err := Parse(strings.NewReader(doc), "/")
	runtime.ReadMemStats(&after)
	if err != nil || len(p.H1) != depth || p.H1[depth-1] != strings.Repeat("word ", 200) {
		t.Fatalf("%d headings: %v", len(p.H1), err)
	}
	if mb := (after.TotalAlloc - before.TotalAlloc) >> 20; mb > 20 {
		t.Errorf("%d nested headings around 100 KB of text allocated %d MB", depth, mb)
	}
}

// TestPageKeepsAHundredHeadings: a page of thousands of <h1> kept a thousand
// bytes for each of them, and the checks only ask whether it has none, one
// or more.
func TestPageKeepsAHundredHeadings(t *testing.T) {
	const written = 2000
	doc := "<html><body>" + strings.Repeat("<h1>"+strings.Repeat("x", 1000)+"</h1>", written) + "</body></html>"
	p, err := Parse(strings.NewReader(doc), "/")
	if err != nil || len(p.H1) != maxH1 {
		t.Fatalf("%d <h1> were kept of %d, want %d: %v", len(p.H1), written, maxH1, err)
	}
}

// TestSitemapErrorsAreBounded: only a syntax error was quoted and cut, and a
// sitemap that declared an encoding of 40,000 characters got all of them back
// in the finding.
func TestSitemapErrorsAreBounded(t *testing.T) {
	long := strings.Repeat("z", 40000)
	for name, doc := range map[string]string{
		"a syntax error":        "<urlset><" + long + "\x1b",
		"an encoding":           `<?xml version="1.0" encoding="` + long + `"?><urlset/>`,
		"a version":             `<?xml version="` + long + `"?><urlset/>`,
		"a second encoding":     `<?xml version="1.0" encoding="latin1"?><?xml version="1.0" encoding="` + long + `"?><urlset/>`,
		"a root element":        "<" + long + "/>",
		"an entity":             "<urlset><url><loc>&" + long + ";</loc></url></urlset>",
		"an unclosed element":   "<urlset><url><" + long + ">",
		"a mismatched end":      "<urlset><url></" + long + "></urlset>",
		"an attribute":          "<urlset " + long + "=1/>",
		"nothing but a comment": "<!-- " + long + " -->",
	} {
		_, _, _, err := parseSitemap([]byte(doc))
		if err == nil {
			t.Errorf("%s: no error", name)
			continue
		}
		if why := err.Error(); len(why) > 400 || strings.ContainsAny(why, "\n\x1b") {
			t.Errorf("%s: the error is %d bytes: %.200q", name, len(why), why)
		}
	}

	var index strings.Builder
	index.WriteString("<sitemapindex>")
	for i := range 30 {
		fmt.Fprintf(&index, "<sitemap><loc>https://example.com/%d.xml</loc></sitemap>", i)
	}
	index.WriteString("</sitemapindex>")
	sm := collectSitemap([]string{"https://example.com/sitemap.xml"}, false, func(loc string) ([]byte, error) {
		if strings.HasSuffix(loc, "/sitemap.xml") {
			return []byte(index.String()), nil
		}
		return []byte("<nope"), nil
	})
	if lines := strings.Split(sm.Err, "\n"); len(lines) != maxSitemapErrors+1 || lines[maxSitemapErrors] != "25 more sitemaps could not be read" {
		t.Errorf("thirty sitemaps that do not parse gave %d lines: %.300q", len(lines), sm.Err)
	}
}

// TestSitemapNestingIsBounded: the XML decoder keeps every open element, so
// 50 MB of <a> that never close took two gigabytes and nine seconds to find
// no URL in.
func TestSitemapNestingIsBounded(t *testing.T) {
	for name, doc := range map[string]string{
		"in the root":  "<urlset>" + strings.Repeat("<a>", 1<<20),
		"in an entry":  "<urlset><url>" + strings.Repeat("<a>", 1<<20),
		"in a <loc>":   "<urlset><url><loc>" + strings.Repeat("<a>", 1<<20),
		"one too deep": "<urlset>" + strings.Repeat("<a>", maxSitemapDepth) + strings.Repeat("</a>", maxSitemapDepth) + "</urlset>",
	} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, _, _, err := parseSitemap([]byte(doc))
		runtime.ReadMemStats(&after)
		if err == nil || !strings.Contains(err.Error(), "nested more than") {
			t.Errorf("%s: err %v", name, err)
		}
		if mb := (after.TotalAlloc - before.TotalAlloc) >> 20; mb > 8 {
			t.Errorf("%s: %d MB allocated for a sitemap of %d MB", name, mb, len(doc)>>20)
		}
	}
	deep := "<urlset><url><image:image><image:loc>https://example.com/a.png</image:loc></image:image><loc>https://example.com/a</loc></url></urlset>"
	if urls, _, _, err := parseSitemap([]byte(deep)); err != nil || !slices.Equal(urls, []string{"https://example.com/a"}) {
		t.Errorf("a sitemap with an image extension: %q, %v", urls, err)
	}
}

// TestSitemapEntry pins what an entry's address and date are when the
// sitemap writes them oddly.
func TestSitemapEntry(t *testing.T) {
	for entry, want := range map[string]SitemapDate{
		"<loc>/a</loc><loc>/b</loc>":                                  {Loc: "/b"},
		"<loc>/a</loc><loc></loc>":                                    {Loc: ""},
		"<loc> <![CDATA[/a?x=1&y=2]]>\n</loc>":                        {Loc: "/a?x=1&y=2"},
		"<x:loc xmlns:x='urn:x'>/a</x:loc>":                           {Loc: "/a"},
		"<a><loc>/inner</loc></a>":                                    {Loc: ""},
		"<loc>/a<b>/inner</b>/c<!-- no -->&amp;</loc>":                {Loc: "/a/c&"},
		"<loc>/a</loc><lastmod>2026-01-02</lastmod>":                  {Loc: "/a"},
		"<lastmod>soon</lastmod><loc>/a</loc>":                        {Loc: "/a", Value: "soon"},
		"<loc>/a</loc><lastmod>2026</lastmod><lastmod/>":              {Loc: "/a", Value: ""},
		"<loc>/a</loc><lastmod>soon</lastmod><lastmod>2026</lastmod>": {Loc: "/a"},
	} {
		for _, kind := range []string{"url", "sitemap"} {
			urls, children, bad, err := parseSitemap([]byte("<urlset><loc>/outside</loc><" + kind + ">" + entry + "</" + kind + "></urlset>"))
			got := urls
			if kind == "sitemap" {
				got = children
			}
			if err != nil || len(urls)+len(children) != 1 || len(got) != 1 || got[0] != want.Loc {
				t.Errorf("<%s>%s: urls %q, sitemaps %q, %v; want %q", kind, entry, urls, children, err, want.Loc)
			}
			wantBad := strings.Contains(entry, "soon</lastmod><loc>") || strings.HasSuffix(entry, "<lastmod/>")
			if (len(bad) == 1) != wantBad || (wantBad && bad[0] != want) {
				t.Errorf("<%s>%s: dates reported %v, want %v reported: %v", kind, entry, bad, want, wantBad)
			}
		}
	}
}

// TestSitemapErrorQuotesItsAddress covers a robots.txt that names a sitemap
// with terminal control characters in its address.
func TestSitemapErrorQuotesItsAddress(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"index.html": sitetest.Page("/", "Home", "Home page"),
		"robots.txt": "User-agent: *\nAllow: /\nSitemap: https://evil.example/s.xml\x1b[31mRED\nSitemap: /gone\x1b[31m.xml\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	base, _ := url.Parse("https://example.com")
	s, err := LoadDir(dir, base)
	if err != nil {
		t.Fatal(err)
	}
	if s.Sitemap.Err == "" || strings.Contains(s.Sitemap.Err, "\x1b") {
		t.Errorf("the sitemap error carries a raw control character: %q", s.Sitemap.Err)
	}
}

// TestCrawlSitemapErrorQuotesItsAddress is the same rule on a live crawl,
// where the address also came back inside the error of the request.
func TestCrawlSitemapErrorQuotesItsAddress(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			_, _ = w.Write([]byte("Sitemap: https://evil.example/s.xml\x1b[31mRED\nSitemap: " + srv.URL + "/gone.xml\n"))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	base, _ := url.Parse(srv.URL)
	s, err := Crawler{Client: srv.Client()}.Crawl(context.Background(), base)
	if err != nil {
		t.Fatal(err)
	}
	if s.Sitemap.Err == "" || strings.Contains(s.Sitemap.Err, "\x1b") {
		t.Errorf("the sitemap error carries a raw control character: %q", s.Sitemap.Err)
	}
	if n := strings.Count(s.Sitemap.Err, "/gone.xml"); n != 1 {
		t.Errorf("the address is written %d times, once quoted is enough: %q", n, s.Sitemap.Err)
	}
}

// TestCollectSitemapQueueIsBounded: a sitemap index may name far more
// sitemaps than are ever read, and the names were all kept.
func TestCollectSitemapQueueIsBounded(t *testing.T) {
	var index strings.Builder
	index.WriteString("<sitemapindex>")
	for i := range maxSitemapURLs + 10 {
		fmt.Fprintf(&index, "<sitemap><loc>/c%d.xml</loc></sitemap>", i)
	}
	index.WriteString("</sitemapindex>")
	sm := collectSitemap([]string{"i"}, false, func(loc string) ([]byte, error) {
		if loc == "i" {
			return []byte(index.String()), nil
		}
		return []byte("<urlset></urlset>"), nil
	})
	if want := fmt.Sprintf("stopped after %d sitemaps; more than %d left unread", maxSitemapFiles, maxSitemapURLs-maxSitemapFiles); !strings.Contains(sm.Err, want) {
		t.Errorf("err %q want %q", sm.Err, want)
	}
}

// TestRobotsMetaTagsAreJoined: a page may carry several robots meta tags,
// and a comma at the edge of one adds no empty rule between them.
func TestRobotsMetaTagsAreJoined(t *testing.T) {
	page := `<html><head><meta name="robots" content="noindex,"><meta name="googlebot" content=",nofollow"><meta name="robots" content=","></head><body></body></html>`
	p, err := Parse(strings.NewReader(page), "/")
	if err != nil {
		t.Fatal(err)
	}
	if p.MetaRobots != "noindex,nofollow" {
		t.Errorf("robots %q, want %q", p.MetaRobots, "noindex,nofollow")
	}
}

// TestAgentRulesKeepARuleOnce: the rules for one crawler are merged from
// every group that names it, and a rule written a thousand times is tested
// once for each address.
func TestAgentRulesKeepARuleOnce(t *testing.T) {
	r := ParseRobots("User-agent: *\nDisallow: /other\n" +
		strings.Repeat("User-agent: findable\nDisallow: /a*z\nAllow: /a*z\nDisallow: /b\n", 1000) +
		"User-agent: x\nUser-agent: findable\nAllow: /b/c$\nDisallow: /b\n")
	rules := r.For("findable")
	if len(rules.rules) != 4 {
		t.Errorf("%d rules kept, want 4: %v", len(rules.rules), rules.rules)
	}
	for _, path := range []string{"/", "/a", "/az", "/a/x/z/y", "/b", "/b/c", "/b/c/d", "/other", "/café"} {
		if got, want := rules.Allowed(path), r.Allowed("findable", path); got != want {
			t.Errorf("%s: allowed %v with each rule once, %v with every line", path, got, want)
		}
	}
	if !rules.Allowed("/az") || rules.Allowed("/b") || !rules.Allowed("/b/c") || !rules.Allowed("/other") {
		t.Error("an allow rule did not win its tie, or a rule of another group was kept")
	}
	if !(AgentRules{}).Allowed("/") || !ParseRobots("").For("findable").Allowed("/") {
		t.Error("no rules at all disallowed a path")
	}
}

// TestRobotsRuleEndsAtAComma: a max-* rule with no value does not take the
// rule after a comma, or of the next tag, as its value.
func TestRobotsRuleEndsAtAComma(t *testing.T) {
	page := `<html><head><meta name="robots" content="max-snippet:"><meta name="robots" content="none"></head><body></body></html>`
	p, err := Parse(strings.NewReader(page), "/")
	if err != nil {
		t.Fatal(err)
	}
	if !p.Noindex() {
		t.Errorf("robots %q: the none of a second tag was read as the value of max-snippet", p.MetaRobots)
	}
	if !(Page{XRobots: "max-image-preview:, none"}).Noindex() {
		t.Error("a none after a comma was read as the value of max-image-preview")
	}
	if (Page{MetaRobots: "max-image-preview: none"}).Noindex() {
		t.Error("max-image-preview: none was read as noindex")
	}
	if got := directives("noindex nofollow"); !slices.Equal(got, []string{"noindex", "nofollow"}) {
		t.Errorf("directives %q, want two rules", got)
	}
}

// TestClipCutsAtACharacter covers the cut of a long heading: it ends on a
// whole character, and bytes that are no character at all are still kept.
func TestClipCutsAtACharacter(t *testing.T) {
	if got := clip(strings.Repeat("é", 600), 1001); len(got) != 1000 {
		t.Errorf("a cut inside a character left %d bytes, want 1000", len(got))
	}
	if got := clip(strings.Repeat("\x80", 2000), 1000); len(got) != 1000 {
		t.Errorf("a heading of invalid bytes was cut to %d bytes, want 1000", len(got))
	}
}

// TestSitemapParseErrorIsQuoted: the XML parser's message repeats the
// sitemap's own text, so it is quoted like the rest of what a site sends.
func TestSitemapParseErrorIsQuoted(t *testing.T) {
	_, _, _, err := parseSitemap([]byte("<urlset><url></ur\u009b31ml\u202e></urlset>"))
	if err == nil {
		t.Fatal("a sitemap with a broken end tag was read without an error")
	}
	if strings.ContainsAny(err.Error(), "\u009b\u202e") {
		t.Errorf("the error carries a raw control character: %q", err.Error())
	}
}

// TestSitemapIsReadNoFurtherThanItsLimit: a sitemap is read one entry at a
// time. Every entry of a file of millions was decoded before any was
// counted, which took a gigabyte for a gzipped file of 76 KB.
func TestSitemapIsReadNoFurtherThanItsLimit(t *testing.T) {
	urlset := "<urlset>" + strings.Repeat("<url/>", maxSitemapURLs+10) + "<broken"
	urls, _, _, err := parseSitemap([]byte(urlset))
	if err != nil || len(urls) != maxSitemapURLs+1 {
		t.Fatalf("%d entries kept, %v: want %d and nothing read after them", len(urls), err, maxSitemapURLs+1)
	}
	sm := collectSitemap([]string{"s"}, false, func(string) ([]byte, error) { return []byte(urlset), nil })
	if len(sm.URLs) != maxSitemapURLs || !strings.Contains(sm.Err, "more than 50000 URLs") {
		t.Errorf("%d URLs, err %q", len(sm.URLs), sm.Err)
	}

	index := "<sitemapindex>" + strings.Repeat("<sitemap/>", maxSitemapURLs+10) + "<broken"
	if _, children, _, err := parseSitemap([]byte(index)); err != nil || len(children) != maxSitemapURLs+1 {
		t.Errorf("%d sitemaps kept, %v: want %d", len(children), err, maxSitemapURLs+1)
	}

	// Under the limit the whole file is still read, and what follows the
	// root element is not.
	if _, _, _, err := parseSitemap([]byte("<urlset><url/><broken")); err == nil {
		t.Error("a sitemap that breaks off was read without an error")
	}
	urls, children, _, err := parseSitemap([]byte(`<!-- c --><urlset><x><url><loc>/deep</loc></url></x><url><loc> /a </loc></url><sitemap><loc>/s</loc></sitemap></urlset><broken`))
	if err != nil || !slices.Equal(urls, []string{"/a"}) || !slices.Equal(children, []string{"/s"}) {
		t.Errorf("urls %q, sitemaps %q, %v", urls, children, err)
	}
	if _, _, _, err := parseSitemap(nil); err == nil {
		t.Error("an empty sitemap was read without an error")
	}
}

// TestSitemapThatIsAWebPage: a server that answers /sitemap.xml with its
// HTML error page is told so, not given the XML parser's view of the HTML.
func TestSitemapThatIsAWebPage(t *testing.T) {
	_, _, _, err := parseSitemap([]byte("<!doctype html><html><head><meta charset=utf-8></head><body><br></body></html>"))
	if err == nil || !strings.Contains(err.Error(), "root element is") {
		t.Errorf("an HTML page as a sitemap: %v", err)
	}
}

func TestSitemapEncoding(t *testing.T) {
	latin1 := "<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><urlset><url><loc>https://example.com/caf\xe9</loc></url></urlset>"
	urls, _, _, err := parseSitemap([]byte(latin1))
	if err != nil || !slices.Equal(urls, []string{"https://example.com/café"}) {
		t.Errorf("a Latin-1 sitemap: %q %v", urls, err)
	}
	_, _, _, err = parseSitemap([]byte(`<?xml version="1.0" encoding="Shift_JIS"?><urlset></urlset>`))
	if err == nil || !strings.Contains(err.Error(), `"Shift_JIS"`) || !strings.Contains(err.Error(), "must be UTF-8") || strings.Contains(err.Error(), "CharsetReader") {
		t.Errorf("an encoding that cannot be read: %v", err)
	}
}

func TestGzipSitemap(t *testing.T) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write([]byte(`<urlset><url><loc>https://example.com/a</loc></url></urlset>`))
	_ = zw.Close()
	urls, _, _, err := parseSitemap(buf.Bytes())
	if err != nil || !slices.Equal(urls, []string{"https://example.com/a"}) {
		t.Fatalf("%v %v", urls, err)
	}

	buf.Reset()
	zw = gzip.NewWriter(&buf)
	_, _ = zw.Write(bytes.Repeat([]byte(" "), maxSitemap+1))
	_ = zw.Close()
	if _, _, _, err := parseSitemap(buf.Bytes()); err == nil || !strings.Contains(err.Error(), "unpacks to more than") {
		t.Errorf("a gzip bomb: %v", err)
	}
}

func TestCrawlTruncated(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<a href="/a">a</a><a href="/b">b</a><a href="/c">c</a>`))
	}))
	defer srv.Close()
	base, _ := url.Parse(srv.URL)
	s, _ := Crawler{Client: srv.Client(), Max: 2}.Crawl(context.Background(), base)
	if !s.Truncated || len(s.Pages) != 2 {
		t.Errorf("truncated %v pages %d", s.Truncated, len(s.Pages))
	}
}

func TestResolveUsesServedPath(t *testing.T) {
	root := t.TempDir()
	for name, body := range map[string]string{
		"blog/post/index.html": sitetest.Page("/blog/post", "Post", "A post", "other", "../x"),
		"foo.html":             sitetest.Page("/foo", "Foo", "A foo", "bar"),
		"index.html":           sitetest.Page("/", "Home", "Home", "blog/post/"),
	} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	base, _ := url.Parse(sitetest.Base)
	s, err := LoadDir(root, base)
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{"/blog/post": "/blog/post/", "/foo": "/foo.html", "/": "/"} {
		if p, _ := s.Page(path); p.Served != want {
			t.Errorf("%s served at %q, want %q", path, p.Served, want)
		}
	}
	post, _ := s.Page("/blog/post")
	if got := s.Resolve(post, "other"); got != "/blog/post/other" {
		t.Errorf("other: %q", got)
	}
	if got := s.Resolve(post, "../x"); got != "/blog/x" {
		t.Errorf("../x: %q", got)
	}
	if got := s.Resolve(Page{Path: "/foo"}, "bar"); got != "/bar" {
		t.Errorf("fallback to Path: %q", got)
	}
	if got := s.Resolve(post, "https://elsewhere.example/a"); got != "" {
		t.Errorf("off-site: %q", got)
	}
}

func TestRobotsRulesWithASpaceAfterTheColon(t *testing.T) {
	for _, c := range []struct {
		value              string
		noindex, nosnippet bool
	}{
		{"max-image-preview: none", false, false},
		{"index,follow,max-image-preview:\tnone , max-video-preview: -1", false, false},
		{"max-snippet: 0", false, true},
		{"max-snippet: 0, none", true, true},
		{"unavailable_after: 25 Jun 2027 15:00:00 PST", false, false},
		{"NOINDEX NOFOLLOW", true, false},
		{"none", true, false},
	} {
		for _, p := range []Page{{MetaRobots: c.value}, {XRobots: c.value}} {
			if p.Noindex() != c.noindex || p.Nosnippet() != c.nosnippet {
				t.Errorf("%q: noindex %v nosnippet %v, want %v %v", c.value, p.Noindex(), p.Nosnippet(), c.noindex, c.nosnippet)
			}
		}
	}
}

func TestResolveUsesBaseHref(t *testing.T) {
	base, _ := url.Parse(sitetest.Base)
	s := Site{Base: base}
	page, err := Parse(strings.NewReader(`<html><head><base target="_blank"><base href="/app/"><base href="/late/"></head><body><a href="x">x</a></body></html>`), "/blog/post")
	if err != nil {
		t.Fatal(err)
	}
	if page.Base != "/app/" {
		t.Fatalf("base %q, want the first <base> with an href", page.Base)
	}
	page.Served = "/blog/post/"
	for _, c := range []struct{ base, href, want string }{
		{"/app/", "pricing", "/app/pricing"},
		{"/app/", "/pricing", "/pricing"},
		{"/app/", "../x", "/x"},
		{"/app/", "#top", ""},
		{"../", "x", "/blog/x"},
		{sitetest.Base + "/shop/", "x", "/shop/x"},
		{"https://cdn.elsewhere.example/", "x", ""},
		{"https://cdn.elsewhere.example/", "/x", ""},
		{"https://cdn.elsewhere.example/", sitetest.Base + "/x", "/x"},
		{"mailto:a@example.com", "x", "/blog/post/x"},
		{"", "x", "/blog/post/x"},
	} {
		page.Base = c.base
		if got := s.Resolve(page, c.href); got != c.want {
			t.Errorf("base %q href %q: got %q, want %q", c.base, c.href, got, c.want)
		}
	}
}

func TestRobotsTypos(t *testing.T) {
	r := ParseRobots("User agent: *\nDissallow: /a\nAlow: /a/b\nSite-map: https://example.com/s.xml\n" +
		"Crawl-delay: 5\nHost: example.com\nContent-Signal: search=yes\nNoindex: /x\nClean-param: ref\nFollow: /\nhttps://example.com/x\n")
	var got []string
	for _, typo := range r.Typos {
		got = append(got, fmt.Sprintf("%d %s=%s", typo.Line, typo.Key, typo.Means))
	}
	want := []string{"1 User agent=User-agent", "2 Dissallow=Disallow", "3 Alow=Allow", "4 Site-map=Sitemap"}
	if !slices.Equal(got, want) {
		t.Errorf("typos %q, want %q", got, want)
	}
	if len(r.Groups) != 0 || len(r.Sitemaps) != 0 {
		t.Errorf("a misspelt line was obeyed: %+v", r)
	}
}

func TestRobotsBOMAndSitemapLines(t *testing.T) {
	r := ParseRobots("\ufeffUser-agent: *\nDisallow: /\nSitemap: https://a/1.xml\nSitemap: https://a/2.xml\n")
	if r.Allowed(robotsToken, "/x") || len(r.Sitemaps) != 2 {
		t.Errorf("%+v", r)
	}
	r = ParseRobots("User-agent: a\nSitemap: https://a/1.xml\nUser-agent: b\nDisallow: /x\n")
	if len(r.Groups) != 1 || len(r.Groups[0].Agents) != 2 {
		t.Errorf("groups %+v", r.Groups)
	}
}

func TestCollectSitemapReportsEveryProblem(t *testing.T) {
	files := map[string]string{
		"/index.xml": `<sitemapindex><sitemap><loc>/a.xml</loc></sitemap><sitemap><loc>/b.xml</loc></sitemap></sitemapindex>`,
		"/a.xml":     `<html></html>`,
		"/b.xml":     `<html></html>`,
	}
	read := func(loc string) ([]byte, error) {
		if b, ok := files[loc]; ok {
			return []byte(b), nil
		}
		return nil, errNotFound
	}
	sm := collectSitemap([]string{"/index.xml", "/other.xml"}, false, read)
	if !strings.Contains(sm.Err, "/a.xml") || !strings.Contains(sm.Err, "/b.xml") || !strings.Contains(sm.Err, "/other.xml") {
		t.Errorf("err %q", sm.Err)
	}
	sm = collectSitemap([]string{"/none.xml"}, true, read)
	if sm.Found || sm.Err != "" {
		t.Errorf("missing optional root: %+v", sm)
	}
	sm = collectSitemap([]string{"/none.xml"}, false, read)
	if sm.Err == "" {
		t.Error("missing declared root not reported")
	}
}

func TestCollectSitemapCaps(t *testing.T) {
	var urls strings.Builder
	urls.WriteString("<urlset>")
	for range maxSitemapURLs + 10 {
		urls.WriteString("<url><loc>https://example.com/p</loc><lastmod>x</lastmod></url>")
	}
	urls.WriteString("</urlset>")
	sm := collectSitemap([]string{"a"}, false, func(string) ([]byte, error) { return []byte(urls.String()), nil })
	if len(sm.URLs) != maxSitemapURLs || !strings.Contains(sm.Err, "more than") {
		t.Errorf("urls %d err %q", len(sm.URLs), sm.Err)
	}
	if len(sm.BadDates) != maxSitemapURLs {
		t.Errorf("%d bad dates kept for %d URLs", len(sm.BadDates), len(sm.URLs))
	}

	var index strings.Builder
	index.WriteString("<sitemapindex>")
	for i := range maxSitemapFiles + 5 {
		fmt.Fprintf(&index, "<sitemap><loc>/c%d.xml</loc></sitemap>", i)
	}
	index.WriteString("</sitemapindex>")
	sm = collectSitemap([]string{"i"}, false, func(loc string) ([]byte, error) {
		if loc == "i" {
			return []byte(index.String()), nil
		}
		return []byte("<urlset></urlset>"), nil
	})
	if !strings.Contains(sm.Err, "left unread") {
		t.Errorf("err %q", sm.Err)
	}
}

func TestCrawlHonoursRobotsOnTheRequestedPath(t *testing.T) {
	var (
		mu   sync.Mutex
		hits []string
	)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits = append(hits, r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case "/robots.txt":
			_, _ = w.Write([]byte("User-agent: *\nDisallow: /private/\nDisallow: /about.html\nSitemap: " + srv.URL + "/map.xml\n"))
		case "/map.xml":
			_, _ = w.Write([]byte(`<urlset><url><loc>` + srv.URL + `/</loc></url><url><loc>` + srv.URL + `/private/</loc></url><url><loc>` + srv.URL + `/about.html</loc></url><url><loc>` + srv.URL + `/brochure.pdf</loc></url></urlset>`))
		case "/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(sitetest.Page("/", "Home", "Home page")))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	base, _ := url.Parse(srv.URL)
	s, err := Crawler{Client: srv.Client()}.Crawl(context.Background(), base)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.Skipped, []string{"/about", "/private"}) {
		t.Errorf("skipped %v", s.Skipped)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, h := range hits {
		if h == "/private" || h == "/private/" || h == "/about" || h == "/about.html" || h == "/brochure.pdf" {
			t.Errorf("fetched %s", h)
		}
	}
	if len(s.Failed) != 0 {
		t.Errorf("failed %v", s.Failed)
	}
}

func TestCrawlReadsEverySitemapLine(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			_, _ = w.Write([]byte("\ufeffUser-agent: *\nAllow: /\nSitemap: " + srv.URL + "/en.xml\nSitemap: " + srv.URL + "/ro.xml\n"))
		case "/en.xml":
			_, _ = w.Write([]byte(`<urlset><url><loc>` + srv.URL + `/</loc></url></urlset>`))
		case "/ro.xml":
			_, _ = w.Write([]byte(`<urlset><url><loc>` + srv.URL + `/ro</loc></url></urlset>`))
		default:
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(sitetest.Page(r.URL.Path, "Page", "A page")))
		}
	}))
	defer srv.Close()
	base, _ := url.Parse(srv.URL)
	s, err := Crawler{Client: srv.Client()}.Crawl(context.Background(), base)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Sitemap.URLs) != 2 || len(s.Pages) != 2 || s.Sitemap.Err != "" {
		t.Errorf("sitemap %+v pages %d", s.Sitemap, len(s.Pages))
	}
}

func TestCrawlFollowsRelativeLinksFromServedPath(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/", "/blog/post/", "/blog/post/other":
		case "/blog/post":
			http.Redirect(w, r, "/blog/post/", http.StatusMovedPermanently)
			return
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		links := map[string][]string{"/": {"/blog/post/"}, "/blog/post/": {"other"}}[r.URL.Path]
		_, _ = w.Write([]byte(sitetest.Page(r.URL.Path, "Page", "A page", links...)))
	}))
	defer srv.Close()
	base, _ := url.Parse(srv.URL)
	s, err := Crawler{Client: srv.Client()}.Crawl(context.Background(), base)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Page("/blog/post/other"); !ok || len(s.Failed) != 0 {
		t.Errorf("pages %d failed %v", len(s.Pages), s.Failed)
	}
}

func TestCrawlRobotsUnreachableAborts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	base, _ := url.Parse(srv.URL)
	if _, err := (Crawler{Client: srv.Client()}).Crawl(context.Background(), base); err == nil || !strings.Contains(err.Error(), "unreachable (503)") {
		t.Errorf("err %v", err)
	}
}

func TestCrawlCancelledReturnsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	base, _ := url.Parse(srv.URL)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (Crawler{Client: srv.Client()}).Crawl(ctx, base); err == nil {
		t.Error("cancelled crawl returned no error")
	}
}

func TestCrawlOversizedSitemapIsReported(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			_, _ = w.Write([]byte("Sitemap: " + srv.URL + "/big.xml\n"))
		case "/big.xml":
			_, _ = w.Write([]byte("<urlset>" + strings.Repeat(" ", maxSitemap+10) + "</urlset>"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	base, _ := url.Parse(srv.URL)
	s, err := Crawler{Client: srv.Client()}.Crawl(context.Background(), base)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s.Sitemap.Err, "larger than 50 MB") {
		t.Errorf("err %q", s.Sitemap.Err)
	}
}

func TestCrawlTestsRobotsOnTheFetchedURLWithoutQuery(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/robots.txt":
			_, _ = w.Write([]byte("User-agent: *\nDisallow: /*?\n"))
		case "/":
			_, _ = w.Write([]byte(`<a href="/search?q=x">search</a>`))
		case "/search":
			_, _ = w.Write([]byte(`results`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	base, _ := url.Parse(srv.URL)
	s, err := Crawler{Client: srv.Client()}.Crawl(context.Background(), base)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Pages) != 2 || len(s.Skipped) != 0 {
		t.Errorf("pages %d skipped %v: /search is fetched without its query, so the rule does not apply", len(s.Pages), s.Skipped)
	}
}

func TestCrawlCapsFollowedPaths(t *testing.T) {
	defer func(old int) { maxFollowPaths = old }(maxFollowPaths)
	maxFollowPaths = 2
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<a href="/a">a</a><a href="/b">b</a><a href="/c">c</a>`))
	}))
	defer srv.Close()
	base, _ := url.Parse(srv.URL)
	s, err := Crawler{Client: srv.Client()}.Crawl(context.Background(), base)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Pages) != 2 || !s.Truncated {
		t.Errorf("pages %d truncated %v: links past the cap are dropped and the crawl says so", len(s.Pages), s.Truncated)
	}
}

func TestCollectSitemapCountsEachUnreadChildOnce(t *testing.T) {
	var index strings.Builder
	index.WriteString("<sitemapindex>")
	for range 2 {
		for i := range maxSitemapFiles + 10 {
			fmt.Fprintf(&index, "<sitemap><loc>/c%d.xml</loc></sitemap>", i)
		}
	}
	index.WriteString("</sitemapindex>")
	sm := collectSitemap([]string{"i"}, false, func(loc string) ([]byte, error) {
		if loc == "i" {
			return []byte(index.String()), nil
		}
		return []byte("<urlset></urlset>"), nil
	})
	if want := "stopped after 50 sitemaps; 11 left unread"; !strings.Contains(sm.Err, want) {
		t.Errorf("err %q want %q", sm.Err, want)
	}
}

func TestCollectSitemapFullURLCapIsNotTruncation(t *testing.T) {
	var urls strings.Builder
	urls.WriteString("<urlset>")
	for range maxSitemapURLs {
		urls.WriteString("<url><loc>https://example.com/p</loc></url>")
	}
	urls.WriteString("</urlset>")
	read := func(loc string) ([]byte, error) {
		if loc == "i" {
			return []byte("<sitemapindex><sitemap><loc>/a.xml</loc></sitemap><sitemap><loc>/b.xml</loc></sitemap></sitemapindex>"), nil
		}
		return []byte(urls.String()), nil
	}
	sm := collectSitemap([]string{"i"}, false, read)
	if strings.Contains(sm.Err, "more than") || !strings.Contains(sm.Err, "1 left unread") {
		t.Errorf("err %q: exactly %d URLs were read, nothing was cut", sm.Err, maxSitemapURLs)
	}
}

func TestLoadDirSitemapIndexOnDisk(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"index.html":  sitetest.Page("/", "Home", "Home page"),
		"sitemap.xml": `<sitemapindex><sitemap><loc>https://example.com/a.xml</loc></sitemap><sitemap><loc>https://other.example/b.xml</loc></sitemap></sitemapindex>`,
		"a.xml":       `<urlset><url><loc>https://example.com/x</loc></url></urlset>`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	base, _ := url.Parse("https://example.com")
	s, err := LoadDir(dir, base)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.Sitemap.URLs, []string{"https://example.com/x"}) || !strings.Contains(s.Sitemap.Err, "is on another host") {
		t.Errorf("sitemap %+v", s.Sitemap)
	}
}

// TestLoadDirReadsTheSitemapRobotsNames covers a build with no sitemap.xml,
// such as Astro's sitemap-index.xml: "there is no sitemap.xml" was wrong.
func TestLoadDirReadsTheSitemapRobotsNames(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"index.html":        sitetest.Page("/", "Home", "Home page"),
		"robots.txt":        "User-agent: *\nAllow: /\nSitemap: https://example.com/sitemap-index.xml\n",
		"sitemap-index.xml": `<sitemapindex><sitemap><loc>https://example.com/sitemap-0.xml</loc></sitemap></sitemapindex>`,
		"sitemap-0.xml":     `<urlset><url><loc>https://example.com/</loc></url></urlset>`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	base, _ := url.Parse("https://example.com")
	s, err := LoadDir(dir, base)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Sitemap.Found || s.Sitemap.Err != "" || !slices.Equal(s.Sitemap.URLs, []string{"https://example.com/"}) {
		t.Errorf("sitemap %+v", s.Sitemap)
	}

	// A sitemap robots.txt names and the build lacks is an error, not an
	// absent sitemap: the deployed robots.txt would point at a 404.
	if err := os.Remove(filepath.Join(dir, "sitemap-index.xml")); err != nil {
		t.Fatal(err)
	}
	s, err = LoadDir(dir, base)
	if err != nil {
		t.Fatal(err)
	}
	if s.Sitemap.Found || !strings.Contains(s.Sitemap.Err, "sitemap-index.xml") {
		t.Errorf("missing named sitemap: %+v", s.Sitemap)
	}
}

func TestLoadDirKeepsGoingPastAnUnparseablePage(t *testing.T) {
	dir := t.TempDir()
	deep := strings.Repeat("<div>", 600) + "x"
	for name, body := range map[string]string{"deep/index.html": deep, "ok.html": sitetest.Page("/ok", "Ok", "An ok page")} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	base, _ := url.Parse("https://example.com")
	s, err := LoadDir(dir, base)
	if err != nil {
		t.Fatal(err)
	}
	why := s.Failed["/deep/"]
	if len(s.Pages) != 1 || !strings.Contains(why, "could not be parsed") {
		t.Errorf("pages %d failed %v", len(s.Pages), s.Failed)
	}
}

// fakeSite answers requests from a function, so crawl tests need no server.
type fakeSite func(req *http.Request) (status int, header http.Header, body string)

func (f fakeSite) RoundTrip(req *http.Request) (*http.Response, error) {
	status, header, body := f(req)
	if header == nil {
		header = http.Header{}
	}
	return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
}

func htmlHeader() http.Header { return http.Header{"Content-Type": {"text/html"}} }

func redirectTo(loc string) http.Header { return http.Header{"Location": {loc}} }

func fakeBase(t *testing.T) *url.URL {
	t.Helper()
	base, err := url.Parse(sitetest.Base)
	if err != nil {
		t.Fatal(err)
	}
	return base
}

// TestCrawlObeysRobotsForLLMsTxt: llms.txt was read before the rules of
// robots.txt were in force, so a redirect from it to a path they keep
// findable out of was followed.
func TestCrawlObeysRobotsForLLMsTxt(t *testing.T) {
	var asked []string
	client := &http.Client{Transport: fakeSite(func(req *http.Request) (int, http.Header, string) {
		asked = append(asked, req.URL.Path)
		switch req.URL.Path {
		case "/robots.txt":
			return 200, nil, "User-agent: *\nDisallow: /private/\n"
		case "/llms.txt":
			return 302, redirectTo("/private/llms.txt"), ""
		case "/llms-full.txt":
			return 302, redirectTo("/public/llms-full.txt"), ""
		case "/public/llms-full.txt":
			return 200, nil, "# Example, in full\n"
		case "/":
			return 200, htmlHeader(), "<html><head><title>Home</title></head><body><h1>Home</h1></body></html>"
		}
		return 404, nil, ""
	})}
	s, err := Crawler{Client: client}.Crawl(context.Background(), fakeBase(t))
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(asked, "/private/llms.txt") {
		t.Errorf("the crawl asked for a path robots.txt disallows: %q", asked)
	}
	if s.LLMs.Found || !s.LLMsFull.Found {
		t.Errorf("llms.txt found %v, llms-full.txt found %v; want only the one whose redirect is allowed", s.LLMs.Found, s.LLMsFull.Found)
	}
}

// TestCrawlInterruptedAtRobotsTxt: an interrupt while robots.txt was asked
// for came back as a site that could not be reached, its reason in quotes.
func TestCrawlInterruptedAtRobotsTxt(t *testing.T) {
	ctx, interrupt := context.WithCancel(context.Background())
	client := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		interrupt()
		return nil, req.Context().Err()
	})}
	_, err := Crawler{Client: client}.Crawl(ctx, fakeBase(t))
	if !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "reach ") {
		t.Errorf("err %v, want the interrupt", err)
	}
}

// TestCrawlStopsSkippingWhenInterrupted: the pages robots.txt keeps findable
// out of are passed over without a request, and that loop did not look at
// the context. With many rules and a long sitemap it ran on for minutes
// after an interrupt. The interrupt comes from a timer, as nothing the site
// is asked for falls inside that loop.
func TestCrawlStopsSkippingWhenInterrupted(t *testing.T) {
	var robots, sitemap strings.Builder
	robots.WriteString("User-agent: *\n")
	for i := range 20000 {
		fmt.Fprintf(&robots, "Disallow: /*/no-%d/*\n", i)
	}
	robots.WriteString("Disallow: /p/\n")
	sitemap.WriteString("<urlset>")
	for i := range 5000 {
		fmt.Fprintf(&sitemap, "<url><loc>%s/p/%d</loc></url>", sitetest.Base, i)
	}
	sitemap.WriteString("</urlset>")
	ctx, interrupt := context.WithCancel(context.Background())
	defer interrupt()
	var interrupted time.Time
	client := &http.Client{Transport: fakeSite(func(req *http.Request) (int, http.Header, string) {
		switch req.URL.Path {
		case "/robots.txt":
			return 200, nil, robots.String()
		case "/sitemap.xml":
			time.AfterFunc(500*time.Millisecond, func() {
				interrupted = time.Now()
				interrupt()
			})
			return 200, nil, sitemap.String()
		}
		return 404, nil, ""
	})}
	_, err := Crawler{Client: client}.Crawl(ctx, fakeBase(t))
	if err == nil {
		return // the crawl was over before the interrupt came
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v, want the interrupt", err)
	}
	if took := time.Since(interrupted); took > 3*time.Second {
		t.Errorf("the crawl ran on for %v after the interrupt", took)
	}
}

// TestCrawlRequestsLinksAsWritten covers a server that answers /about.html
// and /blog/ only: a crawl that asked for /about and /blog instead reported a
// dead page and a redirect the site does not have.
func TestCrawlRequestsLinksAsWritten(t *testing.T) {
	var asked []string
	client := &http.Client{Transport: fakeSite(func(req *http.Request) (int, http.Header, string) {
		switch req.URL.Path {
		case "/":
			return 200, htmlHeader(), sitetest.Page("/", "Home", "Home page", "/about.html?ref=home#team", "/blog/", "/old", "/price.docx", "/plain")
		case "/price.docx":
			return 200, http.Header{"Content-Type": {"application/vnd.openxmlformats-officedocument.wordprocessingml.document"}}, "PK"
		case "/plain":
			return 200, http.Header{"Content-Type": {"text/plain"}}, "text"
		case "/old":
			return 301, redirectTo("/moved.html"), ""
		case "/moved.html":
			asked = append(asked, req.URL.RequestURI())
			return 200, htmlHeader(), sitetest.Page("/moved", "Moved", "A moved page")
		case "/about.html":
			asked = append(asked, req.URL.RequestURI())
			return 200, htmlHeader(), strings.Replace(sitetest.Page("/about", "About", "About page"), `href="https://example.com/about"`, `href="https://example.com/legal.html"`, 1)
		case "/blog/", "/legal.html":
			asked = append(asked, req.URL.RequestURI())
			return 200, htmlHeader(), sitetest.Page(strings.TrimSuffix(strings.TrimSuffix(req.URL.Path, "/"), ".html"), "Page", "A page")
		}
		return 404, nil, ""
	})}
	got, err := Crawler{Client: client, Workers: 1}.Crawl(context.Background(), fakeBase(t))
	if err != nil {
		t.Fatal(err)
	}
	if !got.Files["/price.docx"] || len(got.Files) != 1 || got.Failed["/plain"] == "" {
		t.Errorf("files %v failed %v: want the document as a file and the extensionless text as a failure", got.Files, got.Failed)
	}
	delete(got.Failed, "/plain")
	slices.Sort(asked)
	// /moved.html is read twice: as the end of the redirect from /old, then as a page of its own.
	if want := []string{"/about.html", "/blog/", "/legal.html", "/moved.html", "/moved.html"}; !slices.Equal(asked, want) {
		t.Errorf("asked for %q, want %q", asked, want)
	}
	var paths []string
	for _, p := range got.Pages {
		paths = append(paths, p.Path)
	}
	if want := []string{"/", "/about", "/blog", "/legal", "/moved"}; !slices.Equal(paths, want) || len(got.Failed) != 1 || got.Failed["/old"] != `redirects to "/moved"` {
		t.Errorf("pages %q failed %v, want %q and only /old failed", paths, got.Failed, want)
	}
}

func TestPathsKeepControlCharactersEncoded(t *testing.T) {
	const href = "/x/%0a==%20fake%1b[2J"
	const want = "/x/%0A== fake%1B[2J"
	s := Site{Base: fakeBase(t)}
	if got := s.LocalPath("/", href); got != want {
		t.Errorf("LocalPath %q, want %q", got, want)
	}
	if got := s.URL(want); !strings.Contains(got, "%0A") || !strings.Contains(got, "%1B") {
		t.Errorf("URL %q lost the control characters", got)
	}

	var asked string
	client := &http.Client{Transport: fakeSite(func(req *http.Request) (int, http.Header, string) {
		switch req.URL.Path {
		case "/":
			return 200, htmlHeader(), sitetest.Page("/", "Home", "Home page", href)
		case "/robots.txt", "/sitemap.xml", "/llms.txt", "/llms-full.txt":
			return 404, nil, ""
		}
		asked = req.URL.Path
		return 404, nil, ""
	})}
	got, err := Crawler{Client: client}.Crawl(context.Background(), fakeBase(t))
	if err != nil {
		t.Fatal(err)
	}
	if asked != "/x/\n== fake\x1b[2J" {
		t.Errorf("the server was asked for %q", asked)
	}
	if _, ok := got.Failed[want]; !ok || len(got.Failed) != 1 {
		t.Errorf("failed %v, want one entry keyed %q", got.Failed, want)
	}
}

func TestLooksLikeFile(t *testing.T) {
	for p, want := range map[string]bool{
		"/docs/v2.0": false, "/blog/node.js-tips": false, "/releases/v1.2": false, "/index.html": false,
		"/a/b.pdf": true, "/logo.PNG": true, "/app.js": true, "/": false, "/about": false,
	} {
		if got := LooksLikeFile(p); got != want {
			t.Errorf("LooksLikeFile(%s) = %v, want %v", p, got, want)
		}
	}
}

func TestCrawlReadsDottedPageNames(t *testing.T) {
	client := &http.Client{Transport: fakeSite(func(req *http.Request) (int, http.Header, string) {
		switch req.URL.Path {
		case "/":
			return 200, htmlHeader(), sitetest.Page("/", "Home", "Home page", "/docs/v2.0")
		case "/docs/v2.0":
			return 200, htmlHeader(), sitetest.Page("/docs/v2.0", "Docs", "Docs page")
		}
		return 404, nil, ""
	})}
	s, err := Crawler{Client: client}.Crawl(context.Background(), fakeBase(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Page("/docs/v2.0"); !ok {
		t.Errorf("pages %v, failed %v: /docs/v2.0 was never read", s.Pages, s.Failed)
	}
}

func TestLiteralPercentInAPathSurvivesTheRoundTrip(t *testing.T) {
	s := Site{Base: fakeBase(t)}
	// The link names a literal "%0A", not a newline: its path decodes to "%0A".
	got := s.LocalPath("/", "/a%250Ab")
	if got != "/a%250Ab" {
		t.Errorf("LocalPath %q, want the percent sign encoded as %%25", got)
	}
	if u := s.URL(got); u != sitetest.Base+"/a%250Ab" {
		t.Errorf("URL %q asks for a different path than the link named", u)
	}
}

func TestCanonicalAndRedirectTargetsHonourRobots(t *testing.T) {
	var mu sync.Mutex
	var asked []string
	client := &http.Client{Transport: fakeSite(func(req *http.Request) (int, http.Header, string) {
		mu.Lock()
		asked = append(asked, req.URL.Path)
		mu.Unlock()
		switch req.URL.Path {
		case "/robots.txt":
			return 200, nil, "User-agent: *\nDisallow: /admin/\nDisallow: /staff/\n"
		case "/":
			return 200, htmlHeader(), sitetest.Page("/", "Home", "Home page", "/old")
		case "/old":
			return 200, htmlHeader(), strings.Replace(sitetest.Page("/old", "Old", "Old page"), "</head>", `<link rel="canonical" href="/admin/"></head>`, 1)
		case "/admin/", "/staff/":
			return 200, htmlHeader(), sitetest.Page(req.URL.Path, "Hidden", "Hidden page")
		}
		return 404, nil, ""
	})}
	// /old answers 200 at /old but its canonical is the disallowed /admin/,
	// which a server may answer at /admin with no redirect to catch.
	s, err := Crawler{Client: client}.Crawl(context.Background(), fakeBase(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range asked {
		if p == "/admin/" || p == "/admin" {
			t.Errorf("fetched %s, which robots.txt disallows", p)
		}
	}
	if !slices.Equal(s.Skipped, []string{"/admin"}) {
		t.Errorf("skipped %v, want the canonical target", s.Skipped)
	}
}

func TestCrawlDoesNotFollowARedirectIntoARobotsDisallow(t *testing.T) {
	var mu sync.Mutex
	var asked []string
	client := &http.Client{Transport: fakeSite(func(req *http.Request) (int, http.Header, string) {
		mu.Lock()
		asked = append(asked, req.URL.Path)
		mu.Unlock()
		switch req.URL.Path {
		case "/robots.txt":
			return 200, nil, "User-agent: *\nDisallow: /docs/\nDisallow: /private/\n"
		case "/":
			return 200, htmlHeader(), sitetest.Page("/", "Home", "Home page", "/docs", "/old")
		case "/docs":
			return 301, redirectTo("/docs/"), ""
		case "/old":
			return 301, redirectTo("/private/x"), ""
		case "/docs/", "/private/x":
			return 200, htmlHeader(), sitetest.Page(req.URL.Path, "Hidden", "Hidden page")
		}
		return 404, nil, ""
	})}
	s, err := Crawler{Client: client}.Crawl(context.Background(), fakeBase(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range asked {
		if p == "/docs/" || p == "/private/x" {
			t.Errorf("fetched %s, which robots.txt disallows", p)
		}
	}
	if _, ok := s.Page("/docs"); ok || len(s.Pages) != 1 {
		t.Errorf("pages %v: a page behind a disallowed redirect was audited", s.Pages)
	}
	if !slices.Equal(s.Skipped, []string{"/docs", "/old"}) {
		t.Errorf("skipped %v", s.Skipped)
	}
	if len(s.Failed) != 0 {
		t.Errorf("failed %v", s.Failed)
	}
}

func TestCrawlStopsWhenEveryFetchRedirectsToANewPath(t *testing.T) {
	var requests atomic.Int64
	client := &http.Client{Transport: fakeSite(func(req *http.Request) (int, http.Header, string) {
		if req.URL.Path == "/robots.txt" || req.URL.Path == "/sitemap.xml" || req.URL.Path == "/llms.txt" || req.URL.Path == "/llms-full.txt" {
			return 404, nil, ""
		}
		requests.Add(1)
		n, _ := strconv.Atoi(strings.TrimPrefix(req.URL.Path, "/p"))
		if req.Response == nil {
			return 302, redirectTo("/p" + strconv.Itoa(n+1)), ""
		}
		return 200, htmlHeader(), sitetest.Page(req.URL.Path, "Page", "A page")
	})}
	s, err := Crawler{Client: client, Max: 2}.Crawl(context.Background(), fakeBase(t))
	if err != nil {
		t.Fatal(err)
	}
	if !s.Truncated || len(s.Pages) != 0 {
		t.Errorf("truncated %v, pages %d", s.Truncated, len(s.Pages))
	}
	if limit := 2*attemptsPerPage + 1; requests.Load() > int64(limit*2) {
		t.Errorf("%d requests for a budget of %d fetches", requests.Load(), limit)
	}
}

func TestCrawlFollowsFiveRedirectsAndNoMore(t *testing.T) {
	for hopsCount, wantRefused := range map[int]bool{5: false, 6: true} {
		client := &http.Client{Transport: fakeSite(func(req *http.Request) (int, http.Header, string) {
			n, ok := strings.CutPrefix(req.URL.Path, "/c/")
			i, _ := strconv.Atoi(n)
			switch {
			case !ok:
				return 404, nil, ""
			case i < hopsCount:
				return 301, redirectTo("/c/" + strconv.Itoa(i+1)), ""
			}
			return 200, htmlHeader(), sitetest.Page(req.URL.Path, "End", "End page")
		})}
		c := Crawler{Client: sameHostClient(client, fakeBase(t), AgentRules{})}
		r := c.page(context.Background(), fetch{path: "/c/0", url: sitetest.Base + "/c/0"}, AgentRules{})
		if refused := strings.Contains(r.why, "past"); refused != wantRefused {
			t.Errorf("%d redirects: why %q, refused %v", hopsCount, r.why, refused)
		}
	}
}

// TestRobotsWildcards holds what * and a final $ mean in a rule: the
// matcher is written by hand, so that a large robots.txt compiles nothing.
func TestRobotsWildcards(t *testing.T) {
	for _, c := range []struct {
		pattern, path string
		want          bool
	}{
		{"/*.pdf$", "/a/b.pdf", true},
		{"/*.pdf$", "/a/b.pdf?x", false},
		{"/*.pdf", "/a/b.pdf?x", true},
		{"*/x", "/a/x", true},
		{"/a*b*c", "/a-b-c-d", true},
		{"/a*b*c$", "/a-b-c-d", false},
		{"/a*b*c$", "/a-b-c-b-c", true},
		{"/a*a", "/a", false},
		{"/ab*b$", "/ab", false},
		{"/a$", "/a", true},
		{"/a$", "/ab", false},
		{"/a*$", "/abc", true},
		{"/a$b", "/a$b/c", true},
		{"/a$b", "/a", false},
	} {
		if got := robotsMatch(c.pattern, c.path); got != c.want {
			t.Errorf("pattern %q on %q: %v, want %v", c.pattern, c.path, got, c.want)
		}
	}
}

func TestRobotsMatchesNonASCIIPatterns(t *testing.T) {
	r := ParseRobots("User-agent: *\nDisallow: /café\nDisallow: /a%c3%a9b\n")
	for _, p := range []string{"/caf%C3%A9", "/caf%c3%a9/menu", "/a%C3%A9b", "/aéb"} {
		if r.Allowed("findable", p) {
			t.Errorf("%s is allowed", p)
		}
	}
	if !r.Allowed("findable", "/cafe") {
		t.Error("/cafe is blocked")
	}
}

func TestLoadDirKeepsOnePagePerPath(t *testing.T) {
	root := t.TempDir()
	for name, title := range map[string]string{"a.html": "File", "a/index.html": "Directory index"} {
		full := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(sitetest.Page("/a", title, "A page")), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s, err := LoadDir(root, fakeBase(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Pages) != 1 || s.Pages[0].Title != "File" {
		t.Fatalf("pages %+v: want only the a.html page", s.Pages)
	}
	if s.Shadowed["/a"] != "/a/" || len(s.Failed) != 0 {
		t.Errorf("shadowed %v failed %v", s.Shadowed, s.Failed)
	}
}

// TestRobotsTxtIsReadToItsLimit: Google reads the first 500 KiB of a
// robots.txt and ignores the rest, so a rule past it holds for no one. The
// file was read whole, and a crawl failed on one over 5 MB.
func TestRobotsTxtIsReadToItsLimit(t *testing.T) {
	const head, tail = "User-agent: *\nDisallow: /kept\n", "Disallow: /tail\n"
	// fill is a comment line that makes head, itself and tail n bytes long.
	fill := func(n int) string { return "#" + strings.Repeat("x", n-len(head)-len(tail)-2) + "\n" }
	for _, c := range []struct {
		name, body string
		cut        bool
		rules      []string
	}{
		{"at the limit", head + fill(MaxRobots) + tail, false, []string{"/kept", "/tail"}},
		{"only the last line's end over", head + fill(MaxRobots+1) + tail, true, []string{"/kept", "/tail"}},
		{"the last line cut short", head + fill(MaxRobots+2) + tail, true, []string{"/kept"}},
		{"a rule past the limit", head + fill(MaxRobots+100) + tail, true, []string{"/kept"}},
		{"over the limit of a page", head + strings.Repeat("# filler\n", maxBody/8) + tail, true, []string{"/kept"}},
		{"one line over the limit", "Disallow: /" + strings.Repeat("x", MaxRobots), true, nil},
		{"a rule over the limit by itself", "User-agent: *\nDisallow: /" + strings.Repeat("x", MaxRobots), true, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "robots.txt"), []byte(c.body), 0o600); err != nil {
				t.Fatal(err)
			}
			built, err := LoadDir(dir, fakeBase(t))
			if err != nil {
				t.Fatal(err)
			}
			client := &http.Client{Transport: fakeSite(func(req *http.Request) (int, http.Header, string) {
				if req.URL.Path == "/robots.txt" {
					return 200, nil, c.body
				}
				return 404, nil, ""
			})}
			live, err := Crawler{Client: client}.Crawl(context.Background(), fakeBase(t))
			if err != nil {
				t.Fatal(err)
			}
			for from, f := range map[string]File{"directory": built.Robots, "crawl": live.Robots} {
				var rules []string
				for _, g := range ParseRobots(f.Body).Groups {
					for _, r := range g.Rules {
						rules = append(rules, r.Pattern)
					}
				}
				if !f.Found || f.Cut != c.cut || !slices.Equal(rules, c.rules) {
					t.Errorf("%s: found %v, cut %v, rules %v; want cut %v, rules %v", from, f.Found, f.Cut, rules, c.cut, c.rules)
				}
			}
		})
	}
}
