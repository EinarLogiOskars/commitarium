package main

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	apnsToken = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	fcmToken  = "dGVzdC1pbnN0YW5jZQ:APA91bEXAMPLE_registration-token_0123456789"
)

var testStart = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

type clock struct {
	mu sync.Mutex
	at time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *clock) advance(by time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(by)
}

type upstreamAnswer struct {
	status int
	body   string
}

// fakeAPNs stands in for api.push.apple.com. It answers what the test queued
// (200 when nothing is) and keeps what it was sent.
type fakeAPNs struct {
	mu       sync.Mutex
	answers  []upstreamAnswer
	requests []*http.Request
	bodies   []string
}

func (fake *fakeAPNs) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	fake.mu.Lock()
	fake.requests, fake.bodies = append(fake.requests, r), append(fake.bodies, string(body))
	answer := upstreamAnswer{status: http.StatusOK}
	if len(fake.answers) > 0 {
		answer, fake.answers = fake.answers[0], fake.answers[1:]
	}
	fake.mu.Unlock()
	w.WriteHeader(answer.status)
	_, _ = io.WriteString(w, answer.body)
}

// fakeGoogle stands in for both oauth2.googleapis.com and fcm.googleapis.com.
type fakeGoogle struct {
	mu         sync.Mutex
	answers    []upstreamAnswer
	grants     []string
	grantCode  int
	sends      []*http.Request
	sendBodies []string
}

func (fake *fakeGoogle) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if r.URL.Path == "/token" {
		_ = r.ParseForm()
		fake.grants = append(fake.grants, string(body))
		if fake.grantCode != 0 {
			w.WriteHeader(fake.grantCode)
			_, _ = io.WriteString(w, `{"error":"invalid_grant"}`)
			return
		}
		_, _ = fmt.Fprintf(w, `{"access_token":"access-%d","expires_in":3600,"token_type":"Bearer"}`, len(fake.grants))
		return
	}
	fake.sends, fake.sendBodies = append(fake.sends, r), append(fake.sendBodies, string(body))
	answer := upstreamAnswer{status: http.StatusOK, body: `{"name":"projects/test-project/messages/1"}`}
	if len(fake.answers) > 0 {
		answer, fake.answers = fake.answers[0], fake.answers[1:]
	}
	w.WriteHeader(answer.status)
	_, _ = io.WriteString(w, answer.body)
}

type fixture struct {
	relay   *relay
	clock   *clock
	apns    *fakeAPNs
	sandbox *fakeAPNs
	google  *fakeGoogle
	apnsKey *ecdsa.PrivateKey
	fcmKey  *rsa.PrivateKey
}

var (
	testKeys   sync.Once
	testECKey  *ecdsa.PrivateKey
	testRSAKey *rsa.PrivateKey
)

func keys(t *testing.T) (*ecdsa.PrivateKey, *rsa.PrivateKey) {
	t.Helper()
	testKeys.Do(func() {
		testECKey, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		testRSAKey, _ = rsa.GenerateKey(rand.Reader, 2048)
	})
	if testECKey == nil || testRSAKey == nil {
		t.Fatal("could not make test keys")
	}
	return testECKey, testRSAKey
}

