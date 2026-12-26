package ai

import anyllm "github.com/mozilla-ai/any-llm-go"

// classifyEmailJSONSchema is the strict JSON Schema passed to structured-output capable
// providers (Gemini, Anthropic, OpenAI, Ollama, etc. via any-llm-go v0.10+) during triage
// classification. Unsupported servers automatically fall back to json_object -> plain text.
func classifyEmailJSONSchema() *anyllm.JSONSchema {
	strict := true
	return &anyllm.JSONSchema{
		Name:        "mailcove_email_classification",
		Description: "Structured triage classification of a single email.",
		Strict:      &strict,
		Schema: map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"properties": map[string]any{
				"bucket": map[string]any{
					"type": "string",
					"enum": []string{"action", "waiting", "event", "invoice", "newsletter", "fyi", "later"},
				},
				"urgency": map[string]any{
					"type": "string",
					"enum": []string{"high", "medium", "low"},
				},
				"summary":    map[string]any{"type": "string"},
				"actionHint": map[string]any{"type": "string"},
				"deadline":   map[string]any{"type": "string"},
				"amount":     map[string]any{"type": "string"},
				"tags": map[string]any{
					"type":  "array",
					"items": map[string]any{"type": "string"},
				},
				"needsAttention": map[string]any{"type": "boolean"},
			},
			"required": []string{"bucket", "urgency", "summary", "actionHint", "deadline", "amount", "tags", "needsAttention"},
		},
	}
}

// analyzeMessageJSONSchema describes the structured JSON response for Inspector AI modes
// (summarize, translate, draft_reply, extract_events, extract_contacts, suggest_filter, etc.).
func analyzeMessageJSONSchema(mode string) *anyllm.JSONSchema {
	props := map[string]any{
		"answer": map[string]any{"type": "string"},
	}
	req := []string{"answer"}

	switch mode {
	case "review_draft":
		props["reviewIssues"] = map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
		req = append(req, "reviewIssues")
	case "quick_replies":
		props["quickReplies"] = map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
		req = append(req, "quickReplies")
	case "extract_events":
		props["events"] = map[string]any{
			"type": "array",
			"items": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties": map[string]any{
					"title":       map[string]any{"type": "string"},
					"start":       map[string]any{"type": "string"},
					"end":         map[string]any{"type": "string"},
					"allDay":      map[string]any{"type": "boolean"},
					"location":    map[string]any{"type": "string"},
					"description": map[string]any{"type": "string"},
				},
				"required": []string{"title", "start"},
			},
		}
		req = append(req, "events")
	case "extract_contacts":
		props["contacts"] = map[string]any{
			"type": "array",
			"items": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties": map[string]any{
					"displayName": map[string]any{"type": "string"},
					"firstName":   map[string]any{"type": "string"},
					"lastName":    map[string]any{"type": "string"},
					"email":       map[string]any{"type": "string"},
					"phone":       map[string]any{"type": "string"},
					"mobile":      map[string]any{"type": "string"},
					"company":     map[string]any{"type": "string"},
					"jobTitle":    map[string]any{"type": "string"},
					"website":     map[string]any{"type": "string"},
					"address":     map[string]any{"type": "string"},
					"notes":       map[string]any{"type": "string"},
				},
			},
		}
		req = append(req, "contacts")
	case "suggest_filter":
		props["filterSuggestions"] = map[string]any{
			"type": "array",
			"items": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties": map[string]any{
					"action":           map[string]any{"type": "string", "enum": []string{"create", "append_or", "replace"}},
					"targetFilterName": map[string]any{"type": "string"},
					"name":             map[string]any{"type": "string"},
					"reason":           map[string]any{"type": "string"},
					"fromContains":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"domains":          map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"subjectContains":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"headers": map[string]any{
						"type": "array",
						"items": map[string]any{
							"type":                 "object",
							"additionalProperties": false,
							"properties": map[string]any{
								"name":     map[string]any{"type": "string"},
								"contains": map[string]any{"type": "string"},
							},
							"required": []string{"name", "contains"},
						},
					},
					"matchAll":        map[string]any{"type": "boolean"},
					"suggestedFolder": map[string]any{"type": "string"},
					"markRead":        map[string]any{"type": "boolean"},
					"delete":          map[string]any{"type": "boolean"},
				},
				"required": []string{"name", "reason", "matchAll"},
			},
		}
		req = append(req, "filterSuggestions")
	default:
		need := []string{"kind", "title"}
		if mode == "rewrite_selection" || mode == "write_passage" { // worthless without the text
			req, need = append(req, "proposals"), append(need, "body")
		}
		props["proposals"] = map[string]any{
			"type": "array",
			"items": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties": map[string]any{
					"kind":       map[string]any{"type": "string", "enum": []string{"draft_reply", "add_tags", "move_folder"}},
					"title":      map[string]any{"type": "string"},
					"summary":    map[string]any{"type": "string"},
					"subject":    map[string]any{"type": "string"},
					"body":       map[string]any{"type": "string"},
					"tags":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"folderPath": map[string]any{"type": "string"},
				},
				"required": need,
			},
		}
	}

	name := "mailcove_analyze_" + mode
	if mode == "" {
		name = "mailcove_analyze"
	}
	return &anyllm.JSONSchema{
		Name:        name,
		Description: "Structured MailCove email analysis response.",
		Schema: map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"properties":           props,
			"required":             req,
		},
	}
}
