package site

import (
	"cmp"
	"encoding/json"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Parse reads one HTML document, served at path, into a Page.
func Parse(r io.Reader, path string) (Page, error) {
	doc, err := html.Parse(r)
	if err != nil {
		return Page{}, err
	}
	p := Page{Path: path, Hreflang: map[string]string{}, OG: map[string]string{}}
	w := walker{page: &p, seen: map[*[]string]map[string]bool{}}
	w.walk(doc, false, false)
	p.MetaRobots = strings.Join(w.robots, ",")
	p.Text = bodyText(doc)
	return p, nil
}

// maxHeading is the most of a heading the page keeps, in bytes.
const maxHeading = 1000

// maxH1 is how many <h1> a page keeps. A page is meant to have one, and the
// checks ask whether there is none, one or more: a page of half a million
// headings kept a thousand bytes for each.
const maxH1 = 100

type walker struct {
	page *Page
	// seen is what distinct has put in each list.
	seen map[*[]string]map[string]bool
	// robots is the content of each robots meta tag, joined once at the
	// end: a page may carry a hundred thousand of them.
	robots []string
	// headings is what heading has read of each <h1>.
	headings map[*html.Node]headingText
}

func (w *walker) walk(n *html.Node, inHead, inBody bool) {
	if n.Type == html.ElementNode {
		switch n.DataAtom {
		case atom.Script, atom.Img, atom.Iframe, atom.Source, atom.Video, atom.Audio, atom.Embed:
			w.insecure(attr(n, "src"))
		}
		switch n.DataAtom {
		case atom.Html:
			w.page.Lang = attr(n, "lang")
		case atom.Head:
			inHead = true
		case atom.Body:
			inBody = true
		case atom.Title:
			if inHead {
				title := strings.TrimSpace(text(n))
				if w.page.Title == "" {
					w.page.Title = title
				}
				if title != "" {
					w.distinct(&w.page.Titles, title)
				}
			}
		case atom.Meta:
			w.meta(n)
		case atom.Base:
			// Only the first <base> with an href counts.
			if w.page.Base == "" {
				w.page.Base = strings.TrimSpace(attr(n, "href"))
			}
		case atom.Link:
			w.link(n, inBody)
		case atom.Script:
			if strings.EqualFold(attr(n, "type"), "application/ld+json") {
				w.jsonld(n)
			}
			return
		case atom.Style, atom.Noscript, atom.Template:
			return
		case atom.Div:
			if id := attr(n, "id"); slices.Contains(appRoots, id) && hollow(n) {
				w.page.EmptyRoot = id
			}
		case atom.H1:
			if len(w.page.H1) < maxH1 {
				h := w.heading(n)
				w.page.H1 = append(w.page.H1, clip(cmp.Or(h.text, h.alt), maxHeading))
			}
		case atom.Img:
			if _, ok := attrOK(n, "alt"); !ok && attr(n, "role") != "presentation" && attr(n, "aria-hidden") != "true" {
				w.page.ImagesNoAlt++
			}
		case atom.A:
			if href := attr(n, "href"); href != "" {
				w.page.Links = append(w.page.Links, href)
				if attr(n, "aria-hidden") != "true" && !named(n) {
					w.page.LinksNoText = append(w.page.LinksNoText, href)
				}
			}
		}
	}
	if n.Type == html.TextNode && inBody {
		w.page.Words += countWords(n.Data)
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		w.walk(c, inHead, inBody)
	}
}

func (w *walker) meta(n *html.Node) {
	content := strings.TrimSpace(attr(n, "content"))
	name := strings.ToLower(attr(n, "name"))
	prop := strings.ToLower(attr(n, "property"))
	switch {
	case name == "description":
		w.page.Description = content
		if content != "" {
			w.distinct(&w.page.Descriptions, content)
		}
	case name == "viewport":
		w.page.Viewport = content
	case name == "robots" || name == "googlebot" || name == "bingbot":
		if content = strings.Trim(content, ","); content != "" {
			w.robots = append(w.robots, content)
		}
	case strings.HasPrefix(prop, "og:"):
		w.page.OG[prop] = content
	}
}

func (w *walker) link(n *html.Node, inBody bool) {
	href := strings.TrimSpace(attr(n, "href"))
	for _, rel := range strings.Fields(strings.ToLower(attr(n, "rel"))) {
		switch rel {
		case "canonical":
			w.page.Canonical = href
			w.page.CanonicalInBody = w.page.CanonicalInBody || inBody
			w.distinct(&w.page.Canonicals, href)
		case "alternate":
			if lang := attr(n, "hreflang"); lang != "" {
				w.page.Hreflang[strings.ToLower(lang)] = href
			}
		case "stylesheet":
			w.insecure(href)
		}
	}
}

// insecure notes a resource the page loads over plain http.
func (w *walker) insecure(src string) {
	const plain = "http://"
	if s := strings.TrimSpace(src); len(s) > len(plain) && strings.EqualFold(s[:len(plain)], plain) {
		w.distinct(&w.page.Insecure, s)
	}
}

// jsonld keeps the block's raw text: collapsing whitespace would change
// string values.
func (w *walker) jsonld(n *html.Node) {
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		b.WriteString(c.Data)
	}
	raw := strings.TrimSpace(b.String())
	if raw == "" {
		return
	}
	var v json.RawMessage
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		w.page.JSONLDErrs = append(w.page.JSONLDErrs, err.Error())
		return
	}
	w.page.JSONLD = append(w.page.JSONLD, v)
}

