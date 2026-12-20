// Command push-relay passes a push notification from a Commitarium server on
// to a phone (PUSH_PLAN.md, P1). It holds the publisher's Apple and Google
// push keys, which cannot be handed to every self-hosted server, and speaks
// to APNs and FCM for them. It stores nothing: a device's push token is the
// capability to notify that phone, and only the phone's own server knows it.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	pushPath   = "/commitarium/v1/push"
	healthPath = "/commitarium/v1/health"

	maxRequestBody  = 16 * 1024
	maxUpstreamBody = 64 * 1024
	// Apple and Google both refuse a message over 4 KiB.
	maxPayload      = 4096
	maxTitle        = 256
	maxText         = 1024
	maxDataKeys     = 8
	maxDataValue    = 256
	maxFCMToken     = 4096
	defaultTopic    = "com.einarlogi.commitarium"
	apnsURL         = "https://api.push.apple.com"
	apnsSandbox     = "https://api.sandbox.push.apple.com"
	fcmURL          = "https://fcm.googleapis.com"
	googleToken     = "https://oauth2.googleapis.com/token"
	platformAPNs    = "apns"
	platformFCM     = "fcm"
	pushesPerIP     = 240
	pushesPerDevice = 60
	// Every caller together: a backstop for many addresses with made-up
	// tokens, far above what real servers send.
	pushesTotal = 20000
	pushWindow  = time.Hour
	pruneEvery  = time.Minute
)

var (
	apnsTokenPattern = regexp.MustCompile(`^[0-9a-fA-F]{64,200}$`)
	fcmTokenPattern  = regexp.MustCompile(`^[A-Za-z0-9_:.\-]{20,}$`)
	dataKeyPattern   = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
)

func main() {
	if err := run(); err != nil {
		log.Fatalf("push-relay: %v", err)
	}
}

func run() error {
	client := &http.Client{
		Timeout: 15 * time.Second,
		// APNs speaks HTTP/2 only.
		Transport: &http.Transport{
			Proxy:               http.ProxyFromEnvironment,
			ForceAttemptHTTP2:   true,
			MaxIdleConnsPerHost: 4,
			IdleConnTimeout:     5 * time.Minute,
			TLSHandshakeTimeout: 10 * time.Second,
		},
	}
	apns, err := apnsFromEnvironment(client, time.Now)
	if err != nil {
		return err
	}
	fcm, err := fcmFromEnvironment(client, time.Now)
	if err != nil {
		return err
	}
	relay := newRelay(apns, fcm, time.Now)
	configured := relay.configured()
	log.Printf("apns configured: %t, fcm configured: %t", configured[platformAPNs], configured[platformFCM])
	address := env("LISTEN_ADDRESS", ":8091")
	log.Printf("listening on %s", address)
	// Open to anyone: no request may hold a connection for long.
	return (&http.Server{Addr: address, Handler: relay.routes(), ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout: 15 * time.Second, WriteTimeout: 45 * time.Second, IdleTimeout: time.Minute}).ListenAndServe()
}

func env(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

// secretFile reads the file a *_FILE variable names. A variable that is not
// set, or names a file that is not there, means that platform is not set up.
func secretFile(variable string) ([]byte, bool, error) {
	path := strings.TrimSpace(os.Getenv(variable))
	if path == "" {
		return nil, false, nil
	}
	contents, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		log.Printf("%s names %s, which does not exist", variable, path)
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return contents, true, nil
}

// outcome is what became of one push, as the caller needs to know it.
type outcome int

const (
	sent outcome = iota
	// unregistered: the token will never work again; the caller drops it.
	unregistered
	// rejected: the push service refused this message; sending it again
	// will not help.
	rejected
	// unavailable: the push service, or our standing with it, failed; the
	// token is as good as it was.
	unavailable
)

type result struct {
	outcome outcome
	// reason is the push service's own word for it, never the message.
	reason string
}

type message struct {
	token   string
	title   string
	body    string
	data    map[string]string
	sandbox bool
}

type sender interface {
	send(r *http.Request, m message) result
}

type relay struct {
	senders map[string]sender
	now     func() time.Time

	mu        sync.Mutex
	perAddr   map[string][]time.Time
	perDevice map[string][]time.Time
	// Every push let through in the window that began at totalFrom.
	total     int
	totalFrom time.Time
	pruned    time.Time
}

func newRelay(apns *apnsSender, fcm *fcmSender, now func() time.Time) *relay {
	relay := &relay{senders: map[string]sender{}, now: now,
		perAddr: map[string][]time.Time{}, perDevice: map[string][]time.Time{}}
	// A nil pointer in an interface is not a nil interface.
	if apns != nil {
		relay.senders[platformAPNs] = apns
	}
	if fcm != nil {
		relay.senders[platformFCM] = fcm
	}
	return relay
}

func (s *relay) configured() map[string]bool {
	return map[string]bool{platformAPNs: s.senders[platformAPNs] != nil, platformFCM: s.senders[platformFCM] != nil}
}

func (s *relay) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+healthPath, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "platforms": s.configured()})
	})
	mux.HandleFunc("POST "+pushPath, s.push)
	return mux
}

