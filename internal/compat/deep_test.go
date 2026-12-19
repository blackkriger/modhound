package compat

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testWrite(t *testing.T, root, rel, data string) string {
	t.Helper()
	file := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestRuntimeVersions(t *testing.T) {
	root := t.TempDir()
	const log = "Forge Mod Loader version 7.99.40.1614 for Minecraft 1.7.10 loading\nJava is Java HotSpot(TM) VM, version 1.8.0_381, running\nMinecraftForge v10.13.4.1614 Initialized\n"
	testWrite(t, root, "logs/fml-server-latest.log", log)
	rt := DetectRuntime(root, "1.7.10")
	if rt.Forge != "10.13.4.1614" || rt.Java != 8 || !rt.Dedicated || rt.FML != "7.99.40.1614" {
		t.Fatal(rt)
	}
	if mismatch := DetectRuntime(root, "1.12.2"); mismatch.Forge != "" || mismatch.Java != 0 {
		t.Fatal(mismatch)
	}
	mod := jar("example.jar", []string{"m"}, nil, "required-after:Forge@[10.13.4.1615,);required-after:FML@[7.99,);after:Forge@[99,)")
	env := Env{Runtime: rt}
	expectProblem(t, Check([]Jar{mod}, env), KindForge, true, "detected 10.13.4.1614")
	expectClean(t, mod)
	mod.Index.Deps = nil
	mod.Index.Entries = []entryPoint{{Name: "mod/Main", Major: 55}}
	expectProblem(t, Check([]Jar{mod}, env), KindJava, true, "Java 11")
	mod.Index.Entries[0].Major = 52
	mod.Index.MaxClass, mod.Index.MaxMajor = "embedded/Optional", 61
	expectProblem(t, Check([]Jar{mod}, env), KindJavaHint, false, "Java 17")
	testWrite(t, root, "logs/fml-server-latest.log", strings.Replace(log, "1.8.0_381", "17.0.4", 1))
	if got := DetectRuntime(root, "1.7.10"); got.Java != 17 {
		t.Fatal(got)
	}
}

func TestUnambiguousProfile(t *testing.T) {
	root := t.TempDir()
	testWrite(t, root, "versions/profile/profile.json", "{\"libraries\":[{\"name\":\"net.minecraftforge:forge:1.7.10-10.13.4.1614-1.7.10\"}]}")
	if got := DetectRuntime(root, "1.7.10"); got.Forge != "10.13.4.1614" || got.Java != 0 {
		t.Fatal(got)
	}
	testWrite(t, root, "versions/old/old.json", "{\"libraries\":[{\"name\":\"net.minecraftforge:forge:1.7.10-10.13.4.1558\"}]}")
	if got := DetectRuntime(root, "1.7.10"); got.Forge != "" {
		t.Fatal(got)
	}
}

func TestForgeOrder(t *testing.T) {
	a := jar("a.jar", []string{"A"}, nil, "required-after:B@[1,);after:Missing")
	b := jar("b.jar", []string{"B"}, nil, "after:a;after:A[1,);after:*")
	a.Index.Mods, b.Index.Mods = []string{"A"}, []string{"B"}
	expectClean(t, a, b)
	b.Index.Deps["B"] = []string{"after:A"}
	got := Check([]Jar{a, b}, Env{})
	if len(got) != 2 {
		t.Fatal(got)
	}
	expectProblem(t, got[:1], KindOrder, true, "A -> B -> A")
	expectProblem(t, got[1:], KindOrder, true, "B -> A -> B")
	b.Index.Deps["B"] = []string{"before:A"}
	expectClean(t, a, b)
}

func TestTransformerAndMixinOverlap(t *testing.T) {
	a, b := examplePair()
	a.Index.Transformed = []string{"api/Item"}
	other := jar("tool.jar", nil, nil)
	other.Index.Transformed = []string{"api/Item", "api/Item"}
	expectProblem(t, Check([]Jar{a, b, other}, Env{}), KindTransform, false, "api.Item")
	other.Index.Transformed = nil
	other.Index.Mixins = []mixin{{Name: "example/M", Targets: []string{"api/Item"}, Selectors: []selector{{Annotation: "Inject", Member: "Fname Ljava/lang/String;"}}}}
	expectProblem(t, Check([]Jar{a, b, other}, Env{}), KindTransform, false, "example.M")
	other.Index.Transformed = []string{"api/Item"}
	for _, jars := range [][]Jar{{a, b, other}, {other, b, a}} {
		got := Check(jars, Env{})
		expectProblem(t, got, KindTransform, false, "example.M")
		if len(got[0].Details) != 2 || !strings.Contains(got[0].Details[0], "Both transformers") {
			t.Fatal(got)
		}
	}
	other.Index.Transformed = nil
	m := mixin{Name: "addon/M", Targets: []string{"net/minecraft/client/Test"}, Selectors: []selector{{Annotation: "Overwrite", Member: "Mrun ()V"}}}
	a.Index.Mixins = []mixin{m}
	other.Index.Mixins = []mixin{{Name: "tool/M", Targets: m.Targets, Selectors: []selector{{Annotation: "Inject", Member: "Mrun ()V"}}}}
	expectProblem(t, Check([]Jar{a, b, other}, Env{}), KindMixin, false, "@Inject")
	other.Index.Mixins[0].Selectors[0].Member = "Mrun (I)V"
	expectClean(t, a, b, other)
}

func TestLinkedServer(t *testing.T) {
	a := jar("client.jar", nil, nil)
	a.Index.Entries = []entryPoint{{Name: "client/Main"}}
	a.Index.Classes["client/Main"] = &Class{Super: "net/minecraft/client/Gui"}
	expectClean(t, a)
	file := testWrite(t, t.TempDir(), a.Name, "server")
	files := []string{file}
	a.SHA1 = "different"
	if got := ServerProblems(files, []Jar{a}); len(got) != 0 {
		t.Fatal(got)
	}
	a.SHA1, _ = fileSHA1(file)
	expectProblem(t, ServerProblems(files, []Jar{a}), KindSide, true, "inherits")
	a.Index.Entries[0].ClientOnly = true
	expectProblem(t, ServerProblems(files, []Jar{a}), KindClientCode, false, "client-only")
}

func TestEntryPointBytecode(t *testing.T) {
	data := testClass(55, "Lnet/minecraftforge/fml/common/Mod;")
	f := testArchive(t, map[string][]byte{"addon/Reader.class": data, "META-INF/versions/17/addon/Reader.class": testClass(61, "Lnet/minecraftforge/fml/common/Mod;")})
	x, err := Load(f, "", "")
	if err != nil || len(x.Entries) != 1 || x.MaxMajor != 55 || x.Entries[0].Major != 55 {
		t.Fatalf("entry points: %v, %v", x, err)
	}
	expectProblem(t, Check([]Jar{{Name: "addon.jar", Index: x}}, Env{Runtime: Runtime{Java: 8}}), KindJava, true, "addon.Reader requires Java 11")
	var buf classBytes
	buf.u2(2, 1, 1, 2)
	buf.WriteByte('Z')
	buf.u2(3, 4, 1, 5)
	buf.WriteByte('e')
	buf.u2(6, 7)
	names := []string{"", "Lnet/minecraftforge/fml/common/Mod;", "clientSideOnly", "", "Lcpw/mods/fml/relauncher/SideOnly;", "value", "", "SERVER"}
	cls := class{}
	cls.modAnnotation(&reader{b: buf.Bytes()}, func(n int) string { return names[n] }, []entry{{}, {}, {}, {tag: 3, a: 1}})
	if !cls.ClientOnly || !cls.ServerOnly {
		t.Fatal("missing side restrictions")
	}
}

func TestPatchMethodOverloads(t *testing.T) {
	a, b := examplePair()
	a.Index.Classes["addon/Reader"].Calls = []call{
		{Owner: "api/Item", Member: "Mvalue (I)V", Op: 182},
		{Owner: "api/Item", Member: "Mvalue (J)V", Op: 182},
	}
	c := b.Index.Classes["api/Item"]
	c.Members = []string{"Mvalue (I)V", "Mvalue (J)V"}
	c.Flags = []uint16{accPrivate, accPrivate}
	patch := jar("compat.jar", nil, nil)
	patch.Index.Fixes = []Fix{{Classes: []string{"addon/Reader"}, Refs: []string{"api/Item.value (I)V"}}}
	got := Check([]Jar{a, b, patch}, Env{})
	expectProblem(t, got, KindLinkage, true, "value(long)")
	if len(got[0].Details) != 1 {
		t.Fatal(got)
	}
}

func TestRegistryEvidence(t *testing.T) {
	a, b := examplePair()
	root := t.TempDir()
	testWrite(t, root, "logs/latest.log", "Forge Mod Loader version 7.99.40.1614 for Minecraft 1.7.10 loading\n[WARN] PotionID CONFLICT (27): effect.A(class addon.Reader) was overriden by effect.B(class api.Item)\n")
	env := Env{Runtime: DetectRuntime(root, "1.7.10")}
	expectProblem(t, Check([]Jar{a, b}, env), KindRegistryLog, false, "Potion ID 27")
	if got := Check([]Jar{a}, env); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestPatchRules(t *testing.T) {
	a, b := examplePair()
	patch := jar("compat.jar", nil, nil)
	patch.Index.Fixes = []Fix{{Classes: []string{"addon/Reader"}, Refs: []string{"api/Item.name I"}}}
	b.Index.Classes["api/Item"].Flags[0] = accPrivate
	got := Check([]Jar{a, b, patch}, Env{})
	if len(got) != 2 {
		t.Fatal(got)
	}
	expectProblem(t, got[:1], KindLinkage, true, "private")
	expectProblem(t, got[1:], KindPatch, false, "name I")
	patch.Index.Fixes[0].Refs = []string{"api/Item.name Ljava/lang/String;"}
	expectClean(t, a, b, patch)
	a.Index.Classes["addon/Unused"] = &Class{}
	patch.Index.Fixes[0].Classes = []string{"addon/Reader", "addon/Unused"}
	expectProblem(t, Check([]Jar{a, b, patch}, Env{}), KindPatch, false, "addon.Unused")
	patch.Index.Fixes[0].Classes = []string{"missing/Mod"}
	expectProblem(t, Check([]Jar{patch}, Env{}), KindPatch, false, "absent")
	patch.Index.Fixes[0] = Fix{Classes: []string{"addon/Reader"}, Deps: []string{"other@[1,)"}}
	expectProblem(t, Check([]Jar{a, patch}, Env{}), KindPatch, false, "other@[1,)")
}

func TestPatchArchiveEvidence(t *testing.T) {
	data := testClass(52, "Lcpw/mods/fml/common/Mod;")
	a, b := examplePair()
	patch := jar("compat.jar", nil, nil)
	patch.Index.Fixes = []Fix{{Classes: []string{"addon/Reader"}, Refs: []string{"api/Item.name Ljava/lang/String;"}}}
	b.Index.Classes["api/Item"].Members = nil
	files := map[string][]byte{"addon/Reader.class": data}
	for _, shared := range []bool{false, true} {
		if shared {
			files["addon/Second.class"] = bytes.ReplaceAll(data, []byte("addon/Reader"), []byte("addon/Second"))
		}
		a.Path = testArchive(t, files)
		var err error
		a.Index, err = Load(a.Path, "", "")
		if err != nil {
			t.Fatal(err)
		}
		if shared {
			expectProblem(t, Check([]Jar{a, b, patch}, Env{}), KindAPI, false, "Item.name")
		} else {
			expectClean(t, a, b, patch)
		}
	}
	file := testArchive(t, map[string][]byte{fixesFile: []byte("{")})
	patch.Index, _ = Load(file, "", "")
	expectProblem(t, Check([]Jar{patch}, Env{}), KindPatch, false, fixesFile)
}

func TestIDConflicts(t *testing.T) {
	a, b := jar("alpha.jar", nil, nil), jar("beta.jar", nil, nil)
	root := t.TempDir()
	testWrite(t, root, "config/alpha.cfg", "biome ids {\nI:Forest=40\n}\nI:DimensionID=-102\nI:PotionID=40\nI:EnchantmentID=40\nI:BiomeIDLimit=900\nI:BiomeWeightID=905\n")
	testWrite(t, root, "config/beta/ids.cfg", "I:otherBiomeIDs <\n40\n42\n900\n905\n>\nI:\"Moon Dimension ID\"=-102\nI:PotionStartID=40\nI:OtherEnchantmentID=40\nI:PotionID=40\n")
	testWrite(t, root, "config/orphan.cfg", "I:BiomeID=40")
	testWrite(t, root, "config/beta/json.cfg", "{\n\"answer\":42\n}")
	got := ConfigProblems(root, "", "1.7.10", []Jar{a, b})
	if len(got) != 2 || len(got[0].Details) != 4 {
		t.Fatal(got)
	}
	for _, id := range []string{"dimension ID -102", "biome ID 40", "enchantment ID 40", "potion ID 40"} {
		expectProblem(t, got[:1], KindConfigID, false, id)
	}
	for _, s := range []string{"orphan", "StartID", "WeightID", "Limit"} {
		if strings.Contains(strings.Join(got[0].Details, ""), s) {
			t.Fatal(got)
		}
	}
}

func TestConfigHistory(t *testing.T) {
	root, cache := t.TempDir(), t.TempDir()
	a := jar("sample.jar", nil, nil)
	a.Index.Mods = []string{"sample"}
	a.SHA1 = "v1"
	check := func() []Problem { return ConfigProblems(root, cache, "1.7.10", []Jar{a}) }
	testWrite(t, root, "config/sample.cfg", "I:PotionID=36\nI:Quality=2\nS:Password=not-for-cache\nI:BiomeID=42\n")
	if got := check(); len(got) > 0 {
		t.Fatal(got)
	}
	files, _ := filepath.Glob(filepath.Join(cache, "compat-config", "*.json"))
	if len(files) != 1 {
		t.Fatal(files)
	}
	if data, _ := os.ReadFile(files[0]); bytes.Contains(data, []byte("not-for-cache")) {
		t.Fatal("cached value")
	}
	a.SHA1 = "v2"
	if got := check(); len(got) > 0 {
		t.Fatal(got)
	}
	testWrite(t, root, "config/sample.cfg", "I:PotionID=37\nB:Quality=true\n")
	for range 2 {
		got := check()
		expectProblem(t, got, KindConfigDiff, false, "36 to 37")
		if len(got[0].Details) != 3 {
			t.Fatal(got)
		}
	}
	testWrite(t, root, "config/sample.cfg", "biomes {\n")
	expectProblem(t, check(), KindPartial, false, "sample.cfg")
	testWrite(t, root, "config/sample.cfg", "I:PotionID=36\nI:Quality=2\nI:BiomeID=42\n")
	if got := check(); len(got) > 0 {
		t.Fatal(got)
	}
}
