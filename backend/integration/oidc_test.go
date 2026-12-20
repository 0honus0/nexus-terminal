package integration_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/catalog"
	"github.com/google/uuid"
)

const oidcID = "@nexus-terminal/oidc"
const oidcPlugin = "/api/plugins/%40nexus-terminal%2Foidc"

// The issuer, its signing key and the trusted certificate exist only for this
// child process. All authorization requests are handled on loopback.
func oidcIssuer(t *testing.T, exchange <-chan func()) *httptest.Server {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	var codes sync.Map
	b64 := base64.RawURLEncoding.EncodeToString
	var mux http.ServeMux
	// The default httptest certificate is a CA, which rustls correctly
	// refuses as a server leaf. Issue an ephemeral loopback-only leaf.
	now := time.Now()
	root := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test issuer CA"},
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour),
		BasicConstraintsValid: true, IsCA: true, KeyUsage: x509.KeyUsageCertSign,
	}
	rootPrivate, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(t, err)
	rootDER, err := x509.CreateCertificate(rand.Reader, root, root, &rootPrivate.PublicKey, rootPrivate)
	must(t, err)
	leaf := &x509.Certificate{
		SerialNumber: big.NewInt(2), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback},
		NotBefore: root.NotBefore, NotAfter: root.NotAfter, BasicConstraintsValid: true,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, KeyUsage: x509.KeyUsageDigitalSignature,
	}
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(t, err)
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, root, &privateKey.PublicKey, rootPrivate)
	must(t, err)
	server := httptest.NewUnstartedServer(&mux)
	server.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{leafDER}, PrivateKey: privateKey}}}
	server.StartTLS()
	t.Cleanup(server.Close)
	ca := filepath.Join(t.TempDir(), "issuer.crt")
	must(t, os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: rootDER}), 0600))
	t.Setenv("SSL_CERT_FILE", ca)
	t.Setenv("SSL_CERT_DIR", t.TempDir())
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"issuer": server.URL, "authorization_endpoint": server.URL + "/authorize",
			"response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"},
			"token_endpoint": server.URL + "/token", "jwks_uri": server.URL + "/keys",
			"id_token_signing_alg_values_supported": []string{"EdDSA"},
		})
	})
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{"kty": "OKP", "crv": "Ed25519", "alg": "EdDSA", "x": b64(public)}}})
	})
	mux.HandleFunc("GET /authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("state") == "" || q.Get("nonce") == "" || q.Get("code_challenge_method") != "S256" ||
			q.Get("scope") != "openid" || q.Get("client_id") != "fixture-client" {
			http.Error(w, "invalid authorization", 400)
			return
		}
		code := uuid.NewString()
		codes.Store(code, q)
		http.Redirect(w, r, q.Get("redirect_uri")+"?"+url.Values{"code": {code}, "state": {q.Get("state")}}.Encode(), 303)
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		record, ok := codes.LoadAndDelete(r.FormValue("code"))
		q, _ := record.(url.Values)
		sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
		clientID, secret, basic := r.BasicAuth()
		if !basic {
			clientID, secret = r.FormValue("client_id"), r.FormValue("client_secret")
		}
		if !ok || b64(sum[:]) != q.Get("code_challenge") || r.FormValue("redirect_uri") != q.Get("redirect_uri") ||
			clientID != "fixture-client" || secret != "fixture-only" {
			http.Error(w, "invalid token request", 400)
			return
		}
		select {
		case wait := <-exchange:
			wait()
		default:
		}
		now := time.Now()
		payload, _ := json.Marshal(map[string]any{"iss": server.URL, "sub": "fixture-owner", "aud": "fixture-client",
			"nonce": q.Get("nonce"), "iat": now.Unix(), "exp": now.Add(time.Minute).Unix()})
		msg := b64([]byte(`{"alg":"EdDSA"}`)) + "." + b64(payload)
		token := msg + "." + b64(ed25519.Sign(private, []byte(msg)))
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"token_type": "Bearer", "access_token": "fixture-token", "id_token": token})
	})
	return server
}

