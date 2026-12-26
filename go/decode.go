package edbe

// The engine's JSON text as Go values. A nested object or array of a row, and the rows of
// RunMany and of a job, reach Go as JSON the engine wrote; this reads it into the values
// encoding/json makes (map[string]any, []any, string, bool, nil), with a number as the rest of
// the package gives one: a whole number is an int64, a uint64 past its range, any other a
// float64. A json.Decoder made for each value, with a second pass over what it returned to
// turn its json.Number values into those, was 36% of reading 1,000 rows with a nested
// document, and the collector's work for what it left behind 12% more.

import (
	"strconv"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"
)

// maxJSONDepth is how deep values may nest, as in encoding/json (the engine stores 128).
const maxJSONDepth = 10000

// decoder reads one text at a time; a statement keeps one for the values of its rows.
type decoder struct {
	text []byte
	i    int    // the next byte to read
	buf  []byte // a string with an escape is put together here,
	list []any  // and the elements of an array kept here until its end says how many there are
}

// decodeValue is the Go value of JSON text: one value and nothing after it.
func decodeValue(text []byte) (any, error) {
	var d decoder
	return d.decode(text)
}

func (d *decoder) decode(text []byte) (any, error) {
	d.text, d.i = text, 0
	v, ok := d.value(0)
	if ok {
		d.space()
		ok = d.i == len(text)
	}
	d.text = nil // (the engine's memory)
	if !ok || cap(d.list) > 1024 || cap(d.buf) > 4096 {
		d.list, d.buf = nil, nil // (what a failure left there, or the room one large value took)
	}
	if !ok {
		return nil, errorOf(StatusInternal, "a value is not JSON: at byte "+strconv.Itoa(d.i))
	}
	return v, nil
}

func (d *decoder) space() {
	for d.i < len(d.text) {
		switch d.text[d.i] {
		case ' ', '\t', '\n', '\r':
			d.i++
		default:
			return
		}
	}
}

// next skips white space and takes the byte c, when it is the next one.
func (d *decoder) next(c byte) bool {
	d.space()
	if d.i < len(d.text) && d.text[d.i] == c {
		d.i++
		return true
	}
	return false
}

func (d *decoder) word(w string, v any) (any, bool) {
	if len(d.text)-d.i < len(w) || string(d.text[d.i:d.i+len(w)]) != w {
		return nil, false
	}
	d.i += len(w)
	return v, true
}

func (d *decoder) value(depth int) (any, bool) {
	d.space()
	if d.i >= len(d.text) || depth > maxJSONDepth {
		return nil, false
	}
	switch d.text[d.i] {
	case '{':
		d.i++
		m := map[string]any{}
		if d.next('}') {
			return m, true
		}
		for {
			if d.space(); d.i >= len(d.text) || d.text[d.i] != '"' {
				return nil, false
			}
			name, ok := d.str()
			if !ok || !d.next(':') {
				return nil, false
			}
			v, ok := d.value(depth + 1)
			if !ok {
				return nil, false
			}
			m[name] = v
			if d.next('}') {
				return m, true
			}
			if !d.next(',') {
				return nil, false
			}
		}
	case '[':
		d.i++
		first := len(d.list)
		for !d.next(']') {
			if len(d.list) > first && !d.next(',') {
				return nil, false
			}
			v, ok := d.value(depth + 1)
			if !ok {
				return nil, false
			}
			d.list = append(d.list, v)
		}
		// one allocation of the array's size: grown as it was read, an array of two cost two
		a := make([]any, len(d.list)-first)
		copy(a, d.list[first:])
		clear(d.list[first:])
		d.list = d.list[:first]
		return a, true
	case '"':
		return d.str()
	case 't':
		return d.word("true", true)
	case 'f':
		return d.word("false", false)
	case 'n':
		return d.word("null", nil)
	}
	return d.number()
}

