package network

import (
	"fmt"
	"net"
	"strconv"
	"time"

	"gestor-documental/internal/config"
)

// ConfigureStopped is for an administrator with the exclusive installation
// lock. It changes no library or license state and refuses custom TLS setups.
func ConfigureStopped(path string, port int) (config.Config, error) {
	old, err := config.Load(path)
	if err != nil {
		return old, err
	}
	if port < 1 || port > 65535 {
		return old, fmt.Errorf("el puerto debe estar entre 1 y 65535")
	}
	if mode(old) == "custom" {
		return old, fmt.Errorf("la configuración HTTPS personalizada requiere administración propia")
	}
	_, previous, _ := net.SplitHostPort(old.ListenAddress)
	if previous == strconv.Itoa(port) {
		return old, nil
	}
	next := old
	host, _, _ := net.SplitHostPort(old.ListenAddress)
	next.ListenAddress = net.JoinHostPort(host, strconv.Itoa(port))
	scheme := "http"
	if old.NetworkMode == "managed" {
		scheme = "https"
	}
	next.PublicURL = scheme + "://127.0.0.1:" + strconv.Itoa(port)
	if err = next.Validate(); err != nil {
		return old, err
	}
	if _, _, err = prepareTLS(next, time.Now()); err != nil {
		return old, err
	}
	listener, err := listen(next)
	if err != nil {
		return old, fmt.Errorf("el puerto %d está ocupado o no disponible: %w", port, err)
	}
	_ = listener.Close()
	if err = config.Save(path, next); err != nil {
		return old, err
	}
	return next, nil
}

// ConfigureNetworkStopped is the local recovery path, including when an active
// certificate is unreadable. Validate and bind the candidate before publishing.
func ConfigureNetworkStopped(path, selected string) (config.Config, error) {
	old, err := config.Load(path)
	if err != nil {
		return old, err
	}
	if selected != "local" && selected != "custom" && !LANMode(selected) {
		return old, fmt.Errorf("modalidad de red desconocida")
	}
	_, raw, _ := net.SplitHostPort(old.ListenAddress)
	if selected == "custom" && old.CustomHTTPS != nil {
		_, raw, _ = net.SplitHostPort(old.CustomHTTPS.ListenAddress)
	}
	port, err := strconv.Atoi(raw)
	if err != nil {
		return old, err
	}
	next, err := networkCandidate(old, selected, port)
	if err != nil {
		return old, err
	}
	if _, _, err = prepareTLS(next, time.Now()); err != nil {
		return old, err
	}
	listener, err := listen(next)
	if err != nil {
		return old, err
	}
	defer listener.Close()
	if err = preflightProxy(next, listener, nil); err != nil {
		return old, err
	}
	if err = config.Save(path, next); err != nil {
		return old, err
	}
	if err = publishEndpoint(path, next.PublicURL); err != nil {
		if rollback := config.Save(path, old); rollback != nil {
			return old, fmt.Errorf("no se pudo restaurar la configuración: %w", rollback)
		}
		return old, err
	}
	return next, nil
}
