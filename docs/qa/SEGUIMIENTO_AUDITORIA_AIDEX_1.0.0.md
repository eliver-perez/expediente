# Seguimiento de la auditoría de AIDEX 1.0.0

| Etapa | Hallazgos | Estado |
|---|---|---|
| 1 de 5 | AID-01, AID-18, AID-19 | Correcciones verificadas en macOS. Pendiente la ejecución nativa en Windows y Ubuntu. |
| 2 de 5 | AID-02, AID-03, AID-04, AID-12, AID-16, AID-17, AID-23, AID-24, AID-25 | Correcciones verificadas en macOS. Pendiente la ejecución nativa en Windows y Ubuntu. |
| 3 de 5 | AID-05, AID-08, AID-13, AID-15, AID-20 | Correcciones verificadas en macOS. Pendiente la ejecución nativa en Windows y Ubuntu. |
| 4 de 5 | AID-06, AID-09, AID-14 | Correcciones verificadas en macOS. HTTP LAN conserva un riesgo residual aceptado. Validación nativa de Windows y Ubuntu pendiente. |
| 5 de 5 | Por incorporar | Pendiente |

La etapa 1 se registró el 7 de diciembre de 2026 en `feature/postgresql` con las correcciones del commit `0eb7cd5`. El informe original de Astra quedó en el commit documental `cc1e5fe` con SHA‑256 `296c069dae07eff68c762fc7bd079790ecece8db996316b8fa75122161a51c4a`. [Informe original de Astra](AUDITORIA_INTEGRAL_AIDEX_1.0.0.md)

## Etapa 1 de 5

Pasaron los 12 casos dirigidos seleccionados y sus subcasos. Se usaron Go 1.27.1, macOS 26.5.2 arm64, PostgreSQL local desechable 18.6 y archivos sintéticos. Las pruebas de sustitución compararon la identidad entregada por el sistema de archivos y el SHA‑256 antes y después del reintento. Se compiló el código y las pruebas de los paquetes `internal/libraries` e `internal/backups` para Windows amd64 y Linux amd64 y arm64. La migración 0002 incorpora registros locales de recuperación y el respaldo portable conserva el esquema 1 de AIDEX 1.0.0.

### AID-01 · Conservación durante la recuperación de materializaciones

**Corrección.** La copia se crea con un nombre exclusivo en `.aidex-staging`, un directorio privado en el volumen de destino. PostgreSQL confirma la identidad del directorio y del parcial antes de escribir su contenido. La publicación verifica identidad, tamaño y SHA‑256, sincroniza el contenido y crea el nombre definitivo con un enlace que rechaza cualquier destino existente. La limpieza revalida el archivo publicado y solo retira un parcial identificado en el registro local. La aprobación también guarda la identidad, el tamaño y el SHA‑256 de la carga privada antes de reemplazar esa identidad en la ficha del documento.

**Archivos modificados.** `db/migrations/0002_local_file_recovery.up.sql`, `internal/libraries/materialization.go`, `internal/libraries/publication.go`, `internal/libraries/publication_{darwin,linux,unix,windows}.go`, `internal/libraries/folder_access_windows.go`, `internal/storage/private_windows.go`, `internal/libraries/private_file_effects.go`, `internal/libraries/file_recovery_test.go` e `internal/libraries/workflow_test.go`.

**Pruebas y resultados.**

- `TestAID01ReplacedPartialAndPrivateSource` pasó en sus tres subcasos. Una biblioteca administrada rechazó un parcial ajeno antes de publicar. Una biblioteca híbrida conservó el archivo definitivo cuando se sustituyó el parcial o la carga privada antes de limpiar. Los archivos sustitutos tenían los mismos bytes que aquellos que desplazaron. Cada sustituto y el archivo de la ruta temporal histórica conservaron su identidad y SHA‑256.
- `TestH5MaterializationFailureRecovery` pasó tras cinco interrupciones, entre la copia verificada y la limpieza. El trabajo recuperado produjo una sola ubicación y un solo evento de aprobación. `TestH5PublicationCollisionAndFrozenNaming` confirmó que el reintento conserva el nombre previsto y el archivo que ya ocupaba el destino. `TestH5LinkedApprovalKeepsOriginalAndApprovalOnExternalChange` comprobó la conservación en la modalidad vinculada.

**Estado.** Corregido y verificado en macOS. Los parciales históricos sin identidad comprobable se conservan. Una operación histórica ya publicada puede continuar si el diario conserva la identidad del definitivo y la verificación de los bytes coincide. Si falta esa evidencia y el destino está ocupado, la operación queda para revisión.

**Validación pendiente.** En Windows, ejecutar los casos de interrupción y sustitución con la cuenta del servicio en NTFS, incluida una raíz compartida con ACL heredadas. En Ubuntu, repetirlos en ext4 y comprobar el registro de identidad de nacimiento del archivo, los permisos del directorio y la sincronización tras un reinicio.

### AID-18 · Reintento de restauración con archivos parciales

**Corrección.** La restauración completa usa la misma publicación por identidad para documentos administrados y cargas privadas. Un reintento puede descartar y volver a copiar su propio parcial incompleto. Para reutilizar un definitivo debe coincidir la identidad registrada y deben verificarse sus bytes. El reintento comprueba el espacio para las nuevas copias. Antes de importar los datos lógicos se vuelven a comprobar identidad, tamaño y SHA‑256 de las copias publicadas. La carga privada restaurada recibe su identidad local.

**Archivos modificados.** `internal/backups/restore.go`, `internal/backups/import.go`, `internal/backups/service.go`, `internal/backups/restore_partial_test.go`, `internal/backups/backup_test.go` y la migración y las funciones de publicación compartidas con AID-01.

**Pruebas y resultados.**

