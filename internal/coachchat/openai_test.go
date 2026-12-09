package coachchat

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

type mockOpenAITransport func(*http.Request) (*http.Response, error)

func (f mockOpenAITransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

const testProviderKey = "mock-provider-key"

var providerFacts = []Fact{{"played.placement", "Take one red tile for line 1."}, {"played.score", "This would add one wall point."}}

func mockOpenAI(t *testing.T, transport mockOpenAITransport) *OpenAI {
	t.Helper()
	p, err := NewOpenAI(testProviderKey)
	if err != nil {
		t.Fatal(err)
	}
	p.client.Transport = transport
	return p
}

func completedEnvelope(selection string) string {
	quoted, _ := json.Marshal(selection)
	return `{"object":"response","id":"resp_example","model":"` + OpenAIModel + `","status":"completed","error":null,"incomplete_details":null,"output":[{"id":"msg_example","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","annotations":[],"text":` + string(quoted) + `}]}]}`
}

func okEnvelope(body string) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}
}

func TestOpenAIConfiguration(t *testing.T) {
	for _, key := range []string{"", " ", "mock key", "mock\nkey", strings.Repeat("x", 1025)} {
		p, err := NewOpenAI(key)
		if err == nil || p != nil || (key != "" && key != " " && strings.Contains(err.Error(), key)) {
			t.Error("invalid credential was accepted or reflected")
		}
	}
}

func TestOpenAIStatelessSelection(t *testing.T) {
	const question = floorQuestion
	calls := 0
	p := mockOpenAI(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "POST" || r.URL.String() != "https://api.openai.com/v1/responses" || r.GetBody != nil ||
			r.Header.Get("Authorization") != "Bearer "+testProviderKey || r.Header.Get("Content-Type") != "application/json" {
			t.Fatal("request destination, credentials or replay policy changed")
		}
		if _, ok := r.Context().Deadline(); !ok {
			t.Fatal("request has no deadline")
		}
		raw, err := io.ReadAll(r.Body)
		r.Body.Close()
		if err != nil || len(raw) > maxOpenAIRequestBytes || strings.Contains(string(raw), testProviderKey) {
			t.Fatal("unexpected payload size or credential in model input")
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		keys := []string{"model", "service_tier", "reasoning", "max_output_tokens", "store", "instructions", "input", "text"}
		if len(keys) != len(fields) {
			t.Fatal("request contained missing or additional fields")
		}
		for _, k := range keys {
			if _, ok := fields[k]; !ok {
				t.Errorf("missing %s", k)
			}
		}
		if string(fields["model"]) != `"gpt-5.4-mini-2026-03-17"` || string(fields["service_tier"]) != `"default"` ||
			string(fields["reasoning"]) != `{"effort":"none"}` || string(fields["max_output_tokens"]) != "128" || string(fields["store"]) != "false" {
			t.Fatal("expected fixed provider settings")
		}
		var instructions, input string
		if json.Unmarshal(fields["instructions"], &instructions) != nil || instructions != selectInstructions ||
			json.Unmarshal(fields["input"], &input) != nil {
			t.Fatal("expected isolated instructions and player data")
		}
		var data struct {
			Question string
			Facts    []Fact
		}
		decoder := json.NewDecoder(strings.NewReader(input))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&data) != nil || data.Question != question || !reflect.DeepEqual(data.Facts, providerFacts) {
			t.Fatal("expected only question and original engine facts")
		}
		var format struct {
			Format struct {
				Name   string
				Type   string
				Strict bool
				Schema struct {
					Type                 string
					AdditionalProperties *bool
					Required             []string
					Properties           map[string]struct {
						Type     string
						MaxItems int
						Items    struct {
							Type string
							Enum []string
						}
					}
				}
			}
		}
		if json.Unmarshal(fields["text"], &format) != nil {
			t.Fatal("missing output format")
		}
		f := format.Format
		s := f.Schema
		prop := s.Properties["factIds"]
		if f.Name == "" || f.Type != "json_schema" || !f.Strict || s.Type != "object" || s.AdditionalProperties == nil ||
			*s.AdditionalProperties || !slices.Equal(s.Required, []string{"factIds"}) || len(s.Properties) != 1 ||
			prop.Type != "array" || prop.MaxItems != MaxSelectedFacts || prop.Items.Type != "string" ||
			!slices.Equal(prop.Items.Enum, []string{"played.placement", "played.score"}) {
			t.Fatal("expected strict schema constrained to the supplied IDs")
		}
		return okEnvelope(completedEnvelope(`{"factIds":["played.score","played.placement"]}`)), nil
	})
	selected, err := p.Select(context.Background(), question, providerFacts)
	if err != nil || !slices.Equal(selected.FactIDs, []string{"played.score", "played.placement"}) || calls != 1 || p.client.Timeout != 10*time.Second {
		t.Fatalf("selection = %+v, err = %v, attempts = %d", selected, err, calls)
	}
}

