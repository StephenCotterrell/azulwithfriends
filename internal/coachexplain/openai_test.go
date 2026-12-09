package coachexplain

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/game"
)

var testFacts = []game.StagedCoachFact{
	{ID: "lesson.floor", Text: "Keeping one red tile off the floor avoids the second floor space."},
	{ID: "lesson.wall", Text: "Filling line 3 would put a red tile next to a tile already on the wall."},
	{ID: "lesson.score", Text: "If the round scored now, the full line would add two wall points."},
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func mockProvider(t *testing.T, send roundTripFunc) *OneShot {
	t.Helper()
	p, err := NewOneShot("test-only")
	if err != nil {
		t.Fatal(err)
	}
	p.client.Transport = send
	return p
}

func envelope(selection string) string {
	s, _ := json.Marshal(selection)
	return `{"object":"response","status":"completed","model":"` + Model + `","output":[{"type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":` + string(s) + `}]}]}`
}

func reply(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}
}

func TestOneShotRequestAndSelection(t *testing.T) {
	p := mockProvider(t, func(r *http.Request) (*http.Response, error) {
		if r.Method != "POST" || r.URL.String() != endpoint || r.GetBody != nil ||
			r.Header.Get("Authorization") != "Bearer test-only" || r.Header.Get("Content-Type") != "application/json" {
			t.Fatal("unexpected destination, header, or replayable request")
		}
		if _, set := r.Context().Deadline(); !set {
			t.Fatal("missing request deadline")
		}
		b, err := io.ReadAll(r.Body)
		r.Body.Close()
		if err != nil || len(b) > maxInputBytes || strings.Contains(string(b), "test-only") {
			t.Fatal("unexpected wire payload")
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(b, &fields); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"model", "store", "service_tier", "max_output_tokens", "reasoning", "instructions", "input", "text"} {
			if _, ok := fields[key]; !ok {
				t.Fatalf("missing %s", key)
			}
		}
		if len(fields) != 8 || string(fields["model"]) != `"`+Model+`"` || string(fields["store"]) != "false" ||
			string(fields["service_tier"]) != `"default"` || string(fields["max_output_tokens"]) != "128" ||
			string(fields["reasoning"]) != `{"effort":"none"}` {
			t.Fatal("unexpected settings, tools or extra context")
		}
		var input string
		var projected []map[string]string
		if json.Unmarshal(fields["input"], &input) != nil || json.Unmarshal([]byte(input), &projected) != nil || len(projected) != len(testFacts) {
			t.Fatal("missing public evidence")
		}
		for i, f := range testFacts {
			if !reflect.DeepEqual(projected[i], map[string]string{"id": f.ID, "text": f.Text}) {
				t.Fatal("model received other context")
			}
		}
		var output struct {
			Format struct {
				Type, Name string
				Strict     bool
				Schema     struct {
					AdditionalProperties *bool
					Required             []string
					Properties           map[string]struct {
						Type string
						Enum []string
					}
				}
			}
		}
		if json.Unmarshal(fields["text"], &output) != nil {
			t.Fatal("invalid schema")
		}
		schema := output.Format.Schema
		prop := schema.Properties["factId"]
		if !output.Format.Strict || output.Format.Type != "json_schema" || schema.AdditionalProperties == nil || *schema.AdditionalProperties ||
			len(schema.Properties) != 1 || !slices.Equal(schema.Required, []string{"factId"}) || prop.Type != "string" ||
			!slices.Equal(prop.Enum, []string{"lesson.floor", "lesson.wall", "lesson.score"}) {
			t.Fatal("output schema permits an unsupported result")
		}
		return reply(200, envelope(`{"factId":"lesson.wall"}`)), nil
	})
	selected, err := p.Explain(t.Context(), testFacts)
	if err != nil || !slices.Equal(selected, []string{"lesson.wall"}) || p.client.Timeout != 10*time.Second {
		t.Fatalf("selection = %v, err = %v", selected, err)
	}
	if _, err := p.Explain(t.Context(), testFacts); err != ErrSpent {
		t.Fatal("second attempt allowed")
	}
}

func TestOutputRejectsUnsupportedClaims(t *testing.T) {
	options := []string{"lesson.floor", "lesson.wall"}
	valid := envelope(`{"factId":"lesson.floor"}`)
	for _, data := range []string{
		"", strings.Replace(valid, Model, "different", 1), strings.Replace(valid, "completed", "incomplete", 1),
		strings.Replace(valid, "output_text", "refusal", 1), strings.Replace(valid, "message", "function_call", 1),
		envelope(`{"factId":"lesson.score"}`), // Valid lesson ID, absent from this draft.
		envelope(`{"factId":"comparison"}`), envelope(`{"factIds":["played.score"]}`),
		envelope(`{"factIds":["lesson.floor"]}`), envelope(`{"factId":["lesson.floor","lesson.wall"]}`),
		envelope(`{"factId":"lesson.floor","prose":"invented"}`), envelope(`{"FactId":"lesson.floor"}`),
		envelope(`{"factId":"lesson.floor","factId":"lesson.floor"}`),
		envelope(`{"factId":"lesson.floor","factId":"lesson.wall"}`),
		envelope(`{"factId":"lesson.floor"} {}`), envelope(`{"factId":null}`), envelope(`{}`),
		envelope(`{"factId":"The red tile would reach the wall."}`), envelope(`plain prose`),
	} {
		if _, err := selectedFacts([]byte(data), options); err != ErrUnavailable {
			t.Fatalf("accepted invalid response: %v", err)
		}
	}
}

