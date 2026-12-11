package network

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"gestor-documental/internal/config"
)

func mustOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func verifiedPeer(t *testing.T, address, host string, ca []byte) *x509.Certificate {
	t.Helper()
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		t.Fatal("invalid CA download")
	}
	conn, err := tls.Dial("tcp4", address, &tls.Config{RootCAs: pool, ServerName: host, MinVersion: tls.VersionTLS12})
	mustOK(t, err)
	defer conn.Close()
	state := conn.ConnectionState()
	if len(state.VerifiedChains) == 0 || len(state.VerifiedChains[0]) < 2 {
		t.Fatal("missing verified chain")
	}
	return state.PeerCertificates[0]
}

func TestAID09ManagedLifecycle(t *testing.T) {
	s := fixture(t)
	mustOK(t, s.PrepareAuthority())
	public := s.PublicCA()
	block, rest := pem.Decode(public)
	if block == nil || block.Type != "CERTIFICATE" || len(rest) != 0 {
		t.Fatal("download is not a single public certificate")
	}
	root, err := x509.ParseCertificate(block.Bytes)
	mustOK(t, err)
	if !root.IsCA || !root.MaxPathLenZero || root.SerialNumber.Sign() <= 0 || root.NotAfter.Sub(root.NotBefore) < 9*365*24*time.Hour {
		t.Fatal("invalid CA profile")
	}
	mustOK(t, s.Apply("managed", revision(s.configuration)))
	disk, err := config.Load(s.path)
	mustOK(t, err)
	_, port, _ := net.SplitHostPort(disk.ListenAddress)
	address := net.JoinHostPort("127.0.0.1", port)
	leaf := verifiedPeer(t, address, "localhost", public)
	verifiedPeer(t, address, "127.0.0.1", public)
	if leaf.IsCA || leaf.NotAfter.Sub(leaf.NotBefore) != 365*24*time.Hour || !slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageServerAuth) {
		t.Fatal("invalid server profile")
	}
	if leaf.VerifyHostname("unassigned.invalid") == nil {
		t.Fatal("unauthorized DNS name")
	}
	mustOK(t, s.Close(context.Background()))
	restarted := New(s.path, disk)
	mustOK(t, restarted.Start(s.factory))
	if !bytes.Equal(public, restarted.PublicCA()) || !leaf.Equal(verifiedPeer(t, address, "localhost", public)) {
		t.Fatal("identity changed after restart")
	}
	defer restarted.Close(context.Background())

	now := time.Now()
	ca, err := authority(disk, false, now)
	mustOK(t, err)
	names, err := managedNames(disk)
	mustOK(t, err)
	stable, err := managedPair(disk, ca, names, leaf.NotAfter.Add(-renewalWindow-time.Second))
	mustOK(t, err)
	if !stable.Leaf.Equal(leaf) {
		t.Fatal("premature renewal")
	}
	renewed, err := managedPair(disk, ca, names, leaf.NotAfter.Add(-renewalWindow))
	mustOK(t, err)
	if renewed.Leaf.Equal(leaf) || renewed.Leaf.CheckSignatureFrom(root) != nil {
		t.Fatal("renewal lost trust")
	}
	changed := []string{"127.0.0.1", "192.0.2.17", "archive.internal"}
	// Simulate discovery of a changed interface while the same listener is
	// serving. Verify new connections against the original private trust pool.
	restarted.refreshManaged(now, func(config.Config) ([]string, error) { return changed, nil })
	rotated := verifiedPeer(t, address, "192.0.2.17", public)
	verifiedPeer(t, address, "archive.internal", public)
	if !slices.Equal(leafNames(rotated), changed) || rotated.CheckSignatureFrom(root) != nil || rotated.Equal(renewed.Leaf) {
		t.Fatal("SAN rotation failed")
	}
	mustOK(t, restarted.Close(context.Background()))
	if _, err = authority(disk, true, root.NotAfter); err == nil {
		t.Fatal("expired root silently replaced")
	}
	other := fixture(t)
	mustOK(t, other.PrepareAuthority())
	if bytes.Equal(public, other.PublicCA()) {
		t.Fatal("installations share root")
	}
	// A lost directory with an established fingerprint requires local action.
	mustOK(t, os.Rename(tlsDirectory(disk), tlsDirectory(disk)+".saved"))
	if err = New(s.path, disk).Start(s.factory); err == nil {
		t.Fatal("broken HTTPS started")
	}
	if _, err = authority(disk, true, now); err == nil {
		t.Fatal("CA recreated after loss")
	}
	recovered, err := ConfigureNetworkStopped(s.path, "local")
	mustOK(t, err)
	if mode(recovered) != "local" || recovered.ManagedCAFingerprint != disk.ManagedCAFingerprint {
		t.Fatal("recovery discarded identity")
	}
}

