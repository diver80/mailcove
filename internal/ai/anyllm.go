package ai

import (
	"context"
	"fmt"
	"strings"
	"time"

	anyllm "github.com/mozilla-ai/any-llm-go"

	"github.com/diver80/mailcove/internal/config"
)

const (
	// streamIdleTimeout ends a stream when no chunk arrives for this long (time to first token
	// of thinking models included). A healthy long answer is never cut off.
	streamIdleTimeout = 120 * time.Second
	// streamMaxDuration is a last-resort bound for one stream.
	streamMaxDuration = 15 * time.Minute
	listModelsTimeout = 30 * time.Second
)

// AnyLLMCompleter adapts any-llm-go's Provider to OmaThunder's TextCompleter interface.
type AnyLLMCompleter struct {
	cfg config.ProviderConfig
}

func NewAnyLLMCompleter(cfg config.ProviderConfig) *AnyLLMCompleter {
	cfg = canonicalProvider(cfg)
	return &AnyLLMCompleter{cfg: cfg}
}

func (a *AnyLLMCompleter) Name() string { return a.cfg.Backend }
func (a *AnyLLMCompleter) ModelName() string {
	if m := strings.TrimSpace(a.cfg.Model); m != "" {
		return m
	}
	return defaultModelForBackend(a.cfg.Backend)
}

func (a *AnyLLMCompleter) Complete(ctx context.Context, systemPrompt, userPrompt string, expectJSON bool) (string, error) {
	var rf *anyllm.ResponseFormat
	if expectJSON {
		rf = &anyllm.ResponseFormat{Type: "json_object"}
	}
	return a.completeWithFormat(ctx, systemPrompt, userPrompt, rf)
}

// CompleteWithSchema requests a schema-validated JSON output via any-llm-go's json_schema
// ResponseFormat, automatically falling back to json_object and plain text on servers that
// do not support structured output schemas.
func (a *AnyLLMCompleter) CompleteWithSchema(ctx context.Context, systemPrompt, userPrompt string, schema *anyllm.JSONSchema) (string, error) {
	if schema == nil {
		return a.Complete(ctx, systemPrompt, userPrompt, true)
	}
	rf := &anyllm.ResponseFormat{
		Type:       "json_schema",
		JSONSchema: schema,
	}
	return a.completeWithFormat(ctx, systemPrompt, userPrompt, rf)
}

func (a *AnyLLMCompleter) completeWithFormat(ctx context.Context, systemPrompt, userPrompt string, rf *anyllm.ResponseFormat) (string, error) {
	p, spec, model, err := buildProvider(a.cfg, true, nil)
	if err != nil {
		return "", err
	}
	if err := requireModel(spec, model); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, spec.timeoutFor(a.cfg.Endpoint))
	defer cancel()
	temp := 0.2
	params := anyllm.CompletionParams{
		Model:          model,
		Temperature:    &temp,
		MaxTokens:      clampMaxTokens(nil),
		ResponseFormat: rf,
		Messages: []anyllm.Message{
			{Role: anyllm.RoleSystem, Content: systemPrompt},
			{Role: anyllm.RoleUser, Content: userPrompt},
		},
	}
	resp, err := completeWithJSONFallback(ctx, p, params)
	if err != nil {
		return "", err
	}
	if len(resp.Choices) == 0 {
		return "", fmt.Errorf("%s returned empty choices", spec.ID)
	}
	return resp.Choices[0].Message.ContentString(), nil
}

// isUnsupportedResponseFormatError reports whether a server rejected response_format=json_object
// or response_format=json_schema (e.g. local servers like MTPLX without optional llguidance or
// older OpenAI-compatible servers).
func isUnsupportedResponseFormatError(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	for _, needle := range []string{
		"response_format",
		"json_object",
		"json_schema",
		"structured output",
		"json mode",
		"guided_json",
		"guided decoding",
		"llguidance",
	} {
		if strings.Contains(low, needle) {
			return true
		}
	}
	return false
}

func completeWithJSONFallback(ctx context.Context, p anyllm.Provider, params anyllm.CompletionParams) (*anyllm.ChatCompletion, error) {
	resp, err := p.Completion(ctx, params)
	if err != nil && params.ResponseFormat != nil && isUnsupportedResponseFormatError(err) && ctx.Err() == nil {
		if params.ResponseFormat.Type == "json_schema" {
			retryObj := params
			retryObj.ResponseFormat = &anyllm.ResponseFormat{Type: "json_object"}
			resp, err = p.Completion(ctx, retryObj)
			if err == nil || !isUnsupportedResponseFormatError(err) || ctx.Err() != nil {
				return resp, err
			}
		}
		retryParams := params
		retryParams.ResponseFormat = nil
		return p.Completion(ctx, retryParams)
	}
	return resp, err
}

