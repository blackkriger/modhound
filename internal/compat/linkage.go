package compat

import (
	"path"
	"slices"
	"strings"
)

type reportLink func(from, to int, kind Kind, detail string)

type declaration struct {
	state outcome
	owner string
	flags uint16
}

func (p *pack) lookup(owner, key string, jar int) declaration {
	type step struct {
		name  string
		index int
	}
	queue := []step{{owner, jar}}
	var seen []string
	result := declaration{state: missing}
	for len(queue) > 0 {
		at := queue[0]
		queue = queue[1:]
		if at.name == "" || slices.Contains(seen, at.name) {
			continue
		}
		if at.name == "java/lang/Object" {
			if objectMethod(key) {
				return declaration{state: unknown}
			}
			continue
		}
		if at.index < 0 {
			if len(p.owners[at.name]) != 1 {
				result.state = unknown
				continue
			}
			at.index = p.owners[at.name][0]
		}
		c := p.jars[at.index].Index.Classes[at.name]
		if k := slices.Index(c.Members, key); k >= 0 {
			if k >= len(c.Flags) {
				return declaration{state: unknown}
			}
			return declaration{found, at.name, p.access(at.name, key, c.Flags[k])}
		}
		if strings.HasPrefix(key, "M<init> ") {
			continue
		}
		seen = append(seen, at.name)
		if len(seen) > 256 {
			return declaration{state: unknown}
		}
		if c.Super != "" && c.Super != "java/lang/Object" {
			queue = slices.Insert(queue, 0, step{c.Super, -1})
		}
		for _, iface := range c.Ifaces {
			queue = append(queue, step{iface, -1})
		}
	}
	return result
}

func objectMethod(key string) bool {
	switch key {
	case "Mequals (Ljava/lang/Object;)Z", "MhashCode ()I", "MtoString ()Ljava/lang/String;":
		return true
	}
	return false
}

func (p *pack) fixedLink(from, owner, key string) bool {
	if len(p.repairs[from]) == 0 {
		return false
	}
	name, _, _ := strings.Cut(key[1:], " ")
	return p.repairs[from][owner+"."+name] || p.repairs[from][owner+"."+key[1:]]
}

func symbol(owner, key string) string {
	name, desc, _ := strings.Cut(key[1:], " ")
	return dotted(owner) + "." + name + signature(desc)
}

func signature(desc string) string {
	raw := " " + desc
	read := func() string {
		arrays := len(desc) - len(strings.TrimLeft(desc, "["))
		if arrays > 255 || arrays >= len(desc) {
			return ""
		}
		kind := desc[arrays]
		desc = desc[arrays+1:]
		var name string
		if kind == 'L' {
			var ok bool
			name, desc, ok = strings.Cut(desc, ";")
			if !ok || name == "" {
				return ""
			}
			name = strings.TrimPrefix(dotted(name), "java.lang.")
		} else {
			idx := strings.IndexByte("VZBCSIJFD", kind)
			if idx < 0 {
				return ""
			}
			name = [...]string{"void", "boolean", "byte", "char", "short", "int", "long", "float", "double"}[idx]
		}
		return name + strings.Repeat("[]", arrays)
	}
	var result string
	if strings.HasPrefix(desc, "(") {
		desc = desc[1:]
		var args []string
		for !strings.HasPrefix(desc, ")") {
			arg := read()
			if arg == "" {
				return raw
			}
			args = append(args, arg)
		}
		result = "(" + strings.Join(args, ", ") + ")"
		desc = desc[1:]
	}
	t := read()
	if t == "" || desc != "" {
		return raw
	}
	return result + " (" + t + ")"
}

