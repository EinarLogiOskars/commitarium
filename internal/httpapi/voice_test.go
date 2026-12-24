package httpapi

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func sayThrough(t *testing.T, voice string, body string) *httptest.ResponseRecorder {
	t.Helper()
	was := voiceURL
	voiceURL = func() string { return voice }
	t.Cleanup(func() { voiceURL = was })
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/voice/speech", strings.NewReader(body))
	(&API{}).speechHandler(recorder, request)
	return recorder
}

// The server's voice says a sentence, and its audio goes back as it came.
func TestSpeechComesFromTheServersVoice(t *testing.T) {
	var asked string
	voice := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		said, _ := io.ReadAll(r.Body)
		asked = r.URL.Path + " " + string(said)
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write([]byte("RIFFaudio"))
	}))
	defer voice.Close()
	recorder := sayThrough(t, voice.URL, `{"text": " Hi Einar. "}`)
	if recorder.Code != http.StatusOK || recorder.Body.String() != "RIFFaudio" ||
		recorder.Header().Get("Content-Type") != "audio/wav" {
		t.Fatalf("got %d %q", recorder.Code, recorder.Body.String())
	}
	if asked != `/speech {"text":"Hi Einar."}` {
		t.Fatalf("the voice was asked %q", asked)
	}
}

// A server without a voice says so, and the app speaks with the phone's.
func TestSpeechWithoutAVoiceIsUnavailable(t *testing.T) {
	voice := httptest.NewServer(http.NotFoundHandler())
	gone := voice.URL
	voice.Close()
	recorder := sayThrough(t, gone, `{"text": "Hi"}`)
	if recorder.Code != http.StatusServiceUnavailable || !strings.Contains(recorder.Body.String(), "voice_unavailable") {
		t.Fatalf("got %d %s", recorder.Code, recorder.Body.String())
	}
	// A voice that is there and fails is another matter: only that sentence
	// goes to the phone's voice.
	failing := httptest.NewServer(http.NotFoundHandler())
	defer failing.Close()
	recorder = sayThrough(t, failing.URL, `{"text": "Hi"}`)
	if recorder.Code != http.StatusBadGateway || !strings.Contains(recorder.Body.String(), "voice_failed") {
		t.Fatalf("got %d %s", recorder.Code, recorder.Body.String())
	}
	if recorder := sayThrough(t, gone, `{"text": "  "}`); recorder.Code != http.StatusBadRequest {
		t.Fatalf("empty text got %d", recorder.Code)
	}
}

type engineStub struct {
	ConversationService
	engine string
}

func (stub engineStub) VoiceEngine(context.Context) string { return stub.engine }

// The experimental voice chosen in Settings is named to the voice service
// with each sentence; her own voice is asked for by naming none.
func TestSpeechNamesTheChosenVoice(t *testing.T) {
	for _, engine := range []string{"chatterbox", ""} {
		var named string
		voice := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			named = r.Header.Get("X-Voice")
			_, _ = w.Write([]byte("RIFFaudio"))
		}))
		was := voiceURL
		voiceURL = func() string { return voice.URL }
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, "/api/v1/voice/speech", strings.NewReader(`{"text": "Hi"}`))
		(&API{conversations: engineStub{engine: engine}}).speechHandler(recorder, request)
		voiceURL = was
		voice.Close()
		if recorder.Code != http.StatusOK || named != engine {
			t.Fatalf("with %q chosen got %d and the voice named %q", engine, recorder.Code, named)
		}
	}
}

// The host says how far its download of the voice service is, Settings reads
// it, and it is gone once the host says the download is over.
func TestVoiceDownloadIsPassedOn(t *testing.T) {
	api := &API{}
	ask := func(method, body string) string {
		recorder := httptest.NewRecorder()
		api.voiceDownloadHandler(recorder, httptest.NewRequest(method, "/api/v1/voice/download", strings.NewReader(body)))
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s %s got %d", method, body, recorder.Code)
		}
		return strings.TrimSpace(recorder.Body.String())
	}
	if got := ask(http.MethodGet, ""); got != "{}" {
		t.Fatalf("with no download got %s", got)
	}
	ask(http.MethodPost, `{"done": 1290, "total": 3050}`)
	if got := ask(http.MethodGet, ""); got != `{"done":1290,"total":3050}` {
		t.Fatalf("mid-download got %s", got)
	}
	ask(http.MethodPost, `{"done": 12}`)
	if got := ask(http.MethodGet, ""); got != `{"done":12}` {
		t.Fatalf("with its size unknown got %s", got)
	}
	if got := ask(http.MethodPost, `{}`); got != "{}" {
		t.Fatalf("once over got %s", got)
	}
}
