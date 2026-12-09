package chatgpt

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// service stands in for openai's sign-in: it trades codes and refresh tokens, publishes its key and takes revocations.
type service struct {
	*httptest.Server
	key     *rsa.PrivateKey
	forms   []url.Values
	nonce   string
	subject string
	refuse  string
}

func newService(t *testing.T) *service {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	s := &service{key: key, subject: "user-1"}
	mux := http.NewServeMux()
	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{"kty": "RSA", "kid": "k1", "n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()), "e": "AQAB"}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		s.forms = append(s.forms, r.PostForm)
		if s.refuse != "" {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{"error": s.refuse})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"access_token": "access-" + r.PostForm.Get("grant_type"), "refresh_token": "refresh-" + r.PostForm.Get("grant_type"),
			"id_token": s.token(r.PostForm.Get("client_id")), "token_type": "Bearer", "expires_in": 3600,
			"scope": "chatgpt.tokens.use.direct email offline_access openid profile resource.invoke",
		})
	})
	mux.HandleFunc("/revoke", func(_ http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		s.forms = append(s.forms, r.PostForm)
	})
	s.Server = httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

// token signs an id token for a client with the nonce of the attempt under way.
func (s *service) token(client string) string {
	part := func(value any) string {
		b, _ := json.Marshal(value)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	body := part(map[string]string{"alg": "RS256", "kid": "k1"}) + "." + part(map[string]any{"iss": s.URL, "sub": s.subject, "aud": client, "exp": time.Now().Add(time.Hour).Unix(), "nonce": s.nonce, "email": "user@example.com"})
	digest := sha256.Sum256([]byte(body))
	signature, _ := rsa.SignPKCS1v15(rand.Reader, s.key, crypto.SHA256, digest[:])
	return body + "." + base64.RawURLEncoding.EncodeToString(signature)
}

func (s *service) account(t *testing.T) Account {
	return Account{Directory: filepath.Join(t.TempDir(), "chatgpt"), Name: "chatgpt", HTTP: s.Client(), Endpoints: Endpoints{Issuer: s.URL, Authorize: s.URL + "/authorize", Token: s.URL + "/token", Revoke: s.URL + "/revoke", Keys: s.URL + "/keys"}}
}

// browse answers an attempt the way the browser does once the user has agreed.
func (s *service) browse(t *testing.T, attempt *Attempt, client string) {
	t.Helper()
	asked, err := url.Parse(attempt.URL)
	if err != nil {
		t.Fatal(err)
	}
	query := asked.Query()
	s.nonce = query.Get("nonce")
	answer := url.Values{"code": {"code-1"}, "state": {query.Get("state")}}
	if client != "" {
		answer.Set("client_id", client)
	}
	stray, err := http.Get(query.Get("redirect_uri") + "?code=x&state=guessed")
	if err != nil || stray.StatusCode != http.StatusBadRequest {
		t.Fatalf("an answer with another state was taken: %v %v", stray, err)
	}
	stray.Body.Close()
	response, err := http.Get(query.Get("redirect_uri") + "?" + answer.Encode())
	if err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("the callback refused the browser: %v %v", response, err)
	}
	response.Body.Close()
}