// named reports whether a link says where it leads: text, an image's alt, an
// SVG <title>, or a label on the link or on anything inside it.
func named(n *html.Node) bool {
	if n.Type == html.TextNode {
		return strings.TrimSpace(n.Data) != ""
	}
	if n.Type == html.ElementNode {
		for _, k := range []string{"aria-label", "aria-labelledby", "title", "alt"} {
			if strings.TrimSpace(attr(n, k)) != "" {
				return true
			}
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if named(c) {
			return true
		}
	}
	return false
}

// appRoots are the ids the common frameworks mount an app on: Vue, React,
// Quasar, Next.js, Nuxt and Svelte.
var appRoots = []string{"app", "root", "q-app", "__next", "__nuxt", "svelte"}

// hollow reports whether an element holds no element and no text.
func hollow(n *html.Node) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode || (c.Type == html.TextNode && strings.TrimSpace(c.Data) != "") {
			return false
		}
	}
	return true
}

// maxQuoted is how much of a value the site wrote a message repeats.
const maxQuoted = 200

// Quote writes a value the site wrote as a message may repeat it: in quotes,
// so it does not read as the message's own words, and cut at maxQuoted bytes,
// so one value cannot fill the report.
func Quote(s string) string {
	return strconv.Quote(short(s))
}

// short cuts s at maxQuoted bytes and marks the cut.
func short(s string) string { return Short(s, maxQuoted) }

// Short cuts s at limit bytes, at the end of a character, and marks the cut.
func Short(s string, limit int) string {
	if len(s) > limit {
		return clip(s, limit) + "…"
	}
	return s
}

// clip cuts s to at most limit bytes, at the end of a character. Bytes that
// are no character are cut at the limit.
func clip(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for back := 0; back < utf8.UTFMax && back <= limit; back++ {
		if utf8.RuneStart(s[limit-back]) {
			return s[:limit-back]
		}
	}
	return s[:limit]
}

// distinct adds v to the list unless it is already there. A set answers
// that: a page may repeat a tag tens of thousands of times.
func (w *walker) distinct(list *[]string, v string) {
	if w.seen[list][v] {
		return
	}
	if w.seen[list] == nil {
		w.seen[list] = map[string]bool{}
	}
	w.seen[list][v] = true
	*list = append(*list, v)
}

func attr(n *html.Node, key string) string {
	v, _ := attrOK(n, key)
	return v
}

func attrOK(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return a.Val, true
		}
	}
	return "", false
}

// unspaced are the scripts written without spaces between words.
var unspaced = []*unicode.RangeTable{unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai}

// countWords counts the words of a text. Chinese, Japanese and Thai put no
// space between words, so a run of their characters counts as one word for
// every two characters, about the length of a word in those languages.
func countWords(s string) int {
	words := 0
	for _, field := range strings.Fields(s) {
		chars := 0
		for _, r := range field {
			if unicode.In(r, unspaced...) {
				chars++
			}
		}
		words += max(1, (chars+1)/2)
	}
	return words
}

// headingText is what a heading holds: its text with the whitespace
// collapsed, and the alt text of its first image that has one, which stands
// for a heading that holds a logo and no words. The text is not read past
// maxHeading.
type headingText struct {
	text string
	// lead and trail say that whitespace came before the first word and
	// after the last, which a heading around this one has to know.
	lead, trail bool
	alt         string
}

// heading reads a heading once. A heading inside it is read once too and
// its text taken from there: a page may nest hundreds of headings around
// megabytes of text.
func (w *walker) heading(n *html.Node) headingText {
	if h, ok := w.headings[n]; ok {
		return h
	}
	var c collapser
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		for child := n.FirstChild; child != nil && !c.full(); child = child.NextSibling {
			switch {
			case child.Type == html.TextNode:
				c.add(child.Data)
			case child.Type == html.ElementNode && child.DataAtom == atom.H1:
				inner := w.heading(child)
				c.space = c.space || inner.lead
				c.add(inner.text)
				c.space = c.space || inner.trail
				c.alt = cmp.Or(c.alt, inner.alt)
			default:
				if child.Type == html.ElementNode && child.DataAtom == atom.Img {
					c.alt = cmp.Or(c.alt, strings.TrimSpace(attr(child, "alt")))
				}
				walk(child)
			}
		}
	}
	walk(n)
	h := headingText{text: c.text.String(), lead: c.lead, trail: c.space, alt: c.alt}
	if w.headings == nil {
		w.headings = map[*html.Node]headingText{}
	}
	w.headings[n] = h
	return h
}

// collapser puts text together the way strings.Fields and a join with
// spaces would, a piece at a time, and stops once it is past maxHeading.
type collapser struct {
	text strings.Builder
	// space says that whitespace came after the last word written.
	space bool
	lead  bool
	alt   string
}

func (c *collapser) full() bool { return c.text.Len() > maxHeading }

func (c *collapser) add(s string) {
	for len(s) > 0 && !c.full() {
		r, size := utf8.DecodeRuneInString(s)
		switch {
		case unicode.IsSpace(r):
			c.space = true
		case c.space && c.text.Len() == 0:
			c.lead, c.space = true, false
			c.text.WriteString(s[:size])
		case c.space:
			c.space = false
			c.text.WriteByte(' ')
			c.text.WriteString(s[:size])
		default:
			c.text.WriteString(s[:size])
		}
		s = s[size:]
	}
}

// text is the node's text content with its whitespace collapsed.
func text(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return strings.Join(strings.Fields(b.String()), " ")
}
