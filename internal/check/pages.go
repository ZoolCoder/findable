package check

import (
	"cmp"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/zoolcoder/findable/internal/site"
)

// Length bounds Google shows in full on a phone, in characters. Google cuts
// by pixel width, so these are a guide, not a rule.
const (
	titleMin, titleMax = 15, 60
	descMin, descMax   = 50, 160
)

// meta checks each indexable page's head: title, description, h1, lang,
// canonical, Open Graph and image alt text.
func (c *run) meta() {
	titles, descs := map[string][]string{}, map[string][]string{}
	for _, p := range c.indexable {
		if p.Title != "" {
			titles[p.Title] = append(titles[p.Title], p.Path)
		}
		if p.Description != "" {
			descs[p.Description] = append(descs[p.Description], p.Path)
		}
		switch n := utf8.RuneCountInString(p.Title); {
		case n == 0:
			c.add("meta.title.missing", Error, p.Path, "the page has no <title>", "Write a unique title naming the page's subject and the brand.")
		case n > titleMax:
			c.add("meta.title.length", Warn, p.Path, fmt.Sprintf("the title is over %d characters and is cut short in results", titleMax), "Put the words a searcher types first; keep it under 60 characters.")
		case n < titleMin:
			c.add("meta.title.length", Warn, p.Path, fmt.Sprintf("the title is under %d characters", titleMin), "Name what the page offers, not only the brand.")
		}
		if n := len(p.Titles); n > 1 {
			c.add("meta.title.multiple", Warn, p.Path, fmt.Sprintf("the page has %d different <title> elements; browsers and search engines read the first", n), "Keep one <title>: remove the one in the HTML template, or let the head manager replace it.")
		}
		if n := len(p.Descriptions); n > 1 {
			c.add("meta.description.multiple", Warn, p.Path, fmt.Sprintf("the page has %d different meta descriptions, and a search engine picks one of them", n), "Keep one meta description: remove the one in the HTML template, or let the head manager replace it.")
		}
		switch n := utf8.RuneCountInString(p.Description); {
		case n == 0:
			c.add("meta.description.missing", Warn, p.Path, "the page has no meta description", "Write one or two sentences that answer why to click: Google shows it under the title.")
		case n > descMax:
			c.add("meta.description.length", Info, p.Path, fmt.Sprintf("the description is over %d characters and is cut short", descMax), "Keep the point in the first 150 characters.")
		case n < descMin:
			c.add("meta.description.length", Info, p.Path, fmt.Sprintf("the description is under %d characters", descMin), "Say what the page offers and who it is for.")
		}
		switch {
		case len(p.H1) == 0:
			c.add("meta.h1.missing", Warn, p.Path, "the page has no <h1>", "Give the page one visible <h1> that states its subject.")
		case !slices.ContainsFunc(p.H1, func(h string) bool { return h != "" }):
			c.add("meta.h1.missing", Warn, p.Path, "the page's <h1> is empty", "Put the page's subject in the <h1>, as text or as the alt text of its image.")
		case len(p.H1) == 1:
		default:
			c.add("meta.h1.multiple", Info, p.Path, "the page has more than one <h1>", "Keep one <h1>; make the rest <h2>.")
		}
		if p.Lang == "" {
			c.add("meta.lang.missing", Warn, p.Path, "<html> has no lang attribute", `Set <html lang="..."> to the page's language.`)
		} else if len(c.t.Locales) > 1 && !sameLanguage(p.Lang, c.locale(p.Path)) {
			c.add("meta.lang.mismatch", Warn, p.Path, fmt.Sprintf("<html lang=%s> on a page of the %s locale, so browsers offer to translate it and screen readers read it in the wrong voice", site.Quote(p.Lang), c.locale(p.Path)),
				"Set <html lang> for each locale when the page is built; a lang written once in the HTML template is the usual cause.")
		}
		if p.Viewport == "" {
			c.add("meta.viewport.missing", Warn, p.Path, "the page has no viewport meta tag, so phones lay it out at desktop width", `Add <meta name="viewport" content="width=device-width, initial-scale=1">.`)
		}
		if p.OG["og:title"] == "" || p.OG["og:image"] == "" {
			c.add("social.og.missing", Info, p.Path, "og:title or og:image is missing, so shared links show no card", "Add og:title, og:description and a 1200x630 og:image.")
		} else if !absoluteHTTP(p.OG["og:image"]) {
			c.add("social.og.image", Info, p.Path, "og:image is not an absolute URL, so apps that do not resolve it show a card with no image", "Write og:image as a full https:// URL.")
		}
		if p.ImagesNoAlt > 0 {
			c.add("img.alt.missing", Warn, p.Path, "images have no alt attribute", `Describe each image in alt; use alt="" for decoration.`)
		}
		if n := len(p.Insecure); n > 0 && c.site.Base.Scheme == "https" {
			c.add("content.mixed", Warn, p.Path, fmt.Sprintf("%d of the page's resources load over http://, the first %s: on an https page a browser blocks such a script, stylesheet or frame, and upgrades or drops an image", n, site.Quote(p.Insecure[0])),
				"Load every script, stylesheet, frame, image and media file over https://.")
		}
		if n := len(p.LinksNoText); n > 0 {
			c.add("links.text.missing", Warn, p.Path, fmt.Sprintf("no text, image alt or label on %d of the page's links, the first to %s: a search engine and a screen reader cannot tell where such a link leads", n, site.Quote(p.LinksNoText[0])),
				"Give the link words, or an aria-label when it shows only an icon; give a linked image an alt that says where the link goes.")
		}
	}
	dupes := func(check string, groups map[string][]string, what string) {
		for _, paths := range groups {
			if len(paths) < 2 {
				continue
			}
			for _, p := range paths {
				c.add(check, Warn, p, fmt.Sprintf("pages share the same %s", what), "Make each page's "+what+" say what is different about that page.")
			}
		}
	}
	// A canonical on the wrong host makes a page not indexable, so this
	// looks at every page that asks to be indexed.
	for _, p := range c.site.Pages {
		if !p.Noindex() {
			c.canonical(p)
		}
	}
	dupes("meta.title.duplicate", titles, "title")
	dupes("meta.description.duplicate", descs, "description")
}