type pushRequest struct {
	Platform string            `json:"platform"`
	Token    string            `json:"token"`
	Title    string            `json:"title"`
	Body     string            `json:"body"`
	Data     map[string]string `json:"data"`
	Sandbox  bool              `json:"sandbox"`
}

func (s *relay) push(w http.ResponseWriter, r *http.Request) {
	// A web page cannot make its visitors' browsers send JSON here unasked.
	if kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); kind != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "invalid_request", "send application/json", "")
		return
	}
	var request pushRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBody))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil || decoder.More() {
		writeError(w, http.StatusBadRequest, "invalid_request", "send platform, token, title, body and data as JSON", "")
		return
	}
	if code, text := validate(&request); code != "" {
		writeError(w, http.StatusBadRequest, code, text, "")
		return
	}
	sender := s.senders[request.Platform]
	if sender == nil {
		writeError(w, http.StatusServiceUnavailable, "platform_not_configured",
			"this relay is not set up to send "+request.Platform+" notifications", "")
		return
	}
	device := deviceKey(request.Platform, request.Token)
	if wait, ok := s.allow(clientAddress(r), device); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait/time.Second)+1))
		writeError(w, http.StatusTooManyRequests, "too_many_pushes", "too many notifications were sent; try again later", "")
		return
	}
	outcome := sender.send(r, message{token: request.Token, title: request.Title, body: request.Body,
		data: request.Data, sandbox: request.Sandbox})
	// The device is named by a short hash: enough to follow one phone through
	// the log, useless for notifying it.
	label := request.Platform + " " + device[:12]
	switch outcome.outcome {
	case sent:
		log.Printf("push %s: sent", label)
		writeJSON(w, http.StatusOK, map[string]string{"status": "sent"})
	case unregistered:
		log.Printf("push %s: token no longer valid (%s)", label, outcome.reason)
		writeError(w, http.StatusGone, "token_unregistered",
			"this device no longer accepts notifications; forget its token", outcome.reason)
	case rejected:
		log.Printf("push %s: rejected (%s)", label, outcome.reason)
		writeError(w, http.StatusBadRequest, "push_rejected", "the push service refused this notification", outcome.reason)
	default:
		log.Printf("push %s: unavailable (%s)", label, outcome.reason)
		writeError(w, http.StatusBadGateway, "push_unavailable",
			"the push service could not be reached or did not accept the relay; try again later", outcome.reason)
	}
}

// validate bounds everything a caller sends, and says what is wrong with it.
func validate(request *pushRequest) (code, text string) {
	switch request.Platform {
	case platformAPNs:
		if !apnsTokenPattern.MatchString(request.Token) {
			return "invalid_token", "an apns token is 64 to 200 hexadecimal characters"
		}
		// One phone is one token, however its letters are cased.
		request.Token = strings.ToLower(request.Token)
	case platformFCM:
		if len(request.Token) > maxFCMToken || !fcmTokenPattern.MatchString(request.Token) {
			return "invalid_token", "that is not an fcm registration token"
		}
		if request.Sandbox {
			return "invalid_request", "sandbox is for apns only"
		}
	default:
		return "invalid_platform", `platform is "apns" or "fcm"`
	}
	switch {
	case strings.TrimSpace(request.Title) == "" || len(request.Title) > maxTitle || !plain(request.Title):
		return "invalid_title", "a title is 1 to 256 bytes of text"
	case len(request.Body) > maxText || !plain(request.Body):
		return "invalid_body", "a body is at most 1024 bytes of text"
	case len(request.Data) > maxDataKeys:
		return "invalid_data", "data holds at most 8 keys"
	}
	for key, value := range request.Data {
		switch {
		case !dataKeyPattern.MatchString(key), reservedDataKey(key):
			return "invalid_data", "a data key is a lowercase name of up to 40 letters, digits and underscores, and not one the push services keep"
		case len(value) > maxDataValue || !plain(value):
			return "invalid_data", "a data value is at most 256 bytes of text"
		}
	}
	for _, payload := range [][]byte{apnsPayload(message{title: request.Title, body: request.Body, data: request.Data}),
		fcmPayload(message{title: request.Title, body: request.Body, data: request.Data})} {
		if len(payload) > maxPayload {
			return "payload_too_large", "title, body and data together are too large for a notification"
		}
	}
	return "", ""
}

