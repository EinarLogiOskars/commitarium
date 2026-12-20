package main

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	fcmScope = "https://www.googleapis.com/auth/firebase.messaging"
	// An access token is dropped this long before Google would refuse it.
	fcmTokenMargin = 5 * time.Minute
	fcmRetryAfter  = 30 * time.Second
)

type fcmSender struct {
	client      *http.Client
	now         func() time.Time
	key         *rsa.PrivateKey
	keyID       string
	clientEmail string
	projectID   string
	url         string
	tokenURL    string

	mu          sync.Mutex
	token       string
	expires     time.Time
	failed      error
	failedUntil time.Time
}

func fcmFromEnvironment(client *http.Client, now func() time.Time) (*fcmSender, error) {
	contents, ok, err := secretFile("FCM_SERVICE_ACCOUNT_FILE")
	if err != nil {
		return nil, fmt.Errorf("read the Firebase service account: %w", err)
	}
	if !ok {
		return nil, nil
	}
	sender, err := parseServiceAccount(contents)
	if err != nil {
		return nil, err
	}
	sender.client, sender.now = client, now
	sender.projectID = env("FCM_PROJECT_ID", sender.projectID)
	sender.url = strings.TrimRight(env("FCM_URL", fcmURL), "/")
	sender.tokenURL = env("GOOGLE_TOKEN_URL", sender.tokenURL)
	if sender.projectID == "" {
		return nil, errors.New("the Firebase service account names no project; set FCM_PROJECT_ID")
	}
	return sender, nil
}

// parseServiceAccount reads the JSON key file Firebase hands out for a
// service account.
func parseServiceAccount(contents []byte) (*fcmSender, error) {
	var account struct {
		ProjectID    string `json:"project_id"`
		PrivateKeyID string `json:"private_key_id"`
		PrivateKey   string `json:"private_key"`
		ClientEmail  string `json:"client_email"`
		TokenURI     string `json:"token_uri"`
	}
	if err := json.Unmarshal(contents, &account); err != nil {
		return nil, errors.New("the Firebase service account file is not JSON")
	}
	if account.ClientEmail == "" || account.PrivateKey == "" {
		return nil, errors.New("the Firebase service account file needs client_email and private_key")
	}
	block, _ := pem.Decode([]byte(account.PrivateKey))
	if block == nil {
		return nil, errors.New("the Firebase service account's private_key is not a PEM key")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("the Firebase service account's private_key: %w", err)
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("the Firebase service account's private_key must be an RSA key")
	}
	tokenURL := account.TokenURI
	if tokenURL == "" {
		tokenURL = googleToken
	}
	return &fcmSender{key: key, keyID: account.PrivateKeyID, clientEmail: account.ClientEmail,
		projectID: account.ProjectID, tokenURL: tokenURL}, nil
}

// accessToken trades a signed RS256 JWT for an OAuth access token (the JWT
// bearer grant) and keeps it until shortly before it runs out.
func (f *fcmSender) accessToken() (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	if f.token != "" && now.Before(f.expires) {
		return f.token, nil
	}
	// A grant Google just refused is not asked for again on every push.
	if f.failed != nil && now.Before(f.failedUntil) {
		return "", f.failed
	}
	token, err := f.grant(now)
	if err != nil {
		f.failed, f.failedUntil = err, now.Add(fcmRetryAfter)
		return "", err
	}
	f.failed = nil
	return token, nil
}