- `TestAID18InterruptedEntryAndIdenticalForeignFiles` pasó para documentos y cargas privadas. Se interrumpió cada copia tras siete bytes. El reintento conservó el parcial sustituido, recuperó el parcial propio y mantuvo la identidad del definitivo al repetir la publicación. Un definitivo ajeno con el mismo SHA‑256 se conservó y se notificó como colisión.
- `TestRestoreCollisionLeavesOriginalAndLogicalStateUntouchedUntilRetry` pasó con una colisión inicial y un rollback posterior de PostgreSQL. Después del rollback se reutilizó la copia publicada con la misma identidad y SHA‑256. Se conservaron el original de origen y el archivo ajeno del destino. `TestBasicAndFullTransferNeverMoveLicenseOrOriginals` verificó las transferencias lógica y completa, incluida una carga privada.

**Estado.** Corregido y verificado en macOS. Un definitivo creado antes de la corrección sin identidad registrada se conserva como colisión. Para reanudar ese caso se puede seleccionar otro destino compatible o apartar la entrada tras identificarla. La restauración completa requiere un destino que permita comprobar la identidad de los archivos, aislar el parcial y publicar mediante enlace sin reemplazo.

**Validación pendiente.** En Windows, verificar el enlace sin reemplazo y el reintento con el servicio en NTFS. En Ubuntu, comprobar la recuperación tras un corte en ext4 y la sincronización del directorio. En ambos sistemas quedan pendientes los casos nativos de colisión con el mismo contenido y rollback después de publicar.

### AID-19 · Consistencia de PostgreSQL y las operaciones sobre disco

**Corrección.** La caducidad de cargas privadas y la expulsión de caché registran el estado y la intención de limpieza en la misma transacción. La retirada física se ejecuta después del commit. El trabajador reconcilia la intención si un corte deja el archivo pendiente de retirar o deja pendiente el registro de una retirada ya realizada. Una identidad o un contenido distinto conserva el archivo y registra el diagnóstico. La vista previa se sincroniza y enlaza tras registrar su identidad. Solo se ofrece cuando PostgreSQL confirma el estado `ready`. La repetición de esa transacción reutiliza la salida física. Al reiniciar, el trabajador vuelve a encolar las conversiones interrumpidas y reconcilia las salidas identificadas. Los archivos históricos de caché y los residuos del conversor sin evidencia se conservan.

**Archivos modificados.** `db/migrations/0002_local_file_recovery.up.sql`, `internal/libraries/managed_integrity.go`, `internal/libraries/private_file_effects.go`, `internal/libraries/preview_settings.go`, `internal/libraries/preview_worker.go`, `internal/libraries/preview_work.go`, `internal/libraries/file_recovery_test.go` e `internal/backups/import.go`.

**Pruebas y resultados.**

- `TestAID19RetentionCommitAndReconciliation` pasó con un fallo en el commit anterior a la retirada y con otro posterior a ella. El primero conservó la identidad y el SHA‑256 de la carga. El segundo conservó la intención para que el reinicio completara el registro. Una carga ajena con el mismo SHA‑256 se conservó. `TestH5ReviewAssignmentDecisionsAndRetention` confirmó los plazos de retención y los permisos existentes.
- `TestAID19PreviewPublicationEvictionAndRetry` pasó con rollback de publicación, reinicio, repetición real de PostgreSQL con SQLSTATE `40001` y rollback de expulsión. Hubo una sola conversión para dos intentos del commit. Se conservaron la carga original, una entrada de caché sustituida y un archivo ajeno dentro de un directorio con el prefijo histórico de las vistas previas. `TestPreviewOnDemandReuseClearAndPrivateAccess` y `TestPreviewLRUExpiryAndClearDuringGeneration` verificaron permisos, apertura, expulsión y limpieza durante una conversión.

**Estado.** Corregido y verificado en macOS.

**Validación pendiente.** En Windows, ejecutar los fallos de commit, reinicio y expulsión con un archivo de caché abierto en NTFS. En Ubuntu, repetir los casos de retención y caché, incluida la sincronización posterior a la retirada física. En ambos queda pendiente ejecutar de forma nativa la repetición con SQLSTATE `40001`.

## Etapa 2 de 5

Validación del 10 de diciembre de 2026 en macOS arm64 con Go 1.27.1, PostgreSQL desechable 18.6 y datos sintéticos. Pasaron 22 casos dirigidos y sus subcasos, incluidas las regresiones de AID-01, AID-18 y AID-19. Pasaron la comprobación de tipos de la interfaz y la compilación cruzada para Windows amd64 y Linux amd64 y arm64. Los paquetes producidos usan el formato portable 1 y el esquema PostgreSQL de la etapa 1. Las correcciones quedaron en los commits `d040b11` y `484b2d8`. La prueba ZIP64 quedó en `b39e4c6`.

### AID-02 · Autorización vigente para restaurar

**Corrección.** La confirmación, la aplicación al reiniciar y la transacción de importación consultan la cuenta del administrador en el destino. Se exige que esté habilitada, conserve el rol de administrador de instalación y tenga el permiso efectivo de restaurar. La transacción bloquea las filas que respaldan esa autorización antes de obtener la credencial usada para el acceso de recuperación.

**Archivos.** `internal/backups/{authorization,restore,import,audit_stage2_test}.go`.

**Pruebas y resultado.** `TestAID02RestoreAuthorityRevalidated` comprobó una cuenta deshabilitada, un rol retirado, un permiso revocado y un administrador vigente. Las denegaciones dejaron intactos el destino y los usuarios. La comprobación dentro de la transacción rechazó los tres casos revocados.

**Estado.** Corregido y verificado en macOS. En Windows y Ubuntu queda pendiente repetir la restauración programada y la revocación antes de reiniciar la cuenta del servicio.

### AID-03 · Capacidad compatible del respaldo portable

