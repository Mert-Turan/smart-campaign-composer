package content

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf8"
)

// delta is new text for one field.
type delta struct {
	Field string `json:"field"`
	Text  string `json:"text"`
}

// partial reads field text out of a flat JSON object that is still arriving. Its
// output is provisional: only the complete document is validated and kept.
type partial struct {
	buf  []byte
	sent map[string]string
}

var fieldNames = map[string]bool{"greeting": true, "neutral_greeting": true, "sms_body": true, "email_subject": true, "email_body": true}

// add rescans the document. It is at most maxOutput bytes, so this stays cheap.
func (p *partial) add(chunk []byte) (deltas []delta) {
	p.buf = append(p.buf, chunk...)
	rest, ok := bytes.CutPrefix(bytes.TrimLeft(p.buf, " \n\r\t"), []byte("{"))
	for ok {
		var key, value []byte
		if key, rest, ok = quoted(bytes.TrimLeft(rest, " \n\r\t,")); !ok {
			break
		}
		if value, rest, ok = quoted(bytes.TrimLeft(rest, " \n\r\t:")); value == nil {
			break
		}
		if !ok {
			value = completePrefix(value)
		}
		var text string
		if json.Unmarshal([]byte(`"`+string(value)+`"`), &text) != nil {
			break
		}
		if field := string(key); fieldNames[field] {
			if more, extends := strings.CutPrefix(text, p.sent[field]); extends && more != "" {
				deltas = append(deltas, delta{field, more})
				p.sent[field] = text
			}
		}
	}
	return deltas
}

// quoted splits a JSON string from what follows. An unfinished string returns ok
// false with the text so far, and anything else returns nil.
func quoted(b []byte) (text, rest []byte, ok bool) {
	if len(b) == 0 || b[0] != '"' {
		return nil, nil, false
	}
	for i := 1; i < len(b); i++ {
		switch b[i] {
		case '\\':
			i++
		case '"':
			return b[1:i], b[i+1:], true
		}
	}
	return b[1:], nil, false
}

// completePrefix drops an escape sequence, surrogate pair or UTF-8 character cut off at the end.
func completePrefix(b []byte) []byte {
	for i := 0; i < len(b); {
		size := 1
		switch {
		case b[i] == '\\' && i+1 < len(b) && b[i+1] == 'u':
			size = 6
			if i+size <= len(b) {
				if unit, err := strconv.ParseUint(string(b[i+2:i+6]), 16, 16); err == nil && unit >= 0xD800 && unit < 0xDC00 {
					size = 12 // the first half of a surrogate pair
				}
			}
		case b[i] == '\\':
			size = 2
		case b[i] >= utf8.RuneSelf:
			if !utf8.FullRune(b[i:]) {
				return b[:i]
			}
			_, size = utf8.DecodeRune(b[i:])
		}
		if i+size > len(b) {
			return b[:i]
		}
		i += size
	}
	return b
}
