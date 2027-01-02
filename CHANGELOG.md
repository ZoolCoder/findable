# Changelog

Notable changes, newest first. Versions follow [semver](https://semver.org);
before 1.0 a minor bump may change the config format, and any that does says so
here with what to edit.

## 0.3.0 - 2027-01-02

- `robots.txt` is read to 500 KiB, as Google reads it, and `robots.size` says
  when a file is larger and the rest was not checked. Rules past that point
  counted in the audit though no search engine obeys them, and a crawl of a
  site whose `robots.txt` is over 5 MB failed.
  When the AI crawler block would end past that point, the plan lists a
  `MANUAL` step in place of an update that no crawler would see.
- An interrupt while robots.txt is asked for ends the crawl as an interrupt.
  It read as a site that could not be reached: `reach …/robots.txt: "context
  canceled"`.
- `links.broken` and `hreflang.invalid` count every path and code they do not
  name. Paths that share their first 200 bytes read the same in a finding and
  are one: 150 such dead links gave one finding and `50 more`, and now give
  one and `149 more`.
- The fix of `hreflang.reciprocal` quotes the two paths it names, and the
  fix of `meta.canonical.missing` cuts the URL it proposes at 1024 bytes.
  Both gave the page's path whole, which on a crawl is the site's to write.
- An interrupt ends a crawl while it passes over the pages `robots.txt`
  disallows. With 20,000 wildcard rules and 5,000 such pages in the
  sitemap, Ctrl-C was answered eleven seconds late.
- A crawl reads `llms.txt` and `llms-full.txt` under the rules of
  `robots.txt`, as it reads the sitemaps and the pages. They were read
  first, so a redirect from `/llms.txt` to a path the rules keep findable
  out of was followed.
- `links.broken` names the first hundred paths a page links that are not
  pages, and `hreflang.invalid` the first hundred codes of a page that are
  no language; the rest are counted: `links to 200 more paths that are not
  pages`. One page of 20,000 dead links gave 20,000 findings, 2 MB of
  report.
- A finding names at most 1024 bytes of a page's path and marks the cut with
  `…`. A sitemap, a link or `llms.txt` can name a path of any length that no
  page was read for, and `sitemap.url.*`, `crawl.skipped`, `crawl.failed`
  and `ai.llms.link` put a path of 100,000 bytes into the report whole.
- A sitemap whose elements nest more than 16 deep is not read, and
  `sitemap.invalid` says so. The protocol and its image, video and news
  extensions stay within five. A 50 MB sitemap of elements that never close
  took 2 GB of memory and nine seconds to find no URL in; it is now refused
  in a few milliseconds. An ordinary sitemap of 50,000 entries is read in
  about half the time.
- Every reason a sitemap does not parse is cut at 200 bytes, not only a
  syntax error: a sitemap that declared an encoding 40,000 characters long
  got all of them back in `sitemap.invalid`. A refused encoding now reads
  `its encoding is "Shift_JIS": a sitemap must be UTF-8`, and an empty file
  `it has no root element`. `sitemap.invalid` names the first five sitemaps
  that could not be read and counts the rest.
- The reason a request failed is quoted and cut like any other value from the
  site. The client words it partly as the server chose, such as the names in
  its certificate, and the reason went into `crawl.failed`,
  `sitemap.url.status`, `sitemap.invalid` and the error of a crawl that could
  not fetch `robots.txt` as it came, line breaks and escape characters
  included. A reason now reads `did not answer: "tls: ..."`.
- The audit of a large site is linear in its links. Every link was looked up
  by searching all pages, so 2,000 pages of 50 links took 2.5 seconds and
  20,000 did not finish in four minutes; they now take 0.3 and 5 seconds.
- A directory read places each page by its path at once. It used to search
  the pages read so far for every file, so 50,000 pages took 42 seconds
  before the first check ran; they now take 0.2.
- A finding quotes each value it repeats from the site and cuts it at 200
  bytes: a canonical, a link, a redirect target, a `Location` or
  `Content-Type` header, a sitemap address or root element, a `lang`, an
  hreflang code, a structured-data type, name, date or phone number. One
  5,000-byte URL used to put 25,000 bytes into a single `redirect.chain`
  finding, and a value without quotes read as part of the message. Messages
  that named a URL or path bare now show it in quotes, for example
  `links to "/nope", which is not a page`.
- `robots.typo` reports the first five misspelt keys of a `robots.txt` and
  then one finding with the number of the rest. A file that spelt one slip
  thousands of ways got a finding for each. The same key in another case is
  now one key.
- A page that puts one `<h1>` inside another is read once, and a page keeps
  its first hundred `<h1>`. Each heading used to copy all the text inside it,
  so 250 headings nested around 5 MB of text took 32 seconds to read and
  allocated 6.5 GB; they now take 0.25 seconds and 68 MB. The checks ask
  whether a page has no `<h1>`, one or more, so what they report is the same,
  except for a page whose first hundred `<h1>` are all empty: it is reported
  as having an empty `<h1>`.
- A large `robots.txt` costs less for every address tested against it. The
  rules for a crawler are put together once for a crawl and once for the
  `index.blocked` check, each rule kept once, and a wildcard rule is matched
  without being taken apart first. A 5 MB file that repeats one wildcard
  rule 374,491 times took 52 ms for each address of 1 KB and now takes 4
  microseconds. The same number of different rules still takes 12 ms.
- A sitemap is read one entry at a time and no further than the 50,000
  entries it may hold. Every entry was decoded before any was counted, so
  a gzipped sitemap of 76 KB that unpacks to millions of empty entries took
  a gigabyte of memory. The rest of such a file is no longer checked: it is
  reported as holding more than 50,000 URLs, as before.
- A `sitemap.xml` that is a web page, as a server sends when it answers
  every unknown address with its own HTML, is reported as having the root
  element `<html>`. It was reported with the XML parser's first complaint
  about the HTML.
- A `max-snippet:`, `max-image-preview:` or `max-video-preview:` rule with
  no value no longer takes the rule after a comma, or the next robots meta
  tag, as its value. `max-snippet:` in one tag and `none` in the next read
  as `max-snippet:none`, and the page was not reported as noindex.
- The `plan-apply` skill keeps plan before apply when the agent cannot run
  findable itself: it gives the plan command alone and the apply command
  only as the step after the user has read the plan and said yes.
- The `ai-search` skill no longer lets an agent take "whatever you think is
  best" as the owner's choice of AI crawler policy. It names the policy it
  recommends and asks for a yes or another choice.
- Input written to stall the audit costs less. A page that
  repeats `<title>`, a description, a canonical link or an `http://`
  resource tens of thousands of times took half a minute to read and now
  takes a fraction of a second, as do pages that name thousands of
  `hreflang` alternates, whether or not the other page links back. A
  page with a hundred thousand `robots` meta tags took seconds to read
  and no longer does. A `robots.txt` with tens of thousands of wildcard
  rules took most of a second for every address tested against it, and
  now takes a few milliseconds. An `<h1>` is kept to its first 1000 bytes, a
  sitemap keeps no more unreadable `lastmod` values than it
  keeps URLs, and a sitemap index that names more than 50,000 sitemaps
  is reported as naming more, without the names being kept.
- A `max-snippet:`, `max-image-preview:` or `max-video-preview:` rule
  written with a space after its colon takes the one value that follows.
  A value that ended in a colon made it take the next part as well.
- A `robots.txt` key is read as a misspelt rule only when the key as
  written is short. A long run of hyphens before `allow` was one.
- A sitemap that could not be read is named in quotes, as every other
  value a site controls is. A `Sitemap:` line of `robots.txt` reached
  the `sitemap.invalid` message as written, control characters included,
  and a live crawl named the sitemap twice. The message of an XML syntax
  error, which repeats the sitemap's own text, is quoted as well.
- A sitemap that declares its encoding more than once is refused. Each
  declaration converted the rest of the file again and could double it, so
  a gzipped sitemap of a few hundred bytes could take gigabytes of memory.
- New check `schema.product.fields` (warning): a `Product` with no `name`,
  with none of `offers`, `review` and `aggregateRating` (Google shows a
  product result only with one of them), or with an offer that names no
  price. A price of 0 counts; an offer named by an `@id` the page does not
  carry is left alone.
- New check `content.mixed` (warning): a page of an `https` site that loads
  a script, stylesheet, frame, image or media file over `http://`. A browser
  blocks such a script, stylesheet or frame and upgrades or drops an image,
  so the page people get is not the page that was built. The finding names
  the first such address.
- New check `schema.faq.items` (warning): a `FAQPage` block with no
  `mainEntity`, a question with no `name`, or a question whose
  `acceptedAnswer` carries no `text`. Such a block marks up a question with
  nothing to show or quote for it. Questions and answers named by `@id` are
  followed within the page.
- New check `links.text.missing` (warning): a link with no text, no image
  `alt`, no SVG `<title>` and no `aria-label` or `title`, typically a link
  around an icon. A search engine reads a link's text to learn what the
  target is about, and a screen reader announces only "link". The finding
  names the first such link on the page.
- New check `content.unrendered` (warning): a page whose app root, such as
  `<div id="app">` or `<div id="root">`, is empty in the HTML and that holds
  under 50 words. JavaScript draws such a page, and a crawler that does not
  run scripts, as most AI crawlers do not, reads a blank page. The page is
  no longer also reported as `content.thin`.
- New checks `meta.title.multiple` and `meta.description.multiple`
  (warnings): a page with two `<title>` elements or two meta descriptions
  that say different things. Browsers and search engines read the first
  `<title>`, so the page's own title is lost when the HTML template's comes
  first, and a search engine picks one of the descriptions. The same words
  written twice are left alone.
- New check `meta.lang.mismatch` (warning), with two or more locales: an
  `<html lang>` in another language than the page's locale, such as
  `lang="en"` on every page under `/ro/`. Browsers then offer to translate a
  page that is already in the reader's language, and screen readers read it
  in the wrong voice. Only the language is compared, so `ro-RO` matches
  `ro`, and the two codes of one language match, such as `nb` on a page
  under `/no/`. A `lang` written once in the HTML template is the usual
  cause.
- `content.thin` counts words in Chinese, Japanese and Thai. These are
  written without spaces, so a whole paragraph counted as one word and every
  page in those languages was reported as thin. A run of their characters
  now counts as one word for every two characters.
- A sitemap declared as `ISO-8859-1` or `US-ASCII` is read. It was
  `sitemap.invalid` with a message about Go's XML decoder. Any other
  encoding is still `sitemap.invalid`, and the message now says that a
  sitemap must be UTF-8.
- A canonical that writes the site's host in capitals,
  `https://Example.com/about`, is no longer `meta.canonical.host`: a host
  name reads the same in any case.
- A robots rule written with a space after its colon is read as one rule.
  `max-image-preview: none` was taken for `none` and the page reported as
  `index.noindex`, an error, and `max-snippet: 0` was not `index.nosnippet`.
- A page's `<base href>` is honoured. Relative links, canonicals and
  hreflang alternates on a page with `<base href="/">`, as Angular and
  Flutter builds write it, were resolved against the page's own address:
  the audit reported working links as `links.broken` and a crawl asked the
  server for addresses that do not exist.
- `meta.h1.missing` also reports an `<h1>` with nothing in it, which passed
  as a heading before. An `<h1>` that holds only an image counts by the
  image's alt text.
- The structured data checks read JSON-LD the way sites write it, and five
  false findings are gone:
  - a JobPosting whose `hiringOrganization` is an `@id` reference to an
    Organization in the same `@graph` was `schema.jobposting.required`;
  - a date with a zone offset without its colon, `2026-10-23T09:00:00+0000`,
    was `schema.article.dates`, and such a `validThrough` was never reported
    as `schema.jobposting.expired`;
  - a breadcrumb `position` written as the string `"1"` was
    `schema.breadcrumb.position`;
  - a type the `schema:` config expects was `schema.expected` when the page
    carries it inside another node, such as the `breadcrumb` of a WebPage;
  - a Dentist, a Hotel, a Plumber and some eighty more LocalBusiness
    subtypes were not checked as a business at all.
- hreflang codes with a region or script count for the locale they belong
  to. With `locales: [en, ro]`, a site that writes `hreflang="en-US"` and
  `hreflang="ro-RO"` had every page reported as `hreflang.self` and
  `hreflang.reciprocal`, because only the bare `en` was looked up.
- A page the sitemap lists under more than one query string, such as
  `/list?page=1` and `/list?page=2`, is no longer reported as
  `sitemap.url.redirect`. A crawl reads each path once, so the second
  entry was compared with the address of the first. For the same reason a
  link with a query gave `links.redirect` and a canonical without one gave
  `meta.canonical.redirect`. The three checks now compare scheme, host and
  path, and leave the query out.
- A link to a file the site holds is not a broken link. Only a short list
  of extensions counted as files, so a link to a `.docx`, an `.ics` or an
  `.rss` feed that is in the build was reported as `links.broken`, and on a
  crawl as `crawl.failed`. A directory read now knows every file of the
  build, and a crawl takes a URL with an extension that answers 200 with
  something other than HTML for the file it is. A page whose path ends
  like a file, such as `/blog/using-node.js`, is checked as a page. A link
  to a file the build lacks is still `links.broken`.
- A crawl that follows links asks for each link as the page wrote it. It
  asked for `/about` when the link said `/about.html`, and for `/blog`
  when it said `/blog/`: on a plain static server the first is a 404, so a
  live page was reported as `crawl.failed`. The same holds for a canonical
  and for the end of a redirect.
- `base_url` and `url` with a path, such as `https://example.com/project`,
  are refused. The path was dropped without a word, and a correct site
  then had every canonical, link and sitemap entry reported as wrong.
- A directory read follows the `Sitemap:` lines in robots.txt, as a crawl
  does. A build whose sitemap is not called `sitemap.xml`, such as Astro's
  `sitemap-index.xml`, was reported as `sitemap.missing` with every page
  left out of it. A sitemap robots.txt names and the build lacks is now
  `sitemap.invalid`, naming the file, in both kinds of read.
- New check `sitemap.lastmod` (warning): a sitemap `<lastmod>` that is not
  a W3C date, such as `2026-09-01 12:00:00` or a time without a zone
  offset. Google treats such a date as invalid. The finding counts the
  entries and quotes the first.
- New check `meta.canonical.body` (warning): a canonical link outside the
  `<head>`. Google accepts it only in the head, and an element that cannot
  be in a head, such as a tracking `<img>` or a `<div>`, ends the head for
  everything below it. Until now findable read such a link as the page's
  canonical.
- The `launch` skill no longer lets an agent take "deploy it" as the yes to
  deploy when the launch checks had not been reported yet. It reports what
  the checks found and what the deploy will change, then asks.
- New check `robots.typo` (warning): a robots.txt line whose key is a
  misspelt directive, such as `Dissallow:`, `User agent:` or `Site-map:`. A
  crawler that does not guess at it skips the line, so the rule does not
  apply. Other keys (`Crawl-delay`, `Host`, `Content-Signal`) are not
  reported.
- New check `meta.canonical.multiple` (warning): a page with more than one
  canonical link, naming different URLs. Search engines are likely to ignore
  all of them.
- A live crawl read only the first `X-Robots-Tag` header, so a `noindex` in a
  second one was missed, and a value for another crawler (`otherbot: noindex`)
  counted as noindex for search. Every header is read now, and a value that
  names a crawler other than Googlebot or Bingbot is left out.
  `<meta name="bingbot">` is read like `<meta name="googlebot">`.
- The AI crawler list gains the tokens Mistral, Amazon, Meta and DuckDuckGo
  document: DuckAssistBot, MistralAI-Index, Amzn-SearchBot and Meta-WebIndexer
  as `search`; MistralAI-User, Amzn-User and Meta-ExternalFetcher as `user`;
  MistralAI-Training and Amazonbot as `training`. With a kind set to `block`,
  the next `plan` shows the managed robots.txt block growing by these agents,
  and `ai.crawler.allowed` reports them until it is applied. With a kind set
  to `allow`, a robots.txt that already blocks one of them now reports
  `ai.crawler.blocked`.
- New checks. `index.blocked` (warning): a page that asks to be indexed and
  that robots.txt keeps Googlebot or Bingbot off. `index.nosnippet`
  (information): an indexable page with `nosnippet` or `max-snippet:0`.
  `meta.viewport.missing` (warning): no viewport meta tag.
  `social.og.image` (information): an `og:image` that is not an absolute
  URL. A site that was clean can report these after the upgrade; `ignore:`
  takes each id.
- `hreflang.invalid` accepts a language with a script and a region, such as
  `zh-Hant-TW`, which it reported as not a language code. A code that ends in
  a hyphen, such as `en-`, is now reported.
- Built with Go 1.26.12, which fixes five vulnerabilities in `net/http` and
  `mime/multipart` that a crawl or `findable ui` could reach (GO-2026-7037,
  GO-2026-7039, GO-2026-7049, GO-2026-7051, GO-2026-7052).

## 0.2.1 - 2026-12-09

- toolshell v0.5.0. The plan, saved plans and exit codes now come from its
  `plan` package. The saved-plan format is unchanged, so a plan saved by
  0.2.0 still applies; a saved plan with anything after it is now refused.
- MCP: the tools no longer take a `config` input, and one an agent still
  passes is ignored: they use the default lookup (`$FINDABLE_CONFIG`,
  `./findable.yaml`, then the user config), so set `FINDABLE_CONFIG` in the
  MCP server's environment. A `plan_id` now works once and expires after 10
  minutes; an apply that fails part-way spends it too, while one refused
  before it changed anything keeps it. Every call is logged, input but not
  output, to `mcp-calls.jsonl` in `$XDG_STATE_HOME/findable`. Replies have
  terminal and bidi control characters removed, and the terminal command a
  refused apply names is shell-quoted.
- Ctrl-C during `apply` stops it before the next action and says where it
  stopped; a second Ctrl-C ends the process. `audit`, `status` and `doctor`
  stop on it too, and a second Ctrl-C now ends `ui` while it shuts down.
- The config lookup honours an absolute `XDG_CONFIG_HOME`; a relative one is
  ignored.
- `plan -out` writes the plan atomically, so a failed save leaves the
  earlier plan whole, and always as 0600.
- `plan -json` actions carry `destructive`.
- Text from outside findable, in plan, audit, status and doctor output, in
  `-json` and in the `error:` line, has bidi and other invisible format
  characters removed as well as control characters. `audit -json` and
  `status -json` escape them. Plan column widths count characters, not
  bytes.
- The deletion prompt reads "this plan deletes or overwrites things", and
  so does the error for one with the config on stdin. A saved plan applied
  with another `-target` selection says "this plan was saved for [...]".
- Built with Go 1.26.11, which fixes a crash in the net/http HTTP/1 server
  (GO-2026-6859).

## 0.2.0 - 2026-10-23

- A live crawl records the URL each page answers 200 at and the redirects on
  the way. New checks use it: `sitemap.url.redirect`, `meta.canonical.redirect`,
  `hreflang.redirect`, `links.redirect` and `redirect.temporary` catch a site
  that names its pages without the trailing slash it serves them at.
- `brand:` (defaults to `business.name`) checks that titles name the brand
  (`meta.title.brand`) and that the home page carries a WebSite block with it
  (`schema.website.name`).
- `queries:` names the search each page is meant to rank for; `content.query`
  checks its words are in the title, h1 and description.
- `schema.organization.sameas`: an Organization block without `sameAs`.
- `redirect.chain`: a URL that redirects more than once before a page
  answers, with every hop and its status. `meta.canonical.target`: a canonical
  naming a page that does not exist, or on a live crawl one that answers an
  error or a redirect; the crawl now reads every canonical a page names, so
  that status is known even when nothing links there.
- `llms_txt.full: true` writes `llms-full.txt`, the text of every page
  llms.txt lists, next to it; `ai.llms.full.missing` notes an llms.txt
  without one.
- Experience and authorship signals: `schema.article.author` and
  `schema.article.dates` check every Article, BlogPosting or NewsArticle for
  a named author, an ISO 8601 `datePublished` and a `dateModified`;
  `about.missing` and `about.people.missing` note a site with no about page,
  or one whose structured data names no person.
- `crawl.failed`: pages a live crawl reached by a link or redirect but could
  not read, beyond what `sitemap.url.status` already reports.
- A sitemap robots.txt names but that cannot be read is `sitemap.invalid`
  with the URL and status, not "there is no sitemap.xml"; a built site with a
  page that does not parse reports it as `crawl.failed` and audits the rest,
  instead of aborting; a live site whose robots.txt shuts findable out
  reports `crawl.skipped` instead of failing the target.
- Page text keeps `<pre>` blocks as fenced code, comes from `<main>` before
  any `<article>` in a sidebar, and escapes lines that start with `#`, so
  llms-full.txt does not turn "#1 rated" into a heading; headings in it stop
  at six levels.
- The crawler tests robots.txt against the URL it fetches, so `Disallow: /*?`
  no longer skips `/search`; link following stops at 50,000 paths and marks
  the crawl truncated; repeated child sitemaps are read once and the URL cap
  is reported only when it cut something.
- Report messages quote type names and phone numbers taken from the page, and
  plan details drop control characters, so a hostile page cannot forge rows
  or send terminal escapes. The local admin page refuses a second apply on a
  target while one runs.
- The plugin's apply guard reads a command with embedded newlines or tabs as
  separate commands and treats `-out` as a value flag, so `findable apply
  -yes` can no longer slip past it on a second line. It also asks for a
  quoted `-yes`, a backslash-newline continuation, a redirect, a subshell or
  an `sh -c` wrapper, reads only the command (not the session's paths) and
  checks every command between `;`, `&&` and `|`, so a bare apply cannot hide
  behind a planned one; `hooks/guard-apply_test.sh` runs every case in CI.
- `findable -config f.yaml apply` is refused with "put the command first"
  instead of silently running a plan and exiting 0; `status` exits 1 after
  printing every row when a target cannot be read.
- The crawl refuses to follow a redirect into a path robots.txt disallows and
  lists the redirecting URL under `crawl.skipped`; canonical and redirect
  targets are tested against robots.txt as requested, trailing slash kept; it
  stops after a bounded number of requests (four per page of `max_pages`) and
  marks the crawl truncated, so dead links or endless redirects cannot hold
  it; and it follows exactly the five redirects the message names.
- Pages whose last path segment has a dot, such as `/docs/v2.0`, are crawled
  and checked: only known asset extensions (`.pdf`, `.png`, `.js`, ...) count
  as files. robots.txt rules written in non-ASCII characters match the
  percent-encoded request path, and paths ending in several slashes are one
  page.
- Page paths keep control characters percent-encoded, and the audit text
  report, `status` and the admin page drop them from page-derived text, so a
  hostile link cannot forge report rows or send terminal escapes anywhere
  they are shown.
- `crawl.shadowed`: a built directory with both `a.html` and `a/index.html`
  yields one page for `/a` and names the file that was not checked, instead
  of two pages with the same path.
- llms-full.txt leaves `#` lines inside fenced code blocks alone; page text
  keeps a `<header>` or `<footer>` inside `<main>`, `<article>` or
  `<section>`, renders every `<article>` when there is no `<main>`, and
  escapes a paragraph that begins with a code fence, quote or list marker, so
  one page cannot swallow the pages after it. llms.txt descriptions can no
  longer add links.
- `plan` and `apply` refuse a robots.txt with a `findable:start` or
  `findable:end` line without its pair and name the file to fix, instead of
  deleting the rules between a stray marker and the next block.
- Article checks accept an author given as a plain name or an `@id` reference
  to a Person in the same structured data, and dates without seconds;
  `about.people.missing` accepts a Person named as `mainEntity`, `about`,
  `author` or `creator`; a one-object BreadcrumbList `itemListElement` is not
  "empty"; LocalBusiness types get the Organization `logo` and `sameAs`
  checks; a canonical on the wrong scheme or host is reported once; merged
  redirect findings present their URLs as an example, not as the fix for
  every listed page.
- Relative links such as `other` or `../x` on a page served from a directory
  (`blog/post/index.html`) resolve against the URL the page is served at, so
  valid links are no longer reported broken or orphaned, canonical and
  hreflang checks agree with the browser, and the crawler queues the right
  URLs.
- The crawl tests robots.txt against the path as requested (trailing slash,
  `.html` and query kept), so `Disallow: /private/` is honoured; reads every
  `Sitemap:` line, not the first; ignores a UTF-8 BOM; and no longer fetches
  PDFs, images and other files a sitemap lists, nor reports them as errors.
- A robots.txt answering 5xx or 429 stops the crawl instead of counting as
  absent; a cancelled crawl returns an error instead of a partial site; a
  crawl that reads no page fails with the reason instead of a clean audit.
- Sitemaps up to 50 MB are read in full and larger ones reported as too
  large; reading stops at 50,000 URLs or 50 files and says so; every failed
  child sitemap is reported, not only the last.
- `meta.title.duplicate` and `meta.description.duplicate` also fire when the
  shared text is too short or too long; `schema.jobposting.expired` no longer
  fires on the last day of a date-only `validThrough`.
- `audit -exit-code` exits 1 when any target is unreadable, whatever the
  order; the text report shows that target as an error, not `0 findings`.
  `-h` exits 0.
- A saved plan pins the write directory and a SHA-256 of each generated file,
  so `apply` refuses a plan whose files or destination changed after review.
- llms.txt descriptions are collapsed to one line, so a meta description
  cannot add headings or links to it.
- Config: `url:` with `base_url:` is rejected (the crawled origin is the
  judged one; before, `url:` was silently never fetched); a config with no
  targets is rejected.
- CI pins the plugin validator and goreleaser to exact versions; the release
  checkout no longer keeps the token in git config.
- Built with Go 1.26.10, which fixes GO-2026-6809 in `crypto/x509`
  (compromised intermediate certificates were trusted).

## 0.1.0 - 2026-10-13

- `audit`: technical SEO, structured data, hreflang, local NAP and AI search
  checks over a built directory or a live crawl, every finding with its pages
  and a fix; `-exit-code` gates CI.
- The `site` provider: `plan` lists findings as MANUAL and the files it can
  write; `apply` writes the robots.txt AI crawler block and llms.txt, then
  verifies.
- Skills for setup, plan and apply, SEO audit, schema, international, AI
  search, local SEO, off-site, content planning, conversion, measurement and
  launch; subagents per area; the `audit` and `reach` commands; evals.
- `ui`: the admin page. `mcp`: the MCP server with an `audit` tool.
- A live crawl stays on the site's host: redirects and sitemaps elsewhere are
  reported, not followed. It honours robots.txt for the `findable` token, reads
  `.xml.gz` sitemaps, fetches each URL as the sitemap lists it, and reports
  sitemap URLs that fail (`sitemap.url.status`) and what it could not read
  (`crawl.skipped`, `crawl.truncated`).