func (f *fcmSender) grant(now time.Time) (string, error) {
	header := map[string]string{"alg": "RS256", "typ": "JWT"}
	if f.keyID != "" {
		header["kid"] = f.keyID
	}
	signing := jwtSegment(header) + "." + jwtSegment(map[string]any{
		"iss": f.clientEmail, "scope": fcmScope, "aud": f.tokenURL,
		"iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
	})
	digest := sha256.Sum256([]byte(signing))
	signature, err := rsa.SignPKCS1v15(rand.Reader, f.key, crypto.SHA256, digest[:])
	if err != nil {
		return "", err
	}
	form := url.Values{
		"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"},
		"assertion":  {signing + "." + base64.RawURLEncoding.EncodeToString(signature)},
	}
	// The token is for every push after this one too, so the caller that
	// happened to need it first hanging up does not stop the fetch.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, f.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := f.client.Do(request)
	if err != nil {
		return "", errors.New("google's token service did not answer")
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(response.Body, maxUpstreamBody))
	var granted struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
		Error       string `json:"error"`
	}
	_ = json.Unmarshal(body, &granted)
	if response.StatusCode != http.StatusOK || granted.AccessToken == "" {
		return "", fmt.Errorf("google's token service answered %d %s", response.StatusCode, granted.Error)
	}
	f.token = granted.AccessToken
	// A grant that names no lifetime, or a very short one, is still used for
	// a little while instead of being fetched again for every push.
	f.expires = now.Add(max(time.Duration(granted.ExpiresIn)*time.Second-fcmTokenMargin, time.Minute))
	return f.token, nil
}

func (f *fcmSender) forgetToken(token string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.token == token {
		f.token = ""
	}
}

// fcmPayload is a notification message with the data map beside it for the
// app to read on a tap.
func fcmPayload(m message) []byte {
	notification := map[string]string{"title": m.title}
	if m.body != "" {
		notification["body"] = m.body
	}
	body := map[string]any{"token": m.token, "notification": notification,
		"android": map[string]string{"priority": "HIGH"}}
	if len(m.data) > 0 {
		body["data"] = m.data
	}
	return encode(map[string]any{"message": body})
}

func (f *fcmSender) send(r *http.Request, m message) result {
	outcome, expired := f.attempt(r, m)
	if expired {
		outcome, _ = f.attempt(r, m)
	}
	return outcome
}

func (f *fcmSender) attempt(r *http.Request, m message) (outcome result, expired bool) {
	token, err := f.accessToken()
	if err != nil {
		return result{unavailable, err.Error()}, false
	}
	request, err := http.NewRequestWithContext(r.Context(), http.MethodPost,
		f.url+"/v1/projects/"+url.PathEscape(f.projectID)+"/messages:send", bytes.NewReader(fcmPayload(m)))
	if err != nil {
		return result{unavailable, "build the request"}, false
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	response, err := f.client.Do(request)
	if err != nil {
		return result{unavailable, "fcm did not answer"}, false
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(response.Body, maxUpstreamBody))
	if response.StatusCode == http.StatusOK {
		return result{outcome: sent}, false
	}
	var failure struct {
		Error struct {
			Message string `json:"message"`
			Status  string `json:"status"`
			Details []struct {
				ErrorCode string `json:"errorCode"`
			} `json:"details"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &failure)
	code := failure.Error.Status
	for _, detail := range failure.Error.Details {
		if detail.ErrorCode != "" {
			code = detail.ErrorCode
		}
	}
	reason := fmt.Sprintf("fcm %d %s", response.StatusCode, code)
	switch {
	case code == "UNREGISTERED",
		// Without the detail, a gone token reads "Requested entity was not
		// found."; a 404 for anything else (a wrong project) must not make
		// servers drop good tokens.
		code == "NOT_FOUND" && strings.Contains(strings.ToLower(failure.Error.Message), "entity was not found"),
		// FCM answers a made-up or mangled token with INVALID_ARGUMENT, the
		// same word it has for a bad message; only its sentence tells them apart.
		code == "INVALID_ARGUMENT" && strings.Contains(strings.ToLower(failure.Error.Message), "registration token"):
		return result{unregistered, reason}, false
	case response.StatusCode == http.StatusUnauthorized:
		f.forgetToken(token)
		return result{unavailable, reason}, true
	// SENDER_ID_MISMATCH is also what this relay's key from another Firebase
	// project answers for every phone, so it must not make servers forget
	// their tokens.
	case code == "SENDER_ID_MISMATCH", code == "INVALID_ARGUMENT", response.StatusCode == http.StatusBadRequest:
		return result{rejected, reason}, false
	default:
		// 403 (our service account), 429 and 5xx.
		return result{unavailable, reason}, false
	}
}