// ChatRequest is a multi-turn chat request (bridge /v1/ai/chat, copilot).
type ChatRequest struct {
	// Backend selects a backend by name (aliases allowed); empty = the configured agent.
	Backend string `json:"backend,omitempty"`
	// Model overrides the configured/default model.
	Model string `json:"model,omitempty"`
	// Deprecated: ignored. Endpoints come only from config.json (see ProviderForBackend);
	// the field stays for JSON compatibility.
	Endpoint        string                 `json:"endpoint,omitempty"`
	Messages        []anyllm.Message       `json:"messages"`
	Tools           []anyllm.Tool          `json:"tools,omitempty"`
	ToolChoice      any                    `json:"toolChoice,omitempty"`
	ResponseFormat  *anyllm.ResponseFormat `json:"responseFormat,omitempty"`
	ReasoningEffort anyllm.ReasoningEffort `json:"reasoningEffort,omitempty"`
	Temperature     *float64               `json:"temperature,omitempty"`
	MaxTokens       *int                   `json:"maxTokens,omitempty"`
	Stream          bool                   `json:"stream,omitempty"`
}

// resolveChatProvider picks backend and model from the request, endpoint only from config.
func resolveChatProvider(aiCfg config.AIConfig, req ChatRequest) (config.ProviderConfig, *backendSpec, error) {
	p := ProviderForBackend(aiCfg, req.Backend)
	if m := strings.TrimSpace(req.Model); m != "" {
		p.Model = m
	}
	spec, err := lookupBackend(p.Backend)
	if err != nil {
		return p, nil, err
	}
	return p, spec, nil
}

func chatParams(model string, req ChatRequest, stream bool) anyllm.CompletionParams {
	return anyllm.CompletionParams{
		Model:           model,
		Messages:        req.Messages,
		Tools:           req.Tools,
		ToolChoice:      req.ToolChoice,
		ResponseFormat:  req.ResponseFormat,
		ReasoningEffort: req.ReasoningEffort,
		Temperature:     req.Temperature,
		MaxTokens:       clampMaxTokens(req.MaxTokens),
		Stream:          stream,
	}
}

// Chat executes a multi-turn chat completion (including tool definitions) via any-llm-go, or via
// the CLI completer for CLI backends. req.Endpoint is ignored.
func Chat(ctx context.Context, aiCfg config.AIConfig, req ChatRequest, extraOpts ...anyllm.Option) (*anyllm.ChatCompletion, error) {
	pCfg, spec, err := resolveChatProvider(aiCfg, req)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, spec.timeoutFor(pCfg.Endpoint))
	defer cancel()
	if spec.Kind == kindCLI {
		return chatViaCLI(ctx, aiCfg, pCfg, req)
	}
	p, _, model, err := buildProvider(pCfg, true, extraOpts)
	if err != nil {
		return nil, err
	}
	if err := requireModel(spec, model); err != nil {
		return nil, err
	}
	return completeWithJSONFallback(ctx, p, chatParams(model, req, false))
}

func errorStream(err error) (<-chan anyllm.ChatCompletionChunk, <-chan error) {
	chunkCh := make(chan anyllm.ChatCompletionChunk)
	errCh := make(chan error, 1)
	close(chunkCh)
	errCh <- err
	close(errCh)
	return chunkCh, errCh
}

// streamingCompleter is optionally implemented by CLI backends that emit live text deltas.
type streamingCompleter interface {
	Stream(ctx context.Context, systemPrompt, userPrompt string, onDelta func(string)) error
}