func (p *pack) linkageProblems(add func(Problem)) {
	type group struct {
		from, to int
		kind     Kind
	}
	groups := map[group][]string{}
	report := func(from, to int, kind Kind, detail string) {
		g := group{from, to, kind}
		groups[g] = append(groups[g], detail)
	}
	contracts := map[string]map[string]bool{}
	for i, j := range p.jars {
		if len(j.Index.Unreadable) > 0 {
			add(Problem{Jar: j.Name, Kind: KindUnreadable, Details: slices.Clone(j.Index.Unreadable)})
		}
		for from, c := range j.Index.Classes {
			if IsPlatform(from) || len(p.owners[from]) > 1 {
				continue
			}
			p.inheritance(i, from, c, report)
			p.finalMethods(i, from, c, report)
			for _, use := range c.Calls {
				owners := p.owners[use.Owner]
				if len(owners) == 0 || p.fixedLink(from, use.Owner, use.Member) {
					continue
				}
				if len(owners) > 1 {
					p.shadowed(from, use, owners, report)
					continue
				}
				o := owners[0]
				target := p.jars[o].Index.Classes[use.Owner]
				if (use.Op == 182 || use.Op == 185) && use.Guards&guardAbstract == 0 {
					if target.Access&accAbstract != 0 && !objectMethod(use.Member) {
						if contracts[use.Owner] == nil {
							contracts[use.Owner] = map[string]bool{}
						}
						contracts[use.Owner][use.Member] = contracts[use.Owner][use.Member] || i == o
					}
				}
				if i == o {
					continue
				}
				d := p.lookup(use.Owner, use.Member, o)
				reason := ""
				switch {
				case use.Op == 185 && target.Access&accInterface == 0:
					reason = "IncompatibleClassChangeError, expected an interface"
				case use.Op == 182 && target.Access&accInterface != 0:
					reason = "IncompatibleClassChangeError, expected a class"
				case use.Guards&guardAccess == 0 && !p.accessible(from, use.Owner, p.access(use.Owner, "", target.Access)):
					reason = "IllegalAccessError, class is inaccessible"
				case d.state != found:
					continue
				case use.static() && d.flags&accStatic == 0:
					reason = "IncompatibleClassChangeError, expected a static member"
				case !use.static() && d.flags&accStatic != 0:
					reason = "IncompatibleClassChangeError, expected an instance member"
				case use.Guards&guardAccess == 0 && !p.accessible(from, d.owner, d.flags):
					reason = "IllegalAccessError, " + visibility(d.flags) + " member"
				case use.Guards&guardAccess == 0 && (use.Op == 179 || use.Op == 181) && d.flags&accFinal != 0 && from != d.owner:
					reason = "IllegalAccessError, write to a final field"
				default:
					continue
				}
				source := dotted(from)
				if use.Caller > 0 && int(use.Caller) <= len(c.Members) {
					n, _, _ := strings.Cut(c.Members[use.Caller-1][1:], " ")
					source += "." + n + "()"
				}
				p.reportCall(i, o, from, use.Owner, KindLinkage, source+" uses "+symbol(use.Owner, use.Member)+" ("+reason+")", report)
			}
		}
	}
	p.abstractProblems(contracts, report)
	p.mixinProblems(add)
	p.transformProblems(report)
	for k, details := range groups {
		add(Problem{Jar: p.jars[k.from].Name, Kind: k.kind, Cause: p.jars[k.to].Name, Details: details})
	}
}

func (p *pack) reportCall(i, o int, from, owner string, kind Kind, detail string, report reportLink) {
	if p.transformed[from] || p.transformed[owner] {
		kind = KindRuntime
	}
	report(i, o, kind, detail)
}

func (p *pack) inheritance(i int, from string, c *Class, report reportLink) {
	check := func(name string, iface bool) {
		if len(p.owners[name]) != 1 || IsPlatform(name) {
			return
		}
		o := p.owners[name][0]
		if o == i {
			return
		}
		parent := p.jars[o].Index.Classes[name]
		flags := p.access(name, "", parent.Access)
		var reason string
		switch {
		case iface && flags&accInterface == 0:
			reason = " expects an interface at "
		case !iface && flags&accInterface != 0:
			reason = " expects a class at "
		case !iface && flags&accFinal != 0:
			reason = " extends final class "
		case !p.accessible(from, name, flags):
			reason = " inherits from inaccessible type "
		default:
			return
		}
		p.reportCall(i, o, from, name, KindLinkage, dotted(from)+reason+dotted(name), report)
	}
	check(c.Super, false)
	for _, n := range c.Ifaces {
		check(n, true)
	}
}

