# AppGuard

Vigilante para **Windows** escrito en Go que, ante una aplicación intrusiva:

1. **la detecta** en segundo plano con un consumo mínimo (por eventos, no por sondeo agresivo);
2. **finaliza todos sus procesos**, aunque se relancen entre sí (los suspende a todos antes de terminarlos);
3. **corta lo que la vuelve a abrir**: servicios, tareas programadas e inicio automático;
4. **la desinstala**: primero con su desinstalador oficial en modo silencioso y después con una **limpieza forzada** de carpetas, registro (con copia `.reg`), servicios, tareas, accesos directos, restos de Windows Installer y paquetes de la Store;
5. **impide que se vuelva a instalar o ejecutar** (IFEO, carpeta bloqueada y desaprovisionado de Appx), y si algo se cuela lo vuelve a eliminar en segundos.

Sirve también cuando la app **ya no aparece en "Programas instalados"** pero sigue teniendo varios procesos en el Administrador de tareas: puedes marcar esos procesos, o escribir un patrón (`foo*.exe`, `*\FooApp\*`, empresa...), y AppGuard los finalizará cada vez que aparezcan.

Se configura con una **interfaz de terminal (TUI)** y funciona como **servicio de Windows**.

---

## Requisitos

- Windows 10 (1809 o posterior) u 11, de 64 bits (x64 o ARM64).
- Permisos de administrador (la interfaz los pide con UAC).

## Compilar

Con Go 1.24 o posterior:

```bash
./build.sh
```

O directamente, desde PowerShell en Windows:

```powershell
go build -trimpath -ldflags "-s -w" -o appguard.exe ./cmd/appguard
```

Se genera `dist/appguard.exe` (x64), `dist/appguard-arm64.exe` y la app de prueba `dist/fakeintrusive.exe`.

## Uso rápido

1. **Doble clic en `appguard.exe`**: se pide permiso de administrador y se abre la interfaz.
2. **Añadir una app a bloquear** → elige cómo identificarla:
   - **Desde programas instalados**: la lista de *Aplicaciones instaladas*, incluidas las ocultas (`SystemComponent=1`, un truco habitual de las apps intrusivas) y los paquetes de la Microsoft Store. Escribe para buscar.
   - **Desde procesos en ejecución**: la lista del Administrador de tareas agrupada por ejecutable, con número de instancias, empresa y ruta. **Marca con Espacio todos los procesos de la app** y pulsa Enter.
   - **Por patrón**: nombre con comodines, carpeta, empresa, producto o texto de la línea de comandos. Mientras escribes ves **en vivo qué procesos coinciden**, y las reglas peligrosas (por ejemplo `svchost.exe` o `*.exe`) se rechazan.
3. **Revisar**: AppGuard muestra lo que ha encontrado (reglas, ejecutables, servicios, tareas, inicio automático, carpetas, claves de registro, paquetes) con casillas para desmarcar lo que no quieras. Aquí eliges la acción:
   - **Solo finalizar procesos**: cada vez que aparezca uno, se finaliza. Opcionalmente puede cortar lo que lo relanza y bloquearlo por nombre.
   - **Finalizar + desinstalar a fondo + bloquear**: el proceso completo.
4. **Confirmar**:
   - **Aplicar ahora y vigilar**: muestra cada paso en directo.
   - **Solo guardar y vigilar**.
   - **Simulación**: enseña exactamente lo que haría, sin cambiar nada.
5. Si el **servicio** no está instalado, la interfaz ofrece instalarlo (tecla `i`). A partir de ahí, el vigilante funciona en segundo plano aunque cierres la interfaz y tras reiniciar.

Puedes probar la interfaz en cualquier sistema operativo, sin tocar nada, con `appguard ui --demo`.

## Línea de comandos

```
appguard                         Abre la interfaz (pide permisos de administrador).
appguard ui [--demo]             Igual; --demo usa datos simulados y no cambia nada.
appguard install                 Instala o actualiza el servicio y lo inicia.
appguard uninstall [--purge]     Quita el servicio; --purge también quita bloqueos y datos.
appguard start | stop | status   Controla el servicio.
appguard list                    Lista las apps vigiladas.
appguard apply [--dry-run] [id|nombre...]
                                 Aplica ahora a todas o a las indicadas (--dry-run simula).
appguard unblock <id|nombre>     Quita los bloqueos y deja de vigilar esa app.
appguard run --console [-v]      Ejecuta el vigilante en primer plano (depuración).
```

## Cómo funciona

### Detección (servicio `AppGuard`, cuenta LocalSystem)

| Qué vigila | Cómo | Coste en reposo |
|---|---|---|
| "Programas instalados" (HKLM 64/32 bits y cada usuario), Run/RunOnce, IFEO, servicios, tareas, Appx | `RegNotifyChangeKeyValue` asíncrono + `WaitForMultipleObjects` | 0 % CPU |
| Creación de la carpeta de instalación | `ReadDirectoryChangesW` sobre las carpetas padre | 0 % CPU |
| Procesos | Snapshot Toolhelp32 cada 1,5 s; solo se leen ruta, empresa y línea de comandos de los **PID nuevos** | milisegundos |
| Reaperturas | **Modo agresivo**: escaneo cada 200 ms durante 2 min tras cada detección | — |
| Red de seguridad | Comprobación completa cada 15 min y al iniciar sesión un usuario | — |

