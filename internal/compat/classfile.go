package compat

import (
	"encoding/binary"
	"errors"
	"strings"
)

const (
	refField  = 'F'
	refMethod = 'M'
)

type ref struct {
	Kind  byte
	Owner string
	Name  string
	Desc  string
}

type class struct {
	Class
	Name                   string
	Major                  int
	ClientOnly, ServerOnly bool
	ClientCalls            []string
	Targets                []string
	Mixins                 []selector
	Transforms             []string
	Guarded                []call
	Classes                []string
	Refs                   []ref
	ModIDs                 []string
	Mod                    string
	GameRange              string
	Deps                   []string
	Versions               map[string]string
}

var errBadClass = errors.New("not a class file")

type reader struct {
	b   []byte
	pos int
	err bool
}

func (r *reader) u1() int {
	if r.pos+1 > len(r.b) {
		r.err = true
		return 0
	}
	v := int(r.b[r.pos])
	r.pos++
	return v
}

func (r *reader) u2() int {
	if r.pos+2 > len(r.b) {
		r.err = true
		return 0
	}
	v := int(binary.BigEndian.Uint16(r.b[r.pos:]))
	r.pos += 2
	return v
}

func (r *reader) u4() int {
	if r.pos+4 > len(r.b) {
		r.err = true
		return 0
	}
	v := int(binary.BigEndian.Uint32(r.b[r.pos:]))
	r.pos += 4
	return v
}

func (r *reader) skip(n int) {
	if n < 0 || n > len(r.b)-r.pos {
		r.err = true
		return
	}
	r.pos += n
}

type entry struct {
	tag    int
	a, b   int
	utf    string
	op     byte
	guards byte
	caller uint32
}

