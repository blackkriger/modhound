package compat

type call struct {
	Owner  string
	Member string
	Op     byte
	Guards byte
	Caller uint32
}

const (
	guardMissing byte = 1 << iota
	guardAbstract
	guardAccess
	guardType
	guardAll = guardMissing | guardAbstract | guardAccess | guardType
)

func (c call) static() bool {
	return c.Op == 178 || c.Op == 179 || c.Op == 184
}

func (e *entry) record(op, guards byte, caller uint32) {
	if e.op == 0 {
		e.op, e.guards, e.caller = op, guards, caller
		return
	}
	if guards&^e.guards == 0 && (e.guards != guards || op == 179 || op == 181) {
		e.op, e.caller = op, caller
	}
	e.guards &= guards
}

type handler struct {
	start, end int
	typ        string
}

func readCode(data []byte, pool []entry, className func(int) string, caller int) bool {
	r := reader{b: data}
	r.skip(4)
	code := r.attribute()
	if r.err || len(code) == 0 || len(code) > 65535 {
		return false
	}
	var handlers []handler
	for n := r.u2(); n > 0 && !r.err; n-- {
		start, end := r.u2(), r.u2()
		r.skip(2)
		typ := className(r.u2())
		switch typ {
		case "java/lang/AbstractMethodError", "java/lang/NoSuchMethodError", "java/lang/NoSuchFieldError", "java/lang/IncompatibleClassChangeError", "java/lang/LinkageError", "java/lang/IllegalAccessError":
			handlers = append(handlers, handler{start, end, typ})
		}
	}
	in := reader{b: code}
	for in.pos < len(code) && !in.err {
		pc := in.pos
		op := in.u1()
		switch op {
		case 16, 18, 21, 22, 23, 24, 25, 54, 55, 56, 57, 58, 169, 188:
			in.skip(1)
		case 17, 19, 20, 132, 153, 154, 155, 156, 157, 158, 159, 160, 161, 162, 163, 164, 165, 166, 167, 168, 187, 189, 192, 193, 198, 199:
			in.skip(2)
		case 197:
			in.skip(3)
		case 186, 200, 201:
			in.skip(4)
		case 196:
			if in.u1() == 132 {
				in.skip(4)
			} else {
				in.skip(2)
			}
		case 170, 171:
			in.skip((4-in.pos%4)%4 + 4)
			n := int64(int32(in.u4()))
			if op == 170 {
				n = (int64(int32(in.u4())) - n + 1) * 4
			} else {
				n *= 8
			}
			if n < 0 || n > int64(len(code)-in.pos) {
				return false
			}
			in.skip(int(n))
		case 178, 179, 180, 181, 182, 183, 184, 185:
			index := in.u2()
			if op == 185 {
				in.skip(2)
			}
			if index <= 0 || index >= len(pool) || in.err {
				return false
			}
			pool[index].record(byte(op), catchesLinkage(handlers, pc, op), uint32(caller))
		}
	}
	return !r.err && !in.err
}

func catchesLinkage(handlers []handler, pc, op int) byte {
	var guards byte
	for _, h := range handlers {
		if pc < h.start || pc >= h.end {
			continue
		}
		switch h.typ {
		case "java/lang/AbstractMethodError":
			if op == 182 || op == 185 {
				guards |= guardAbstract
			}
		case "java/lang/NoSuchMethodError":
			if op >= 182 {
				guards |= guardMissing
			}
		case "java/lang/NoSuchFieldError":
			if op <= 181 {
				guards |= guardMissing
			}
		case "java/lang/IllegalAccessError":
			guards |= guardAccess
		case "java/lang/IncompatibleClassChangeError", "java/lang/LinkageError":
			return guardAll
		}
	}
	return guards
}
