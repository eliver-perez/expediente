# Auditoría de seguridad e integridad de AIDEX 1.0.0

**Dictamen al 30 de noviembre de 2026. Recomiendo aplazar la distribución comercial de esta revisión.** Una restauración puede habilitar de nuevo las credenciales de un administrador deshabilitado. Un respaldo que la interfaz declara completo puede superar el límite de lectura del propio restaurador. En una carpeta administrada compartida, la recuperación de una materialización puede eliminar un archivo que otro proceso colocó allí. Estos tres defectos afectan respectivamente al control de acceso, la recuperación ante desastre y la regla de conservación de originales.

**Resultado.** 26 hallazgos, de los cuales 13 tienen gravedad alta, 12 media y uno baja. Ninguno se calificó como crítico. Pasaron las nueve pruebas dirigidas. Los fallos de autorización y de integridad detectados en las rutas alternativas explican por qué esas pruebas, por sí solas, no bastan para liberar el producto.

**Base auditada.** Rama `feature/postgresql`, commit `eb10b2c9d28b1468eb0442c4dccebdc7f01aa802`, 703 archivos bajo control de versiones. Se obtuvo la rama de GitHub al inicio y se volvió a consultar el 30 de noviembre. El commit local, el remoto y la referencia descargada coincidieron. PostgreSQL es el único motor de ejecución identificado.

## Decisión para la distribución

| Ámbito | Condición para autorizar |
|---|---|
| Todas las instalaciones | Cerrar AID-01 a AID-08. Cubren conservación de originales, identidad en restauración, recuperabilidad y fidelidad del respaldo, privacidad de búsquedas, elección de ejecutables, dependencias Go y continuidad al vencer la licencia. |
| Instalaciones con acceso LAN | Cerrar AID-09. El modo LAN integrado ofrece HTTP incluso para el inicio de sesión. |
| Ubuntu | Cerrar AID-10 antes de distribuir una instalación o actualización que ejecute el script privilegiado. |
| Windows | Cerrar AID-11 y verificar permisos y puntos de reanálisis en NTFS con el paquete de entrega. |
| Instalaciones con restauración entre bibliotecas y eliminación diferida | Cerrar AID-12 y AID-13. El destino debe conservar la separación de raíces y respetar las revocaciones antes de ejecutar trabajos. |
| Paquetes entregados a clientes | Presentar evidencia de procedencia, firma o canal autenticado independiente y correspondencia con el commit corregido para cada plataforma. AID-22 documenta qué se pudo verificar. |

La gravedad valora el perjuicio institucional y las condiciones de acceso. **Confirmado en código** indica que se identificó la decisión concreta que produce el comportamiento. **Condicional** indica qué tendría que suceder para que se materializara el daño. Una advertencia de dependencia se atribuye a AIDEX según la versión, el componente distribuido y los símbolos presentes. La presencia de un símbolo por sí sola no demuestra que un cliente pueda causar el efecto descrito en el aviso.

## Alcance, método y controles observados

Se siguieron las operaciones desde el registro HTTP y el cliente React hasta la autorización, SQL, los trabajos diferidos y los efectos físicos. El anexo cubre **180 combinaciones explícitas de método y ruta**. Se examinaron por separado los accesos por identificador, las colecciones que reúnen varias bibliotecas y las operaciones que se confirman en una petición y se ejecutan después. Se contrastaron las reglas con el contrato de licencia, la matriz de permisos, la migración PostgreSQL y las pruebas del repositorio.

| Componente | Controles observados y alcance |
|---|---|
| Autenticación y sesiones | Argon2id con sal aleatoria, 64 MiB y tres iteraciones por defecto, límite de concurrencia y cotas al interpretar hashes almacenados. Se reserva el intento antes del cálculo. Se cargan el estado de la cuenta, la sesión y sus permisos. El cambio de contraseña invalida sesiones. Hay vencimiento absoluto y por inactividad. Revisados `internal/identity/password.go:24–95`, `login.go:19–100,124–188`, `service.go:122–229,247–270` y `password_change.go:11–83`. |
| HTTP y frontend | Las mutaciones protegidas comprueban sesión y token CSRF. El límite HTTP comprueba Host, Origin, procedencia entre sitios y proxies configurados. Hay cookie HttpOnly, restricciones SameSite, CSP, control de marcos, nosniff y respuestas sin caché. El frontend consume JSON y React escapa texto en el renderizado normal. Se examinaron la vista previa, descarga, informes y datos insertados en el DOM. No se confirmó XSS ni inyección SQL en los recorridos revisados. Ver `internal/httpapi/server.go:147–249`, `identity_handlers.go:18–46`, `lists.go:55–110` y `web/src/Lifecycle.tsx`. |
| Objetos, expedientes y permisos | El servicio resuelve la biblioteca del documento, lote, expediente, revisión o trabajo y comprueba el principal actual. Ver y descargar tienen permisos distintos. La lectura de cargas privadas restringe propietario y revisión. Al clasificar y aprobar se comprueban estados, revisión, asociaciones y, cuando aplica, separación entre autor y aprobador. Un permiso global de administración por sí solo no concede lectura ordinaria del PDF. Ver `internal/libraries/service.go:51–95`, `documents.go:21–139`, `cases.go:35–54,263`, `uploads.go:77–95`, `classification.go:42–97` y `workflow.go:261–293`. Las excepciones de agregación y auditoría se detallan abajo. |
| Rutas, cargas y originales | Las rutas relativas, aperturas ancladas y comprobaciones de identidad reducen sustituciones por enlace o cambio de volumen. Las cargas se reciben en almacenamiento privado. La publicación definitiva verifica tamaño e identidad, y evita reemplazar un destino existente. Los ayudantes locales de selección y autorización emplean tickets breves asociados a sesión, usuario y conexión local. Ver `internal/libraries/filesystem.go:178–227`, `materialization.go:247–325`, `internal/httpapi/folder_authorization.go:87–145,247–289` y `folder_selection.go:40–86`. |
| PDF, OCR y vistas previas | Los comandos reciben argumentos por separado. Existen límites de páginas, tiempo, tamaño de entrada y concurrencia. LibreOffice trabaja sobre copia privada y perfil temporal con macros y contenido activo deshabilitados. Se examinaron validación, cancelación, salida y publicación. AID-06 y AID-14 delimitan fallos en controles distintos. Ver `internal/extraction/pdf.go:40–126,151–265` e `internal/previews/converter.go:75–148`. |
| PostgreSQL y concurrencia | El clúster privado usa loopback y autenticación SCRAM. El rol ordinario es propietario de la base, sin privilegios de superusuario ni creación de roles o bases. Los pools de lectura usan restricciones de sesión. La contraseña de aprovisionamiento y la identidad de la instalación requieren el directorio privado. La escritura reintenta ciertos errores de concurrencia y existe una variante sin repetición. Las importaciones validan tablas y columnas contra el esquema, usan parámetros, transacción y claves foráneas diferidas. El grafo de producción usa pgx. Las comprobaciones de restos históricos de SQLite en instalación rechazan una migración insegura. Ver `internal/storage/postgres_service.go:54–231`, `postgres_driver.go:112–145`, `database.go:115–148,240`, `internal/backups/import.go:101–180,182–230`. |
| Formato del respaldo | El lector rechaza nombres no seguros, entradas fuera del inventario, duplicados, tipos no regulares y discrepancias de tamaño o hash. La opción con contraseña emplea Argon2id y XChaCha20-Poly1305 por bloques. La opción sin contraseña guarda contenido legible, incluidos datos de usuarios y OCR necesarios para restaurar. Los hashes internos comprueban coherencia del paquete. Las operaciones deben mantenerlo bajo la custodia del administrador autorizado. Ver `internal/backups/archive.go:55–84,86–167,203–268,287–399` e `internal/backups/inspect.go:74–155`. |
| Cliente de licencias | JWS con Ed25519, selección de clave de confianza, comprobación de tipo, producto, instalación, clave pública y huella. Verificación de revisión máxima, digest y desactivación. Las suscripciones tienen límite exclusivo y 15 días de gracia. La perpetua válida admite uso desconectado. Una revocación remota se conoce al recibir evidencia autenticada. El cliente exige TLS al proveedor y rechaza redirecciones. Los respaldos portables excluyen la identidad y tablas de licencia. El estado y el reloj locales constituyen una frontera de confianza frente a administradores del host. Ver `internal/licensing/contract.go:154–269`, `installation.go:30–110`, `client.go:55–108,150–250`, `artifacts.go:119–205`, `network.go:25–45` y `internal/backups/tables.go:3–16`. |
| Instalación, actualización y desinstalación | Se revisaron el flujo de compilación y los scripts de servicio, preparación, actualización y limpieza. Ubuntu usa cuenta de sistema sin login y restricciones de systemd. Windows configura cuenta virtual de servicio y ACL diferenciadas para programa, conexión y datos. Se revisaron el ayudante y la limpieza de macOS. Las rutas de borrado interno tienen validaciones de pertenencia, archivos reconocidos y clúster detenido. La actualización entre versiones con manifiesto firmado sigue figurando como pendiente en `docs/H7.md:138–139,190`. `AllowsRelease` tiene pruebas, sin llamada de instalación en este árbol. La habilitación para distribuir futuras actualizaciones necesita verificación propia. |

### Conservación por modalidad

| Modalidad | Operaciones y resultado |
|---|---|
| Vinculada | En los recorridos examinados, archivar, retirar una raíz o quitar del índice modifica registros, trabajos y referencias. La prueba dirigida comprobó que el archivo original y el historial permanecen. La restauración vinculada comprueba el archivo en su ubicación mediante identidad y contenido. AID-12 afecta a quién puede indexar una carpeta tras reasignarla. |
| Administrada | La prueba de ciclo de vida conservó el original definitivo y sus dependencias. Las cargas pendientes tienen un régimen distinto de retención privada. Hay una excepción en la limpieza de parciales dentro de la carpeta documental y otra en la consistencia de las versiones restauradas. Ver AID-01, AID-04 y AID-19. |
| Híbrida | Se comprobó que un recorrido de la parte vinculada conserva cargas privadas clasificadas. El lado administrado comparte el código de publicación y limpieza afectado por AID-01. La duplicidad de raíces en restauración también importa cuando se combinan ambos orígenes. |

## Hallazgos de gravedad alta

### AID-01 · La recuperación de una materialización puede borrar un archivo ajeno