**Corrección.** El lector y el escritor del formato 1 comparten límites de paquete, expansión, inventario, manifiesto y tamaño de línea. Un respaldo pasa por el lector de producción, la comprobación de integridad y la importación de prueba en PostgreSQL antes de aparecer como completo. La verificación de un respaldo cifrado autentica el contenido sellado y lo contrasta con el ZIP generado. El historial de operaciones entrega un resumen sin repetir el inventario en cada consulta. La restauración completa publica hasta cuatro copias en paralelo y registra el avance según los archivos recuperados. El lector admite manifiestos históricos del formato 1 mayores de 4 MiB dentro de los límites actuales.

**Archivos.** `internal/backups/{archive,service,inspect,import,recovery,restore,audit_stage2_test,zip64_test}.go`, `internal/libraries/publication.go` y `go.mod`.

**Pruebas y resultado.** `TestAID03LargeRootInventoryRemainsRestorable` completó la generación, la inspección y la restauración con un manifiesto de 4 891 302 bytes, 4 001 raíces y dos archivos físicos. `TestAID03LargeManifestGenerationInspectionAndRestore` completó la generación, la inspección y la restauración de 32 002 archivos físicos con un manifiesto de 4 553 558 bytes en 9 minutos y 25 segundos. Se verificó la publicación paralela con el detector de carreras de Go en el caso de las 4 001 raíces. `TestAID03ZIP64InventoryCapacity` verificó 65 537 entradas en un solo ZIP64. La transferencia cifrada de tamaño menor se verificó con `TestBasicAndFullTransferNeverMoveLicenseOrOriginals`.

**Estado.** Corrección aplicada al formato portable de AIDEX 1.0.0. En Windows y Ubuntu queda pendiente ejecutar ambos perfiles de inventario, incluido el caso de escala con `AIDEX_TEST_LARGE_BACKUP=1` y un plazo de prueba apropiado para las escrituras sincronizadas.

### AID-04 · Correspondencia con la versión documental

**Corrección.** Cada entrada administrada debe referirse a un documento vigente con ubicación administrada y corresponder al tamaño y SHA‑256 de su versión corriente. Las cargas privadas deben coincidir también con su ficha de carga. El restaurador vuelve a validar el contenido y la identidad local de los archivos publicados antes de importar.

**Archivos.** `internal/backups/{restore,inspect,import,backup_test,audit_stage2_test}.go`.

**Pruebas y resultado.** `TestAID04RestorationBindsDocumentAndUploadVersions` rechazó dos ZIP que pasaban la verificación interna del manifiesto. Uno indicaba un tamaño lógico incorrecto y el otro asociaba la carga privada con un SHA‑256 lógico distinto. El paquete correcto pasó.

**Estado.** Corregido y verificado en macOS. En Windows y Ubuntu queda pendiente repetir las comprobaciones tras la publicación en NTFS y ext4.

### AID-12 · Separación de raíces entre bibliotecas

**Corrección.** La confirmación y la aplicación resuelven el conjunto de raíces, incluidas las rutas sin reasignar y las proyectadas dentro del nuevo destino administrado. Se comprueban las rutas canónicas, sus identidades y las de sus directorios ascendientes. Un solapamiento entre bibliotecas detiene la restauración antes de publicar documentos.

**Archivos.** `internal/backups/{restore,restore_roots,audit_stage2_test}.go`.

**Pruebas y resultado.** `TestAID12RestorePreflightRejectsOverlapAndAliases` aceptó raíces disjuntas y rechazó una raíz anidada y dos referencias al mismo directorio. `TestBasicRestoreMapsAndVerifiesPhysicalReferences` comprobó el recorrido completo de una reasignación válida.

**Estado.** Corregido y verificado en macOS. Queda pendiente repetir el aislamiento con alias nativos de NTFS y montajes de Ubuntu.

### AID-16 · Auditoría de respaldos y transferencias

**Corrección.** La generación, recepción, confirmación y descarga registran la identidad de la solicitud, su procedencia observada y el agente del cliente. Un fallo de auditoría impide iniciar la generación o entregar el respaldo. La descarga distingue autorización, inicio y resultado. Si falla el registro del resultado después de la transferencia, el servicio conserva un diario local para conciliarlo al reiniciar. Los estados de generación e inspección incluyen su evento durable de éxito antes de ofrecer el resultado.

**Archivos.** `internal/backups/{events,download,service,inspect,restore,import}.go` e `internal/httpapi/{backups,backup_audit_test}.go`.

**Pruebas y resultado.** `TestAID16BackupAuditingIsRequiredAndCorrelated` forzó errores de PostgreSQL en generación y descarga. La descarga bloqueada entregó cero bytes del paquete. El resultado de una transferencia se recuperó tras reiniciar y mantuvo el identificador y la IP de la solicitud original.

**Estado.** Corregido y verificado en macOS. En Windows y Ubuntu queda pendiente repetir la recuperación del diario y la correlación de solicitudes LAN en una instancia nativa.

### AID-17 · Recuperación de temporales de inspección

**Corrección.** La intención queda registrada antes de crear datos. El archivo recibido y la copia descifrada tienen nombres exclusivos e identidades registradas antes de escribir sus bytes. El reinicio reconcilia inspecciones incompletas, temporales de una restauración ya confirmada y esquemas de prueba asociados. Las inspecciones válidas permanecen disponibles. Las entradas históricas sin identidad comprobable y los archivos sustitutos se conservan para revisión.

**Archivos.** `internal/backups/{staging,inspect,service,restore,audit_stage2_test}.go`, `internal/libraries/restore_identity.go` e `internal/storage/{database,space_unix,space_windows}.go`.

**Pruebas y resultado.** `TestAID17RestartsCleanOnlyIdentifiedInspectionFiles` simuló cortes durante la recepción y la inspección, reconoció un commit ya aplicado con la licencia inactiva en el destino, retiró el esquema temporal y conservó una inspección válida y los archivos ajenos.

