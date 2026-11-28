// Package yamlite parses the subset of YAML that API specs use: block mappings and sequences,
// plain and quoted scalars, block scalars (| and >), flow collections ([a, b], {a: 1}) and
// comments. Anchors, aliases, tags and multiple documents are not supported. Standard library only.
package yamlite

import (
	"fmt"
	"strconv"
	"strings"
)

type line struct {
	indent int
	text   string // without indentation
	raw    string
	blank  bool // blank or comment-only
	no     int  // 1-based line number
}

type parser struct {
	lines []line
	i     int
}

// Parse returns map[string]any, []any, string, int, float64, bool or nil.
func Parse(data []byte) (any, error) {
	src := strings.ReplaceAll(strings.TrimPrefix(string(data), "\ufeff"), "\r\n", "\n")
	var ls []line
	for n, raw := range strings.Split(src, "\n") {
		t := strings.TrimLeft(raw, " ")
		ind := len(raw) - len(t)
		tt := strings.TrimSpace(t)
		blank := tt == "" || strings.HasPrefix(tt, "#") || tt == "---" || tt == "..."
		if strings.HasPrefix(tt, "%") { // directives
			blank = true
		}
		ls = append(ls, line{indent: ind, text: strings.TrimRight(t, " \t"), raw: raw, blank: blank, no: n + 1})
	}
	p := &parser{lines: ls}
	p.skip()
	if p.i >= len(p.lines) {
		return nil, nil
	}
	v, err := p.block(p.lines[p.i].indent)
	if err != nil {
		return nil, err
	}
	p.skip()
	if p.i < len(p.lines) {
		return nil, fmt.Errorf("line %d: unexpected content %q", p.lines[p.i].no, p.lines[p.i].text)
	}
	return v, nil
}

func (p *parser) skip() {
	for p.i < len(p.lines) && p.lines[p.i].blank {
		p.i++
	}
}

func isSeq(t string) bool { return t == "-" || strings.HasPrefix(t, "- ") }

func (p *parser) block(indent int) (any, error) {
	p.skip()
	if p.i >= len(p.lines) {
		return nil, nil
	}
	l := p.lines[p.i]
	if isSeq(l.text) {
		return p.sequence(l.indent)
	}
	if _, _, ok := splitKey(l.text); ok {
		return p.mapping(l.indent)
	}
	p.i++
	return scalarOrFlow(l.text, p, l.indent)
}

func (p *parser) mapping(indent int) (any, error) {
	m := map[string]any{}
	for {
		p.skip()
		if p.i >= len(p.lines) {
			return m, nil
		}
		l := p.lines[p.i]
		if l.indent < indent || (l.indent == indent && isSeq(l.text)) {
			return m, nil
		}
		if l.indent > indent {
			return nil, fmt.Errorf("line %d: bad indentation", l.no)
		}
		key, rest, ok := splitKey(l.text)
		if !ok {
			return nil, fmt.Errorf("line %d: expected 'key: value', got %q", l.no, l.text)
		}
		p.i++
		v, err := p.value(rest, indent)
		if err != nil {
			return nil, err
		}
		m[key] = v
	}
}

// value parses what follows "key:" or "- ".
func (p *parser) value(rest string, indent int) (any, error) {
	rest = stripAnchor(strings.TrimSpace(rest))
	switch {
	case rest == "" || strings.HasPrefix(rest, "#"):
		p.skip()
		if p.i >= len(p.lines) {
			return nil, nil
		}
		next := p.lines[p.i]
		if next.indent > indent || (next.indent == indent && isSeq(next.text)) {
			return p.block(next.indent)
		}
		return nil, nil
	case strings.HasPrefix(rest, "|") || strings.HasPrefix(rest, ">"):
		return p.blockScalar(rest, indent), nil
	case strings.HasPrefix(rest, "*"):
		return nil, fmt.Errorf("line %d: YAML aliases are not supported", p.lines[p.i-1].no)
	}
	return scalarOrFlow(rest, p, indent)
}