func parseClass(data []byte) (*class, error) {
	r := &reader{b: data}
	if r.u4() != 0xCAFEBABE {
		return nil, errBadClass
	}
	r.skip(2)
	major := r.u2()
	n := r.u2()
	pool := make([]entry, n)
	for i := 1; i < n && !r.err; i++ {
		tag := r.u1()
		e := entry{tag: tag}
		switch tag {
		case 1:
			l := r.u2()
			if r.pos+l <= len(r.b) {
				e.utf = string(r.b[r.pos : r.pos+l])
			}
			r.skip(l)
		case 3, 4:
			e.a = r.u4()
		case 5, 6:
			r.skip(8)
			pool[i] = e
			i++
			continue
		case 7, 8, 16, 19, 20:
			e.a = r.u2()
		case 9, 10, 11, 12, 17, 18:
			e.a, e.b = r.u2(), r.u2()
		case 15:
			e.a, e.b = r.u1(), r.u2()
		default:
			return nil, errBadClass
		}
		pool[i] = e
	}
	if r.err {
		return nil, errBadClass
	}
	utf := func(i int) string {
		if i <= 0 || i >= len(pool) {
			return ""
		}
		return pool[i].utf
	}
	className := func(i int) string {
		if i <= 0 || i >= len(pool) || pool[i].tag != 7 {
			return ""
		}
		return utf(pool[i].a)
	}
	c := &class{}
	c.Major = major
	c.Access = uint16(r.u2())
	c.Name = className(r.u2())
	c.Super = className(r.u2())
	for k := r.u2(); k > 0 && !r.err; k-- {
		c.Ifaces = append(c.Ifaces, className(r.u2()))
	}
	for _, kind := range []byte{refField, refMethod} {
		for k := r.u2(); k > 0 && !r.err; k-- {
			access := uint16(r.u2())
			name, desc := utf(r.u2()), utf(r.u2())
			c.Members = append(c.Members, member(kind, name, desc))
			c.Flags = append(c.Flags, access)
			before := len(c.Mixins)
			var code []byte
			for a := r.u2(); a > 0 && !r.err; a-- {
				attr := utf(r.u2())
				body := r.attribute()
				switch attr {
				case "Code":
					code = body
					if !readCode(body, pool, className, len(c.Members)) {
						return nil, errBadClass
					}
				case "RuntimeVisibleAnnotations", "RuntimeInvisibleAnnotations":
					c.mixinAnnotations(body, utf, pool, kind, name, desc)
				}
			}
			for i := before; i < len(c.Mixins); i++ {
				if c.Mixins[i].Annotation == "Overwrite" && kind == refMethod {
					c.Mixins[i].Body = simpleBody(code, pool, access)
				}
			}
		}
	}
	for k := r.u2(); k > 0 && !r.err; k-- {
		name := utf(r.u2())
		body := r.attribute()
		if name == "RuntimeVisibleAnnotations" {
			c.modAnnotation(&reader{b: body}, utf, pool)
		}
		if name == "RuntimeVisibleAnnotations" || name == "RuntimeInvisibleAnnotations" {
			c.mixinAnnotations(body, utf, pool, 0, "", "")
		}
	}
	if r.err || c.Name == "" {
		return nil, errBadClass
	}
	transformer := false
	entryClass := c.Mod != ""
	for _, iface := range c.Ifaces {
		if loadingPlugin(iface) {
			entryClass = true
		}
		if iface == "net/minecraft/launchwrapper/IClassTransformer" {
			transformer = true
		}
	}
	for _, e := range pool {
		if e.tag == 15 && e.b < len(pool) && e.a >= 1 && e.a <= 9 {
			op := [...]byte{0, 180, 178, 181, 179, 182, 184, 183, 183, 185}[e.a]
			pool[e.b].record(op, 0, 0)
		}
		if e.tag == 10 && className(e.a) == "codechicken/multipart/MultipartGenerator" && e.b < len(pool) && utf(pool[e.b].a) == "registerTrait" {
			transformer = true
		}
	}
	for _, e := range pool {
		switch e.tag {
		case 8:
			if transformer {
				s := utf(e.a)
				if strings.ContainsAny(s, "./") && !strings.ContainsAny(s, " ();:") {
					c.Transforms = append(c.Transforms, strings.ReplaceAll(s, ".", "/"))
				}
			}
		case 7:
			if name := utf(e.a); name != "" && !strings.HasPrefix(name, "[") {
				c.Classes = append(c.Classes, name)
			}
		case 9, 10, 11:
			owner := className(e.a)
			if owner == "" || strings.HasPrefix(owner, "[") || e.b <= 0 || e.b >= len(pool) {
				continue
			}
			nt := pool[e.b]
			kind := byte(refMethod)
			if e.tag == 9 {
				kind = refField
			}
			if e.guards&guardAbstract != 0 {
				c.Guarded = append(c.Guarded, call{Owner: owner, Member: member(kind, utf(nt.a), utf(nt.b))})
			}
			target := ref{Kind: kind, Owner: owner, Name: utf(nt.a), Desc: utf(nt.b)}
			if entryClass && clientType(owner) && e.caller > 0 && int(e.caller) <= len(c.Members) && e.guards != guardAll {
				m, _, _ := strings.Cut(c.Members[e.caller-1][1:], " ")
				if m == "<init>" || m == "<clinit>" {
					c.ClientCalls = append(c.ClientCalls, m+" calls "+dotted(owner)+"."+target.Name)
				}
			}
			if e.guards&guardMissing == 0 {
				c.Refs = append(c.Refs, target)
			}
			if e.op != 0 && e.guards != guardAll && (owner != c.Name || c.Access&accAbstract != 0) && !IsPlatform(owner) {
				c.Calls = append(c.Calls, call{Owner: owner, Member: member(kind, target.Name, target.Desc), Op: e.op, Guards: e.guards, Caller: e.caller})
			}
		}
	}
	return c, nil
}

