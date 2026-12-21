package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Apple refuses a provider token older than an hour, and refuses a provider
// that makes a new one more often than every 20 minutes.
const apnsTokenLife = 40 * time.Minute

type apnsSender struct {
	client     *http.Client
	now        func() time.Time
	key        *ecdsa.PrivateKey
	keyID      string
	teamID     string
	topic      string
	url        string
	sandboxURL string

	mu       sync.Mutex
	token    string
	tokenAge time.Time
}

func apnsFromEnvironment(client *http.Client, now func() time.Time) (*apnsSender, error) {
	contents, ok, err := secretFile("APNS_KEY_FILE")
	if err != nil {
		return nil, fmt.Errorf("read the APNs key: %w", err)
	}
	if !ok {
		return nil, nil
	}
	key, err := parseAPNsKey(contents)
	if err != nil {
		return nil, err
	}
	keyID, teamID := env("APNS_KEY_ID", ""), env("APNS_TEAM_ID", "")
	if keyID == "" || teamID == "" {
		return nil, errors.New("APNS_KEY_ID and APNS_TEAM_ID are required with APNS_KEY_FILE")
	}
	return &apnsSender{client: client, now: now, key: key, keyID: keyID, teamID: teamID,
		topic:      env("APNS_TOPIC", defaultTopic),
		url:        strings.TrimRight(env("APNS_URL", apnsURL), "/"),
		sandboxURL: strings.TrimRight(env("APNS_SANDBOX_URL", apnsSandbox), "/")}, nil
}

func parseAPNsKey(contents []byte) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode(contents)
	if block == nil {
		return nil, errors.New("the APNs key file is not a .p8 key")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("the APNs key file is not a .p8 key: %w", err)
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, errors.New("the APNs key must be a P-256 key")
	}
	return key, nil
}

// providerToken is the ES256 JWT Apple takes as proof of who sends, made once
// and used until it is 40 minutes old.
func (a *apnsSender) providerToken() (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	if a.token != "" && now.Sub(a.tokenAge) < apnsTokenLife && !now.Before(a.tokenAge) {
		return a.token, nil
	}
	signing := jwtSegment(map[string]string{"alg": "ES256", "kid": a.keyID}) + "." +
		jwtSegment(map[string]any{"iss": a.teamID, "iat": now.Unix()})
	digest := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, a.key, digest[:])
	if err != nil {
		return "", err
	}
	// JWT wants the two numbers side by side, 32 bytes each, not ASN.1.
	signature := make([]byte, 64)
	r.FillBytes(signature[:32])
	s.FillBytes(signature[32:])
	a.token, a.tokenAge = signing+"."+base64.RawURLEncoding.EncodeToString(signature), now
	return a.token, nil
}

func (a *apnsSender) forgetToken(token string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.token == token {
		a.token = ""
	}
}

func jwtSegment(value any) string {
	encoded, _ := json.Marshal(value)
	return base64.RawURLEncoding.EncodeToString(encoded)
}

// apnsPayload is an alert with the default sound, and the data map as custom
// keys beside "aps" for the app to read on a tap. Its category lets the app
// put its own buttons on the notification (Call Mayka); an app that names
// none for it shows the notification as before.
func apnsPayload(m message) []byte {
	payload := map[string]any{}
	for key, value := range m.data {
		payload[key] = value
	}
	alert := map[string]string{"title": m.title}
	if m.body != "" {
		alert["body"] = m.body
	}
	payload["aps"] = map[string]any{"alert": alert, "sound": "default", "category": "work"}
	return encode(payload)
}

func (a *apnsSender) send(r *http.Request, m message) result {
	outcome, expired := a.attempt(r, m)
	if expired {
		// Apple called our token stale (a clock that jumped): one try with a
		// fresh one.
		outcome, _ = a.attempt(r, m)
	}
	return outcome
}

func (a *apnsSender) attempt(r *http.Request, m message) (outcome result, expired bool) {
	token, err := a.providerToken()
	if err != nil {
		return result{unavailable, "sign the provider token: " + err.Error()}, false
	}
	base := a.url
	if m.sandbox {
		base = a.sandboxURL
	}
	// The token is hexadecimal (validate), so it is safe in a path.
	request, err := http.NewRequestWithContext(r.Context(), http.MethodPost, base+"/3/device/"+m.token,
		bytes.NewReader(apnsPayload(m)))
	if err != nil {
		return result{unavailable, "build the request"}, false
	}
	request.Header.Set("Authorization", "bearer "+token)
	request.Header.Set("Apns-Topic", a.topic)
	request.Header.Set("Apns-Push-Type", "alert")
	request.Header.Set("Apns-Priority", "10")
	request.Header.Set("Content-Type", "application/json")
	response, err := a.client.Do(request)
	if err != nil {
		return result{unavailable, "apns did not answer"}, false
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(response.Body, maxUpstreamBody))
	if response.StatusCode == http.StatusOK {
		return result{outcome: sent}, false
	}
	var failure struct {
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal(body, &failure)
	reason := fmt.Sprintf("apns %d %s", response.StatusCode, failure.Reason)
	switch {
	case response.StatusCode == http.StatusGone,
		// A mangled token, or a development build's token sent to production
		// (or the reverse), will not start working either.
		failure.Reason == "BadDeviceToken":
		return result{unregistered, reason}, false
	case failure.Reason == "DeviceTokenNotForTopic":
		// Also what a wrong topic on this relay answers for every phone, so it
		// must not make servers forget their tokens.
		return result{rejected, reason}, false
	case failure.Reason == "ExpiredProviderToken":
		a.forgetToken(token)
		return result{unavailable, reason}, true
	case response.StatusCode == http.StatusBadRequest, response.StatusCode == http.StatusRequestEntityTooLarge:
		return result{rejected, reason}, false
	default:
		// 403 (our key, team or topic is wrong), 429 and 5xx: not the
		// caller's doing and not the token's.
		return result{unavailable, reason}, false
	}
}
