// Package chatgpt signs a user in with their chatgpt account the way openai documents for open source apps:
// a client registered for the user in the browser, a code returned to this machine, and tokens kept in a file
// only the user can read.
package chatgpt

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Endpoints are the addresses of a sign-in service.
type Endpoints struct{ Issuer, Authorize, Token, Revoke, Keys string }

// OpenAI holds the addresses openai publishes at auth.openai.com/.well-known/openid-configuration.
var OpenAI = Endpoints{
	Issuer:    "https://auth.openai.com",
	Authorize: "https://auth.openai.com/api/accounts/authorize",
	Token:     "https://auth.openai.com/api/accounts/oauth/token",
	Revoke:    "https://auth.openai.com/api/accounts/oauth/revoke",
	Keys:      "https://auth.openai.com/.well-known/jwks.json",
}

const (
	resource     = "https://api.openai.com/v1"
	planScope    = "chatgpt.tokens.use.direct"
	scopes       = "openid profile email offline_access resource.invoke " + planScope
	registration = "dynamic_agent_client"
	// Usage is where a user sees and limits what an app spends of their plan.
	Usage = "https://chatgpt.com/settings/usage"
)

// ErrSignedOut says a profile holds no usable sign-in.
var ErrSignedOut = errors.New("not signed in to chatgpt: run /login")

