package compat

import (
	"archive/zip"
	"path"
	"strings"
)

const (
	accPublic    = 0x0001
	accPrivate   = 0x0002
	accProtected = 0x0004
	accStatic    = 0x0008
	accFinal     = 0x0010
	accInterface = 0x0200
	accAbstract  = 0x0400
)

type accessRule struct {
	Class, Member string
	Visibility    uint16
	RemoveFinal   bool
}

func readAccessRules(files []*zip.File) []accessRule {
	names := map[string]bool{}
	for _, f := range files {
		if !strings.EqualFold(f.Name, "META-INF/MANIFEST.MF") {
			continue
		}
		data, err := read(f)
		if err != nil {
			continue
		}
		manifest := strings.ReplaceAll(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n ", "")
		for line := range strings.SplitSeq(manifest, "\n") {
			if line == "" {
				break
			}
			key, value, _ := strings.Cut(line, ":")
			if strings.EqualFold(key, "FMLAT") {
				for _, name := range strings.Fields(value) {
					names["META-INF/"+name] = true
				}
			}
		}
		break
	}
	var out []accessRule
	for _, f := range files {
		if !names[f.Name] {
			continue
		}
		data, err := read(f)
		if err != nil {
			continue
		}
		for line := range strings.SplitSeq(string(data), "\n") {
			line, _, _ = strings.Cut(line, "#")
			fields := strings.Fields(line)
			if len(fields) < 2 || len(fields) > 3 {
				continue
			}
			r := accessRule{Class: strings.ReplaceAll(fields[1], ".", "/"), RemoveFinal: strings.HasSuffix(fields[0], "-f")}
			switch strings.TrimSuffix(strings.TrimSuffix(fields[0], "-f"), "+f") {
			case "public":
				r.Visibility = accPublic
			case "protected":
				r.Visibility = accProtected
			case "default":
			case "private":
				r.Visibility = accPrivate
			default:
				continue
			}
			if len(fields) == 3 {
				r.Member = fields[2]
			}
			out = append(out, r)
		}
	}
	return out
}

func (p *pack) access(owner, key string, flags uint16) uint16 {
	rules := p.rules[owner]
	if len(rules) == 0 {
		return flags
	}
	name, wildcard := "", ""
	if key != "" {
		n, d, _ := strings.Cut(key[1:], " ")
		name, wildcard = n, "*"
		if key[0] == refMethod {
			name, wildcard = n+d, "*()"
		}
	}
	for _, r := range rules {
		if r.Member != name && r.Member != wildcard {
			continue
		}
		if r.RemoveFinal {
			flags &^= accFinal
		}
		if r.Visibility == accPublic || flags&accPublic == 0 && (r.Visibility == accProtected || flags&accPrivate != 0) {
			flags = flags&^(accPublic|accPrivate|accProtected) | r.Visibility
		}
	}
	return flags
}

func visibility(flags uint16) string {
	switch {
	case flags&accPrivate != 0:
		return "private"
	case flags&accProtected != 0:
		return "protected"
	default:
		return "package-private"
	}
}

func (p *pack) accessible(from, owner string, flags uint16) bool {
	if flags&accPublic != 0 || from == owner {
		return true
	}
	if flags&accPrivate != 0 {
		a, _, _ := strings.Cut(from, "$")
		b, _, _ := strings.Cut(owner, "$")
		return a == b
	}
	if path.Dir(from) == path.Dir(owner) {
		return true
	}
	if flags&accProtected == 0 {
		return false
	}
	seen := map[string]bool{}
	for from != "" && !seen[from] {
		if from == owner {
			return true
		}
		seen[from] = true
		if from == "java/lang/Object" {
			return false
		}
		if len(p.owners[from]) != 1 {
			return true
		}
		from = p.jars[p.owners[from][0]].Index.Classes[from].Super
	}
	return false
}
