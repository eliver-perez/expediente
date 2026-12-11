package network

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"time"

	"gestor-documental/internal/config"
	"gestor-documental/internal/domain"
)

// A probe borrows the already-bound candidate socket. Interrupt Accept on
// shutdown, then return the same socket to the application without a rebind.
type borrowedListener struct{ *net.TCPListener }

func (l borrowedListener) Close() error { return l.SetDeadline(time.Now()) }

func preflightProxy(c config.Config, listener net.Listener, trust *tls.Config) error {
	if mode(c) != "custom" || c.TLSCertificate != "" || len(c.TrustedProxies) == 0 {
		return nil
	}
	u, err := url.Parse(c.PublicURL)
	if err != nil {
		return err
	}
	var proxies []netip.Prefix
	for _, raw := range c.TrustedProxies {
		prefix, err := netip.ParsePrefix(raw)
		if err != nil {
			return err
		}
		proxies = append(proxies, prefix)
	}
	challenge := domain.NewID()
	proof := domain.NewID()
	probe := &http.Server{ReadHeaderTimeout: 2 * time.Second, MaxHeaderBytes: 16384, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer, err := netip.ParseAddrPort(r.RemoteAddr)
		if err == nil && r.Method == http.MethodGet && r.URL.Path == "/health/live" && r.Host == u.Host && r.Header.Get("X-Forwarded-Proto") == "https" && r.Header.Get("X-AIDEX-Probe") == challenge {
			for _, prefix := range proxies {
				if prefix.Contains(peer.Addr().Unmap()) {
					w.Header().Set("X-AIDEX-Verified", proof)
					w.Header().Set("Cache-Control", "no-store")
					w.WriteHeader(http.StatusNoContent)
					return
				}
			}
		}
		http.NotFound(w, r)
	})}
	socket := borrowedListener{listener.(*net.TCPListener)}
	done := make(chan struct{})
	go func() { defer close(done); _ = probe.Serve(socket) }()
	defer func() { _ = probe.Close(); <-done; _ = socket.SetDeadline(time.Time{}) }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.PublicURL+"/health/live", nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-AIDEX-Probe", challenge)
	client := http.Client{Transport: &http.Transport{TLSClientConfig: trust, DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("el proxy no pudo establecer HTTPS con una cadena de confianza válida")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent || resp.Header.Get("X-AIDEX-Verified") != proof {
		return fmt.Errorf("el proxy no confirmó la ruta hacia esta instalación")
	}
	return nil
}
