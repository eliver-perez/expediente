# AIDEX — Desarrollo, distribución y operación

**AIDEX 1.0** es la primera edición comercial (versión interna 1.0.0). Distribución para Windows x64, Ubuntu 24.04 amd64/arm64 y macOS Apple Silicon. [Instalación vigente](docs/PRODUCCION.md), [transición y verificación](docs/TRANSICION-PRODUCCION.md). Los apartados de desarrollo usan configuración propia; no son instrucciones del paquete instalado. No se requiere Apache/XAMPP.

## Ejecutar en macOS / Visual Studio Code

Se necesitan Go (descarga automática del toolchain fijado 1.27.1) y Node 22.12+.
Desde la terminal de esta carpeta:

```sh
make deps
make build-dev
./build/aidex-server-dev init
./build/aidex-server-dev bootstrap
./build/aidex-server-dev serve
```

Para actualizar H2–H5, detener su proceso y ejecutar `make build-dev` y `serve`.
No repetir `init`/`bootstrap`; los datos se conservan. El sufijo `-dev` identifica
el bypass de desarrollo sin JWS; H6 aplica la licencia después de activarla. No distribuir ese build.
[Configuración de extracción y herramientas](docs/H3.md).

Visitar **http://127.0.0.1:8090**. Ctrl+C detiene el servicio. `bootstrap` exige una
terminal local y pide usuario, nombre y contraseña de 6–128 caracteres sin
mostrarla. No hay credenciales predeterminadas ni contraseñas por argumentos/pipes.
`init` no sobrescribe configuración existente. El binario ya compilado no necesita
Node/npm ni conexión a Internet para operar. H3 requiere las herramientas PDF/OCR
e idiomas instalados en el equipo servidor.

En macOS: `~/Library/Application Support/aidex/config.json`; la DB vive
en su subcarpeta `state/`. Linux usa `os.UserConfigDir()` (normalmente `~/.config/`)
y Windows el directorio de configuración del usuario. Son rutas de desarrollo,
distintas de las rutas del servicio instalado indicadas en la guía vigente. Todos los comandos admiten:

```sh
./build/aidex-server-dev init --config /ruta/local/privada/config.json
./build/aidex-server-dev bootstrap --config /ruta/local/privada/config.json
./build/aidex-server-dev serve --config /ruta/local/privada/config.json
```

Elegir ruta fuera de `htdocs`, `wwwroot` y cualquier raíz pública del cliente.
No usar enlaces simbólicos en estado; para pruebas desechables macOS usar
`/private/tmp`. Se verifica filesystem local, permisos privados y lock exclusivo.
El repositorio fuente tampoco debe exponerse como raíz de un virtual host Apache.

En Windows sin Make: `go mod download`, `npm --prefix web ci`,
`npm --prefix web run build`, `go build -tags development -o build/aidex-server-dev.exe ./cmd/gestor-documental`;
después ejecutar `init`, `bootstrap`, `serve` con ese `.exe` de desarrollo.

## Pruebas

```sh
make check
scripts/test_postgresql.sh npm --prefix web run test:e2e
```

El primer comando incluye compilación/tipado React, formato Go, vet, pruebas con
race detector sobre un clúster temporal PostgreSQL 18 real.
El segundo requiere Chrome y puerto loopback 8099 disponible: utiliza cuentas
ficticias, DB temporal y dos contextos independientes de navegador. No toca el
estado de trabajo. Si falta Chrome, instalarlo desde `web/` con
`npx playwright install chrome`. Alcance y evidencia en [H4](docs/H4.md).

Dependencias fijadas en `go.mod`/`go.sum` y `web/package-lock.json`. Node usado
localmente: 22.15.0. Para desarrollo se usan los binarios PostgreSQL 18 locales
(o `AIDEX_POSTGRES_BIN`); `scripts/test_postgresql.sh` crea un clúster descartable.
La prueba de aprovisionamiento verifica además el clúster privado con SCRAM,
credenciales protegidas y rol técnico sin privilegios administrativos. El paquete
comercial incluirá el motor: este requisito de desarrollo no se traslada al usuario.
Las herramientas PDF/OCR de H3 están instaladas localmente.
Su configuración y presupuestos se describen en [H3](docs/H3.md).

