package compat

import (
	"slices"
	"strconv"
	"strings"
)

type Advice struct {
	Risk    string   `json:"risk"`
	Impact  string   `json:"impact"`
	Action  string   `json:"action"`
	Targets []string `json:"targets,omitempty"`
	Details []string `json:"details,omitempty"`
}

func guidance(risk, impact, action string, targets ...string) Advice {
	return Advice{Risk: risk, Impact: impact, Action: action, Targets: targets}
}

const (
	high        = "High risk"
	possible    = "Possible conflict"
	low         = "Low risk"
	unknownRisk = "Risk unknown"
)

type review struct {
	options  configToggles
	platform string
	logDate  string
}

func (env Env) Review(root, cacheDir string, jars []Jar, problems []Problem) []Problem {
	r := review{options: make(configToggles)}
	if env.Platform != nil {
		r.platform = env.Platform.Name
	}
	if !env.logTime.IsZero() {
		r.logDate = " from " + env.logTime.Format("2 Jan 2006")
	}
	for _, p := range problems {
		for _, finding := range p.mixins {
			r.options.request(finding.left)
			r.options.request(finding.right)
		}
	}
	problems = append(problems, configProblems(root, cacheDir, env.MCVersion, jars, r.options)...)
	for i, p := range problems {
		if len(p.mixins) == 0 {
			a := r.explain(p)
			a.Details = p.signatures
			if len(a.Targets) == 0 {
				a.Targets = reviewTargets(p)
			}
			problems[i].Advice = []Advice{a}
			continue
		}
		problems[i].Advice = r.options.mixinAdvice(p)
	}
	return problems
}

func firstDetail(p Problem) string {
	if len(p.Details) == 0 {
		return ""
	}
	return p.Details[0]
}

func (r review) explain(p Problem) Advice {
	first := firstDetail(p)
	switch p.Kind {
	case KindMissing:
		return guidance(high, "Forge needs the missing dependency to load this mod.",
			"Install or restore it for this Minecraft version, then run Check again.", p.Cause)
	case KindDuplicate:
		return guidance(high, "Duplicate mod IDs can stop Forge at startup.",
			"Compare the files and keep only the compatible copy.", first)
	case KindGame:
		return guidance(high, "Forge may reject a mod built for another Minecraft version.",
			"Use a build for Minecraft "+first+" and the same loader.", "Requires Minecraft "+p.Cause)
	case KindVersion:
		return guidance(high, "Forge may reject this dependency version.",
			"Use a version in the required range or restore the last working pair.", first)
	case KindForge:
		return guidance(high, "This mod may reject the detected Forge version.",
			"Check the profile's Forge build and choose a mod release that supports it.", first)
	case KindJava, KindJavaHint:
		requirement := first
		highest := 0
		for _, line := range p.Details {
			_, after, ok := strings.Cut(line, " requires Java ")
			if !ok {
				continue
			}
			version, _, _ := strings.Cut(after, ",")
			if n, err := strconv.Atoi(version); err == nil && n > highest {
				highest = n
				requirement = "Requires Java " + after
			}
		}
		if r.logDate != "" {
			requirement += " in the log" + r.logDate
		}
		if p.Kind == KindJavaHint {
			return guidance(low, "Some classes need a newer Java version but may be optional.",
				"Check Java only if a listed class triggers UnsupportedClassVersionError.", requirement)
		}
		return guidance(high, "The current Java version may fail to load a startup class.",
			"Use a mod build for your Java version or switch to a Java version the pack supports.", requirement)
	case KindJvmdg:
		if p.Cause == "" {
			return guidance(high, "Missing JvmDowngrader classes can block startup.",
				"Install the required runtime for your Java version or use a compatible mod build.")
		}
		return guidance(high, "This JvmDowngrader provider lacks classes the mod needs to load.",
			"Use the provider the mod requires or restore the last working pair.", p.Cause)
	case KindSide:
		return guidance(high, "Client code can stop a dedicated server at startup.",
			"Use a server build or keep client-only mods off the server.")
	case KindClientCode:
		return guidance(possible, "The server may crash if this mod runs client code.",
			"Use a server build if the log names the listed client class.")
	case KindUnreadable:
		if first == "" {
			return guidance(unknownRisk, "Modhound could not open this archive.",
				"Check access, replace a damaged copy with the same release and run Check again.")
		}
		return guidance(unknownRisk, "Unreadable Java classes may hide compatibility issues.",
			"Verify the archive and Java version, then run Check again.")
	case KindOrder:
		return guidance(high, "Forge cannot resolve this circular load order.",
			"Restore the last working versions of the mods in this chain.")
	case KindAPI:
		if r.platform != "" && p.Cause == r.platform {
			return guidance(possible, "Missing LWJGL functions may break graphics or input.",
				"Use mod builds that support the profile's LWJGL version.")
		}
		if p.Severe {
			return guidance(high, "An add-on may crash because a library update removed code it needs.",
				"Update the add-on or undo the library update.")
		}
		return guidance(possible, "An add-on may crash if it calls code missing from its dependency.",
			"If the log confirms it, match versions or disable the optional integration.")
	case KindLinkage:
		return guidance(high, "Java may reject a class or member with a type or access mismatch.",
			"Match the add-on to its dependency or restore the last working pair.")
	case KindAbstract:
		return guidance(high, "A call to an unimplemented method can crash the add-on.",
			"Use a dependency version the add-on supports.")
	case KindShadow:
		return guidance(possible, "An incompatible copy of a class may load first and break a call.",
			"Match library versions if these calls trigger NoSuchMethodError or NoSuchFieldError.")
	case KindRuntime:
		return guidance(possible, "A startup patch may resolve this code mismatch.",
			"Verify the patch loads and match mod and patch versions if the error persists.")
	case KindTransform:
		return guidance(low, "One patch may override another if both edit the same method.",
			"Keep both mods unless the log shows a failed patch for this class.")
	case KindMixin:
		return guidance(possible, "One patch may override another on the same method.",
			"Disable only the duplicate feature if the startup log confirms a conflict.")
	case KindPatch:
		if strings.HasPrefix(first, "Cannot read ") {
			return guidance(unknownRisk, "Unreadable patch rules may cause false warnings.",
				"Check the patch archive and rule file, replace damaged copies and run Check again.")
		}
		if len(p.Details) > 0 && !slices.ContainsFunc(p.Details, func(s string) bool { return !strings.HasPrefix(s, "Target class is absent") }) {
			return guidance(low, "The missing target may belong to an optional mod.",
				"If the mod should be installed, check its version against the patch.")
		}
		return guidance(possible, "Some fixes may fail because their rules no longer match.",
			"Update the patch to match the affected mod version.")
	case KindConfigID:
		return guidance(possible, "Duplicate IDs can overwrite entries unless remapped.",
			"Check the latest log for remapping and compare server settings before changing saved IDs.")
	case KindRegistryLog:
		return guidance("Recorded in log", "The log"+r.logDate+" shows the second mod overwriting the first mod's entries.",
			"Confirm with current configs and a fresh log before changing IDs in saved worlds.", registryIDs(p.Details))
	case KindConfigDiff:
		return guidance("Changed after update", "If an ID changed, saved worlds may load the wrong content.",
			"Check migration notes and compare client and server settings before loading.")
	case KindPartial:
		return guidance(unknownRisk, "Incomplete config checks may miss ID conflicts or changes.",
			"Check file access, config sections and history, then run Check again.")
	default:
		return guidance(unknownRisk, "Modhound could not determine the risk.",
			"Compare the details with the latest log before making changes.")
	}
}

