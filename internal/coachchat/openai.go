package coachchat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/coachexplain"
)

const (
	OpenAIModel           = coachexplain.Model
	responsesEndpoint     = "https://api.openai.com/v1/responses"
	maxOpenAIRequestBytes = 8192
	maxOpenAIReplyBytes   = 32 << 10
	maxOpenAIOutputTokens = 128
	openAITimeout         = 10 * time.Second
)

var (
	// ErrProviderUncertain means dispatch was attempted and no definitive
	// response was received. The caller must retain the reservation for reconciliation.
	ErrProviderUncertain = errors.New("coaching provider outcome unknown")
	errProviderResponse  = errors.New("coaching provider response unavailable")
	errProviderInput     = errors.New("invalid coaching question or evidence")
)

type OpenAI struct {
	apiKey string
	client *http.Client
}

// NewOpenAI only supports the fixed model pin. Changing model or service tier
// requires a review of the request envelope and the operator's spend ceiling.
func NewOpenAI(apiKey string) (*OpenAI, error) {
	if len(apiKey) == 0 || len(apiKey) > 1024 || strings.IndexFunc(apiKey, func(r rune) bool {
		return r < '!' || r > '~'
	}) >= 0 {
		return nil, errors.New("invalid coaching provider configuration")
	}
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	return &OpenAI{
		apiKey: apiKey,
		client: &http.Client{
			Timeout:       openAITimeout,
			Transport:     &http.Transport{Protocols: protocols, DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 16 << 10},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

const selectInstructions = "Answer the selected topic about a proposed Azul draft using only the supplied facts. Return up to three distinct fact IDs in reading order. Prefer a concrete consequence; for a comparison relate both legal choices. Keep projected scores conditional. If the facts cannot answer the topic, return an empty array. Do not infer future moves or hidden tiles."

func encodeQuestion(question string, facts []Fact) ([]byte, error) {
	if !validFacts(facts) {
		return nil, errProviderInput
	}
	ids := make([]string, 0, len(facts))
	for _, fact := range facts {
		ids = append(ids, fact.ID)
	}
	input, err := json.Marshal(struct {
		Question string `json:"question"`
		Facts    []Fact `json:"facts"`
	}{question, facts})
	if err != nil {
		return nil, errProviderInput
	}
	idList := map[string]any{
		"type": "array", "maxItems": MaxSelectedFacts,
		"items": map[string]any{"type": "string", "enum": ids},
	}
	format := map[string]any{
		"type": "json_schema", "name": "azul_fact_selection", "strict": true,
		"schema": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"factIds"},
			"properties": map[string]any{"factIds": idList},
		},
	}
	payload, err := json.Marshal(map[string]any{
		"model": OpenAIModel, "service_tier": "default", "store": false,
		"reasoning": map[string]string{"effort": "none"}, "max_output_tokens": maxOpenAIOutputTokens,
		"instructions": selectInstructions, "input": string(input), "text": map[string]any{"format": format},
	})
	if err != nil || len(payload) > maxOpenAIRequestBytes {
		return nil, errProviderInput
	}
	return payload, nil
}

func (p *OpenAI) Select(ctx context.Context, question string, facts []Fact) (Selection, error) {
	if err := ctx.Err(); err != nil {
		return Selection{}, err
	}
	if p == nil || p.client == nil || !validFacts(facts) {
		return Selection{}, errProviderInput
	}
	facts = QuestionFacts(question, facts)
	body, err := encodeQuestion(question, facts)
	if err != nil {
		return Selection{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, responsesEndpoint, bytes.NewReader(body))
	if err != nil {
		return Selection{}, errProviderInput
	}
	req.GetBody = nil // The paid POST must not be replayed.
	req.Header.Set("Authorization", "Bearer "+p.apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return Selection{}, ErrProviderUncertain
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode >= 500 {
		return Selection{}, ErrProviderUncertain
	}
	if resp.StatusCode != http.StatusOK {
		return Selection{}, errProviderResponse
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxOpenAIReplyBytes+1))
	if err != nil {
		return Selection{}, ErrProviderUncertain
	}
	if len(data) > maxOpenAIReplyBytes {
		return Selection{}, errProviderResponse
	}
	selected, err := parseCompletedSelection(data)
	if err != nil {
		return Selection{}, err
	}
	if _, err := RenderAnswer(facts, selected); err != nil {
		return Selection{}, errProviderResponse
	}
	return selected, nil
}

func parseCompletedSelection(data []byte) (Selection, error) {
	var response struct {
		Object, Model     string
		Status            string
		Error             *json.RawMessage
		IncompleteDetails *json.RawMessage `json:"incomplete_details"`
		Output            []struct {
			Type    string
			Role    string
			Status  string
			Content []struct {
				Type string
				Text string
			}
		}
	}
	if json.Unmarshal(data, &response) != nil || response.Object != "response" || response.Model != OpenAIModel || response.Status != "completed" ||
		response.Error != nil || response.IncompleteDetails != nil {
		return Selection{}, errProviderResponse
	}
	// Responses reasoning models may include a reasoning item before the
	// assistant's message. Its contents are never used or returned.
	if len(response.Output) == 2 && response.Output[0].Type == "reasoning" &&
		(response.Output[0].Status == "" || response.Output[0].Status == "completed") {
		response.Output = response.Output[1:]
	}
	if len(response.Output) != 1 {
		return Selection{}, errProviderResponse
	}
	message := response.Output[0]
	if message.Type != "message" || message.Role != "assistant" || message.Status != "completed" || len(message.Content) != 1 || message.Content[0].Type != "output_text" {
		return Selection{}, errProviderResponse
	}

	// Read the one required property exactly once. Decoding into a struct
	// would silently accept duplicate or case-insensitively matched keys.
	decoder := json.NewDecoder(strings.NewReader(message.Content[0].Text))
	open, err := decoder.Token()
	if err != nil || open != json.Delim('{') {
		return Selection{}, errProviderResponse
	}
	field, err := decoder.Token()
	var selected Selection
	if err != nil || field != "factIds" || decoder.Decode(&selected.FactIDs) != nil || selected.FactIDs == nil {
		return Selection{}, errProviderResponse
	}
	closeObject, err := decoder.Token()
	if err != nil || closeObject != json.Delim('}') {
		return Selection{}, errProviderResponse
	}
	if _, err := decoder.Token(); err != io.EOF {
		return Selection{}, errProviderResponse
	}
	return selected, nil
}
