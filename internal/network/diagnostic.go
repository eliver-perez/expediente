package network

import (
	"context"
	"net"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type Diagnostic struct {
	Certificate     CertificateStatus `json:"certificate"`
	CustomPort      int               `json:"custom_port,omitempty"`
	Mode            string            `json:"mode"`
	ListenAddress   string            `json:"listen_address"`
	Port            int               `json:"port"`
	Revision        string            `json:"revision"`
	Editable        bool              `json:"editable"`
	Listening       bool              `json:"listening"`
	LocalURL        string            `json:"local_url"`
	Interfaces      []Interface       `json:"interfaces"`
	InterfacesError bool              `json:"interfaces_error"`
	Firewall        Firewall          `json:"firewall"`
	Platform        string            `json:"platform"`
}

func (s *Service) Diagnose(ctx context.Context) Diagnostic {
	s.mu.Lock()
	configuration := s.configuration
	cert := s.certificateStatus()
	running := s.listener != nil && !s.closed
	s.mu.Unlock()
	_, port, _ := net.SplitHostPort(configuration.ListenAddress)
	number, _ := strconv.Atoi(port)
	available, err := interfaces(port)
	result := Diagnostic{Mode: mode(configuration), ListenAddress: configuration.ListenAddress, Port: number,
		Certificate: cert, Revision: revision(configuration), Editable: mode(configuration) != "custom" || configuration.CustomHTTPS != nil, LocalURL: configuration.PublicURL,
		Interfaces: available, InterfacesError: err != nil, Platform: runtime.GOOS}
	if configuration.CustomHTTPS != nil {
		_, raw, _ := net.SplitHostPort(configuration.CustomHTTPS.ListenAddress)
		result.CustomPort, _ = strconv.Atoi(raw)
	}
	if configuration.NetworkMode == "managed" {
		for i := range available {
			available[i].URL = strings.Replace(available[i].URL, "http://", "https://", 1)
		}
	}
	if running {
		target := configuration.ListenAddress
		if mode(configuration) != "custom" {
			target = net.JoinHostPort("127.0.0.1", port)
		}
		connection, dialErr := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", target)
		if dialErr == nil {
			result.Listening = true
			_ = connection.Close()
		}
	}
	result.Firewall = inspectFirewall(ctx, port)
	return result
}

// Caller holds the service lock. Only public fields leave the network layer.
func (s *Service) certificateStatus() CertificateStatus {
	c := s.configuration
	status := CertificateStatus{State: "inactive", Renewal: "inactive"}
	if ca := s.caPublic; ca != nil {
		status.Authority = ca.Subject.CommonName
		status.CAExpires = ca.NotAfter
		status.Fingerprint = fingerprint(ca)
	} else if c.ManagedCAFingerprint != "" {
		status.Renewal = "recovery"
	}
	if s.activeTLS != nil {
		leaf := s.activeTLS.Load().Leaf
		status.State = "valid"
		if now := time.Now(); now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) {
			status.State = "expired"
		}
		status.Expires = leaf.NotAfter
		status.URLs = []string{c.PublicURL}
		if c.NetworkMode == "managed" {
			status.Renewal = "automatic"
			if s.renewalFailed {
				status.Renewal = "recovery"
			} else if s.caPublic != nil && time.Until(s.caPublic.NotAfter) <= renewalWindow {
				status.Renewal = "replace_ca"
			}
			_, port, _ := net.SplitHostPort(c.ListenAddress)
			status.URLs = nil
			for _, name := range leafNames(leaf) {
				status.URLs = append(status.URLs, "https://"+net.JoinHostPort(name, port))
			}
		} else {
			status.Renewal = "customer"
		}
	} else if strings.HasPrefix(c.PublicURL, "https://") {
		status.State = "proxy"
		status.Renewal = "customer"
		status.URLs = []string{c.PublicURL}
	}
	return status
}
