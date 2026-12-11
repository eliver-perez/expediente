// Package network owns the HTTP listener and operating system diagnostics.
package network

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"gestor-documental/internal/config"
	"gestor-documental/internal/domain"
)

type Service struct {
	mu            sync.Mutex
	configuration config.Config
	path          string
	factory       func(config.Config) http.Handler
	listener      net.Listener
	server        *http.Server
	errors        chan error
	closed        bool
	activeTLS     *atomic.Pointer[tls.Certificate]
	caPublic      *x509.Certificate
	renewalFailed bool
	stop          chan struct{}
	draining      map[*http.Server]bool
}

func New(path string, configuration config.Config) *Service {
	return &Service{path: path, configuration: configuration, errors: make(chan error, 1), stop: make(chan struct{}), draining: make(map[*http.Server]bool)}
}

func (s *Service) Start(factory func(config.Config) http.Handler) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listener != nil || s.closed {
		return fmt.Errorf("network service already started or closed")
	}
	if err := s.configuration.Validate(); err != nil {
		return err
	}
	pair, ca, err := prepareTLS(s.configuration, time.Now())
	if err != nil {
		return err
	}
	if ca == nil && s.configuration.ManagedCAFingerprint != "" {
		ca, _ = readPublicCA(s.configuration)
	}
	s.caPublic = ca
	listener, err := listen(s.configuration)
	if err != nil {
		return err
	}
	s.factory = factory
	s.serve(listener, s.configuration, pair)
	go s.renewCertificates()
	return nil
}

func (s *Service) serve(listener net.Listener, configuration config.Config, pair *tls.Certificate) {
	server := &http.Server{Handler: s.factory(configuration), ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 20 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16384}
	s.activeTLS = nil
	if pair != nil {
		active := new(atomic.Pointer[tls.Certificate])
		active.Store(pair)
		s.activeTLS = active
		server.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			p := active.Load()
			now := time.Now()
			if now.Before(p.Leaf.NotBefore) || !now.Before(p.Leaf.NotAfter) {
				return nil, fmt.Errorf("certificado TLS fuera de vigencia")
			}
			return p, nil
		}}
	}
	s.server, s.listener = server, listener
	go func() {
		var err error
		if pair != nil {
			err = server.ServeTLS(listener, "", "")
		} else {
			err = server.Serve(listener)
		}
		if err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
			select {
			case s.errors <- err:
			default:
			}
		}
	}()
}

func (s *Service) Errors() <-chan error { return s.errors }

func listen(configuration config.Config) (net.Listener, error) {
	protocol := "tcp"
	if mode(configuration) != "custom" {
		// tcp may promote a wildcard IPv4 address to a dual-stack IPv6 socket.
		// The local/LAN setting deliberately controls IPv4 only on every OS.
		protocol = "tcp4"
	}
	if LANMode(mode(configuration)) {
		if err := checkLANPort(configuration.ListenAddress); err != nil {
			return nil, err
		}
	}
	return net.Listen(protocol, configuration.ListenAddress)
}

func mode(configuration config.Config) string {
	if configuration.NetworkMode != "" {
		return configuration.NetworkMode
	}
	host, port, _ := net.SplitHostPort(configuration.ListenAddress)
	if host == "127.0.0.1" && configuration.PublicURL == "http://127.0.0.1:"+port && configuration.TLSCertificate == "" && len(configuration.TrustedProxies) == 0 {
		return "local"
	}
	return "custom"
}

func revision(configuration config.Config) string {
	return domain.Digest(configuration.NetworkMode + "\n" + configuration.ListenAddress + "\n" + configuration.PublicURL)
}

func (s *Service) LocalOnly() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return mode(s.configuration) == "local"
}

// Apply preserves the current port for callers changing only the access mode.
func (s *Service) Apply(selected, expectedRevision string) error {
	_, raw, _ := net.SplitHostPort(s.currentAddress())
	port, _ := strconv.Atoi(raw)
	return s.ApplyPort(selected, port, expectedRevision)
}

func (s *Service) currentAddress() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.configuration.ListenAddress
}