func TestOpenAIResponseValidation(t *testing.T) {
	valid := completedEnvelope(`{"factIds":[]}`)
	cases := map[string]string{
		"bad envelope":          `{"status":"completed"}`,
		"bad json":              valid + "!",
		"not a response":        strings.Replace(valid, `"object":"response"`, `"object":"other"`, 1),
		"incomplete":            strings.Replace(valid, `"status":"completed"`, `"status":"incomplete"`, 1),
		"reported error":        strings.Replace(valid, `"error":null`, `"error":{"message":"sensitive"}`, 1),
		"incomplete details":    strings.Replace(valid, `"incomplete_details":null`, `"incomplete_details":{"reason":"max_output_tokens"}`, 1),
		"missing output":        strings.Replace(valid, `"output":`, `"other":`, 1),
		"extra tool":            strings.Replace(valid, `"output":[`, `"output":[{"type":"function_call"},`, 1),
		"extra message":         strings.Replace(valid, `"output":[`, `"output":[{"type":"message"},`, 1),
		"partial reasoning":     strings.Replace(valid, `"output":[`, `"output":[{"type":"reasoning","status":"incomplete"},`, 1),
		"wrong model":           strings.Replace(valid, OpenAIModel, "different-model", 1),
		"wrong role":            strings.Replace(valid, `"role":"assistant"`, `"role":"user"`, 1),
		"unfinished message":    strings.Replace(valid, `"role":"assistant","status":"completed"`, `"role":"assistant","status":"in_progress"`, 1),
		"refusal":               strings.Replace(valid, `"type":"output_text"`, `"type":"refusal"`, 1),
		"extra content":         strings.Replace(valid, `"content":[`, `"content":[{"type":"refusal"},`, 1),
		"extra property":        completedEnvelope(`{"factIds":[],"answer":"sensitive"}`),
		"duplicate property":    completedEnvelope(`{"factIds":["played.score"],"factIds":[]}`),
		"case changed":          completedEnvelope(`{"FactIDs":[]}`),
		"wrong type":            completedEnvelope(`{"factIds":"played.score"}`),
		"missing property":      completedEnvelope(`{}`),
		"null":                  completedEnvelope(`{"factIds":null}`),
		"trailing selection":    completedEnvelope(`{"factIds":[]} {}`),
		"unknown id":            completedEnvelope(`{"factIds":["sensitive"]}`),
		"same id twice":         completedEnvelope(`{"factIds":["played.score","played.score"]}`),
		"too many ids":          completedEnvelope(`{"factIds":["a","b","c","d"]}`),
		"arbitrary prose":       completedEnvelope("sensitive"),
		"over response maximum": valid + strings.Repeat(" ", maxOpenAIReplyBytes+1),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			calls := 0
			p := mockOpenAI(t, func(*http.Request) (*http.Response, error) {
				calls++
				return okEnvelope(body), nil
			})
			selected, err := p.Select(context.Background(), floorQuestion, providerFacts)
			if selected.FactIDs != nil || err != errProviderResponse || calls != 1 {
				t.Fatalf("accepted output or failed to handle provider reply: err = %v, attempts = %d", err, calls)
			}
		})
	}
	p := mockOpenAI(t, func(*http.Request) (*http.Response, error) { return okEnvelope(valid), nil })
	selected, err := p.Select(context.Background(), floorQuestion, providerFacts)
	if err != nil || selected.FactIDs == nil || len(selected.FactIDs) != 0 {
		t.Fatal("explicit empty evidence selection must succeed")
	}
	withReasoning := strings.Replace(completedEnvelope(`{"factIds":["played.placement"]}`), `"output":[`,
		`"output":[{"type":"reasoning","summary":[{"type":"summary_text","text":"private reasoning"}]},`, 1)
	p = mockOpenAI(t, func(*http.Request) (*http.Response, error) { return okEnvelope(withReasoning), nil })
	selected, err = p.Select(context.Background(), floorQuestion, providerFacts)
	if err != nil || !slices.Equal(selected.FactIDs, []string{"played.placement"}) {
		t.Fatal("response with reasoning metadata must yield just the assistant's selection")
	}
}

