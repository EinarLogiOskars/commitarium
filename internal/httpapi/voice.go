package httpapi

import (
	"errors"

	"bytes"
	"context"
	"encoding/json"
	"github.com/EinarLogiOskars/commitarium/internal/conversations"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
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

type voiceChooser interface {
	VoiceChoice(ctx context.Context) (off bool, hearing string, card bool)
}

// voiceChoice is what the user chose in Settings: the server's voice off,
// the recognition model it listens with (empty: the one it comes with), and
// whether it is to run on the server's graphics card.
func (api *API) voiceChoice(ctx context.Context) (off bool, hearing string, card bool) {
	if chooser, ok := api.conversations.(voiceChooser); ok {
		return chooser.VoiceChoice(ctx)
	}
	return false, "", false
}

// voiceEngine is the experimental voice the user chose for the server's
// graphics card, or "" for her own.
func (api *API) voiceEngine(ctx context.Context) string {
	if chooser, ok := api.conversations.(interface {
		VoiceEngine(ctx context.Context) string
	}); ok {
		return chooser.VoiceEngine(ctx)
	}
	return ""
}

// voiceChoiceHandler tells the server's host whether the user wants the
// server's own voice: the host then fetches and runs the voice service, or
// stops it (host/src/voice.rs).
func (api *API) voiceChoiceHandler(w http.ResponseWriter, r *http.Request) {
	off, hearing, card := api.voiceChoice(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"on": !off, "hearing": hearing, "card": card}, "voice choice")
}

// voiceOff answers a request for the server's voice where the user turned it
// off, as a server with none would: the app then uses the phone's.
func (api *API) voiceOff(w http.ResponseWriter, r *http.Request) bool {
	off, _, _ := api.voiceChoice(r.Context())
	if off {
		writeError(w, http.StatusServiceUnavailable, "voice_unavailable", "this server's voice is turned off")
	}
	return off
}

func (api *API) speechHandler(w http.ResponseWriter, r *http.Request) {
	if api.voiceOff(w, r) {
		return
	}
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
	if engine := api.voiceEngine(ctx); engine != "" {
		request.Header.Set("X-Voice", engine)
	}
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

type sayerAloud interface {
	SayAloud(attemptID, text string) (string, error)
}

// sayAloudHandler is Mayka's say tool: a sentence for the call her turn
// answers, said while she goes on working. Only a turn token reaches it.
func (api *API) sayAloudHandler(w http.ResponseWriter, r *http.Request) {
	attemptID, ok := turnAttemptOf(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "this needs a turn's token")
		return
	}
	sayer, ok := api.conversations.(sayerAloud)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "assistant_unavailable", "speaking is unavailable")
		return
	}
	var body struct {
		Text string `json:"text"`
	}
	if !decodeSingleJSON(w, r, &body) {
		return
	}
	result, err := sayer.SayAloud(attemptID, body.Text)
	switch {
	case errors.Is(err, conversations.ErrNotHerTurn):
		writeError(w, http.StatusConflict, "not_running_turn", "this turn has ended")
	case err != nil:
		writeError(w, http.StatusBadRequest, "invalid_say", err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]string{"result": result}, "say aloud")
	}
}

// maxRemarkBytes bounds one remark: a minute at 16 kHz, two bytes a sample.
const maxRemarkBytes = 60 * 16000 * 2

// voiceTextHandler turns what the user said on a call into text with the
// server's own recognition (docker/voice/server.py). The body is the remark
// as 16 kHz mono 16-bit samples. A server without the voice service answers
// 503 and the app goes by the phone's recognition.
func (api *API) voiceTextHandler(w http.ResponseWriter, r *http.Request) {
	off, hearing, _ := api.voiceChoice(r.Context())
	if off {
		writeError(w, http.StatusServiceUnavailable, "voice_unavailable", "this server's voice is turned off")
		return
	}
	remark, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRemarkBytes))
	if err != nil || len(remark) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_remark", "the remark is empty or longer than a minute")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	// A look at a remark still being said gives way to a finished one.
	path := "/text"
	if r.URL.Query().Get("live") == "1" {
		path += "?live=1"
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, voiceURL()+path, bytes.NewReader(remark))
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "voice_unavailable", "this server has no voice of its own")
		return
	}
	request.Header.Set("Content-Type", "application/octet-stream")
	// The model the user chose; the voice service listens with its own
	// until that one has been downloaded.
	if hearing != "" {
		request.Header.Set("X-Hearing", hearing)
	}
	// A call opens with a remark: an experimental voice loads meanwhile.
	if engine := api.voiceEngine(ctx); engine != "" {
		request.Header.Set("X-Voice", engine)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "voice_unavailable", "this server has no voice of its own")
		return
	}
	defer response.Body.Close()
	var heard struct {
		Text string `json:"text"`
	}
	if response.StatusCode != http.StatusOK ||
		json.NewDecoder(io.LimitReader(response.Body, 64*1024)).Decode(&heard) != nil {
		// An older voice service only speaks (404): no ears here.
		status, code := http.StatusBadGateway, "voice_failed"
		if response.StatusCode == http.StatusNotFound {
			status, code = http.StatusServiceUnavailable, "voice_unavailable"
		}
		writeError(w, status, code, "this server could not make out what was said")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"text": heard.Text}, "voice text")
}