**Estado.** Corregido y verificado en macOS. En Windows y Ubuntu quedan pendientes las comprobaciones con cortes reales del proceso, sincronización y ACL bajo la cuenta del servicio.

### AID-23 · Transferencias HTTP e inspección prolongada

**Corrección.** La carga y descarga tienen plazos de inactividad que se renuevan al transferir bytes y un límite total de 72 horas. La recepción por `POST /api/v1/restores/inspect` devuelve HTTP 202 y el identificador tras guardar el paquete. El trabajador valida en segundo plano. La interfaz consulta el historial para continuar, cancelar o descartar la inspección. La aplicación de una restauración confirmada sigue ocurriendo al reiniciar, con las etapas guardadas en el historial.

**Archivos.** `internal/httpapi/{backups,backup_audit_test}.go`, `internal/backups/{inspect,service,download}.go` y `web/src/{Backups.tsx,api.ts}`.

**Pruebas y resultado.** `TestAID23SlowTransferAndAsynchronousInspection` usó un servidor HTTP real con plazos generales inferiores a las pausas de carga y descarga. Ambas transferencias terminaron. El cliente recibió el estado de inspección, consultó su resultado y descartó la vista previa.

**Estado.** Corregido y verificado en macOS. En Windows y Ubuntu queda pendiente probar una transferencia lenta por LAN y los plazos del proxy cuando exista.

### AID-24 · Espacio necesario por volumen

**Corrección.** La inspección contabiliza la recepción, el espacio simultáneo de descifrado y la expansión estimada de PostgreSQL, incluidos índices y WAL. El servicio limita a una las generaciones o inspecciones simultáneas y comprueba el espacio mientras escribe. La restauración suma los archivos administrados, las cargas privadas y el crecimiento lógico por volumen. Guarda el punto de recuperación y revalida el espacio antes de publicar. El cálculo descuenta definitivos y parciales propios comprobados por identidad durante un reintento. Las comprobaciones reflejan el espacio observado, con margen para la asignación en disco.

**Archivos.** `internal/backups/{space,inspect,restore,service,recovery,import,audit_stage2_test,restore_partial_test}.go`, `internal/libraries/publication.go` e `internal/storage/{space_unix,space_windows}.go`.

**Pruebas y resultado.** `TestAID24SpaceByVolumeBeforePublication` simuló un volumen de cargas lleno con espacio suficiente en el destino de los documentos. La restauración se detuvo antes de publicar. Se comprobó la suma de dos asignaciones en un mismo volumen, el espacio de PostgreSQL y la coexistencia del temporal cifrado y su copia de trabajo. La regresión `TestAID18InterruptedEntryAndIdenticalForeignFiles` acreditó espacio solo al parcial cuya identidad constaba en el registro.

**Estado.** Corregido y verificado en macOS con volúmenes simulados. En Windows y Ubuntu queda pendiente repetir con volúmenes locales separados y cuotas reales.

### AID-25 · Órdenes de eliminación procedentes de otro equipo

**Corrección.** La importación convierte los planes del origen en registros históricos bloqueados para ejecución o reintento. Las órdenes concluidas conservan su evidencia y la limpieza asociada queda en revisión. Una nueva eliminación requiere generar y confirmar un nuevo plan local.

**Archivos.** `internal/backups/{import,audit_stage2_test}.go` e `internal/libraries/deletion.go`.

**Pruebas y resultado.** `TestAID25PortableDeletionEvidenceCannotRun` restauró órdenes pendientes, en ejecución, fallidas, sin confirmar y concluidas. Arrancó el trabajador y comprobó la conservación de los documentos y su evidencia.

**Estado.** Corregido y verificado en macOS. En Windows y Ubuntu queda pendiente repetir el arranque nativo con órdenes históricas y validar la confirmación de un plan nuevo.

## Etapa 3 de 5

Validación del 11 de diciembre de 2026 en macOS arm64 con Go 1.27.1, PostgreSQL desechable 18.6, Chrome y datos sintéticos. Pasaron 32 casos dirigidos en modo de desarrollo, tres en modo de producción, dos en Chrome y la compilación de la interfaz con comprobación de tipos. Las licencias de prueba se firmaron localmente o se emitieron en el simulador HTTPS local. Las correcciones se registraron en `3233adc` y la versión de AIDEX sigue siendo 1.0.0. La compilación cruzada cubrió Windows amd64 y Linux amd64 y arm64. El SHA‑256 del informe original de Astra sigue siendo `296c069dae07eff68c762fc7bd079790ecece8db996316b8fa75122161a51c4a`.

### AID-05 · Auditoría global y ámbitos

**Corrección.** `audit.read_global` abre el historial de todas las bibliotecas, incluidas las búsquedas sobre varias bibliotecas. El auditor de biblioteca debe tener `audit.read_library` y, para ver las consultas exactas, `audit.search_details` en cada biblioteca consultada. Los listados, detalles, opciones de filtro y consultas de búsqueda comparten esa autorización. Los campos de ruta y los filtros sobre rutas respetan `storage.view_paths`. La consulta y descarga de documentos conservan sus propios permisos.

**Archivos modificados.** `internal/audit/search_scope.go`, `internal/httpapi/{audit_view,lists,audit_stage3_test}.go`, `internal/libraries/search_audit.go`, `docs/PERMISSIONS.md` y `SECURITY.md`.

**Pruebas y resultados.** Pasaron `TestAID05AuditScopeAndPhysicalPathsAreIndependent`, `TestIndependentGlobalAuditorsAndExistingAssignments` y `TestExactSearchAuditExistingDetailsAndZeroMatches`. Se comprobaron un auditor global sin membresías, un auditor de biblioteca con uno y con dos ámbitos, búsquedas mixtas, filtros, detalles, rutas ocultas y reveladas según permiso, y descarga documental denegada al auditor sin acceso.

