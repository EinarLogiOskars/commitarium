package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// On a call the app says Mayka's reply aloud, a sentence at a time. A server
// may have a voice of its own (docker/voice.Dockerfile, the open Kokoro
// model), which sounds far more natural than a phone's built-in one; the app
// asks for each sentence here and falls back to the phone's voice when the
// server has none.

// defaultVoiceURL is where the voice service answers inside the stack.
const defaultVoiceURL = "http://voice:8880"

// maxSpokenText bounds one request: a sentence, or a few.
const maxSpokenText = 2000

// maxSpeechBytes bounds the audio handed back.
const maxSpeechBytes = 32 << 20

// voiceURL is the voice service's address; COMMITARIUM_VOICE_URL moves it.
var voiceURL = func() string {
	if value := strings.TrimRight(strings.TrimSpace(os.Getenv("COMMITARIUM_VOICE_URL")), "/"); value != "" {
		return value
	}
	return defaultVoiceURL
}

func (api *API) speechHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text string `json:"text"`
	}
	if !decodeSingleJSON(w, r, &body) {
		return
	}
	text := strings.TrimSpace(body.Text)
	if text == "" || len(text) > maxSpokenText {
		writeError(w, http.StatusBadRequest, "invalid_text", "text is empty or too long to say at once")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	payload, _ := json.Marshal(map[string]string{"text": text})
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, voiceURL()+"/speech", bytes.NewReader(payload))
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "voice_unavailable", "this server has no voice of its own")
		return
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "voice_unavailable", "this server has no voice of its own")
		return
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		// The server has a voice, and it could not say this one thing: the
		// app says it with the phone's voice and keeps asking for the rest.
		writeError(w, http.StatusBadGateway, "voice_failed", "this server's voice could not say that")
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.Copy(w, io.LimitReader(response.Body, maxSpeechBytes))
}