// Record is one sign-in: the account, the client openai issued for it and its tokens.
type Record struct {
	Email        string    `json:"email"`
	Issuer       string    `json:"issuer"`
	Subject      string    `json:"subject"`
	ClientID     string    `json:"client_id"`
	Host         string    `json:"ext_agent_host_id"`
	IDToken      string    `json:"id_token,omitempty"`
	AccessToken  string    `json:"access_token,omitempty"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	TokenType    string    `json:"token_type,omitempty"`
	ExpiresIn    int       `json:"expires_in,omitempty"`
	Scopes       []string  `json:"scopes,omitempty"`
	SavedAt      time.Time `json:"saved_at"`
}

// Plan reports whether the sign-in may spend the user's chatgpt plan.
func (r Record) Plan() bool { return slices.Contains(r.Scopes, planScope) }

// Account is the sign-in of one provider profile, kept in a directory of its own.
type Account struct {
	Directory string
	Name      string
	Endpoints Endpoints
	HTTP      *http.Client
}

// file names the record of this profile.
func (a Account) file(suffix string) string {
	return filepath.Join(a.Directory, "account-"+url.PathEscape(a.Name)+suffix)
}

// Record reads the saved sign-in; a profile that never signed in has an empty one.
func (a Account) Record() (Record, error) {
	var r Record
	b, err := os.ReadFile(a.file(".json"))
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return Record{}, fmt.Errorf("the saved chatgpt sign-in cannot be read: %w", err)
	}
	return r, nil
}

// save replaces the record in one step, readable by its owner alone.
func (a Account) save(r Record) error {
	if err := os.MkdirAll(a.Directory, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	pending, err := os.CreateTemp(a.Directory, ".account-*")
	if err != nil {
		return err
	}
	defer os.Remove(pending.Name())
	if err = pending.Chmod(0o600); err == nil {
		_, err = pending.Write(b)
	}
	if closed := pending.Close(); err == nil {
		err = closed
	}
	if err != nil {
		return err
	}
	return os.Rename(pending.Name(), a.file(".json"))
}

// locked runs a step while no other wraith reads or replaces this profile's tokens.
func (a Account) locked(step func() error) error {
	if err := os.MkdirAll(a.Directory, 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(a.file(".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX); err != nil {
		return err
	}
	defer unix.Flock(int(lock.Fd()), unix.LOCK_UN)
	return step()
}

// host returns this machine's opaque id for openai, made once and kept beside the records.
func (a Account) host() (string, error) {
	path := filepath.Join(a.Directory, "host")
	if b, err := os.ReadFile(path); err == nil && strings.HasPrefix(string(b), "urn:uuid:") {
		return strings.TrimSpace(string(b)), nil
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	raw[6], raw[8] = raw[6]&0x0f|0x40, raw[8]&0x3f|0x80
	text := hex.EncodeToString(raw)
	id := "urn:uuid:" + text[:8] + "-" + text[8:12] + "-" + text[12:16] + "-" + text[16:20] + "-" + text[20:]
	if err := os.MkdirAll(a.Directory, 0o700); err != nil {
		return "", err
	}
	return id, os.WriteFile(path, []byte(id+"\n"), 0o600)
}

// granted is what the token service answers a code or a refresh token with.
type granted struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	Scope        string `json:"scope"`
}

// refused is a token service's own word for why it said no.
type refused struct {
	Status int
	Code   string
}

// Error names the refusal without the request that carried a token.
func (e *refused) Error() string {
	if e.Code == "" {
		return fmt.Sprintf("chatgpt sign-in service returned http %d", e.Status)
	}
	return fmt.Sprintf("chatgpt sign-in service returned http %d: %s", e.Status, e.Code)
}

// post sends a form to the sign-in service and reads a json answer.
func (a Account) post(ctx context.Context, address string, form url.Values, answer any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, address, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")
	client := *a.HTTP
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(request)
	if err != nil {
		// the error of a transport can carry the address and nothing of the form, which holds the tokens.
		return errors.New("chatgpt sign-in service could not be reached")
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return err
	}
	if response.StatusCode != http.StatusOK {
		var said struct {
			Error json.RawMessage `json:"error"`
		}
		_ = json.Unmarshal(body, &said)
		var code string
		var nested struct {
			Code string `json:"code"`
		}
		if json.Unmarshal(said.Error, &code) != nil && json.Unmarshal(said.Error, &nested) == nil {
			code = nested.Code
		}
		return &refused{Status: response.StatusCode, Code: code[:min(len(code), 80)]}
	}
	if answer == nil || len(body) == 0 {
		return nil
	}
	return json.Unmarshal(body, answer)
}

// spent lists the refusals that mean a refresh token will never work again.
var spent = []string{"invalid_grant", "invalid_refresh_token", "token_expired", "refresh_token_expired", "refresh_token_invalidated", "refresh_token_reused"}

// Token returns an access token that is good for a while, renewing it first when it is about to run out.
func (a Account) Token(ctx context.Context) (string, error) {
	var token string
	err := a.locked(func() error {
		r, err := a.Record()
		if err != nil {
			return err
		}
		if r.AccessToken == "" {
			return ErrSignedOut
		}
		if !r.Plan() {
			return errors.New("this chatgpt sign-in was not allowed to use the plan: run /login and allow it, or use a profile with an api key")
		}
		if time.Until(r.SavedAt.Add(time.Duration(r.ExpiresIn)*time.Second)) > 5*time.Minute {
			token = r.AccessToken
			return nil
		}
		if r.RefreshToken == "" {
			return ErrSignedOut
		}

		var fresh granted
		err = a.post(ctx, a.Endpoints.Token, url.Values{"grant_type": {"refresh_token"}, "client_id": {r.ClientID}, "refresh_token": {r.RefreshToken}, "resource": {resource}}, &fresh)
		var no *refused
		if errors.As(err, &no) && slices.Contains(spent, no.Code) {
			r.AccessToken, r.RefreshToken = "", ""
			if saved := a.save(r); saved != nil {
				return saved
			}
			return errors.New("the chatgpt sign-in has run out: run /login")
		}
		if err != nil {
			return err
		}
		if fresh.AccessToken == "" {
			return errors.New("chatgpt sign-in service renewed nothing")
		}
		r.AccessToken, r.ExpiresIn, r.SavedAt = fresh.AccessToken, fresh.ExpiresIn, time.Now().UTC()
		if fresh.RefreshToken != "" {
			r.RefreshToken = fresh.RefreshToken
		}
		if fresh.Scope != "" {
			r.Scopes = strings.Fields(fresh.Scope)
		}
		if fresh.TokenType != "" {
			r.TokenType = fresh.TokenType
		}
		token = r.AccessToken
		return a.save(r)
	})
	return token, err
}

// SignOut ends the renewable session at openai and forgets the tokens here. the client and the host id stay
// for the next sign-in. it reports whether openai confirmed the end.
func (a Account) SignOut(ctx context.Context) (bool, error) {
	confirmed := false
	err := a.locked(func() error {
		r, err := a.Record()
		if err != nil {
			return err
		}
		if r.AccessToken == "" && r.RefreshToken == "" {
			return ErrSignedOut
		}
		for try := 0; r.RefreshToken != "" && try < 3 && !confirmed; try++ {
			err := a.post(ctx, a.Endpoints.Revoke, url.Values{"token": {r.RefreshToken}, "token_type_hint": {"refresh_token"}, "client_id": {r.ClientID}}, nil)
			var no *refused
			if confirmed = err == nil; confirmed || errors.As(err, &no) && no.Status < 500 {
				break
			}
			select {
			case <-ctx.Done():
				try = 3
			case <-time.After(time.Duration(try+1) * 400 * time.Millisecond):
			}
		}
		r.AccessToken, r.RefreshToken, r.IDToken = "", "", ""
		return a.save(r)
	})
	return confirmed, err
}