func reviewTargets(p Problem) []string {
	var targets []string
	seen := map[string]bool{}
	for _, detail := range p.Details {
		target := detail
		switch p.Kind {
		case KindTransform:
			_, target, _ = strings.Cut(detail, " reference ")
			target = shortClass(target)
		case KindShadow, KindLinkage, KindRuntime, KindAbstract:
			for _, sep := range []string{" uses ", " does not implement ", " overrides final method "} {
				if _, use, ok := strings.Cut(detail, sep); ok {
					target = shortMember(use)
					break
				}
			}
		case KindAPI:
			if _, class := slices.BinarySearch(p.signatures, detail); class || strings.Count(detail, ".") > 1 {
				target = shortClass(detail)
			}
		case KindConfigID:
			target, _, _ = strings.Cut(detail, " in ")
		case KindPatch:
			if name, ok := strings.CutPrefix(detail, "Target class is absent ("); ok {
				target = shortClass(strings.TrimSuffix(name, ")"))
			}
		case KindJvmdg:
			continue
		}
		if target != "" && !seen[target] {
			seen[target] = true
			targets = append(targets, target)
		}
	}
	return targets
}

func shortClass(name string) string {
	return name[strings.LastIndex(name, ".")+1:]
}

func shortMember(symbol string) string {
	suffix := ""
	if i := strings.IndexAny(symbol, " ("); i >= 0 {
		if symbol[i] == '(' {
			suffix = "()"
		}
		symbol = symbol[:i]
	}
	if dot := strings.LastIndex(symbol, "."); dot > 0 {
		symbol = shortClass(symbol[:dot]) + symbol[dot:]
	}
	return symbol + suffix
}

func registryIDs(details []string) string {
	var ids []string
	var registry string
	for _, line := range details {
		prefix, _, _ := strings.Cut(line, ":")
		parts := strings.Fields(prefix)
		if len(parts) != 4 || parts[2] != "ID" {
			continue
		}
		if registry != "" && registry != parts[1] {
			return "the listed IDs"
		}
		registry = parts[1]
		if !slices.Contains(ids, parts[3]) {
			ids = append(ids, parts[3])
		}
		if len(ids) > 8 {
			return registry + " IDs " + strings.Join(ids[:8], ", ") + " and others"
		}
	}
	switch len(ids) {
	case 0:
		return "the listed IDs"
	case 1:
		return registry + " ID " + ids[0]
	default:
		return registry + " IDs " + strings.Join(ids, ", ")
	}
}
