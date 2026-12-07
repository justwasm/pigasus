package remotecontrol

import "github.com/justwasm/pigasus/internal/features/models"

// userStatusGroupedModels describes tier families for the native effort submenu.
// The per-tier wire choices remain unchanged; modelId only links each choice to
// its family, rather than repeating the same upstream id for every tier.
func userStatusGroupedModels(rows []ModelInfo) map[string]any {
	families := make(map[string][]ModelInfo)
	for _, row := range rows {
		if base, tier := modelEffortFamily(row); base != "" && tier != "" {
			families[base] = append(families[base], row)
		}
	}
	groups := make(map[string]any)
	for base, members := range families {
		if group := userStatusEffortGroup(members); group != nil {
			groups[base] = group
		}
	}
	return groups
}

// userStatusEffortGroup preserves declared tier order and the model's default.
func userStatusEffortGroup(members []ModelInfo) map[string]any {
	levels := make([]map[string]any, 0, len(members))
	seen := make(map[string]bool)
	var tiers []string
	for _, row := range members {
		tier := models.TierFromID(row.ID)
		if seen[tier] {
			continue
		}
		seen[tier] = true
		tiers = append(tiers, tier)
		levels = append(levels, map[string]any{
			"thinkingSuffix":      tier,
			"thinkingDisplayName": models.TierLabel(tier),
		})
	}
	if len(levels) < 2 {
		return nil
	}
	first := members[0]
	label := first.EffortGroupLabel
	if label == "" {
		label = models.BaseLabel(first.Label)
	}
	return map[string]any{
		"displayName":             label,
		"supportedThinkingLevels": levels,
		"defaultThinkingSuffix": models.DefaultEffort(models.Model{
			ReasoningEfforts: tiers, ReasoningEffort: first.DefaultEffort,
		}),
	}
}

// modelEffortFamily identifies tier rows without mistaking arbitrary id suffixes
// for adjustable models. Hosts can provide an explicit family for custom labels.
func modelEffortFamily(row ModelInfo) (string, string) {
	tier := models.TierFromID(row.ID)
	if tier == "" {
		return "", ""
	}
	if row.EffortGroup != "" && models.TierRowID(row.EffortGroup, tier) == row.ID {
		return row.EffortGroup, tier
	}
	if models.TierFromLabel(row.Label) == tier {
		return models.BaseModelID(row.ID), tier
	}
	return "", ""
}

// userStatusModelConfigData keeps the native list, ordering and family metadata
// together so JSON and binary-protobuf callers receive the same picker data.
func userStatusModelConfigData(rows []ModelInfo) map[string]any {
	configs, labels := userStatusClientModelConfigs(rows)
	data := map[string]any{
		"clientModelConfigs": configs,
		"clientModelSorts":   userStatusClientModelSorts(labels),
	}
	groups := userStatusGroupedModels(rows)
	if len(groups) == 0 {
		return data
	}
	for i, row := range rows {
		base, _ := modelEffortFamily(row)
		if _, ok := groups[base]; ok {
			configs[i]["modelId"] = row.ID
		}
	}
	data["groupedModels"] = groups
	return data
}