func TestNativeOIDC(t *testing.T) {
	repo := packageRepository(t)
	exchange := make(chan func(), 1)
	issuer := oidcIssuer(t, exchange)
	var host hostProcess
	dir := t.TempDir()
	root := filepath.Join("..", "..")
	browser := os.Getenv("NEXUS_TEST_OIDC_BROWSER") == "1"
	if browser {
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		build := exec.CommandContext(ctx, "pnpm", "exec", "vite", "build", "--outDir", filepath.Join(dir, "dist", "frontend"))
		build.Dir = root
		if output, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build frontend: %v %s", err, output)
		}
	}
	host.start(t, dir)
	var owner device
	owner.connect(t, &host, true)
	var source catalog.Repository
	owner.call(t, "POST", marketBase+"/repositories", encode(t, map[string]string{"url": repo}), 201, &source)
	installPackage(t, &owner, source.ID, oidcID)
	var guest, other device
	for _, browser := range []*device{&guest, &other} {
		jar, err := cookiejar.New(nil)
		must(t, err)
		browser.host = &host
		browser.http = http.Client{Jar: jar, Timeout: 12 * time.Second, Transport: &http.Transport{}}
		t.Cleanup(browser.http.CloseIdleConnections)
	}
	guest.call(t, "POST", oidcPlugin+"/binding/start", "{}", 401, nil)
	method := func(available bool) string {
		t.Helper()
		var state struct {
			Methods []struct{ PluginID, BaseURL string }
		}
		guest.call(t, "GET", "/api/auth/state", "", 200, &state)
		var path string
		for _, m := range state.Methods {
			if m.PluginID == oidcID {
				path = m.BaseURL
			}
		}
		if available != (path != "") {
			t.Fatalf("unexpected OIDC availability: %t", path != "")
		}
		var list struct {
			Items []struct{ PluginID, EntryURL string }
		}
		guest.call(t, "GET", "/api/marketplace/frontends/prelogin", "", 200, &list)
		if available {
			if len(list.Items) != 1 || list.Items[0].PluginID != oidcID || !strings.HasPrefix(list.Items[0].EntryURL, "/api/marketplace/frontends/") {
				t.Fatal("missing OIDC prelogin frontend")
			}
			guest.call(t, "GET", list.Items[0].EntryURL, "", 200, nil)
		} else if len(list.Items) != 0 {
			t.Fatal("unconfigured OIDC exposed to guest")
		}
		return path
	}
	method(false)
	authorize := func(target string) string {
		t.Helper()
		if !strings.HasPrefix(target, issuer.URL+"/authorize?") {
			t.Fatal("unexpected authorization endpoint")
		}
		client := issuer.Client()
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		resp, err := client.Get(target)
		must(t, err)
		resp.Body.Close()
		location, err := resp.Location()
		must(t, err)
		if resp.StatusCode != 303 || !strings.HasPrefix(location.String(), host.origin+"/login/oidc/callback?") {
			t.Fatal("unexpected OIDC redirect")
		}
		return "?" + location.RawQuery
	}
	var config struct{ Revision string }
	owner.call(t, "GET", oidcPlugin+"/configuration", "", 200, &config)
	if config.Revision != "0" {
		t.Fatal("missing initial OIDC revision")
	}
	version := "?expectedRevision=" + config.Revision
	var binding struct{ AuthorizationURL, Transaction string }
	owner.call(t, "POST", oidcPlugin+"/binding/start"+version, encode(t, map[string]string{
		"issuer": issuer.URL, "origin": host.origin, "authMethod": "client_secret_post",
		"clientId": "fixture-client", "clientSecret": "fixture-only",
	}), 200, &binding)
	finish := encode(t, map[string]string{"query": authorize(binding.AuthorizationURL), "transaction": binding.Transaction})
	guest.call(t, "POST", oidcPlugin+"/binding/finish", finish, 401, nil)
	var status string
	owner.call(t, "POST", oidcPlugin+"/binding/finish"+version, finish, 200, &status)
	if strings.Contains(status, "fixture-only") || !strings.Contains(status, "fixture-owner") {
		t.Fatal("unexpected bound OIDC status")
	}
	// A round trip through a different installation must preserve the client
	// secret. The subsequent real token exchange checks it on the original origin.
	for _, pkg := range packageIndex(t) {
		if pkg.ID == "@nexus-terminal/credentials" {
			loginBackupRoundTrip(t, &owner, repo, source.ID, pkg.ID, dir)
			break
		}
	}
	path := method(true)
	const record = manager + "/plugins/%40nexus-terminal%2Foidc"
	var impact struct{ Revision string }
	owner.call(t, "GET", record+"/runtime-impact", "", 200, &impact)
	nativeOperation(t, &owner, "PATCH", record, map[string]any{"enabled": false, "impactRevision": impact.Revision}, "")
	method(false)
	guest.call(t, "POST", path+"start", "{}", 404, nil)
	nativeOperation(t, &owner, "PATCH", record, map[string]bool{"enabled": true}, "")
	method(true)
	start := func(browser *device) string {
		t.Helper()
		var login struct{ AuthorizationURL string }
		browser.call(t, "POST", path+"start", encode(t, map[string]string{"origin": host.origin}), 200, &login)
		query := authorize(login.AuthorizationURL)
		params, err := url.ParseQuery(strings.TrimPrefix(query, "?"))
		must(t, err)
		return encode(t, map[string]string{"query": query, "challengeId": params.Get("state")})
	}
	callback, concurrent := start(&guest), start(&other)
	// Keep the native slot occupied while the returning browser discovers
	// its callback handler through /state and the prelogin registry.
	entered, release := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	defer resume()
	exchange <- func() { close(entered); <-release }
	done := make(chan error, 1)
	go func() { done <- other.request(t.Context(), "POST", path+"finish", concurrent, 200, nil) }()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("login returned before token exchange: %v", err)
	}
	if method(true) != path {
		t.Fatal("lost OIDC callback during concurrent token exchange")
	}
	resume()
	must(t, <-done)
	guest.call(t, "POST", path+"finish", callback, 200, nil)
	guest.call(t, "GET", oidcPlugin+"/configuration", "", 200, nil)
	guest.call(t, "POST", path+"finish", callback, 401, nil)
	guest.call(t, "POST", "/api/auth/logout", "{}", 204, nil)
	owner.call(t, "DELETE", oidcPlugin+"/configuration"+version, "", 409, nil)
	owner.call(t, "GET", oidcPlugin+"/configuration", "", 200, &config)
	owner.call(t, "DELETE", oidcPlugin+"/configuration?expectedRevision="+config.Revision, "", 200, nil)
	method(false)
	if browser {
		ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
		defer cancel()
		fingerprint := sha256.Sum256(issuer.Certificate().RawSubjectPublicKeyInfo)
		cmd := exec.CommandContext(ctx, "node", "../plugin/plugins/oidc/tests/browser.mjs", host.origin, issuer.URL, base64.StdEncoding.EncodeToString(fingerprint[:]))
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "NEXUS_FIXTURE_LOGIN="+fixtureLogin)
		cmd.WaitDelay = 3 * time.Second
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("browser login: %v %s", err, output)
		}
	}
}