**Estado.** Corregido y verificado en macOS.

**Validación pendiente.** En Windows y Ubuntu queda pendiente repetir la visualización de rutas del sistema y la autorización de listados, detalles y filtros con PostgreSQL nativo.

### AID-08 · Suspensión documental al terminar la tolerancia

**Corrección.** El backend clasifica las rutas HTTP por finalidad y aplica la política de licencia antes de atenderlas. El límite de tolerancia es exclusivo. A partir del instante final quedan suspendidas las consultas y modificaciones documentales. La administración esencial y la exportación autorizada permanecen disponibles. La restauración verifica la licencia antes de preparar archivos, al entrar en la transacción y antes de confirmar. Los trabajos pendientes obedecen la vigencia y mantienen sus datos para reanudar tras una renovación. Las conciliaciones de operaciones ya confirmadas se realizan con la evidencia de identidad registrada. El contrato integrado de licencia se actualizó a `1.0-borrador-2026-12-11` y exige aceptar el texto actualizado.

**Archivos modificados.** `internal/licensing/{client,policy,availability_test,contract_test}.go`, `internal/httpapi/{server,library_handlers,organization_handlers,workflow_handlers,observability,license_handlers,backups,eula,server_test,audit_stage3_test}.go`, `internal/httpapi/eula-draft.txt`, `internal/backups/{restore,import,audit_stage2_test,audit_stage3_test}.go`, `internal/libraries/{license,managed_integrity,materialization,preview_worker,license_test,reindex_test}.go`, `web/src/{App,Backups,License}.tsx`, `web/src/{api,libraryTypes}.ts` y `web/tests/license.spec.ts`. Se actualizaron `AIDEX_CLUF_v1.0_BORRADOR.md`, `LICENSE_CONTRACT.md`, `LICENSE_CONTRACT-SERVER.md`, `README.md`, `SECURITY.md` y `docs/{H6,PRODUCCION,UI}.md`.

**Pruebas y resultados.** Pasaron los límites exactos de vigencia y tolerancia, la regresión de reloj, la renovación firmada, la perpetua desconectada y la revocación firmada del simulador. `TestAID08HTTPSubscriptionExpiryRecoveryAndBackup` comprobó la suspensión documental, la revocación de sesiones y la generación y descarga de un respaldo con licencia vencida. `TestAID08ScheduledRestoreWaitsForLicenseAndRechecksBeforeCommit` verificó espera antes de aplicar, rollback al vencer durante la transacción, reanudación tras renovar e identidad y SHA‑256 del original. `TestAID08ExpiredSubscriptionSuspendsDocumentsAndRenewalPreservesIndex` comprobó bloqueo de descargas, cargas, clasificación, verificación, extracción y vistas previas, y conservación del original y del estado indexado al renovar. Pasaron las pruebas del contrato en compilación de producción, de pausa y reanudación de trabajos, y el recorrido de Chrome de activación, recuperación, suspensión y reactivación.

**Estado.** Corregido y verificado en macOS.

**Validación pendiente.** En Windows y Ubuntu queda pendiente comprobar con las cuentas del servicio la renovación fuera de línea, la pausa y reanudación de trabajadores y la restauración que queda pendiente al terminar la tolerancia.

#### Matriz de licencia

Todas las operaciones requieren los permisos correspondientes. La aceptación del CLUF se aplica según la ruta. Las columnas administrativas no habilitan acceso ordinario a documentos.

| Estado | Consulta, búsqueda, vista y descarga documental | Cargas, cambios, administración de bibliotecas e indexación | Verificación de integridad | Restauración | Generar y descargar respaldos | Sesión, licencia y seguridad de cuentas |
|---|---|---|---|---|---|---|
| Perpetua activa, incluso sin Internet | Sí | Sí | Sí | Sí | Sí | Sí |
| Suscripción activa, `ahora < expires_at` | Sí | Sí | Sí | Sí | Sí | Sí |
| Suscripción en tolerancia, `expires_at ≤ ahora < expires_at + 15 días` | Sí | Sí | Sí | Sí | Sí | Sí |
| Suscripción con tolerancia agotada, `ahora ≥ expires_at + 15 días` | Bloqueada | Bloqueadas | Bloqueada | Bloqueada | Sí | Sí |
| Revocación comprobada dentro de la vigencia temporal o tolerancia | Sí, acceso residual | Bloqueadas | Sí | Bloqueada | Sí | Sí |
| Sin activar, inválida o desactivada | Bloqueada | Bloqueadas | Bloqueada | Bloqueada | Sí | Sí |

La fila de suspensión también aplica a una suscripción revocada que agotó su tolerancia. Las funciones de seguridad incluyen inicio y cierre de sesión, cambio de contraseña, gestión de cuentas y revocación de accesos. La reconciliación técnica de operaciones ya confirmadas puede completar su registro y retirar temporales identificados en cualquier estado. El modo de desarrollo habilita la licencia de prueba de la compilación de desarrollo.

### AID-13 · Autorización de eliminaciones diferidas

**Corrección.** El trabajador comprueba que la cuenta que confirmó el plan siga habilitada, conserve los permisos efectivos y disponga de una licencia que autorice la operación. Se revalida dentro de la transacción de PostgreSQL y se bloquean las filas que respaldan la autorización. El estado y la causa quedan en auditoría. El reintento de un plan no ejecutado exige que la cuenta original vuelva a tener autorización vigente. Otro operador autorizado debe confirmar un plan nuevo. La conciliación posterior al commit sigue su diario de limpieza. Los planes históricos importados siguen sujetos a `RESTORE_REPLAN_REQUIRED`.

**Archivos modificados.** `internal/libraries/{deletion,lifecycle_test,audit_stage3_test}.go`, `internal/httpapi/lifecycle.go`, `internal/licensing/policy.go` y `web/src/Lifecycle.tsx`.

