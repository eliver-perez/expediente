package httpapi

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"time"

	"gestor-documental/internal/backups"
	"gestor-documental/internal/config"
	"gestor-documental/internal/diagnostics"
	"gestor-documental/internal/domain"
	"gestor-documental/internal/identity"
	"gestor-documental/internal/libraries"
	"gestor-documental/internal/licensing"
	"gestor-documental/internal/network"
)

//go:embed all:assets
var compiledAssets embed.FS

type Server struct {
	backups          *backups.Service
	libraries        *libraries.Service
	identity         *identity.Service
	configuration    config.Config
	logger           *slog.Logger
	publicHost       string
	defaultPort      string
	secure           bool
	trustedProxies   []netip.Prefix
	network          *network.Service
	folderAuthMu     sync.Mutex
	folderAuth       map[string]*folderAuthorization
	folderSelections map[string]*folderSelection
}

func (server *Server) WithBackups(service *backups.Service) *Server {
	server.backups = service
	return server
}

func (server *Server) WithNetwork(service *network.Service) *Server {
	server.network = service
	return server
}

func New(service *identity.Service, configuration config.Config, logger *slog.Logger) *Server {
	publicURL, _ := url.Parse(configuration.PublicURL)
	server := &Server{libraries: libraries.New(service), identity: service, configuration: configuration, logger: logger, publicHost: publicURL.Host, secure: publicURL.Scheme == "https", folderAuth: make(map[string]*folderAuthorization)}
	server.defaultPort = ":80"
	if server.secure {
		server.defaultPort = ":443"
	}
	for _, cidr := range configuration.TrustedProxies {
		prefix, err := netip.ParsePrefix(cidr)
		if err == nil {
			server.trustedProxies = append(server.trustedProxies, prefix)
		}
	}
	return server
}

type contextKey int

const metadataKey contextKey = 1

func metadata(request *http.Request) domain.RequestMetadata {
	return request.Context().Value(metadataKey).(domain.RequestMetadata)
}

