package remotecontrol

// The renderers below turn a retained execution record into the snapshot
// fields the /debug/ workbench reads. Each one keeps the "captured" and
// "not captured" cases apart: an available field with a null value means the
// host looked and found nothing (a turn ran without failing), while an
// unavailable field means nobody captured it.

func diagnosticsUsageMap(u DiagnosticsUsage) map[string]any {
	return map[string]any{
		"promptTokens":     u.PromptTokens,
		"completionTokens": u.CompletionTokens,
		"totalTokens":      u.TotalTokens,
		"reasoningTokens":  u.ReasoningTokens,
		"cachedTokens":     u.CachedTokens,
	}
}

// diagnosticsTurnFacts renders the conversation's turn accounting.
func diagnosticsTurnFacts(r diagnosticsExecutionRecord) map[string]any {
	if r.turns == 0 {
		return map[string]any{"value": nil, "availability": diagnosticsUnavailable("No execution turn accounting has been captured.")}
	}
	value := map[string]any{
		"index":     r.turns,
		"status":    r.status,
		"running":   r.running,
		"startedAt": r.startedAt,
		"updatedAt": r.updatedAt,
	}
	if !r.endedAt.IsZero() {
		value["endedAt"] = r.endedAt
		value["durationMs"] = r.endedAt.Sub(r.startedAt).Milliseconds()
	}
	return map[string]any{"value": value, "availability": diagnosticsAvailable()}
}

// diagnosticsLastErrorFacts renders the most recent failed turn, if any.
func diagnosticsLastErrorFacts(r diagnosticsExecutionRecord) map[string]any {
	if r.turns == 0 {
		return map[string]any{"value": nil, "availability": diagnosticsUnavailable("No conversation-scoped last-error snapshot has been captured.")}
	}
	// An available field with a null value is the honest "a turn ran and did
	// not fail"; it is not the same fact as "nobody captured this".
	if r.lastError == "" {
		return map[string]any{"value": nil, "availability": diagnosticsAvailable()}
	}
	return map[string]any{
		"value":        map[string]any{"message": r.lastError, "at": r.errorAt},
		"availability": diagnosticsAvailable(),
	}
}

// diagnosticsProviderUsageFacts renders the last model call's usage.
func diagnosticsProviderUsageFacts(r diagnosticsExecutionRecord) map[string]any {
	if r.calls == 0 {
		return map[string]any{"value": nil, "availability": diagnosticsUnavailable("No conversation-attributed provider usage has been captured.")}
	}
	return map[string]any{
		"value":        map[string]any{"call": r.calls, "at": r.lastUsageAt, "usage": diagnosticsUsageMap(r.lastUsage)},
		"kind":         "reported",
		"source":       "usage the provider reported for the conversation's last model call",
		"availability": diagnosticsAvailable(),
	}
}

// diagnosticsCumulativeUsageFacts renders every call's usage summed.
func diagnosticsCumulativeUsageFacts(r diagnosticsExecutionRecord) map[string]any {
	if r.calls == 0 {
		return map[string]any{"value": nil, "availability": diagnosticsUnavailable("No conversation-attributed cumulative usage has been captured.")}
	}
	return map[string]any{
		"value":        map[string]any{"calls": r.calls, "usage": diagnosticsUsageMap(r.cumulative)},
		"kind":         "reported",
		"source":       "sum of the usage the provider reported for this process's calls in this conversation",
		"availability": diagnosticsAvailable(),
	}
}

// diagnosticsCompactionFacts renders the checkpoints that replaced the context.
//
// The count covers the process's lifetime for this conversation; the list is
// bounded, so a truncated list reports how many events it no longer holds.
func diagnosticsCompactionFacts(r diagnosticsExecutionRecord) map[string]any {
	if len(r.compactions) == 0 {
		if r.turns == 0 {
			return map[string]any{"value": nil, "availability": diagnosticsUnavailable("No context compaction accounting has been captured.")}
		}
		return map[string]any{"value": map[string]any{"count": 0, "events": []any{}}, "availability": diagnosticsAvailable()}
	}
	events := make([]map[string]any, 0, len(r.compactions))
	for _, event := range r.compactions {
		events = append(events, map[string]any{
			"at":           event.At,
			"reason":       event.Reason,
			"tokensBefore": event.TokensBefore,
			"tokensAfter":  event.TokensAfter,
			"model":        event.Model,
		})
	}
	value := map[string]any{"count": len(r.compactions), "events": events, "retained": len(events)}
	if r.truncated {
		value["truncated"] = true
	}
	return map[string]any{"value": value, "availability": diagnosticsAvailable()}
}
