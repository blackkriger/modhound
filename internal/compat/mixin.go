package compat

import (
	"slices"
	"strings"
)

type mixin struct {
	Name      string
	Targets   []string
	Selectors []selector
}

type selector struct {
	Annotation string
	Member     string
	Body       string
}

const mixinPackage = "Lorg/spongepowered/asm/mixin/"

func (m mixin) remap(mapping map[string]string) {
	if len(mapping) == 0 || len(m.Targets) != 1 {
		return
	}
	for i, s := range m.Selectors {
		name, desc, _ := strings.Cut(s.Member[1:], " ")
		selector := name + desc
		if s.Member[0] == refField {
			selector = name + ":" + desc
		}
		mapped := mapping[selector]
		if mapped == "" {
			mapped = mapping[name]
		}
		if mapped == "" {
			continue
		}
		mapped = strings.TrimPrefix(mapped, "L"+m.Targets[0]+";")
		if s.Member[0] == refMethod {
			if method, args, ok := strings.Cut(mapped, "("); ok {
				name, desc = method, "("+args
			} else {
				name = mapped
			}
		} else {
			name, _, _ = strings.Cut(mapped, ":")
		}
		m.Selectors[i].Member = member(s.Member[0], name, desc)
	}
}

func (c *class) mixinAnnotations(body []byte, utf func(int) string, pool []entry, kind byte, name, desc string) {
	r := reader{b: body}
	for count := r.u2(); count > 0 && !r.err; count-- {
		annotation := utf(r.u2())
		var methods []string
		optional := false
		for n := r.u2(); n > 0 && !r.err; n-- {
			k := utf(r.u2())
			switch {
			case annotation == mixinPackage+"Mixin;" && (k == "value" || k == "targets"):
				for _, s := range annotationNames(&r, utf) {
					if strings.HasPrefix(s, "L") && strings.HasSuffix(s, ";") {
						s = s[1 : len(s)-1]
					}
					c.Targets = append(c.Targets, strings.ReplaceAll(s, ".", "/"))
				}
			case strings.HasPrefix(annotation, mixinPackage+"injection/") && k == "method":
				methods = annotationNames(&r, utf)
			case k == "require" && r.pos < len(body) && body[r.pos] == 'I':
				r.skip(1)
				id := r.u2()
				optional = optional || id >= len(pool) || pool[id].tag != 3 || pool[id].a == 0
			default:
				if k == "aliases" || k == "prefix" {
					optional = true
				}
				elementValue(&r, utf, 0)
			}
		}
		if r.err || optional || kind == 0 {
			continue
		}
		switch annotation {
		case mixinPackage + "Shadow;", mixinPackage + "Overwrite;":
			label := strings.TrimSuffix(strings.TrimPrefix(annotation, mixinPackage), ";")
			c.Mixins = append(c.Mixins, selector{Annotation: label, Member: member(kind, strings.TrimPrefix(name, "shadow$"), desc)})
		default:
			if len(methods) != 1 {
				continue
			}
			m, d, ok := strings.Cut(methods[0], "(")
			if !ok || m == "" || strings.ContainsAny(m, ";*/.{") || !strings.Contains(d, ")") {
				continue
			}
			label := strings.TrimSuffix(strings.TrimPrefix(annotation, mixinPackage+"injection/"), ";")
			c.Mixins = append(c.Mixins, selector{Annotation: label, Member: member(refMethod, m, "("+d)})
		}
	}
}

func annotationNames(r *reader, utf func(int) string) []string {
	var names []string
	count := 1
	if r.pos < len(r.b) && r.b[r.pos] == '[' {
		r.skip(1)
		count = r.u2()
	}
	for ; count > 0 && !r.err; count-- {
		if r.pos < len(r.b) && (r.b[r.pos] == 's' || r.b[r.pos] == 'c') {
			r.skip(1)
			if s := utf(r.u2()); s != "" {
				names = append(names, s)
			}
		} else {
			elementValue(r, utf, 0)
		}
	}
	return names
}

func (p *pack) transformProblems(report reportLink) {
	asm := map[string]map[int]bool{}
	for i, j := range p.jars {
		for _, name := range j.Index.Transformed {
			if IsPlatform(name) || len(p.owners[name]) != 1 {
				continue
			}
			if asm[name] == nil {
				asm[name] = map[int]bool{}
			}
			if asm[name][i] {
				continue
			}
			for other := range asm[name] {
				report(i, other, KindTransform, "Both transformers reference "+dotted(name))
			}
			asm[name][i] = true
		}
	}
	for i, j := range p.jars {
		for _, m := range j.Index.Mixins {
			if !slices.ContainsFunc(m.Selectors, func(s selector) bool { return s.Annotation != "Shadow" }) {
				continue
			}
			for _, name := range m.Targets {
				for other := range asm[name] {
					if i != other {
						report(max(i, other), min(i, other), KindTransform, dotted(m.Name)+" and a transformer reference "+dotted(name))
					}
				}
			}
		}
	}
}

type mixinFinding struct {
	left, right, target string
	member, detail      string
	bothOverwrite       bool
	sameBody            bool
}

func (p *pack) mixinProblems(add func(Problem)) {
	groups := map[[2]int]*Problem{}
	report := func(i, j int, finding mixinFinding, detail string) {
		key := [2]int{i, j}
		group := groups[key]
		if group == nil {
			group = &Problem{Jar: p.jars[i].Name, Cause: p.jars[j].Name, Kind: KindMixin}
			groups[key] = group
		}
		group.Details = append(group.Details, detail)
		finding.detail = detail
		group.mixins = append(group.mixins, finding)
	}
	type overwrite struct {
		jar        int
		mixin      string
		annotation string
		body       string
	}
	writers := map[string][]overwrite{}
	for i, j := range p.jars {
		for _, m := range j.Index.Mixins {
			if len(m.Targets) != 1 {
				continue
			}
			target := m.Targets[0]
			platform := IsPlatform(target)
			if !platform && len(p.owners[target]) != 1 {
				continue
			}
			for _, s := range m.Selectors {
				key := s.Member
				if p.fixedLink(m.Name, target, key) {
					continue
				}
				desc := symbol(target, key)
				if !platform {
					o := p.owners[target][0]
					c := p.jars[o].Index.Classes[target]
					if !slices.Contains(c.Members, key) {
						if o != i && !p.transformed[target] && (s.Annotation != "Shadow" || p.lookup(target, key, o).state == missing) {
							report(i, o, mixinFinding{left: m.Name, target: target, member: shortMember(desc)}, dotted(m.Name)+" @"+s.Annotation+" targets missing "+desc)
						}
						continue
					}
				}
				if s.Annotation != "Shadow" {
					for _, w := range writers[desc] {
						if i == w.jar || s.Annotation != "Overwrite" && w.annotation != "Overwrite" {
							continue
						}
						finding := mixinFinding{left: m.Name, right: w.mixin, target: target, member: shortMember(desc), bothOverwrite: s.Annotation == w.annotation, sameBody: s.Body != "" && s.Body == w.body}
						if finding.bothOverwrite {
							report(i, w.jar, finding, dotted(m.Name)+" and "+dotted(w.mixin)+" both overwrite "+desc)
						} else {
							report(i, w.jar, finding, dotted(m.Name)+" @"+s.Annotation+" and "+dotted(w.mixin)+" @"+w.annotation+" target "+desc)
						}
					}
					writers[desc] = append(writers[desc], overwrite{i, m.Name, s.Annotation, s.Body})
				}
			}
		}
	}
	for _, group := range groups {
		add(*group)
	}
}
