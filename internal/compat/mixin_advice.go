package compat

import (
	"slices"
	"strings"
)

type configToggles map[string]map[string]string

type mixinOption struct {
	file, path string
}

const (
	bugtorchBlock     = "jss/bugtorch/mixins/early/minecraft/optimization/MixinBlock"
	hodgepodgeBlock   = "com/mitchej123/hodgepodge/mixins/early/minecraft/fastload/MixinBlock_FastLookup"
	bugtorchPotion    = "jss/bugtorch/mixins/early/minecraft/tweaks/entitylivingbase/MixinTranslucentClientPotionEffects"
	hodgepodgePotion  = "com/mitchej123/hodgepodge/mixins/early/minecraft/entity/MixinEntityLivingBase_FixPotionException"
	bugtorchSnow      = "jss/bugtorch/mixins/early/minecraft/optimization/MixinBlockSnow"
	bugtorchParticles = "jss/bugtorch/mixins/early/minecraft/rendering/MixinBlockEnchantmentTable"
	bugtorchGlint     = "jss/bugtorch/mixins/early/minecraft/rendering/MixinRenderItem"
	bugtorchLeaves    = "jss/bugtorch/mixins/late/witchery/rendering/MixinBlockWitchLeaves"
	angelicaSnow      = "com/gtnewhorizons/angelica/mixins/early/notfine/faceculling/MixinBlockSnow"
	angelicaParticles = "com/gtnewhorizons/angelica/mixins/early/notfine/particles/MixinBlockEnchantmentTable"
	angelicaGlint     = "com/gtnewhorizons/angelica/mixins/early/notfine/fix/MixinRenderItem"
	angelicaLeaves    = "com/gtnewhorizons/angelica/mixins/late/notfine/leaves/witchery/MixinBlockWitchLeaves"
	angelicaEntity    = "com/gtnewhorizons/angelica/mixins/early/mcpatcherforge/cit/client/renderer/entity/MixinRenderEntityLiving"
	angelicaFont      = "com/gtnewhorizons/angelica/mixins/early/mcpatcherforge/hd/MixinFontRenderer"
)

var mixinOptions = map[string]mixinOption{
	bugtorchBlock:     {"bugtorch/mixins.cfg", "performance improvements.fasterGetBlockByIdForAirBlocks"},
	hodgepodgeBlock:   {"hodgepodge.cfg", "speedups.fastBlockLookup"},
	bugtorchPotion:    {"bugtorch/mixins.cfg", "tweaks.potionParticlesAreClearForClientPlayer"},
	hodgepodgePotion:  {"hodgepodge.cfg", "fixes.fixPotionIterating"},
	bugtorchSnow:      {"bugtorch/mixins.cfg", "performance improvements.moreAccurateLayeredSnowFaceCulling"},
	bugtorchParticles: {"bugtorch/mixins.cfg", "tweaks.enchantmentParticlesForPowerAboveZero"},
	bugtorchGlint:     {"bugtorch/mixins.cfg", "bug fixes.fixEnchantmentBlendFunc"},
	bugtorchLeaves:    {"bugtorch/mixinsModSupport.cfg", "bug fixes.fixWitcheryLeavesOptifineRendering"},
	angelicaSnow:      {"notfine/notfine.cfg", "toggle.betterBlockFaceCulling"},
	angelicaParticles: {"angelica-modules.cfg", "general.enableNotFineFeatures"},
	angelicaGlint:     {"angelica-modules.cfg", "general.enableNotFineFeatures"},
	angelicaLeaves:    {"angelica-modules.cfg", "general.enableNotFineFeatures"},
	angelicaEntity:    {"angelica-modules.cfg", "general.enableMCPatcherForgeFeatures"},
	angelicaFont:      {"angelica-modules.cfg", "general.enableMCPatcherForgeFeatures"},
}

func (t configToggles) request(name string) {
	if opt, ok := mixinOptions[name]; ok {
		file := strings.ToLower(opt.file)
		if t[file] == nil {
			t[file] = make(map[string]string)
		}
		t[file][opt.path] = ""
	}
}

func (t configToggles) value(opt mixinOption) string {
	return t[strings.ToLower(opt.file)][opt.path]
}

func (opt mixinOption) location() string {
	return opt.path[strings.LastIndex(opt.path, ".")+1:] + " in config/" + opt.file
}

func (f mixinFinding) pair(a, b string) bool {
	return f.left == a && f.right == b || f.left == b && f.right == a
}