func TestOpenAIRejectsOversizedOrInvalidInputBeforeDispatch(t *testing.T) {
	p := mockOpenAI(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("invalid input reached provider")
		return nil, nil
	})
	for _, input := range []struct {
		q string
		f []Fact
	}{
		{"   ", providerFacts}, {strings.Repeat("q", 2049), providerFacts}, {string([]byte{0xff}), providerFacts},
		{strings.Repeat("<", 2048), providerFacts}, {floorQuestion, nil}, {floorQuestion, make([]Fact, MaxFacts+1)},
		{floorQuestion, []Fact{{"played.score", strings.Repeat("q", MaxFactBytes+1)}}}, {floorQuestion, []Fact{providerFacts[0], providerFacts[0]}},
		{floorQuestion, []Fact{{"played.score", "visit example.test"}}}, {"What happens to my floor?", providerFacts}, {markerQuestion, providerFacts},
	} {
		if _, err := p.Select(context.Background(), input.q, input.f); err != errProviderInput {
			t.Fatalf("invalid input: err = %v", err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := p.Select(ctx, "why", providerFacts); !errors.Is(err, context.Canceled) {
		t.Fatalf("before dispatch: err = %v", err)
	}
}

func TestOpenAIStopsReadingOversizedReply(t *testing.T) {
	body := strings.NewReader(strings.Repeat("x", 2*maxOpenAIReplyBytes))
	p := mockOpenAI(t, func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(body)}, nil
	})
	_, err := p.Select(context.Background(), floorQuestion, providerFacts)
	if err != errProviderResponse || body.Len() != maxOpenAIReplyBytes-1 {
		t.Fatalf("oversized response: err = %v, remaining bytes = %d", err, body.Len())
	}
}

func TestOpenAIStopsAfterFirstExchange(t *testing.T) {
	for _, code := range []int{302, 307, 308, 400, 401, 402, 408, 429, 500, 503} {
		calls := 0
		p := mockOpenAI(t, func(r *http.Request) (*http.Response, error) {
			calls++
			if calls > 1 {
				t.Fatal("redirect or retry attempted")
			}
			return &http.Response{
				StatusCode: code,
				Header:     http.Header{"Location": []string{"https://example.invalid/elsewhere"}, "Retry-After": []string{"0"}},
				Body:       io.NopCloser(strings.NewReader("sensitive provider details")),
			}, nil
		})
		want := errProviderResponse
		if code == 408 || code >= 500 {
			want = ErrProviderUncertain
		}
		if _, err := p.Select(context.Background(), floorQuestion, providerFacts); err != want || calls != 1 {
			t.Fatalf("HTTP %d: err = %v; attempts = %d", code, err, calls)
		}
	}
	for _, interrupted := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		calls := 0
		p := mockOpenAI(t, func(r *http.Request) (*http.Response, error) {
			calls++
			if interrupted {
				cancel()
				<-r.Context().Done()
				return nil, r.Context().Err()
			}
			return nil, errors.New("sensitive transport details")
		})
		_, err := p.Select(ctx, floorQuestion, providerFacts)
		cancel()
		if err != ErrProviderUncertain || calls != 1 {
			t.Fatalf("interrupted=%t: err = %v; attempts = %d", interrupted, err, calls)
		}
	}
	p := mockOpenAI(t, func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(iotest.ErrReader(io.ErrUnexpectedEOF))}, nil
	})
	if _, err := p.Select(context.Background(), floorQuestion, providerFacts); err != ErrProviderUncertain {
		t.Fatal("interrupted success body must leave the reservation unresolved")
	}
}