// ChatStream streams chat completion chunks via any-llm-go (or streams CLI deltas when supported).
// A stream ends with an error after streamIdleTimeout without a chunk.
// req.Endpoint is ignored.
func ChatStream(ctx context.Context, aiCfg config.AIConfig, req ChatRequest, extraOpts ...anyllm.Option) (<-chan anyllm.ChatCompletionChunk, <-chan error) {
	pCfg, spec, err := resolveChatProvider(aiCfg, req)
	if err != nil {
		return errorStream(err)
	}
	if spec.Kind == kindCLI {
		chunkCh := make(chan anyllm.ChatCompletionChunk, 16)
		errCh := make(chan error, 1)
		sysPrompt, userPrompt := cliPromptsFromMessages(req)
		completer := CompleterFor(aiCfg, pCfg)
		go func() {
			defer close(chunkCh)
			defer close(errCh)
			cctx, cancel := context.WithTimeout(ctx, spec.Timeout)
			defer cancel()
			if sc, ok := completer.(streamingCompleter); ok {
				if err := sc.Stream(cctx, sysPrompt, userPrompt, func(delta string) {
					if delta == "" {
						return
					}
					select {
					case chunkCh <- anyllm.ChatCompletionChunk{
						ID:    "cli-stream",
						Model: completer.ModelName(),
						Choices: []anyllm.ChunkChoice{{
							Index: 0,
							Delta: anyllm.ChunkDelta{Role: anyllm.RoleAssistant, Content: delta},
						}},
					}:
					case <-cctx.Done():
					}
				}); err != nil {
					errCh <- err
				}
				return
			}
			out, err := completer.Complete(cctx, sysPrompt, userPrompt, req.ResponseFormat != nil)
			if err != nil {
				errCh <- err
				return
			}
			chunkCh <- anyllm.ChatCompletionChunk{
				ID:    "cli-completion",
				Model: completer.ModelName(),
				Choices: []anyllm.ChunkChoice{{
					Index:        0,
					Delta:        anyllm.ChunkDelta{Role: anyllm.RoleAssistant, Content: out},
					FinishReason: anyllm.FinishReasonStop,
				}},
			}
		}()
		return chunkCh, errCh
	}

	p, _, model, err := buildProvider(pCfg, true, extraOpts)
	if err == nil {
		err = requireModel(spec, model)
	}
	if err != nil {
		return errorStream(err)
	}
	sctx, cancel := context.WithTimeout(ctx, streamMaxDuration)
	params := chatParams(model, req, true)
	srcChunks, srcErrs := p.CompletionStream(sctx, params)
	if params.ResponseFormat == nil {
		return watchStream(sctx, cancel, srcChunks, srcErrs, streamIdleTimeout)
	}
	return watchStreamWithJSONFallback(sctx, cancel, p, params, srcChunks, srcErrs, streamIdleTimeout)
}

// watchStreamWithJSONFallback wraps a streaming call with ResponseFormat set so that if the
// server rejects response_format before emitting any chunk, we transparently retry once without
// ResponseFormat (matching completeWithJSONFallback for non-streaming calls).
func watchStreamWithJSONFallback(
	ctx context.Context,
	cancel context.CancelFunc,
	p anyllm.Provider,
	params anyllm.CompletionParams,
	src <-chan anyllm.ChatCompletionChunk,
	srcErr <-chan error,
	idle time.Duration,
) (<-chan anyllm.ChatCompletionChunk, <-chan error) {
	out := make(chan anyllm.ChatCompletionChunk)
	outErr := make(chan error, 1)
	go func() {
		defer func() {
			cancel()
			close(out)
			close(outErr)
		}()
		curChunks, curErrs := src, srcErr
		retried := false
		emittedAny := false
		timer := time.NewTimer(idle)
		defer timer.Stop()
		for curChunks != nil || curErrs != nil {
			select {
			case c, ok := <-curChunks:
				if !ok {
					curChunks = nil
					continue
				}
				emittedAny = true
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(idle)
				select {
				case out <- c:
				case <-ctx.Done():
					go drainStream(curChunks, curErrs)
					outErr <- ctx.Err()
					return
				}
			case err, ok := <-curErrs:
				if !ok {
					curErrs = nil
					continue
				}
				if err != nil {
					if !emittedAny && !retried && isUnsupportedResponseFormatError(err) && ctx.Err() == nil {
						retried = true
						go drainStream(curChunks, curErrs)
						retryParams := params
						retryParams.ResponseFormat = nil
						curChunks, curErrs = p.CompletionStream(ctx, retryParams)
						if !timer.Stop() {
							select {
							case <-timer.C:
							default:
							}
						}
						timer.Reset(idle)
						continue
					}
					go drainStream(curChunks, curErrs)
					outErr <- err
					return
				}
			case <-timer.C:
				go drainStream(curChunks, curErrs)
				outErr <- fmt.Errorf("AI stream idle for %s – abgebrochen / aborted", idle)
				return
			case <-ctx.Done():
				go drainStream(curChunks, curErrs)
				outErr <- ctx.Err()
				return
			}
		}
	}()
	return out, outErr
}

