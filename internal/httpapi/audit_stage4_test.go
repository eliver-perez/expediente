//go:build development

package httpapi

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"gestor-documental/internal/config"
	"gestor-documental/internal/network"
)

func TestAID06WebCannotSelectConverter(t *testing.T) {
	f := newHTTPFixture(t)
	cookie, login := f.login(t, "admin", testPassword)
	f.service.Config.PreviewConverter = "/local/selection"
	if _, err := f.service.Database.Writer.Exec("UPDATE preview_settings SET converter_path='/legacy/selection'"); err != nil {
		t.Fatal(err)
	}
	resp := f.request("GET", "/system/previews", "", cookie, "")
	if resp.Code != 200 || strings.Contains(resp.Body.String(), "selection") || strings.Contains(resp.Body.String(), "converter_path") {
		t.Fatal("executable exposed", resp.Code)
	}
	resp = f.request("PUT", "/system/previews", `{"enabled":true,"maximum_cache_mb":50,"maximum_idle_days":5,"maximum_source_mb":10,"automatic_cleanup":true,"revision":1,"converter_path":"/untrusted/soffice"}`, cookie, login.CSRFToken)
	if resp.Code < 400 || resp.Code >= 500 {
		t.Fatal("web selection accepted", resp.Code)
	}
	got, err := f.server.libraries.PreviewSettings(context.Background())
	if err != nil || got.ConverterPath != "/local/selection" || got.Revision != 1 {
		t.Fatal("local selection changed", err)
	}
}

func TestAID09RealTLSBoundaryAndPublicDownload(t *testing.T) {
	f := newHTTPFixture(t)
	c := f.service.Config
	socket, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c.ListenAddress = socket.Addr().String()
	socket.Close()
	c.PublicURL = "http://" + c.ListenAddress
	path := filepath.Join(c.StateDirectory, "config.json")
	if err = config.InitializeWith(path, func(v *config.Config) { *v = c }); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		if err = os.WriteFile(filepath.Join(c.StateDirectory, "connection.json"), []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := network.New(path, c)
	if err = s.Start(func(active config.Config) http.Handler {
		return New(f.service, active, f.server.logger).WithNetwork(s).Handler()
	}); err != nil {
		t.Fatal(err)
	}
	defer s.Close(context.Background())
	if err = s.PrepareAuthority(); err != nil {
		t.Fatal(err)
	}
	public := s.PublicCA()
	if err = s.Apply("managed", s.Diagnose(context.Background()).Revision); err != nil {
		t.Fatal(err)
	}
	active, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = network.CheckHealth(context.Background(), active); err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(public)
	client := http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}}
	defer client.CloseIdleConnections()
	origin := strings.Replace(active.PublicURL, "127.0.0.1", "localhost", 1)
	request := func(method, path, body, host, from, csrf string, cookie *http.Cookie, code int) ([]byte, http.Header) {
		t.Helper()
		r, err := http.NewRequest(method, origin+"/api/v1"+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if host != "" {
			r.Host = host
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		r.Header.Set("Origin", from)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CSRF-Token", csrf)
		resp, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != code || bytes.Contains(data, []byte("PRIVATE KEY")) {
			t.Fatalf("%s %s = %d (expected %d), err %v", method, path, resp.StatusCode, code, err)
		}
		return data, resp.Header
	}
	body := `{"username":"admin","password":"` + testPassword + `"}`
	request("POST", "/auth/login", body, "", "https://other.invalid", "", nil, 403)
	request("POST", "/auth/login", body, "other.invalid", "https://other.invalid", "", nil, 400)
	data, headers := request("POST", "/auth/login", body, "", origin, "", nil, 200)
	var result struct {
		CSRF string `json:"csrf_token"`
	}
	if err = json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	cookies := (&http.Response{Header: headers}).Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].Name != "__Host-documental-session" || cookies[0].SameSite != http.SameSiteLaxMode {
		t.Fatal("TLS session flags")
	}
	request("POST", "/system/network/authority", "", "", origin, "", cookies[0], 403)
	request("POST", "/system/network/authority", "", "", origin, result.CSRF, cookies[0], 200)
	request("GET", "/system/network/AIDEX-CA.crt", "", "", "", "", nil, 401)
	data, headers = request("GET", "/system/network/AIDEX-CA.crt", "", "", "", "", cookies[0], 200)
	block, rest := pem.Decode(data)
	if !bytes.Equal(data, public) || block == nil || block.Type != "CERTIFICATE" || len(rest) != 0 || headers.Get("Content-Disposition") != `attachment; filename="AIDEX-CA.crt"` {
		t.Fatal("invalid download")
	}
	data, _ = request("GET", "/system/network", "", "", "", "", cookies[0], 200)
	if !bytes.Contains(data, []byte(active.ManagedCAFingerprint)) || bytes.Contains(data, []byte("authority.pem")) || bytes.Contains(data, []byte("tls_private_key")) {
		t.Fatal("invalid public status")
	}
}

func TestAID09DefaultPortAuthority(t *testing.T) {
	for _, tc := range []struct {
		actual, expected, port string
		allow                  bool
	}{
		{"archive.internal", "archive.internal:443", ":443", true}, {"archive.internal:443", "archive.internal", ":443", true},
		{"127.0.0.1", "127.0.0.1:80", ":80", true}, {"archive.internal:8443:443", "archive.internal:8443", ":443", false},
		{"archive.internal:0443", "archive.internal:443", ":443", false}, {"archive.internal:80", "archive.internal:443", ":443", false},
	} {
		if matchesAuthority(tc.actual, tc.expected, tc.port) != tc.allow {
			t.Fatal(tc)
		}
	}
}
