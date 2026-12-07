package tmpl

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

type seg struct {
	key   string
	idx   int
	isIdx bool
}

// Path is a compiled JSON path such as "$.data.items[0].id" (the "$." is optional).
type Path struct {
	raw  string
	segs []seg
}

func (p Path) String() string { return p.raw }

func ParsePath(raw string) (Path, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "$")
	p := Path{raw: raw}
	for s != "" {
		switch s[0] {
		case '.':
			s = s[1:]
		case '[':
			end := strings.IndexByte(s, ']')
			if end < 0 {
				return p, fmt.Errorf("json path %q: missing ]", raw)
			}
			inner := strings.Trim(s[1:end], `"'`)
			if n, err := strconv.Atoi(inner); err == nil {
				p.segs = append(p.segs, seg{idx: n, isIdx: true})
			} else {
				p.segs = append(p.segs, seg{key: inner})
			}
			s = s[end+1:]
		default:
			end := strings.IndexAny(s, ".[")
			if end < 0 {
				end = len(s)
			}
			p.segs = append(p.segs, seg{key: s[:end]})
			s = s[end:]
		}
	}
	if len(p.segs) == 0 {
		return p, fmt.Errorf("json path %q is empty", raw)
	}
	return p, nil
}

// Lookup walks a document decoded with json.Decoder.UseNumber and returns the
// value as a string (objects and arrays are re-encoded as JSON).
func (p Path) Lookup(doc any) (string, error) {
	cur := doc
	for _, s := range p.segs {
		switch v := cur.(type) {
		case map[string]any:
			if s.isIdx {
				return "", fmt.Errorf("%s: expected array, got object", p.raw)
			}
			next, ok := v[s.key]
			if !ok {
				return "", fmt.Errorf("%s: key %q not found", p.raw, s.key)
			}
			cur = next
		case []any:
			if !s.isIdx {
				return "", fmt.Errorf("%s: expected object, got array", p.raw)
			}
			i := s.idx
			if i < 0 {
				i += len(v)
			}
			if i < 0 || i >= len(v) {
				return "", fmt.Errorf("%s: index %d out of range (len %d)", p.raw, s.idx, len(v))
			}
			cur = v[i]
		default:
			return "", fmt.Errorf("%s: cannot descend into %T", p.raw, cur)
		}
	}
	switch v := cur.(type) {
	case string:
		return v, nil
	case json.Number:
		return v.String(), nil
	case bool:
		return strconv.FormatBool(v), nil
	case nil:
		return "null", nil
	default:
		b, err := json.Marshal(v)
		return string(b), err
	}
}