// hearingHandler tells which recognition models the server's voice service
// has: the one it comes with, and for each on offer whether it is ready,
// downloading, failed or absent. A POST first has the model chosen in
// Settings fetched, and the experimental voice chosen there, so they are
// there before the next call rather than during it. It also tells whether the service works on a graphics card. 503 where
// the server has no voice service.
func (api *API) hearingHandler(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	method, body := http.MethodGet, io.Reader(nil)
	if off, _, _ := api.voiceChoice(ctx); r.Method == http.MethodPost && !off {
		_, hearing, _ := api.voiceChoice(ctx)
		payload, _ := json.Marshal(map[string]string{"name": hearing, "voice": api.voiceEngine(ctx)})
		method, body = http.MethodPost, bytes.NewReader(payload)
	}
	request, err := http.NewRequestWithContext(ctx, method, voiceURL()+"/hearing", body)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "voice_unavailable", "this server has no voice of its own")
		return
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "voice_unavailable", "this server has no voice of its own")
		return
	}
	defer response.Body.Close()
	var hearing struct {
		BuiltIn string            `json:"built_in"`
		Loaded  *string           `json:"loaded"`
		Models  map[string]string `json:"models"`
		// Whether the service works on the server's graphics card.
		Card bool `json:"card"`
		// Each experimental voice: ready, downloading, failed, absent, or
		// unavailable where no card can run it.
		Voice map[string]string `json:"voice,omitempty"`
		// The card's memory in MiB: in use and in all, and about how much
		// of it her hearing and her voice hold.
		Memory *struct {
			Used    int `json:"used"`
			Total   int `json:"total"`
			Hearing int `json:"hearing"`
			Voice   int `json:"voice"`
		} `json:"memory,omitempty"`
		// Downloads under way, by the name of the model or voice: how much
		// is here and, where known, how much it is, in MiB.
		Progress map[string]struct {
			Done  int  `json:"done"`
			Total *int `json:"total,omitempty"`
		} `json:"progress,omitempty"`
	}
	if response.StatusCode != http.StatusOK ||
		json.NewDecoder(io.LimitReader(response.Body, 64*1024)).Decode(&hearing) != nil {
		writeError(w, http.StatusServiceUnavailable, "voice_unavailable", "this server's voice service has one voice and one recognition")
		return
	}
	writeJSON(w, http.StatusOK, hearing, "voice hearing")
}

// voiceDownload is how far the server's host is with downloading the voice
// service, as it last said (host/src/voice.rs): the service itself cannot
// say, not being there yet.
type voiceDownload struct {
	mu    sync.Mutex
	done  int
	total *int
	at    time.Time
}

// voiceDownloadFresh is how long the host's word stands: it says every two
// seconds, so a host that went quiet is no longer downloading.
const voiceDownloadFresh = 20 * time.Second

// voiceDownloadHandler takes the host's word on its download of the voice
// service (POST: done and, where known, total, in MiB; neither when it is
// over) and gives it to Settings (GET: the same, or nothing when no
// download is under way).
func (api *API) voiceDownloadHandler(w http.ResponseWriter, r *http.Request) {
	download := &api.voiceDownload
	if r.Method == http.MethodPost {
		var said struct {
			Done  *int `json:"done"`
			Total *int `json:"total"`
		}
		if !decodeSingleJSON(w, r, &said) {
			return
		}
		download.mu.Lock()
		if said.Done == nil || *said.Done < 0 {
			download.at = time.Time{}
		} else {
			download.done, download.total, download.at = *said.Done, said.Total, time.Now()
		}
		download.mu.Unlock()
	}
	download.mu.Lock()
	defer download.mu.Unlock()
	if time.Since(download.at) > voiceDownloadFresh {
		writeJSON(w, http.StatusOK, map[string]any{}, "voice download")
		return
	}
	body := map[string]any{"done": download.done}
	if download.total != nil {
		body["total"] = *download.total
	}
	writeJSON(w, http.StatusOK, body, "voice download")
}