**Pruebas y resultados.** `TestAID13DeferredDeletionRevalidatesAuthorityAndProtectsOriginal` rechazó cuenta deshabilitada, falta de permiso global, revocación de un permiso de raíz después de que el trabajador tomó la orden y suscripción vencida. Comprobó la causa en el historial, el reintento tras renovar y la ejecución autorizada tras cerrar la sesión del navegador. Las comparaciones de identidad y SHA‑256 confirmaron la conservación del original. Pasaron las regresiones `TestAID25PortableDeletionEvidenceCannotRun`, `TestLifecycleConcurrentDeletionAndTransactionRollback` y `TestLifecycleCleanupRecoveryAndUnsafeFiles`.

**Estado.** Corregido y verificado en macOS.

**Validación pendiente.** En Windows y Ubuntu queda pendiente repetir el reintento y la limpieza con la cuenta del servicio. En ambos se debe comprobar la conservación de los originales por identidad y SHA‑256.

### AID-15 · Consultas pasivas y vencimiento de sesión

**Corrección.** La autenticación HTTP consulta la sesión sin alterar la última actividad. La interfaz notifica interacciones de puntero y teclado verificadas por el navegador a un endpoint con CSRF. Las consultas periódicas, el foco de ventana y el seguimiento de trabajos quedan pasivos. Se conservan la sesión única, el vencimiento absoluto y la revocación. La ruta directa de Respaldos carga la pantalla tanto al abrirla en otra pestaña como al recargar.

**Archivos modificados.** `internal/identity/service.go`, `internal/httpapi/{server,audit_stage3_test}.go`, `internal/e2eserver/main.go`, `web/src/App.tsx`, `web/tests/session-idle.spec.ts` y `docs/UI.md`.

**Pruebas y resultados.** `TestAID15PassiveHTTPPollingAndTrustedActivity` comprobó consultas de sesión, Licencia, Respaldos, notificaciones e indicadores, actividad explícita con CSRF y límites exactos de inactividad y vencimiento absoluto. Pasaron las regresiones de reemplazo de sesión y cambio de contraseña. En Chrome dos pestañas simultáneas de Licencia y Respaldos siguieron consultando y volvieron al inicio de sesión al terminar un minuto de inactividad. El registro de red confirmó cero peticiones de actividad generadas por las consultas automáticas.

**Estado.** Corregido y verificado en macOS.

**Validación pendiente.** En Windows y Ubuntu queda pendiente repetir la prueba de navegador con ambas pantallas abiertas y comprobar la actividad al interactuar por teclado y puntero.

### AID-20 · Visibilidad de bibliotecas archivadas

**Corrección.** Las notificaciones pendientes, su confirmación y las consultas de duplicados comparten los requisitos de biblioteca activa, membresía, permiso y visibilidad documental. Los conteos y la lista de duplicados usan la misma selección. El Dashboard omite las vistas previas en cola de bibliotecas archivadas y el archivado o la restauración invalida la caché de agregados y de bibliotecas del Dashboard. Las membresías y el historial se preservan.

**Archivos modificados.** `internal/libraries/{document_visibility,documents,duplicates,dashboard,service,lifecycle,audit_stage3_test}.go`.

**Pruebas y resultados.** `TestAID20ArchivedLibrariesLeaveOperationalViewsUntilRestored` comprobó notificaciones, confirmación, listados y conteos de duplicados, detalle, cachés del Dashboard y vistas previas en cola antes y después de archivar y restaurar. Se verificaron las membresías, la evidencia de auditoría y la identidad y SHA‑256 de los dos archivos sintéticos originales.

**Estado.** Corregido y verificado en macOS.

**Validación pendiente.** En Windows y Ubuntu queda pendiente repetir el ciclo de archivado y restauración sobre una raíz vinculada con PostgreSQL nativo.

Las regresiones dirigidas de AID-01, AID-18 y AID-19 incluyeron sustitución de parciales, reintento y reconciliación después de rollback. La prueba de transferencia básica y completa comprobó la conservación de originales y el aislamiento de la licencia de origen. También pasaron las regresiones de auditoría de generación y descarga de respaldos (AID-16) y de transferencia lenta e inspección asíncrona (AID-23).

## Etapa 4 de 5

Validación dirigida del 11 de diciembre de 2026 sobre `feature/postgresql`, desde `2da794c`, con AIDEX 1.0.0, Go 1.27.1, macOS 26.5.2 arm64 y PostgreSQL 18.6 desechable. Las correcciones de captura están en `bf2352f` y las de selección local y TLS en `01dd448`. Las conexiones TLS usaron certificados de prueba y almacenes de raíces en memoria. Se conservó el SHA-256 del informe de Astra registrado al principio de este documento.

### AID-06 · Selección local de LibreOffice

**Corrección.** La consola local guarda `preview_converter` en el archivo privado de la instalación bajo el bloqueo exclusivo del servicio. Los Centros de Control de macOS y Windows ofrecen la selección con el servicio detenido y autorización administrativa. La API rechaza el campo histórico `converter_path`. El diagnóstico web informa de disponibilidad y generación. El trabajador y el lector de caché emplean la selección local, incluida la detección automática.

La procedencia admitida es una instalación de LibreOffice en los directorios de software del sistema. AIDEX comprueba el lanzador y sus antecesores cada vez que lo resuelve. En Unix verifica ejecutabilidad, propietario root y permisos de escritura. En macOS admite el grupo administrativo en Aplicaciones y comprueba las ACL extendidas. En Windows obtiene Program Files del sistema y comprueba propietario, DACL y puntos de reanálisis. La instalación del paquete y la autenticación de su proveedor corresponden al administrador del host. En la [guía de instalación](../../INSTALL.md) figuran las ubicaciones admitidas.

