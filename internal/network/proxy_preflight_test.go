package network

import (
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"testing"
	"time"

	"gestor-documental/internal/config"
)

func TestAID09ProxyPreflightUsesActualCandidate(t *testing.T) {
	socket, err := net.Listen("tcp4", "127.0.0.1:0")
	mustOK(t, err)
	defer socket.Close()
	backend, _ := url.Parse("http://" + socket.Addr().String())
	proxy := httputil.NewSingleHostReverseProxy(backend)
	front := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("X-Forwarded-Proto", "https")
		proxy.ServeHTTP(w, r)
	}))
	defer front.Close()
	c := config.Defaults(t.TempDir())
	c.TrustedProxies = []string{"127.0.0.1/32"}
	c.PublicURL = front.URL
	pool := x509.NewCertPool()
	pool.AddCert(front.Certificate())
	trust := &tls.Config{RootCAs: pool}
	mustOK(t, preflightProxy(c, socket, trust))
	c.TrustedProxies = []string{"192.0.2.1/32"}
	if preflightProxy(c, socket, trust) == nil {
		t.Fatal("unauthorized backend peer")
	}
	c.TrustedProxies = []string{"127.0.0.1/32"}
	if preflightProxy(c, socket, &tls.Config{RootCAs: x509.NewCertPool()}) == nil {
		t.Fatal("untrusted proxy cert")
	}
	// Probe shutdown must leave the validated socket ready for the real service.
	ready := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	ready.Listener.Close()
	ready.Listener = socket
	ready.Start()
	defer ready.Close()
	client := http.Client{Timeout: time.Second}
	resp, err := client.Get(ready.URL)
	mustOK(t, err)
	resp.Body.Close()
	if resp.StatusCode != 204 {
		t.Fatal("candidate not usable after preflight")
	}
}
