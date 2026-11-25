package freedcamp

import (
	"html"
	"regexp"
	"strconv"
	"strings"
)

var (
	reSpaces = regexp.MustCompile(`[ \t\r\n\f]+`)
	reEnd    = map[string]*regexp.Regexp{
		"script": regexp.MustCompile(`(?i)</script\s*>`),
		"style":  regexp.MustCompile(`(?i)</style\s*>`),
	}
)

// knownTags are the elements htmlToText treats as tags. Anything else in
// angle brackets, like "List<String>" or "<bob@example.com>", is text.
var knownTags = map[string]bool{
	"a": true, "abbr": true, "b": true, "big": true, "blockquote": true, "br": true,
	"caption": true, "center": true, "cite": true, "code": true, "col": true, "colgroup": true,
	"dd": true, "del": true, "div": true, "dl": true, "dt": true, "em": true, "font": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "hr": true,
	"i": true, "img": true, "ins": true, "kbd": true, "li": true, "mark": true, "ol": true,
	"p": true, "pre": true, "q": true, "s": true, "script": true, "small": true, "span": true,
	"strike": true, "strong": true, "style": true, "sub": true, "sup": true, "table": true,
	"tbody": true, "td": true, "tfoot": true, "th": true, "thead": true, "tr": true, "tt": true,
	"u": true, "ul": true,
}

// boolAttrs are the attributes allowed without a value. Other bare words
// mean the "<" is text: "a<b and c>d" is not a <b> tag.
var boolAttrs = map[string]bool{"checked": true, "disabled": true, "hidden": true, "nowrap": true, "selected": true}

// htmlToText turns Freedcamp HTML (descriptions, comments) into plain
// text. Blocks and <br> become line breaks, list items become "- " or
// "1. " lines, and a link keeps its URL when the text doesn't show it.
// Whitespace in the source collapses as in a browser, except inside <pre>.
//
// Only well-formed tags of known elements count as tags. Input with none
// is plain text and keeps its line breaks.
func htmlToText(s string) string {
	if !hasTag(s) {
		return strings.TrimSpace(strings.ReplaceAll(html.UnescapeString(s), "\u00a0", " "))
	}
	w := &textWriter{}
	var lists []int // one entry per open ul/ol: -1 for ul, else the last ol number
	var href string
	pre := 0
	for s != "" {
		// Find the next tag or comment; any other "<" is text.
		i, n := 0, 0
		var tag string
		var attrs map[string]string
		for ; i < len(s); i++ {
			if s[i] != '<' {
				continue
			}
			if strings.HasPrefix(s[i:], "<!--") {
				if end := strings.Index(s[i:], "-->"); end >= 0 {
					n = end + 3
					break
				}
				continue
			}
			if tag, attrs, n = parseTag(s[i:]); n > 0 {
				break
			}
		}
		if i > 0 {
			w.text(s[:i], pre > 0)
		}
		if i == len(s) {
			break
		}
		s = s[i+n:]
		if tag == "" { // a comment
			continue
		}
		closing := strings.HasPrefix(tag, "/")
		name := strings.ToLower(strings.TrimLeft(tag, "/"))
		if i := strings.IndexAny(name, " \t\r\n\f/"); i >= 0 {
			name = name[:i]
		}
		switch name {
		case "script", "style":
			// parseTag only accepts an opening one that has its closing tag.
			if !closing {
				s = s[reEnd[name].FindStringIndex(s)[1]:]
			}
		case "br":
			w.newline(true)
		case "p", "div", "h1", "h2", "h3", "h4", "h5", "h6", "tr", "blockquote", "table", "hr":
			w.newline(false)
		case "pre":
			w.newline(false)
			if closing {
				pre = max(pre-1, 0)
			} else {
				pre++
			}
		case "ul", "ol":
			w.newline(false)
			switch {
			case !closing && name == "ul":
				lists = append(lists, -1)
			case !closing:
				lists = append(lists, 0)
			case len(lists) > 0:
				lists = lists[:len(lists)-1]
			}
		case "li":
			w.newline(false)
			if closing {
				w.prefix = "" // an empty item drops its marker
				break
			}
			marker := "- "
			if n := len(lists); n > 0 && lists[n-1] >= 0 {
				lists[n-1]++
				marker = strconv.Itoa(lists[n-1]) + ". "
			}
			w.prefix = strings.Repeat("  ", max(len(lists)-1, 0)) + marker
		case "td", "th":
			if !closing && w.b.Len() > 0 && w.breaks == 0 {
				w.space = true
				w.write("|")
				w.space = true
			}
		case "a":
			if !closing {
				href = html.UnescapeString(attrs["href"])
				w.markAt = w.b.Len()
			} else if href != "" && !strings.HasPrefix(href, "#") && !strings.Contains(w.b.String()[w.markAt:], href) {
				w.space = true
				w.write("(" + href + ")")
				href = ""
			}
		}
	}
	return w.String()
}

