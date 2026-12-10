# Seguimiento de la auditoría de AIDEX 1.0.0

| Etapa | Hallazgos | Estado |
|---|---|---|
| 1 de 5 | AID-01, AID-18, AID-19 | Correcciones verificadas en macOS. Pendiente la ejecución nativa en Windows y Ubuntu. |
| 2 de 5 | AID-02, AID-03, AID-04, AID-12, AID-16, AID-17, AID-23, AID-24, AID-25 | Correcciones verificadas en macOS. Pendiente la ejecución nativa en Windows y Ubuntu. |
| 3 de 5 | Por incorporar | Pendiente |
| 4 de 5 | Por incorporar | Pendiente |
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