// number reads a number as JSON writes one. Without a fraction or an exponent it is an int64,
// or a uint64 past that; any other number, and a whole one past both, is a float64.
func (d *decoder) number() (any, bool) {
	t, i := d.text, d.i
	digits := func() bool {
		from := i
		for i < len(t) && t[i] >= '0' && t[i] <= '9' {
			i++
		}
		return i > from
	}
	neg := t[i] == '-'
	if neg {
		i++
	}
	from := i
	if i < len(t) && t[i] == '0' {
		i++
	} else if !digits() {
		return nil, false
	}
	whole := true
	if i < len(t) && t[i] == '.' {
		i++
		if whole = false; !digits() {
			return nil, false
		}
	}
	if i < len(t) && (t[i] == 'e' || t[i] == 'E') {
		i++
		if i < len(t) && (t[i] == '+' || t[i] == '-') {
			i++
		}
		if whole = false; !digits() {
			return nil, false
		}
	}
	s := unsafe.String(&t[d.i], i-d.i)
	d.i = i
	if whole {
		if i-from <= 18 { // (an int64 holds every number of 18 digits)
			var n int64
			for _, c := range t[from:i] {
				n = n*10 + int64(c-'0')
			}
			if neg {
				n = -n
			}
			return n, true
		}
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n, true
		}
		if u, err := strconv.ParseUint(s, 10, 64); err == nil {
			return u, true
		}
	}
	f, _ := strconv.ParseFloat(s, 64)
	return f, true
}

// str reads the string that starts at the next byte, a quote.
func (d *decoder) str() (string, bool) {
	t := d.text
	from := d.i + 1
	var high byte
	for i := from; i < len(t); i++ {
		c := t[i]
		if c == '"' {
			// the text as it stands: no escape in it (few strings have one), and UTF-8
			if high < utf8.RuneSelf || utf8.Valid(t[from:i]) {
				d.i = i + 1
				return string(t[from:i]), true
			}
			break
		}
		if c == '\\' || c < ' ' {
			break
		}
		high |= c
	}
	return d.escaped(from)
}

// escaped reads a string with escapes in it from its first character, as encoding/json does:
// half a surrogate pair and bytes that are not UTF-8 become U+FFFD.
func (d *decoder) escaped(from int) (string, bool) {
	t, b := d.text, d.buf[:0]
	hex4 := func(at int) rune {
		if at+4 > len(t) {
			return -1
		}
		var r rune
		for _, c := range t[at : at+4] {
			switch {
			case c >= '0' && c <= '9':
				c -= '0'
			case c >= 'a' && c <= 'f':
				c -= 'a' - 10
			case c >= 'A' && c <= 'F':
				c -= 'A' - 10
			default:
				return -1
			}
			r = r<<4 | rune(c)
		}
		return r
	}
	for i := from; i < len(t); {
		c := t[i]
		switch {
		case c == '"':
			d.i, d.buf = i+1, b
			return string(b), true
		case c == '\\':
			if i++; i >= len(t) {
				return "", false
			}
			switch t[i] {
			case '"', '\\', '/':
				b = append(b, t[i])
			case 'b':
				b = append(b, '\b')
			case 'f':
				b = append(b, '\f')
			case 'n':
				b = append(b, '\n')
			case 'r':
				b = append(b, '\r')
			case 't':
				b = append(b, '\t')
			case 'u':
				r := hex4(i + 1)
				if r < 0 {
					return "", false
				}
				i += 4
				if utf16.IsSurrogate(r) {
					low := rune(-1)
					if i+2 < len(t) && t[i+1] == '\\' && t[i+2] == 'u' {
						low = hex4(i + 3)
					}
					if r = utf16.DecodeRune(r, low); r != unicode.ReplacementChar {
						i += 6
					}
				}
				b = utf8.AppendRune(b, r)
			default:
				return "", false
			}
			i++
		case c < ' ':
			return "", false
		case c < utf8.RuneSelf:
			b = append(b, c)
			i++
		default:
			r, size := utf8.DecodeRune(t[i:])
			b = utf8.AppendRune(b, r)
			i += size
		}
	}
	return "", false
}