func TestTwoLessonOptions(t *testing.T) {
	for _, selected := range []string{"lesson.floor", "lesson.score", "lesson.wall"} {
		p := mockProvider(t, func(*http.Request) (*http.Response, error) {
			return reply(200, envelope(`{"factId":"`+selected+`"}`)), nil
		})
		got, err := p.Explain(t.Context(), []game.StagedCoachFact{testFacts[0], testFacts[2]})
		if selected == "lesson.wall" {
			if err != ErrUnavailable || got != nil || p.Available() {
				t.Fatal("accepted a lesson absent from this draft or replenished the attempt")
			}
		} else if err != nil || !slices.Equal(got, []string{selected}) {
			t.Fatalf("selecting %s returned %v, %v", selected, got, err)
		}
	}
}

func TestFailureSpendsAttemptWithoutReplay(t *testing.T) {
	for _, status := range []int{302, 307, 308, 401, 429, 500, 503} {
		var calls int
		p := mockProvider(t, func(*http.Request) (*http.Response, error) {
			calls++
			r := reply(status, "private untrusted error")
			r.Header = http.Header{"Location": []string{"https://elsewhere.invalid/redirect"}, "Retry-After": []string{"0"}}
			return r, nil
		})
		if _, err := p.Explain(t.Context(), testFacts); err != ErrUnavailable {
			t.Fatalf("HTTP %d: err=%v", status, err)
		}
		if _, err := p.Explain(t.Context(), testFacts); err != ErrSpent || calls != 1 {
			t.Fatalf("HTTP %d: calls=%d, err=%v", status, calls, err)
		}
	}
	for _, send := range []roundTripFunc{
		func(*http.Request) (*http.Response, error) { return nil, errors.New("private transport error") },
		func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(iotest.ErrReader(io.ErrUnexpectedEOF))}, nil
		},
		func(*http.Request) (*http.Response, error) {
			return reply(200, strings.Repeat("x", maxReplyBytes+1)), nil
		},
		func(*http.Request) (*http.Response, error) { return reply(200, `{"error":"private"}`), nil },
		func(*http.Request) (*http.Response, error) {
			return reply(200, envelope(`{"factIds":["comparison"]}`)), nil
		},
	} {
		p := mockProvider(t, send)
		if _, err := p.Explain(t.Context(), testFacts); err != ErrUnavailable {
			t.Fatal("leaked or accepted bad provider reply")
		}
		if _, err := p.Explain(t.Context(), testFacts); err != ErrSpent {
			t.Fatal("failed attempt replenished")
		}
	}
}

func TestSingleConcurrentDispatch(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	p := mockProvider(t, func(*http.Request) (*http.Response, error) {
		if calls.Add(1) != 1 {
			return nil, errors.New("duplicate")
		}
		close(started)
		<-release
		return reply(200, envelope(`{"factId":"lesson.floor"}`)), nil
	})
	done := make(chan error, 1)
	if !p.Available() {
		t.Fatal("missing initial grant")
	}
	go func() {
		_, err := p.Explain(t.Context(), testFacts)
		done <- err
	}()
	<-started
	availableInFlight := p.Available()
	_, duplicate := p.Explain(t.Context(), testFacts)
	close(release)
	if err := <-done; err != nil || duplicate != ErrSpent || calls.Load() != 1 || availableInFlight || p.Available() {
		t.Fatal("concurrent reservation or successful completion failed")
	}
}

func TestMalformedInputAndCancellationDoNotDispatch(t *testing.T) {
	p := mockProvider(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("invalid local input reached transport")
		return nil, nil
	})
	for _, facts := range [][]game.StagedCoachFact{
		nil, testFacts[:1], {testFacts[0], testFacts[0]},
		{testFacts[0], testFacts[1], testFacts[2], testFacts[0]},
		{testFacts[0], {ID: "lesson.floor", Text: testFacts[1].Text}},
		{testFacts[0], {ID: "lesson.wall", Text: testFacts[0].Text}},
		{testFacts[0], {ID: "lesson.wall", Text: strings.ReplaceAll(strings.ToUpper(testFacts[0].Text), " ", "  ")}},
		{testFacts[0], {ID: "roomId", Text: "identifier"}},
		{testFacts[0], {ID: "comparison", Text: testFacts[1].Text}},
		{testFacts[0], {ID: "played.placement", Text: testFacts[1].Text}},
		{testFacts[0], {ID: "lesson.score", Text: strings.Repeat("x", 513)}},
		{testFacts[0], {ID: "lesson.score", Text: "hidden\nline"}},
		{testFacts[0], {ID: "lesson.score", Text: testFacts[0].Text + "\u200b"}},
		{testFacts[0], {ID: "lesson.score", Text: string([]byte{0xff})}},
		{testFacts[0], {ID: "lesson.score", Text: "   "}},
		{{ID: "lesson.floor", Text: strings.Repeat("<", 512)}, {ID: "lesson.wall", Text: strings.Repeat(">", 512)}, {ID: "lesson.score", Text: strings.Repeat("&", 512)}},
	} {
		if _, err := p.Explain(t.Context(), facts); err != ErrUnavailable || !p.Available() {
			t.Fatal("invalid evidence consumed grant")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := p.Explain(ctx, testFacts); err != ErrUnavailable || !p.Available() {
		t.Fatal("consumed grant before dispatch")
	}
	for _, key := range []string{"", " has space", "control\nvalue", strings.Repeat("k", 1025)} {
		if _, err := NewOneShot(key); err != ErrUnavailable {
			t.Fatal("malformed secret accepted or disclosed")
		}
	}
}
