package chatgpt

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Attempt is one sign-in under way: the browser has the address and this machine waits for its answer.
type Attempt struct {
	URL string

	account                          Account
	saved                            Record
	host, state, nonce, verifier, to string
	server                           *http.Server
	answer                           chan url.Values
}

// secret returns fresh random text for a state, a nonce or a verifier.
func secret() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// Begin opens the listener the browser answers to and builds the address to sign in at. a profile that signed in
// before keeps its client; a new one is registered for the user as part of the sign-in.
func (a Account) Begin(app string) (*Attempt, error) {
	saved, err := a.Record()
	if err != nil {
		return nil, err
	}
	t := &Attempt{account: a, saved: saved, host: saved.Host, answer: make(chan url.Values, 1)}
	if t.host == "" {
		if t.host, err = a.host(); err != nil {
			return nil, err
		}
	}
	for _, made := range []*string{&t.state, &t.nonce, &t.verifier} {
		if *made, err = secret(); err != nil {
			return nil, err
		}
	}

	// openai's example port first; any free one where that is taken.
	listener, err := net.Listen("tcp", "127.0.0.1:1455")
	if err != nil {
		if listener, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
			return nil, err
		}
	}
	t.to = fmt.Sprintf("http://127.0.0.1:%d/auth/callback", listener.Addr().(*net.TCPAddr).Port)

	challenge := sha256.Sum256([]byte(t.verifier))
	query := url.Values{
		"client_id": {registration}, "ext_agent_host_id": {t.host}, "response_type": {"code"}, "redirect_uri": {t.to},
		"scope": {scopes}, "resource": {resource}, "state": {t.state}, "nonce": {t.nonce},
		"code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])},
	}
	if saved.ClientID == "" {
		query.Set("agent_name_hint", app)
	} else {
		query.Set("client_id", saved.ClientID)
		if saved.IDToken != "" {
			query.Set("id_token_hint", saved.IDToken)
		}
		if saved.Email != "" {
			query.Set("login_hint", saved.Email)
		}
	}
	t.URL = a.Endpoints.Authorize + "?" + query.Encode()

	mux := http.NewServeMux()
	mux.HandleFunc("/auth/callback", func(w http.ResponseWriter, r *http.Request) {
		answer := r.URL.Query()
		// an answer that does not carry this attempt's state is not the browser's and ends nothing.
		if r.Method != http.MethodGet || subtle.ConstantTimeCompare([]byte(answer.Get("state")), []byte(t.state)) != 1 {
			http.Error(w, "this is not the sign-in wraith is waiting for", http.StatusBadRequest)
			return
		}
		select {
		case t.answer <- answer:
		default:
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, "wraith has the answer. you can close this tab and go back to the terminal.\n")
	})
	t.server = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go t.server.Serve(listener)
	return t, nil
}

// Close stops listening for the browser.
func (t *Attempt) Close() { t.server.Close() }