func plain(text string) bool {
	return utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}

// reservedDataKey: APNs keeps "aps", and FCM refuses these in a data map.
func reservedDataKey(key string) bool {
	switch key {
	case "aps", "from", "notification", "message_type":
		return true
	}
	return strings.HasPrefix(key, "google") || strings.HasPrefix(key, "gcm")
}

func deviceKey(platform, token string) string {
	sum := sha256.Sum256([]byte(platform + ":" + token))
	return hex.EncodeToString(sum[:])
}

// allow rate-limits pushes per calling server and per phone. A household
// server sends a handful an hour; this keeps the relay from being a way to
// flood a phone. It answers how long until the next push would be let through.
func (s *relay) allow(address, device string) (time.Duration, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	cutoff := now.Add(-pushWindow)
	// Old entries go once a minute, not on every push: the maps grow with
	// whoever calls, and each push would otherwise walk them all.
	if now.Sub(s.pruned) >= pruneEvery {
		s.pruned = now
		for _, group := range []map[string][]time.Time{s.perAddr, s.perDevice} {
			for key, times := range group {
				if kept := within(times, cutoff); len(kept) > 0 {
					group[key] = kept
				} else {
					delete(group, key)
				}
			}
		}
	}
	if now.Sub(s.totalFrom) >= pushWindow {
		s.total, s.totalFrom = 0, now
	}
	if s.total >= pushesTotal {
		return s.totalFrom.Add(pushWindow).Sub(now), false
	}
	fromAddress := within(s.perAddr[address], cutoff)
	toDevice := within(s.perDevice[device], cutoff)
	// within filters in place, so what is kept goes back at once; a refused
	// push adds no entry of its own.
	if len(fromAddress) > 0 {
		s.perAddr[address] = fromAddress
	}
	if len(toDevice) > 0 {
		s.perDevice[device] = toDevice
	}
	var wait time.Duration
	if len(fromAddress) >= pushesPerIP {
		wait = max(wait, fromAddress[len(fromAddress)-pushesPerIP].Add(pushWindow).Sub(now))
	}
	if len(toDevice) >= pushesPerDevice {
		wait = max(wait, toDevice[len(toDevice)-pushesPerDevice].Add(pushWindow).Sub(now))
	}
	if wait > 0 {
		return wait, false
	}
	s.perAddr[address] = append(fromAddress, now)
	s.perDevice[device] = append(toDevice, now)
	s.total++
	return 0, true
}

func within(times []time.Time, cutoff time.Time) []time.Time {
	kept := times[:0]
	for _, at := range times {
		if at.After(cutoff) {
			kept = append(kept, at)
		}
	}
	return kept
}

// clientAddress is who called, as the proxy in front of us saw them: the
// last forwarded address is the one Caddy wrote, whatever the caller sent
// before it. An IPv6 caller counts as its /64, which one household holds
// whole.
func clientAddress(r *http.Request) string {
	forwarded := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
	address := strings.TrimSpace(forwarded[len(forwarded)-1])
	if address == "" {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			return r.RemoteAddr
		}
		address = host
	}
	if ip, err := netip.ParseAddr(address); err == nil && ip.Is6() && !ip.Is4In6() {
		if prefix, err := ip.Prefix(64); err == nil {
			return prefix.String()
		}
	}
	return address
}

// encode is json.Marshal without the HTML escaping, which would spend a
// notification's 4 KiB on "&".
func encode(value any) []byte {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil
	}
	return bytes.TrimRight(buffer.Bytes(), "\n")
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, code, message, reason string) {
	fields := map[string]string{"code": code, "message": message}
	if reason != "" {
		fields["reason"] = reason
	}
	writeJSON(w, status, map[string]any{"error": fields})
}
