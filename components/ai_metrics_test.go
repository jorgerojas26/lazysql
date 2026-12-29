package components

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"

	"github.com/jorgerojas26/lazysql/app"
	"github.com/jorgerojas26/lazysql/internal/ai"
)

func TestAIContextUsageSummaryIsConciseAndDistinguishesEstimates(t *testing.T) {
	session := newAILayoutSession(t)
	request := session.makeRequest("Include email")
	request.HistoryTruncated = true
	request.History = []ai.ChatMessage{{Role: "user", Text: strings.Repeat("old", 15000)}, {Role: "assistant", SQL: "SELECT 1;"}, {Role: "user", Text: "Latest"}, {Role: "assistant", SQL: "SELECT id FROM users;"}}
	session.nextContext = ai.MeasureContext("unknown-model", request)
	session.lastMetrics = ai.RequestMetrics{Complete: true, WireBytes: 1234, Usage: ai.Usage{Input: 100, Output: 20, Cached: 80, InputKnown: true, OutputKnown: true, CachedKnown: true}}
	session.metricTotals = aiMetricTotals{Calls: 4, Reports: 2, Input: 200, Output: 40, Cached: 160, InputKnown: true, OutputKnown: true, CachedKnown: true}
	session.refreshContext()
	meter := session.contextMeter.GetText(false)
	detail := session.contextDetails.GetText(false)
	for _, text := range []string{"~", "history trimmed"} {
		if !strings.Contains(meter, text) {
			t.Fatalf("context indicator omitted %q: %s", text, meter)
		}
	}
	for _, text := range []string{"Estimated context: ~", "Input: 100 tokens", "Output: 20 tokens", "Cached input: 80 tokens", "Session (2/4 requests reported)", "Input: 200 tokens"} {
		if !strings.Contains(detail, text) {
			t.Fatalf("context details omitted %q: %s", text, detail)
		}
	}
	for _, removed := range []string{"bytes", "Estimate method", "First SQL", "Turn elapsed", "Schema tools", "Counting never", "Encoding / discovery"} {
		if strings.Contains(detail, removed) {
			t.Fatalf("usage summary still contains diagnostics: %q", removed)
		}
	}
	if strings.Count(detail, "\n") > 12 {
		t.Fatalf("usage summary is too long: %s", detail)
	}
	if strings.Contains(meter, "%") {
		t.Fatal("unknown model limit was shown as a percentage")
	}
	session.selectedModel.ContextWindow = 128000
	session.refreshContext()
	if !strings.Contains(session.contextMeter.GetText(false), "/128k") || !strings.Contains(session.contextDetails.GetText(false), "/128k") {
		t.Fatal("known model limit is not distinguished from input estimate")
	}
	session.capture(tcell.NewEventKey(tcell.KeyCtrlK, 0, tcell.ModNone))
	if name, _ := session.content.GetFrontPage(); name != "context" || app.App.GetFocus() != session.contextDetails {
		t.Fatal("Ctrl+K did not open context details")
	}
	session.capture(tcell.NewEventKey(tcell.KeyCtrlK, 0, tcell.ModNone))
	if name, _ := session.content.GetFrontPage(); name != "chat" || app.App.GetFocus() != session.input {
		t.Fatal("Ctrl+K did not return to chat")
	}
}

func TestAIContextMeterUsesActiveRequestWithoutLosingNextDraft(t *testing.T) {
	session := newAILayoutSession(t)
	session.nextContext = ai.ContextSize{Bytes: 1000, Tokens: 250}
	session.currentMetrics = ai.RequestMetrics{Round: 2, Context: ai.ContextSize{Bytes: 4000, Tokens: 1000}}
	session.busy = true
	session.refreshContext()
	if !strings.Contains(session.contextMeter.GetText(false), "~1.0k tokens") {
		t.Fatalf("wrong active context: %s", session.contextMeter.GetText(false))
	}
	session.busy = false
	session.refreshContext()
	if !strings.Contains(session.contextMeter.GetText(false), "~250 tokens") {
		t.Fatal("idle context did not return to next request")
	}
}

func TestAIContextMeterShowsModelPercentageAndWindow(t *testing.T) {
	session := newAILayoutSession(t)
	session.selectedModel.ContextWindow = 500000
	session.nextContext = ai.ContextSize{Bytes: 120000, Tokens: 25000}
	session.refreshContext()
	if text := session.contextMeter.GetText(false); text != "5%/500k" {
		t.Fatalf("context meter: %q", text)
	}
	session.nextContext.Tokens = 450000
	session.refreshContext()
	if text := session.contextMeter.GetText(false); text != "90%/500k" {
		t.Fatalf("context meter near model limit: %q", text)
	}
	if strings.Contains(session.contextDetails.GetText(false), "96000") {
		t.Fatal("details still show a byte limit")
	}
}

func TestAIClarificationReplyUsesConversationHistory(t *testing.T) {
	session := newAILayoutSession(t)
	session.appendMessage(ai.ChatMessage{Role: "user", Text: "Find active users"})
	session.appendMessage(ai.ChatMessage{Role: "assistant", Text: "What counts as active?"})
	request := session.makeRequest("Logged in during the last month")
	if request.Prompt != "Logged in during the last month" || len(request.History) != 2 || request.History[0].Text != "Find active users" || request.History[1].Text != "What counts as active?" {
		t.Fatalf("clarification lost its conversation: %+v", request)
	}
	encoded, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "clarification_question") || strings.Contains(string(encoded), "clarification_answer") {
		t.Fatal("clarification was duplicated outside conversation history")
	}
}

func TestAINoticesAreShownButNotResentToTheModel(t *testing.T) {
	session := newAILayoutSession(t)
	session.appendMessage(ai.ChatMessage{Role: "user", Text: "Find active users"})
	session.showNotice("Generation stopped.", false)
	session.showNotice("OpenCode Go authentication failed; check your subscription API key", true)
	session.appendMessage(ai.ChatMessage{Role: "assistant", SQL: "SELECT 1;"})
	request := session.makeRequest("Run it again")
	if len(request.History) != 2 || request.History[0].Text != "Find active users" || request.History[1].SQL != "SELECT 1;" {
		t.Fatalf("notices entered request history: %+v", request.History)
	}
	encoded, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "Generation stopped.") || strings.Contains(string(encoded), "authentication failed") {
		t.Fatal("notices were serialized into the model request")
	}
	if len(session.history) != 4 {
		t.Fatal("notices disappeared from the transcript")
	}
}

func TestAIContextIsMeasuredOnDemand(t *testing.T) {
	session := newAILayoutSession(t)
	session.measureContext()
	before := session.nextContext
	session.input.SetText(strings.Repeat("long draft ", 1000))
	if session.nextContext.Bytes != before.Bytes {
		t.Fatal("typing measured context eagerly")
	}
	session.toggleContext()
	if session.nextContext.Bytes <= before.Bytes {
		t.Fatal("opening Context did not measure the latest draft")
	}
}
