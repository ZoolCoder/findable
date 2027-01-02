package check

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/zoolcoder/findable/internal/config"
	"github.com/zoolcoder/findable/internal/site"
	"github.com/zoolcoder/findable/internal/sitetest"
)

const (
	home  = "index.html"
	about = "about/index.html"
)

// load writes the fixture with edit applied and reads it back.
func load(t *testing.T, edit func(map[string]string)) site.Site {
	t.Helper()
	files := sitetest.Files()
	if edit != nil {
		edit(files)
	}
	dir := t.TempDir()
	for name, body := range files {
		path := filepath.Join(dir, name)
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	base, _ := url.Parse(sitetest.Base)
	s, err := site.LoadDir(dir, base)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func target() config.Target {
	return config.Target{Name: "example", BaseURL: sitetest.Base, LLMsTxt: &config.LLMsTxt{Title: "Example"}}
}

// replace edits one fixture file.
func replace(file, old, new string) func(map[string]string) {
	return func(f map[string]string) {
		if !strings.Contains(f[file], old) {
			panic(file + " lacks " + old)
		}
		f[file] = strings.Replace(f[file], old, new, 1)
	}
}

func head(file, tag string) func(map[string]string) { return replace(file, "</head>", tag+"</head>") }

func ld(file, json string) func(map[string]string) {
	return head(file, `<script type="application/ld+json">`+json+`</script>`)
}

const shipping = `{"@type":"Question","name":"Do you ship abroad?","acceptedAnswer":{"@type":"Answer","text":"Yes, to the EU."}}`

const job = `{"@context":"https://schema.org","@type":"JobPosting","title":"Welder","description":"Weld.","datePosted":"2026-09-01",
"hiringOrganization":{"@type":"Organization","name":"Example"},"jobLocation":{"@type":"Place"},
"baseSalary":{"@type":"MonetaryAmount"},"employmentType":"FULL_TIME","validThrough":"2026-12-31"}`

const (
	homeDesc  = "Example makes widgets for workshops of every size, shipped across Europe."
	aboutDesc = "Who makes Example widgets, where the workshop is, and how to reach us."
)

func metaDesc(desc string) string { return `<meta name="description" content="` + desc + `">` }

func alts(pairs ...string) string {
	var b strings.Builder
	for i := 0; i < len(pairs); i += 2 {
		b.WriteString(`<link rel="alternate" hreflang="` + pairs[i] + `" href="` + sitetest.Base + pairs[i+1] + `">`)
	}
	return b.String()
}

// i18n adds a /ro page and gives every page its alternates; over replaces
// the alternates of one file.
func i18n(over map[string]string) func(map[string]string) {
	const ro = "ro/index.html"
	return func(f map[string]string) {
		f[ro] = sitetest.Page("/ro", "Exemplu widgeturi pentru fiecare atelier", "Exemplu face widgeturi pentru ateliere de toate dimensiunile, livrate in Europa.", "/")
		replace(ro, `<html lang="en">`, `<html lang="ro">`)(f)
		replace("sitemap.xml", "</urlset>", "<url><loc>"+sitetest.Base+"/ro</loc></url></urlset>")(f)
		replace(home, "</main>", `<a href="/ro">ro</a></main>`)(f)
		for file, a := range map[string]string{
			home:  alts("en", "/", "ro", "/ro", "x-default", "/"),
			ro:    alts("ro", "/ro", "en", "/", "x-default", "/"),
			about: alts("en", "/about", "x-default", "/about"),
		} {
			if o, ok := over[file]; ok {
				a = o
			}
			head(file, a)(f)
		}
	}
}

var enRo = func(t *config.Target) { t.Locales = []string{"en", "ro"} }

// appShell adds a page whose body is only the given root element and the
// script that fills it in a browser.
func appShell(root string) func(map[string]string) {
	return func(f map[string]string) {
		page := sitetest.Page("/app", "The widget configurator app", "Configure a widget for your workshop and see its price before you order.")
		f["app/index.html"] = page[:strings.Index(page, "<main>")] + root + `<script type="module" src="/assets/app.js"></script></body></html>`
		replace("sitemap.xml", "</urlset>", "<url><loc>"+sitetest.Base+"/app</loc></url></urlset>")(f)
		replace(home, "</main>", `<a href="/app">app</a></main>`)(f)
	}
}

// relativeLinks adds a post whose links only resolve against the
// directory its index.html is served at.
func relativeLinks(f map[string]string) {
	const desc = "A post about widgets, with links relative to the directory it is served at."
	f["blog/post/index.html"] = sitetest.Page("/blog/post", "Blog post about widgets today", desc, "other", "../x")
	f["blog/post/other/index.html"] = sitetest.Page("/blog/post/other", "Another post about widgets", desc+" Other.", "/blog/post")
	f["blog/x/index.html"] = sitetest.Page("/blog/x", "A page next to the blog post", desc+" X.", "/blog/post")
	replace(home, "</main>", `<a href="/blog/post">post</a></main>`)(f)
	replace("sitemap.xml", "</urlset>", "<url><loc>"+sitetest.Base+"/blog/post</loc></url><url><loc>"+sitetest.Base+"/blog/post/other</loc></url><url><loc>"+sitetest.Base+"/blog/x</loc></url></urlset>")(f)
}

// moveAbout serves the about page at /story, a path nothing recognises.
func moveAbout(f map[string]string) {
	for _, file := range []string{home, about, "sitemap.xml"} {
		f[file] = strings.ReplaceAll(f[file], "/about", "/story")
	}
	f["story/index.html"] = f[about]
	delete(f, about)
}

func noOrganization(f map[string]string) {
	replace(home, `"@type":"Organization"`, `"@type":"Thing"`)(f)
	replace(about, `"@type":"Organization"`, `"@type":"Thing"`)(f)
}

func TestChecks(t *testing.T) {
	now = func() time.Time { return time.Date(2026, 10, 13, 0, 0, 0, 0, time.UTC) }
	t.Cleanup(func() { now = time.Now })

	for _, c := range []struct {
		name   string
		edit   func(map[string]string)
		target func(*config.Target)
		want   []string
		pages  map[string][]string
	}{
		{name: "clean fixture"},
		{name: "title missing", edit: replace(home, "<title>Example widgets for every workshop</title>", ""), want: []string{"meta.title.missing"}},
		{name: "title too long", edit: replace(home, "<title>Example", "<title>"+strings.Repeat("Long ", 12)), want: []string{"meta.title.length"}},
		{name: "duplicate title", edit: replace(about, "<title>About Example and the people behind it", "<title>Example widgets for every workshop"), want: []string{"meta.title.duplicate"}, pages: map[string][]string{"meta.title.duplicate": {"/", "/about"}}},
		{name: "no h1, no lang, image without alt", edit: func(f map[string]string) {
			replace(home, `<html lang="en">`, "<html>")(f)
			replace(home, "<h1>Example widgets for every workshop</h1>", `<img src="a.png">`)(f)
		}, want: []string{"img.alt.missing", "meta.h1.missing", "meta.lang.missing"}},
		{name: "canonical on another host", edit: replace(about, `href="https://example.com/about"`, `href="https://other.example/about"`),
			want: []string{"meta.canonical.host", "sitemap.url.canonical"}},
		{name: "relative canonical", edit: replace(about, `href="https://example.com/about"`, `href="/about"`), want: []string{"meta.canonical.relative"}},
		{name: "canonical to a path with no page", edit: replace(about, `href="https://example.com/about"`, `href="https://example.com/nowhere"`),
			want: []string{"meta.canonical.target", "sitemap.url.canonical"}},
		{name: "preview limits written with a space are not noindex", edit: head(about, `<meta name="robots" content="index, follow, max-image-preview: none, max-video-preview: -1">`)},
		{name: "max-snippet: 0 written with a space", edit: head(about, `<meta name="robots" content="max-snippet: 0">`), want: []string{"index.nosnippet"}},
		{name: "robots none", edit: head(about, `<meta name="robots" content="NONE">`), want: []string{"index.noindex", "index.noindex.listed"}},
		{name: "page drawn by JavaScript", edit: appShell(`<div id="app"><!----></div>`), want: []string{"content.unrendered", "meta.h1.missing"},
			pages: map[string][]string{"content.unrendered": {"/app"}}},
		{name: "page drawn by JavaScript with the thin floor off", edit: appShell(`<div id="app"></div>`), target: func(t *config.Target) { t.MinWords = -1 },
			want: []string{"content.unrendered", "meta.h1.missing"}},
		{name: "page drawn by JavaScript into another root", edit: appShell("<div id=q-app>\n</div>"), want: []string{"content.unrendered", "meta.h1.missing"}},
		{name: "empty root beside a page of text", edit: replace(about, "</main>", `</main><div id="root"></div><script src="/a.js"></script>`)},
		{name: "prerendered app root", edit: func(f map[string]string) {
			replace(about, "<main>", `<div id="app"><main>`)(f)
			replace(about, "</main>", `</main></div><script type="module" src="/a.js"></script>`)(f)
		}},
		{name: "script loaded over http", edit: head(about, `<script src="http://cdn.example.net/w.js"></script>`), want: []string{"content.mixed"}},
		{name: "stylesheet loaded over http", edit: head(about, `<link rel="stylesheet" href="HTTP://cdn.example.net/a.css">`), want: []string{"content.mixed"}},
		{name: "image and frame loaded over http", edit: replace(about, "</main>", `<img src="http://example.com/a.png" alt="a"><iframe src="http://maps.example.net/e" title="map"></iframe></main>`),
			want: []string{"content.mixed"}},
		{name: "https resources and a link to an http site", edit: func(f map[string]string) {
			head(about, `<script src="https://cdn.example.net/w.js"></script><link rel="stylesheet" href="//cdn.example.net/a.css"><link rel="preconnect" href="http://cdn.example.net">`)(f)
			replace(about, "</main>", `<a href="http://other.example.net/">another site</a><img src="/a.png" alt="a"></main>`)(f)
		}},
		{name: "icon link with no name", edit: replace(home, "</main>", `<a href="/about"><svg viewBox="0 0 1 1"><path d="M0 0"/></svg></a><a href="https://x.com/example"><img src="/x.png" alt=""></a></main>`),
			want: []string{"links.text.missing"}},
		{name: "links named by label, alt or svg title", edit: replace(home, "</main>", `<a href="/about" aria-label="About us"><svg></svg></a>
<a href="/about"><img src="/logo.png" alt="About Example"></a><a href="/about"><svg><title>About</title></svg></a>
<a href="/about" title="About us"><i class="icon"></i></a><a href="/about"><span> About </span></a></main>`)},
		{name: "second title from the template", edit: head(about, `<title>Example, the template's own title</title>`), want: []string{"meta.title.multiple"}},
		{name: "second description from the template", edit: head(about, `<meta name="description" content="The template's description, the same words on every page of this site.">`),
			want: []string{"meta.description.multiple"}},
		{name: "title and description written twice with the same words", edit: func(f map[string]string) {
			head(home, `<title>Example widgets for every workshop</title>`)(f)
			replace(about, `<meta name="description"`, `<meta name="description" content=""><meta name="description"`)(f)
		}},
		{name: "canonical with the host in capitals", edit: replace(about, `rel="canonical" href="https://example.com/about"`, `rel="canonical" href="HTTPS://Example.COM/about"`)},
		{name: "stray noindex", edit: head(about, `<meta name="robots" content="noindex">`), want: []string{"index.noindex", "index.noindex.listed"}},
		{name: "intended noindex still in the sitemap", edit: head(about, `<meta name="robots" content="noindex">`),
			target: func(t *config.Target) { t.Noindex = []string{"/about"} }, want: []string{"index.noindex.listed"}},
		{name: "article without author or dates", edit: ld(home, `{"@type":"BlogPosting","headline":"Widgets"}`), want: []string{"schema.article.author", "schema.article.dates"}},
		{name: "article with a non-ISO date", edit: ld(home, `{"@type":"Article","author":{"@type":"Person","name":"Ana"},"datePublished":"23/10/2026","dateModified":"2026-10-23"}`), want: []string{"schema.article.dates"}},
		{name: "complete article", edit: ld(home, `{"@type":"NewsArticle","author":[{"@type":"Organization","name":"Example"}],"datePublished":"2026-10-23T09:00:00+02:00","dateModified":"2026-10-23"}`)},
		{name: "about page names nobody", edit: replace(about, ","+sitetest.Person, ""), want: []string{"about.people.missing"}},
		{name: "about page names a founder", edit: func(f map[string]string) {
			replace(about, ","+sitetest.Person, "")(f)
			replace(about, `"sameAs":["https://github.com/example"]}`, `"sameAs":["https://github.com/example"],"founder":{"@type":"Person","name":"Ana Example"}}`)(f)
		}},
		{name: "about page under a locale prefix", edit: func(f map[string]string) {
			moveAbout(f)
			f["ro/about/index.html"] = strings.ReplaceAll(f["story/index.html"], "/story", "/ro/about")
			replace(home, "</main>", `<a href="/ro/about">ro</a></main>`)(f)
			replace("sitemap.xml", "</urlset>", "<url><loc>"+sitetest.Base+"/ro/about</loc></url></urlset>")(f)
		}, target: enRo, want: []string{"hreflang.missing", "meta.description.duplicate", "meta.lang.mismatch", "meta.title.duplicate"}},
		{name: "about page found by AboutPage type", edit: func(f map[string]string) {
			moveAbout(f)
			ld("story/index.html", `{"@type":"AboutPage","name":"Story"}`)(f)
		}},
		{name: "no about page", edit: moveAbout, want: []string{"about.missing"}},
		{name: "broken link", edit: replace(home, "</main>", `<a href="/nope">x</a></main>`), want: []string{"links.broken"}},
		{name: "link to a document the build holds", edit: func(f map[string]string) {
			replace(home, "</main>", `<a href="/files/price%20list.docx">x</a> <a href="/feed.rss">y</a></main>`)(f)
			f["files/price list.docx"], f["feed.rss"] = "PK", "<rss/>"
		}},
		{name: "link to a document the build lacks", edit: replace(home, "</main>", `<a href="/files/gone.docx">x</a></main>`), want: []string{"links.broken"}},
		{name: "page whose path ends like a script", edit: func(f map[string]string) {
			replace(home, "</main>", `<a href="/blog/using-node.js/">x</a></main>`)(f)
			replace("sitemap.xml", "</urlset>", "<url><loc>https://example.com/blog/using-node.js</loc></url></urlset>")(f)
			f["blog/using-node.js/index.html"] = sitetest.Page("/blog/using-node.js", "Using Node.js in the workshop", "How the workshop uses Node.js to plan every widget order.", "/")
		}},
		{name: "orphan", edit: replace(home, `<a href="/about">/about</a>`, ""), want: []string{"links.orphan"}},
		{name: "no sitemap", edit: func(f map[string]string) {
			delete(f, "sitemap.xml")
			f["robots.txt"] = "User-agent: *\nAllow: /\n"
		}, want: []string{"robots.sitemap", "sitemap.missing"}},
		{name: "the sitemap robots.txt names is not in the build", edit: func(f map[string]string) { delete(f, "sitemap.xml") }, want: []string{"sitemap.invalid"}},
		{name: "sitemap lists a missing page and another host", edit: replace("sitemap.xml", "</urlset>",
			"<url><loc>https://example.com/gone</loc></url><url><loc>https://other.example/x</loc></url></urlset>"),
			want: []string{"sitemap.url.host", "sitemap.url.unknown"}},
		{name: "page left out of the sitemap", edit: replace("sitemap.xml", "<url><loc>https://example.com/about</loc></url>", ""), want: []string{"sitemap.page.missing"}},
		{name: "robots blocks Googlebot", edit: func(f map[string]string) {
			f["robots.txt"] = "User-agent: Googlebot\nDisallow: /\n"
		}, want: []string{"robots.blocks.all", "robots.sitemap"}},
		{name: "robots keeps Googlebot off one page", edit: func(f map[string]string) {
			f["robots.txt"] = sitetest.Robots + "\nUser-agent: Googlebot\nDisallow: /about/\n"
		}, want: []string{"index.blocked"}, pages: map[string][]string{"index.blocked": {"/about"}}},
		{name: "robots keeps every crawler off one page", edit: func(f map[string]string) {
			f["robots.txt"] = "User-agent: *\nDisallow: /about\n\nSitemap: " + sitetest.Base + "/sitemap.xml\n"
		}, want: []string{"index.blocked"}, pages: map[string][]string{"index.blocked": {"/about"}}},
		{name: "robots blocks a page that is noindex on purpose", edit: func(f map[string]string) {
			f["robots.txt"] = sitetest.Robots + "\nUser-agent: Googlebot\nDisallow: /about/\n"
			head(about, `<meta name="robots" content="noindex">`)(f)
			replace("sitemap.xml", "<url><loc>https://example.com/about</loc></url>", "")(f)
		}, target: func(t *config.Target) { t.Noindex = []string{"/about"} }},
		{name: "robots disallow that a longer allow overrides", edit: func(f map[string]string) {
			f["robots.txt"] = sitetest.Robots + "\nUser-agent: Googlebot\nDisallow: /ab\nAllow: /about/\n"
		}},
		{name: "nosnippet in meta robots", edit: head(about, `<meta name="robots" content="index, NoSnippet">`), want: []string{"index.nosnippet"},
			pages: map[string][]string{"index.nosnippet": {"/about"}}},
		{name: "max-snippet of zero", edit: head(about, `<meta name="googlebot" content="max-snippet:0">`), want: []string{"index.nosnippet"}},
		{name: "max-snippet that allows a snippet", edit: func(f map[string]string) {
			head(home, `<meta name="robots" content="max-snippet:50, max-image-preview:large">`)(f)
			head(about, `<meta name="robots" content="max-snippet:-1">`)(f)
		}},
		{name: "nosnippet on a noindex page", edit: func(f map[string]string) {
			head(about, `<meta name="robots" content="noindex, nosnippet">`)(f)
			replace("sitemap.xml", "<url><loc>https://example.com/about</loc></url>", "")(f)
		}, target: func(t *config.Target) { t.Noindex = []string{"/about"} }},
		{name: "relative og:image", edit: replace(home, `<meta property="og:image" content="https://example.com/og.jpg">`, `<meta property="og:image" content="/og.jpg">`),
			want: []string{"social.og.image"}},
		{name: "protocol-relative og:image", edit: replace(home, `<meta property="og:image" content="https://example.com/og.jpg">`, `<meta property="og:image" content="//cdn.example.com/og.jpg">`),
			want: []string{"social.og.image"}},
		{name: "two canonical links that disagree", edit: head(about, `<link rel="canonical" href="https://example.com/about/">`), want: []string{"meta.canonical.multiple"},
			pages: map[string][]string{"meta.canonical.multiple": {"/about"}}},
		{name: "the same canonical link twice", edit: head(about, `<link rel="canonical" href="https://example.com/about">`)},
		{name: "an element that ends the head above the canonical", edit: replace(about, `<link rel="canonical"`, `<img src="/pixel.gif" alt=""><link rel="canonical"`), want: []string{"meta.canonical.body"},
			pages: map[string][]string{"meta.canonical.body": {"/about"}}},
		{name: "canonical link in the body", edit: func(f map[string]string) {
			replace(about, `<link rel="canonical" href="https://example.com/about">`, "")(f)
			replace(about, "<body>", `<body><link rel="canonical" href="https://example.com/about">`)(f)
		}, want: []string{"meta.canonical.body"}},
		{name: "noindex for Bing only", edit: head(about, `<meta name="bingbot" content="noindex">`), want: []string{"index.noindex", "index.noindex.listed"}},
		{name: "no viewport", edit: replace(about, `<meta name="viewport" content="width=device-width, initial-scale=1">`, ""), want: []string{"meta.viewport.missing"},
			pages: map[string][]string{"meta.viewport.missing": {"/about"}}},
		{name: "empty viewport", edit: replace(about, `content="width=device-width, initial-scale=1"`, `content=""`), want: []string{"meta.viewport.missing"}},
		{name: "misspelt robots directive", edit: func(f map[string]string) {
			f["robots.txt"] = sitetest.Robots + "\nUser-agent: *\nDissallow: /private\nDissallow: /tmp\n"
		}, want: []string{"robots.typo"}},
		{name: "robots directives findable does not read", edit: func(f map[string]string) {
			f["robots.txt"] = sitetest.Robots + "Crawl-delay: 5\nHost: example.com\nContent-Signal: ai-train=no\n"
		}},
		{name: "robots.txt over the size crawlers read", edit: func(f map[string]string) {
			f["robots.txt"] = sitetest.Robots + strings.Repeat("# filler\n", 60000) + "Disallow: /about\n"
		}, want: []string{"robots.size"}},
		{name: "a sitemap line past the size crawlers read", edit: func(f map[string]string) {
			f["robots.txt"] = strings.Repeat("# filler\n", 60000) + sitetest.Robots
		}, want: []string{"robots.sitemap", "robots.size"}},
		{name: "no robots.txt", edit: func(f map[string]string) { delete(f, "robots.txt") }, want: []string{"robots.missing"}},
		{name: "AI search crawler blocked against policy", edit: func(f map[string]string) {
			f["robots.txt"] = sitetest.Robots + "\nUser-agent: OAI-SearchBot\nDisallow: /\n"
		}, want: []string{"ai.crawler.blocked"}},
		{name: "a newer vendor's search crawler blocked against policy", edit: func(f map[string]string) {
			f["robots.txt"] = sitetest.Robots + "\nUser-agent: amzn-searchbot\nUser-agent: DuckAssistBot\nDisallow: /\n"
		}, want: []string{"ai.crawler.blocked"}},
		{name: "training crawlers let in against policy", target: func(t *config.Target) { t.AICrawlers.Training = "block" }, want: []string{"ai.crawler.allowed"}},
		{name: "no llms.txt and none configured", target: func(t *config.Target) { t.LLMsTxt = nil }, want: []string{"ai.llms.missing"}},
		{name: "llms.txt present, no llms-full.txt, full not set", edit: func(f map[string]string) { f["llms.txt"] = "# Example\n" }, want: []string{"ai.llms.full.missing"}},
		{name: "llms.txt present, full set", target: func(t *config.Target) { t.LLMsTxt.Full = true }, edit: func(f map[string]string) { f["llms.txt"] = "# Example\n" }},
		{name: "llms.txt links a markdown copy the build holds", target: func(t *config.Target) { t.LLMsTxt.Full = true }, edit: func(f map[string]string) {
			f["llms.txt"], f["about.md"] = "# Example\n\n- [About](https://example.com/about.md)\n", "# About\n"
		}},
		{name: "llms.txt malformed with a dead link", edit: func(f map[string]string) {
			f["llms.txt"] = "Example\n\n- [About](https://example.com/about)\n- [Gone](/gone)\n"
		}, want: []string{"ai.llms.format", "ai.llms.full.missing", "ai.llms.link"}},
		{name: "relative links in a directory page", edit: relativeLinks},
		{name: "title under the minimum", edit: replace(home, "<title>Example widgets for every workshop</title>", "<title>Example</title>"), want: []string{"meta.title.length"}},
		{name: "short identical titles", edit: func(f map[string]string) {
			replace(home, "<title>Example widgets for every workshop", "<title>Home | Acme")(f)
			replace(about, "<title>About Example and the people behind it", "<title>Home | Acme")(f)
		}, want: []string{"meta.title.duplicate", "meta.title.length"}},
		{name: "description missing", edit: replace(home, metaDesc(homeDesc), ""), want: []string{"meta.description.missing"}},
		{name: "description too long", edit: replace(home, metaDesc(homeDesc), metaDesc(strings.Repeat("x", 161))), want: []string{"meta.description.length"}},
		{name: "description too short", edit: replace(home, metaDesc(homeDesc), metaDesc(strings.Repeat("x", 49))), want: []string{"meta.description.length"}},
		{name: "duplicate description", edit: replace(about, metaDesc(aboutDesc), metaDesc(homeDesc)), want: []string{"meta.description.duplicate"}},
		{name: "short identical descriptions", edit: func(f map[string]string) {
			replace(home, metaDesc(homeDesc), metaDesc("Acme staffing for everyone"))(f)
			replace(about, metaDesc(aboutDesc), metaDesc("Acme staffing for everyone"))(f)
		}, want: []string{"meta.description.duplicate", "meta.description.length"}},
		{name: "canonical missing", edit: replace(about, `<link rel="canonical" href="https://example.com/about">`, ""), want: []string{"meta.canonical.missing"}},
		{name: "canonical does not parse", edit: replace(about, `href="https://example.com/about"`, `href="http://[::1"`),
			want: []string{"meta.canonical.host", "sitemap.url.canonical"}},
		{name: "no og image", edit: replace(home, `<meta property="og:image" content="https://example.com/og.jpg">`, ""), want: []string{"social.og.missing"}},
		{name: "empty h1", edit: replace(home, "<h1>Example widgets for every workshop</h1>", `<h1> <span></span></h1>`), want: []string{"meta.h1.missing"}},
		{name: "h1 that is a logo with alt text", edit: replace(home, "<h1>Example widgets for every workshop</h1>", `<h1><img src="l.png" alt="Example widgets"></h1>`)},
		{name: "h1 that is an image without alt text", edit: replace(home, "<h1>Example widgets for every workshop</h1>", `<h1><img src="l.png" alt=""></h1>`), want: []string{"meta.h1.missing"}},
		{name: "relative link under a base href", edit: func(f map[string]string) {
			f["blog/post/index.html"] = strings.Replace(sitetest.Page("/blog/post", "A post about widgets", "What a widget is, how to choose one and how to look after it.", "about"),
				"<head>", `<head><base href="/">`, 1)
			replace(home, "</main>", `<a href="/blog/post/">Post</a></main>`)(f)
			replace("sitemap.xml", "</urlset>", "<url><loc>"+sitetest.Base+"/blog/post</loc></url></urlset>")(f)
		}},
		{name: "two h1", edit: replace(home, "</main>", "<h1>Two</h1></main>"), want: []string{"meta.h1.multiple"}},
		{name: "sitemap lists a PDF", edit: replace("sitemap.xml", "</urlset>", "<url><loc>https://example.com/files/brochure.pdf</loc></url></urlset>")},
		{name: "sitemap lastmod without a zone offset", edit: replace("sitemap.xml", "</loc>", "</loc><lastmod>2026-09-01T12:00:00</lastmod>"), want: []string{"sitemap.lastmod"}},
		{name: "sitemap lastmod as a day", edit: replace("sitemap.xml", "</loc>", "</loc><lastmod>2026-09-01</lastmod>")},
		{name: "sitemap does not parse", edit: func(f map[string]string) { f["sitemap.xml"] = "<nope" }, want: []string{"sitemap.invalid", "sitemap.page.missing"}},
		{name: "hreflang pair is clean", edit: i18n(nil), target: enRo},
		{name: "locale page keeps the template's lang", edit: func(f map[string]string) {
			i18n(nil)(f)
			replace("ro/index.html", `<html lang="ro">`, `<html lang="en">`)(f)
		}, target: enRo, want: []string{"meta.lang.mismatch"}, pages: map[string][]string{"meta.lang.mismatch": {"/ro"}}},
		{name: "lang with a region matches its locale", edit: func(f map[string]string) {
			i18n(nil)(f)
			replace("ro/index.html", `<html lang="ro">`, `<html lang="RO-ro">`)(f)
			replace(home, `<html lang="en">`, `<html lang="en_GB">`)(f)
		}, target: enRo},
		{name: "lang is not compared without locales", edit: replace(about, `<html lang="en">`, `<html lang="ro">`)},
		{name: "hreflang pair with region codes is clean", edit: i18n(map[string]string{
			home:            alts("en-US", "/", "ro-RO", "/ro", "x-default", "/"),
			"ro/index.html": alts("en-US", "/", "ro-RO", "/ro", "x-default", "/"),
		}), target: enRo},
		{name: "hreflang region code points the page's own language elsewhere", edit: i18n(map[string]string{
			home:            alts("en-US", "/about", "ro-RO", "/ro", "x-default", "/"),
			"ro/index.html": alts("en-US", "/", "ro-RO", "/ro", "x-default", "/"),
		}), target: enRo, want: []string{"hreflang.reciprocal", "hreflang.self"}},
		{name: "hreflang alternate does not link back", edit: i18n(map[string]string{"ro/index.html": alts("ro", "/ro", "x-default", "/")}), target: enRo,
			want: []string{"hreflang.reciprocal"}, pages: map[string][]string{"hreflang.reciprocal": {"/"}}},
		{name: "hreflang without x-default", edit: i18n(map[string]string{"ro/index.html": alts("ro", "/ro", "en", "/")}), target: enRo,
			want: []string{"hreflang.xdefault"}},
		{name: "hreflang omits the page itself", edit: i18n(map[string]string{about: alts("x-default", "/about")}), target: enRo,
			want: []string{"hreflang.self"}, pages: map[string][]string{"hreflang.self": {"/about"}}},
		{name: "hreflang code is not a language", edit: i18n(map[string]string{home: alts("en", "/", "ro", "/ro", "english", "/", "x-default", "/")}), target: enRo,
			want: []string{"hreflang.invalid"}},
		{name: "hreflang code with a script and a region", edit: i18n(map[string]string{home: alts("en", "/", "ro", "/ro", "zh-Hant-TW", "/", "x-default", "/")}), target: enRo},
		{name: "hreflang code ends in a hyphen", edit: i18n(map[string]string{home: alts("en", "/", "ro", "/ro", "en-", "/", "x-default", "/")}), target: enRo,
			want: []string{"hreflang.invalid"}},
		{name: "hreflang missing", target: func(t *config.Target) { t.Locales = []string{"en", "ro"} }, want: []string{"hreflang.missing"}},
		{name: "thin content", target: func(t *config.Target) { t.MinWords = 1000 }, want: []string{"content.thin"}},
		{name: "invalid JSON-LD", edit: ld(home, "{broken"), want: []string{"schema.invalid.json"}},
		{name: "expected type missing", target: func(t *config.Target) {
			t.Schema = []config.SchemaRule{{Path: "/about", Types: []string{"BreadcrumbList"}}}
		}, want: []string{"schema.expected"}},
		{name: "valid JobPosting", edit: ld(about, job)},
		{name: "expired JobPosting", edit: ld(about, strings.Replace(job, "2026-12-31", "2026-10-01", 1)), want: []string{"schema.jobposting.expired"}},
		{name: "JobPosting short of fields", edit: ld(about, `{"@type":"JobPosting","title":"Welder","hiringOrganization":{"@type":"Organization"}}`),
			want: []string{"schema.jobposting.recommended", "schema.jobposting.required"}},
		{name: "JobPosting names its organisation by @id", edit: ld(about, "["+strings.Replace(job, `{"@type":"Organization","name":"Example"}`, `{"@id":"#org"}`, 1)+
			`,{"@type":"Organization","@id":"#org","name":"Example","url":"/","logo":"/l.png","sameAs":["https://github.com/example"]}]`)},
		{name: "JobPosting names an @id the page does not define", edit: ld(about, strings.Replace(job, `{"@type":"Organization","name":"Example"}`, `{"@id":"#org"}`, 1)),
			want: []string{"schema.jobposting.required"}},
		{name: "expired JobPosting with a compact zone offset", edit: ld(about, strings.Replace(job, "2026-12-31", "2026-10-01T17:00:00+0000", 1)), want: []string{"schema.jobposting.expired"}},
		{name: "article dated with a compact zone offset", edit: ld(home, `{"@type":"Article","author":{"@type":"Person","name":"Ana"},"datePublished":"2026-10-23T09:00:00+0000","dateModified":"2026-10-23T09:00:00.000Z"}`)},
		{name: "FAQPage with no questions", edit: ld(about, `{"@type":"FAQPage"}`), want: []string{"schema.faq.items"}},
		{name: "FAQ question with no answer text", edit: ld(about, `{"@type":"FAQPage","mainEntity":[`+shipping+`,
			{"@type":"Question","name":"How long is the warranty?","acceptedAnswer":{"@type":"Answer","text":" "}}]}`), want: []string{"schema.faq.items"}},
		{name: "FAQ question with no answer", edit: ld(about, `{"@type":"FAQPage","mainEntity":[{"@type":"Question","name":"How long is the warranty?"}]}`), want: []string{"schema.faq.items"}},
		{name: "FAQ question with no name", edit: ld(about, `{"@type":"FAQPage","mainEntity":{"@type":"Question","acceptedAnswer":{"@type":"Answer","text":"Two years."}}}`),
			want: []string{"schema.faq.items"}},
		{name: "FAQPage with one question written as an object", edit: ld(about, `{"@type":"FAQPage","mainEntity":`+shipping+`}`)},
		{name: "FAQ questions named by @id", edit: ld(about, `{"@graph":[{"@type":"FAQPage","mainEntity":[{"@id":"#q1"},{"@id":"https://example.org/elsewhere#q"}]},
			{"@id":"#q1","@type":"Question","name":"Do you ship abroad?","acceptedAnswer":[{"@type":"Answer","text":"Yes, to the EU."}]}]}`)},
		{name: "FAQ question named by @id with no answer", edit: ld(about, `{"@graph":[{"@type":"FAQPage","mainEntity":[{"@id":"#q1"}]},
			{"@id":"#q1","@type":"Question","name":"Do you ship abroad?"}]}`), want: []string{"schema.faq.items"}},
		{name: "Product with a priced offer", edit: ld(about, `{"@type":"Product","name":"Widget","offers":{"@type":"Offer","price":"19.90","priceCurrency":"EUR"}}`)},
		{name: "Product with a rating and no offer", edit: ld(about, `{"@type":"Product","name":"Widget","aggregateRating":{"@type":"AggregateRating","ratingValue":4.6,"reviewCount":12}}`)},
		{name: "Product with a price range and a price specification", edit: ld(about, `{"@type":"Product","name":"Widget","offers":[{"@type":"AggregateOffer","lowPrice":9,"priceCurrency":"EUR"},
			{"@type":"Offer","priceSpecification":{"@type":"PriceSpecification","price":0,"priceCurrency":"EUR"}}]}`)},
		{name: "Product with an offer named by @id", edit: ld(about, `{"@graph":[{"@type":"Product","name":"Widget","offers":[{"@id":"#o1"},{"@id":"https://example.org/elsewhere#o"}]},
			{"@id":"#o1","@type":"Offer","price":0}]}`)},
		{name: "Product with no name", edit: ld(about, `{"@type":"Product","offers":{"@type":"Offer","price":"19.90"}}`), want: []string{"schema.product.fields"}},
		{name: "Product with no offer, review or rating", edit: ld(about, `{"@type":"Product","name":"Widget","description":"A widget."}`), want: []string{"schema.product.fields"}},
		{name: "Product offer with no price", edit: ld(about, `{"@type":"Product","name":"Widget","offers":{"@type":"Offer","availability":"https://schema.org/InStock"}}`),
			want: []string{"schema.product.fields"}},
		{name: "Product offer named by @id with no price", edit: ld(about, `{"@graph":[{"@type":"Product","name":"Widget","offers":{"@id":"#o1"}},
			{"@id":"#o1","@type":"Offer","priceCurrency":"EUR"}]}`), want: []string{"schema.product.fields"}},
		{name: "breadcrumb positions as strings", edit: ld(about, `{"@type":"BreadcrumbList","itemListElement":[{"position":"1","name":"H","item":"/"},{"position":"2","name":"A"}]}`)},
		{name: "breadcrumb position that is not a number", edit: ld(about, `{"@type":"BreadcrumbList","itemListElement":[{"position":"first","name":"H"}]}`),
			want: []string{"schema.breadcrumb.position"}},
		{name: "expected type nested in another node", edit: ld(about, `{"@type":"WebPage","breadcrumb":{"@type":"BreadcrumbList","itemListElement":[{"position":1,"name":"H"}]}}`), target: func(t *config.Target) {
			t.Schema = []config.SchemaRule{{Path: "/about", Types: []string{"BreadcrumbList"}}}
		}},
		{name: "deeper LocalBusiness subtype without address or phone", edit: ld(about, `{"@type":"Dentist","name":"Example"}`),
			want: []string{"schema.localbusiness.fields", "schema.organization.fields", "schema.organization.sameas"}},
		{name: "JobPosting on a listing", edit: ld(about, "["+job+","+job+"]"), want: []string{"schema.jobposting.listing"}},
		{name: "breadcrumb with no items", edit: ld(about, `{"@type":"BreadcrumbList","itemListElement":[]}`), want: []string{"schema.breadcrumb.items"}},
		{name: "breadcrumb without a name", edit: ld(about, `{"@type":"BreadcrumbList","itemListElement":[{"position":1}]}`), want: []string{"schema.breadcrumb.items"},
			pages: map[string][]string{"schema.breadcrumb.items": {"/about"}}},
		{name: "breadcrumb named by its item", edit: ld(about, `{"@type":"BreadcrumbList","itemListElement":[{"position":1,"item":{"name":"H"}}]}`)},
		{name: "breadcrumb first crumb without a URL", edit: ld(about, `{"@type":"BreadcrumbList","itemListElement":[{"position":1,"name":"H"},{"position":2,"name":"A"}]}`),
			want: []string{"schema.breadcrumb.items"}},
		{name: "@type as an array", edit: ld(about, `{"@type":["Organization","LocalBusiness"],"name":"Example","address":"1 Road","telephone":"+44 1 2","url":"/","logo":"/l.png","sameAs":["https://github.com/example"]}`),
			target: func(t *config.Target) { t.Business = &config.Business{Name: "Example", Phones: []string{"+44 1 2"}} }},
		{name: "no business markup", edit: noOrganization,
			target: func(t *config.Target) { t.Business = &config.Business{Name: "Example"} }, want: []string{"local.schema.missing"}},
		{name: "breadcrumb out of order", edit: ld(about, `{"@type":"BreadcrumbList","itemListElement":[{"position":2,"name":"Home","item":"/"}]}`),
			want: []string{"schema.breadcrumb.position"}},
		{name: "branch name matches the business", edit: ld(about, `{"@type":"EmploymentAgency","name":"Example — Leeds","address":"1 Road","telephone":"+44 1 2","url":"/","logo":"/l.png","sameAs":["https://github.com/example"]}`),
			target: func(t *config.Target) { t.Business = &config.Business{Name: "Example", Phones: []string{"+44 (1) 2"}} }},
		{name: "NAP mismatch", edit: ld(about, `{"@type":"EmploymentAgency","name":"Examples Ltd","address":"1 Road","telephone":"+44 9","url":"/","logo":"/l.png","sameAs":["https://github.com/example"]}`),
			target: func(t *config.Target) { t.Business = &config.Business{Name: "Example", Phones: []string{"+44 1 2"}} },
			want:   []string{"local.nap.mismatch"}},
		{name: "Organization without a logo", edit: ld(about, `{"@type":"Organization","name":"Example","url":"/","sameAs":["https://github.com/example"]}`),
			want: []string{"schema.organization.fields"}},
		{name: "LocalBusiness without address or phone", edit: ld(about, `{"@type":"LocalBusiness","name":"Example"}`),
			want: []string{"schema.localbusiness.fields", "schema.organization.fields", "schema.organization.sameas"}},
		{name: "local business subtype without sameAs", edit: ld(about, `{"@type":"EmploymentAgency","name":"Example","address":"1 Road","telephone":"1","url":"/","logo":"/l.png"}`),
			want: []string{"schema.organization.sameas"}},
		{name: "Organization and LocalBusiness without sameAs", edit: ld(about, `{"@type":["Organization","LocalBusiness"],"name":"Example","address":"1 Road","telephone":"1","url":"/","logo":"/l.png"}`),
			want: []string{"schema.organization.sameas"}},
		{name: "article author as an @id reference", edit: ld(home, `{"@graph":[{"@type":"Article","author":{"@id":"#ana"},"datePublished":"2026-10-23","dateModified":"2026-10-23"},{"@type":"Person","@id":"#ana","name":"Ana"}]}`)},
		{name: "article author reference with no node", edit: ld(home, `{"@type":"Article","author":{"@id":"#ana"},"datePublished":"2026-10-23","dateModified":"2026-10-23"}`),
			want: []string{"schema.article.author"}},
		{name: "article author as a string", edit: ld(home, `{"@type":"Article","author":"Ana Example","datePublished":"2026-10-23","dateModified":"2026-10-23"}`)},
		{name: "article dates without seconds", edit: ld(home, `{"@type":"Article","author":"Ana","datePublished":"2026-10-23T09:00+02:00","dateModified":"2026-10-23T09:00Z"}`)},
		{name: "about page names its mainEntity person", edit: func(f map[string]string) {
			replace(about, ","+sitetest.Person, ","+`{"@type":"AboutPage","mainEntity":{"@type":"Person","name":"Ana"}}`)(f)
		}},
		{name: "about page mainEntity is an organization", edit: func(f map[string]string) {
			replace(about, ","+sitetest.Person, ","+`{"@type":"AboutPage","mainEntity":{"@type":"Organization","name":"Example"}}`)(f)
		}, want: []string{"about.people.missing"}},
		{name: "breadcrumb with one item as an object", edit: ld(about, `{"@type":"BreadcrumbList","itemListElement":{"@type":"ListItem","position":1,"name":"Home"}}`)},
		{name: "Organization without sameAs", edit: replace(home, `,"sameAs":["https://github.com/example"]`, ""), want: []string{"schema.organization.sameas"}},
		{name: "brand named in titles and WebSite", target: func(t *config.Target) { t.BrandName = "Example" }},
		{name: "brand from business.name, spelled apart", target: func(t *config.Target) { t.Business = &config.Business{Name: "Exam ple"} },
			want: []string{"local.nap.mismatch"}},
		{name: "brand missing", target: func(t *config.Target) { t.BrandName = "Acme" }, want: []string{"meta.title.brand", "schema.website.name"}},
		{name: "query in title, h1 and description", target: func(t *config.Target) {
			t.Queries = []config.Query{{Query: "Widgets for workshops", Path: "/"}}
		}},
		{name: "query missing and page missing", target: func(t *config.Target) {
			t.Queries = []config.Query{{Query: "AI integration", Path: "/about"}, {Query: "widgets", Path: "/shop"}}
		}, want: []string{"content.query", "content.query.page"}},
		{name: "ignored checks", edit: replace(home, "<title>Example widgets for every workshop</title>", ""),
			target: func(t *config.Target) { t.Ignore = []string{"meta.title"} }},
	} {
		t.Run(c.name, func(t *testing.T) {
			tg := target()
			if c.target != nil {
				c.target(&tg)
			}
			var got []string
			pages := map[string][]string{}
			for _, f := range Run(load(t, c.edit), tg) {
				got = append(got, f.Check)
				pages[f.Check] = f.Pages
			}
			for id, want := range c.pages {
				if !slices.Equal(pages[id], want) {
					t.Errorf("%s pages = %v, want %v", id, pages[id], want)
				}
			}
			slices.Sort(got)
			got = slices.Compact(got)
			if !slices.Equal(got, c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestFindingsMergeAndRank(t *testing.T) {
	s := load(t, func(f map[string]string) {
		replace(about, "<title>About Example and the people behind it", "<title>Example widgets for every workshop")(f)
		replace(home, "</main>", `<a href="/nope">x</a></main>`)(f)
	})
	got := Run(s, target())
	if len(got) != 2 || got[0].Check != "links.broken" || got[1].Check != "meta.title.duplicate" {
		t.Fatalf("order %+v", got)
	}
	if !slices.Equal(got[1].Pages, []string{"/", "/about"}) || got[1].Where() != "/ (+1 more)" {
		t.Fatalf("merge %+v", got[1])
	}
	if !reflect.DeepEqual(Run(s, target()), got) {
		t.Fatal("two runs differ")
	}
}

// TestRedirectFindings checks a site that names its pages without the
// trailing slash it serves them at, behind a 307: the sitemap, canonicals,
// alternates and links all point at the redirect.
func TestRedirectFindings(t *testing.T) {
	base, _ := url.Parse(sitetest.Base)
	page := func(path, served string, hops ...int) site.Page {
		return site.Page{Path: path, URL: sitetest.Base + served, Redirects: hops, Title: "Example page for " + path,
			Canonical: sitetest.Base + path, H1: []string{"x"}, Links: []string{"/about", "/about/#team"},
			Hreflang: map[string]string{"en": sitetest.Base + path}}
	}
	s := site.Site{Base: base, Live: true, Pages: []site.Page{page("/", "/"), page("/about", "/about/", 307)},
		Sitemap: site.Sitemap{Found: true, URLs: []string{sitetest.Base, sitetest.Base + "/about"}},
		Hops: map[string][]site.Hop{
			"/about": {{URL: sitetest.Base + "/about", Code: 307}, {URL: sitetest.Base + "/about/", Code: 200}},
			"/old":   {{URL: sitetest.Base + "/old", Code: 301}, {URL: sitetest.Base + "/mid", Code: 302}, {URL: sitetest.Base + "/", Code: 200}},
		}}
	got := map[string]Finding{}
	for _, f := range Run(s, target()) {
		got[f.Check] = f
	}
	for id, sev := range map[string]Severity{"sitemap.url.redirect": Error, "meta.canonical.redirect": Error, "redirect.temporary": Warn, "links.redirect": Info} {
		if f, ok := got[id]; !ok || f.Severity != sev || !slices.Contains(f.Pages, "/about") && id != "links.redirect" {
			t.Errorf("%s: %+v", id, f)
		}
	}
	if f := got["sitemap.url.redirect"]; !strings.Contains(f.Fix, `e.g. "https://example.com/about/", not "https://example.com/about" (307)`) {
		t.Errorf("fix %q", f.Fix)
	}
	if !slices.Equal(got["links.redirect"].Pages, []string{"/", "/about"}) {
		t.Errorf("links.redirect pages %v", got["links.redirect"].Pages)
	}
	if _, ok := got["hreflang.redirect"]; !ok {
		t.Error("no hreflang.redirect")
	}
	if f := got["redirect.chain"]; f.Severity != Warn || !slices.Equal(f.Pages, []string{"/old"}) ||
		!strings.Contains(f.Fix, `Redirect each URL straight to its final one, e.g. "https://example.com/old" straight to "https://example.com/"; it now goes "https://example.com/old" (301), then "https://example.com/mid" (302), then "https://example.com/" (200).`) {
		t.Errorf("redirect.chain %+v", f)
	}

	// Named by the URLs they answer at, the same pages are clean.
	for i := range s.Pages {
		p := &s.Pages[i]
		p.Canonical, p.Hreflang["en"], p.Redirects, p.Links = p.URL, p.URL, nil, []string{"/about/"}
	}
	s.Sitemap.URLs = []string{sitetest.Base + "/", sitetest.Base + "/about/"}
	s.Hops = map[string][]site.Hop{"/about": s.Hops["/about"]}
	for _, f := range Run(s, target()) {
		if strings.Contains(f.Check, "redirect") {
			t.Errorf("clean site reported %+v", f)
		}
	}
}

// TestQueryVariantsAreNotRedirects checks a page the sitemap lists under
// two query strings: the crawl reads the path once, and the other entry,
// a link with a query and a canonical without one are not redirects.
func TestQueryVariantsAreNotRedirects(t *testing.T) {
	base, _ := url.Parse(sitetest.Base)
	list := sitetest.Base + "/list"
	s := site.Site{Base: base, Live: true,
		Pages: []site.Page{
			{Path: "/", URL: sitetest.Base + "/", Title: "Home", Canonical: sitetest.Base + "/", Links: []string{"/list?page=2"}},
			{Path: "/list", URL: list + "?page=1", Title: "List", Canonical: list, Links: []string{"/"}},
		},
		Sitemap: site.Sitemap{Found: true, URLs: []string{sitetest.Base + "/", list + "?page=1", list + "?page=2"}}}
	redirects := func() (ids []string) {
		for _, f := range Run(s, target()) {
			if strings.Contains(f.Check, "redirect") {
				ids = append(ids, f.Check)
			}
		}
		return ids
	}
	if got := redirects(); len(got) != 0 {
		t.Errorf("query variants reported as %v", got)
	}

	// The entry the crawl asked for answered somewhere else: still a redirect.
	s.Pages[1].URL, s.Pages[1].Redirects = list+"/", []int{301}
	if got := redirects(); !slices.Contains(got, "sitemap.url.redirect") {
		t.Errorf("a redirecting entry with a query gave %v", got)
	}
}

// TestLiveCrawlFindings checks what only a live crawl reports: sitemap URLs
// that did not answer with their page, and the parts the crawl could not read.
func TestLiveCrawlFindings(t *testing.T) {
	s := load(t, func(f map[string]string) {
		f["sitemap.xml"] = strings.Replace(f["sitemap.xml"], "</urlset>", `<url><loc>`+sitetest.Base+`/gone</loc></url></urlset>`, 1)
	})
	s.Live = true
	s.Failed = map[string]string{"/gone": "answers 404", "/linked": "answers 500"}
	for i := range s.Pages {
		if s.Pages[i].Path == "/about" {
			s.Pages[i].Canonical = sitetest.Base + "/gone"
		}
	}
	s.Skipped = []string{"/private"}
	s.Truncated = true
	got := map[string]Finding{}
	for _, f := range Run(s, target()) {
		got[f.Check] = f
	}
	if f := got["sitemap.url.status"]; f.Severity != Error || !strings.Contains(f.Message, "answers 404") || !slices.Contains(f.Pages, "/gone") {
		t.Errorf("sitemap.url.status %+v", f)
	}
	if _, ok := got["sitemap.url.unknown"]; ok {
		t.Error("a live crawl reported sitemap.url.unknown")
	}
	if f, ok := got["crawl.failed"]; !ok || f.Severity != Error || !slices.Contains(f.Pages, "/linked") || slices.Contains(f.Pages, "/gone") {
		t.Errorf("crawl.failed %+v", f)
	}
	if f := got["meta.canonical.target"]; f.Severity != Error || !strings.Contains(f.Message, "answers 404") || !slices.Equal(f.Pages, []string{"/about"}) {
		t.Errorf("meta.canonical.target %+v", f)
	}
	if !slices.Contains(got["crawl.skipped"].Pages, "/private") || got["crawl.truncated"].Severity != Info {
		t.Errorf("crawl findings %+v %+v", got["crawl.skipped"], got["crawl.truncated"])
	}
}

// A token in two kinds would be allowed by one policy and blocked by another.
func TestCrawlersBelongToOneKind(t *testing.T) {
	kindOf := map[string]string{}
	for _, kind := range Kinds {
		if len(Crawlers[kind]) == 0 {
			t.Errorf("no crawlers of kind %s", kind)
		}
		for _, agent := range Crawlers[kind] {
			key := strings.ToLower(agent)
			if other, ok := kindOf[key]; ok {
				t.Errorf("%s is listed as %s and as %s", agent, other, kind)
			}
			kindOf[key] = kind
		}
	}
	if len(Crawlers) != len(Kinds) {
		t.Errorf("Crawlers has %d kinds, Kinds has %d", len(Crawlers), len(Kinds))
	}
}

func TestValidLang(t *testing.T) {
	for code, want := range map[string]bool{"en": true, "pt-br": true, "zh-hant": true, "zh-hant-tw": true,
		"eng": false, "e1": false, "en-1": false, "en-us-x": false, "EN": false, "en-": false, "zh-tw-hant": false, "zh-hant-tw-x": false, "": false} {
		if got := validLang(code); got != want {
			t.Errorf("validLang(%q) = %v", code, got)
		}
	}
}

func TestLocale(t *testing.T) {
	c := &run{t: config.Target{Locales: []string{"en", "ro"}}}
	for path, want := range map[string]string{"/ro": "ro", "/ro/x": "ro", "/rome": "en", "/": "en"} {
		if got := c.locale(path); got != want {
			t.Errorf("locale(%q) = %q", path, got)
		}
	}
}

// TestJobPostingLastDay checks a date-only validThrough holds all that day.
func TestJobPostingLastDay(t *testing.T) {
	now = func() time.Time { return time.Date(2026, 10, 13, 15, 0, 0, 0, time.UTC) }
	t.Cleanup(func() { now = time.Now })
	for through, want := range map[string]bool{
		"2026-10-13": false, "2026-10-12": true,
		"2026-10-13T14:00:00Z": true, "2026-10-13T16:00:00Z": false, "2026-10-13T14:00": true,
	} {
		expired := false
		for _, f := range Run(load(t, ld(about, strings.Replace(job, "2026-12-31", through, 1))), target()) {
			expired = expired || f.Check == "schema.jobposting.expired"
		}
		if expired != want {
			t.Errorf("validThrough %s: expired = %v", through, expired)
		}
	}
}

// TestRobotsTyposAreCounted: a robots.txt can spell one slip ten thousand
// ways, and each spelling was a finding of its own.
func TestRobotsTyposAreCounted(t *testing.T) {
	s := load(t, func(map[string]string) {})
	for i := range 400 {
		s.Robots.Body += fmt.Sprintf("Disallow%c%c: /x\n", 'a'+i%20, 'a'+i/20)
	}
	s.Robots.Body += "Dissallow: /x\nDISSALLOW: /y\n"
	var typos []Finding
	for _, f := range Run(s, target()) {
		if f.Check == "robots.typo" {
			typos = append(typos, f)
		}
	}
	if len(typos) != maxRobotsTypos+1 {
		t.Fatalf("%d robots.typo findings for 401 misspelt keys, want %d and one that counts the rest", len(typos), maxRobotsTypos)
	}
	want := fmt.Sprintf("%d more", 401-maxRobotsTypos)
	if !slices.ContainsFunc(typos, func(f Finding) bool { return strings.Contains(f.Message, want) }) {
		t.Errorf("no finding says %s: %q", want, typos)
	}
}

// TestPageControlledTextIsQuoted checks that control characters in structured
// data cannot reach a message raw, where they would forge rows or inject escapes.
func TestPageControlledTextIsQuoted(t *testing.T) {
	article := `{"@type":["X\u001b[31m","Article"],"datePublished":"x\u001b[31mforged\nrow"}`
	edit := func(f map[string]string) {
		ld(about, `[{"@type":"Organization\u001b[31m","name":"Example","telephone":"+44\nforged"},`+article+`]`)(f)
		replace(home, "</main>", "<a href=\"mailto:a\x1b[31m\nforged\"><svg></svg></a><img alt=\"a\" src=\"http://a\x1b[31m\nforged\"></main>")(f)
	}
	tg := target()
	tg.Business = &config.Business{Name: "Example", Phones: []string{"+44 1 2"}}
	s := load(t, edit)
	s.Robots.Body += "Disal\x1blow: /private\n"
	s.Sitemap.BadDates = []site.SitemapDate{{Loc: "https://example.com/a\x1b[31m", Value: "today\nforged"}}
	typo, link := false, false
	for _, f := range Run(s, tg) {
		typo = typo || f.Check == "robots.typo"
		link = link || f.Check == "links.text.missing"
		if strings.ContainsAny(f.Message+f.Fix, "\x1b\n") {
			t.Errorf("%s carries a raw control character: %q", f.Check, f.Message)
		}
	}
	if !typo {
		t.Error("the misspelt robots.txt key was not reported, so its quoting is not tested")
	}
	if !link {
		t.Error("the link with no text was not reported, so its quoting is not tested")
	}
}

// TestPageLookupAnswersAsTheSiteDoes: the run looks a page up in its own
// index, and gives what the site gives for a path with a page, a path two
// pages share (a crawl can read one page at two addresses) and a path with
// none.
func TestPageLookupAnswersAsTheSiteDoes(t *testing.T) {
	s := load(t, nil)
	s.Pages = append(s.Pages, site.Page{Path: "/about", Title: "the second page at /about"})
	c := &run{site: s}
	c.index()
	for _, path := range []string{"/", "/about", "/nope", ""} {
		want, wantOK := s.Page(path)
		got, ok := c.page(path)
		if ok != wantOK || got.Title != want.Title {
			t.Errorf("%q: the run finds %q (%v), the site %q (%v)", path, got.Title, ok, want.Title, wantOK)
		}
	}
}

// TestSiteValuesAreCut puts a value far longer than any message into each
// place a finding repeats what the site wrote, and checks that the finding
// quotes the start of it and no more.
func TestSiteValuesAreCut(t *testing.T) {
	long := strings.Repeat("z", 5000)
	page := func(s *site.Site, path string) *site.Page {
		for i := range s.Pages {
			if s.Pages[i].Path == path {
				return &s.Pages[i]
			}
		}
		t.Fatalf("no page %s", path)
		return nil
	}
	block := func(json string) func(*site.Site) {
		return func(s *site.Site) { p := page(s, "/about"); p.JSONLD = append(p.JSONLD, []byte(json)) }
	}
	business := func(t *config.Target) { t.Business = &config.Business{Name: "Example", Phones: []string{"+44 1 2"}} }
	cases := []struct {
		check  string
		edit   func(*site.Site)
		target func(*config.Target)
	}{
		{check: "meta.canonical.host", edit: func(s *site.Site) { page(s, "/about").Canonical = "https://" + long + ".example/about" }},
		{check: "meta.lang.mismatch", edit: func(s *site.Site) { page(s, "/about").Lang = long }, target: enRo},
		{check: "content.mixed", edit: func(s *site.Site) { page(s, "/about").Insecure = []string{"http://" + long} }},
		{check: "links.text.missing", edit: func(s *site.Site) { page(s, "/about").LinksNoText = []string{"/" + long} }},
		{check: "links.broken", edit: func(s *site.Site) { p := page(s, "/about"); p.Links = append(p.Links, "/"+long) }},
		{check: "content.unrendered", edit: func(s *site.Site) { p := page(s, "/about"); p.EmptyRoot, p.Words = long, 0 }},
		{check: "crawl.shadowed", edit: func(s *site.Site) { s.Shadowed = map[string]string{"/about": "/" + long + "/"} }},
		{check: "sitemap.lastmod", edit: func(s *site.Site) {
			s.Sitemap.BadDates = []site.SitemapDate{{Loc: sitetest.Base + "/" + long, Value: long}}
		}},
		{check: "hreflang.invalid", edit: func(s *site.Site) { page(s, "/about").Hreflang[long] = "/about/" }, target: enRo},
		{check: "schema.organization.sameas", edit: block(`{"@type":["` + long + `","Organization"],"name":"Example","url":"/","logo":"/l.png"}`)},
		{check: "schema.organization.fields", edit: block(`{"@type":["` + long + `","Organization"],"sameAs":["https://github.com/example"]}`)},
		{check: "schema.article.dates", edit: block(`{"@type":"Article","author":{"@type":"Person","name":"A"},"datePublished":"` + long + `"}`)},
		{check: "schema.product.fields", edit: block(`{"@type":"Product","name":"` + long + `"}`)},
		{check: "schema.faq.items", edit: block(`{"@type":"FAQPage","mainEntity":[{"@type":"Question","name":"` + long + `"}]}`)},
		{check: "local.nap.mismatch", edit: block(`{"@type":"Organization","name":"` + long + `","telephone":"+44 1 2"}`), target: business},
		{check: "local.nap.mismatch", edit: block(`{"@type":"Organization","name":"Example","telephone":"` + long + `9"}`), target: business},
		{check: "sitemap.url.redirect", edit: func(s *site.Site) {
			s.Live = true
			p := page(s, "/about")
			p.URL, p.Redirects = sitetest.Base+"/about/?"+long, []int{301}
			s.Sitemap.URLs = append(s.Sitemap.URLs, sitetest.Base+"/about?"+long)
		}},
		{check: "redirect.chain", edit: func(s *site.Site) {
			s.Live = true
			s.Hops = map[string][]site.Hop{"/old": {{URL: sitetest.Base + "/old?" + long, Code: 301}, {URL: sitetest.Base + "/mid?" + long, Code: 301}, {URL: sitetest.Base + "/?" + long, Code: 200}}}
		}},
		{check: "meta.canonical.redirect", edit: func(s *site.Site) {
			s.Live = true
			p := page(s, "/about")
			p.URL, p.Canonical = sitetest.Base+"/about/?"+long, sitetest.Base+"/about?"+long
		}},
		{check: "hreflang.redirect", edit: func(s *site.Site) {
			s.Live = true
			p := page(s, "/about")
			p.URL, p.Redirects = sitetest.Base+"/about/?"+long, []int{301}
			p.Hreflang = map[string]string{"en": sitetest.Base + "/about?" + long}
		}},
		{check: "links.redirect", edit: func(s *site.Site) {
			s.Live = true
			p := page(s, "/about")
			p.URL, p.Redirects = sitetest.Base+"/about/?"+long, []int{301}
			home := page(s, "/")
			home.URL, home.Links = sitetest.Base+"/", append(home.Links, "/about?"+long)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.check, func(t *testing.T) {
			s := load(t, nil)
			tc.edit(&s)
			tg := target()
			if tc.target != nil {
				tc.target(&tg)
			}
			quoted := false
			for _, f := range Run(s, tg) {
				text := f.Message + " " + f.Fix
				if strings.Contains(text, long[:300]) {
					t.Errorf("%s repeats %d bytes of a value the site wrote", f.Check, len(text))
				}
				quoted = quoted || f.Check == tc.check && strings.Contains(text, `zzz…"`)
			}
			if !quoted {
				t.Errorf("no %s finding quotes the start of the value", tc.check)
			}
		})
	}
}

// TestSameLanguage covers the languages that go by two codes: a /no/ page
// written in lang="nb" is not in the wrong language.
func TestSameLanguage(t *testing.T) {
	for _, tc := range []struct {
		lang, locale string
		want         bool
	}{
		{"ro-RO", "ro", true},
		{"en", "ro", false},
		{"nb", "no", true},
		{"nb-NO", "no", true},
		{"no", "nn", true},
		{"iw", "he", true},
		{"id-ID", "in", true},
		{"fil", "tl", true},
		{"nl", "no", false},
	} {
		if got := sameLanguage(tc.lang, tc.locale); got != tc.want {
			t.Errorf("sameLanguage(%q, %q) = %v, want %v", tc.lang, tc.locale, got, tc.want)
		}
	}
}

// TestMixedContentNeedsHTTPS covers a site served over plain http, where
// an http resource is not mixed content.
func TestMixedContentNeedsHTTPS(t *testing.T) {
	edit := head(about, `<script src="http://cdn.example.net/w.js"></script>`)
	s := load(t, edit)
	if got := checks(Run(s, target())); !slices.Contains(got, "content.mixed") {
		t.Fatalf("an https site that loads an http script: got %v, want content.mixed", got)
	}
	s.Base, _ = url.Parse("http://example.com")
	if got := checks(Run(s, target())); slices.Contains(got, "content.mixed") {
		t.Errorf("an http site was told about mixed content: %v", got)
	}
}

// TestPageFindingsAreBounded: one page can link any number of paths that are
// not pages and name any number of alternates whose code is no language,
// and each was a finding of its own: twenty thousand from one page.
func TestPageFindingsAreBounded(t *testing.T) {
	messages := func() map[string][]string {
		s := load(t, nil)
		for i := range s.Pages {
			if s.Pages[i].Path != "/about" {
				continue
			}
			for n := range 300 {
				// Twice: a link that is repeated is one dead path.
				s.Pages[i].Links = append(s.Pages[i].Links, fmt.Sprintf("/gone-%03d", n), fmt.Sprintf("/gone-%03d", n))
				s.Pages[i].Hreflang[fmt.Sprintf("tongue-%03d", n)] = "/about"
			}
		}
		tg := target()
		enRo(&tg)
		got := map[string][]string{}
		for _, f := range Run(s, tg) {
			if slices.Contains(f.Pages, "/about") {
				got[f.Check] = append(got[f.Check], f.Message)
			}
		}
		return got
	}
	got := messages()
	for check, rest := range map[string]string{
		"links.broken":     "links to 200 more paths that are not pages",
		"hreflang.invalid": "200 more hreflang codes are not a language code",
	} {
		if len(got[check]) != 101 || !slices.Contains(got[check], rest) {
			t.Errorf("%s: %d findings on the page, want 100 and %q", check, len(got[check]), rest)
		}
	}
	if !slices.Contains(got["links.broken"], `links to "/gone-099", which is not a page`) || !slices.Contains(got["hreflang.invalid"], `hreflang "tongue-099" is not a language code`) {
		t.Error("the first hundred are not the ones named")
	}
	if again := messages(); !slices.Equal(got["hreflang.invalid"], again["hreflang.invalid"]) {
		t.Error("a second run names other codes")
	}
}

// TestPageFindingsCountWhatIsNotNamed: a finding names the first 200 bytes
// of a path or a code, and those that share them are one finding. Each of
// them took one of the hundred places all the same, so 150 dead links read
// as one named and 50 more.
func TestPageFindingsCountWhatIsNotNamed(t *testing.T) {
	s := load(t, nil)
	for i := range s.Pages {
		if s.Pages[i].Path != "/about" {
			continue
		}
		for n := range 150 {
			s.Pages[i].Links = append(s.Pages[i].Links, fmt.Sprintf("/%s-%03d", strings.Repeat("gone", 60), n))
			s.Pages[i].Hreflang[fmt.Sprintf("%s-%03d", strings.Repeat("tongue", 40), n)] = "/about"
		}
	}
	tg := target()
	enRo(&tg)
	got := map[string][]string{}
	for _, f := range Run(s, tg) {
		if slices.Contains(f.Pages, "/about") {
			got[f.Check] = append(got[f.Check], f.Message)
		}
	}
	for check, rest := range map[string]string{
		"links.broken":     "links to 149 more paths that are not pages",
		"hreflang.invalid": "149 more hreflang codes are not a language code",
	} {
		if len(got[check]) != 2 || !slices.Contains(got[check], rest) {
			t.Errorf("%s: %d findings on the page, want one that names and %q", check, len(got[check]), rest)
		}
	}
}

// TestFindingCutsALongPath: a sitemap, a link or llms.txt can name a path of
// any length that no page was read for, and each went into the report whole.
func TestFindingCutsALongPath(t *testing.T) {
	long := "/" + strings.Repeat("é", 50000)
	s := load(t, func(f map[string]string) {
		replace("sitemap.xml", "</urlset>", "<url><loc>https://example.com"+long+"</loc></url></urlset>")(f)
		f["llms.txt"] += "\n- [Long](https://example.com" + long + "a)\n"
	})
	s.Skipped = []string{long + "b"}
	s.Failed = map[string]string{long + "c": "answers 404"}
	cut := 0
	for _, f := range Run(s, target()) {
		for _, p := range f.Pages {
			if len(p) > maxPagePath+len("…") {
				t.Errorf("%s names a path of %d bytes", f.Check, len(p))
			}
			if strings.HasSuffix(p, "…") {
				cut++
				if !utf8.ValidString(p) {
					t.Errorf("%s cut a path inside a character", f.Check)
				}
			}
		}
	}
	if cut < 4 {
		t.Errorf("%d long paths were reported, want the sitemap's, the link's, the skipped and the failed one", cut)
	}
}

// TestFixBoundsThePathOfAPage: the fix of two findings named the page's
// path, whole and in one of them as plain words. A crawl takes the path from
// a sitemap or a link, so it is the site's to write.
func TestFixBoundsThePathOfAPage(t *testing.T) {
	long := "/Note to the reader " + strings.Repeat("é", 50000)
	s := load(t, i18n(nil))
	for i := range s.Pages {
		if s.Pages[i].Path == "/about" {
			s.Pages[i].Path = long
			s.Pages[i].Canonical = ""
			s.Pages[i].Hreflang["ro"] = "/ro"
		}
	}
	tg := target()
	enRo(&tg)
	fixes := map[string]string{}
	for _, f := range Run(s, tg) {
		for _, text := range []string{f.Message, f.Fix} {
			if len(text) > 2*maxPagePath || !utf8.ValidString(text) {
				t.Errorf("%s: a text of %d bytes", f.Check, len(text))
			}
		}
		fixes[f.Check] = f.Fix
	}
	if fix := fixes["hreflang.reciprocal"]; !strings.Contains(fix, `must list "/Note to the reader `) {
		t.Errorf("hreflang.reciprocal does not quote the path: %.80q", fix)
	}
	if fix := fixes["meta.canonical.missing"]; !strings.Contains(fix, "/Note%20to%20the%20reader") {
		t.Errorf("meta.canonical.missing does not name the page: %.80q", fix)
	}
}

func checks(fs []Finding) []string {
	var ids []string
	for _, f := range fs {
		ids = append(ids, f.Check)
	}
	return ids
}

// TestUnreadableSitemapIsNotMissing covers a sitemap named in robots.txt that
// answers 404: it was looked for, so "there is no sitemap.xml" would mislead.
func TestUnreadableSitemapIsNotMissing(t *testing.T) {
	s := load(t, nil)
	s.Sitemap = site.Sitemap{Err: sitetest.Base + "/s.xml: 404"}
	var found *Finding
	for _, f := range Run(s, target()) {
		if f.Check == "sitemap.missing" {
			t.Errorf("reported sitemap.missing: %+v", f)
		}
		if f.Check == "sitemap.invalid" {
			found = &f
		}
	}
	if found == nil || !strings.Contains(found.Message, "/s.xml: 404") {
		t.Errorf("want sitemap.invalid naming the URL, got %+v", found)
	}
}

func TestShadowedPageIsReported(t *testing.T) {
	s := load(t, nil)
	s.Shadowed = map[string]string{"/about": "/about/"}
	var found *Finding
	for _, f := range Run(s, target()) {
		if f.Check == "crawl.shadowed" {
			found = &f
		}
	}
	if found == nil || found.Severity != Warn || !slices.Equal(found.Pages, []string{"/about"}) || !strings.Contains(found.Message, `"/about/" was not checked`) {
		t.Errorf("want crawl.shadowed on /about naming /about/, got %+v", found)
	}
}

// TestMergedRedirectFixesAreExamples checks that when several pages redirect,
// the merged finding does not present one page's URLs as the fix for all.
func TestMergedRedirectFixesAreExamples(t *testing.T) {
	base, _ := url.Parse(sitetest.Base)
	page := func(path string) site.Page {
		return site.Page{Path: path, URL: sitetest.Base + path + "/", Redirects: []int{301}, Title: "Example page for " + path,
			Canonical: sitetest.Base + path + "/", H1: []string{"x"}}
	}
	s := site.Site{Base: base, Live: true, Pages: []site.Page{page("/a"), page("/b")},
		Sitemap: site.Sitemap{Found: true, URLs: []string{sitetest.Base + "/a", sitetest.Base + "/b"}},
		Hops: map[string][]site.Hop{
			"/a": {{URL: sitetest.Base + "/a", Code: 301}, {URL: sitetest.Base + "/m", Code: 301}, {URL: sitetest.Base + "/a/", Code: 200}},
			"/b": {{URL: sitetest.Base + "/b", Code: 301}, {URL: sitetest.Base + "/m", Code: 301}, {URL: sitetest.Base + "/b/", Code: 200}},
		}}
	for _, f := range Run(s, target()) {
		if f.Check != "sitemap.url.redirect" && f.Check != "redirect.chain" {
			continue
		}
		if len(f.Pages) != 2 || !strings.Contains(f.Fix, "e.g. ") {
			t.Errorf("%s: want two pages and a fix that gives an example, got %+v", f.Check, f)
		}
	}
}

// TestCanonicalOnAnotherSchemeIsReportedOnce checks that a canonical on the
// wrong scheme is meta.canonical.host only, not also a redirect.
func TestCanonicalOnAnotherSchemeIsReportedOnce(t *testing.T) {
	base, _ := url.Parse(sitetest.Base)
	p := site.Page{Path: "/a", URL: sitetest.Base + "/a/", Title: "Example page for a", H1: []string{"x"},
		Canonical: "http://example.com/a/"}
	s := site.Site{Base: base, Live: true, Pages: []site.Page{p}, Sitemap: site.Sitemap{Found: true}}
	got := map[string]bool{}
	for _, f := range Run(s, target()) {
		got[f.Check] = true
	}
	if !got["meta.canonical.host"] || got["meta.canonical.redirect"] {
		t.Errorf("want meta.canonical.host only, got %v", got)
	}
}