func (server *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	server.libraryRoutes(mux)
	server.backupRoutes(mux)
	server.observabilityRoutes(mux)
	server.licenseRoutes(mux)
	mux.HandleFunc("GET /api/v1/eula", server.setup("", server.eulaGet))
	mux.HandleFunc("GET /api/v1/about", server.setup("", server.about))
	mux.HandleFunc("POST /api/v1/eula/accept", server.setup("license.manage", server.eulaAccept))
	mux.HandleFunc("POST /api/v1/local-folder-authorizations", server.protected("", licensing.WriteDocuments, server.startFolderAuthorization))
	mux.HandleFunc("POST /api/v1/local-folder-authorizations/{ticket}/claim", server.claimFolderAuthorization)
	mux.HandleFunc("GET /api/v1/local-folder-authorizations/{ticket}/describe", server.describeFolderAuthorization)
	mux.HandleFunc("POST /api/v1/local-folder-authorizations/{ticket}/probe", server.probeFolderAuthorization)
	mux.HandleFunc("POST /api/v1/local-folder-authorizations/{ticket}/finish", server.finishFolderAuthorization)
	mux.HandleFunc("GET /api/v1/local-folder-authorizations/{ticket}/status", server.protected("", licensing.ReadDocuments, server.folderAuthorizationStatus))
	mux.HandleFunc("POST /api/v1/folder-selections", server.protected("", licensing.ReadDocuments, server.startFolderSelection))
	mux.HandleFunc("GET /api/v1/folder-selections/{ticket}", server.protected("", licensing.ReadDocuments, server.folderSelectionStatus))
	mux.HandleFunc("POST /api/v1/folder-selections/{ticket}/claim", server.claimFolderSelection)
	mux.HandleFunc("POST /api/v1/folder-selections/{ticket}/finish", server.finishFolderSelection)
	mux.HandleFunc("POST /api/v1/libraries/{library}/folder-browser", server.protected("", licensing.ReadDocuments, server.browseFolders))
	mux.HandleFunc("GET /api/v1/system/previews", server.protected("system.configure", licensing.ReadDocuments, server.previewConfiguration))
	mux.HandleFunc("PUT /api/v1/system/previews", server.protected("system.configure", licensing.WriteDocuments, server.previewConfiguration))
	mux.HandleFunc("POST /api/v1/system/previews/clear", server.protected("system.configure", licensing.WriteDocuments, server.clearPreviews))
	mux.HandleFunc("GET /api/v1/documents/{document}/preview", server.protected("", licensing.ReadDocuments, server.documentPreview))
	mux.HandleFunc("POST /api/v1/documents/{document}/preview", server.protected("", licensing.WriteDocuments, server.documentPreview))
	mux.HandleFunc("GET /api/v1/documents/{document}/preview/content", server.protected("", licensing.ReadDocuments, server.previewContent))
	mux.HandleFunc("GET /health/live", func(writer http.ResponseWriter, request *http.Request) {
		writeJSON(writer, 200, map[string]string{"status": "ok", "product": "AIDEX"})
	})
	mux.HandleFunc("POST /api/v1/auth/login", server.login)
	mux.HandleFunc("GET /api/v1/auth/session", server.setup("", server.session))
	mux.HandleFunc("POST /api/v1/auth/activity", server.authorized("", licensing.SecurityAdministration, false, true, func(w http.ResponseWriter, _ *http.Request, _ domain.Principal) {
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /api/v1/auth/logout", server.setup("", server.logout))
	mux.HandleFunc("GET /api/v1/account", server.protected("", licensing.SecurityAdministration, server.account))
	mux.HandleFunc("POST /api/v1/account/password", server.protected("", licensing.SecurityAdministration, server.changePassword))
	mux.HandleFunc("GET /api/v1/account/sessions", server.protected("", licensing.SecurityAdministration, server.sessions))
	mux.HandleFunc("GET /api/v1/users", server.protected("users.manage", licensing.SecurityAdministration, server.users))
	mux.HandleFunc("POST /api/v1/users", server.protected("users.manage", licensing.SecurityAdministration, server.createUser))
	mux.HandleFunc("PATCH /api/v1/users/{id}", server.protected("users.manage", licensing.SecurityAdministration, server.updateUser))
	mux.HandleFunc("POST /api/v1/users/{id}/password-reset", server.protected("users.reset_password", licensing.SecurityAdministration, server.resetPassword))
	mux.HandleFunc("POST /api/v1/users/{id}/revoke-sessions", server.protected("sessions.revoke", licensing.SecurityAdministration, server.revokeSessions))
	mux.HandleFunc("GET /api/v1/roles", server.protected("permissions.manage_global", licensing.SecurityAdministration, server.roles))
	mux.HandleFunc("PUT /api/v1/users/{id}/global-roles", server.protected("permissions.manage_global", licensing.SecurityAdministration, server.setRoles))
	mux.HandleFunc("GET /api/v1/sessions", server.protected("sessions.read_all", licensing.SecurityAdministration, server.sessions))
	mux.HandleFunc("GET /api/v1/authentication-attempts", server.protected("authentication_attempts.read", licensing.SecurityAdministration, server.attempts))
	mux.HandleFunc("GET /api/v1/audit-events", server.protected("audit.read_global", licensing.ReadDocuments, server.auditList))
	mux.HandleFunc("GET /api/v1/audit-options", server.protected("audit.read_global", licensing.ReadDocuments, server.auditOptions))
	mux.HandleFunc("GET /api/v1/audit-events/{id}", server.protected("audit.read_global", licensing.ReadDocuments, server.auditDetail))
	mux.HandleFunc("GET /api/v1/system/status", server.protected("system.configure", licensing.ReadDocuments, server.status))
	mux.HandleFunc("GET /api/v1/system/processing-policy", server.protected("system.configure", licensing.ReadDocuments, server.processingPolicy))
	mux.HandleFunc("PUT /api/v1/system/processing-policy", server.protected("system.configure", licensing.WriteDocuments, server.processingPolicy))
	mux.HandleFunc("GET /api/v1/system/processing", server.protected("system.configure", licensing.ReadDocuments, server.processingConfiguration))
	mux.HandleFunc("GET /api/v1/system/advanced", server.protected("system.configure", licensing.ReadDocuments, server.advancedConfiguration))
	mux.HandleFunc("PUT /api/v1/system/advanced", server.protected("system.configure", licensing.WriteDocuments, server.advancedConfiguration))
	mux.HandleFunc("GET /api/v1/libraries/{library}/advanced-settings", server.protected("", licensing.ReadDocuments, server.advancedConfiguration))
	mux.HandleFunc("PUT /api/v1/libraries/{library}/advanced-settings", server.protected("", licensing.WriteDocuments, server.advancedConfiguration))
	mux.HandleFunc("GET /api/v1/system/files", server.protected("system.configure", licensing.ReadDocuments, server.fileConfiguration))
	mux.HandleFunc("PUT /api/v1/system/files", server.protected("system.configure", licensing.WriteDocuments, server.fileConfiguration))
	mux.HandleFunc("PUT /api/v1/system/processing", server.protected("system.configure", licensing.WriteDocuments, server.processingConfiguration))
	mux.HandleFunc("GET /api/v1/system/network", server.protected("system.configure", licensing.ReadDocuments, server.networkConfiguration))
	mux.HandleFunc("POST /api/v1/system/network/authority", server.protected("system.configure", licensing.WriteDocuments, server.prepareNetworkCA))
	mux.HandleFunc("GET /api/v1/system/network/AIDEX-CA.crt", server.protected("system.configure", licensing.ReadDocuments, server.downloadNetworkCA))
	mux.HandleFunc("PUT /api/v1/system/network", server.protected("system.configure", licensing.WriteDocuments, server.networkConfiguration))
	mux.HandleFunc("/api/", func(writer http.ResponseWriter, request *http.Request) {
		server.fail(writer, request, domain.Failure("NOT_FOUND", "No se encontró el endpoint.", 404))
	})
	mux.HandleFunc("/", server.frontend)
	return server.boundary(mux)
}

type authorizedHandler func(http.ResponseWriter, *http.Request, domain.Principal)

func (server *Server) protected(permission string, operation licensing.Operation, handler authorizedHandler) http.HandlerFunc {
	return server.authorized(permission, operation, true, false, handler)
}
func (server *Server) setup(permission string, handler authorizedHandler) http.HandlerFunc {
	return server.authorized(permission, licensing.SecurityAdministration, false, false, handler)
}
func (server *Server) authorized(permission string, operation licensing.Operation, requireAcceptance, activity bool, handler authorizedHandler) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		cookie, err := request.Cookie(server.cookieName())
		if err != nil {
			server.fail(writer, request, domain.Failure("SESSION_REQUIRED", "Inicia sesión para continuar.", 401))
			return
		}
		principal, err := server.identity.Authenticate(request.Context(), cookie.Value, false, metadata(request))
		if err != nil {
			server.fail(writer, request, err)
			return
		}
		if permission != "" && !principal.Can(permission) {
			server.fail(writer, request, domain.Failure("FORBIDDEN", "No tienes permiso para esta operación.", 403))
			return
		}
		if request.Method != "GET" && request.Method != "HEAD" && !identity.VerifyCSRF(principal, request.Header.Get("X-CSRF-Token")) {
			server.fail(writer, request, domain.Failure("CSRF_INVALID", "La solicitud no pudo validarse. Recarga la página.", 403))
			return
		}
		if requireAcceptance {
			accepted, err := server.eulaAccepted(request.Context())
			if err != nil {
				server.fail(writer, request, err)
				return
			}
			if !accepted {
				server.fail(writer, request, domain.Failure("EULA_ACCEPTANCE_REQUIRED", "El administrador debe aceptar el contrato de licencia vigente antes de utilizar AIDEX.", 403))
				return
			}
		}
		if err := server.identity.License.Check(request.Context(), operation); err != nil {
			server.fail(writer, request, err)
			return
		}
		if activity {
			principal, err = server.identity.Authenticate(request.Context(), cookie.Value, true, metadata(request))
			if err != nil {
				server.fail(writer, request, err)
				return
			}
		}
		handler(writer, request, principal)
	}
}

func (server *Server) boundary(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requestID := domain.NewID()
		request = request.WithContext(context.WithValue(request.Context(), metadataKey, domain.RequestMetadata{RequestID: requestID, ObservedIP: server.observedIP(request), UserAgent: request.UserAgent()}))
		writer.Header().Set("X-Request-ID", requestID)
		writer.Header().Set("X-Content-Type-Options", "nosniff")
		writer.Header().Set("X-Frame-Options", "DENY")
		writer.Header().Set("Referrer-Policy", "no-referrer")
		writer.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		writer.Header().Set("Cache-Control", "no-store")
		if server.secure {
			writer.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		defer func() {
			if recover() != nil {
				server.logger.Error("request panic", "request_id", requestID)
				server.fail(writer, request, domain.Failure("HTTP_PANIC", "No se pudo completar la operación.", 500))
			}
		}()
		allowedHost := matchesAuthority(request.Host, server.publicHost, server.defaultPort)
		if server.configuration.NetworkMode == "managed" {
			allowedHost = network.AllowsManagedHost(request.Host, server.configuration)
		} else if server.configuration.NetworkMode == "lan" {
			allowedHost = network.AllowsHost(request.Host, server.configuration.ListenAddress)
		}
		if !allowedHost {
			server.fail(writer, request, domain.Failure("INVALID_HOST", "Host no permitido.", 400))
			return
		}
		// A connection accepted before switching to local mode must not retain
		// LAN access through keep-alive. In-flight responses may finish normally.
		if server.network != nil && server.network.LocalOnly() && !remoteAddress(request).IsLoopback() {
			server.fail(writer, request, domain.Failure("NETWORK_LOCAL_ONLY", "AIDEX solo permite acceso desde este equipo.", 403))
			return
		}
		if server.network != nil && server.network.RequiresHTTPS() && !server.secure {
			server.fail(writer, request, domain.Failure("HTTPS_REQUIRED", "Se requiere HTTPS.", 403))
			return
		}
		if server.secure && request.TLS == nil && (!server.isTrusted(remoteAddress(request)) || request.Header.Get("X-Forwarded-Proto") != "https") {
			server.fail(writer, request, domain.Failure("HTTPS_REQUIRED", "Se requiere una conexión HTTPS.", 403))
			return
		}
		localFolderHandoff := localOnly(request) && (((runtime.GOOS == "windows" || runtime.GOOS == "darwin") && strings.HasPrefix(request.URL.Path, "/api/v1/local-folder-authorizations/")) || strings.HasPrefix(request.URL.Path, "/api/v1/folder-selections/"))
		if request.Method != "GET" && request.Method != "HEAD" && !localFolderHandoff {
			expectedOrigin := server.configuration.PublicURL
			if server.configuration.NetworkMode == "managed" {
				expectedOrigin = "https://" + request.Host
			} else if server.configuration.NetworkMode == "lan" {
				expectedOrigin = "http://" + request.Host
			}
			scheme, expectedHost, _ := strings.Cut(expectedOrigin, "://")
			originHost, hasScheme := strings.CutPrefix(request.Header.Get("Origin"), scheme+"://")
			if !hasScheme || !matchesAuthority(originHost, expectedHost, server.defaultPort) {
				server.fail(writer, request, domain.Failure("CSRF_INVALID", "Origen no permitido.", 403))
				return
			}
		}
		if request.Header.Get("Sec-Fetch-Site") == "cross-site" {
			server.fail(writer, request, domain.Failure("CSRF_INVALID", "Origen no permitido.", 403))
			return
		}
		next.ServeHTTP(writer, request)
	})
}