// TestASignInRegistersAClientAndKeepsItForTheNext walks a first sign-in and a second one.
func TestASignInRegistersAClientAndKeepsItForTheNext(t *testing.T) {
	s := newService(t)
	a := s.account(t)
	first, err := a.Begin("Wraith")
	if err != nil {
		t.Fatal(err)
	}
	asked, _ := url.Parse(first.URL)
	query := asked.Query()
	if query.Get("client_id") != "dynamic_agent_client" || query.Get("agent_name_hint") != "Wraith" || !strings.HasPrefix(query.Get("ext_agent_host_id"), "urn:uuid:") || query.Get("resource") != "https://api.openai.com/v1" || query.Get("code_challenge_method") != "S256" || !strings.HasPrefix(query.Get("redirect_uri"), "http://127.0.0.1:") || !strings.HasSuffix(query.Get("redirect_uri"), "/auth/callback") || !strings.Contains(query.Get("scope"), "chatgpt.tokens.use.direct") {
		t.Fatalf("a first sign-in asked for the wrong things: %v", query)
	}
	s.browse(t, first, "oaiapp_1")
	r, fresh, err := first.Wait(t.Context())
	if err != nil || !fresh || r.ClientID != "oaiapp_1" || r.Subject != "user-1" || r.Email != "user@example.com" || !r.Plan() || r.AccessToken != "access-authorization_code" {
		t.Fatalf("first sign-in: %+v %v %v", r, fresh, err)
	}
	if form := s.forms[0]; form.Get("client_id") != "oaiapp_1" || form.Get("code") != "code-1" || form.Get("code_verifier") == "" || form.Get("redirect_uri") != query.Get("redirect_uri") {
		t.Fatalf("the code was traded with the wrong form: %v", form)
	}
	info, err := os.Stat(a.file(".json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the record is not the owner's alone: %v %v", info, err)
	}

	second, err := a.Begin("Wraith")
	if err != nil {
		t.Fatal(err)
	}
	asked, _ = url.Parse(second.URL)
	again := asked.Query()
	if again.Get("client_id") != "oaiapp_1" || again.Has("agent_name_hint") || again.Get("id_token_hint") != r.IDToken || again.Get("login_hint") != "user@example.com" || again.Get("ext_agent_host_id") != query.Get("ext_agent_host_id") || again.Get("state") == query.Get("state") {
		t.Fatalf("a later sign-in did not reuse the registration: %v", again)
	}
	s.subject = "user-2"
	s.browse(t, second, "")
	if _, _, err := second.Wait(t.Context()); err == nil || !strings.Contains(err.Error(), "another chatgpt account") {
		t.Fatalf("another account replaced the profile's: %v", err)
	}
	if kept, _ := a.Record(); kept.Subject != "user-1" {
		t.Fatalf("the record changed: %+v", kept)
	}
}

// TestATokenIsRenewedBeforeItRunsOutAndForgottenWhenItCannotBe covers the refresh and the sign-out.
func TestATokenIsRenewedBeforeItRunsOutAndForgottenWhenItCannotBe(t *testing.T) {
	s := newService(t)
	a := s.account(t)
	if _, err := a.Token(t.Context()); !errors.Is(err, ErrSignedOut) {
		t.Fatalf("a profile that never signed in: %v", err)
	}
	stale := Record{ClientID: "oaiapp_1", Subject: "user-1", AccessToken: "old", RefreshToken: "renew-me", ExpiresIn: 3600, Scopes: []string{planScope}, SavedAt: time.Now().Add(-58 * time.Minute)}
	if err := a.save(stale); err != nil {
		t.Fatal(err)
	}
	token, err := a.Token(t.Context())
	if err != nil || token != "access-refresh_token" {
		t.Fatalf("renewal: %q %v", token, err)
	}
	if form := s.forms[0]; form.Get("grant_type") != "refresh_token" || form.Get("client_id") != "oaiapp_1" || form.Get("refresh_token") != "renew-me" || form.Get("resource") != "https://api.openai.com/v1" || form.Has("scope") {
		t.Fatalf("the renewal form: %v", form)
	}
	if again, err := a.Token(t.Context()); err != nil || again != token || len(s.forms) != 1 {
		t.Fatalf("a token with time left was renewed again: %q %v %d", again, err, len(s.forms))
	}

	confirmed, err := a.SignOut(context.Background())
	if kept, _ := a.Record(); err != nil || !confirmed || kept.AccessToken != "" || kept.RefreshToken != "" || kept.ClientID != "oaiapp_1" || s.forms[1].Get("token") != "refresh-refresh_token" || s.forms[1].Get("token_type_hint") != "refresh_token" {
		t.Fatalf("sign-out: %v %v %+v %v", confirmed, err, kept, s.forms[1])
	}

	stale.SavedAt = time.Now().Add(-2 * time.Hour)
	if err := a.save(stale); err != nil {
		t.Fatal(err)
	}
	s.refuse = "refresh_token_reused"
	if _, err := a.Token(t.Context()); err == nil || !strings.Contains(err.Error(), "/login") {
		t.Fatalf("a spent refresh token: %v", err)
	}
	if kept, _ := a.Record(); kept.RefreshToken != "" || kept.ClientID != "oaiapp_1" {
		t.Fatalf("a spent token was kept or the client lost: %+v", kept)
	}
}