La exportación escribe vacío el campo histórico y el importador también lo vacía al leer copias anteriores. Así se conserva la compatibilidad del encabezado de la tabla portable. La lectura ordinaria de PostgreSQL ignora cualquier ruta histórica.

**Pruebas.** `TestAID06LocalConverterCommand` comprobó el bloqueo con el servicio activo, el rechazo de una ubicación ajena, la conservación de la selección previa y la activación de la detección automática. `TestAID06TrustedInstallationAndSelection` ejercitó la política de propiedad y permisos con un ejecutable del sistema en una lista de prueba y rechazó una ruta de usuario y un enlace. `TestAID06WebCannotSelectConverter` rechazó la selección incluso con sesión de administrador y CSRF válido. `TestAID06OfficePreviewPipeline` verificó en DOCX y XLSX los filtros, el perfil privado, el PDF publicado y la conservación del original con un proceso controlado. Pasaron las regresiones de cancelación, invalidación de caché y el recorrido de vistas previas en Chrome. Este equipo carecía de LibreOffice instalado en una ubicación autorizada. La conversión con el binario del proveedor queda pendiente.

**Estado.** Corregido en el límite entre la web y el host. Las instalaciones históricas con una ruta personalizada deben seleccionar localmente un paquete protegido o utilizar la detección automática.

**Archivos.** `cmd/gestor-documental/{main,main_test}.go`, `cmd/aidex-launcher/main_windows.go`, `internal/config/config.go`, `internal/previews/{converter,converter_test,program,program_unix,program_unix_test,program_windows}.go`, `internal/storage/{acl_darwin,acl_linux}.go`, `internal/libraries/{preview_settings,preview_worker,advanced_settings,previews_test}.go`, `internal/httpapi/audit_stage4_test.go`, `internal/backups/{service,import,backup_test,audit_stage4_test}.go`, `packaging/macos/{ControlCenter.swift,manage.sh}`, `packaging/windows/control-center.ps1`, `web/src/PreviewSettings.tsx`, `web/tests/previews.spec.ts` e `INSTALL.md`.

### AID-09 · HTTPS para la LAN y decisión sobre HTTP

**Decisión y riesgo residual aceptado.** El producto conserva el acceso local HTTP y la modalidad explícita HTTP LAN. En esta última, quien pueda observar o alterar el tráfico puede obtener credenciales, sesiones o documentos. El firewall y los controles de aplicación mantienen su función, mientras el transporte continúa sin cifrar. La decisión funcional de esta etapa añade HTTPS administrado y conserva HTTPS personalizado. En los ajustes de red se recomienda HTTPS de forma discreta.

**Identidad y ciclo de vida.** La preparación explícita crea una CA exclusiva mediante la biblioteca estándar de Go y permite instalar la raíz antes del cambio de protocolo. La CA y el servidor tienen claves ECDSA P-256 independientes y números de serie aleatorios positivos. La raíz es autofirmada, con uso de firma de certificados y longitud de ruta cero. El certificado final tiene firma digital, uso de servidor TLS y SAN con las IPv4 admitidas, loopback, localhost, el nombre válido del equipo y los alias DNS autorizados localmente. AIDEX construye las solicitudes de emisión a partir de estos datos internos.