func (t configToggles) mixinAdvice(p Problem) []Advice {
	type key struct{ risk, action string }
	groups := map[key]int{}
	impacts := map[key][]string{}
	var result []Advice
	for _, f := range p.mixins {
		a := t.explain(f)
		detail := f.detail
		if len(a.Details) > 0 {
			detail = strings.Join(a.Details, "\n") + "\n" + detail
		}
		a.Details = nil
		k := key{a.Risk, a.Action}
		if !slices.Contains(impacts[k], a.Impact) {
			impacts[k] = append(impacts[k], a.Impact)
		}
		i, ok := groups[k]
		if !ok {
			i = len(result)
			groups[k] = i
			result = append(result, a)
		} else {
			for _, target := range a.Targets {
				if !slices.Contains(result[i].Targets, target) {
					result[i].Targets = append(result[i].Targets, target)
				}
			}
		}
		if detail != "" {
			result[i].Details = append(result[i].Details, detail)
		}
	}
	for k, i := range groups {
		result[i].Impact = strings.Join(impacts[k], " ")
		slices.Sort(result[i].Details)
		result[i].Details = slices.Compact(result[i].Details)
	}
	return result
}

func (t configToggles) explain(f mixinFinding) Advice {
	target := f.member
	if target == "" {
		target = f.target[strings.LastIndex(f.target, "/")+1:]
	}
	block := f.pair(bugtorchBlock, hodgepodgeBlock)
	potion := f.pair(bugtorchPotion, hodgepodgePotion)
	if block {
		target += " (block lookup)"
	} else if potion {
		target += " (potion effects)"
	}
	var check []string
	for _, name := range []string{f.left, f.right} {
		opt, known := mixinOptions[name]
		if !known {
			continue
		}
		if t.value(opt) == "false" {
			a := guidance("Off in config", "The config disables one patch.",
				"No change needed while it stays off.", target)
			a.Details = []string{target + "\nDisabled by " + opt.location()}
			return a
		}
		check = append(check, opt.location())
	}
	if f.right == "" {
		return guidance(possible, "A mixin targeting a missing member may fail at startup.",
			"Check the startup log and match the patch to the installed mod version.", target)
	}
	if f.bothOverwrite && f.sameBody {
		return guidance(low, "Both replacements use identical instructions and constants.",
			"Keep both mods unless the startup log shows a mixin failure.", target)
	}
	if block && f.bothOverwrite {
		a := guidance(possible, "Modhound could not verify both block lookup settings.",
			"Disable BugTorch's optimization only if both are on.", target)
		if t.value(mixinOptions[bugtorchBlock]) == "true" && t.value(mixinOptions[hodgepodgeBlock]) == "true" {
			a.Impact = "Both block lookup optimizations are on and may clash."
			a.Action = "Set fasterGetBlockByIdForAirBlocks=false and keep fastBlockLookup on."
		}
		a.Details = check
		return a
	}
	if potion {
		a := guidance(possible, "The potion patches may clash unless BugTorch skips its fix.",
			"Check the log for an EntityLivingBase mixin failure before changing BugTorch settings.", target)
		a.Details = check
		return a
	}
	if f.bothOverwrite {
		for _, feature := range []struct{ bug, angelica, name string }{
			{bugtorchSnow, angelicaSnow, "snow face culling"},
			{bugtorchParticles, angelicaParticles, "enchantment table particles"},
			{bugtorchGlint, angelicaGlint, "the glow on enchanted items"},
			{bugtorchLeaves, angelicaLeaves, "Witchery leaf rendering"},
		} {
			if !f.pair(feature.bug, feature.angelica) {
				continue
			}
			label := target + " (" + feature.name + ")"
			a := guidance(possible, "Only one mod can replace each rendering method.",
				"Check the BugTorch setting if the log shows a mixin conflict.", label)
			a.Details = []string{label, mixinOptions[feature.bug].location()}
			if feature.bug != bugtorchLeaves {
				a.Details = append(a.Details, "BugTorch may skip this fix when it detects Angelica.")
			}
			return a
		}
	}
	a := guidance(possible, "Replacing a method can override another patch or make it fail.",
		"Keep only one feature enabled if the startup log confirms a conflict.", target)
	if len(check) > 0 {
		a.Action = "Change the listed settings only if the log confirms a conflict."
		a.Details = check
	}
	return a
}
