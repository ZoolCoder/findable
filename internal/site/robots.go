package site

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// Robots is a parsed robots.txt (RFC 9309).
type Robots struct {
	Groups   []RobotsGroup
	Sitemaps []string
	// Typos are the lines whose key is a misspelt directive.
	Typos []RobotsTypo
}

// RobotsTypo is one line whose key is close to a directive without being one.
type RobotsTypo struct {
	Line  int
	Key   string // as written
	Means string // the directive it is close to
}

// RobotsGroup is one or more user-agent lines and the rules under them.
type RobotsGroup struct {
	Agents []string
	Rules  []RobotsRule
}

// RobotsRule is one allow or disallow line.
type RobotsRule struct {
	Allow   bool
	Pattern string
}

// ParseRobots reads a robots.txt body. Lines it does not understand are
// skipped, as crawlers skip them.
func ParseRobots(body string) Robots {
	var (
		r         Robots
		cur       *RobotsGroup
		lastAgent bool
	)
	body = strings.TrimPrefix(body, "\ufeff")
	n := 0
	for line := range strings.Lines(body) {
		n++
		line, _, _ = strings.Cut(line, "#")
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key, val = strings.ToLower(strings.TrimSpace(key)), strings.TrimSpace(val)
		switch key {
		case "user-agent":
			if !lastAgent {
				r.Groups = append(r.Groups, RobotsGroup{})
				cur = &r.Groups[len(r.Groups)-1]
			}
			cur.Agents = append(cur.Agents, strings.ToLower(val))
			lastAgent = true
			continue
		case "allow", "disallow":
			// An empty disallow allows everything: no rule at all.
			if cur != nil && val != "" {
				cur.Rules = append(cur.Rules, RobotsRule{Allow: key == "allow", Pattern: encodeRobotsPath(val)})
			}
			lastAgent = false
		case "sitemap":
			r.Sitemaps = append(r.Sitemaps, val)
		default:
			if means := misspelt(key); means != "" {
				r.Typos = append(r.Typos, RobotsTypo{Line: n, Key: strings.TrimSpace(strings.SplitN(line, ":", 2)[0]), Means: means})
			}
		}
	}
	return r
}

// misspelt names the directive key is a slip of: the same letters with other
// separators (user agent, site-map) or an edit or two away (dissallow). Keys
// that are something else (crawl-delay, host, content-signal) return "".
func misspelt(key string) string {
	if len(key) > 2*len("user-agent") {
		return ""
	}
	key = strings.NewReplacer(" ", "", "-", "", "_", "").Replace(key)
	for _, d := range []struct {
		letters, name string
		slips         int
	}{{"useragent", "User-agent", 2}, {"disallow", "Disallow", 2}, {"allow", "Allow", 1}, {"sitemap", "Sitemap", 2}} {
		if editDistance(key, d.letters) <= d.slips {
			return d.name
		}
	}
	return ""
}

func editDistance(a, b string) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := 1; i <= len(a); i++ {
		diag := row[0]
		row[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			diag, row[j] = row[j], min(row[j]+1, row[j-1]+1, diag+cost)
		}
	}
	return row[len(b)]
}

// rules returns the rules for agent: every group naming it, merged, or the
// groups for * when none does.
func (r Robots) rules(agent string) (rules []RobotsRule, named bool) {
	agent = strings.ToLower(agent)
	for _, want := range []string{agent, "*"} {
		for _, g := range r.Groups {
			if slices.Contains(g.Agents, want) {
				rules = append(rules, g.Rules...)
				named = true
			}
		}
		if named {
			return rules, want == agent
		}
	}
	return nil, false
}

// Named reports whether a group names agent itself rather than leaving it
// to the * group.
func (r Robots) Named(agent string) bool {
	_, named := r.rules(agent)
	return named
}

// Allowed reports whether agent may fetch path. The longest matching rule
// wins; on a tie, allow wins.
func (r Robots) Allowed(agent, path string) bool {
	rules, _ := r.rules(agent)
	return AgentRules{rules}.Allowed(path)
}

// AgentRules are the rules of a robots.txt that apply to one crawler. They
// are not changed once built, so goroutines may share them.
type AgentRules struct {
	rules []RobotsRule
}

// For returns the rules for agent with each rule kept once: the form to
// test many paths against.
func (r Robots) For(agent string) AgentRules {
	rules, _ := r.rules(agent)
	slices.SortFunc(rules, func(a, b RobotsRule) int {
		return cmp.Or(strings.Compare(a.Pattern, b.Pattern), cmp.Compare(btoi(a.Allow), btoi(b.Allow)))
	})
	return AgentRules{slices.Compact(rules)}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Allowed reports whether the crawler may fetch path.
func (a AgentRules) Allowed(path string) bool {
	path = encodeRobotsPath(path)
	best, allow := -1, true
	for _, rule := range a.rules {
		if !robotsMatch(rule.Pattern, path) {
			continue
		}
		n := len(rule.Pattern)
		if n > best || (n == best && rule.Allow) {
			best, allow = n, rule.Allow
		}
	}
	return allow
}

// encodeRobotsPath puts a pattern or path in the form RFC 9309 matches on:
// non-ASCII bytes percent-encoded, the hex of every escape upper case.
func encodeRobotsPath(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c >= 0x80:
			fmt.Fprintf(&b, "%%%02X", c)
		case c == '%' && i+2 < len(s) && isHex(s[i+1]) && isHex(s[i+2]):
			b.WriteString("%" + strings.ToUpper(s[i+1:i+3]))
			i += 2
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// robotsMatch reports whether a rule's pattern matches a path from its
// start: * stands for any run of characters, and a final $ for the end of
// the path.
func robotsMatch(pattern, path string) bool {
	if !strings.ContainsAny(pattern, "*$") {
		return strings.HasPrefix(path, pattern)
	}
	pattern, end := strings.CutSuffix(pattern, "$")
	first, pattern, wild := strings.Cut(pattern, "*")
	if !strings.HasPrefix(path, first) {
		return false
	}
	rest := path[len(first):]
	if !wild {
		return !end || rest == ""
	}
	// The first place a part fits leaves the most of the path for the
	// parts after it.
	for {
		part, after, more := strings.Cut(pattern, "*")
		if !more {
			if end {
				return strings.HasSuffix(rest, part)
			}
			return strings.Contains(rest, part)
		}
		i := strings.Index(rest, part)
		if i < 0 {
			return false
		}
		rest, pattern = rest[i+len(part):], after
	}
}