func TestAID09CustomPreflightAndRollback(t *testing.T) {
	s := fixture(t)
	mustOK(t, s.PrepareAuthority())
	mustOK(t, s.Apply("managed", revision(s.configuration)))
	public := s.PublicCA()
	cfg := s.configuration
	path := filepath.Join(tlsDirectory(cfg), "server.pem")
	caPath := filepath.Join(tlsDirectory(cfg), "authority.pem")
	mustOK(t, s.Close(context.Background()))
	cfg.CustomHTTPS = &config.HTTPSProfile{ListenAddress: cfg.ListenAddress, PublicURL: cfg.PublicURL, Certificate: path, PrivateKey: caPath}
	mustOK(t, config.Save(s.path, cfg))
	s = New(s.path, cfg)
	mustOK(t, s.Start(func(config.Config) http.Handler { return http.NotFoundHandler() }))
	defer s.Close(context.Background())
	if err := s.Apply("custom", revision(cfg)); err == nil {
		t.Fatal("mismatched keys accepted")
	}
	_, port, _ := net.SplitHostPort(cfg.ListenAddress)
	address := net.JoinHostPort("127.0.0.1", port)
	verifiedPeer(t, address, "localhost", public)
	onDisk, err := config.Load(s.path)
	mustOK(t, err)
	if onDisk.NetworkMode != "managed" {
		t.Fatal("failed preflight changed active mode")
	}
	mustOK(t, s.Close(context.Background()))
	cfg.CustomHTTPS.PrivateKey = path
	mustOK(t, config.Save(s.path, cfg))
	custom, err := ConfigureNetworkStopped(s.path, "custom")
	mustOK(t, err)
	s = New(s.path, custom)
	mustOK(t, s.Start(func(config.Config) http.Handler { return http.NotFoundHandler() }))
	defer s.Close(context.Background())
	verifiedPeer(t, address, "127.0.0.1", public)
	if mode(s.configuration) != "custom" {
		t.Fatal("custom not active")
	}
	for _, host := range []string{"other.invalid", "127.0.0.1"} {
		c := custom
		c.PublicURL = "https://" + host + ":" + port
		now := time.Now()
		if host == "127.0.0.1" {
			now = now.AddDate(2, 0, 0)
		}
		if _, err := customPair(c, now); err == nil {
			t.Fatal("invalid name or lifetime accepted")
		}
	}
	mustOK(t, s.Apply("lan", revision(s.configuration)))
	mustOK(t, s.Apply("local", revision(s.configuration)))
}

func TestAID09DamagedAuthority(t *testing.T) {
	s := fixture(t)
	mustOK(t, s.PrepareAuthority())
	cfg := s.configuration
	path := filepath.Join(tlsDirectory(cfg), "authority.pem")
	mustOK(t, os.WriteFile(path, []byte("incomplete"), 0600))
	if err := s.Apply("managed", revision(cfg)); err == nil {
		t.Fatal("damaged root accepted")
	}
	if err := s.PrepareAuthority(); err == nil {
		t.Fatal("damaged root recreated")
	}
	data, err := os.ReadFile(path)
	mustOK(t, err)
	if string(data) != "incomplete" {
		t.Fatal("overwrote damaged evidence")
	}
	assertServing(t, s, "local")
}

func TestAID09RejectsClientOnlyCertificate(t *testing.T) {
	s := fixture(t)
	cfg := s.configuration
	bundle, err := issue(&x509.Certificate{Subject: pkix.Name{CommonName: "localhost"}, DNSNames: []string{"localhost"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}, nil, nil)
	mustOK(t, err)
	path := filepath.Join(t.TempDir(), "client.pem")
	mustOK(t, os.WriteFile(path, bundle, 0600))
	cfg.TLSCertificate, cfg.TLSPrivateKey, cfg.PublicURL = path, path, "https://localhost"
	if _, err := customPair(cfg, time.Now()); err == nil {
		t.Fatal("accepted client-only certificate")
	}
}