func pkcs8(t *testing.T, key any) []byte {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

func serviceAccount(t *testing.T, key *rsa.PrivateKey) []byte {
	t.Helper()
	contents, err := json.Marshal(map[string]string{
		"type": "service_account", "project_id": "test-project", "private_key_id": "rsa-key-id",
		"private_key": string(pkcs8(t, key)), "client_email": "relay@test-project.iam.gserviceaccount.com",
		"token_uri": "https://oauth2.googleapis.com/token",
	})
	if err != nil {
		t.Fatal(err)
	}
	return contents
}

// newFixture builds a relay with both platforms set up from key files, the
// way run does, pointed at fake push services. APNs is served over TLS with
// HTTP/2, as Apple serves it.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	log.SetOutput(io.Discard)
	ecKey, rsaKey := keys(t)
	f := &fixture{clock: &clock{at: testStart}, apns: &fakeAPNs{}, sandbox: &fakeAPNs{}, google: &fakeGoogle{},
		apnsKey: ecKey, fcmKey: rsaKey}
	apnsServer := httptest.NewUnstartedServer(f.apns)
	apnsServer.EnableHTTP2 = true
	apnsServer.StartTLS()
	sandboxServer := httptest.NewServer(f.sandbox)
	googleServer := httptest.NewServer(f.google)
	t.Cleanup(apnsServer.Close)
	t.Cleanup(sandboxServer.Close)
	t.Cleanup(googleServer.Close)

	directory := t.TempDir()
	keyFile, accountFile := filepath.Join(directory, "apns-key.p8"), filepath.Join(directory, "firebase.json")
	if err := os.WriteFile(keyFile, pkcs8(t, ecKey), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(accountFile, serviceAccount(t, rsaKey), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{
		"APNS_KEY_FILE": keyFile, "APNS_KEY_ID": "KEYID12345", "APNS_TEAM_ID": "TEAMID6789", "APNS_TOPIC": "",
		"APNS_URL": apnsServer.URL, "APNS_SANDBOX_URL": sandboxServer.URL,
		"FCM_SERVICE_ACCOUNT_FILE": accountFile, "FCM_PROJECT_ID": "", "FCM_URL": googleServer.URL,
		"GOOGLE_TOKEN_URL": googleServer.URL + "/token",
	} {
		t.Setenv(name, value)
	}
	apns, err := apnsFromEnvironment(apnsServer.Client(), f.clock.now)
	if err != nil || apns == nil {
		t.Fatalf("apns = %v, %v", apns, err)
	}
	fcm, err := fcmFromEnvironment(googleServer.Client(), f.clock.now)
	if err != nil || fcm == nil {
		t.Fatalf("fcm = %v, %v", fcm, err)
	}
	f.relay = newRelay(apns, fcm, f.clock.now)
	return f
}

func post(t *testing.T, handler http.Handler, address, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, pushPath, strings.NewReader(body))
	request.Header.Set("X-Forwarded-For", address)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func pushBody(t *testing.T, fields map[string]any) string {
	t.Helper()
	encoded, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func apnsPush(t *testing.T, token string) string {
	return pushBody(t, map[string]any{"platform": "apns", "token": token, "title": "Needs you", "body": "A <plan> & a question",
		"data": map[string]string{"project_id": "p1", "feature_id": "f2"}})
}

func fcmPush(t *testing.T, token string) string {
	return pushBody(t, map[string]any{"platform": "fcm", "token": token, "title": "Needs you", "body": "A plan is ready",
		"data": map[string]string{"project_id": "p1", "chat": "c3"}})
}

func errorCode(t *testing.T, response *httptest.ResponseRecorder) (code, reason string) {
	t.Helper()
	var parsed struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Reason  string `json:"reason"`
		} `json:"error"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &parsed); err != nil || parsed.Error.Message == "" {
		t.Fatalf("not an error body: %d %s", response.Code, response.Body)
	}
	return parsed.Error.Code, parsed.Error.Reason
}

// jwtParts checks a JWT's signature with verify and returns its header and
// claims.
func jwtParts(t *testing.T, token string, verify func(digest, signature []byte) bool) (header, claims map[string]any) {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("not a JWT: %q", token)
	}
	for index, into := range []*map[string]any{&header, &claims} {
		decoded, err := base64.RawURLEncoding.DecodeString(parts[index])
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(decoded, into); err != nil {
			t.Fatal(err)
		}
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !verify(digest[:], signature) {
		t.Fatal("the JWT's signature does not verify")
	}
	return header, claims
}

func TestHealthSaysWhichPlatformsAreSetUp(t *testing.T) {
	f := newFixture(t)
	for want, relay := range map[string]*relay{
		`"apns":true,"fcm":true`:   f.relay,
		`"apns":true,"fcm":false`:  newRelay(f.relay.senders[platformAPNs].(*apnsSender), nil, f.clock.now),
		`"apns":false,"fcm":false`: newRelay(nil, nil, f.clock.now),
	} {
		response := httptest.NewRecorder()
		relay.routes().ServeHTTP(response, httptest.NewRequest(http.MethodGet, healthPath, nil))
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), want) ||
			!strings.Contains(response.Body.String(), `"status":"ok"`) {
			t.Fatalf("health = %d %s, want %s", response.Code, response.Body, want)
		}
	}
}

func TestPushRefusesBadRequests(t *testing.T) {
	f := newFixture(t)
	long := strings.Repeat("x", 300)
	manyKeys := map[string]string{}
	for index := range maxDataKeys + 1 {
		manyKeys[fmt.Sprintf("key_%d", index)] = "v"
	}
	fullData := map[string]string{}
	for index := range maxDataKeys {
		fullData[fmt.Sprintf("key_%d", index)] = strings.Repeat("\\", maxDataValue)
	}
	valid := func(change func(fields map[string]any)) string {
		fields := map[string]any{"platform": "apns", "token": apnsToken, "title": "Needs you", "body": "text",
			"data": map[string]string{"project_id": "p1"}}
		change(fields)
		return pushBody(t, fields)
	}
	cases := []struct {
		name, body, code string
	}{
		{"not JSON", `nope`, "invalid_request"},
		{"unknown field", valid(func(f map[string]any) { f["badge"] = 1 }), "invalid_request"},
		{"two documents", valid(func(map[string]any) {}) + `{}`, "invalid_request"},
		{"data value not a string", valid(func(f map[string]any) { f["data"] = map[string]any{"n": 1} }), "invalid_request"},
		{"nested data", valid(func(f map[string]any) { f["data"] = map[string]any{"n": map[string]string{"a": "b"}} }), "invalid_request"},
		{"too large", valid(func(f map[string]any) { f["body"] = strings.Repeat("x", maxRequestBody) }), "invalid_request"},
		{"no platform", valid(func(f map[string]any) { delete(f, "platform") }), "invalid_platform"},
		{"other platform", valid(func(f map[string]any) { f["platform"] = "web" }), "invalid_platform"},
		{"no token", valid(func(f map[string]any) { delete(f, "token") }), "invalid_token"},
		{"short apns token", valid(func(f map[string]any) { f["token"] = "abcdef" }), "invalid_token"},
		{"apns token that is a path", valid(func(f map[string]any) { f["token"] = apnsToken[:60] + "/../x" }), "invalid_token"},
		{"fcm token with a space", valid(func(f map[string]any) { f["platform"] = "fcm"; f["token"] = fcmToken + " x" }), "invalid_token"},
		{"fcm token too long", valid(func(f map[string]any) { f["platform"] = "fcm"; f["token"] = strings.Repeat("a", maxFCMToken+1) }), "invalid_token"},
		{"sandbox on fcm", valid(func(f map[string]any) { f["platform"] = "fcm"; f["token"] = fcmToken; f["sandbox"] = true }), "invalid_request"},
		{"no title", valid(func(f map[string]any) { f["title"] = "  " }), "invalid_title"},
		{"long title", valid(func(f map[string]any) { f["title"] = long }), "invalid_title"},
		{"NUL in title", valid(func(f map[string]any) { f["title"] = "a\x00b" }), "invalid_title"},
		{"long body", valid(func(f map[string]any) { f["body"] = strings.Repeat("x", maxText+1) }), "invalid_body"},
		{"NUL in body", valid(func(f map[string]any) { f["body"] = "a\x00b" }), "invalid_body"},
		{"too many keys", valid(func(f map[string]any) { f["data"] = manyKeys }), "invalid_data"},
		{"odd key", valid(func(f map[string]any) { f["data"] = map[string]string{"Project-ID": "p"} }), "invalid_data"},
		{"apple's key", valid(func(f map[string]any) { f["data"] = map[string]string{"aps": "p"} }), "invalid_data"},
		{"google's key", valid(func(f map[string]any) { f["data"] = map[string]string{"google_x": "p"} }), "invalid_data"},
		{"long value", valid(func(f map[string]any) { f["data"] = map[string]string{"chat": long} }), "invalid_data"},
		{"NUL in value", valid(func(f map[string]any) { f["data"] = map[string]string{"chat": "a\x00"} }), "invalid_data"},
		{"too much altogether", valid(func(f map[string]any) {
			f["data"], f["body"] = fullData, strings.Repeat("\\", maxText)
		}), "payload_too_large"},
	}
	for _, c := range cases {
		response := post(t, f.relay.routes(), "203.0.113.1", c.body)
		if code, _ := errorCode(t, response); response.Code != http.StatusBadRequest || code != c.code {
			t.Errorf("%s: push = %d %s, want 400 %s", c.name, response.Code, response.Body, c.code)
		}
	}
	if len(f.apns.requests)+len(f.google.sends)+len(f.google.grants) != 0 {
		t.Fatal("a bad request reached a push service")
	}
	// A bad request does not use up the caller's allowance either.
	if len(f.relay.perAddr) != 0 {
		t.Fatalf("bad requests were counted: %v", f.relay.perAddr)
	}
}

func TestPushSendsToAPNs(t *testing.T) {
	f := newFixture(t)
	response := post(t, f.relay.routes(), "203.0.113.1", apnsPush(t, apnsToken))
	if response.Code != http.StatusOK || strings.TrimSpace(response.Body.String()) != `{"status":"sent"}` {
		t.Fatalf("push = %d %s", response.Code, response.Body)
	}
	if len(f.apns.requests) != 1 || len(f.sandbox.requests) != 0 {
		t.Fatalf("apns got %d requests, sandbox %d", len(f.apns.requests), len(f.sandbox.requests))
	}
	request := f.apns.requests[0]
	if request.ProtoMajor != 2 {
		t.Errorf("apns was reached over HTTP/%d", request.ProtoMajor)
	}
	if request.Method != http.MethodPost || request.URL.Path != "/3/device/"+apnsToken {
		t.Errorf("request = %s %s", request.Method, request.URL.Path)
	}
	for header, want := range map[string]string{"apns-topic": defaultTopic, "apns-push-type": "alert", "apns-priority": "10"} {
		if got := request.Header.Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
	scheme, token, _ := strings.Cut(request.Header.Get("Authorization"), " ")
	if scheme != "bearer" {
		t.Fatalf("authorization scheme = %q", scheme)
	}
	parts := strings.Split(token, ".")
	header, claims := jwtParts(t, token, func(digest, signature []byte) bool {
		// Raw r||s, 32 bytes each, as JWT wants it.
		return len(signature) == 64 && ecdsa.Verify(&f.apnsKey.PublicKey, digest,
			new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:]))
	})
	if len(parts) != 3 || header["alg"] != "ES256" || header["kid"] != "KEYID12345" {
		t.Errorf("JWT header = %v", header)
	}
	if claims["iss"] != "TEAMID6789" || claims["iat"] != float64(testStart.Unix()) || len(claims) != 2 {
		t.Errorf("JWT claims = %v", claims)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(f.apns.bodies[0]), &payload); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"aps":        map[string]any{"alert": map[string]any{"title": "Needs you", "body": "A <plan> & a question"}, "sound": "default", "category": "work"},
		"project_id": "p1", "feature_id": "f2",
	}
	if fmt.Sprint(payload) != fmt.Sprint(want) {
		t.Errorf("payload = %v, want %v", payload, want)
	}
}

func TestPushSendsDevelopmentBuildsToTheSandbox(t *testing.T) {
	f := newFixture(t)
	body := pushBody(t, map[string]any{"platform": "apns", "token": apnsToken, "title": "Needs you", "sandbox": true})
	if response := post(t, f.relay.routes(), "203.0.113.1", body); response.Code != http.StatusOK {
		t.Fatalf("push = %d %s", response.Code, response.Body)
	}
	if len(f.apns.requests) != 0 || len(f.sandbox.requests) != 1 {
		t.Fatalf("apns got %d requests, sandbox %d", len(f.apns.requests), len(f.sandbox.requests))
	}
	if f.sandbox.bodies[0] != `{"aps":{"alert":{"title":"Needs you"},"category":"work","sound":"default"}}` {
		t.Errorf("payload = %s", f.sandbox.bodies[0])
	}
}

func TestAPNsProviderTokenIsKeptAndRenewed(t *testing.T) {
	f := newFixture(t)
	send := func() string {
		t.Helper()
		if response := post(t, f.relay.routes(), "203.0.113.1", apnsPush(t, apnsToken)); response.Code != http.StatusOK {
			t.Fatalf("push = %d %s", response.Code, response.Body)
		}
		return f.apns.requests[len(f.apns.requests)-1].Header.Get("Authorization")
	}
	first := send()
	f.clock.advance(39 * time.Minute)
	if send() != first {
		t.Fatal("a 39-minute-old provider token was replaced")
	}
	f.clock.advance(2 * time.Minute)
	renewed := send()
	if renewed == first {
		t.Fatal("a 41-minute-old provider token was used again")
	}
	// Apple calls the token stale: a fresh one is made and the push sent again.
	f.clock.advance(time.Minute)
	f.apns.answers = []upstreamAnswer{{http.StatusForbidden, `{"reason":"ExpiredProviderToken"}`}}
	if again := send(); again == renewed || len(f.apns.requests) != 5 {
		t.Fatalf("after ExpiredProviderToken: %d requests, same token %t", len(f.apns.requests), again == renewed)
	}
}

func TestPushSendsToFCM(t *testing.T) {
	f := newFixture(t)
	response := post(t, f.relay.routes(), "203.0.113.1", fcmPush(t, fcmToken))
	if response.Code != http.StatusOK || strings.TrimSpace(response.Body.String()) != `{"status":"sent"}` {
		t.Fatalf("push = %d %s", response.Code, response.Body)
	}
	if len(f.google.grants) != 1 || len(f.google.sends) != 1 {
		t.Fatalf("google got %d grants and %d sends", len(f.google.grants), len(f.google.sends))
	}
	grant := f.google.sends[0]
	if grant.Method != http.MethodPost || grant.URL.Path != "/v1/projects/test-project/messages:send" {
		t.Errorf("request = %s %s", grant.Method, grant.URL.Path)
	}
	if got := grant.Header.Get("Authorization"); got != "Bearer access-1" {
		t.Errorf("authorization = %q", got)
	}
	form := f.relay.senders[platformFCM].(*fcmSender)
	values := parseForm(t, f.google.grants[0])
	if values["grant_type"] != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
		t.Errorf("grant_type = %q", values["grant_type"])
	}
	header, claims := jwtParts(t, values["assertion"], func(digest, signature []byte) bool {
		return rsa.VerifyPKCS1v15(&f.fcmKey.PublicKey, crypto.SHA256, digest, signature) == nil
	})
	if header["alg"] != "RS256" || header["typ"] != "JWT" || header["kid"] != "rsa-key-id" {
		t.Errorf("JWT header = %v", header)
	}
	wantClaims := map[string]any{
		"iss": "relay@test-project.iam.gserviceaccount.com", "scope": fcmScope, "aud": form.tokenURL,
		"iat": float64(testStart.Unix()), "exp": float64(testStart.Add(time.Hour).Unix()),
	}
	if fmt.Sprint(claims) != fmt.Sprint(wantClaims) {
		t.Errorf("JWT claims = %v, want %v", claims, wantClaims)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(f.google.sendBodies[0]), &payload); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"message": map[string]any{
		"token":        fcmToken,
		"notification": map[string]any{"title": "Needs you", "body": "A plan is ready"},
		"data":         map[string]any{"project_id": "p1", "chat": "c3"},
		"android":      map[string]any{"priority": "HIGH"},
	}}
	if fmt.Sprint(payload) != fmt.Sprint(want) {
		t.Errorf("payload = %v, want %v", payload, want)
	}
}

func parseForm(t *testing.T, body string) map[string]string {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/token", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if err := request.ParseForm(); err != nil {
		t.Fatal(err)
	}
	values := map[string]string{}
	for key := range request.PostForm {
		values[key] = request.PostForm.Get(key)
	}
	return values
}

func TestFCMAccessTokenIsKeptUntilNearExpiry(t *testing.T) {
	f := newFixture(t)
	send := func() string {
		t.Helper()
		if response := post(t, f.relay.routes(), "203.0.113.1", fcmPush(t, fcmToken)); response.Code != http.StatusOK {
			t.Fatalf("push = %d %s", response.Code, response.Body)
		}
		return f.google.sends[len(f.google.sends)-1].Header.Get("Authorization")
	}
	if send() != "Bearer access-1" {
		t.Fatal("no access token on the first push")
	}
	f.clock.advance(54 * time.Minute)
	if got := send(); got != "Bearer access-1" || len(f.google.grants) != 1 {
		t.Fatalf("after 54 minutes: %q, %d grants", got, len(f.google.grants))
	}
	f.clock.advance(2 * time.Minute)
	if got := send(); got != "Bearer access-2" || len(f.google.grants) != 2 {
		t.Fatalf("after 56 minutes: %q, %d grants", got, len(f.google.grants))
	}
	// Google refuses the token early: a new one is fetched and the push sent again.
	f.google.answers = []upstreamAnswer{{http.StatusUnauthorized, `{"error":{"code":401,"status":"UNAUTHENTICATED"}}`}}
	if got := send(); got != "Bearer access-3" || len(f.google.sends) != 5 {
		t.Fatalf("after a 401: %q, %d sends", got, len(f.google.sends))
	}
}

func TestPushSaysWhatBecameOfIt(t *testing.T) {
	fcmError := func(status int, name, detail, message string) upstreamAnswer {
		details := ""
		if detail != "" {
			details = `,"details":[{"@type":"type.googleapis.com/google.firebase.fcm.v1.FcmError","errorCode":"` + detail + `"}]`
		}
		return upstreamAnswer{status, fmt.Sprintf(`{"error":{"code":%d,"message":%q,"status":%q%s}}`, status, message, name, details)}
	}
	cases := []struct {
		name     string
		platform string
		answer   upstreamAnswer
		status   int
		code     string
		reason   string
	}{
		{"apns unregistered", "apns", upstreamAnswer{410, `{"reason":"Unregistered","timestamp":1}`}, 410, "token_unregistered", "apns 410 Unregistered"},
		{"apns expired token", "apns", upstreamAnswer{410, `{"reason":"ExpiredToken"}`}, 410, "token_unregistered", "apns 410 ExpiredToken"},
		{"apns bad device token", "apns", upstreamAnswer{400, `{"reason":"BadDeviceToken"}`}, 410, "token_unregistered", "apns 400 BadDeviceToken"},
		{"apns token of another app", "apns", upstreamAnswer{400, `{"reason":"DeviceTokenNotForTopic"}`}, 400, "push_rejected", "apns 400 DeviceTokenNotForTopic"},
		{"apns bad message", "apns", upstreamAnswer{400, `{"reason":"PayloadEmpty"}`}, 400, "push_rejected", "apns 400 PayloadEmpty"},
		{"apns too large", "apns", upstreamAnswer{413, `{"reason":"PayloadTooLarge"}`}, 400, "push_rejected", "apns 413 PayloadTooLarge"},
		{"apns refuses our key", "apns", upstreamAnswer{403, `{"reason":"InvalidProviderToken"}`}, 502, "push_unavailable", "apns 403 InvalidProviderToken"},
		{"apns throttles the device", "apns", upstreamAnswer{429, `{"reason":"TooManyRequests"}`}, 502, "push_unavailable", "apns 429 TooManyRequests"},
		{"apns down", "apns", upstreamAnswer{503, `{"reason":"ServiceUnavailable"}`}, 502, "push_unavailable", "apns 503 ServiceUnavailable"},
		{"apns answers nonsense", "apns", upstreamAnswer{500, `<html>`}, 502, "push_unavailable", "apns 500 "},

		{"fcm unregistered", "fcm", fcmError(404, "NOT_FOUND", "UNREGISTERED", "Requested entity was not found."), 410, "token_unregistered", "fcm 404 UNREGISTERED"},
		{"fcm not found", "fcm", fcmError(404, "NOT_FOUND", "", "Requested entity was not found."), 410, "token_unregistered", "fcm 404 NOT_FOUND"},
		{"fcm invalid registration", "fcm", fcmError(400, "INVALID_ARGUMENT", "INVALID_ARGUMENT", "The registration token is not a valid FCM registration token"), 410, "token_unregistered", "fcm 400 INVALID_ARGUMENT"},
		{"fcm token of another project", "fcm", fcmError(403, "PERMISSION_DENIED", "SENDER_ID_MISMATCH", "SenderId mismatch"), 400, "push_rejected", "fcm 403 SENDER_ID_MISMATCH"},
		{"fcm bad message", "fcm", fcmError(400, "INVALID_ARGUMENT", "INVALID_ARGUMENT", "Invalid value at 'message.data'"), 400, "push_rejected", "fcm 400 INVALID_ARGUMENT"},
		{"fcm unknown project", "fcm", fcmError(404, "NOT_FOUND", "", "Project not found"), 502, "push_unavailable", "fcm 404 NOT_FOUND"},
		{"fcm refuses our account", "fcm", fcmError(403, "PERMISSION_DENIED", "", "Permission denied"), 502, "push_unavailable", "fcm 403 PERMISSION_DENIED"},
		{"fcm quota", "fcm", fcmError(429, "RESOURCE_EXHAUSTED", "QUOTA_EXCEEDED", "Quota exceeded"), 502, "push_unavailable", "fcm 429 QUOTA_EXCEEDED"},
		{"fcm down", "fcm", fcmError(503, "UNAVAILABLE", "UNAVAILABLE", "The service is unavailable"), 502, "push_unavailable", "fcm 503 UNAVAILABLE"},
	}
	for _, c := range cases {
		f := newFixture(t)
		body := apnsPush(t, apnsToken)
		if c.platform == "fcm" {
			body = fcmPush(t, fcmToken)
			f.google.answers = []upstreamAnswer{c.answer}
		} else {
			f.apns.answers = []upstreamAnswer{c.answer}
		}
		response := post(t, f.relay.routes(), "203.0.113.1", body)
		code, reason := errorCode(t, response)
		if response.Code != c.status || code != c.code || reason != c.reason {
			t.Errorf("%s: push = %d %s, want %d %s (%s)", c.name, response.Code, response.Body, c.status, c.code, c.reason)
		}
	}
}

func TestPushSurvivesAnUnreachablePushService(t *testing.T) {
	f := newFixture(t)
	f.google.grantCode = http.StatusBadRequest
	response := post(t, f.relay.routes(), "203.0.113.1", fcmPush(t, fcmToken))
	if code, _ := errorCode(t, response); response.Code != http.StatusBadGateway || code != "push_unavailable" || len(f.google.sends) != 0 {
		t.Fatalf("with no access token: %d %s", response.Code, response.Body)
	}
	apns := f.relay.senders[platformAPNs].(*apnsSender)
	apns.url = "http://127.0.0.1:1"
	response = post(t, f.relay.routes(), "203.0.113.1", apnsPush(t, apnsToken))
	if code, _ := errorCode(t, response); response.Code != http.StatusBadGateway || code != "push_unavailable" {
		t.Fatalf("with apns unreachable: %d %s", response.Code, response.Body)
	}
}

func TestPushWithoutAPlatformSetUp(t *testing.T) {
	f := newFixture(t)
	t.Setenv("APNS_KEY_FILE", "")
	t.Setenv("FCM_SERVICE_ACCOUNT_FILE", filepath.Join(t.TempDir(), "not-there.json"))
	apns, err := apnsFromEnvironment(http.DefaultClient, f.clock.now)
	if apns != nil || err != nil {
		t.Fatalf("apns with no key file = %v, %v", apns, err)
	}
	fcm, err := fcmFromEnvironment(http.DefaultClient, f.clock.now)
	if fcm != nil || err != nil {
		t.Fatalf("fcm with a missing file = %v, %v", fcm, err)
	}
	relay := newRelay(apns, f.relay.senders[platformFCM].(*fcmSender), f.clock.now)
	response := post(t, relay.routes(), "203.0.113.1", apnsPush(t, apnsToken))
	if code, _ := errorCode(t, response); response.Code != http.StatusServiceUnavailable || code != "platform_not_configured" {
		t.Fatalf("apns push = %d %s", response.Code, response.Body)
	}
	if response := post(t, relay.routes(), "203.0.113.1", fcmPush(t, fcmToken)); response.Code != http.StatusOK {
		t.Fatalf("fcm push = %d %s", response.Code, response.Body)
	}
}

func TestBrokenSecretsStopTheRelay(t *testing.T) {
	f := newFixture(t)
	directory := t.TempDir()
	write := func(name string, contents []byte) string {
		t.Helper()
		path := filepath.Join(directory, name)
		if err := os.WriteFile(path, contents, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	rsaAsP8 := write("rsa.p8", pkcs8(t, f.fcmKey))
	account := map[string]string{"client_email": "a@b.c", "private_key": string(pkcs8(t, f.apnsKey))}
	ecAccount, _ := json.Marshal(account)

	t.Setenv("APNS_KEY_FILE", write("junk.p8", []byte("not a key")))
	if _, err := apnsFromEnvironment(http.DefaultClient, time.Now); err == nil {
		t.Error("a junk .p8 was accepted")
	}
	t.Setenv("APNS_KEY_FILE", rsaAsP8)
	if _, err := apnsFromEnvironment(http.DefaultClient, time.Now); err == nil {
		t.Error("an RSA key was accepted as the APNs key")
	}
	t.Setenv("APNS_KEY_FILE", write("good.p8", pkcs8(t, f.apnsKey)))
	t.Setenv("APNS_TEAM_ID", "")
	if _, err := apnsFromEnvironment(http.DefaultClient, time.Now); err == nil {
		t.Error("APNs was set up without a team ID")
	}

	for name, contents := range map[string][]byte{
		"not JSON": []byte("nope"), "no key": []byte(`{"client_email":"a@b.c"}`), "an EC key": ecAccount,
	} {
		t.Setenv("FCM_SERVICE_ACCOUNT_FILE", write("account.json", contents))
		if _, err := fcmFromEnvironment(http.DefaultClient, time.Now); err == nil {
			t.Errorf("a service account that is %s was accepted", name)
		}
	}
	// A service account without a project needs FCM_PROJECT_ID.
	account["private_key"] = string(pkcs8(t, f.fcmKey))
	noProject, _ := json.Marshal(account)
	t.Setenv("FCM_SERVICE_ACCOUNT_FILE", write("account.json", noProject))
	if _, err := fcmFromEnvironment(http.DefaultClient, time.Now); err == nil {
		t.Error("a service account with no project was accepted")
	}
	t.Setenv("FCM_PROJECT_ID", "named-project")
	t.Setenv("GOOGLE_TOKEN_URL", "")
	fcm, err := fcmFromEnvironment(http.DefaultClient, time.Now)
	if err != nil || fcm.projectID != "named-project" || fcm.tokenURL != googleToken {
		t.Errorf("fcm = %+v, %v", fcm, err)
	}
}

func TestPushLimitsEachPhone(t *testing.T) {
	f := newFixture(t)
	other := strings.Repeat("ab", 32)
	for index := range pushesPerDevice {
		// From many servers, so that only the phone's limit is in play.
		address := fmt.Sprintf("203.0.113.%d", index%200)
		if response := post(t, f.relay.routes(), address, apnsPush(t, apnsToken)); response.Code != http.StatusOK {
			t.Fatalf("push %d = %d %s", index, response.Code, response.Body)
		}
	}
	f.clock.advance(10 * time.Minute)
	response := post(t, f.relay.routes(), "198.51.100.7", apnsPush(t, apnsToken))
	if code, _ := errorCode(t, response); response.Code != http.StatusTooManyRequests || code != "too_many_pushes" {
		t.Fatalf("push over the limit = %d %s", response.Code, response.Body)
	}
	if response.Header().Get("Retry-After") != "3001" {
		t.Errorf("Retry-After = %q", response.Header().Get("Retry-After"))
	}
	if len(f.apns.requests) != pushesPerDevice {
		t.Fatalf("apns got %d requests", len(f.apns.requests))
	}
	// Another phone is not held back, nor is the same token on the other platform's count.
	if response := post(t, f.relay.routes(), "198.51.100.7", apnsPush(t, other)); response.Code != http.StatusOK {
		t.Fatalf("another phone = %d %s", response.Code, response.Body)
	}
	f.clock.advance(51 * time.Minute)
	if response := post(t, f.relay.routes(), "198.51.100.7", apnsPush(t, apnsToken)); response.Code != http.StatusOK {
		t.Fatalf("after the window = %d %s", response.Code, response.Body)
	}
}

func TestPushLimitsEachCaller(t *testing.T) {
	f := newFixture(t)
	token := func(index int) string { return fmt.Sprintf("%064x", index+1) }
	for index := range pushesPerIP {
		if response := post(t, f.relay.routes(), "198.51.100.9, 203.0.113.1", apnsPush(t, token(index))); response.Code != http.StatusOK {
			t.Fatalf("push %d = %d %s", index, response.Code, response.Body)
		}
	}
	response := post(t, f.relay.routes(), "203.0.113.1", apnsPush(t, token(pushesPerIP)))
	if code, _ := errorCode(t, response); response.Code != http.StatusTooManyRequests || code != "too_many_pushes" {
		t.Fatalf("push over the limit = %d %s", response.Code, response.Body)
	}
	// A refused push counts against nobody.
	if len(f.relay.perDevice) != pushesPerIP {
		t.Errorf("%d phones were counted", len(f.relay.perDevice))
	}
	if response := post(t, f.relay.routes(), "203.0.113.2", apnsPush(t, token(pushesPerIP))); response.Code != http.StatusOK {
		t.Fatalf("another caller = %d %s", response.Code, response.Body)
	}
	f.clock.advance(pushWindow + time.Second)
	if response := post(t, f.relay.routes(), "203.0.113.1", apnsPush(t, token(0))); response.Code != http.StatusOK {
		t.Fatalf("after the window = %d %s", response.Code, response.Body)
	}
	if len(f.relay.perAddr) != 1 || len(f.relay.perDevice) != 1 {
		t.Errorf("old counts were kept: %d callers, %d phones", len(f.relay.perAddr), len(f.relay.perDevice))
	}
}

func TestLogNamesNoTokenAndNoText(t *testing.T) {
	f := newFixture(t)
	var logged strings.Builder
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(io.Discard) })
	f.apns.answers = []upstreamAnswer{{}, {410, `{"reason":"Unregistered"}`}}
	f.apns.answers[0].status = http.StatusOK
	for _, body := range []string{apnsPush(t, apnsToken), apnsPush(t, apnsToken), fcmPush(t, fcmToken)} {
		post(t, f.relay.routes(), "203.0.113.1", body)
	}
	output := logged.String()
	if strings.Count(output, "\n") != 3 || !strings.Contains(output, "apns 410 Unregistered") {
		t.Fatalf("log = %q", output)
	}
	for _, secret := range []string{apnsToken, apnsToken[:16], apnsToken[48:], fcmToken, fcmToken[:16], "Needs you", "question", "plan", "p1"} {
		if strings.Contains(output, secret) {
			t.Errorf("the log holds %q: %s", secret, output)
		}
	}
}

func TestClientAddressIsWhatTheProxySaw(t *testing.T) {
	for _, test := range []struct{ forwarded, remote, want string }{
		{"203.0.113.7", "10.0.0.2:4000", "203.0.113.7"},
		// What the caller wrote itself comes first; the proxy's own is last.
		{"198.51.100.1, 203.0.113.7", "10.0.0.2:4000", "203.0.113.7"},
		{"", "203.0.113.9:4000", "203.0.113.9"},
		// One household's IPv6 addresses are one caller.
		{"2001:db8:1:2:aaaa::1", "10.0.0.2:4000", "2001:db8:1:2::/64"},
		{"2001:db8:1:2:bbbb::9", "10.0.0.2:4000", "2001:db8:1:2::/64"},
	} {
		request := httptest.NewRequest(http.MethodPost, pushPath, nil)
		request.RemoteAddr = test.remote
		if test.forwarded != "" {
			request.Header.Set("X-Forwarded-For", test.forwarded)
		}
		if got := clientAddress(request); got != test.want {
			t.Errorf("clientAddress(%q, %q) = %q, want %q", test.forwarded, test.remote, got, test.want)
		}
	}
}

func TestAPNsTokenCountsAsOnePhoneHoweverItIsCased(t *testing.T) {
	lower := pushRequest{Platform: platformAPNs, Token: strings.Repeat("ab", 32), Title: "t"}
	upper := pushRequest{Platform: platformAPNs, Token: strings.Repeat("AB", 32), Title: "t"}
	if code, text := validate(&lower); code != "" {
		t.Fatal(code, text)
	}
	if code, text := validate(&upper); code != "" {
		t.Fatal(code, text)
	}
	if deviceKey(platformAPNs, lower.Token) != deviceKey(platformAPNs, upper.Token) {
		t.Fatal("the same token in another case counts as another phone")
	}
}

func TestPushWantsJSON(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, pushPath, strings.NewReader("{}"))
	request.Header.Set("Content-Type", "text/plain")
	response := httptest.NewRecorder()
	newRelay(nil, nil, time.Now).routes().ServeHTTP(response, request)
	if response.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("push = %d", response.Code)
	}
}
