package graph

// graph: reports each text delta as it arrives, so the reply reaches the store while the model still writes it.
type reportingProviderStream struct {
	inner  ModelEventStream
	report func(event map[string]any)
}

func (stream *reportingProviderStream) Next() (map[string]any, bool) {
	event, ok := stream.inner.Next()
	if ok && stream.report != nil {
		if report := providerTextReport(event, providerTextOf(event)); report != nil {
			stream.report(report)
		}
	}
	return event, ok
}

func (stream *reportingProviderStream) Result() map[string]any {
	return stream.inner.Result()
}

func providerTextDelta(event map[string]any) (string, bool) {
	if event == nil {
		return "", false
	}
	if kind, _ := event["type"].(string); kind != "text_delta" {
		return "", false
	}
	delta, _ := event["delta"].(string)
	if delta == "" {
		return "", false
	}
	return delta, true
}

func providerTextOf(event map[string]any) string {
	delta, _ := providerTextDelta(event)
	return delta
}

// graph: the report carries the whole message, because a reader takes the reply text from message.content.
func providerTextReport(event map[string]any, delta string) map[string]any {
	if delta == "" {
		return nil
	}
	report := map[string]any{
		"type": "message_update",
		"assistantMessageEvent": map[string]any{
			"type": "text_delta", "contentIndex": float64(0), "delta": delta,
		},
	}
	if partial, ok := event["partial"].(map[string]any); ok {
		if text := kernelGraphLaneMessageText(partial["content"]); text != "" {
			report["message"] = map[string]any{
				"role":    "assistant",
				"content": []any{map[string]any{"type": "text", "text": text}},
			}
		}
	}
	return report
}

func reportProviderDelta(onEvent func(map[string]any)) func(map[string]any) {
	if onEvent == nil {
		return nil
	}
	return onEvent
}