// Browsers omit a scheme's default port. Derive equivalent spellings only
// from the authorized authority, never by trimming an untrusted Host/Origin.
func matchesAuthority(actual, expected, defaultPort string) bool {
	if actual == expected {
		return true
	}
	if _, port, err := net.SplitHostPort(expected); err == nil {
		return ":"+port == defaultPort && actual == strings.TrimSuffix(expected, defaultPort)
	}
	return actual == expected+defaultPort
}

func remoteAddress(request *http.Request) netip.Addr {
	host, _, err := net.SplitHostPort(request.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	address, _ := netip.ParseAddr(host)
	return address.Unmap()
}
func (server *Server) isTrusted(address netip.Addr) bool {
	for _, prefix := range server.trustedProxies {
		if prefix.Contains(address) {
			return true
		}
	}
	return false
}
func (server *Server) observedIP(request *http.Request) string {
	address := remoteAddress(request)
	if !address.IsValid() {
		return "unknown"
	}
	if !server.isTrusted(address) {
		return address.String()
	}
	forwarded := strings.Split(request.Header.Get("X-Forwarded-For"), ",")
	if len(forwarded) > 16 {
		return address.String()
	}
	for index := len(forwarded) - 1; index >= 0; index-- {
		if !server.isTrusted(address) {
			break
		}
		candidate, err := netip.ParseAddr(strings.TrimSpace(forwarded[index]))
		if err != nil {
			return remoteAddress(request).String()
		}
		address = candidate.Unmap()
	}
	return address.String()
}

func (server *Server) cookieName() string {
	if server.secure {
		return "__Host-documental-session"
	}
	return "documental-local-session"
}
func (server *Server) clearCookie(writer http.ResponseWriter) {
	http.SetCookie(writer, &http.Cookie{Name: server.cookieName(), Value: "", Path: "/", HttpOnly: true, Secure: server.secure, SameSite: http.SameSiteLaxMode, MaxAge: -1, Expires: time.Unix(1, 0)})
}

func writeJSON(writer http.ResponseWriter, status int, payload any) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.WriteHeader(status)
	if status != 204 {
		_ = json.NewEncoder(writer).Encode(payload)
	}
}