// watchStream forwards a provider stream and ends it with an error when no chunk arrives within
// idle. cancel is called when the stream ends; the provider channels are drained afterwards.
func watchStream(ctx context.Context, cancel context.CancelFunc, src <-chan anyllm.ChatCompletionChunk, srcErr <-chan error, idle time.Duration) (<-chan anyllm.ChatCompletionChunk, <-chan error) {
	out := make(chan anyllm.ChatCompletionChunk)
	outErr := make(chan error, 1)
	go func() {
		defer func() {
			cancel()
			close(out)
			close(outErr)
			go drainStream(src, srcErr)
		}()
		timer := time.NewTimer(idle)
		defer timer.Stop()
		for src != nil || srcErr != nil {
			select {
			case c, ok := <-src:
				if !ok {
					src = nil
					continue
				}
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(idle)
				select {
				case out <- c:
				case <-ctx.Done():
					outErr <- ctx.Err()
					return
				}
			case err, ok := <-srcErr:
				if !ok {
					srcErr = nil
					continue
				}
				if err != nil {
					outErr <- err
					return
				}
			case <-timer.C:
				outErr <- fmt.Errorf("AI stream idle for %s – abgebrochen / aborted", idle)
				return
			case <-ctx.Done():
				outErr <- ctx.Err()
				return
			}
		}
	}()
	return out, outErr
}

func drainStream(src <-chan anyllm.ChatCompletionChunk, srcErr <-chan error) {
	for src != nil || srcErr != nil {
		select {
		case _, ok := <-src:
			if !ok {
				src = nil
			}
		case _, ok := <-srcErr:
			if !ok {
				srcErr = nil
			}
		}
	}
}

func cliPromptsFromMessages(req ChatRequest) (string, string) {
	var sysParts []string
	var convParts []string
	for _, m := range req.Messages {
		text := m.ContentString()
		if text == "" {
			continue
		}
		if m.Role == anyllm.RoleSystem {
			sysParts = append(sysParts, text)
		} else {
			convParts = append(convParts, fmt.Sprintf("%s: %s", strings.ToUpper(m.Role), text))
		}
	}
	return strings.Join(sysParts, "\n\n"), strings.Join(convParts, "\n\n")
}

func chatViaCLI(ctx context.Context, aiCfg config.AIConfig, pCfg config.ProviderConfig, req ChatRequest) (*anyllm.ChatCompletion, error) {
	sysPrompt, userPrompt := cliPromptsFromMessages(req)
	completer := CompleterFor(aiCfg, pCfg)
	// System messages go to stdin as instructions, never into process arguments (see ClaudeCLI).
	out, err := completer.Complete(ctx, sysPrompt, userPrompt, req.ResponseFormat != nil)
	if err != nil {
		return nil, err
	}
	return &anyllm.ChatCompletion{
		ID:    "cli-completion",
		Model: completer.ModelName(),
		Choices: []anyllm.Choice{{
			Index:        0,
			Message:      anyllm.Message{Role: anyllm.RoleAssistant, Content: out},
			FinishReason: anyllm.FinishReasonStop,
		}},
	}, nil
}

// ListModels queries available models when the provider implements anyllm.ModelLister.
// cfg.Endpoint is treated as untrusted here: the backend's API key is only attached for its
// official host. Prefer ListModelsFor, which takes the endpoint from config.json.
func ListModels(ctx context.Context, cfg config.ProviderConfig, extraOpts ...anyllm.Option) ([]anyllm.Model, error) {
	return listModels(ctx, canonicalProvider(cfg), false, "", extraOpts)
}

// ListModelsFor lists the models of backend (empty = agent) with endpoint and key from config.
func ListModelsFor(ctx context.Context, aiCfg config.AIConfig, backend string, extraOpts ...anyllm.Option) ([]anyllm.Model, error) {
	return listModels(ctx, ProviderForBackend(aiCfg, backend), true, "", extraOpts)
}

// ListModelsWithKey lists models for backend using an explicit unsaved API key (for interactive
// Settings probes before saving); when explicitKey is empty it behaves like ListModelsFor.
func ListModelsWithKey(ctx context.Context, aiCfg config.AIConfig, backend, explicitKey string, extraOpts ...anyllm.Option) ([]anyllm.Model, error) {
	return listModels(ctx, ProviderForBackend(aiCfg, backend), true, explicitKey, extraOpts)
}

func listModels(ctx context.Context, cfg config.ProviderConfig, trusted bool, explicitKey string, extraOpts []anyllm.Option) ([]anyllm.Model, error) {
	if IsCLIBackend(cfg.Backend) {
		return nil, fmt.Errorf("CLI backend %s does not expose model listing", CanonicalBackend(cfg.Backend))
	}
	p, spec, _, err := buildProviderWithKey(cfg, trusted, explicitKey, extraOpts)
	if err != nil {
		return nil, err
	}
	lister, ok := p.(anyllm.ModelLister)
	if !ok {
		return nil, fmt.Errorf("provider %s does not support listing models", spec.ID)
	}
	ctx, cancel := context.WithTimeout(ctx, listModelsTimeout)
	defer cancel()
	res, err := lister.ListModels(ctx)
	if err != nil {
		return nil, err
	}
	return res.Data, nil
}