func (p *pack) finalMethods(i int, from string, c *Class, report reportLink) {
	var seen []string
	for name := c.Super; len(p.owners[name]) == 1 && !IsPlatform(name); {
		if len(seen) >= 256 || slices.Contains(seen, name) {
			return
		}
		seen = append(seen, name)
		o := p.owners[name][0]
		parent := p.jars[o].Index.Classes[name]
		if i != o {
			for k, key := range parent.Members {
				if key[0] != refMethod || k >= len(parent.Flags) || parent.Flags[k]&accFinal == 0 {
					continue
				}
				flags := p.access(name, key, parent.Flags[k])
				if flags&accFinal == 0 || flags&(accStatic|accPrivate) != 0 || !p.accessible(from, name, flags) {
					continue
				}
				at := slices.Index(c.Members, key)
				if at < 0 || at >= len(c.Flags) || c.Flags[at]&(accStatic|accPrivate) != 0 || p.fixedLink(from, name, key) {
					continue
				}
				p.reportCall(i, o, from, name, KindLinkage, dotted(from)+" overrides final method "+symbol(name, key), report)
			}
		}
		name = parent.Super
	}
}

func (p *pack) shadowed(from string, use call, owners []int, report reportLink) {
	if objectMethod(use.Member) || use.Guards&guardMissing != 0 {
		return
	}
	counts := p.pkgs[path.Dir(use.Owner)]
	good := -1
	var bad []int
	for _, o := range owners {
		d := p.lookup(use.Owner, use.Member, o)
		if d.state == unknown {
			continue
		}
		target := p.jars[o].Index.Classes[use.Owner]
		visible := use.Guards&guardAccess != 0 || p.accessible(from, use.Owner, p.access(use.Owner, "", target.Access)) && p.accessible(from, d.owner, d.flags)
		shape := (use.Op != 185 || target.Access&accInterface != 0) && (use.Op != 182 || target.Access&accInterface == 0)
		if d.state == found && visible && shape && (d.flags&accStatic != 0) == use.static() {
			if good < 0 || counts[o] > counts[good] {
				good = o
			}
		} else {
			bad = append(bad, o)
		}
	}
	if good < 0 {
		return
	}
	for _, o := range bad {
		report(good, o, KindShadow, dotted(from)+" uses "+symbol(use.Owner, use.Member))
	}
}

func (p *pack) abstractProblems(contracts map[string]map[string]bool, report reportLink) {
	for i, j := range p.jars {
		for from, c := range j.Index.Classes {
			if c.Access&(accAbstract|accInterface) != 0 || IsPlatform(from) || len(p.owners[from]) != 1 {
				continue
			}
			if len(c.Ifaces) == 0 && len(p.owners[c.Super]) == 0 {
				continue
			}
			var parents []string
			incomplete := false
			var visit func(*Class)
			visit = func(at *Class) {
				walk := func(name string, iface bool) {
					if name == "" || name == "java/lang/Object" || slices.Contains(parents, name) {
						return
					}
					if len(p.owners[name]) != 1 || len(parents) >= 256 {
						if !iface {
							incomplete = true
						}
						return
					}
					parents = append(parents, name)
					visit(p.jars[p.owners[name][0]].Index.Classes[name])
				}
				walk(at.Super, false)
				for _, name := range at.Ifaces {
					walk(name, true)
				}
			}
			visit(c)
			for _, owner := range parents {
				o := p.owners[owner][0]
				if o == i {
					continue
				}
				for key, direct := range contracts[owner] {
					if !direct && slices.Contains(p.jars[o].Index.Guarded, call{Owner: owner, Member: key}) {
						continue
					}
					if p.fixedLink(from, owner, key) {
						continue
					}
					d := p.lookup(owner, key, o)
					if d.state != found || d.flags&accAbstract == 0 {
						continue
					}
					implements := func(name string) bool {
						base := p.jars[p.owners[name][0]].Index.Classes[name]
						k := slices.Index(base.Members, key)
						if k < 0 || k >= len(base.Flags) {
							return false
						}
						flags := p.access(name, key, base.Flags[k])
						return flags&(accStatic|accAbstract|accPrivate) == 0 && (d.flags&accPublic == 0 || flags&accPublic != 0)
					}
					if incomplete || implements(from) || slices.ContainsFunc(parents, implements) {
						continue
					}
					p.reportCall(i, o, from, owner, KindAbstract, dotted(from)+" does not implement "+symbol(owner, key), report)
				}
			}
		}
	}
}