func (server *Server) fail(writer http.ResponseWriter, request *http.Request, err error) {
	failure := &domain.Error{Code: "INTERNAL_ERROR", Message: "No se pudo completar la operación.", Status: 500}
	if !errors.As(err, &failure) {
		failure = &domain.Error{Code: "INTERNAL_ERROR", Message: "No se pudo completar la operación.", Status: 500}
		// Deliberately exclude raw SQL, request bodies, paths and secret-bearing errors.
		server.logger.Error("request failed", "request_id", metadata(request).RequestID, "error_type", fmt.Sprintf("%T", err))
	}
	// An older in-flight request must not delete a cookie issued by a newer login.
	if failure.Status >= 500 || failure.Code == "ROOT_PERMISSION_DENIED" || failure.Code == "ROOT_PRIVACY_DENIED" || failure.Code == "ROOT_NOT_FOUND" || failure.Code == "ROOT_NETWORK_UNAVAILABLE" || failure.Code == "ROOT_READ_FAILED" {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = diagnostics.Record(ctx, server.identity.Database, "http", failure.Code, diagnostics.Context{RequestID: metadata(request).RequestID, Operation: "http", HTTPStatus: failure.Status})
	}
	// Logout/password changes explicitly clear it; stale sessions are already invalid in DB.
	if failure.Status == 429 {
		writer.Header().Set("Retry-After", "60")
	}
	writeJSON(writer, failure.Status, map[string]any{"error": map[string]any{"code": failure.Code, "message": failure.Message, "request_id": metadata(request).RequestID}})
}

