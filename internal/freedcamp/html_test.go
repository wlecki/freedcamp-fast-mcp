package freedcamp

import "testing"

func TestHTMLToText(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"plain\ntext", "plain\ntext"},
		{"Tom &amp; Jerry", "Tom & Jerry"},
		// From the docs example: source newlines must not add line breaks.
		{"<p>пат<br />\n </p>\n", "пат"},
		{"<p>one</p>\n<p>two</p>", "one\ntwo"},
		{"a<br>b<br/><br />c", "a\nb\n\nc"},
		{"<p>Agenda:</p><ul><li>scope</li><li>dates</li></ul>", "Agenda:\n- scope\n- dates"},
		{"<ol>\n <li>first</li>\n <li><p>second</p></li>\n</ol>", "1. first\n2. second"},
		{"<ul><li>a<ul><li>b</li></ul></li><li>c</li></ul>", "- a\n  - b\n- c"},
		{"<ul><li></li><li>x</li></ul>", "- x"},
		{"<ul><li>a</li><li></li></ul><p>b</p>", "- a\nb"},
		{"<ul><li>a</li><li><br></li></ul>b", "- a\n\nb"},
		{"<b>bold</b>   and\n<i>it</i>&nbsp;&lt;3", "bold and it <3"},
		{`see <a href="https://x.io/a?b=1&amp;c=2">docs</a>.`, "see docs (https://x.io/a?b=1&c=2)."},
		{`<a href="https://x.io">https://x.io</a>`, "https://x.io"},
		{"<pre>a  b\n  c</pre>after", "a  b\n  c\nafter"},
		{"<table><tr><td>a</td><td>b</td></tr><tr><td>c</td></tr></table>", "a | b\nc"},
		{"<style>p{color:red}</style><!-- note -->x", "x"},
		{"a < b and c", "a < b and c"},
		{"<hr>a<hr/>b", "a\nb"},
		{"<br>\n\n<!-- unclosed", "<!-- unclosed"},

		// Plain text with "<" that isn't a known tag stays as it is.
		{"Move the <script> tag to the footer, then deploy", "Move the <script> tag to the footer, then deploy"},
		{"Bob <bob@example.com> wrote", "Bob <bob@example.com> wrote"},
		{"see <https://x.io/a> now", "see <https://x.io/a> now"},
		{"use List<String> here", "use List<String> here"},
		{"if a<b and c>d then", "if a<b and c>d then"},
		{"Steps:\n1. x < 5\n2. done", "Steps:\n1. x < 5\n2. done"},
		{"a&nbsp;&nbsp;b", "a  b"},
		{"<p>a&nbsp;&nbsp;b</p>", "a b"},

		// The same inside real HTML.
		{"<p>Move the <script> tag</p>", "Move the <script> tag"},
		{"<p>Bob <bob@example.com> wrote</p>", "Bob <bob@example.com> wrote"},
		{"<p>use List<String> and a<b and c>d</p>", "use List<String> and a<b and c>d"},
		{"<p>x < 5</p><p>y</p>", "x < 5\ny"},
		{"<p>a</p><script>x()</script>b", "a\nb"},
		{"<p>a</p><SCRIPT>x()</SCRIPT>b", "a\nb"},
		{"<p>a</p><style>p{}", "a\n<style>p{}"},
		{"<script/>", "<script/>"},
		{`load <script src="a.js"/> first`, `load <script src="a.js"/> first`},
		{"<p>a</p><style/>b", "a\n<style/>b"},
		{"<p>a</p><script/>x</script >b", "a\nb"},
		{"<p>x</p><script>ȺȺȺȺȺȺȺȺȺȺȺȺ</script>y", "x\ny"},
		{"<p>x</p><script>a</scripts>b", "x\n<script>a</scripts>b"},

		// Quoted attributes may hold ">".
		{`<p title="x>y">text</p>`, "text"},
		{`<p title='x>y'>text</p>`, "text"},
		{`<a href="https://x.io/?a>b">link</a>`, "link (https://x.io/?a>b)"},
		{`<td nowrap>a</td>`, "a"},
		{`<p title="unclosed>text`, `<p title="unclosed>text`},

		// The link URL comes from the href attribute itself.
		{`<a title="old href='/old'" href="/new">docs</a>`, "docs (/new)"},
		{`<a href=/new>docs</a>`, "docs (/new)"},
		{`<A HREF="/new">docs</A>`, "docs (/new)"},
		{`<a data-href="/old">docs</a>`, "docs"},
		{`<a data-href="/old" href="/new">docs</a>`, "docs (/new)"},
		{`<a href="/first" href="/second">docs</a>`, "docs (/first)"},
		{`<a href = '/new?a=1&amp;b=2'>docs</a>`, "docs (/new?a=1&b=2)"},
	}
	for _, c := range cases {
		if got := htmlToText(c.in); got != c.want {
			t.Errorf("htmlToText(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
	}
}