func simpleBody(data []byte, pool []entry, access uint16) string {
	r := reader{b: data}
	r.skip(4)
	code := r.attribute()
	if r.u2() != 0 || r.err || len(code) == 0 || len(code) > 256 {
		return ""
	}
	key := binary.BigEndian.AppendUint16(nil, access)
	in := reader{b: code}
	for in.pos < len(code) && !in.err {
		op := in.u1()
		key = append(key, byte(op))
		switch {
		case op <= 15, op >= 26 && op <= 45, op >= 59 && op <= 78, op >= 87 && op <= 131, op >= 133 && op <= 152, op >= 172 && op <= 177:
		case op == 16, op >= 21 && op <= 25, op >= 54 && op <= 58:
			key = append(key, byte(in.u1()))
		case op == 17, op == 132:
			key = binary.BigEndian.AppendUint16(key, uint16(in.u2()))
		case op == 18, op == 19:
			idx := in.u1()
			if op == 19 {
				idx = idx<<8 | in.u1()
			}
			if idx <= 0 || idx >= len(pool) || pool[idx].tag != 3 && pool[idx].tag != 4 {
				return ""
			}
			key = append(key, byte(pool[idx].tag))
			key = binary.BigEndian.AppendUint32(key, uint32(pool[idx].a))
		default:
			return ""
		}
	}
	if in.err {
		return ""
	}
	return string(key)
}

func member(kind byte, name, desc string) string {
	return string(kind) + name + " " + desc
}

func (r *reader) attribute() []byte {
	n := r.u4()
	start := r.pos
	r.skip(n)
	return r.b[start:r.pos]
}

func (c *class) modAnnotation(r *reader, utf func(int) string, pool []entry) {
	for k := r.u2(); k > 0 && !r.err; k-- {
		typ := utf(r.u2())
		typ = strings.Replace(typ, "Lnet/minecraftforge/fml/", "Lcpw/mods/fml/", 1)
		var id, version string
		for p := r.u2(); p > 0 && !r.err; p-- {
			name := utf(r.u2())
			if typ == "Lcpw/mods/fml/common/Mod;" && (name == "clientSideOnly" || name == "serverSideOnly") && r.pos < len(r.b) && r.b[r.pos] == 'Z' {
				r.skip(1)
				id := r.u2()
				if id < len(pool) && pool[id].tag == 3 && pool[id].a != 0 {
					c.ClientOnly = c.ClientOnly || name == "clientSideOnly"
					c.ServerOnly = c.ServerOnly || name == "serverSideOnly"
				}
				continue
			}
			if typ == "Lcpw/mods/fml/relauncher/SideOnly;" && name == "value" && r.pos < len(r.b) && r.b[r.pos] == 'e' {
				r.skip(3)
				side := utf(r.u2())
				c.ClientOnly = c.ClientOnly || side == "CLIENT"
				c.ServerOnly = c.ServerOnly || side == "SERVER"
				continue
			}
			tag, value := elementValue(r, utf, 0)
			if tag != 's' || value == "" {
				continue
			}
			switch {
			case typ == "Lcpw/mods/fml/common/Mod;" && name == "modid":
				c.ModIDs, c.Mod, id = append(c.ModIDs, value), value, value
			case typ == "Lcpw/mods/fml/common/Mod;" && name == "acceptedMinecraftVersions":
				c.GameRange = strings.TrimSpace(value)
			case typ == "Lcpw/mods/fml/common/Mod;" && name == "dependencies":
				c.Deps = append(c.Deps, value)
			case typ == "Lcpw/mods/fml/common/Mod;" && name == "version", typ == "Lcpw/mods/fml/common/API;" && name == "apiVersion":
				version = value
			case typ == "Lcpw/mods/fml/common/API;" && name == "provides":
				c.ModIDs, id = append(c.ModIDs, value), value
			}
		}
		if id != "" && version != "" {
			if c.Versions == nil {
				c.Versions = map[string]string{}
			}
			c.Versions[strings.ToLower(id)] = version
		}
	}
}

const maxAnnotationDepth = 32

func elementValue(r *reader, utf func(int) string, depth int) (int, string) {
	if depth > maxAnnotationDepth {
		r.err = true
		return 0, ""
	}
	tag := r.u1()
	switch tag {
	case 'B', 'C', 'D', 'F', 'I', 'J', 'S', 'Z', 'c':
		r.u2()
	case 's':
		return tag, utf(r.u2())
	case 'e':
		r.u2()
		r.u2()
	case '@':
		r.u2()
		for p := r.u2(); p > 0 && !r.err; p-- {
			r.u2()
			elementValue(r, utf, depth+1)
		}
	case '[':
		for p := r.u2(); p > 0 && !r.err; p-- {
			elementValue(r, utf, depth+1)
		}
	default:
		r.err = true
	}
	return tag, ""
}