// Wait takes the browser's answer, trades its code for tokens, checks who signed in and saves the record.
// it reports whether this is the profile's first sign-in.
func (t *Attempt) Wait(ctx context.Context) (Record, bool, error) {
	defer t.Close()
	var answer url.Values
	select {
	case <-ctx.Done():
		return Record{}, false, errors.New("the chatgpt sign-in was not finished in the browser")
	case answer = <-t.answer:
	}
	if problem := answer.Get("error"); problem == "access_denied" {
		return Record{}, false, errors.New("the chatgpt sign-in was declined in the browser")
	} else if problem != "" {
		return Record{}, false, fmt.Errorf("the chatgpt sign-in failed: %s", problem[:min(len(problem), 80)])
	}

	client := answer.Get("client_id")
	switch {
	case t.saved.ClientID == "" && (client == "" || client == registration):
		return Record{}, false, errors.New("openai returned no client for this sign-in; run /login again")
	case t.saved.ClientID != "" && client != "" && client != t.saved.ClientID:
		return Record{}, false, errors.New("the browser answered for another client than this profile's; nothing was changed")
	case t.saved.ClientID != "":
		client = t.saved.ClientID
	}

	var fresh granted
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {client}, "code": {answer.Get("code")}, "code_verifier": {t.verifier}, "redirect_uri": {t.to}, "resource": {resource}}
	if err := t.account.post(ctx, t.account.Endpoints.Token, form, &fresh); err != nil {
		return Record{}, false, err
	}
	who, err := t.account.identity(ctx, fresh.IDToken, client, t.nonce)
	if err != nil {
		return Record{}, false, err
	}
	if t.saved.Subject != "" && who.Subject != t.saved.Subject {
		return Record{}, false, errors.New("another chatgpt account signed in than the one this profile holds; nothing was changed. use /logout first, or a profile of its own")
	}

	r := Record{Email: who.Email, Issuer: who.Issuer, Subject: who.Subject, ClientID: client, Host: t.host, IDToken: fresh.IDToken, AccessToken: fresh.AccessToken, RefreshToken: fresh.RefreshToken, TokenType: fresh.TokenType, ExpiresIn: fresh.ExpiresIn, Scopes: strings.Fields(fresh.Scope), SavedAt: time.Now().UTC()}
	if r.AccessToken == "" {
		return Record{}, false, errors.New("openai returned no access token for this sign-in")
	}
	err = t.account.locked(func() error { return t.account.save(r) })
	return r, t.saved.Subject == "", err
}

// claims are the parts of an id token that say who signed in and for which client.
type claims struct {
	Issuer   string          `json:"iss"`
	Subject  string          `json:"sub"`
	Audience json.RawMessage `json:"aud"`
	Expires  int64           `json:"exp"`
	Nonce    string          `json:"nonce"`
	Email    string          `json:"email"`
}

// identity checks an id token against the service's published keys and returns who it names.
func (a Account) identity(ctx context.Context, token, client, nonce string) (claims, error) {
	bad := errors.New("openai's id token could not be verified; nothing was saved")
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return claims{}, bad
	}
	var decoded [3][]byte
	for i, part := range parts {
		var err error
		if decoded[i], err = base64.RawURLEncoding.DecodeString(part); err != nil {
			return claims{}, bad
		}
	}
	var header struct {
		Algorithm string `json:"alg"`
		Key       string `json:"kid"`
	}
	var who claims
	if json.Unmarshal(decoded[0], &header) != nil || json.Unmarshal(decoded[1], &who) != nil || header.Algorithm != "RS256" {
		return claims{}, bad
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, a.Endpoints.Keys, nil)
	if err != nil {
		return claims{}, err
	}
	response, err := a.HTTP.Do(request)
	if err != nil {
		return claims{}, errors.New("openai's signing keys could not be fetched; nothing was saved")
	}
	defer response.Body.Close()
	var set struct {
		Keys []struct {
			Kind     string `json:"kty"`
			ID       string `json:"kid"`
			Modulus  string `json:"n"`
			Exponent string `json:"e"`
		} `json:"keys"`
	}
	if response.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&set) != nil {
		return claims{}, errors.New("openai's signing keys could not be read; nothing was saved")
	}

	signed := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	verified := false
	for _, key := range set.Keys {
		modulus, first := base64.RawURLEncoding.DecodeString(key.Modulus)
		exponent, second := base64.RawURLEncoding.DecodeString(key.Exponent)
		if key.Kind != "RSA" || key.ID != header.Key || first != nil || second != nil || len(exponent) > 4 {
			continue
		}
		public := &rsa.PublicKey{N: new(big.Int).SetBytes(modulus), E: int(new(big.Int).SetBytes(exponent).Int64())}
		if rsa.VerifyPKCS1v15(public, crypto.SHA256, signed[:], decoded[2]) == nil {
			verified = true
			break
		}
	}

	var one string
	var several []string
	if json.Unmarshal(who.Audience, &one) == nil {
		several = []string{one}
	} else {
		_ = json.Unmarshal(who.Audience, &several)
	}
	meant := false
	for _, audience := range several {
		meant = meant || audience == client
	}
	if !verified || !meant || who.Issuer != a.Endpoints.Issuer || who.Subject == "" || who.Nonce != nonce || time.Now().Unix() >= who.Expires {
		return claims{}, bad
	}
	return who, nil
}
