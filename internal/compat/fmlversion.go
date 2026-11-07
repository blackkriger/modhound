package compat

import (
	"math/big"
	"strconv"
	"strings"
	"unicode"
)

type versionItem interface {
	kind() int
	isNull() bool
	compare(other versionItem) int
}

type intItem struct{ v *big.Int }

func (intItem) kind() int      { return 0 }
func (i intItem) isNull() bool { return i.v.Sign() == 0 }
func (i intItem) compare(o versionItem) int {
	switch o := o.(type) {
	case nil:
		if i.v.Sign() == 0 {
			return 0
		}
		return 1
	case intItem:
		return i.v.Cmp(o.v)
	}
	return 1
}

var qualifiers = []string{"alpha", "beta", "milestone", "rc", "snapshot", "", "sp"}

var qualifierAliases = map[string]string{"ga": "", "final": "", "cr": "rc"}

func comparableQualifier(q string) string {
	for i, x := range qualifiers {
		if x == q {
			return strconv.Itoa(i)
		}
	}
	return strconv.Itoa(len(qualifiers)) + "-" + q
}

var releaseIndex = comparableQualifier("")

type stringItem struct{ v string }

func newStringItem(v string, followedByDigit bool) stringItem {
	if followedByDigit && len(v) == 1 {
		switch v {
		case "a":
			v = "alpha"
		case "b":
			v = "beta"
		case "m":
			v = "milestone"
		}
	}
	if alias, ok := qualifierAliases[v]; ok {
		v = alias
	}
	return stringItem{v}
}

func (stringItem) kind() int      { return 1 }
func (s stringItem) isNull() bool { return comparableQualifier(s.v) == releaseIndex }
func (s stringItem) compare(o versionItem) int {
	switch o := o.(type) {
	case nil:
		return strings.Compare(comparableQualifier(s.v), releaseIndex)
	case stringItem:
		return strings.Compare(comparableQualifier(s.v), comparableQualifier(o.v))
	}
	return -1
}

type listItem struct{ items []versionItem }

func (*listItem) kind() int      { return 2 }
func (l *listItem) isNull() bool { return len(l.items) == 0 }
func (l *listItem) normalize() {
	for len(l.items) > 0 && l.items[len(l.items)-1].isNull() {
		l.items = l.items[:len(l.items)-1]
	}
}
func (l *listItem) compare(o versionItem) int {
	switch o := o.(type) {
	case nil:
		if len(l.items) == 0 {
			return 0
		}
		return l.items[0].compare(nil)
	case intItem:
		return -1
	case stringItem:
		return 1
	case *listItem:
		for i := 0; i < len(l.items) || i < len(o.items); i++ {
			var left, right versionItem
			if i < len(l.items) {
				left = l.items[i]
			}
			if i < len(o.items) {
				right = o.items[i]
			}
			var r int
			if left == nil {
				r = -right.compare(nil)
			} else {
				r = left.compare(right)
			}
			if r != 0 {
				return r
			}
		}
		return 0
	}
	return 0
}

func parseItem(digit bool, s string) versionItem {
	if digit {
		v, ok := new(big.Int).SetString(s, 10)
		if !ok {
			v = new(big.Int)
		}
		return intItem{v}
	}
	return newStringItem(s, false)
}

func parseFMLVersion(version string) *listItem {
	root := &listItem{}
	list := root
	stack := []*listItem{root}
	version = strings.ToLower(version)
	digit := false
	start := 0
	runes := []rune(version)
	zero := intItem{new(big.Int)}
	for i, c := range runes {
		switch {
		case c == '.' || c == '-':
			if i == start {
				list.items = append(list.items, zero)
			} else {
				list.items = append(list.items, parseItem(digit, string(runes[start:i])))
			}
			start = i + 1
			if c == '-' && digit {
				list.normalize()
				if i+1 < len(runes) && unicode.IsDigit(runes[i+1]) {
					next := &listItem{}
					list.items = append(list.items, next)
					list = next
					stack = append(stack, list)
				}
			}
		case unicode.IsDigit(c):
			if !digit && i > start {
				list.items = append(list.items, newStringItem(string(runes[start:i]), true))
				start = i
			}
			digit = true
		default:
			if digit && i > start {
				list.items = append(list.items, parseItem(true, string(runes[start:i])))
				start = i
			}
			digit = false
		}
	}
	if len(runes) > start {
		list.items = append(list.items, parseItem(digit, string(runes[start:])))
	}
	for i := len(stack) - 1; i >= 0; i-- {
		stack[i].normalize()
	}
	return root
}

type restriction struct {
	lower, upper         *listItem
	lowerIncl, upperIncl bool
}

func (r restriction) contains(v *listItem) bool {
	if r.lower != nil {
		c := r.lower.compare(v)
		if c > 0 || c == 0 && !r.lowerIncl {
			return false
		}
	}
	if r.upper != nil {
		c := r.upper.compare(v)
		if c < 0 || c == 0 && !r.upperIncl {
			return false
		}
	}
	return true
}

func parseFMLRange(spec string) ([]restriction, bool) {
	var out []restriction
	process := strings.TrimSpace(spec)
	for strings.HasPrefix(process, "[") || strings.HasPrefix(process, "(") {
		i1, i2 := strings.Index(process, ")"), strings.Index(process, "]")
		end := i2
		if (i2 < 0 || i1 < i2) && i1 >= 0 {
			end = i1
		}
		if end < 0 {
			return nil, false
		}
		part := process[:end+1]
		r := restriction{lowerIncl: strings.HasPrefix(part, "["), upperIncl: strings.HasSuffix(part, "]")}
		inner := strings.TrimSpace(part[1 : len(part)-1])
		if lo, hi, ok := strings.Cut(inner, ","); ok {
			lo, hi = strings.TrimSpace(lo), strings.TrimSpace(hi)
			if lo != "" {
				r.lower = parseFMLVersion(lo)
			}
			if hi != "" {
				r.upper = parseFMLVersion(hi)
			}
		} else {
			if !r.lowerIncl || !r.upperIncl {
				return nil, false
			}
			r.lower = parseFMLVersion(inner)
			r.upper = r.lower
		}
		out = append(out, r)
		process = strings.TrimSpace(process[end+1:])
		process = strings.TrimSpace(strings.TrimPrefix(process, ","))
	}
	if process != "" {
		return nil, false
	}
	return out, len(out) > 0
}

func fmlRangeContains(spec, version string) (contains, ok bool) {
	rs, ok := parseFMLRange(spec)
	if !ok {
		return false, false
	}
	v := parseFMLVersion(version)
	for _, r := range rs {
		if r.contains(v) {
			return true, true
		}
	}
	return false, true
}
