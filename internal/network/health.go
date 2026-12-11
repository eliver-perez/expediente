package network

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"gestor-documental/internal/config"
)

// Local management uses the public installation pin without changing OS trust.
func CheckHealth(ctx context.Context, c config.Config) error {
	transport := &http.Transport{DisableKeepAlives: true}
	if c.NetworkMode == "managed" {
		ca, err := readPublicCA(c)
		if err != nil {
			return err
		}
		roots := x509.NewCertPool()
		roots.AddCert(ca)
		transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	}
	client := http.Client{Transport: transport, Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, "GET", c.PublicURL+"/health/live", nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var health struct {
		Product string `json:"product"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&health) != nil || health.Product != "AIDEX" {
		return fmt.Errorf("AIDEX no respondió en su dirección configurada")
	}
	return nil
}

func readPublicCA(c config.Config) (*x509.Certificate, error) {
	data, err := os.ReadFile(filepath.Join(tlsDirectory(c), "AIDEX-CA.crt"))
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, fmt.Errorf("certificado público ilegible")
	}
	ca, err := x509.ParseCertificate(block.Bytes)
	if err != nil || fingerprint(ca) != c.ManagedCAFingerprint {
		return nil, fmt.Errorf("identidad TLS local no válida")
	}
	return ca, nil
}
