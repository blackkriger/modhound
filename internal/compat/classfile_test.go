package compat

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

type classBytes struct{ bytes.Buffer }

func (b *classBytes) u2(values ...int) {
	for _, value := range values {
		b.Write(binary.BigEndian.AppendUint16(nil, uint16(value)))
	}
}

func (b *classBytes) u4(value int) {
	b.Write(binary.BigEndian.AppendUint32(nil, uint32(value)))
}

func (b *classBytes) utf(values ...string) {
	for _, value := range values {
		b.WriteByte(1)
		b.u2(len(value))
		b.WriteString(value)
	}
}

func testClass(major int, annotation string) []byte {
	var b classBytes
	b.u4(0xcafebabe)
	b.u2(0, major, 22)
	b.utf("addon/Reader", "java/lang/Object", "api/Item", "name", "Ljava/lang/String;", "read", "(Lapi/Item;)V", "Code", "RuntimeVisibleAnnotations", annotation, "modid", "testmod", "version", "1.2")
	for _, i := range []int{1, 2, 3} {
		b.WriteByte(7)
		b.u2(i)
	}
	b.WriteByte(12)
	b.u2(4, 5)
	b.WriteByte(9)
	b.u2(17, 18)
	b.utf("acceptedMinecraftVersions", "[1.6.4,1.13)")
	b.u2(accPublic, 15, 16, 0, 0, 1)
	b.u2(accStatic|accPublic, 6, 7, 1, 8)
	b.u4(18)
	b.u2(1, 1)
	b.u4(6)
	b.Write([]byte{42, 180, 0, 19, 87, 177})
	b.u2(0, 0)
	b.u2(1, 9)
	b.u4(21)
	b.u2(1, 10, 3, 11)
	b.WriteByte('s')
	b.u2(12, 13)
	b.WriteByte('s')
	b.u2(14, 20)
	b.WriteByte('s')
	b.u2(21)
	return b.Bytes()
}

func testArchive(t *testing.T, files map[string][]byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "example.jar")
	file, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	w := zip.NewWriter(file)
	for name, data := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLegacyFMLBytecodeAndCache(t *testing.T) {
	for _, tc := range []struct {
		version    string
		major      int
		annotation string
	}{
		{"1.6.4", 50, "Lcpw/mods/fml/common/Mod;"},
		{"1.7.10", 51, "Lcpw/mods/fml/common/Mod;"},
		{"1.12.2", 52, "Lnet/minecraftforge/fml/common/Mod;"},
	} {
		t.Run(tc.version, func(t *testing.T) {
			data := testClass(tc.major, tc.annotation)
			path := testArchive(t, map[string][]byte{"addon/Reader.class": data, "META-INF/versions/9/bad.class": {0}})
			cache := t.TempDir()
			for _, p := range []string{path, filepath.Join(cache, "absent.jar")} {
				x, err := Load(p, "sample", cache)
				if err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(x.Mods, []string{"testmod"}) || x.Versions["testmod"] != "1.2" || len(x.Unreadable) != 0 || len(x.Refs) != 1 {
					t.Fatalf("bad index %+v", x)
				}
				if !slices.Equal(x.GameRanges, []string{"[1.6.4,1.13)"}) {
					t.Fatal(x.GameRanges)
				}
				a, b := examplePair()
				a.Index = x
				b.Index.Classes["api/Item"].Flags[0] = accPrivate
				expectProblem(t, Check([]Jar{a, b}, Env{MCVersion: tc.version}), KindLinkage, true, "addon.Reader.read() uses api.Item.name (String)")
			}
			for i := range data {
				if _, err := parseClass(data[:i]); err == nil {
					t.Fatalf("accepted truncation at %d", i)
				}
			}
		})
	}
}