**Alta · Riesgo de pérdida física · Omisión confirmada en código, pérdida condicional.** En `internal/libraries/materialization.go:225–228,422–431,640–677`, `beginApproval` asigna un nombre de parcial en el destino. Al reanudar, `Materialize` borra por nombre si no coinciden los bytes. En la limpieza final, `cleanupMaterialization` comprueba la identidad del archivo definitivo y elimina otra entrada, la del parcial, sin comprobar que todavía pertenezca a la operación.

**Condición e impacto.** Un proceso con escritura en el destino administrado o híbrido reemplaza el parcial durante una interrupción o antes de la limpieza. La aleatoriedad del nombre reduce colisiones accidentales. Si el archivo reemplazante es un original institucional, la operación puede eliminar su entrada. No se observó pérdida sobre archivos de usuarios.

**Corrección y prueba de cierre.** Mantener el parcial en un área privada exclusiva, dentro del volumen si se requiere publicación atómica. Conservar un diario de identidad y detener la limpieza ante una identidad ambigua. En cada sistema, sustituir un parcial sintético entre puntos de recuperación controlados y verificar que el archivo ajeno, su hash y la entrada definitiva sobreviven.

### AID-02 · Restaurar puede rehabilitar credenciales administrativas deshabilitadas

**Alta · Vulnerabilidad de autorización · Confirmada en código.** En `internal/backups/import.go:111–115,149–166`, `importLogical` busca el rol de instalación del solicitante en el destino. Lee su hash y lo copia a una cuenta de recuperación nueva, habilitada y administradora. La consulta omite el estado de la cuenta. `UpdateUser` conserva el rol al deshabilitarla en `internal/identity/users.go:96–109`. `ApplyPending` comprueba la licencia en `internal/backups/restore.go:187–207`.

**Condición e impacto.** Un administrador confirma la restauración y se le deshabilita antes de aplicarla. Si conserva el rol, sus antiguas credenciales pueden volver a autenticar una cuenta con control de la instalación, pese a la decisión que motivó su baja.

**Corrección y prueba de cierre.** Revalidar en el destino cuenta activa y permiso efectivo al iniciar el trabajo y dentro de la transacción antes de reemplazar las identidades. Vincular la recuperación a un administrador actualmente autorizado. Probar baja, retirada del rol y caso de control con administrador activo. Comprobar que una denegación ocurre antes de publicar archivos o sustituir tablas.

### AID-03 · Un respaldo marcado como completo puede ser imposible de restaurar

**Alta · Error de recuperabilidad · Confirmado por límites incompatibles.** `generate` añade el manifiesto, sella el archivo y persiste el estado completo en `internal/backups/service.go:336–390`. `encodeManifest` serializa sin límite en `internal/backups/archive.go:402–405`. El lector `inspectZip` rechaza cualquier manifiesto mayor de 4 MiB en ese mismo archivo, líneas 353–360. Cada archivo incorpora al menos nombre, tamaño y SHA-256. Con nombres de tipo `files/` más UUID, 31 000 entradas de un byte ya exceden el límite aun sin contar tablas ni raíces.

**Condición e impacto.** Un acervo legítimo con suficiente número de documentos consigue un respaldo descargable que AIDEX rechaza en el primer paso de recuperación. Archivos individuales pequeños no evitan el problema.

**Corrección y prueba de cierre.** Usar una definición compartida de formato y límites. Verificar que el paquete final se puede abrir con el lector de producción antes de ofrecerlo como completo. Probar respaldos a ambos lados del límite, verificar el estado mostrado y restaurar el inventario completo. Prever una vía de recuperación para paquetes anteriores sobredimensionados.

### AID-04 · La restauración completa puede marcar como verificada una versión distinta

**Alta · Error de integridad documental · Confirmado en código.** `collectIndex` obtiene el hash y tamaño esperados de la versión corriente en `internal/backups/restore.go:254–274`. `prepareFiles` coteja los bytes físicos con la entrada del manifiesto en las líneas 470–510. `prepareReferences` da por confirmada una copia administrada que recibió ruta nueva (líneas 425–430). `normalizeRow` y `postImport` registran el archivo como verificado en `internal/backups/import.go:307–315,410–420`. Falta la comparación entre el inventario físico y la versión lógica.

**Condición e impacto.** Un paquete internamente legible puede tener entradas cuyos hashes coinciden con su manifiesto y difieren de la versión de la base. Las claves foráneas y la validación ZIP pueden pasar. El expediente puede quedar asociado a bytes distintos con sello de integridad. La exportación ordinaria sí comprueba el contenido de origen.

**Corrección y prueba de cierre.** Cruzar identificador, versión, hash y tamaño antes de escribir archivos y antes de marcar la importación como verificada. Aplicarlo también a cargas privadas recuperadas. Probar correspondencia y discrepancia con datos sintéticos. La discrepancia debe dejar intacto el destino.

### AID-05 · La bitácora global entrega consultas exactas con un permiso más amplio

**Alta · Confidencialidad · Exposición confirmada, política documental contradictoria.** `SearchEvents` exige `audit.search_details` y `audit.read_library` en cada biblioteca consultada en `internal/libraries/search_audit.go:26–37`. El listado y el detalle globales usan `auditTable` y entregan texto exacto, filtros, nombres y, si se filtró por raíz, ruta canónica. Basta `audit.read_global`. Ver `internal/httpapi/audit_view.go:10–24,61–68`, `lists.go:223–246` y `db/migrations/0001_postgresql.up.sql:1389`. La prueba `internal/httpapi/audit_roles_test.go:126–154` espera visibilidad global. La guía de producción contempla búsquedas en la bitácora global en `docs/PRODUCCION.md:35`. En cambio, la matriz de permisos exige alcance sobre todas las bibliotecas en `docs/PERMISSIONS.md:35–38`, y `SECURITY.md:124–126` reserva la consulta exacta a su permiso específico.

**Condición e impacto.** El titular de un rol global de auditoría puede conocer qué persona, expediente o asunto se buscó en bibliotecas sin asignación local. Incluso el listado especializado devuelve una ruta canónica sin comprobar por separado `storage.view_paths`.

**Corrección y prueba de cierre.** Determinar la política institucional y aplicarla en una proyección común al listado y al detalle. Reservar consulta y filtros al alcance aprobado y ocultar rutas sin permiso específico. Verificar auditor global sin membresía, auditor de una sola biblioteca, auditor de todas las consultadas y permisos de rutas independientes.

### AID-06 · Un permiso web permite elegir el ejecutable del conversor

**Alta · Vulnerabilidad en el límite aplicación–sistema operativo · Selección confirmada, impacto condicionado al ejecutable disponible.** `ConfigurePreviews` comprueba que la ruta sea absoluta y persiste el valor con `system.configure` en `internal/libraries/preview_settings.go:34–41`. `Program` lo devuelve directamente y el conversor lo inicia como cuenta del servicio en `internal/previews/converter.go:28–33,68–71,132–140`. El trabajador transmite esa ruta en `internal/libraries/preview_worker.go:239–243`. La configuración viaja en las copias por `internal/backups/tables.go:14`.

**Condición e impacto.** Requiere modificar la configuración global o importar sus valores, disponer de un ejecutable accesible en el host y generar una vista compatible. Los argumentos se construyen en el servidor. La elección del programa traspasa las facultades ordinarias de administración web y puede dar acceso a los recursos de la cuenta del servicio.

**Corrección y prueba de cierre.** Reservar la selección de ejecutables al administrador del host, comprobar procedencia y propietario, y excluir esa ruta de la restauración portable. Probar una instalación autorizada, una ruta fuera del directorio autorizado y la transferencia de ajustes entre dos hosts. En las dos últimas pruebas se debe conservar la selección local segura.

### AID-07 · Los binarios incluyen una versión de Go con avisos de seguridad pendientes

**Alta · Dependencia vulnerable · Confirmada por versión y análisis de símbolos.** `go.mod:3` declara Go 1.27.1 y el flujo de instaladores selecciona Go desde ese archivo en `.github/workflows/h7-installers.yml:27–32`. Los servidores de los dos DEB existentes de este commit fueron compilados con 1.27.1. Los informes incluyen la biblioteca HTTP, validación X.509 y, en Windows, operaciones con raíces del sistema de archivos. AIDEX usa HTTP y manejadores de raíz en producción. El anexo de herramientas distingue análisis de fuente y de binario.

