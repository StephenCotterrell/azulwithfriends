// Package coachexplain selects a short explanation from engine-authored facts.
package coachexplain

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/StephenCotterrell/azulwithfriends/internal/game"
)

const (
	Model           = "gpt-5.4-mini-2026-03-17"
	endpoint        = "https://api.openai.com/v1/responses"
	maxInputBytes   = 8192
	maxOutputTokens = 128
	maxReplyBytes   = 32 << 10
	maxFacts        = 6
	maxSelected     = 3
)

var (
	ErrUnavailable = errors.New("move explanation unavailable")
	ErrSpent       = errors.New("the single explanation attempt has been used")
)

// OneShot is constructed only for a manually armed local server. A dispatched
// request consumes the entire grant, even if its outcome cannot be determined.
type OneShot struct {
	key    string
	client *http.Client
	spent  atomic.Bool
}

// Available controls the optional button. Explain atomically claims the grant.
func (p *OneShot) Available() bool { return p != nil && p.client != nil && !p.spent.Load() }

func NewOneShot(key string) (*OneShot, error) {
	if key == "" || len(key) > 1024 || strings.IndexFunc(key, func(r rune) bool { return r < '!' || r > '~' }) >= 0 {
		return nil, ErrUnavailable
	}
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	return &OneShot{key: key, client: &http.Client{
		Timeout: 10 * time.Second,
		// One fresh TLS connection straight to the pinned host. Disable
		// redirects, proxy environment overrides and reused-connection retries.
		Transport: &http.Transport{
			Protocols: protocols, DisableKeepAlives: true, DisableCompression: true,
			MaxResponseHeaderBytes: 16 << 10,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

const instructions = "Coach a beginning Azul player about the draft they just made. The panel already displays comparison when supplied, otherwise played.score. Add a complementary detail about placement, score, or the first-player marker. Choose one to three supplied fact IDs in teaching order. Prefer a different fact from the one on screen. When the legal alternative has a useful trade-off, explain it with a concrete fact. Keep conditional scores at their stated horizon."

// Encode only these two fields, even if the engine later adds context to a fact.
// The handler obtains the facts from the server's replay of the staged move.
func requestBody(facts []game.StagedCoachFact) ([]byte, []string, error) {
	if len(facts) < 2 || len(facts) > maxFacts {
		return nil, nil, ErrUnavailable
	}
	type option struct {
		ID   string `json:"id"`
		Text string `json:"text"`
	}
	options := make([]option, 0, len(facts))
	ids := make([]string, 0, len(facts))
	for _, fact := range facts {
		switch fact.ID {
		case "played.placement", "played.score", "played.marker", "alternative.placement", "alternative.score", "comparison":
		default:
			return nil, nil, ErrUnavailable
		}
		if slices.Contains(ids, fact.ID) || strings.TrimSpace(fact.Text) == "" || len(fact.Text) > 512 ||
			!utf8.ValidString(fact.Text) || strings.IndexFunc(fact.Text, unicode.IsControl) >= 0 {
			return nil, nil, ErrUnavailable
		}
		ids = append(ids, fact.ID)
		options = append(options, option{fact.ID, fact.Text})
	}
	if !slices.Contains(ids, "played.placement") || !slices.Contains(ids, "played.score") {
		return nil, nil, ErrUnavailable
	}
	input, err := json.Marshal(options)
	if err != nil {
		return nil, nil, ErrUnavailable
	}
	body, err := json.Marshal(map[string]any{
		"model": Model, "store": false, "service_tier": "default",
		"reasoning": map[string]string{"effort": "none"}, "max_output_tokens": maxOutputTokens,
		"instructions": instructions, "input": string(input),
		"text": map[string]any{"format": map[string]any{
			"type": "json_schema", "name": "staged_move_explanation", "strict": true,
			"schema": map[string]any{
				"type": "object", "additionalProperties": false, "required": []string{"factIds"},
				"properties": map[string]any{"factIds": map[string]any{
					"type": "array", "minItems": 1, "maxItems": maxSelected,
					"items": map[string]any{"type": "string", "enum": ids},
				}},
			},
		}},
	})
	if err != nil || len(body) > maxInputBytes {
		return nil, nil, ErrUnavailable
	}
	return body, ids, nil
}

// Explain returns only verified IDs. The caller renders the original sentences.
func (p *OneShot) Explain(ctx context.Context, facts []game.StagedCoachFact) ([]string, error) {
	if p == nil || p.client == nil {
		return nil, ErrUnavailable
	}
	if p.spent.Load() {
		return nil, ErrSpent
	}
	body, options, err := requestBody(facts)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil || ctx.Err() != nil {
		return nil, ErrUnavailable
	}
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.key)
	if !p.spent.CompareAndSwap(false, true) {
		return nil, ErrSpent
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, ErrUnavailable
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxReplyBytes+1))
	if err != nil || len(raw) > maxReplyBytes {
		return nil, ErrUnavailable
	}
	return selectedFacts(raw, options)
}

func selectedFacts(raw []byte, options []string) ([]string, error) {
	var reply struct {
		Object, Model, Status string
		Error                 *json.RawMessage
		Incomplete            *json.RawMessage `json:"incomplete_details"`
		Output                []struct {
			Type, Role, Status string
			Content            []struct{ Type, Text string }
		}
	}
	if json.Unmarshal(raw, &reply) != nil || reply.Object != "response" || reply.Model != Model || reply.Status != "completed" ||
		reply.Error != nil || reply.Incomplete != nil {
		return nil, ErrUnavailable
	}
	if len(reply.Output) == 2 && reply.Output[0].Type == "reasoning" &&
		(reply.Output[0].Status == "" || reply.Output[0].Status == "completed") {
		reply.Output = reply.Output[1:]
	}
	if len(reply.Output) != 1 {
		return nil, ErrUnavailable
	}
	msg := reply.Output[0]
	if msg.Type != "message" || msg.Role != "assistant" || msg.Status != "completed" || len(msg.Content) != 1 || msg.Content[0].Type != "output_text" {
		return nil, ErrUnavailable
	}
	// Match the sole property exactly once. A struct decoder accepts duplicate
	// keys and case-insensitive aliases.
	d := json.NewDecoder(strings.NewReader(msg.Content[0].Text))
	open, err := d.Token()
	if err != nil || open != json.Delim('{') {
		return nil, ErrUnavailable
	}
	key, err := d.Token()
	var ids []string
	if err != nil || key != "factIds" || d.Decode(&ids) != nil || d.More() || len(ids) < 1 || len(ids) > maxSelected {
		return nil, ErrUnavailable
	}
	closeToken, err := d.Token()
	if err != nil || closeToken != json.Delim('}') {
		return nil, ErrUnavailable
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, ErrUnavailable
	}
	for i, id := range ids {
		if !slices.Contains(options, id) || slices.Contains(ids[:i], id) {
			return nil, ErrUnavailable
		}
	}
	return ids, nil
}