func TestManifestAccessTransformers(t *testing.T) {
	rules := testArchive(t, map[string][]byte{
		"META-INF/MANIFEST.MF": []byte("Manifest-Version: 1.0\r\nFMLAT: first.cfg sec\r\n ond.cfg\r\n\r\n"),
		"META-INF/first.cfg":   []byte("public-f api.Item # allow extensions\npublic api.Item *\n"),
		"META-INF/second.cfg":  []byte("public api.Item *()\n"),
		"META-INF/ignored.cfg": []byte("public api.Other\n"),
	})
	x, err := Load(rules, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(x.AccessRules) != 3 {
		t.Fatal(x.AccessRules)
	}
	a, b := examplePair()
	a.Index.Classes["addon/Reader"].Super = "api/Item"
	base := b.Index.Classes["api/Item"]
	base.Access, base.Flags[0] = accFinal, accPrivate
	base.Members = append(base.Members, "Mgo ()V")
	base.Flags = append(base.Flags, accPrivate)
	a.Index.Classes["addon/Reader"].Calls = append(a.Index.Classes["addon/Reader"].Calls, call{Owner: "api/Item", Member: "Mgo ()V", Op: 182})
	expectClean(t, a, b, Jar{Name: "at.jar", Index: x})
}

func TestMalformedClassIsVisible(t *testing.T) {
	x, err := Load(testArchive(t, map[string][]byte{"malformed.class": {1, 2}}), "", "")
	if err != nil {
		t.Fatal(err)
	}
	expectProblem(t, Check([]Jar{{Name: "bad.jar", Index: x}}, Env{}), KindUnreadable, true, "malformed.class")
}

func TestCodeBoundariesAndHandlers(t *testing.T) {
	for _, op := range []byte{170, 171} {
		var code classBytes
		code.Write([]byte{op, 0, 0, 0})
		code.u4(0)
		if op == 170 {
			code.u4(0)
			code.u4(0)
		} else {
			code.u4(1)
			code.u4(0)
		}
		code.Write([]byte{184, 0, 2, 0, 196, 132, 184, 0, 2, 0})
		start := code.Len()
		code.Write([]byte{185, 0, 1, 1, 0, 177})
		var body classBytes
		body.u4(0)
		body.u4(code.Len())
		body.Write(code.Bytes())
		body.u2(1, start, start+5, start+5, 3, 0)
		pool := make([]entry, 4)
		typ := func(int) string { return "java/lang/AbstractMethodError" }
		if !readCode(body.Bytes(), pool, typ, 7) || pool[1].guards != guardAbstract || pool[1].op != 185 || pool[2].op != 0 {
			t.Fatalf("opcode %d: %+v", op, pool)
		}
		pool[1].record(185, 0, 9)
		if pool[1].guards != 0 || pool[1].caller != 9 {
			t.Fatal(pool[1])
		}
		if readCode(body.Bytes()[:10], pool, typ, 7) {
			t.Fatal("truncated code accepted")
		}
	}
}

func TestMixinAnnotationRequirements(t *testing.T) {
	names := []string{"", mixinPackage + "injection/Inject;", "method", "run()V", "require", mixinPackage + "Mixin;", "value", "Lapi/Item;"}
	utf := func(i int) string { return names[i] }
	for _, n := range []int{0, 1} {
		pool := []entry{{}, {tag: 3, a: n}}
		c := class{}
		c.mixinAnnotations([]byte{0, 1, 0, 5, 0, 1, 0, 6, '[', 0, 1, 'c', 0, 7}, utf, pool, 0, "", "")
		c.mixinAnnotations([]byte{0, 1, 0, 1, 0, 2, 0, 2, '[', 0, 1, 's', 0, 3, 0, 4, 'I', 0, 1}, utf, pool, refMethod, "hook", "()V")
		if !slices.Equal(c.Targets, []string{"api/Item"}) || len(c.Mixins) != n || n == 1 && c.Mixins[0].Member != "Mrun ()V" {
			t.Fatalf("%+v", c)
		}
	}
}