**Condición e impacto.** El efecto depende de la plataforma y de los prerrequisitos de cada aviso. Entre ellos figuran condiciones de carrera en el servidor HTTP y el tratamiento de puntos de reanálisis en Windows. No se demostró un incidente en AIDEX. [Aviso Go sobre HTTP](https://pkg.go.dev/vuln/GO-2026-6859) · [Aviso Go sobre Windows](https://pkg.go.dev/vuln/GO-2026-6604)

**Corrección y prueba de cierre.** Seleccionar un parche soportado que cubra los avisos aplicables, como mínimo 1.27.4 para GO-2026-6859 en la rama 1.27. Verificar la versión dentro de cada ejecutable de entrega, repetir el análisis y validar en NTFS las operaciones de raíces con el runtime corregido.

### AID-08 · La decisión de licencia HTTP bloquea operaciones de consulta y recuperación

**Alta · Error de continuidad y de contrato · Confirmado en código.** En `internal/httpapi/server.go:170–186`, `protected` clasifica las rutas por verbo. Trata la búsqueda por POST como escritura, aunque `Search` comprueba lectura en `internal/libraries/search.go:235–245`. La creación de respaldo tiene una excepción, pero queda clasificada como lectura documental. `internal/licensing/policy.go:20–43` distingue exportación y administración de seguridad. `LICENSE_CONTRACT.md:8–11` garantiza consulta tras vencimiento y exportación administrativa segura ante falta de activación o firma inválida.

**Condición e impacto.** En solo lectura falla la búsqueda por POST. Con licencia inválida o sin activar se bloquea la exportación web. Operaciones como revocar sesiones o cambiar la contraseña también pasan por el control de escritura documental. El acceso a recuperación y la capacidad de responder a una cuenta comprometida dependen indebidamente del estado comercial.

**Corrección y prueba de cierre.** Asignar la operación semántica a cada ruta. Mantener CSRF y permisos independientes, con una decisión específica para restauración. Probar la matriz de búsqueda, descarga, exportación, revocación de sesiones, modificación y restauración con licencia activa, vencida, revocada, inválida y desactivada desde HTTP.

### AID-09 · El modo LAN integrado transmite credenciales y documentos por HTTP

**Alta · Vulnerabilidad de transporte · Confirmada en configuración y servidor.** `ApplyPort` escucha en todas las interfaces IPv4 al seleccionar LAN y mantiene HTTP en `internal/network/service.go:159–172`. `Config.Validate` exige que ese modo carezca de certificado y proxy en `internal/config/config.go:146–174`. `serve` usa HTTP simple y el inicio de sesión ajusta la cookie a la seguridad del despliegue. Ver `internal/network/service.go:59–71` e `internal/httpapi/identity_handlers.go:19–28`.

**Condición e impacto.** Requiere que un administrador habilite LAN y que un tercero tenga visibilidad del tráfico en el trayecto. Contraseñas, cookies y contenido documental pueden quedar expuestos. El modo local predeterminado está limitado a loopback y existe un modo HTTPS personalizado.

**Corrección y prueba de cierre.** Exigir HTTPS directo o un proxy expresamente confiable para toda escucha institucional en red. Verificar desde otra máquina que el producto rechaza autenticación y contenido sobre HTTP y que la cookie de la sesión lleva Secure en el despliegue admitido.

### AID-10 · El instalador Ubuntu escribe como root un marcador bajo control del servicio

**Alta · Vulnerabilidad local de sistema de archivos · Escritura privilegiada confirmada, afectación de terceros condicional.** `packaging/ubuntu/postinst:6–21` entrega la carpeta de datos a la cuenta del servicio y después escribe, cambia propietario y cambia permisos del marcador por nombre como root. `aidex_select_profile` comprueba componentes de varias rutas en `packaging/ubuntu/profile.sh:4–18`, sin incluir el marcador. `packaging/ubuntu/preinst:5–13` contrasta su contenido con la versión en una fase anterior.

**Condición e impacto.** Una instalación o actualización con un marcador cuya entrada pueda ser sustituida por quien controla el directorio del servicio. La lectura previa de la versión restringe el escenario y no vincula la identidad a las operaciones posteriores. La escritura privilegiada puede truncar o cambiar los permisos de un archivo ajeno. No se ejecutaron scripts como root.

**Corrección y prueba de cierre.** Ubicar el marcador en un directorio administrado por root o escribir como la cuenta sin privilegios, con descriptor abierto sin seguir enlaces y comprobación de archivo regular. En una VM, verificar instalación, reinstalación y rechazo de un marcador simulado que cambió de identidad. El archivo testigo debe conservar contenido, propietario y permisos.

### AID-11 · Windows fija PostgreSQL 18.6, anterior a las correcciones de seguridad

**Alta · Dependencia vulnerable · Confirmada en la receta de Windows.** `packaging/windows/postgresql.lock.json:2–6` fija versión, origen y digest. `scripts/build_installers.py:375–389` valida ese material. La receta de fuente para otras plataformas ya fija 18.7 en `scripts/postgresql_source.py:6–18`. PostgreSQL identifica varias correcciones para 18.7, incluida CVE-2026-116322 en el servidor antes de la autenticación. [Avisos del proyecto para PostgreSQL 18](https://www.postgresql.org/support/security/18/)

**Condición e impacto.** Un equipo que instale la receta Windows recibe el motor afectado. La escucha privada limita la exposición a procesos con acceso al equipo. Otros avisos requieren privilegios SQL o extensiones distintas. AIDEX podría perder disponibilidad aun con el puerto fuera de la LAN.

**Corrección y prueba de cierre.** Actualizar el paquete Windows dentro de PostgreSQL 18, verificar procedencia y digest, y comprobar la versión efectiva del servidor tras instalación limpia y actualización con datos. Verificar escucha, autenticación, permisos y apertura de una biblioteca existente.

### AID-12 · Las raíces reasignadas al restaurar pueden solaparse entre bibliotecas

**Alta · Error de aislamiento · Validación ausente confirmada, cruce documental potencial.** En el alta ordinaria, `Service.inspect` rechaza raíces iguales o anidadas pertenecientes a bibliotecas distintas en `internal/libraries/roots.go:106–150`. `ScheduleRestoreWithMappings` y `prepareReferences` revisan cada asignación y el área privada, sin aplicar ese control al conjunto final en `internal/backups/restore.go:106–124,398–423`. El índice de `db/migrations/0001_postgresql.up.sql:1139–1141` impone unicidad por clave de ruta, insuficiente para una relación padre–hija.

**Condición e impacto.** Una restauración válida reasigna raíces vinculadas de dos bibliotecas al mismo árbol en niveles diferentes. Un recorrido posterior puede observar nombres o encontrar documentos en el ámbito equivocado. La unicidad de identidad física y los permisos de lectura pueden limitar el efecto. La divulgación posterior depende del árbol real y del orden de indexación.

**Corrección y prueba de cierre.** Construir el mapa canónico completo y comprobar relaciones e identidades dentro de cada volumen antes de confirmar la restauración. Probar raíces disjuntas, anidadas entre bibliotecas y alias del mismo directorio. Verificar rechazo sin publicar archivos ni modificar asociaciones.

### AID-13 · La eliminación en segundo plano omite la autorización vigente del solicitante

**Alta · Autorización diferida · Omisión confirmada, ejecución posterior condicionada al estado del plan.** `ConfirmDeletion` valida y encola en `internal/libraries/deletion.go:356–407`. `processPendingDeletion` lee el identificador del actor, recalcula la huella del contenido y elimina registros en las líneas 418–479. La transacción de ejecución no comprueba cuenta habilitada, permisos ni licencia. Las comprobaciones por entidad sí existen en `deletionAccess`, líneas 108–134.

**Condición e impacto.** Una eliminación confirmada sigue pendiente cuando el actor pierde autorización o la licencia pasa a solo lectura. Si la huella del contenido permanece válida, el trabajador puede eliminar la biblioteca lógica o sus referencias. El impacto aquí afecta al índice, metadatos y disponibilidad del expediente. La eliminación física de originales sigue un flujo diferente.

**Corrección y prueba de cierre.** Revalidar identidad, autorización por entidad y licencia al reclamar el trabajo y dentro de la transacción decisiva. Pausar ante revocaciones. Probar las tres transiciones y el caso autorizado. Comprobar que índice, historial pertinente y originales se conservan cuando se cancela por falta de permiso.

## Hallazgos de gravedad media

### AID-14 · El límite de salida de los procesos externos puede omitirse en la copia normal de Go

**Media · Control de recursos · Confirmado por interfaces y biblioteca estándar.** `limitedOutput` incrusta `bytes.Buffer` y limita `Write`, tanto en `internal/extraction/pdf.go:74–85,104–110` como en `internal/network/firewall.go:27–34,53–65`. También hereda `ReadFrom`. La copia desde los pipes de `os/exec` puede despachar a este último método por `io.Copy`, que no pasa por el límite de `Write` (Go 1.27.1, `os/exec/exec.go`, `io/io.go` y `bytes/buffer.go`).

**Condición e impacto.** Un extractor o una sonda produce mucha salida antes del timeout. El servicio puede retener más memoria de la configurada y afectar otros trabajos. La supervisión temporal y el límite declarado en páginas siguen activos.

**Corrección y prueba de cierre.** Usar un campo de buffer privado e implementar explícitamente las interfaces admitidas. Probar con una fuente ordinaria que use copia por bloques y otra que active la transferencia optimizada. En ambas debe cumplirse la misma cota en stdout y stderr.

### AID-15 · Las pantallas administrativas prolongan sesiones sin actividad humana

**Media · Vulnerabilidad en el vencimiento por inactividad · Confirmada en el flujo cliente–servidor.** Los temporizadores de `web/src/Backups.tsx:21–31` y `web/src/License.tsx:34–40` consultan automáticamente cada cuatro y treinta segundos. Sus GET se registran con renovación de actividad en `internal/httpapi/backups.go:14–20` y `license_handlers.go:14–22`. `Authenticate` actualiza la hora al cumplirse el intervalo mínimo en `internal/identity/service.go:195–229`.

**Condición e impacto.** Una persona deja abierta una de estas pantallas con sesión privilegiada. El servidor sigue viendo actividad hasta el vencimiento absoluto, aunque el usuario se haya ausentado. La prueba de sondeo pasivo del servicio usa una ruta con renovación deshabilitada.

**Corrección y prueba de cierre.** Registrar los sondeos como pasivos y reservar la renovación a acciones que representen interacción. Abrir ambas pantallas con reloj controlado, dejarlas sin interacción y comprobar el cierre al vencimiento por inactividad.

### AID-16 · La descarga de respaldos puede continuar aunque falle su auditoría

**Media · Trazabilidad · Confirmada en código.** `backupCreate`, `backupDownload` y `restoreInspect` descartan errores de `RecordEvent` en `internal/httpapi/backups.go:66–70,96–102,143–147`. La generación hace lo mismo con su resultado en `internal/backups/service.go:228–234`. `Service.audit` construye un nuevo identificador de solicitud y una procedencia local fija en `internal/backups/restore.go:177–184`.

**Condición e impacto.** Cuando falla la escritura del evento, un operador todavía puede recibir el archivo completo. Incluso en condiciones normales, la IP y el identificador del evento no permiten correlacionar fiablemente una descarga LAN con la petición original.

**Corrección y prueba de cierre.** Propagar los metadatos reales y exigir un registro durable antes de empezar a entregar el contenido. Distinguir autorización, inicio y resultado de la transferencia. Inyectar un fallo de auditoría con un respaldo sintético y comprobar la respuesta, el evento y la correlación de solicitud.

### AID-17 · Una inspección interrumpida puede dejar copias temporales descifradas

**Media · Confidencialidad y recuperación · Confirmada por el orden de persistencia.** `Inspect` crea primero los archivos de entrada y de trabajo, y registra la operación al terminar en `internal/backups/inspect.go:15–68`. `New` limpia patrones específicos, sin reconciliar esas dos extensiones huérfanas, en `internal/backups/service.go:51–84`. En `apply`, un commit previo reconocido permite salir antes de la limpieza final en `internal/backups/restore.go:338–350,389–395`.

**Condición e impacto.** La interrupción tiene que ocurrir entre esas fases. Un paquete cifrado puede dejar una copia de trabajo legible en el área privada, con documentos, OCR o hashes de contraseñas. Su lectura requiere acceso a esa área. También se retiene espacio sin una operación visible que pueda descartarse.

**Corrección y prueba de cierre.** Registrar la intención antes de crear datos, reconciliar temporales con un diario al arrancar y aplicar la misma limpieza en la rama de commit reconocido. Probar cierre abrupto después de cada fase y verificar recuperación sin borrar archivos de origen ni inspecciones legítimas.

### AID-18 · El reintento de una restauración puede encontrar su propio archivo incompleto

**Media · Error de idempotencia · Confirmado en código.** `publishEntry` escribe directamente en el nombre definitivo con creación exclusiva. Si queda un archivo parcial, el siguiente intento detecta un hash distinto y devuelve colisión en `internal/backups/restore.go:514–572`. El reintento desde HTTP conserva el destino en `internal/httpapi/backups.go:181–193`.

**Condición e impacto.** Un corte durante la copia, falta de espacio o fallo de sincronización deja un parcial en la carpeta aislada de restauración. El reintento automático no puede completar ese archivo. El rechazo de sobreescritura protege un posible original y debe preservarse.

**Corrección y prueba de cierre.** Copiar a un temporal privado registrado, sincronizar y publicar sin reemplazar. Al reanudar, distinguir el parcial propio de un archivo ajeno. Probar corte durante copia, reintento y colisión con contenido de terceros. Verificar éxito del reintento legítimo y conservación del archivo ajeno.

### AID-19 · Algunos efectos de disco ocurren dentro de transacciones que pueden revertirse o repetirse

**Media · Error de consistencia · Confirmado en código.** `cleanExpiredUploads` elimina el archivo temporal antes de confirmar los cambios de estado y auditoría en `internal/libraries/managed_integrity.go:284–324`. `generatePreview` mueve la salida a caché antes de confirmar el registro en `internal/libraries/preview_worker.go:259–286`. `deletePreview` también elimina antes de confirmar en `internal/libraries/preview_settings.go:66–75`. `Database.Write` puede repetir el callback tras errores de concurrencia en `internal/storage/database.go:115–147`.

**Condición e impacto.** Hace falta un fallo SQL, de commit o un reinicio después del cambio de disco. La base puede seguir indicando una carga rechazada o cancelada como retenida cuando sus bytes ya se eliminaron. Una vista previa puede quedar huérfana o su nuevo intento fallar porque el origen ya se movió. La carga citada había vencido su retención y la vista previa es derivada. No se identificó una pérdida del original definitivo por esta secuencia concreta.

**Corrección y prueba de cierre.** Registrar la intención de limpieza o publicación transaccionalmente, ejecutar el cambio mediante un trabajador idempotente y reconciliar el resultado. Forzar rollback o reintento después de la frontera de disco y verificar tanto el estado lógico como los bytes.

### AID-20 · Los agregados incluyen metadatos de bibliotecas archivadas

**Media · Autorización de metadatos · Confirmada en las consultas.** `Notifications` filtra por permiso de lectura y documento vigente, y omite el estado de la biblioteca, en `internal/libraries/documents.go:211–228`. `DuplicateGroups` y `DuplicateDocuments` comprueban que la biblioteca seleccionada esté activa y agregan otras membresías sin ese filtro en `internal/libraries/duplicates.go:16–33,49–92`. Archivar conserva las asignaciones en `internal/libraries/lifecycle.go:100–136`.

**Condición e impacto.** Un usuario conserva membresía en una biblioteca archivada y tiene un aviso pendiente, o hay copias coincidentes con otra biblioteca activa. Puede recibir identificadores de documento, tipo y fecha de aviso o conteos y huellas de duplicados. La lectura posterior del documento vuelve a verificar el alcance y puede incluso hacer fallar el listado detallado.

**Corrección y prueba de cierre.** Usar el mismo predicado de biblioteca activa y visibilidad de documento en agregación, paginación y detalle. Comparar resultados antes de archivar, después de archivar y tras restaurar, con membresías en dos bibliotecas.

### AID-21 · La cadena de compilación web contiene dos paquetes con avisos altos

**Media para la distribución · Dependencias de desarrollo · Confirmadas en lock y registro.** `web/package-lock.json:750–756,822–829,873–881` resuelve Vite 8.3.0 y source-map-js 1.2.1 a través de PostCSS. La auditoría de npm clasificó dos paquetes como altos y enumeró siete avisos en total, seis para Vite y uno para source-map-js. El instalador utiliza los archivos estáticos producidos por el build. [Aviso de Vite](https://github.com/advisories/GHSA-587h-7wmj-h5pm) · [Aviso de source-map-js](https://github.com/advisories/GHSA-68fv-2mgg-jv7q)

**Condición e impacto.** El riesgo atañe a desarrollo o compilación cuando se activa la función afectada. No se identificó el servidor de Vite en el servicio Go entregado. Los avisos de desarrollo no demuestran compromiso de un navegador institucional.

**Corrección y prueba de cierre.** Resolver versiones corregidas en el lock, repetir la auditoría con y sin dependencias de desarrollo y compilar el frontend en un entorno limpio. Verificar que el contenido servido y los mapas de fuentes previstos coinciden con la política de distribución.

### AID-22 · La procedencia de los tres instaladores comerciales sigue sin acreditarse

**Media · Riesgo de cadena de suministro · Evidencia parcial por artefacto.** El flujo `.github/workflows/h7-installers.yml:71–77` identifica sus resultados como artefactos de validación y deja la firma comercial para otra etapa. La receta genera SHA-256 en `scripts/build_installers.py:600–608`. `packaging/ubuntu/install-offline.sh:8–22` usa el manifiesto del medio y una fuente APT local confiada. En el PKG disponible, la inspección de firma indicó ausencia de firma de paquete. Su servidor declara la revisión anterior `91b19dbc` y árbol modificado. Ambos DEB sí declaran la revisión auditada y árbol limpio.

**Condición e impacto.** La integridad depende del canal por el que la institución obtiene el paquete y el manifiesto. Si ambas piezas provienen del mismo medio sin autenticación independiente, un reemplazo puede pasar la comprobación. No se constató sustitución. La ausencia de firma se observó en aquel PKG concreto. No se recibió un conjunto comercial firmado que pudiera validarse para las tres plataformas.

**Corrección y prueba de cierre.** Vincular revisión, plataforma, compilador y digest a un manifiesto autenticado. Verificar la firma de publicación y la identidad esperada del editor en cada SO, incluida la cadena de confianza del medio offline. Conservar la evidencia de los binarios exactos destinados a clientes.

### AID-23 · Respaldo e inspección heredan tiempos HTTP insuficientes para transferencias grandes

**Media · Error funcional de transporte · Límites confirmados, tamaño efectivo dependiente de la red.** `serve` configura 20 segundos de lectura y 30 de escritura en `internal/network/service.go:59–63`. `backupDownload` y `restoreInspect` en `internal/httpapi/backups.go:78–147` no establecen plazos específicos. La inspección admite hasta 128 GiB y valida contenido antes de devolver el resultado. La carga documental ordinaria sí adapta los plazos con `ResponseController` en `internal/httpapi/organization_handlers.go:260–267`.

**Condición e impacto.** Con el servidor integrado, una recepción, descarga o validación suficientemente lenta puede superar el plazo, incluso con un respaldo legítimo. Una inspección puede terminar en el servidor sin que el cliente llegue a recibir su identificador. HTTPS o un proxy pueden añadir otros límites.

**Corrección y prueba de cierre.** Aplicar a los respaldos plazos de transferencia acordes al progreso y al máximo admisible, con cancelación y límites de concurrencia. Separar la recepción de la validación prolongada. Probar un respaldo sintético a velocidad limitada y comprobar que la interfaz conoce el resultado final y puede reanudar o descartar la operación.

### AID-24 · La reserva de espacio omite los bytes de cargas privadas y trabajo de inspección

**Media · Riesgo de disponibilidad · Omisión confirmada, agotamiento condicional.** `validateDestination` suma solo las entradas de archivos publicados en `internal/backups/restore.go:159–174`, mientras `prepareFiles` también escribe cargas privadas en su propio volumen en las líneas 496–510. `Inspect` conserva la entrada y, si procede, la copia descifrada y usa una base temporal en `internal/backups/inspect.go:15–68,88–99`. El límite individual del paquete no impone una cuota compartida entre inspecciones.

**Condición e impacto.** Un respaldo con muchas cargas privadas, volúmenes de capacidades diferentes o inspecciones administrativas concurrentes puede superar el espacio disponible después de haber aprobado la validación. Pueden quedar archivos parciales y detenerse otros servicios que compartan el volumen.

**Corrección y prueba de cierre.** Presupuestar por volumen destino, cargas, staging y base temporal. Limitar y contabilizar las inspecciones concurrentes. Probar restauración con espacio suficiente para los definitivos pero insuficiente en el volumen de cargas. El rechazo debe preceder a la publicación física.

### AID-25 · Una copia portable conserva órdenes de eliminación pendientes del equipo de origen

**Media · Riesgo de ejecución diferida en otro destino · Transporte de la orden confirmado, eliminación posterior condicional.** `internal/backups/tables.go:15` incluye `entity_deletions`. `normalizeRow` cancela trabajos ordinarios y deja la limpieza física en revisión, pero conserva el estado de ejecución de la orden lógica en `internal/backups/import.go:352–382`. Al arrancar, el servicio transforma eliminaciones en ejecución en pendientes y recoge órdenes pendientes en `internal/libraries/runtime.go:100–104` e `internal/libraries/deletion.go:418–459`.

**Condición e impacto.** La copia debe capturar una eliminación confirmada aún pendiente o en ejecución. El destino puede intentar esa eliminación sin que su operador la haya confirmado allí. El trabajador comprueba una huella del contenido y puede detenerse por cambios efectuados durante la restauración. Si coincide, hay riesgo para los registros restaurados. No se observó una eliminación efectiva en los ensayos.

**Corrección y prueba de cierre.** Convertir estas órdenes importadas a un estado histórico que exija nuevo plan y confirmación en el destino. Preservar su evidencia de auditoría. Restaurar una copia sintética con órdenes pendientes, en ejecución y concluidas, arrancar el trabajador y comprobar que ninguna de ellas inicia una nueva eliminación.

## Hallazgo de gravedad baja

### AID-26 · El entorno OCR de Windows fija una versión de OpenSSL afectada por avisos

**Baja · Dependencia nativa · Versión afectada confirmada en lock, uso de la función vulnerable pendiente.** `packaging/windows/ocr.lock.json:330–336` incluye OpenSSL 3.6.4. La receta `scripts/build_installers.py:285–325` valida el prefijo y copia las DLL. El proveedor sitúa 3.6.4 en el rango de CVE-2026-35189, corregida en 3.6.5. El cliente Go de licencias utiliza su propia implementación TLS. [Avisos del proveedor para OpenSSL 3.6](https://openssl-library.org/news/vulnerabilities-3.6/)

**Condición e impacto.** El aviso citado requiere procesar certificados con determinadas extensiones. No se observó ese recorrido en la conversión ordinaria local de PDF/OCR. La versión fijada merece actualización y comprobación del inventario real antes de atribuirle un impacto remoto.

**Corrección y prueba de cierre.** Actualizar el entorno nativo, conservar los hashes por archivo y verificar qué DLL carga cada ejecutable de OCR en el instalador final. Validar extracción PDF y OCR local tras la actualización.

## Verificación y límites de la evidencia

### Pruebas ejecutadas

Se ejecutaron **nueve pruebas dirigidas** del repositorio con datos sintéticos, sin reutilizar una cadena de conexión institucional. El entorno fue macOS arm64 con Go 1.27.1 y PostgreSQL local 18.6 para las pruebas que requieren base de datos. Se usó la etiqueta `development` para las fixtures, sin contactar al proveedor comercial. Las nueve pasaron. Los vectores firmados se validaron además por sus subcasos. Se conservó el alcance de pruebas dirigidas solicitado.

| Componente | Prueba ejecutada | Qué se comprobó |
|---|---|---|
| Biblioteca administrada | `TestLifecycleManagedOriginalAndDependencies` | Conservación del definitivo y dependencias en el ciclo de vida cubierto. |
| Biblioteca vinculada | `TestRetirementAndIndexRemovalPreserveOriginalAndHistory` | Retirada y eliminación del índice conservan archivo e historial. |
| Biblioteca híbrida | `TestHybridLinkedScanPreservesPrivateClassifiedUploads` | El escaneo vinculado conserva las cargas privadas clasificadas. |
| Copia y restauración | `TestBasicAndFullTransferNeverMoveLicenseOrOriginals` | Transferencia básica y completa sobre dos estados de prueba, con originales y licencia conservados. |
| Licencia offline | `TestSubscriptionExclusiveBoundariesClockAndPerpetualOffline` | Vencimiento exclusivo, gracia, comportamiento del reloj y perpetua sin conexión. |
| Cliente criptográfico | `TestJWSStrictContractSignatureBindingAndEnvironment` | Firma, producto, instalación, clave y huella. Incluye casos de contrato no válido. |
| Recuperación de identidad | `TestMissingKeyRecoveryRetainsEvidenceAndRequiresNewActivation` | La recuperación por pérdida de clave preserva evidencia y exige reactivación. |
| Sesiones | `TestPasswordChangeAndResetInvalidateSessions` | Invalidación tras cambio y restablecimiento de contraseña. |
| Inactividad | `TestPollingDoesNotExtendIdleSessionAndExpiryIsRecorded` | Cierre y registro en el modo de sondeo pasivo del servicio. AID-15 identifica dos pantallas que solicitan un tratamiento distinto. |

Para AID-03 se calculó el tamaño con la representación JSON compacta del tipo `Entry`. Las 31 000 entradas mínimas del ejemplo ocupan 4 308 999 bytes con sus separadores. El máximo del lector es 4 194 304 bytes. Se verificó la incompatibilidad sin crear una copia institucional ni ejecutar pruebas de volumen.

### Análisis estático, dependencias y artefactos

| Comprobación | Resultado y lectura |
|---|---|
| Go | `go vet ./...` y `go mod verify` finalizaron correctamente. La integridad de los módulos descargados no acredita la ausencia de vulnerabilidades. El grafo del servidor de producción no incluye SQLite ni el firmante de prueba. |
| Avisos de Go | Se utilizó `govulncheck` desde el código de `golang.org/x/vuln` v1.10.0. El análisis de fuentes del servidor y sus ayudantes terminó en las cuatro combinaciones, con el compilador y su biblioteca estándar fijados a Go 1.27.1. Cada análisis reportó el mismo conjunto de 13 avisos con símbolos en las trazas y tres adicionales sin llamada identificada. Se interpretó la plataforma según cada aviso, en particular GO-2026-6604 solo afecta a Windows. La comprobación independiente por binario se detalla abajo. La instantánea oficial utilizada tiene fecha de modificación 24 de noviembre de 2026. |
| Ubuntu | Dentro de ambos DEB existentes, la información de compilación del servidor identifica exactamente el commit auditado, `vcs.modified=false` y Go 1.27.1. Cada ejecutable contiene símbolos que el escáner asocia con 15 avisos. El aviso de procedencia de la fuente PostgreSQL del paquete apunta a 18.7. Se inspeccionó el contenido de los paquetes sin instalarlos. |
| Windows | Un ejecutable de comprobación del servidor, compilado para Windows amd64 desde el commit sin la etiqueta de desarrollo, contiene símbolos asociados con 13 avisos. Incluye GO-2026-6604. No se verificó un instalador comercial Windows del commit ni su ejecución bajo la cuenta virtual. |
| macOS | Un ejecutable de comprobación arm64 desde el commit contiene símbolos asociados con 12 avisos. El PKG preexistente tiene un servidor de otro árbol y arroja 15 avisos por símbolos. No sirve para certificar este commit. Se inspeccionó con `pkgutil` y los metadatos Go, sin ejecutar su instalación. |
| Inventario de avisos binarios | Los identificadores comunes al servidor de comprobación macOS y Windows son GO-2026-6603, 6605, 6607, 6608, 6609, 6610, 6611, 6612, 6613, 6617, 6809 y 6859 (todos con prefijo GO-2026). Windows añade 6604. Cada DEB suma 5932, 6599 y 6600 a la lista común. El modo binario detecta símbolos presentes, incluso si el flujo relevante queda deshabilitado por configuración o plataforma. |
| Frontend | `npm audit --package-lock-only` se repitió al cierre. Informó 2 dependencias con gravedad alta y 0 críticas. El camino transitivo observado es Vite → PostCSS → source-map-js. npm propone Vite 8.4.0 y el aviso de source-map-js excluye 1.2.2 del rango afectado. |
| PDF/OCR | Se cotejó el lock de Windows y la receta que verifica cada binario y DLL. Se identificaron Poppler 26.09.0, Tesseract 5.5.3, libpng 1.6.58 y OpenSSL 3.6.4. Poppler publicó en 26.11.0 correcciones de cierres inesperados con documentos malformados. No se atribuye un CVE específico al flujo de AIDEX por esa nota de versión. En instalaciones que toman herramientas del sistema, las versiones efectivas dependen del host. [Notas de Poppler](https://poppler.freedesktop.org/releases/) |
| Secretos en Git | Gitleaks v8.30.0, con redacción, examinó el historial alcanzable desde HEAD. Reportó 45 commits analizados y seis coincidencias históricas en cuatro rutas. Correspondían a material del simulador, ejemplos de integración, vectores y una comprobación del frontend repetida en el historial. Se contrastaron los códigos con formato comercial del árbol actual con fixtures y pruebas de rechazo. No se identificó una credencial comercial activa ni una clave privada de firma de producción. No se probó ningún valor contra un servicio externo. |
| Secretos en paquetes | El escáner no reportó coincidencias en el PKG extraído ni en los miembros de texto de ambos DEB (80 por arquitectura). La inspección de textos y metadatos Go tiene alcance limitado para datos comprimidos, codificaciones particulares o material incrustado en código nativo. Ningún valor sensible se transcribe en este informe. |

### Endurecimiento y aspectos sin confirmación

- **Privilegios de base de datos.** En `internal/storage/postgres_driver.go:112–126` el modo de solo lectura es una propiedad de sesión. Como endurecimiento opcional, separar credenciales de lectura, escritura y migración reduciría el impacto de un fallo futuro. No se observó una consulta web que permitiera cambiar esa propiedad.
- **Política de contraseña.** `internal/identity/password.go:36–42` admite seis caracteres. Revisar el mínimo con las instituciones que usen cuentas locales es una decisión de política. El hash, la limitación de intentos y la invalidación de sesiones funcionan de manera independiente.
- **Máquina local y procesos externos.** Conviene comprobar los límites efectivos de memoria y procesos con el sistema operativo y las versiones exactas de PDF/OCR y LibreOffice. Los límites que implementa el proceso padre y el aislamiento del perfil no bastan para certificar el aislamiento del conversor. Falta validación nativa de estos controles frente a la configuración final de cada SO.
- **Plataformas y evidencia de campo.** El examen directo se hizo en macOS. Windows, Ubuntu, NTFS/junctions, ACL y cuentas reales de servicio se evaluaron por código, metadatos y recetas. No se hicieron instalaciones privilegiadas, actualizaciones reales, desinstalaciones ni ensayos de recuperación tras corte eléctrico en esos sistemas. Tampoco se certificaron volúmenes SMB/NFS, proxies institucionales, antivirus o almacenamiento de clientes.
- **Cobertura funcional.** El registro HTTP se reconcilió íntegramente. Las decisiones de acceso se siguieron en código y por consultas representativas. La ejecución dinámica se limitó a las pruebas enumeradas. La combinación exhaustiva de cada ruta, rol, modalidad, estado y SO queda pendiente de una regresión dirigida tras las correcciones. No se verificó una fuga generalizada de conexiones, manejadores o procesos. AID-14 y AID-17 sí identifican mecanismos concretos de retención de recursos.
- **Licencias y suministro.** La disponibilidad y custodia del servidor de licencias, una activación comercial real y las claves del proveedor quedaron fuera del trabajo. El uso desconectado prolongado está regido por la evidencia firmada ya recibida. Tampoco se certificó el inventario transitivo de todas las bibliotecas nativas de cada host ni una entrega final firmada.
- **Mejoras de calidad.** Centralizar permisos efectivos, límites del formato de respaldo y reconciliación de efectos físicos facilitaría evitar regresiones. Estas mejoras solo son condiciones de cierre donde un hallazgo identifica un efecto concreto.

### Criterio de cierre

La siguiente decisión comercial requiere evidencia del commit que cierre los bloqueos aplicables. Para conservación documental, registrar identidad y hash antes y después de la recuperación. Para restauración, demostrar correspondencia de bytes con la versión lógica, importación del mayor tamaño soportado y revalidación del administrador. Para autorización, probar expresamente accesos denegados y el estado después de revocar un permiso. Para distribución, comprobar los binarios entregables y sus versiones con los controles nativos de la plataforma.

## Anexo. Autorización de las rutas HTTP

El inventario reconstruye el registro de métodos y patrones, incluidos los dos bucles de registro. Cada ruta se cuenta una vez. La columna de control identifica el permiso global explícito, el control especial o el punto que resuelve el alcance. La última columna ubica el código para seguir la decisión. Cuando un manejador despacha por método, se indican sus operaciones posibles. Una fila puede incluir permisos adicionales que restringen campos, acciones o resultados. La comprobación completa incluye estado, revisión y visibilidad según el recurso. Las referencias corresponden a la revisión auditada.

En las rutas con sesión se aplican la carga del principal y el CSRF de las mutaciones en `internal/httpapi/server.go:147–188`. Los nombres de archivo entre paréntesis en la última columna corresponden a `internal/httpapi/`. Los controles por recurso usan la biblioteca que corresponde al objeto en PostgreSQL. `Service.Read`, `Service.require` y `Service.write` vuelven a comprobar el alcance en `internal/libraries/service.go:51–95`. Las consultas de agregación, trabajos diferidos y rutas de auditoría tienen implementaciones propias. Las excepciones comprobadas se describen en los hallazgos.

### Servidor e identidad

Registro en `internal/httpapi/server.go`. 51 combinaciones.

| Método y ruta bajo `/api/v1` | Control de acceso | Manejador u operación |
|---|---|---|
| `GET /eula` | Sesión | `eulaGet` (eula.go:62) |
| `GET /about` | Sesión | `about` (eula.go:34) |
| `POST /eula/accept` | `license.manage` | `eulaAccept` (eula.go:84) → `LoadPrincipal` |
| `POST /local-folder-authorizations` | Solicitud local y ámbito de almacenamiento, también `system.configure` en Windows | `startFolderAuthorization` (folder_authorization.go:85) → `ValidateFolderAuthorizationScope`, `PlanStorageRoot` |
| `POST /local-folder-authorizations/{ticket}/claim` | Protocolo local de ticket | `claimFolderAuthorization` (folder_authorization.go:161) |
| `GET /local-folder-authorizations/{ticket}/describe` | Protocolo local de ticket | `describeFolderAuthorization` (folder_authorization.go:260) |
| `POST /local-folder-authorizations/{ticket}/probe` | Protocolo local de ticket | `probeFolderAuthorization` (folder_authorization.go:297) |
| `POST /local-folder-authorizations/{ticket}/finish` | Protocolo local de ticket | `finishFolderAuthorization` (folder_authorization.go:190) |
| `GET /local-folder-authorizations/{ticket}/status` | Propietario del ticket y sesión | `folderAuthorizationStatus` (folder_authorization.go:280) |
| `POST /folder-selections` | `storage.manage_roots` y `storage.view_paths` en la biblioteca | `startFolderSelection` (folder_selection.go:25) → `Read` |
| `GET /folder-selections/{ticket}` | Propietario del ticket y sesión | `folderSelectionStatus` (folder_selection.go:80) |
| `POST /folder-selections/{ticket}/claim` | Protocolo local de ticket | `claimFolderSelection` (folder_selection.go:94) |
| `POST /folder-selections/{ticket}/finish` | Protocolo local de ticket | `finishFolderSelection` (folder_selection.go:109) |
| `POST /libraries/{library}/folder-browser` | Ámbito del recurso · `documents.read`, `storage.view_paths` | `browseFolders` (folder_selection.go:151) → `Read`, `Roots` |
| `GET /system/previews` | `system.configure` | `previewConfiguration` (previews.go:10) → `ConfigurePreviews`, `PreviewSettings` |
| `PUT /system/previews` | `system.configure` | `previewConfiguration` (previews.go:10) → `ConfigurePreviews`, `PreviewSettings` |
| `POST /system/previews/clear` | `system.configure` | `clearPreviews` (previews.go:29) → `ClearPreviews` |
| `GET /documents/{document}/preview` | `documents.read` y visibilidad del documento, elegibilidad al generar | `documentPreview` (previews.go:44) → `RequestPreview`, `Preview` |
| `POST /documents/{document}/preview` | `documents.read` y visibilidad del documento, elegibilidad al generar | `documentPreview` (previews.go:44) → `RequestPreview`, `Preview` |
| `GET /documents/{document}/preview/content` | `documents.read` y coincidencia entre documento y representación | `previewContent` (previews.go:60) → `OpenPreview` |
| `POST /auth/login` | Credenciales y limitación de intentos | `login` (identity_handlers.go:11) → `Login` |
| `GET /auth/session` | Sesión propia, sin renovar actividad | `session` (identity_handlers.go:30) |
| `POST /auth/logout` | Sesión propia y CSRF | `logout` (identity_handlers.go:47) → `Logout` |
| `GET /account` | Cuenta propia | `account` (identity_handlers.go:44) |
| `POST /account/password` | Cuenta propia y contraseña actual | `changePassword` (identity_handlers.go:55) → `ChangePassword` |
| `GET /account/sessions` | Sesiones propias | `sessions` (lists.go:145) |
| `GET /users` | `users.manage` | `users` (lists.go:127) |
| `POST /users` | `users.manage` | `createUser` (identity_handlers.go:71) → `CreateUser` |
| `PATCH /users/{id}` | `users.manage` | `updateUser` (identity_handlers.go:89) → `UpdateUser` |
| `POST /users/{id}/password-reset` | `users.reset_password` | `resetPassword` (identity_handlers.go:114) → `ResetPassword` |
| `POST /users/{id}/revoke-sessions` | `sessions.revoke` | `revokeSessions` (identity_handlers.go:128) → `RevokeSessions` |
| `GET /roles` | `permissions.manage_global` | `roles` (lists.go:249) |
| `PUT /users/{id}/global-roles` | `permissions.manage_global` | `setRoles` (identity_handlers.go:142) → `SetGlobalRoles` |
| `GET /sessions` | `sessions.read_all` | `sessions` (lists.go:145) |
| `GET /authentication-attempts` | `authentication_attempts.read` | `attempts` (lists.go:177) |
| `GET /audit-events` | `audit.read_global` | `auditList` (audit_view.go:24) |
| `GET /audit-options` | `audit.read_global` | `auditOptions` (audit_view.go:70) |
| `GET /audit-events/{id}` | `audit.read_global` | `event` (lists.go:223) |
| `GET /system/status` | `system.configure` | `status` (identity_handlers.go:162) |
| `GET /system/processing-policy` | `system.configure` | `processingPolicy` (processing_settings.go:29) → `ConfigureProcessingPolicy`, `ProcessingPolicy` |
| `PUT /system/processing-policy` | `system.configure` | `processingPolicy` (processing_settings.go:29) → `ConfigureProcessingPolicy`, `ProcessingPolicy` |
| `GET /system/processing` | `system.configure` | `processingConfiguration` (processing_settings.go:10) → `ConfigureProcessing`, `ProcessingConfiguration` |
| `GET /system/advanced` | `system.configure` | `advancedConfiguration` (advanced_settings.go:9) → `ConfigureAdvanced`, `AdvancedConfiguration` |
| `PUT /system/advanced` | `system.configure` | `advancedConfiguration` (advanced_settings.go:9) → `ConfigureAdvanced`, `AdvancedConfiguration` |
| `GET /libraries/{library}/advanced-settings` | `documents.read` | `advancedConfiguration` (advanced_settings.go:9) → `ConfigureAdvanced`, `AdvancedConfiguration` |
| `PUT /libraries/{library}/advanced-settings` | `libraries.configure` | `advancedConfiguration` (advanced_settings.go:9) → `ConfigureAdvanced`, `AdvancedConfiguration` |
| `GET /system/files` | `system.configure` | `fileConfiguration` (file_settings.go:9) → `ConfigureFiles`, `FileConfiguration` |
| `PUT /system/files` | `system.configure` | `fileConfiguration` (file_settings.go:9) → `ConfigureFiles`, `FileConfiguration` |
| `PUT /system/processing` | `system.configure` | `processingConfiguration` (processing_settings.go:10) → `ConfigureProcessing`, `ProcessingConfiguration` |
| `GET /system/network` | `system.configure` | `networkConfiguration` (network_settings.go:13) → `AuthorizedWrite` |
| `PUT /system/network` | `system.configure` | `networkConfiguration` (network_settings.go:13) → `AuthorizedWrite` |

### Bibliotecas y documentos

Registro en `internal/httpapi/library_handlers.go`. 59 combinaciones.

| Método y ruta bajo `/api/v1` | Control de acceso | Manejador u operación |
|---|---|---|
| `GET /libraries/{library}/file-skips` | `indexing.run` en la biblioteca, `storage.view_paths` para rutas | `processingTable` (processing_tables.go:11) → `FileSkips`, `JobHistory` |
| `GET /libraries/{library}/job-history` | `indexing.run` en la biblioteca, `storage.view_paths` para rutas | `processingTable` (processing_tables.go:11) → `FileSkips`, `JobHistory` |
| `GET /deletions` | `libraries.delete` o planes propios de raíz con `storage.manage_roots` vigente | `deletionList` (lifecycle.go:12) → `Deletions` |
| `POST /libraries/{library}/archive` | `permissions.manage_global` o `libraries.configure` en la biblioteca | `libraryLifecycle` (lifecycle.go:17) → `ArchiveLibrary` |
| `POST /libraries/{library}/restore` | `permissions.manage_global` o `libraries.configure` en la biblioteca | `libraryLifecycle` (lifecycle.go:17) → `ArchiveLibrary` |
| `PUT /libraries/{library}/managed-destination` | Ámbito del recurso · `storage.manage_roots` | `managedDestination` (library_handlers.go:448) → `SetManagedDestination` |
| `POST /roots/{root}/resume` | Ámbito del recurso · `storage.manage_roots` | `resumeRoot` (lifecycle.go:26) → `ResumeRoot` |
| `POST /libraries/{library}/deletion-plans` | `libraries.delete` | `planEntityDeletion` (lifecycle.go:35) → `PlanDeletion` |
| `POST /roots/{root}/deletion-plans` | `storage.manage_roots` y `documents.remove_index` en la biblioteca de la raíz | `planEntityDeletion` (lifecycle.go:35) → `PlanDeletion` |
| `GET /deletions/{operation}` | Ámbito, titularidad o privilegio administrativo según tipo y fase del plan | `entityDeletion` (lifecycle.go:44) → `DeletionStatus`, `RetryDeletionCleanup`, `ConfirmDeletion` |
| `POST /deletions/{operation}/confirm` | Ámbito, titularidad o privilegio administrativo según tipo y fase del plan | `entityDeletion` (lifecycle.go:44) → `DeletionStatus`, `RetryDeletionCleanup`, `ConfirmDeletion` |
| `POST /deletions/{operation}/retry` | Ámbito, titularidad o privilegio administrativo según tipo y fase del plan | `entityDeletion` (lifecycle.go:44) → `DeletionStatus`, `RetryDeletionCleanup`, `ConfirmDeletion` |
| `GET /deletions/{operation}/manifest` | Alcance del plan de eliminación y visibilidad del manifiesto | `deletionManifest` (lifecycle.go:71) → `DeletionStatus`, `DeletionManifest` |
| `GET /libraries/{library}/file-settings` | `documents.read` | `fileConfiguration` (file_settings.go:9) → `ConfigureFiles`, `FileConfiguration` |
| `PUT /libraries/{library}/file-settings` | `libraries.configure` | `fileConfiguration` (file_settings.go:9) → `ConfigureFiles`, `FileConfiguration` |
| `GET /libraries/{library}` | Bibliotecas visibles para el principal | `getLibrary` (library_handlers.go:347) → `Libraries` |
| `GET /jobs/{job}` | `indexing.run` en la biblioteca del trabajo, `storage.view_paths` para rutas | `getJob` (library_handlers.go:361) → `Job` |
| `POST /storage/path-inspections` | Ámbito del recurso · `storage.manage_roots` | `inspectPath` (library_handlers.go:365) → `PlanStorageRoot` |
| `GET /libraries/{library}/folders` | Ámbito del recurso · `documents.read` | `libraryFolders` (library_handlers.go:341) → `Folders` |
| `GET /search-events` | audit.search_details y audit.read_library en cada biblioteca | `searchEvents` (library_handlers.go:332) → `SearchEvents` |
| `GET /libraries/{library}/member-candidates` | `permissions.manage_global` o `permissions.manage_library` en el ámbito | `memberCandidates` (library_handlers.go:336) → `Candidates` |
| `GET /libraries` | Membresía o gestión global para el listado | `listLibraries` (library_handlers.go:69) → `ListLibraries` |
| `POST /libraries` | libraries.create y permissions.manage_global | `createLibrary` (library_handlers.go:73) → `CreateWithDescription` |
| `PATCH /libraries/{library}` | Ámbito del recurso · `libraries.configure` | `updateLibrary` (library_handlers.go:87) → `UpdateConfigurationWithDescription` |
| `GET /libraries/{library}/members` | `permissions.manage_global` o `permissions.manage_library` en el ámbito | `libraryMembers` (library_handlers.go:107) → `Members` |
| `PUT /libraries/{library}/members/{user}` | `permissions.manage_global` o `permissions.manage_library` en el ámbito y restricciones de asignación | `setLibraryMember` (library_handlers.go:111) → `SetMember` |
| `POST /libraries/{library}/root-plans` | Ámbito del recurso · `storage.manage_roots` | `planRoot` (library_handlers.go:122) → `PlanStorageRoot` |
| `POST /libraries/{library}/roots` | Ámbito del recurso · `storage.manage_roots` | `confirmRoot` (library_handlers.go:141) → `ConfirmRoot` |
| `POST /libraries/{library}/root-consolidations` | Ámbito del recurso · `storage.manage_roots` | `confirmRoot` (library_handlers.go:141) → `ConfirmRoot` |
| `GET /libraries/{library}/roots` | `documents.read` sobre la biblioteca, `storage.view_paths` para rutas | `libraryRoots` (library_handlers.go:153) → `Roots` |
| `PATCH /roots/{root}` | Ámbito del recurso · `storage.manage_roots` | `configureRoot` (library_handlers.go:157) → `ConfigureRoot` |
| `POST /roots/{root}/retirement-plans` | Ámbito del recurso · `storage.manage_roots` | `retirementPlan` (library_handlers.go:174) → `RetirementPlan` |
| `POST /roots/{root}/retire` | Ámbito del recurso · `storage.manage_roots`, `documents.remove_index` | `retireRoot` (library_handlers.go:178) → `Retire` |
| `GET /libraries/{library}/folder-views` | Ámbito del recurso · `documents.read` | `libraryViews` (library_handlers.go:190) → `Views` |
| `POST /libraries/{library}/folder-views` | Ámbito del recurso · `storage.manage_roots` | `addView` (library_handlers.go:194) → `AddView` |
| `POST /libraries/{library}/verify` | Ámbito del recurso · `indexing.run` | `verifyLibrary` (library_handlers.go:207) → `Verify` |
| `GET /libraries/{library}/explorer` | `documents.read` en el ámbito y visibilidad de resultados | `explorer` (library_handlers.go:227) → `Search` |
| `POST /search` | `search.execute` en las bibliotecas consultadas y visibilidad de resultados | `search` (library_handlers.go:218) → `Search` |
| `POST /documents/{document}/reindex` | Ámbito del recurso · `documents.read`, `indexing.run` | `reindexDocument` (library_handlers.go:443) → `ReindexDocument` |
| `GET /documents/{document}` | `documents.read`, biblioteca activa y visibilidad del documento | `document` (library_handlers.go:242) → `Document` |
| `GET /documents/{document}/content` | `documents.read` y documento visible | `documentContent` (library_handlers.go:246) → `OpenDocument` |
| `GET /documents/{document}/download` | `documents.read`, `documents.download` y documento visible | `documentContent` (library_handlers.go:246) → `OpenDocument` |
| `GET /documents/{document}/pages/{page}/text` | `documents.read` y visibilidad del documento | `documentText` (library_handlers.go:270) → `Page` |
| `GET /documents/{document}/history` | `documents.read` y visibilidad del documento | `documentHistory` (library_handlers.go:279) → `Events` |
| `POST /documents/{document}/remove-index` | Ámbito del recurso · `documents.remove_index` | `removeDocumentIndex` (library_handlers.go:283) → `RemoveIndexConfirmed` |
| `GET /libraries/{library}/processing` | `indexing.run` en la biblioteca, proyección según acceso a contenido y rutas | `processing` (library_handlers.go:383) → `ProcessingActivity`, `Processing` |
| `GET /libraries/{library}/processing/stats` | Ámbito del recurso · `indexing.run` | `processingStats` (library_handlers.go:397) → `ProcessingStatistics` |
| `POST /jobs/{job}/cancel` | `indexing.run` en la biblioteca del trabajo | `cancelJob` (library_handlers.go:401) → `CancelJob` |
| `POST /jobs/{job}/pause` | `indexing.run` en la biblioteca del trabajo | `pauseJob` (library_handlers.go:409) → `PauseJob` |
| `POST /roots/{root}/retry-errors` | Ámbito del recurso · `indexing.retry` | `retryScanErrors` (library_handlers.go:417) → `RetryScanErrors` |
| `GET /libraries/{library}/duplicates` | Ámbito del recurso · `documents.read` | `duplicateGroups` (library_handlers.go:426) → `DuplicateGroups` |
| `GET /libraries/{library}/duplicates/{hash}` | Ámbito del recurso · `documents.read` | `duplicateDocuments` (library_handlers.go:434) → `DuplicateDocuments` |
| `GET /libraries/{library}/jobs` | `indexing.run` en la biblioteca, `storage.view_paths` para rutas | `libraryJobs` (library_handlers.go:304) → `Jobs` |
| `POST /jobs/{job}/retry` | Ámbito del recurso · `indexing.retry` | `retryJob` (library_handlers.go:308) → `Retry` |
| `GET /notifications` | Membresía con documents.read | `notifications` (library_handlers.go:319) → `Notifications` |
| `POST /notifications/{notice}/acknowledge` | Ámbito del recurso · `documents.read` | `acknowledgeNotice` (library_handlers.go:323) → `Acknowledge` |
| `GET /libraries/{library}/audit-events` | audit.read_library en la biblioteca | `auditList` (audit_view.go:24) |
| `GET /libraries/{library}/audit-options` | audit.read_library en la biblioteca | `auditOptions` (audit_view.go:70) |
| `GET /libraries/{library}/audit-events/{event}` | audit.read_library y evento de la biblioteca | `libraryAuditDetail` (audit_view.go:98) |

### Organización y cargas

Registro en `internal/httpapi/organization_handlers.go`. 36 combinaciones.

| Método y ruta bajo `/api/v1` | Control de acceso | Manejador u operación |
|---|---|---|
| `POST /documents/{document}/request-incorporation` | Ámbito del recurso · `documents.submit` | `requestIncorporation` (correction_handlers.go:10) → `RequestIncorporation` |
| `GET /documents/{document}/corrections` | Documento visible y correcciones propias, salvo gestor o revisor autorizado | `documentCorrections` (correction_handlers.go:20) → `Corrections`, `RequestCorrection` |
| `POST /documents/{document}/corrections` | `documents.request_correction`, titularidad y estado del documento | `documentCorrections` (correction_handlers.go:20) → `Corrections`, `RequestCorrection` |
| `GET /libraries/{library}/corrections` | `documents.read` y facultad de corregir o aprobar | `libraryCorrections` (correction_handlers.go:52) → `PendingCorrections` |
| `POST /corrections/{correction}/approve` | `documents.read` y permiso de corrección o aprobación según operación, con regla de autoaprobación | `decideCorrection` (correction_handlers.go:41) → `DecideCorrection` |
| `POST /corrections/{correction}/reject` | `documents.read` y permiso de corrección o aprobación según operación, con regla de autoaprobación | `decideCorrection` (correction_handlers.go:41) → `DecideCorrection` |
| `GET /documents/{document}/versions` | Visibilidad del documento inicial y de cada versión devuelta | `documentVersions` (correction_handlers.go:56) → `DocumentVersions`, `RegisterReplacement` |
| `POST /documents/{document}/replacements` | `documents.replace`, carga propia y misma biblioteca | `documentVersions` (correction_handlers.go:56) → `DocumentVersions`, `RegisterReplacement` |
| `GET /libraries/{library}/categories` | Ámbito del recurso · `documents.read` | `catalogList` (organization_handlers.go:59) → `Catalog` |
| `POST /libraries/{library}/categories` | Ámbito del recurso · `catalogs.manage` | `catalogSave` (organization_handlers.go:63) → `SaveCatalog` |
| `PATCH /categories/{entry}` | Ámbito del recurso · `catalogs.manage` | `catalogSave` (organization_handlers.go:63) → `SaveCatalog` |
| `GET /libraries/{library}/document-types` | Ámbito del recurso · `documents.read` | `catalogList` (organization_handlers.go:59) → `Catalog` |
| `POST /libraries/{library}/document-types` | Ámbito del recurso · `catalogs.manage` | `catalogSave` (organization_handlers.go:63) → `SaveCatalog` |
| `PATCH /document-types/{entry}` | Ámbito del recurso · `catalogs.manage` | `catalogSave` (organization_handlers.go:63) → `SaveCatalog` |
| `GET /libraries/{library}/templates` | Ámbito del recurso · `documents.read` | `templateList` (organization_handlers.go:93) → `Templates` |
| `POST /libraries/{library}/templates` | Ámbito del recurso · `templates.manage` | `templateSave` (organization_handlers.go:97) → `SaveTemplate` |
| `POST /templates/{template}/versions` | Ámbito del recurso · `templates.manage` | `templateSave` (organization_handlers.go:97) → `SaveTemplate` |
| `GET /libraries/{library}/cases` | Ámbito del recurso · `documents.read` | `caseList` (organization_handlers.go:122) → `Cases` |
| `POST /libraries/{library}/cases` | Ámbito del recurso · `cases.manage` | `caseSave` (organization_handlers.go:138) → `SaveCase` |
| `GET /cases/{case}` | Ámbito del recurso · `documents.read` | `getCase` (organization_handlers.go:134) → `Case` |
| `PATCH /cases/{case}` | Ámbito del recurso · `cases.manage` | `caseSave` (organization_handlers.go:138) → `SaveCase` |
| `GET /libraries/{library}/exercises` | Ámbito del recurso · `documents.read` | `caseExercises` (organization_handlers.go:126) → `CaseExercises` |
| `GET /libraries/{library}/case-statistics` | Ámbito del recurso · `documents.read` | `caseStatistics` (organization_handlers.go:130) → `CaseStatistics` |
| `GET /cases/{case}/requirements` | `documents.read` sobre el expediente | `caseRequirements` (organization_handlers.go:169) → `Requirements` |
| `POST /cases/{case}/initialize-requirements` | Ámbito del recurso · `requirements.edit` | `initializeCase` (organization_handlers.go:173) → `InitializeCase` |
| `PATCH /cases/{case}/requirements/{requirement}` | Ámbito del recurso · `requirements.edit` | `updateRequirement` (organization_handlers.go:184) → `UpdateRequirement` |
| `PATCH /documents/{document}/classification` | `documents.classify` y restricciones por estado y ámbito | `classifyDocument` (organization_handlers.go:201) → `Classify` |
| `POST /documents/{document}/associate` | `documents.associate` y restricciones por estado y ámbito | `classifyDocument` (organization_handlers.go:201) → `Classify` |
| `POST /documents/{document}/reassign` | `documents.reassign` y restricciones por estado y ámbito | `classifyDocument` (organization_handlers.go:201) → `Classify` |
| `POST /documents/{document}/cancel` | Ámbito del recurso · `documents.cancel_own` | `cancelUpload` (organization_handlers.go:216) → `CancelUpload` |
| `POST /libraries/{library}/naming-preview` | Ámbito del recurso · `libraries.configure` | `namingPreview` (organization_handlers.go:232) → `NamingPreview` |
| `GET /libraries/{library}/upload-batches` | Ámbito del recurso · `documents.upload` | `uploadBatches` (organization_handlers.go:241) → `Batches` |
| `POST /libraries/{library}/upload-batches` | Ámbito del recurso · `documents.upload` | `createBatch` (organization_handlers.go:245) → `CreateBatch` |
| `GET /upload-batches/{batch}/items` | `documents.read` y lote propio o `documents.review` | `batchItems` (organization_handlers.go:315) → `BatchItems` |
| `GET /upload-batches/{batch}` | `documents.read` y lote propio o `documents.review` | `getBatch` (organization_handlers.go:256) → `Batch` |
| `POST /upload-batches/{batch}/files` | Lote visible, pertenencia y `documents.upload` en la biblioteca | `uploadFile` (organization_handlers.go:260) → `Batch`, `FileConfiguration`, `Upload` |

### Revisión y materialización

Registro en `internal/httpapi/workflow_handlers.go`. 10 combinaciones.

| Método y ruta bajo `/api/v1` | Control de acceso | Manejador u operación |
|---|---|---|
| `GET /documents/{document}/workflow` | `documents.read` y visibilidad del documento | `documentWorkflow` (workflow_handlers.go:26) → `Workflow` |
| `POST /documents/{document}/submit` | `documents.submit`, validez y separación del revisor asignado | `submitReview` (workflow_handlers.go:30) → `SubmitReview` |
| `POST /documents/{document}/finalize` | Ámbito del recurso · `documents.finalize` | `finalizeDocument` (workflow_handlers.go:46) → `FinalizeDocument` |
| `GET /libraries/{library}/reviews` | Ámbito del recurso · `documents.review` | `pendingReviews` (workflow_handlers.go:59) → `PendingReviews` |
| `GET /libraries/{library}/reviewers` | `documents.read`, se devuelven revisores habilitados | `libraryReviewers` (workflow_handlers.go:67) → `Reviewers` |
| `GET /reviews/pending` | Ámbito del recurso · `documents.review` | `pendingReviews` (workflow_handlers.go:59) → `PendingReviews` |
| `POST /reviews/{review}/approve` | `documents.approve` y reglas de asignación y autoaprobación | `decideReview` (workflow_handlers.go:71) → `DecideReview` |
| `POST /reviews/{review}/reject` | `documents.reject` y reglas de asignación y autoaprobación | `decideReview` (workflow_handlers.go:71) → `DecideReview` |
| `GET /materializations/{operation}` | Acceso al documento de la operación | `materialization` (workflow_handlers.go:88) → `Materialization` |
| `POST /materializations/{operation}/retry` | Acceso al documento y privilegio de reintento o del aprobador autorizado | `retryMaterialization` (workflow_handlers.go:92) → `RetryMaterialization` |

### Respaldo y restauración

Registro en `internal/httpapi/backups.go`. 9 combinaciones.

| Método y ruta bajo `/api/v1` | Control de acceso | Manejador u operación |
|---|---|---|
| `GET /backups` | backup.manage o restore.manage | `backupList` (backups.go:26) → `List` |
| `POST /backups` | `backup.manage` | `backupCreate` (backups.go:50) → `Start`, `RecordEvent` |
| `GET /backups/{id}` | `backup.manage` | `backupGet` (backups.go:42) → `Get` |
| `POST /backups/{id}/cancel` | `backup.manage` | `backupCancel` (backups.go:71) → `Cancel` |
| `GET /backups/{id}/download` | `backup.manage` | `backupDownload` (backups.go:78) → `Path`, `RecordEvent` |
| `POST /restores/inspect` | `restore.manage` | `restoreInspect` (backups.go:104) → `Inspect`, `RecordEvent` |
| `POST /restores/{id}/confirm` | `restore.manage` | `restoreConfirm` (backups.go:148) → `ScheduleRestoreWithMappings` |
| `POST /restores/{id}/retry` | `restore.manage` | `restoreRetry` (backups.go:181) → `Get`, `ScheduleRestoreWithMappings` |
| `POST /restores/{id}/discard` | `restore.manage` | `restoreDiscard` (backups.go:169) → `Get`, `CancelInspection` |

### Diagnóstico

Registro en `internal/httpapi/observability.go`. 7 combinaciones.

| Método y ruta bajo `/api/v1` | Control de acceso | Manejador u operación |
|---|---|---|
| `GET /system/dashboard` | `system.configure` | `Dashboard` (observability.go:11) |
| `GET /system/dashboard/libraries` | `system.configure` | `DashboardLibraries` (observability.go:15) |
| `GET /system/errors` | `system.configure` | `DiagnosticEvents` (observability.go:19) |
| `PATCH /system/errors/{id}` | `system.configure` | `ReviewDiagnostic` (observability.go:24) |
| `GET /system/errors/{id}/diagnostic` | `system.configure` | `SupportDiagnostic` (observability.go:36) |
| `GET /system/error-policy` | `system.configure` | `diagnosticPolicy` (observability.go:44) → `ConfigureDiagnostics`, `DiagnosticPolicy` |
| `PUT /system/error-policy` | `system.configure` | `diagnosticPolicy` (observability.go:44) → `ConfigureDiagnostics`, `DiagnosticPolicy` |

### Licencias

Registro en `internal/httpapi/license_handlers.go`. 8 combinaciones.

| Método y ruta bajo `/api/v1` | Control de acceso | Manejador u operación |
|---|---|---|
| `GET /license` | `license.manage` | `licenseStatus` (license_handlers.go:36) |
| `POST /license/offline-requests` | `license.manage` | `licenseOffline` (license_handlers.go:75) |
| `POST /license/import` | `license.manage` | `licenseImport` (license_handlers.go:91) |
| `GET /license/artifacts` | `license.manage` | `licenseArtifacts` (license_handlers.go:120) |
| `GET /license/artifacts/{id}` | `license.manage` | `licenseArtifact` (license_handlers.go:128) |
| `POST /license/activate` | `license.manage` | `licenseOnline` (license_handlers.go:52) |
| `POST /license/refresh` | `license.manage` | `licenseOnline` (license_handlers.go:52) |
| `POST /license/deactivate` | `license.manage` | `licenseOnline` (license_handlers.go:52) |

Fuera del prefijo de la API, `GET /health/live` informa de vida del proceso, `/api/` devuelve el error de ruta y `/` entrega el frontend. Los registros están en `internal/httpapi/server.go:104–107,138–141`. Go atiende HEAD mediante los patrones GET.

Total de combinaciones explícitas bajo `/api/v1` auditadas en el registro, **180**.