## Recuperación administrativa y migraciones

Con servicio detenido, `./build/aidex-server recover-admin` solicita un
administrador existente y nueva contraseña, rehabilita esa cuenta, invalida sus
sesiones y deja auditoría. No crea una cuenta oculta. Usar el mismo `--config` de
la instalación. El lock impide recuperación/bootstrap/migración con servicio activo.

`migrate` verifica/aplica migraciones embebidas. `rollback-empty` revierte H4, H3 y H2
en una sola transacción únicamente si no hay bibliotecas, usuarios, sesiones,
intentos, contadores ni auditoría. Si ya existen datos se niega sin alterar el
esquema. No hay reversión destructiva automática.

## Acceso local, LAN y HTTPS

En **Ajustes → Acceso y red**, elige la modalidad y el puerto.

| Modalidad | Acceso y confianza |
|---|---|
| Acceso local | HTTP en la dirección de loopback IPv4 del servidor. |
| Red local (LAN) | HTTP explícito en las interfaces IPv4. Las credenciales, cookies y documentos circulan sin cifrar. |
| Red local segura (HTTPS) | AIDEX genera y renueva el certificado del servidor con una CA privada de la instalación. Funciona sin Internet. |
| HTTPS personalizado | El administrador del servidor proporciona el certificado y la clave, o termina TLS en un proxy autorizado. |

Para la red local segura, elige la modalidad y pulsa **Preparar autoridad certificadora**. Antes de guardar el cambio de red, descarga **AIDEX-CA.crt**, compara su huella SHA-256 con el valor `managed_ca_sha256` de la configuración privada consultada en el servidor y distribuye el certificado público a los clientes autorizados. La huella se calcula sobre el certificado DER. La acción **Instalar o retirar la confianza** contiene las instrucciones offline de Windows, macOS y Ubuntu. Incluye el navegador del servidor si se utiliza para abrir AIDEX. Después de guardar, abre una de las direcciones HTTPS mostradas e inicia sesión en el nuevo origen.

El servicio autoriza las IPv4 descubiertas en sus interfaces, `127.0.0.1`, `localhost` y el nombre DNS válido del equipo. Para añadir alias, define `managed_dns_names` en la configuración privada con el servicio detenido y reinícialo. El administrador debe controlar la resolución de esos nombres. La selección de puertos y el alcance del firewall se mantienen. En Windows usa **Configurar servidor AIDEX** para cambiar el puerto de LAN y su regla.

### Certificados del cliente o proxy

Para ofrecer un perfil seleccionable en la web, añade el objeto `custom_https` a la configuración privada con el servicio detenido y reinicia AIDEX. Este ejemplo corresponde a TLS directo.

```json
"custom_https": {
  "listen_address": "0.0.0.0:8443",
  "public_url": "https://archivo.interno:8443",
  "tls_certificate": "/ruta/privada/servidor-y-cadena.pem",
  "tls_private_key": "/ruta/privada/servidor.key",
  "trusted_proxies": []
}
```

Usa rutas absolutas propias del servidor y concede lectura de la clave solo al servicio y a sus administradores. El certificado debe incluir el nombre o IP de la URL pública en el SAN. En un perfil de proxy, usa la escucha de backend, por ejemplo `127.0.0.1:8090`, la URL HTTPS del proxy, rutas de certificado y clave vacías y los CIDR de los proxies autorizados. El proxy debe conservar Host, sobrescribir `X-Forwarded-Proto` con `https` y añadir la IP observada a `X-Forwarded-For`. Para aplicar ese perfil, AIDEX verifica la cadena TLS del proxy con la confianza del servidor y comprueba un intercambio por `/health/live` hasta el puerto candidato. Las configuraciones personalizadas existentes con campos TLS/proxy en el nivel superior siguen funcionando.

### Recuperación de red e identidad

Con el servicio detenido, el administrador local puede recuperar el acceso explícitamente mediante `aidex-server configure-network --config RUTA --mode local`. En macOS y Ubuntu ejecuta los comandos de mantenimiento como la cuenta del servicio desde una sesión administrativa. En Windows utiliza una consola elevada. Reinicia AIDEX y revisa la configuración desde el servidor. El cambio conserva la CA. Una configuración HTTPS que falla al iniciar requiere intervención local.