func loginBackupRoundTrip(t *testing.T, owner *device, repo, sourceID, vault, sourceDir string) {
	t.Helper()
	installPackage(t, owner, sourceID, vault)
	owner.call(t, "POST", credentialsPath, `{"credential":{"type":"password","name":"Roundtrip","username":"owner","password":"vault-fixture"}}`, 201, nil)
	var peer hostProcess
	dir := t.TempDir()
	peer.start(t, dir)
	var other device
	other.connect(t, &peer, true)
	var target catalog.Repository
	other.call(t, "POST", marketBase+"/repositories", encode(t, map[string]string{"url": repo}), 201, &target)
	for _, id := range []string{vault, oidcID} {
		installPackage(t, &other, target.ID, id)
	}
	transfer := func(from, to *device) {
		t.Helper()
		input := map[string]any{"password": "archive-fixture"}
		var file json.RawMessage
		from.call(t, "POST", backup+"/export", encode(t, input), 200, &file)
		input["file"] = file
		var preview struct {
			Token, JobID string
			Tables       []struct {
				PluginID string
				Rows     int
			}
		}
		to.call(t, "POST", backup+"/preview", encode(t, input), 200, &preview)
		rows := map[string]int{}
		for _, e := range preview.Tables {
			rows[e.PluginID] = e.Rows
		}
		if rows[oidcID] != 2 || rows[vault] < 2 {
			t.Fatalf("missing plugin data: %v", rows)
		}
		confirmPluginRestore(t, to, input, preview.Token, preview.JobID)
		var config string
		to.call(t, "GET", oidcPlugin+"/configuration", "", 200, &config)
		if strings.Contains(config, "fixture-only") || !strings.Contains(config, "fixture-owner") {
			t.Fatal("configuration missing or exposed a secret")
		}
	}
	transfer(owner, &other)
	key := func(path string) string {
		b, err := os.ReadFile(filepath.Join(path, "backend.key"))
		must(t, err)
		return string(b)
	}
	if key(dir) == key(sourceDir) {
		t.Fatal("installation key copied")
	}
	owner.call(t, "DELETE", oidcPlugin+"/configuration?expectedRevision=1", "", 200, nil)
	transfer(&other, owner)
}