// ApplyPort changes the listener without restarting indexing or sessions. A new
// port can be bound before the old listener closes; the response on the old
// connection remains available long enough to tell the browser the new URL.
func (s *Service) ApplyPort(selected string, port int, expectedRevision string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.listener == nil {
		return domain.Failure("NETWORK_UNAVAILABLE", "El servicio de red no está disponible.", 503)
	}
	if selected != "local" && !LANMode(selected) && selected != "custom" {
		return domain.Failure("INVALID_REQUEST", "Selecciona acceso local o desde la red.", 422)
	}
	if port < 1 || port > 65535 {
		return domain.Failure("INVALID_REQUEST", "El puerto debe estar entre 1 y 65535.", 422)
	}
	if mode(s.configuration) == "custom" && s.configuration.CustomHTTPS == nil {
		return domain.Failure("NETWORK_CUSTOM", "Esta instalación utiliza una configuración HTTPS o de red personalizada. Se conserva su configuración actual.", 409)
	}
	if expectedRevision != revision(s.configuration) {
		return domain.Failure("REVISION_CONFLICT", "La configuración cambió. Actualiza el diagnóstico antes de guardar.", 409)
	}
	disk, err := config.Load(s.path)
	if err != nil {
		return domain.Failure("NETWORK_CONFIG_READ", "No se pudo leer la configuración privada. Se conserva el acceso actual.", 500)
	}
	if !reflect.DeepEqual(disk, s.configuration) {
		return domain.Failure("REVISION_CONFLICT", "El archivo de configuración cambió fuera de AIDEX. Reinicia el servicio para cargarlo.", 409)
	}
	_, oldPort, _ := net.SplitHostPort(s.configuration.ListenAddress)
	if mode(s.configuration) == selected && oldPort == strconv.Itoa(port) {
		return nil
	}
	old := s.configuration
	next, err := networkCandidate(old, selected, port)
	if err != nil {
		return err
	}
	pair, ca, err := prepareTLS(next, time.Now())
	if err != nil {
		return domain.Failure("NETWORK_TLS_INVALID", "No se pudo validar HTTPS. Revisa la identidad, la vigencia, los nombres y los permisos desde el servidor.", 409)
	}
	var previousPair *tls.Certificate
	if s.activeTLS != nil {
		previousPair = s.activeTLS.Load()
	}
	// Wildcard and loopback listeners cannot own the same port together. Close
	// only acceptance, bind the candidate, then persist. Roll back on either
	// failure; accepted requests drain after their response, including this PUT.
	previousServer := s.server
	samePort := oldPort == strconv.Itoa(port)
	if samePort {
		_ = s.listener.Close()
		defer s.drain(previousServer)
	}
	listener, err := listen(next)
	if err != nil {
		if samePort {
			if restoreErr := s.restore(old, previousPair); restoreErr != nil {
				return restoreErr
			}
		}
		if errors.Is(err, errPortInspection) {
			return domain.Failure("NETWORK_PORT_CHECK_FAILED", "Windows no permitió comprobar los puertos en escucha. Se restauró el acceso anterior.", 409)
		}
		if errors.Is(err, errPortOccupied) {
			return domain.Failure("NETWORK_PORT_IN_USE", "Otro servicio ya utiliza el puerto de AIDEX. Se restauró el acceso anterior.", 409)
		}
		return domain.Failure("NETWORK_PORT_UNAVAILABLE", "No se pudo abrir el puerto de AIDEX en la dirección solicitada. Se restauró el acceso anterior.", 409)
	}
	if err = preflightProxy(next, listener, nil); err != nil {
		_ = listener.Close()
		if samePort {
			if restoreErr := s.restore(old, previousPair); restoreErr != nil {
				return restoreErr
			}
		}
		return domain.Failure("NETWORK_PROXY_INVALID", "El proxy no confirmó la conexión TLS y la ruta hacia AIDEX. Se conservó el acceso anterior.", 409)
	}
	if err = config.Save(s.path, next); err != nil {
		_ = listener.Close()
		if samePort {
			if restoreErr := s.restore(old, previousPair); restoreErr != nil {
				return restoreErr
			}
		}
		return domain.Failure("NETWORK_CONFIG_WRITE", "No se pudo guardar la configuración privada. Se restauró el acceso anterior; revisa los permisos del servicio.", 500)
	}
	if err = publishEndpoint(s.path, next.PublicURL); err != nil {
		_ = listener.Close()
		if saveErr := config.Save(s.path, old); saveErr != nil {
			return domain.Failure("NETWORK_RESTART_REQUIRED", "No se pudo restaurar la configuración anterior. Ejecuta Configurar servidor AIDEX.", 503)
		}
		if samePort {
			if restoreErr := s.restore(old, previousPair); restoreErr != nil {
				return restoreErr
			}
		}
		return domain.Failure("NETWORK_LAUNCHER_WRITE", "No se pudo actualizar el lanzador. Se conservó el puerto anterior.", 500)
	}
	if !samePort {
		_ = s.listener.Close()
		defer s.drain(previousServer)
	}
	s.configuration = next
	if ca != nil {
		s.caPublic = ca
	}
	s.renewalFailed = false
	s.serve(listener, next, pair)
	return nil
}

func (s *Service) restore(configuration config.Config, pair *tls.Certificate) error {
	listener, err := listen(configuration)
	if err != nil {
		s.listener = nil
		// The disk still contains a valid previous configuration. Let the service
		// supervisor restart rather than leave a process claiming to be available.
		select {
		case s.errors <- err:
		default:
		}
		return domain.Failure("NETWORK_RESTART_REQUIRED", "Otro proceso ocupó el puerto durante el cambio. La configuración anterior se conserva; reinicia AIDEX cuando el puerto esté libre.", 503)
	}
	s.serve(listener, configuration, pair)
	return nil
}