La identidad reside en `network-tls` dentro de `state_directory`. Para conservarla durante una reinstalación, preserva el estado privado, la configuración y sus permisos. Si existe una copia administrativa protegida de esa instalación, restaura el directorio y la huella correspondiente con AIDEX detenido. Ante pérdida irrecuperable, compromiso o caducidad, selecciona primero el acceso local, detén el servicio, aparta el directorio TLS anterior para su custodia y retira exclusivamente `managed_ca_sha256` del archivo privado. Inicia AIDEX en acceso local y prepara la nueva raíz. Comprueba la nueva huella por un canal independiente, sustituye la confianza en los clientes y habilita de nuevo HTTPS. Ante compromiso, retira la raíz anterior de inmediato.

### LibreOffice y vistas previas

Las opciones web controlan la caché y la generación. El administrador del servidor selecciona LibreOffice con el servicio detenido. En los Centros de Control de Windows y macOS utiliza **Conversor**. También puedes usar `aidex-server configure-converter --config RUTA --program auto`, o pasar la ruta completa de una instalación protegida. Reinicia el servicio para cargar el cambio.

En Ubuntu se reconocen los lanzadores reales en `/usr/lib/libreoffice/program`, `/usr/lib64/libreoffice/program` y las instalaciones del proveedor en `/opt/libreoffice*/program`. En macOS se admiten LibreOffice y LibreOfficeDev instalados en Aplicaciones con propietario root. En Windows se comprueban `LibreOffice/program/soffice.com` y `soffice.exe` en las carpetas Program Files del sistema. Revisa los permisos de la instalación si un paquete legítimo no se detecta. Las selecciones históricas guardadas en PostgreSQL se ignoran. Los respaldos portables conservan los ajustes de caché y la instalación de destino conserva su propio conversor.

Para recarga React durante desarrollo: ejecutar Go en puerto predeterminado y
`npm --prefix web run dev`; abrir `http://127.0.0.1:5173`. Su proxy solo adapta el
Origin de ese origen local explícito. La distribución integra assets compilados.

## Configuración prevista

Configuración del servicio: interface/puerto, URL pública, TLS/proxy confiable,
estado local, temporal local, ejecutables PDF/OCR y presupuestos. Sin claves
privadas embebidas en config general. Configuración por biblioteca y sus revisiones
vive en DB: raíces linked/managed, nomenclatura, campos, políticas y vigilancia.

Validar espacio y permisos al configurar y antes de operaciones grandes. El clúster
PostgreSQL privado requiere un sistema de archivos local verificado. Documentos finales pueden usar discos/NAS
verificados. Cambiar estado/temporal requiere mantenimiento y plan explícito;
cambiar destino futuro de biblioteca no mueve sus archivos históricos.

## Paquetes con PostgreSQL

Los instaladores de Windows y macOS ARM64 en `feature/postgresql` incluyen
PostgreSQL privado y pueden actualizar instalaciones de AIDEX que ya usan
ese motor. Consulta la [compilación y el empaquetado](docs/POSTGRESQL.md).

Primera edición comercial: AIDEX 1.0; versión técnica 1.0.0. Windows amd64, Ubuntu 24.04 amd64/arm64 y macOS Apple Silicon arm64; Intel queda excluido. Cuatro paquetes en dist/aidex-1.0.0. Instalación nueva: servicio Windows AIDEX, Ubuntu aidex.service y macOS app.aidex; backend aidex-server (en Windows .exe), launcher AIDEX.exe.

Los comandos, rutas, cuentas, permisos, actualización y desinstalación actuales están en [Instalación](docs/PRODUCCION.md). Las actualizaciones de AIDEX preservan su cuenta, rutas e identidad. No se importan perfiles de otros productos; retira manualmente cualquier instalación anterior que ocupe el puerto, conservando sus datos.

Construir no certifica el instalador nativo. Validación y pendientes reales: [transición](docs/TRANSICION-PRODUCCION.md). No se incluye Mac Intel, no se publica una actualización automática firmada ni se promete respaldo/restauración integral. Los documentos de hitos anteriores quedan como evidencia histórica, no como instrucciones vigentes.