func AssetsReady() bool { _, err := compiledAssets.ReadFile("assets/index.html"); return err == nil }
func (server *Server) frontend(writer http.ResponseWriter, request *http.Request) {
	if request.Method != "GET" && request.Method != "HEAD" {
		server.fail(writer, request, domain.Failure("NOT_FOUND", "No se encontró la página.", 404))
		return
	}
	for _, component := range strings.Split(request.URL.Path, "/") {
		if strings.HasPrefix(component, ".") {
			http.NotFound(writer, request)
			return
		}
	}
	assets, err := fs.Sub(compiledAssets, "assets")
	if err != nil {
		http.NotFound(writer, request)
		return
	}
	if strings.HasPrefix(request.URL.Path, "/assets/") {
		http.FileServer(http.FS(assets)).ServeHTTP(writer, request)
		return
	}
	switch request.URL.Path {
	case "/", "/login", "/account", "/libraries", "/search", "/admin/users", "/admin/access", "/admin/events", "/admin/license", "/admin/backups", "/admin/eula", "/admin/about", "/admin/processing", "/admin/network", "/admin/files", "/admin/previews", "/admin/advanced", "/admin/settings", "/admin/dashboard", "/admin/errors":
		contents, err := fs.ReadFile(assets, "index.html")
		if err != nil {
			http.Error(writer, "Aplicación no disponible.", 503)
			return
		}
		writer.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = writer.Write(contents)
	default:
		http.NotFound(writer, request)
	}
}
