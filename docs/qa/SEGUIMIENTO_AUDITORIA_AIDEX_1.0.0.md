# Seguimiento de la auditoría de AIDEX 1.0.0

| Etapa | Hallazgos | Estado |
|---|---|---|
| 1 de 5 | AID-01, AID-18, AID-19 | Correcciones verificadas en macOS. Pendiente la ejecución nativa en Windows y Ubuntu. |
| 2 de 5 | Por incorporar | Pendiente |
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