func (p *parser) sequence(indent int) (any, error) {
	var out []any
	for {
		p.skip()
		if p.i >= len(p.lines) {
			return out, nil
		}
		l := p.lines[p.i]
		if l.indent != indent || !isSeq(l.text) {
			if l.indent > indent {
				return nil, fmt.Errorf("line %d: bad indentation", l.no)
			}
			return out, nil
		}
		item := strings.TrimSpace(strings.TrimPrefix(l.text, "-"))
		offset := len(l.text) - len(strings.TrimLeft(strings.TrimPrefix(l.text, "-"), " ")) // "- " width
		if _, _, ok := splitKey(item); ok && !strings.HasPrefix(item, "{") && !strings.HasPrefix(item, "[") && !strings.HasPrefix(item, `"`) || (ok && strings.HasPrefix(item, `"`) && strings.Contains(item, `":`)) {
			// "- key: v" starts a mapping whose keys sit at indent+offset
			p.lines[p.i] = line{indent: indent + offset, text: item, raw: l.raw, no: l.no}
			v, err := p.mapping(indent + offset)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
			continue
		}
		if isSeq(item) {
			p.lines[p.i] = line{indent: indent + offset, text: item, raw: l.raw, no: l.no}
			v, err := p.sequence(indent + offset)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
			continue
		}
		p.i++
		v, err := p.value(item, indent)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
}

func (p *parser) blockScalar(header string, indent int) string {
	folded := strings.HasPrefix(header, ">")
	keep := strings.Contains(header, "+")
	strip := strings.Contains(header, "-")
	var body []string
	blockIndent := -1
	for p.i < len(p.lines) {
		l := p.lines[p.i]
		if strings.TrimSpace(l.raw) == "" {
			body = append(body, "")
			p.i++
			continue
		}
		if l.indent <= indent {
			break
		}
		if blockIndent < 0 {
			blockIndent = l.indent
		}
		if len(l.raw) >= blockIndent {
			body = append(body, l.raw[blockIndent:])
		} else {
			body = append(body, strings.TrimSpace(l.raw))
		}
		p.i++
	}
	// trailing blank lines belong to chomping, not content
	end := len(body)
	for end > 0 && body[end-1] == "" {
		end--
	}
	trailing := len(body) - end
	body = body[:end]
	var s string
	if folded {
		var b strings.Builder
		for k, ln := range body {
			if k > 0 {
				if ln == "" || body[k-1] == "" {
					b.WriteString("\n")
				} else {
					b.WriteString(" ")
				}
			}
			b.WriteString(ln)
		}
		s = b.String()
	} else {
		s = strings.Join(body, "\n")
	}
	switch {
	case strip:
	case keep:
		s += strings.Repeat("\n", trailing+1)
	default:
		if len(body) > 0 {
			s += "\n"
		}
	}
	return s
}

func stripAnchor(s string) string {
	if strings.HasPrefix(s, "&") {
		if i := strings.IndexByte(s, ' '); i > 0 {
			return strings.TrimSpace(s[i:])
		}
		return ""
	}
	if strings.HasPrefix(s, "!") { // tags like !!str
		if i := strings.IndexByte(s, ' '); i > 0 {
			return strings.TrimSpace(s[i:])
		}
	}
	return s
}

// splitKey splits "key: rest" at the first ": " (or trailing ":") outside quotes and brackets.
func splitKey(t string) (string, string, bool) {
	depth := 0
	var quote byte
	for i := 0; i < len(t); i++ {
		c := t[i]
		switch {
		case quote != 0:
			if c == '\\' && quote == '"' {
				i++
			} else if c == quote {
				if quote == '\'' && i+1 < len(t) && t[i+1] == '\'' {
					i++
				} else {
					quote = 0
				}
			}
		case (c == '"' || c == '\'') && (i == 0 || depth > 0):
			quote = c
		case c == '[' || c == '{':
			if i == 0 {
				return "", "", false // a flow collection, not a key
			}
			depth++
		case c == ']' || c == '}':
			depth--
		case c == '#' && i > 0 && t[i-1] == ' ':
			return "", "", false
		case c == ':' && depth == 0 && (i+1 == len(t) || t[i+1] == ' ' || t[i+1] == '\t'):
			key := strings.TrimSpace(t[:i])
			if key == "" {
				return "", "", false
			}
			return unquote(key), strings.TrimSpace(t[i+1:]), true
		}
	}
	return "", "", false
}

func unquote(s string) string {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		if u, err := strconv.Unquote(s); err == nil {
			return u
		}
		return s[1 : len(s)-1]
	}
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'")
	}
	return s
}

