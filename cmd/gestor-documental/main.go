package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"gestor-documental/internal/backups"
	"gestor-documental/internal/buildinfo"
	"gestor-documental/internal/config"
	"gestor-documental/internal/domain"
	"gestor-documental/internal/httpapi"
	"gestor-documental/internal/identity"
	"gestor-documental/internal/libraries"
	"gestor-documental/internal/licensing"
	"gestor-documental/internal/macoscontrol"
	"gestor-documental/internal/maintenance"
	"gestor-documental/internal/network"
	"gestor-documental/internal/previews"
	"gestor-documental/internal/storage"
	"golang.org/x/term"
)

func main() {
	if err := runHost(run); err != nil {
		var failure *domain.Error
		if errors.As(err, &failure) {
			fmt.Fprintln(os.Stderr, "Error:", failure.Message)
		} else {
			fmt.Fprintln(os.Stderr, "Error:", err)
		}
		os.Exit(1)
	}
}

func run(ctx context.Context, ready func()) error {
	if len(os.Args) < 2 {
		return fmt.Errorf("uso: aidex-server version|init|configure-license|doctor|check-state|erase-internal-data|bootstrap|recover-admin|recover-license|migrate|rollback-empty|serve [--config RUTA]")
	}
	command := os.Args[1]
	if command == "version" {
		fmt.Printf("AIDEX %s (%s; %s/%s)\n", buildinfo.DisplayVersion(), buildinfo.Channel, runtime.GOOS, runtime.GOARCH)
		return nil
	}
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	recoveryReason := flags.String("reason", "", "Motivo de recuperación de identidad de licencia")
	confirmErase := flags.Bool("confirm-erase-internal-data", false, "Confirmar eliminación de metadatos; conserva documentos físicos")
	confirmRecovery := flags.Bool("confirm-license-recovery", false, "Confirmar nueva identidad; requiere nueva activación del proveedor")
	configurationPath := flags.String("config", "", "Archivo privado de configuración (por defecto, el del usuario)")
	initialState := flags.String("state", "", "Directorio de datos (solo init)")
	initialListen := flags.String("listen", "", "IP:puerto inicial (solo init; HTTP local)")
	networkMode := flags.String("mode", "", "Modalidad de acceso para configure-network")
	converter := flags.String("program", "", "Ruta protegida de LibreOffice o auto")
	selectedPort := flags.Int("port", 0, "Puerto TCP para configure-port; requiere servicio detenido")
	initialTools := flags.String("tools", "", "Directorio absoluto de herramientas PDF/OCR (solo init)")
	initialTessdata := flags.String("tessdata", "", "Directorio absoluto de idiomas OCR (solo init)")
	initialFontconfig := flags.String("fontconfig", "", "Archivo absoluto de fuentes (solo init)")
	samples := flags.String("sample-directory", "", "Directorio de PDF de diagnóstico (solo doctor)")
	bootstrapSocket := flags.String("bootstrap-socket", "", "Conexión local del asistente de macOS")
	bootstrapUID := flags.Int("bootstrap-peer-uid", 0, "Identidad local del asistente de macOS")
	if err := flags.Parse(os.Args[2:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("argumentos no reconocidos")
	}
	// System accounts may have no HOME/APPDATA. An explicit installer path must
	// work without consulting a user profile that the service does not possess.
	if *configurationPath == "" {
		defaultPath, err := config.DefaultPath()
		if err != nil {
			return err
		}
		*configurationPath = defaultPath
	}
	if *samples != "" && command != "doctor" {
		return fmt.Errorf("sample-directory only applies to doctor")
	}
	if command == "macos-receive-bootstrap" {
		return receiveMacOSBootstrap(ctx, *configurationPath, *bootstrapSocket, *bootstrapUID)
	}
	if *bootstrapSocket != "" || *bootstrapUID != 0 {
		return fmt.Errorf("opciones reservadas para el asistente de macOS")
	}
	if command == "init" {
		if *initialTools != "" && !filepath.IsAbs(*initialTools) {
			return fmt.Errorf("tools must be absolute")
		}
		if err := config.InitializeWith(*configurationPath, func(initial *config.Config) {
			if *initialState != "" {
				initial.StateDirectory = *initialState
			}
			if *initialListen != "" {
				initial.ListenAddress = *initialListen
				initial.PublicURL = "http://" + *initialListen
			}
			if *initialTools != "" {
				extension := ""
				if runtime.GOOS == "windows" {
					extension = ".exe"
				}
				initial.Indexing.PDFInfo = filepath.Join(*initialTools, "pdfinfo"+extension)
				initial.Indexing.PDFText = filepath.Join(*initialTools, "pdftotext"+extension)
				initial.Indexing.PDFRender = filepath.Join(*initialTools, "pdftoppm"+extension)
				initial.Indexing.Tesseract = filepath.Join(*initialTools, "tesseract"+extension)
			}
			initial.Indexing.TessdataDirectory = *initialTessdata
			initial.Indexing.FontconfigFile = *initialFontconfig
		}); err != nil {
			return err
		}
		fmt.Println("Configuración privada creada. Ejecuta bootstrap para crear el primer administrador.")
		return nil
	}
	if *initialState != "" || *initialListen != "" || *initialTools != "" || *initialTessdata != "" || *initialFontconfig != "" {
		return fmt.Errorf("state/listen/tools/tessdata only apply to init")
	}
	if command == "recover-macos-installation" {
		if runtime.GOOS != "darwin" {
			return fmt.Errorf("la recuperación del instalador requiere macOS")
		}
		removed, err := maintenance.RecoverMacOSInstallerResidues(*configurationPath)
		for _, path := range removed {
			fmt.Printf("[AIDEX recuperación] residuo retirado=%q\n", path)
		}
		if err != nil {
			return err
		}
		fmt.Printf("[AIDEX recuperación] inventario validado; residuos retirados=%d; instalación nueva permitida\n", len(removed))
		return nil
	}
	if command == "erase-macos-installation" {
		if runtime.GOOS != "darwin" || !*confirmErase {
			return fmt.Errorf("la eliminación completa requiere macOS y confirmación explícita")
		}
		preserved, err := maintenance.EraseMacOSInstallation(*configurationPath)
		if err != nil {
			if preserved != "" {
				fmt.Fprintln(os.Stderr, "Documentos conservados en:", preserved)
			}
			return err
		}
		fmt.Println("Eliminación completa de datos internos verificada.")
		if preserved != "" {
			fmt.Println("Documentos y archivos no reconocidos conservados en:", preserved)
		}
		return nil
	}
	if command == "erase-windows-installation" {
		if runtime.GOOS != "windows" || !*confirmErase {
			return fmt.Errorf("la eliminación completa requiere Windows y confirmación explícita")
		}
		if err := maintenance.EraseWindowsInstallation(*configurationPath); err != nil {
			return err
		}
		fmt.Println("Eliminación del clúster PostgreSQL y de la configuración interna verificada.")
		return nil
	}
	if command == "erase-internal-data" {
		if !*confirmErase {
			return fmt.Errorf("se requiere confirmar la eliminación de los datos internos; los documentos físicos se conservan")
		}
		if err := maintenance.EraseInternal(*configurationPath); err != nil {
			return err
		}
		fmt.Println("Datos internos eliminados. Los documentos físicos y archivos no reconocidos permanecen en sus rutas.")
		return nil
	}
	if command == "configure-license" {
		if err := config.ProvisionProvider(*configurationPath); err != nil {
			return err
		}
		fmt.Println("Servidor y confianza de licencias configurados; bypass deshabilitado. Configuración anterior respaldada.")
		return nil
	}

	if command == "bootstrap-status" || command == "bootstrap-ui" {
		if err := authorizeBootstrapForm(command == "bootstrap-ui"); err != nil {
			return err
		}
	}
	if command != "serve" && command != "doctor" && command != "check-state" && command != "configure-port" && command != "check-network" && command != "configure-converter" && command != "configure-network" && command != "bootstrap-ready" && command != "bootstrap-status" && command != "bootstrap-ui" && command != "bootstrap" && command != "recover-admin" && command != "migrate" && command != "rollback-empty" && command != "recover-license" && command != "macos-document-roots" {
		return fmt.Errorf("comando no reconocido")
	}
	var configuration config.Config
	var err error
	if command == "check-state" {
		configuration, _, err = config.PrepareProvider(*configurationPath)
	} else {
		configuration, err = config.Load(*configurationPath)
	}
	if err != nil {
		return err
	}
	if command == "check-network" {
		if err := network.CheckHealth(ctx, configuration); err != nil {
			return err
		}
		fmt.Println(configuration.PublicURL)
		return nil
	}
	if command == "doctor" {
		return doctor(ctx, configuration, *samples)
	}
	if command == "macos-document-roots" {
		if runtime.GOOS != "darwin" || os.Geteuid() == 0 {
			return fmt.Errorf("la consulta requiere la cuenta de servicio de AIDEX en macOS")
		}
		// The erasure process holds the outer state lock while we inspect the catalog.
		roots, err := maintenance.MacOSRegisteredDocumentRoots(ctx, configuration)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(roots)
	}
	unlock, err := storage.LockState(configuration.StateDirectory)
	if err != nil {
		return err
	}
	defer unlock()
	if command == "configure-network" {
		_, err := network.ConfigureNetworkStopped(*configurationPath, *networkMode)
		return err
	}
	if command == "configure-converter" {
		configuration, err = config.Load(*configurationPath)
		if err != nil {
			return err
		}
		if *converter == "auto" {
			configuration.PreviewConverter = ""
		} else {
			configuration.PreviewConverter = previews.Program(*converter)
			if *converter == "" || configuration.PreviewConverter == "" {
				return fmt.Errorf("selecciona una instalación protegida de LibreOffice o indica --program auto")
			}
		}
		return config.Save(*configurationPath, configuration)
	}
	if command == "configure-port" {
		if *selectedPort == 0 {
			return fmt.Errorf("indica --port entre 1 y 65535")
		}
		updated, err := network.ConfigureStopped(*configurationPath, *selectedPort)
		if err != nil {
			return err
		}
		macoscontrol.Endpoint(*configurationPath, updated.ListenAddress, updated.PublicURL)
		fmt.Println("Puerto configurado:", updated.ListenAddress)
		return nil
	}
	if command == "check-state" {
		macoscontrol.Endpoint(*configurationPath, configuration.ListenAddress, configuration.PublicURL)
		fmt.Println("Configuración y acceso exclusivo al estado: OK. No se abrió ni migró la base de datos.")
		return nil
	}
	database, err := storage.Open(ctx, configuration.StateDirectory)
	if err != nil {
		return err
	}
	defer database.Close()
	if command == "bootstrap-status" {
		var configured, usersExist bool
		if err := database.Reader.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM bootstrap_state), EXISTS(SELECT 1 FROM users)").Scan(&configured, &usersExist); err != nil {
			return err
		}
		switch {
		case configured:
			macoscontrol.Database(*configurationPath, configuration.StateDirectory, "configured")
			fmt.Println("configured")
		case usersExist:
			return fmt.Errorf("ya existen usuarios; utiliza la recuperación local de AIDEX")
		default:
			macoscontrol.Database(*configurationPath, configuration.StateDirectory, "required")
			fmt.Println("required")
		}
		return nil
	}
	if command == "bootstrap-ready" {
		var count int
		if err := database.Reader.QueryRowContext(ctx, "SELECT count(*) FROM bootstrap_state").Scan(&count); err != nil {
			return err
		}
		if count == 0 {
			return fmt.Errorf("falta crear el primer administrador")
		}
		return nil
	}
	if command == "rollback-empty" {
		return database.RollbackEmpty(ctx)
	}
	if command == "migrate" {
		fmt.Println("Migraciones verificadas y aplicadas.")
		return nil
	}
	if command == "recover-license" {
		if !*confirmRecovery {
			return fmt.Errorf("recover-license requires --confirm-license-recovery and --reason; it does not release the commercial activation")
		}
		if err = licensing.RecoverIdentity(ctx, database, configuration.StateDirectory, *recoveryReason); err != nil {
			return err
		}
		fmt.Println("Identidad recuperada y auditada. Solicita al proveedor la transferencia y una nueva activación.")
		return nil
	}
	service, err := identity.New(database, configuration)
	if err != nil {
		return err
	}
	if command == "bootstrap" || command == "bootstrap-ui" || command == "recover-admin" {
		credentials := func() (string, string, string, error) { return readCredentials(command == "bootstrap") }
		if command == "bootstrap-ui" {
			credentials = func() (string, string, string, error) { return readBootstrapForm(os.Stdin) }
		}
		username, displayName, password, err := credentials()
		if err != nil {
			return err
		}
		if command != "recover-admin" {
			err = service.Bootstrap(ctx, username, displayName, password)
		} else {
			err = service.RecoverAdministrator(ctx, username, password)
		}
		if err != nil {
			return err
		}
		macoscontrol.Database(*configurationPath, configuration.StateDirectory, "configured")
		fmt.Println("Operación completada y registrada. Inicia sesión con la nueva contraseña.")
		return nil
	}
	if !httpapi.AssetsReady() {
		return fmt.Errorf("compila primero el frontend con npm --prefix web run build y vuelve a compilar Go")
	}
	backupService, err := backups.New(database, configuration)
	if err != nil {
		return err
	}
	// Apply a confirmed restore only while the state lock is held and before any
	// watcher, queue worker or HTTP listener can observe the database.
	if err := backupService.ApplyPending(ctx, service.License); err != nil {
		return err
	}
	var administratorReady int
	if err := database.Reader.QueryRowContext(ctx, "SELECT count(*) FROM bootstrap_state").Scan(&administratorReady); err != nil {
		return err
	}
	if administratorReady == 0 {
		return fmt.Errorf("ejecuta bootstrap antes de iniciar el servicio")
	}
	macoscontrol.Database(*configurationPath, configuration.StateDirectory, "configured")
	macoscontrol.Endpoint(*configurationPath, configuration.ListenAddress, configuration.PublicURL)
	background, err := libraries.New(service).Start(ctx)
	if err != nil {
		return err
	}
	defer background.Close()
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	access := network.New(*configurationPath, configuration)
	if err := access.Start(func(active config.Config) http.Handler {
		return httpapi.New(service, active, logger).WithBackups(backupService).WithNetwork(access).Handler()
	}); err != nil {
		return err
	}
	defer func() {
		shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = access.Close(shutdown)
	}()
	termination, stop := context.WithCancel(ctx)
	defer stop()
	licenseDone := make(chan struct{})
	go func() { defer close(licenseDone); service.License.Run(termination) }()
	defer func() { stop(); <-licenseDone }()
	logger.Info("service starting", "address", configuration.ListenAddress, "version", buildinfo.DisplayVersion(), "channel", buildinfo.Channel)
	ready()
	select {
	case err := <-access.Errors():
		return err
	case <-termination.Done():
	}
	return nil
}

func readCredentials(includeName bool) (string, string, string, error) {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return "", "", "", fmt.Errorf("se requiere una terminal local interactiva; no se aceptan contraseñas por argumento o pipe")
	}
	reader := bufio.NewReader(os.Stdin)
	fmt.Print("Usuario: ")
	username, err := reader.ReadString('\n')
	if err != nil {
		return "", "", "", err
	}
	displayName := ""
	if includeName {
		fmt.Print("Nombre visible: ")
		displayName, err = reader.ReadString('\n')
		if err != nil {
			return "", "", "", err
		}
	}
	fmt.Print("Nueva contraseña: ")
	password, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Println()
	if err != nil {
		return "", "", "", err
	}
	fmt.Print("Repite la contraseña: ")
	confirmation, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Println()
	if err != nil {
		return "", "", "", err
	}
	defer clear(password)
	defer clear(confirmation)
	if string(password) != string(confirmation) {
		return "", "", "", fmt.Errorf("las contraseñas no coinciden")
	}
	return strings.TrimSpace(username), strings.TrimSpace(displayName), string(password), nil
}
