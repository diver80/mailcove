package ai

import (
	"context"
	"fmt"
	"strings"

	anyllm "github.com/mozilla-ai/any-llm-go"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/triage"
)

// SuggestInput is one inbox mail handed to the model in a batch. Ref is a short handle ("m3") the
// answer refers to; local IDs never reach the model.
type SuggestInput struct {
	Ref         string   `json:"ref"`
	From        string   `json:"from"`
	Subject     string   `json:"subject"`
	Date        string   `json:"date"`
	Unread      bool     `json:"unread"`
	Snippet     string   `json:"snippet,omitempty"`
	Attachments []string `json:"attachments,omitempty"`
	// Hint is the local rules' bucket ("newsletter", "fyi", "invoice", …), when they matched.
	Hint string `json:"hint,omitempty"`
	// List: the mail has mailing-list headers (List-Unsubscribe, List-Id).
	List bool `json:"mailingList,omitempty"`
	// Encrypted mails come with sender and subject only.
	Encrypted bool `json:"encrypted,omitempty"`
}

// SuggestOutput is the model's proposal for one mail of a batch.
type SuggestOutput struct {
	Ref        string  `json:"ref"`
	Action     string  `json:"action"`
	Confidence float64 `json:"confidence"`
	Reason     string  `json:"reason"`
	Snooze     string  `json:"snooze"` // "tomorrow", "next_week", "after_away" or ""
	Bucket     string  `json:"bucket"`
	Urgency    string  `json:"urgency"`
	Summary    string  `json:"summary"`
}

// SuggestOptions are the batch's context.
type SuggestOptions struct {
	Language  string // "de" or "en"
	Today     string // YYYY-MM-DD
	AwayUntil string // YYYY-MM-DD or ""
}

// SuggestBatchSize is how many mails go into one model call.
const SuggestBatchSize = 25

const suggestSystemPrompt = `You are the inbox triage assistant of the MailCove email client. For every email in the batch,
propose exactly ONE action the owner would most likely take, with a calibrated confidence (0.0-1.0).

Actions:
- "star": important mail from a person or about something the owner must not miss.
- "todo": the owner has to do something (answer, pay, decide, prepare); it goes on the to-do list.
- "read": informational only (notifications, receipts already handled, newsletters the owner skims); mark as read.
- "archive": done or reference material that should leave the inbox but be kept.
- "snooze": only relevant later; set "snooze" to "tomorrow", "next_week" or (only if an away date is given) "after_away".
- "trash": obvious marketing, spam-like promotions, expired offers or outdated automated notices. Never for mails from real people, invoices, contracts, security or account mails.
- "keep": anything you are unsure about. Prefer "keep" over a wrong action.

Confidence: 0.95+ only when the action is obvious from sender and subject alone; personal mails rarely exceed 0.8 for anything but "star"/"todo".
Also give the mail's "bucket" (action|waiting|invoice|event|fyi|newsletter), "urgency" (high|medium|low), a one-line "summary" and a short "reason" (max 12 words) for the action.
Answer for every "ref" in the batch, and only for those refs. Each decision concerns that mail alone.
Return ONLY JSON: {"items":[{"ref":"m1","action":"read","confidence":0.9,"reason":"…","snooze":"","bucket":"fyi","urgency":"low","summary":"…"}]}`

func suggestJSONSchema() *anyllm.JSONSchema {
	strict := true
	item := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"ref":        map[string]any{"type": "string"},
			"action":     map[string]any{"type": "string", "enum": []string{"star", "todo", "read", "archive", "snooze", "trash", "keep"}},
			"confidence": map[string]any{"type": "number"},
			"reason":     map[string]any{"type": "string"},
			"snooze":     map[string]any{"type": "string", "enum": []string{"", "tomorrow", "next_week", "after_away"}},
			"bucket":     map[string]any{"type": "string", "enum": []string{"action", "waiting", "invoice", "event", "fyi", "newsletter"}},
			"urgency":    map[string]any{"type": "string", "enum": []string{"high", "medium", "low"}},
			"summary":    map[string]any{"type": "string"},
		},
		"required": []string{"ref", "action", "confidence", "reason", "snooze", "bucket", "urgency", "summary"},
	}
	return &anyllm.JSONSchema{
		Name:        "mailcove_triage_suggestions",
		Description: "One proposed inbox action per email of the batch.",
		Strict:      &strict,
		Schema: map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"properties":           map[string]any{"items": map[string]any{"type": "array", "items": item}},
			"required":             []string{"items"},
		},
	}
}

