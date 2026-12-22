package oidc

import (
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

const (
	tenant   = "11111111-1111-1111-1111-111111111111"
	clientID = "22222222-2222-2222-2222-222222222222"
	person   = "33333333-3333-3333-3333-33333333abcd"
	secret   = "segredo-sintetico"
)

var t0 = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

var testKey, _ = rsa.GenerateKey(rand.Reader, 2048)

// fakeEntra é um provedor falso, com chave gerada no teste.
type fakeEntra struct {
	srv    *httptest.Server
	claims map[string]any
	alg    string
	key    *rsa.PrivateKey
	form   url.Values // último pedido de token
	token  http.HandlerFunc
	hits   int
}

func newFakeEntra(t *testing.T) *fakeEntra {
	f := &fakeEntra{alg: "RS256", key: testKey}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /t/v2.0/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		f.hits++
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"issuer":%q,"authorization_endpoint":%q,"token_endpoint":%q,"jwks_uri":%q,"id_token_signing_alg_values_supported":["RS256","HS256","PS256"]}`,
			f.issuer(), f.srv.URL+"/authorize", f.srv.URL+"/token", f.srv.URL+"/keys")
	})
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"keys":[{"kty":"RSA","kid":"k1","use":"sig","n":%q,"e":%q}]}`,
			b64.EncodeToString(testKey.N.Bytes()), b64.EncodeToString(big.NewInt(int64(testKey.E)).Bytes()))
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.form = r.PostForm
		if f.token != nil {
			f.token(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"access_token":"x","token_type":"Bearer","id_token":%q}`, f.sign())
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeEntra) issuer() string { return f.srv.URL + "/t/v2.0" }

func (f *fakeEntra) sign() string {
	h, _ := json.Marshal(map[string]string{"alg": f.alg, "kid": "k1", "typ": "JWT"})
	c, _ := json.Marshal(f.claims)
	signed := b64.EncodeToString(h) + "." + b64.EncodeToString(c)
	sum := sha256.Sum256([]byte(signed))
	var sig []byte
	switch f.alg {
	case "RS256":
		sig, _ = rsa.SignPKCS1v15(rand.Reader, f.key, crypto.SHA256, sum[:])
	case "PS256":
		sig, _ = rsa.SignPSS(rand.Reader, f.key, crypto.SHA256, sum[:], nil)
	case "HS256": // ataque clássico: assinar com a chave pública como se fosse segredo
		m := hmac.New(sha256.New, f.key.N.Bytes())
		m.Write([]byte(signed))
		sig = m.Sum(nil)
	}
	return signed + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func setup(t *testing.T, reauth bool) (*fakeEntra, *Client, Attempt) {
	t.Helper()
	f := newFakeEntra(t)
	c := newClient(Config{PublicURL: "https://pmo.example.com", TenantID: tenant, ClientID: clientID, ClientSecret: secret},
		f.issuer(), http.DefaultTransport, func() time.Time { return t0 })
	a, err := NewAttempt(reauth, "/admin", t0.Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	f.claims = map[string]any{"iss": f.issuer(), "aud": clientID, "sub": "s", "oid": strings.ToUpper(person), "tid": tenant,
		"nonce": a.Nonce, "amr": []string{"pwd", "mfa"}, "auth_time": t0.Unix(),
		"iat": t0.Unix(), "nbf": t0.Unix(), "exp": t0.Add(time.Hour).Unix()}
	return f, c, a
}

func reason(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Reason
	}
	return fmt.Sprint(err)
}

func TestAuthURL(t *testing.T) {
	f, c, a := setup(t, false)
	raw, err := c.AuthURL(context.Background(), a)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	q := u.Query()
	want := map[string]string{"state": a.State, "nonce": a.Nonce, "code_challenge_method": "S256", "response_type": "code",
		"client_id": clientID, "redirect_uri": "https://pmo.example.com/sso/microsoft/callback", "scope": "openid profile", "prompt": ""}
	for k, v := range want {
		if q.Get(k) != v {
			t.Errorf("%s = %q, esperava %q", k, q.Get(k), v)
		}
	}
	if q.Get("code_challenge") == "" || strings.Contains(raw, a.Verifier) || strings.Contains(raw, secret) {
		t.Error("PKCE ausente ou segredo na URL")
	}
	a.Reauth = true
	raw, _ = c.AuthURL(context.Background(), a)
	if !strings.Contains(raw, "prompt=login") {
		t.Error("ação crítica precisa de prompt=login")
	}
	if f.hits != 1 {
		t.Errorf("os dados do provedor deveriam ser buscados uma vez, foram %d", f.hits)
	}
}

func TestFinishOK(t *testing.T) {
	for _, reauth := range []bool{false, true} {
		f, c, a := setup(t, reauth)
		oid, err := c.Finish(context.Background(), "codigo", a)
		if err != nil || oid != person {
			t.Fatalf("login válido recusado: %q %v", oid, err)
		}
		if f.form.Get("code_verifier") != a.Verifier || f.form.Get("client_secret") != secret || f.form.Get("code") != "codigo" {
			t.Fatal("troca do código incompleta")
		}
	}
}

func TestFinishRefusesBadToken(t *testing.T) {
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	set := func(k string, v any) func(*fakeEntra) { return func(f *fakeEntra) { f.claims[k] = v } }
	del := func(k string) func(*fakeEntra) { return func(f *fakeEntra) { delete(f.claims, k) } }
	cases := []struct {
		name   string
		reauth bool
		change func(*fakeEntra)
		want   string
	}{
		{"assinatura de outra chave", false, func(f *fakeEntra) { f.key = other }, ReasonToken},
		{"algoritmo HS256", false, func(f *fakeEntra) { f.alg = "HS256" }, ReasonToken},
		{"algoritmo PS256", false, func(f *fakeEntra) { f.alg = "PS256" }, ReasonToken},
		{"algoritmo none", false, func(f *fakeEntra) { f.alg = "none" }, ReasonToken},
		{"emissor", false, set("iss", "https://outro.example.com"), ReasonToken},
		{"público", false, set("aud", tenant), ReasonToken},
		{"dois públicos", false, set("aud", []string{clientID, tenant}), ReasonToken},
		{"vencido", false, set("exp", t0.Add(-time.Second).Unix()), ReasonExpired},
		{"ainda não vale", false, set("nbf", t0.Add(time.Hour).Unix()), ReasonToken},
		{"nonce trocado", false, set("nonce", "x"), ReasonNonce},
		{"sem nonce", false, del("nonce"), ReasonNonce},
		{"tenant trocado", false, set("tid", clientID), ReasonTenant},
		{"sem tenant", false, del("tid"), ReasonTenant},
		{"sem oid", false, del("oid"), ReasonSubject},
		{"oid inválido", false, set("oid", "root"), ReasonSubject},
		{"sem MFA", false, set("amr", []string{"pwd"}), ReasonMFA},
		{"sem amr", false, del("amr"), ReasonMFA},
		{"login antigo", true, set("auth_time", t0.Add(-4*time.Minute).Unix()), ReasonStale},
		{"sem auth_time", true, del("auth_time"), ReasonStale},
		{"auth_time no futuro", true, set("auth_time", t0.Add(time.Hour).Unix()), ReasonStale},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, c, a := setup(t, tc.reauth)
			tc.change(f)
			oid, err := c.Finish(context.Background(), "codigo", a)
			if oid != "" || reason(err) != tc.want {
				t.Fatalf("esperava %s, veio %q %v", tc.want, oid, err)
			}
		})
	}
}

func TestFinishProviderProblems(t *testing.T) {
	cases := []struct {
		name, want, code string
		token            http.HandlerFunc
	}{
		{"código recusado", ReasonExchange, "invalid_grant", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(400)
			fmt.Fprint(w, `{"error":"invalid_grant","error_description":"detalhe com ana@example.com"}`)
		}},
		{"erro 500", ReasonUnavailable, "", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) }},
		{"sem id_token", ReasonToken, "", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"access_token":"x","token_type":"Bearer"}`)
		}},
		{"resposta enorme", ReasonUnavailable, "", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"access_token":"`+strings.Repeat("a", 3*maxResponse)+`"}`)
		}},
		{"redirecionamento", ReasonExchange, "", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/keys", http.StatusTemporaryRedirect)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, c, a := setup(t, false)
			f.token = tc.token
			_, err := c.Finish(context.Background(), "codigo", a)
			var e *Error
			if !errors.As(err, &e) || e.Reason != tc.want || e.Code != tc.code {
				t.Fatalf("esperava %s/%s, veio %+v", tc.want, tc.code, err)
			}
			if strings.Contains(err.Error(), "example.com") {
				t.Fatal("erro vazou o texto do provedor")
			}
		})
	}
}

func TestProviderDownAndBack(t *testing.T) {
	f, c, a := setup(t, false)
	good := c.issuer
	c.issuer = "http://127.0.0.1:1/t/v2.0"
	if _, err := c.AuthURL(context.Background(), a); reason(err) != ReasonUnavailable {
		t.Fatalf("provedor fora do ar: %v", err)
	}
	c.issuer = good
	if _, err := c.AuthURL(context.Background(), a); err != nil || f.hits != 1 {
		t.Fatalf("a falha não deveria ficar guardada: %v", err)
	}
}

func TestSlowProvider(t *testing.T) {
	f, c, a := setup(t, false)
	f.token = func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	}
	c.http.Timeout = 100 * time.Millisecond
	if _, err := c.Finish(context.Background(), "codigo", a); reason(err) != ReasonUnavailable {
		t.Fatalf("provedor lento: %v", err)
	}
}

func TestSealer(t *testing.T) {
	s, _ := NewSealer()
	other, _ := NewSealer()
	a, _ := NewAttempt(true, "/admin", t0)
	v, _ := s.Seal(a)
	if got, ok := s.Open(v, t0.Add(9*time.Minute)); !ok || got != a {
		t.Fatal("tentativa válida recusada")
	}
	if _, ok := s.Open(v, t0.Add(AttemptTTL)); ok {
		t.Fatal("tentativa vencida aceita")
	}
	if _, ok := other.Open(v, t0); ok {
		t.Fatal("assinatura de outra chave aceita")
	}
	for _, bad := range []string{"", ".", "x.y", "A" + v, v + "A", strings.SplitN(v, ".", 2)[0]} {
		if _, ok := s.Open(bad, t0); ok {
			t.Fatalf("valor adulterado aceito: %.20q", bad)
		}
	}
	if !a.StateMatches(a.State) || a.StateMatches("") || a.StateMatches("x") || (Attempt{}).StateMatches("") {
		t.Fatal("comparação do state errada")
	}
}

func TestValidPublicURL(t *testing.T) {
	if !ValidPublicURL("https://pmo.example.com", false) || !ValidPublicURL("http://localhost:8080", true) {
		t.Fatal("endereço válido recusado")
	}
	for _, bad := range []string{"", "pmo.example.com", "http://pmo.example.com", "http://localhost:8080", "https://a.example.com/",
		"https://a.example.com/x", "https://a.example.com?x=1", "https://u:p@a.example.com", "javascript:alert(1)", "https://"} {
		if ValidPublicURL(bad, false) {
			t.Errorf("endereço inválido aceito: %q", bad)
		}
	}
	if ValidPublicURL("http://pmo.example.com", true) {
		t.Error("http fora de localhost aceito em teste")
	}
}

func TestValidGUIDAndSafeCode(t *testing.T) {
	for _, bad := range []string{"", "common", "organizations", strings.ToUpper(person), person + "0", person + "\n"} {
		if ValidGUID(bad) {
			t.Errorf("GUID inválido aceito: %q", bad)
		}
	}
	if !ValidGUID(person) || SafeCode("invalid_grant") == "" || SafeCode("ana@example.com") != "" {
		t.Error("validação de GUID ou de código errada")
	}
}