func absoluteHTTP(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func (c *run) canonical(p site.Page) {
	if p.CanonicalInBody {
		c.add("meta.canonical.body", Warn, p.Path, "the canonical link is in the <body>, where Google does not accept it",
			"Move it into the <head>, and keep elements that end a head early (anything but title, meta, link, script, style, base, noscript and template) out of the <head> above it.")
	}
	if n := len(p.Canonicals); n > 1 {
		c.add("meta.canonical.multiple", Warn, p.Path, fmt.Sprintf("the page has %d canonical links that name different URLs, so search engines are likely to ignore all of them", n),
			`Keep one <link rel="canonical"> in the <head>. A plugin or a second layout often adds the other.`)
	}
	switch {
	case p.Canonical == "":
		c.add("meta.canonical.missing", Warn, p.Path, "the page names no canonical URL", `Add <link rel="canonical" href="`+site.Short(c.site.URL(p.Path), maxPagePath)+`">.`)
		return
	case !strings.HasPrefix(strings.ToLower(p.Canonical), "http"):
		c.add("meta.canonical.relative", Warn, p.Path, "the canonical URL is relative", "Write the canonical as an absolute URL on the public host.")
		return
	}
	u, err := url.Parse(p.Canonical)
	if err != nil {
		c.add("meta.canonical.host", Error, p.Path, "the canonical URL does not parse", "Fix the canonical URL.")
		return
	}
	// url.Parse lower-cases the scheme; a host reads the same in any case.
	if !strings.EqualFold(u.Host, c.site.Base.Host) || u.Scheme != c.site.Base.Scheme {
		c.add("meta.canonical.host", Error, p.Path, fmt.Sprintf("the canonical points at %s, not %s", site.Quote(u.Scheme+"://"+u.Host), c.site.Base),
			"Build with the public origin, so every canonical names it. A preview host must not be canonical.")
	}
}

// indexing checks noindex: on pages that should rank, and in the sitemap.
func (c *run) indexing() {
	listed := c.sitemapPaths()
	for _, p := range c.site.Pages {
		if !p.Noindex() {
			continue
		}
		how := "meta robots"
		if (site.Page{XRobots: p.XRobots}).Noindex() {
			how = "the X-Robots-Tag header"
		}
		if !c.allowedNoindex(p.Path) {
			c.add("index.noindex", Error, p.Path, "the page asks not to be indexed ("+how+")",
				"Remove noindex, or add the path to noindex: in the config if it is meant to stay out.")
		}
		if listed[p.Path] {
			c.add("index.noindex.listed", Error, p.Path, "a noindex page is in the sitemap", "Drop noindex pages from the sitemap: it lists what should be indexed.")
		}
	}
	for _, p := range c.indexable {
		if p.Nosnippet() {
			c.add("index.nosnippet", Info, p.Path, "the page forbids snippets (nosnippet or max-snippet:0), so Google shows no description under it and keeps it out of AI Overviews",
				"Remove the directive, or put data-nosnippet on only the parts that must not be quoted.")
		}
	}
}

// isFile reports whether a path is a file a page may link to or a sitemap
// list, and not a page: the read found it as one, or its extension says so.
// A page wins, so that /blog/using-node.js is not taken for a script.
func (c *run) isFile(lp string) bool {
	if _, ok := c.page(lp); ok {
		return false
	}
	return c.site.Files[lp] || site.LooksLikeFile(lp)
}

// links checks internal links. A directory read knows every page, so a link
// to a path with no page is broken; a live crawl only knows what it fetched.
func (c *run) links() {
	inbound := map[string]bool{}
	for _, p := range c.site.Pages {
		// named holds the dead links as the findings word them: paths that
		// share their first 200 bytes read the same, and are one finding.
		var broken, named map[string]bool
		for _, href := range p.Links {
			lp := c.site.Resolve(p, href)
			if lp == "" || c.isFile(lp) {
				continue
			}
			if lp != p.Path {
				inbound[lp] = true
			}
			if _, ok := c.page(lp); ok || c.site.Live || broken[lp] {
				continue
			}
			if broken == nil {
				broken, named = map[string]bool{}, map[string]bool{}
			}
			broken[lp] = true
			if q := site.Quote(lp); len(named) < maxPerPage && !named[q] {
				named[q] = true
				c.add("links.broken", Error, p.Path, "links to "+q+", which is not a page", "Fix the link or build the page.")
			}
		}
		if more := len(broken) - len(named); more > 0 {
			c.add("links.broken", Error, p.Path, fmt.Sprintf("links to %d more paths that are not pages", more), "Fix the links or build the pages.")
		}
	}
	for _, p := range c.indexable {
		if p.Path != "/" && !inbound[p.Path] {
			c.add("links.orphan", Warn, p.Path, "no other page links here", "Link it from a related page or the navigation: crawlers and readers find pages by links.")
		}
	}
}

func (c *run) sitemapPaths() map[string]bool {
	out := map[string]bool{}
	for _, u := range c.site.Sitemap.URLs {
		if lp := c.site.LocalPath("/", u); lp != "" {
			out[lp] = true
		}
	}
	return out
}

func (c *run) sitemap() {
	sm := c.site.Sitemap
	if !sm.Found {
		if sm.Err != "" {
			c.add("sitemap.invalid", Error, "", "the sitemap could not be read: "+sm.Err, "Serve the sitemap named in robots.txt (or /sitemap.xml) with a 200 and a valid <urlset> or <sitemapindex>.")
			return
		}
		c.add("sitemap.missing", Error, "", "there is no sitemap.xml", "Publish /sitemap.xml listing every indexable page, and name it in robots.txt.")
		return
	}
	if sm.Err != "" {
		c.add("sitemap.invalid", Error, "", "the sitemap does not parse: "+sm.Err, "Serve a valid <urlset> or <sitemapindex>.")
	}
	if n := len(sm.BadDates); n > 0 {
		first := sm.BadDates[0]
		c.add("sitemap.lastmod", Warn, "", fmt.Sprintf("the sitemap gives %d entries a <lastmod> that is not a W3C date, such as %s for %s; Google treats such a date as invalid", n, site.Quote(first.Value), site.Quote(first.Loc)),
			"Write the date as 2026-09-01, or with a time and its zone offset: 2026-09-01T12:00:00+00:00.")
	}
	listed := c.sitemapPaths()
	for _, u := range sm.URLs {
		lp := c.site.LocalPath("/", u)
		switch {
		case lp == "":
			c.add("sitemap.url.host", Error, "", "the sitemap lists URLs on another host", "List only URLs on "+c.site.Base.String()+".")
		case !strings.HasPrefix(u, c.site.Base.Scheme+"://"+c.site.Base.Host):
			c.add("sitemap.url.host", Warn, lp, "the sitemap URL is not on the canonical origin "+c.site.Base.String(), "List each page by its canonical URL.")
		case c.isFile(lp):
			// PDFs, images and video are valid sitemap entries; nothing to check.
		default:
			if p, ok := c.page(lp); ok {
				if !c.canonicalSelf(p) {
					c.add("sitemap.url.canonical", Warn, lp, "the sitemap lists a page whose canonical is another URL", "List the canonical URL instead.")
				}
			} else if why, failed := c.site.Failed[lp]; failed {
				c.add("sitemap.url.status", Error, lp, "the sitemap lists a URL that "+why, "List only URLs that answer 200 with the page itself: drop it, or list where it redirects.")
			} else if !c.site.Live {
				c.add("sitemap.url.unknown", Error, lp, "the sitemap lists a path with no page", "Drop it from the sitemap or build the page.")
			}
		}
	}
	for _, p := range c.indexable {
		if !listed[p.Path] {
			c.add("sitemap.page.missing", Warn, p.Path, "an indexable page is not in the sitemap", "Add it to the sitemap.")
		}
	}
}

// crawl says what a crawl or directory read could not read, so a clean report
// is not mistaken for a full one.
func (c *run) crawl() {
	for _, p := range c.site.Skipped {
		c.add("crawl.skipped", Info, p, "robots.txt keeps findable out, so the page was not checked", "Allow findable in robots.txt, or audit the built directory instead.")
	}
	listed := c.sitemapPaths()
	for _, p := range slices.Sorted(maps.Keys(c.site.Failed)) {
		if listed[p] {
			continue // sitemap.url.status reports it
		}
		why := c.site.Failed[p]
		sev := Error
		if strings.HasPrefix(why, "redirects to ") {
			sev = Info
		}
		c.add("crawl.failed", sev, p, "the page could not be read: it "+why, "Fix the URL, or the link that leads to it.")
	}
	for _, p := range slices.Sorted(maps.Keys(c.site.Shadowed)) {
		c.add("crawl.shadowed", Warn, p, fmt.Sprintf("two files serve this path; %s was not checked", site.Quote(c.site.Shadowed[p])), "Keep one file per path: delete the other, or make it a redirect.")
	}
	if c.site.Truncated {
		c.add("crawl.truncated", Info, "", fmt.Sprintf("the crawl stopped at max_pages (%d pages); the rest was not checked", len(c.site.Pages)), "Raise max_pages, or audit the built directory.")
	}
}

// maxPerPage is how many dead links, and how many hreflang codes that are no
// language, one page gets a finding for each of: a page can hold twenty
// thousand of either. The rest are counted.
const maxPerPage = 100

// maxRobotsTypos is how many misspelt robots.txt keys get a finding of
// their own: a file can spell one slip ten thousand ways.
const maxRobotsTypos = 5

func (c *run) robots() {
	if !c.site.Robots.Found {
		c.add("robots.missing", Warn, "", "there is no robots.txt", "Publish /robots.txt with a Sitemap: line.")
		return
	}
	if c.site.Robots.Cut {
		c.add("robots.size", Warn, "", "robots.txt is larger than 500 KiB: Google ignores the rest, and it was not checked",
			"Bring it under 500 KiB: merge rules that share a path prefix, and drop the ones no crawler needs.")
	}
	r := site.ParseRobots(c.site.Robots.Body)
	if len(r.Sitemaps) == 0 {
		c.add("robots.sitemap", Info, "", "robots.txt does not name the sitemap", "Add Sitemap: "+c.site.URL("/sitemap.xml")+".")
	}
	seen := map[string]bool{}
	for _, typo := range r.Typos {
		key := strings.ToLower(typo.Key)
		if seen[key] {
			continue
		}
		seen[key] = true
		if len(seen) > maxRobotsTypos {
			continue
		}
		c.add("robots.typo", Warn, "", fmt.Sprintf("robots.txt line %d: %q is not a directive, so a crawler that does not guess at it skips the line", typo.Line, typo.Key),
			"Write it as "+typo.Means+":.")
	}
	if more := len(seen) - maxRobotsTypos; more > 0 {
		c.add("robots.typo", Warn, "", fmt.Sprintf("robots.txt has %d more keys that are not a directive", more),
			"Correct them the same way: User-agent, Allow, Disallow or Sitemap.")
	}
	var crawlers []string
	rules := map[string]site.AgentRules{}
	for _, bot := range []string{"Googlebot", "Bingbot"} {
		rules[bot] = r.For(bot)
		if !rules[bot].Allowed("/") {
			c.add("robots.blocks.all", Error, "", "robots.txt blocks "+bot+" from the whole site", "Remove the Disallow: / that applies to "+bot+".")
			continue
		}
		crawlers = append(crawlers, bot)
	}
	for _, p := range c.indexable {
		off := slices.DeleteFunc(slices.Clone(crawlers), func(bot string) bool { return rules[bot].Allowed(cmp.Or(p.Served, p.Path)) })
		if len(off) > 0 {
			c.add("index.blocked", Warn, p.Path, "robots.txt keeps "+strings.Join(off, " and ")+" off a page that asks to be indexed: the page cannot be read, and its bare URL can still be listed",
				"Remove the Disallow rule that matches it. To keep the page out of search, let it be crawled, give it noindex and list the path in noindex:.")
		}
	}
}

// hreflang checks that each locale's pages point at each other. It runs
// only when the config lists more than one locale.
func (c *run) hreflang() {
	if len(c.t.Locales) < 2 {
		return
	}
	for _, p := range c.indexable {
		if len(p.Hreflang) == 0 {
			c.add("hreflang.missing", Warn, p.Path, "the page links no language versions", `Add <link rel="alternate" hreflang="..."> for every locale and x-default.`)
			continue
		}
		if _, ok := p.Hreflang["x-default"]; !ok {
			c.add("hreflang.xdefault", Info, p.Path, "no x-default alternate", "Add hreflang=\"x-default\" pointing at the default-language page.")
		}
		own := c.locale(p.Path)
		if !c.alternate(p, own, p.Path) {
			c.add("hreflang.self", Warn, p.Path, "the page's own language ("+own+") does not point back at it", "Each page lists itself among its alternates.")
		}
		// back is whether a page lists p among its alternates. Many codes
		// may lead to one page, which is asked once.
		back := map[string]bool{}
		var invalid []string
		for code, href := range p.Hreflang {
			if code != "x-default" && !validLang(code) {
				invalid = append(invalid, code)
				continue
			}
			other, ok := c.page(c.site.Resolve(p, href))
			if !ok || other.Path == p.Path || code == "x-default" {
				continue
			}
			linked, asked := back[other.Path]
			if !asked {
				linked = c.alternate(other, own, p.Path)
				back[other.Path] = linked
			}
			if !linked {
				c.add("hreflang.reciprocal", Warn, p.Path, "an alternate does not link back", site.Quote(other.Path)+" must list "+site.Quote(p.Path)+" as hreflang=\""+own+"\"; Google ignores one-way pairs.")
			}
		}
		const fix = "Use an ISO 639-1 language, optionally with a script and a region: en, pt-br, zh-hant-tw."
		slices.Sort(invalid)
		named := map[string]bool{}
		for _, code := range invalid {
			if q := site.Quote(code); len(named) < maxPerPage && !named[q] {
				named[q] = true
				c.add("hreflang.invalid", Error, p.Path, fmt.Sprintf("hreflang %s is not a language code", q), fix)
			}
		}
		if more := len(invalid) - len(named); more > 0 {
			c.add("hreflang.invalid", Error, p.Path, fmt.Sprintf("%d more hreflang codes are not a language code", more), fix)
		}
	}
}

// alternate reports whether page p names path as its alternate for lang, by
// that code or by one that adds a script or region to it: en-us for en.
func (c *run) alternate(p site.Page, lang, path string) bool {
	for code, to := range c.alternates(p) {
		if to == path && (code == lang || strings.HasPrefix(code, lang+"-")) {
			return true
		}
	}
	return false
}

// alternates is the path each hreflang link of p leads to, by its code. It
// is worked out once a page: every alternate of every other page asks.
func (c *run) alternates(p site.Page) map[string]string {
	if to, ok := c.resolved[p.Path]; ok {
		return to
	}
	to := make(map[string]string, len(p.Hreflang))
	for code, href := range p.Hreflang {
		to[code] = c.site.Resolve(p, href)
	}
	if c.resolved == nil {
		c.resolved = map[string]map[string]string{}
	}
	c.resolved[p.Path] = to
	return to
}

// locale is the page's language: its path prefix, or the default.
func (c *run) locale(path string) string {
	for _, l := range c.t.Locales[1:] {
		if path == "/"+l || strings.HasPrefix(path, "/"+l+"/") {
			return strings.ToLower(l)
		}
	}
	return strings.ToLower(c.t.Locales[0])
}

// sameLanguage compares two language tags by their language alone: ro-RO
// and ro are the same language, whatever the script or region.
func sameLanguage(a, b string) bool {
	language := func(tag string) string {
		tag, _, _ = strings.Cut(strings.ReplaceAll(strings.TrimSpace(tag), "_", "-"), "-")
		tag = strings.ToLower(tag)
		return cmp.Or(languageAlias[tag], tag)
	}
	return language(a) == language(b)
}

// languageAlias maps the codes a language also goes by to one of them:
// Norwegian is written nb or nn and served under /no/, and he, id, yi and
// fil replaced iw, in, ji and tl.
var languageAlias = map[string]string{
	"nb": "no", "nn": "no",
	"iw": "he", "in": "id", "ji": "yi", "tl": "fil",
}

// validLang accepts what Google reads in hreflang: an ISO 639-1 language,
// then an optional four-letter script, then an optional two-letter region.
func validLang(code string) bool {
	parts := strings.Split(code, "-")
	if len(parts[0]) != 2 || !isLetters(parts[0]) {
		return false
	}
	rest := parts[1:]
	for _, n := range []int{4, 2} {
		if len(rest) > 0 && len(rest[0]) == n && isLetters(rest[0]) {
			rest = rest[1:]
		}
	}
	return len(rest) == 0
}

func isLetters(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r < 'a' || r > 'z' })
}

// unrenderedWords is the most text a page can hold beside an empty app root
// and still count as drawn by JavaScript: a loading line, a cookie notice.
const unrenderedWords = 50

// content flags pages a crawler reads as blank, and thin pages. Word counts include navigation and footer, so the
// bar is low on purpose.
func (c *run) content() {
	floor := c.t.MinWords
	if floor == 0 {
		floor = 150
	}
	for _, p := range c.indexable {
		if p.EmptyRoot != "" && p.Words < unrenderedWords {
			c.add("content.unrendered", Warn, p.Path, fmt.Sprintf("<div id=%s> is empty in the HTML, so JavaScript draws the page: a crawler that does not run scripts, as most AI crawlers do not, reads a blank page", site.Quote(p.EmptyRoot)),
				"Prerender or server-render the page, so its text is in the HTML the server sends: vite-ssg, Nuxt generate, Next.js static export, Astro.")
			continue
		}
		if p.Words < floor {
			c.add("content.thin", Info, p.Path, fmt.Sprintf("the page has under %d words", floor), "Add what a reader needs to act: who it is for, what happens next, the facts they ask about.")
		}
	}
}