func (s *Service) drain(server *http.Server) {
	s.draining[server] = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
		if server.Shutdown(ctx) != nil {
			_ = server.Close()
		}
		s.mu.Lock()
		delete(s.draining, server)
		s.mu.Unlock()
	}()
}

func (s *Service) Close(ctx context.Context) error {
	s.mu.Lock()
	if !s.closed {
		close(s.stop)
	}
	s.closed = true
	server := s.server
	servers := make([]*http.Server, 0, len(s.draining)+1)
	if server != nil {
		servers = append(servers, server)
	}
	for previous := range s.draining {
		servers = append(servers, previous)
	}
	s.mu.Unlock()
	var result error
	for _, current := range servers {
		if err := current.Shutdown(ctx); err != nil {
			_ = current.Close()
			result = err
		}
	}
	return result
}

func LANMode(mode string) bool { return mode == "managed" || mode == "lan" }

func networkCandidate(old config.Config, selected string, port int) (config.Config, error) {
	next := old
	raw := strconv.Itoa(port)
	next.NetworkMode = selected
	next.TLSCertificate, next.TLSPrivateKey = "", ""
	next.TrustedProxies = []string{}
	host, scheme := "127.0.0.1", "http"
	if LANMode(selected) {
		host = "0.0.0.0"
	}
	if selected == "managed" {
		if old.ManagedCAFingerprint == "" {
			return old, domain.Failure("NETWORK_CA_REQUIRED", "Prepara la autoridad certificadora antes de activar HTTPS.", 409)
		}
		scheme = "https"
	}
	next.ListenAddress = net.JoinHostPort(host, raw)
	next.PublicURL = scheme + "://127.0.0.1:" + raw
	if selected == "custom" {
		p := old.CustomHTTPS
		if p == nil {
			return old, domain.Failure("NETWORK_CUSTOM", "Prepara el perfil HTTPS personalizado en la configuración privada del servidor.", 409)
		}
		_, configuredPort, err := net.SplitHostPort(p.ListenAddress)
		u, urlErr := url.Parse(p.PublicURL)
		if err != nil || configuredPort != raw || urlErr != nil || u.Scheme != "https" {
			return old, domain.Failure("NETWORK_CUSTOM", "El puerto y la URL deben coincidir con el perfil HTTPS local.", 422)
		}
		next.NetworkMode = ""
		next.ListenAddress, next.PublicURL = p.ListenAddress, p.PublicURL
		next.TLSCertificate, next.TLSPrivateKey, next.TrustedProxies = p.Certificate, p.PrivateKey, p.TrustedProxies
	}
	return next, next.Validate()
}

func prepareTLS(c config.Config, now time.Time) (*tls.Certificate, *x509.Certificate, error) {
	if c.NetworkMode == "managed" {
		return prepareManaged(c, now, managedNames)
	}
	if c.TLSCertificate != "" {
		p, err := customPair(c, now)
		return &p, nil, err
	}
	return nil, nil, nil
}

func prepareManaged(c config.Config, now time.Time, discover func(config.Config) ([]string, error)) (*tls.Certificate, *x509.Certificate, error) {
	ca, err := authority(c, false, now)
	if err != nil {
		return nil, nil, err
	}
	names, err := discover(c)
	if err != nil {
		return nil, nil, err
	}
	p, err := managedPair(c, ca, names, now)
	return &p, ca.Leaf, err
}

// Rotate on a timer even when clients stay connected. Each listener owns its
// certificate pointer so rollback and draining keep their original TLS policy.
func (s *Service) renewCertificates() {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
			s.refreshManaged(time.Now(), managedNames)
		}
	}
}

func (s *Service) refreshManaged(now time.Time, discover func(config.Config) ([]string, error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.configuration.NetworkMode != "managed" {
		return
	}
	p, _, err := prepareManaged(s.configuration, now, discover)
	s.renewalFailed = err != nil
	if err == nil {
		s.activeTLS.Store(p)
	}
}

func (s *Service) PrepareAuthority() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	disk, err := config.Load(s.path)
	if err != nil || !reflect.DeepEqual(disk, s.configuration) || s.closed {
		return fmt.Errorf("la configuración local cambió o no está disponible")
	}
	ca, err := authority(disk, true, time.Now())
	if err != nil {
		return domain.Failure("NETWORK_CA_RECOVERY", "La autoridad certificadora requiere revisión del administrador local.", 409)
	}
	if err = publishPublicCA(disk, ca.Leaf); err != nil {
		return err
	}
	if disk.ManagedCAFingerprint == "" {
		disk.ManagedCAFingerprint = fingerprint(ca.Leaf)
		if err = config.Save(s.path, disk); err != nil {
			return err
		}
		s.configuration = disk
	}
	s.caPublic = ca.Leaf
	return nil
}

func (s *Service) PublicCA() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.caPublic == nil {
		return nil
	}
	return certificatePEM(s.caPublic)
}

// Recheck stale keep-alive connections when moving from HTTP to HTTPS.
func (s *Service) RequiresHTTPS() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, _ := url.Parse(s.configuration.PublicURL)
	return u.Scheme == "https"
}