// scalarOrFlow parses a scalar or a flow collection, joining continuation lines of a flow
// collection that spans several lines.
func scalarOrFlow(t string, p *parser, indent int) (any, error) {
	if strings.HasPrefix(t, "[") || strings.HasPrefix(t, "{") {
		for !balanced(t) && p.i < len(p.lines) {
			t += " " + strings.TrimSpace(p.lines[p.i].text)
			p.i++
		}
		f := &flow{s: t}
		v, err := f.value()
		if err != nil {
			return nil, fmt.Errorf("flow value %q: %w", t, err)
		}
		return v, nil
	}
	if strings.HasPrefix(t, `"`) || strings.HasPrefix(t, "'") {
		end := closingQuote(t)
		if end < 0 { // multi-line quoted string
			for p.i < len(p.lines) && end < 0 {
				t += " " + strings.TrimSpace(p.lines[p.i].raw)
				p.i++
				end = closingQuote(t)
			}
			if end < 0 {
				return nil, fmt.Errorf("unterminated string %q", t)
			}
		}
		return unquote(t[:end+1]), nil
	}
	// plain scalar, possibly continued on more-indented lines
	s := stripComment(t)
	for p.i < len(p.lines) && !p.lines[p.i].blank && p.lines[p.i].indent > indent && !isSeq(p.lines[p.i].text) {
		if _, _, ok := splitKey(p.lines[p.i].text); ok {
			break
		}
		s += " " + stripComment(p.lines[p.i].text)
		p.i++
	}
	return typed(s), nil
}

func closingQuote(t string) int {
	q := t[0]
	for i := 1; i < len(t); i++ {
		if q == '"' && t[i] == '\\' {
			i++
			continue
		}
		if t[i] == q {
			if q == '\'' && i+1 < len(t) && t[i+1] == '\'' {
				i++
				continue
			}
			return i
		}
	}
	return -1
}

func stripComment(s string) string {
	if i := strings.Index(s, " #"); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

func balanced(s string) bool {
	depth := 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' && quote == '"' {
				i++
			} else if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'':
			quote = c
		case '[', '{':
			depth++
		case ']', '}':
			depth--
		}
	}
	return depth <= 0
}

func typed(s string) any {
	switch s {
	case "", "~", "null", "Null", "NULL":
		return nil
	case "true", "True", "TRUE":
		return true
	case "false", "False", "FALSE":
		return false
	}
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	if (s[0] >= '0' && s[0] <= '9') || ((s[0] == '-' || s[0] == '+' || s[0] == '.') && len(s) > 1) {
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return f
		}
	}
	return s
}

type flow struct {
	s string
	i int
}

func (f *flow) ws() {
	for f.i < len(f.s) && (f.s[f.i] == ' ' || f.s[f.i] == '\t') {
		f.i++
	}
}

func (f *flow) value() (any, error) {
	f.ws()
	if f.i >= len(f.s) {
		return nil, nil
	}
	switch f.s[f.i] {
	case '[':
		f.i++
		var out []any
		for {
			f.ws()
			if f.i < len(f.s) && f.s[f.i] == ']' {
				f.i++
				return out, nil
			}
			v, err := f.value()
			if err != nil {
				return nil, err
			}
			out = append(out, v)
			f.ws()
			if f.i < len(f.s) && f.s[f.i] == ',' {
				f.i++
				continue
			}
			if f.i < len(f.s) && f.s[f.i] == ']' {
				f.i++
				return out, nil
			}
			return nil, fmt.Errorf("expected , or ] at %d", f.i)
		}
	case '{':
		f.i++
		out := map[string]any{}
		for {
			f.ws()
			if f.i < len(f.s) && f.s[f.i] == '}' {
				f.i++
				return out, nil
			}
			k := f.scalar(true)
			f.ws()
			if f.i >= len(f.s) || f.s[f.i] != ':' {
				return nil, fmt.Errorf("expected : at %d", f.i)
			}
			f.i++
			v, err := f.value()
			if err != nil {
				return nil, err
			}
			out[fmt.Sprint(k)] = v
			f.ws()
			if f.i < len(f.s) && f.s[f.i] == ',' {
				f.i++
				continue
			}
			if f.i < len(f.s) && f.s[f.i] == '}' {
				f.i++
				return out, nil
			}
			return nil, fmt.Errorf("expected , or } at %d", f.i)
		}
	}
	return f.scalar(false), nil
}

func (f *flow) scalar(key bool) any {
	f.ws()
	if f.i < len(f.s) && (f.s[f.i] == '"' || f.s[f.i] == '\'') {
		end := closingQuote(f.s[f.i:])
		if end < 0 {
			v := f.s[f.i:]
			f.i = len(f.s)
			return v
		}
		v := unquote(f.s[f.i : f.i+end+1])
		f.i += end + 1
		return v
	}
	start := f.i
	for f.i < len(f.s) {
		c := f.s[f.i]
		if c == ',' || c == ']' || c == '}' || (key && c == ':') {
			break
		}
		if c == ':' && (f.i+1 == len(f.s) || f.s[f.i+1] == ' ') {
			break
		}
		f.i++
	}
	s := strings.TrimSpace(f.s[start:f.i])
	if key {
		return s
	}
	return typed(s)
}