Los cambios del registro se agrupan (un instalador toca muchas claves a la vez) y cada objetivo se aplica como mucho una vez cada 20 s. El desinstalador oficial no se repite en menos de 10 min.

### Pipeline sobre un objetivo

1. **Cortar la persistencia**: detener y deshabilitar servicios, deshabilitar tareas programadas y quitar entradas Run/RunOnce.
2. **Finalizar procesos**: se **suspenden todos** los procesos de la app y sus hijos (`NtSuspendProcess`) y después se terminan, para que ningún "watchdog" pueda relanzar a otro. Se repite hasta 5 rondas. Nunca se tocan procesos críticos ni navegadores lanzados como hijos.
3. **Desinstalador oficial** silencioso: `QuietUninstallString`, MSI (`msiexec /x {GUID} /qn`), Inno Setup, NSIS, Squirrel o WiX Burn. Se ejecuta dentro de un *Job Object* oculto, se espera a todos sus procesos (muchos se copian a `%TEMP%` y se relanzan) y se mata entero si pasan 3 minutos.
4. **Limpieza forzada** (siempre, porque los desinstaladores dejan restos):
   - **Carpetas** de instalación y de datos de **todos los perfiles**: si están protegidas, se quitan los atributos de solo lectura, se toma la propiedad y se reintenta, sin atravesar nunca enlaces ni uniones. Lo que esté en uso se programa para **borrarse al reiniciar**.
   - **Registro**: entrada Uninstall, `SOFTWARE\<Editor>\<Producto>` (64/32 bits, máquina y usuarios), App Paths, claves de servicio y restos de Windows Installer (`Installer\Products`, `Features`, `UserData`, `UpgradeCodes`). Antes de borrar cada clave se guarda una **copia `.reg`** en `C:\ProgramData\AppGuard\backups\`. Si una clave tiene una ACL que lo impide, se toma la propiedad.
   - **Servicios** (y drivers) eliminados, y **tareas** eliminadas (si `schtasks` falla, se borran el XML y su `TaskCache`).
   - **Accesos directos** del menú Inicio, el Escritorio y la barra de tareas que apuntan a la app.
   - **Paquetes de la Store** para todos los usuarios, también los aprovisionados.
5. **Bloqueo**:
   - **IFEO**: `Image File Execution Options\<exe>\Debugger` apunta a `appguard.exe blocked`, de modo que Windows ni siquiera llega a lanzar el exe. El intento queda en `blocked.log` y en el Visor de eventos. Si alguien borra el bloqueo, el servicio lo restaura. Los nombres genéricos o compartidos (`setup.exe`, `update.exe`, `crashpad_handler.exe`...) nunca se bloquean por nombre.
   - **Carpeta bloqueada (tombstone)**: tras borrar la carpeta de instalación se crea una vacía con el mismo nombre y una ACL que **deniega a todos, SYSTEM incluido, crear archivos dentro**, así que el instalador falla.
   - **Appx**: marca `Deprovisioned` para que Windows no reinstale el paquete en las actualizaciones.

### Salvaguardas

- Nunca se borra Windows, la raíz de Program Files, ProgramData, los perfiles, AppData, Documentos, el menú Inicio en sí, carpetas de Microsoft protegidas ni la carpeta de AppGuard: solo carpetas que estén **por debajo** de esas.
- En el registro solo se tocan subclaves concretas (`HKLM\SOFTWARE`, `SOFTWARE\Microsoft\Windows`, `SYSTEM`, `Policies`, `Classes`, etc. están protegidas).
- Las reglas de procesos se validan contra los procesos críticos del sistema: `svchost.exe`, `explorer.exe`, `*.exe`, `rundll32.exe` sin más contexto o "empresa = Microsoft" se rechazan.
- No se tocan servicios del sistema, ni los alojados en `svchost`, ni tareas de `\Microsoft\`, ni paquetes Appx del sistema.
- Simulación disponible siempre, copia `.reg` de todo lo borrado del registro y registro detallado de cada acción.

## Archivos

| Ruta | Contenido |
|---|---|
| `C:\Program Files\AppGuard\appguard.exe` | Binario del servicio (lo copia `install`). |
| `C:\ProgramData\AppGuard\config.json` | Apps vigiladas (solo administradores pueden modificarla). |
| `C:\ProgramData\AppGuard\state.json` | Estadísticas: procesos finalizados, última detección, pendientes de reinicio. |
| `C:\ProgramData\AppGuard\logs\appguard.log` | Registro de actividad (rota a 5 MB). |
| `C:\ProgramData\AppGuard\logs\blocked.log` | Ejecuciones bloqueadas por IFEO. |
| `C:\ProgramData\AppGuard\backups\` | Copias `.reg` de las claves borradas. Para restaurar una: doble clic o `reg import archivo.reg`. |

Los eventos importantes también van al **Visor de eventos → Registros de Windows → Aplicación**, con origen `AppGuard`.

## Probar en una máquina virtual con `fakeintrusive.exe`

`fakeintrusive.exe` es una app intrusiva **falsa** que imita a las reales. **Úsala solo en una VM.**

Al instalarse:

- se copia en Program Files, ProgramData y `%LOCALAPPDATA%`;
- crea una entrada en "Programas instalados", una clave Run, una tarea programada y un servicio que la relanzan;
- mantiene dos procesos que se relanzan entre sí en menos de un segundo.

```powershell
# Como administrador:
.\fakeintrusive.exe install            # instalación normal
.\fakeintrusive.exe status             # qué hay instalado / en ejecución
```

Pruebas:

1. **Caso completo**: abre `appguard.exe` → *Añadir* → *Desde programas instalados* → **FakeIntrusive Test App** → revisa → *Simulación* → *Aplicar ahora y vigilar*. Después, `fakeintrusive.exe status` no debe mostrar nada (salvo lo pendiente de reinicio) y en `backups\` debe haber copias `.reg`.
2. **Reinstalación**: vuelve a ejecutar `fakeintrusive.exe install`. Debe fallar (carpeta bloqueada o IFEO) o quedar eliminada en un par de segundos. El intento aparece en el log.
3. **Caso "ya no sale en programas instalados"**:
   ```powershell
   .\fakeintrusive.exe install --no-uninstall-entry --random-names
   ```
   Crea procesos con nombres que cambian en cada relanzamiento. En AppGuard: *Desde procesos en ejecución* (marca varios) o *Por patrón* con la ruta `*\FakeIntrusive\*` y la acción *Solo finalizar*. Cada reapertura debe quedar finalizada en ≤ 1,5 s (≤ 200 ms en modo agresivo).
4. **Desinstalador roto**: `install --broken-uninstaller` simula un desinstalador que no hace nada. AppGuard debe eliminarlo igualmente con la limpieza forzada.
5. **Reinicio**: el servicio arranca solo y lo pendiente de reinicio desaparece.
6. **Desbloquear**: *Apps vigiladas* → la app → *Desbloquear y quitar de la lista*. Después se debe poder volver a instalar.

## Desinstalar AppGuard

- Desde la interfaz: *Servicio* → **Desinstalar todo** (quita todos los bloqueos, la configuración y el servicio).
- O desde la línea de comandos: `appguard uninstall --purge`.

`appguard uninstall` sin `--purge` quita solo el servicio y **mantiene los bloqueos** IFEO y de carpeta.

## Notas y limitaciones

- **Windows Defender** puede marcar como sospechosa la escritura en `IFEO\Debugger`, una técnica que también usa el malware. Si ocurre, añade una exclusión para `C:\Program Files\AppGuard` o desmarca *Impedir que se ejecute por nombre*: el bloqueo de carpeta y la vigilancia siguen funcionando.
- Los procesos protegidos (PPL) y los drivers de kernel no se pueden finalizar en caliente: se deshabilitan y se borran al reiniciar.
- Los datos de usuarios **sin sesión iniciada** (su `HKCU`) se limpian cuando ese usuario inicia sesión.
- Si la app la reinstala una herramienta de administración de la empresa (Intune, GPO, SCCM), AppGuard la eliminará cada vez, pero lo correcto es quitarla de esa herramienta.

## Estructura del código

```
cmd/appguard         comando principal (interfaz, servicio y CLI)
cmd/fakeintrusive    app intrusiva falsa para pruebas en VM
internal/config      config.json y state.json
internal/safety      salvaguardas (rutas, claves, servicios, reglas)        [con tests]
internal/rules       comodines y comparación de procesos                    [con tests]
internal/wpath       rutas de Windows independientes de plataforma         [con tests]
internal/uninstall   desinstaladores (MSI/Inno/NSIS/...), Appx, accesos     [con tests]
internal/discover    descubrimiento de artefactos y plan de ejecución       [con tests]
internal/inventory   programas instalados, Appx y procesos
internal/persist     servicios, tareas programadas y Run
internal/proc        procesos: snapshot, VersionInfo, cmdline, finalizar árboles
internal/block       IFEO, tombstone y desaprovisionado Appx
internal/enforce     pipeline completo y desbloqueo
internal/engine      vigilante en segundo plano (eventos + escaneo)
internal/service     servicio de Windows
internal/tui         interfaz bubbletea (+ backend de demostración)
internal/app         backend real de la interfaz
internal/winutil     utilidades Win32 (registro, privilegios, Job Objects, ACL...)
internal/logx        log con rotación y Visor de eventos
```

Los tests (`go test ./...`) cubren la lógica pura y se ejecutan en cualquier sistema. Para comprobar que el código de Windows compila: `GOOS=windows go vet ./...`.
