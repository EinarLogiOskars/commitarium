package httpapi

import (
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
	for _, at := range []string{gone, httptest.NewServer(http.NotFoundHandler()).URL} {
		recorder := sayThrough(t, at, `{"text": "Hi"}`)
		if recorder.Code != http.StatusServiceUnavailable || !strings.Contains(recorder.Body.String(), "voice_unavailable") {
			t.Fatalf("got %d %s", recorder.Code, recorder.Body.String())
		}
	}
	if recorder := sayThrough(t, gone, `{"text": "  "}`); recorder.Code != http.StatusBadRequest {
		t.Fatalf("empty text got %d", recorder.Code)
	}
}