Se mantienen los 10 años de la CA, los 365 días de vigencia total de la hoja y los 30 días de anticipación. El inicio de vigencia incorpora cinco minutos de margen y la hoja termina como máximo al vencer su CA. Los límites del CA/Browser Forum regulan raíces de confianza pública. Apple distingue expresamente las raíces añadidas por el administrador. Esta instalación distribuye su propia raíz y utiliza nombres en SAN y autenticación de servidor. [CA/Browser Forum](https://cabforum.org/working-groups/server/baseline-requirements/requirements/) · [Apple](https://support.apple.com/en-us/102028)

El servicio comprueba el certificado al iniciar y cada minuto mientras sirve HTTPS administrado. Si cambia el conjunto de nombres o IP o se alcanza el plazo de renovación, emite una nueva hoja y sustituye el certificado de las nuevas conexiones en memoria. La CA se conserva. Si falla una renovación, se informa en el estado y el listener admite el último certificado cargado mientras siga vigente. Cada negociación comprueba la vigencia de la hoja.

**Almacenamiento y recuperación.** `state_directory/network-tls/authority.pem` y `server.pem` contienen pares privados. Cada publicación usa un temporal protegido, sincronización y renombrado. Los modos Unix son 0700 para el directorio y 0600 para los archivos. En Windows se aplican DACL protegidas al servicio, SYSTEM y administradores de la instalación empaquetada. La huella SHA-256 DER queda fijada en `managed_ca_sha256` en la configuración local. La copia pública `AIDEX-CA.crt` sirve para comprobaciones de administración y la descarga HTTP se construye a partir del certificado público. Los respaldos portables solo recorren las tablas y documentos autorizados.

Actualizar o reinstalar conservando estado y configuración preserva la confianza. Una autoridad faltante, ilegible, caducada o distinta de la huella registrada requiere intervención. La recuperación administrativa permite volver explícitamente a loopback, restaurar la identidad original desde custodia local o sustituir la raíz y redistribuir confianza. El procedimiento incluye retirar la confianza antigua en los equipos clientes. [Recuperación de red e identidad](../../INSTALL.md#recuperación-de-red-e-identidad)

**Aplicación y clientes.** El cambio valida los pares TLS, su vigencia y sus nombres antes de publicar la nueva configuración. En un perfil de proxy, el servidor comprueba la conexión HTTPS del proxy y un intercambio que debe llegar al socket candidato desde un CIDR autorizado con el Host y protocolo previstos. Si falla la apertura, la prueba del proxy o la escritura de configuración, la vía de recuperación conserva la modalidad anterior. Un fallo al iniciar HTTPS administrado exige recuperación local. Los clientes descargan un único certificado PEM público. El modal integrado explica autorización, verificación independiente de la huella, instalación, prueba y retirada de la confianza en Windows, macOS, Ubuntu y navegadores con almacén propio.

**Pruebas.**

- `TestAID09ManagedLifecycle` verificó dos CA distintas, reinicio conservando raíz y hoja, conexiones TLS a IP y DNS con cadena válida, renovación en el umbral exacto y cambio simulado de interfaz. Una conexión nueva por la misma escucha validó la IP y el nombre renovados con la raíz original.
- `TestAID09CustomPreflightAndRollback`, `TestAID09DamagedAuthority` y `TestAID09RejectsClientOnlyCertificate` cubrieron las cuatro modalidades, clave incompatible, nombre incorrecto, caducidad, uso de cliente, CA dañada y recuperación explícita a local. La prueba de fallo de persistencia comprobó el listener y el archivo originales. `TestAID09ProxyPreflightUsesActualCandidate` ejercitó un proxy TLS real, la ruta al puerto candidato y el rechazo por CIDR o raíz de confianza.
- `TestAID09RealTLSBoundaryAndPublicDownload` comprobó acceso HTTPS con un almacén en memoria, sesión con cookie Secure, HttpOnly y SameSite, rechazo de Host y Origin ajenos, CSRF y descarga autenticada de un solo bloque CERTIFICATE. También pasó el control de cookies tras un proxy explícito y la comprobación del puerto predeterminado.
- `TestBasicAndFullTransferNeverMoveLicenseOrOriginals` restauró un respaldo básico y uno completo entre instalaciones con identidades TLS y rutas locales distintas. Inspeccionó cada entrada descomprimida para detectar claves, certificados, huella y rutas del origen, y comparó byte a byte las claves y configuración del destino. `TestAID06LegacyPortableSelectionIsDiscarded` comprobó la normalización de una fila histórica con ruta.
- Chrome completó tres recorridos en `network.spec.ts` y `previews.spec.ts`, incluidos acceso LAN desde otra dirección local, las cuatro opciones, la preparación de la CA, enlace de descarga, tres pestañas, cierre por teclado y ancho móvil. TypeScript/Vite compiló la interfaz y Swift comprobó los tipos del Centro de Control.

**Estado.** Implementado y verificado en macOS con el riesgo residual de HTTP LAN aceptado. La actualización de direcciones operativas puede tardar hasta el siguiente ciclo de comprobación. La raíz privada requiere custodia administrativa y su sustitución requiere redistribuir confianza.

**Archivos.** `internal/config/config.go`, `internal/network/{certificates,certificates_test,diagnostic,health,interfaces,key_permissions_unix,key_permissions_windows,port,proxy_preflight,proxy_preflight_test,service}.go`, `internal/httpapi/{network_settings,server,audit_stage4_test}.go`, `cmd/gestor-documental/main.go`, `packaging/macos/installer-common.sh`, `packaging/ubuntu/{aidex-admin,aidex-port,postinst}`, `packaging/windows/manage.ps1`, `web/src/{NetworkSettings.tsx,CertificateInstructions.tsx,styles.css}`, `web/tests/network.spec.ts`, las pruebas de transferencia indicadas en AID-06, `INSTALL.md` y `SECURITY.md`.

### AID-14 · Captura acotada de procesos

**Corrección.** Las dos rutas usan un escritor con buffer privado. `Write` guarda el prefijo permitido, registra el exceso y sigue consumiendo ambos pipes hasta que termina el proceso. El extractor y el diagnóstico convierten el exceso en error. Se mantienen los presupuestos originales, el contexto, la cancelación, la supervisión de procesos y los límites de concurrencia.

**Pruebas.** `TestAID14CopyPaths` utilizó fuentes con y sin `WriterTo` y comprobó que el destino carece de `ReaderFrom`. `TestAID14ProcessPipes` escribió 8 MiB por cada pipe y comprobó salida normal del hijo, drenaje y retención de 32 KiB y 16 KiB. `TestAID14ExtractorOutputAndCancellation` probó por separado el exceso en stdout, el exceso en stderr y la cancelación de un hijo en espera. `TestAID14FirewallProbeDrainsExcessOutput` comprobó el error y el prefijo de 32 KiB en la sonda real con un hijo controlado. Pasó el detector de carreras.

**Estado.** Corregido. Un proceso que siga produciendo datos puede consumir CPU y tiempo de ejecución hasta terminar o ser cancelado por su plazo configurado.

**Archivos.** `internal/processoutput/{capture,capture_test}.go`, `internal/extraction/{pdf,output_test}.go` e `internal/network/{firewall,firewall_output_test}.go`.

### Validaciones de plataforma pendientes

| Plataforma | Evidencia de esta etapa | Ejecución pendiente |
|---|---|---|
| macOS arm64 | Servicio y clientes TLS reales, PostgreSQL desechable, Chrome, comprobación de tipos Swift y sintaxis de administración. Los almacenes de confianza del equipo se conservaron. | Con el servicio empaquetado, seleccionar LibreOffice real desde el Centro de Control y convertir los dos formatos. Verificar instalación y retirada de la raíz en una cuenta de cliente desechable. |
| Windows amd64 | Compilación cruzada del servidor, lanzador y pruebas de red y HTTP. | Ejecutar con la cuenta virtual en NTFS, probar ACL y puntos de reanálisis, elección de LibreOffice desde el Centro de Control, puertos y regla del firewall. Completar renovación, cambio de IP, restauración, drenaje de procesos e instalación y retirada en los almacenes de usuario/equipo. |
| Ubuntu | Compilación cruzada de servidor amd64 y arm64 y pruebas HTTP amd64. Sintaxis de los scripts de administración verificada. | Probar el servicio systemd y su cuenta en ext4, el paquete LibreOffice, cambio de puerto y DHCP, rollback, restauración y cancelación. Verificar confianza con `update-ca-certificates` y un navegador con almacén independiente. |