// hasTag reports whether s has at least one tag that parseTag accepts.
func hasTag(s string) bool {
	for i := strings.IndexByte(s, '<'); i >= 0; {
		if _, _, n := parseTag(s[i:]); n > 0 {
			return true
		}
		j := strings.IndexByte(s[i+1:], '<')
		if j < 0 {
			return false
		}
		i += 1 + j
	}
	return false
}

// parseTag reads the tag at the start of s, which begins with "<". It
// returns the text between "<" and ">", the attributes by lowercase name
// (raw values, first one wins), and the tag's length, or n == 0 if s
// doesn't start with a well-formed tag of a known element. A ">" inside a
// quoted attribute value doesn't end the tag. An opening <script> or
// <style> counts only when its closing tag follows.
func parseTag(s string) (tag string, attrs map[string]string, n int) {
	i := 1
	closing := i < len(s) && s[i] == '/'
	if closing {
		i++
	}
	start := i
	for i < len(s) && isAlnum(s[i]) {
		i++
	}
	name := strings.ToLower(s[start:i])
	if !knownTags[name] {
		return "", nil, 0
	}
	for {
		ws := i
		for i < len(s) && isSpace(s[i]) {
			i++
		}
		switch {
		case i == len(s):
			return "", nil, 0
		case s[i] == '>' || s[i] == '/' && i+1 < len(s) && s[i+1] == '>' && !closing:
			tag, n = s[1:i], i+1
			if s[i] == '/' {
				n++
			}
			if re := reEnd[name]; re != nil && !closing && !re.MatchString(s[n:]) {
				return "", nil, 0
			}
			return tag, attrs, n
		case closing || i == ws:
			// A closing tag has no attributes, and attributes are
			// separated by whitespace.
			return "", nil, 0
		}
		// An attribute: name, then an optional =value.
		start := i
		for i < len(s) && (isAlnum(s[i]) || s[i] == '-' || s[i] == '_' || s[i] == ':' || s[i] == '.') {
			i++
		}
		if i == start {
			return "", nil, 0
		}
		attr := strings.ToLower(s[start:i])
		j := i
		for j < len(s) && isSpace(s[j]) {
			j++
		}
		if j == len(s) || s[j] != '=' {
			if !boolAttrs[attr] {
				return "", nil, 0
			}
			attrs = setAttr(attrs, attr, "")
			continue
		}
		i = j + 1
		for i < len(s) && isSpace(s[i]) {
			i++
		}
		if i == len(s) {
			return "", nil, 0
		}
		if q := s[i]; q == '"' || q == '\'' {
			end := strings.IndexByte(s[i+1:], q)
			if end < 0 {
				return "", nil, 0
			}
			attrs = setAttr(attrs, attr, s[i+1:i+1+end])
			i += end + 2
			continue
		}
		start = i
		for i < len(s) && !isSpace(s[i]) && !strings.ContainsRune("\"'<>=`", rune(s[i])) {
			i++
		}
		if i == start {
			return "", nil, 0
		}
		attrs = setAttr(attrs, attr, s[start:i])
	}
}

// setAttr adds an attribute unless it's already set: like browsers, the
// first one wins.
func setAttr(attrs map[string]string, name, value string) map[string]string {
	if attrs == nil {
		attrs = map[string]string{}
	}
	if _, ok := attrs[name]; !ok {
		attrs[name] = value
	}
	return attrs
}

func isAlnum(c byte) bool {
	return 'a' <= c|0x20 && c|0x20 <= 'z' || '0' <= c && c <= '9'
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

// textWriter builds the plain text. A space is written only when more
// text follows on the same line, and a list marker only when the item has
// text, so there are no trailing spaces or empty bullets.
type textWriter struct {
	b      strings.Builder
	breaks int    // line breaks at the end of b
	space  bool   // a space is due before the next text
	prefix string // list marker for the next line's first text
	markAt int    // where the open link's text starts
}

func (w *textWriter) write(s string) {
	if w.b.Len() == 0 || w.breaks > 0 {
		w.b.WriteString(w.prefix)
		w.prefix = ""
	} else if w.space {
		w.b.WriteByte(' ')
	}
	w.b.WriteString(s)
	w.space, w.breaks = false, 0
}

func (w *textWriter) text(s string, pre bool) {
	s = strings.ReplaceAll(html.UnescapeString(s), "\u00a0", " ")
	if pre {
		for i, line := range strings.Split(s, "\n") {
			if i > 0 {
				w.newline(true)
			}
			if line != "" {
				w.write(line)
			}
		}
		return
	}
	s = reSpaces.ReplaceAllString(s, " ")
	core := strings.Trim(s, " ")
	if core == "" {
		w.space = w.space || s != ""
		return
	}
	w.space = w.space || s[0] == ' '
	w.write(core)
	w.space = s[len(s)-1] == ' '
}

// newline ends the current line. A forced break (<br>) can add up to one
// blank line; a block boundary only ends a line that has text on it.
func (w *textWriter) newline(force bool) {
	w.space = false
	if w.b.Len() == 0 || w.breaks >= 2 || (!force && w.breaks > 0) {
		return
	}
	w.b.WriteByte('\n')
	w.breaks++
}

func (w *textWriter) String() string { return strings.TrimSpace(w.b.String()) }
