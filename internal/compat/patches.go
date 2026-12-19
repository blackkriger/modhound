package compat

import (
	"archive/zip"
	"fmt"
	"slices"
	"strings"
)

type evidence struct {
	refs    map[string]bool
	parents map[string]bool
}

func (p *pack) evidence(name string, c *Class, full *class) evidence {
	e := evidence{map[string]bool{}, map[string]bool{}}
	for _, use := range c.Calls {
		e.refs[use.Owner+"."+use.Member[1:]] = true
		e.refs[use.Owner] = true
	}
	if full != nil {
		for _, r := range full.Refs {
			e.refs[r.Owner+"."+r.Name+" "+r.Desc] = true
		}
		for _, owner := range full.Classes {
			e.refs[owner] = true
		}
	}
	for _, key := range c.Members {
		e.refs[name+"."+key[1:]] = true
	}
	for _, owner := range append(slices.Clone(c.Ifaces), c.Super) {
		if owner != "" {
			e.parents[owner] = true
		}
	}
	for _, m := range p.jars[p.owners[name][0]].Index.Mixins {
		if m.Name != name {
			continue
		}
		for _, owner := range m.Targets {
			for _, s := range m.Selectors {
				e.refs[owner+"."+s.Member[1:]] = true
			}
		}
	}
	return e
}

func (p *pack) matches(e evidence, key string) bool {
	if e.refs[key] {
		return true
	}
	owner, tail, memberRef := strings.Cut(key, ".")
	if !memberRef {
		return e.parents[key]
	}
	if !strings.Contains(tail, " ") {
		for ref := range e.refs {
			if strings.HasPrefix(ref, key+" ") {
				return true
			}
		}
	}
	if !e.parents[owner] || len(p.owners[owner]) != 1 {
		return false
	}
	target := p.jars[p.owners[owner][0]].Index.Classes[owner]
	for _, m := range target.Members {
		if m[1:] == tail || strings.HasPrefix(m[1:], tail+" ") {
			return true
		}
	}
	return false
}

func patchClasses(j Jar, wanted map[string]bool) map[string]*class {
	if j.Path == "" {
		return nil
	}
	z, err := zip.OpenReader(j.Path)
	if err != nil {
		return nil
	}
	defer z.Close()
	out := map[string]*class{}
	for _, f := range z.File {
		if !strings.HasSuffix(f.Name, ".class") || !wanted[strings.TrimSuffix(f.Name, ".class")] {
			continue
		}
		b, err := read(f)
		if err != nil {
			continue
		}
		if c, err := parseClass(b); err == nil && wanted[c.Name] {
			out[c.Name] = c
		}
	}
	return out
}

func (p *pack) preparePatches(add func(Problem)) {
	wanted := map[int]map[string]bool{}
	for _, j := range p.jars {
		for _, fix := range j.Index.Fixes {
			for _, n := range fix.Classes {
				if len(p.owners[n]) != 1 {
					continue
				}
				i := p.owners[n][0]
				if wanted[i] == nil {
					wanted[i] = map[string]bool{}
				}
				wanted[i][n] = true
			}
		}
	}
	sources := map[string]evidence{}
	for i, names := range wanted {
		j := p.jars[i]
		classes := patchClasses(j, names)
		for n := range names {
			sources[n] = p.evidence(n, j.Index.Classes[n], classes[n])
		}
	}
	for _, j := range p.jars {
		var issues []string
		if j.Index.InvalidFixes {
			issues = append(issues, "Cannot read "+fixesFile)
		}
		for idx, f := range j.Index.Fixes {
			if len(f.Classes) == 0 || len(f.Deps)+len(f.Refs) == 0 {
				issues = append(issues, fmt.Sprintf("Rule %d has no target or no references", idx+1))
				continue
			}
			matched := map[string]bool{}
			var active []string
			var unmatched []string
			for _, name := range f.Classes {
				e, ok := sources[name]
				if !ok {
					reason := "Target class is absent"
					if len(p.owners[name]) > 1 {
						reason = "Several archives provide the target class"
					}
					issues = append(issues, reason+" ("+dotted(name)+")")
					continue
				}
				active = append(active, name)
				hasMatch := false
				owner := p.jars[p.owners[name][0]]
				for _, dep := range f.Deps {
					if dep != "" && slices.Contains(requirementSpecs(owner), dep) {
						hasMatch = true
						matched[dep] = true
						p.fixes = append(p.fixes, Fix{Classes: []string{name}, Deps: []string{dep}})
					}
				}
				for _, ref := range f.Refs {
					if ref == "" || !p.matches(e, ref) {
						continue
					}
					matched[ref] = true
					hasMatch = true
					if p.repairs[name] == nil {
						p.repairs[name] = map[string]bool{}
					}
					p.repairs[name][ref] = true
				}
				if !hasMatch {
					unmatched = append(unmatched, dotted(name))
				}
			}
			if len(active) == 0 {
				continue
			}
			if len(unmatched) > 0 && len(unmatched) < len(active) {
				issues = append(issues, fmt.Sprintf("Rule %d has no matching references in %s", idx+1, strings.Join(unmatched, ", ")))
			}
			for _, ref := range append(slices.Clone(f.Refs), f.Deps...) {
				if !matched[ref] {
					issues = append(issues, "No matching reference or declaration in "+strings.Join(active, ", ")+" for "+ref)
				}
			}
		}
		if add != nil && len(issues) > 0 {
			add(Problem{Jar: j.Name, Kind: KindPatch, Details: issues})
		}
	}
}