// SuggestProvider is the provider a job uses: its own, else the standard AI (with its model), with
// the cheap classifier model when none is set.
func SuggestProvider(aiCfg config.AIConfig, p config.ProviderConfig) config.ProviderConfig {
	if strings.TrimSpace(p.Backend) == "" {
		p = aiCfg.Default
		if strings.TrimSpace(p.Backend) == "" {
			p = aiCfg.Classifier
		}
	}
	p.Model = classifierModel(p)
	return p
}

// SuggestActions asks the model for one action per mail of items (at most SuggestBatchSize).
// Answers for unknown refs and unknown actions are dropped; the caller treats missing mails as
// "no suggestion". It returns the model's name for the run report.
func SuggestActions(ctx context.Context, aiCfg config.AIConfig, provider config.ProviderConfig, items []SuggestInput, opts SuggestOptions) ([]SuggestOutput, string, error) {
	if len(items) == 0 {
		return nil, "", nil
	}
	completer := CompleterFor(aiCfg, SuggestProvider(aiCfg, provider))
	model := completer.Name() + ":" + completer.ModelName()
	lang := "German"
	if opts.Language == "en" {
		lang = "English"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Write \"reason\" and \"summary\" in %s.\nToday is %s.\n", lang, opts.Today)
	if opts.AwayUntil != "" {
		fmt.Fprintf(&b, "The owner is away until %s; \"after_away\" snoozes a mail until the day after.\n", opts.AwayUntil)
	} else {
		b.WriteString("No away date is set: never use \"after_away\".\n")
	}
	if ci := FormatCustomInstructions(aiCfg.CustomInstructions); ci != "" {
		b.WriteString(ci)
		b.WriteString("\n")
	}
	b.WriteString("\n")
	b.WriteString(WrapUntrusted("emails", items))
	system := suggestSystemPrompt + "\n" + UntrustedContentRule("en")

	out, err := completeJSONWithSchema(ctx, completer, system, b.String(), suggestJSONSchema())
	if err != nil {
		return nil, model, err
	}
	var parsed struct {
		Items []SuggestOutput `json:"items"`
	}
	if err := ExtractJSON(out, &parsed); err != nil {
		return nil, model, fmt.Errorf("parse suggestions: %w", err)
	}
	known := make(map[string]bool, len(items))
	for _, it := range items {
		known[it.Ref] = true
	}
	res := make([]SuggestOutput, 0, len(parsed.Items))
	seen := map[string]bool{}
	for _, it := range parsed.Items {
		it.Ref = strings.TrimSpace(it.Ref)
		if !known[it.Ref] || seen[it.Ref] {
			continue
		}
		it.Action = strings.ToLower(strings.TrimSpace(it.Action))
		if !validSuggestAction(it.Action) {
			continue
		}
		seen[it.Ref] = true
		it.Confidence = min(max(it.Confidence, 0), 1)
		it.Snooze = strings.TrimSpace(it.Snooze)
		if it.Action == config.TriageActSnooze && it.Snooze == "" {
			it.Snooze = "tomorrow"
		}
		if it.Snooze == "after_away" && opts.AwayUntil == "" {
			it.Snooze = "next_week"
		}
		it.Bucket = string(normalizeBucket(it.Bucket))
		it.Urgency = normalizeUrgency(it.Urgency)
		it.Reason = truncateRunes(strings.TrimSpace(it.Reason), 160)
		it.Summary = truncateRunes(strings.TrimSpace(it.Summary), 240)
		res = append(res, it)
	}
	return res, model, nil
}

func validSuggestAction(a string) bool {
	switch a {
	case config.TriageActStar, config.TriageActTodo, config.TriageActRead, config.TriageActArchive,
		config.TriageActSnooze, config.TriageActTrash, config.TriageActKeep:
		return true
	}
	return false
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// SuggestFromBucket is the local (0-token) suggestion for a mail the Stage-0 rules sorted:
// mailing lists and automated notices are read-and-done, invoices and events stay.
func SuggestFromBucket(c triage.Classification, unread bool) (action string, confidence float64) {
	switch c.Bucket {
	case triage.BucketNewsletter:
		if unread {
			return config.TriageActRead, 0.9
		}
		return config.TriageActArchive, 0.8
	case triage.BucketFYI:
		if unread {
			return config.TriageActRead, 0.85
		}
		return config.TriageActKeep, 0.5
	case triage.BucketInvoice:
		return config.TriageActTodo, 0.7
	}
	return config.TriageActKeep, 0.5
}
