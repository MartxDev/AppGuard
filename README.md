# AppGuard

Vigilante para **Windows** escrito en Go que, ante una aplicación intrusiva:

1. **la detecta** en segundo plano con un consumo mínimo (por eventos, no por sondeo agresivo);
2. **finaliza todos sus procesos**, aunque se relancen entre sí (los suspende a todos antes de terminarlos);
3. **corta lo que la vuelve a abrir**: servicios, tareas programadas e inicio automático;
4. **la desinstala**: primero con su desinstalador oficial en modo silencioso y después con una **limpieza forzada** de carpetas, registro (con copia `.reg`), servicios, tareas, accesos directos, restos de Windows Installer y paquetes de la Store;
5. **impide que se vuelva a instalar o ejecutar** (IFEO, carpeta bloqueada y desaprovisionado de Appx), y si algo se cuela lo vuelve a eliminar en segundos.

Sirve también cuando la app **ya no aparece en "Programas instalados"** pero sigue teniendo varios procesos en el Administrador de tareas: puedes marcar esos procesos, o escribir un patrón (`foo*.exe`, `*\FooApp\*`, empresa...), y AppGuard los finalizará cada vez que aparezcan.

Además, puede **desinstalar limpio** cualquier programa, sin dejar rastro y **sin dejarlo vigilado** después: ejecuta su desinstalador y borra todo lo que quede (carpetas, datos de cada usuario, registro, servicios, tareas, accesos directos y reglas del firewall).

Y te ayuda a **liberar espacio en disco** de forma segura: analiza un disco, estima cuánto puedes recuperar y lo separa entre lo que se borra sin riesgo, lo que conviene revisar y lo que solo decides tú.

Tiene una **interfaz gráfica nativa** renderizada por GPU (Gio, Direct3D 11, estilo Zed), un **instalador**, **avisos de escritorio** configurables y funciona como **servicio de Windows**.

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
go run ./tools/genassets -version 1.0.0   # logo, icono y recursos del .exe
go build -trimpath -ldflags "-s -w -H windowsgui" -o appguard.exe ./cmd/appguard
```

Se genera `dist/appguard.exe` (x64), `dist/appguard-arm64.exe` y la app de prueba `dist/fakeintrusive.exe`. No hace falta CGO ni ningún compilador de C.

El ejecutable es una aplicación de ventanas (`-H windowsgui`): la interfaz, el icono de la bandeja y el bloqueo IFEO no abren ninguna consola. Los comandos de texto (`appguard list`, `install`…) escriben en la consola desde la que se lanzan, o abren una propia.

## Instalar

1. **Doble clic en `appguard.exe`**. Pide permiso de administrador y abre el **asistente de instalación**.
2. **Instalar**:
   - copia AppGuard en `C:\Program Files\AppGuard`;
   - registra el servicio de vigilancia;
   - crea los accesos directos (menú Inicio y, si quieres, Escritorio);
   - pone el icono de la bandeja al iniciar sesión;
   - lo añade a **Aplicaciones instaladas** de Windows, desde donde se desinstala como cualquier programa.
3. **Abrir AppGuard** abre la copia instalada.

Si ejecutas una versión más nueva con AppGuard ya instalado, el asistente ofrece **Actualizar** y conserva la configuración y los bloqueos. Funciona aunque AppGuard esté en ejecución. *Usar sin instalar* abre la interfaz en modo portable.

Sin interfaz: `appguard setup --quiet [--no-desktop] [--no-tray]`.

## Uso rápido

La ventana sigue el estilo de Zed, oscura y con el azul del escudo como acento:

- **Inicio**: el estado de la protección de un vistazo (protegido, servicio detenido o sin instalar, con su botón para arreglarlo), un resumen con tendencias, la gráfica de lo que ha hecho AppGuard en los últimos 7 o 30 días, accesos rápidos y la actividad reciente;
- **Apps vigiladas**: cada app con su monograma, su estado, tendencias de bloqueos y procesos finalizados, lo que vigila y su historial;
- **ejecución por pasos**: al aplicar o desinstalar se ve en qué fase está (persistencia, procesos, desinstalador oficial, limpieza, bloqueo, comprobación), con un resumen final (espacio liberado, elementos borrados…) y el registro detallado plegado;
- **lateral** con las secciones;
- **migas de pan** para volver atrás;
- **barra de estado** con el servicio, las apps vigiladas y los avisos;
- **paleta de comandos** con `Ctrl+K`, para hacerlo todo con el teclado. `Ctrl+1…6` cambia de sección, `Ctrl+,` abre Ajustes y `Esc` vuelve atrás.

### Bloquear una app

1. **Bloquear una app** → elige cómo identificarla:
   - **Programas instalados**: la lista de *Aplicaciones instaladas*, con las ocultas (`SystemComponent=1`, un truco habitual de las apps intrusivas) y los paquetes de la Microsoft Store. Escribe para buscar.
   - **Procesos en ejecución**: la lista del Administrador de tareas agrupada por ejecutable, con número de instancias, empresa y ruta. **Marca todos los procesos de la app** y pulsa *Continuar*.
   - **Por patrón**: nombre con comodines, carpeta, empresa, producto o texto de la línea de comandos. Mientras escribes ves **en vivo qué procesos coinciden**. Las reglas peligrosas (por ejemplo `svchost.exe` o `*.exe`) se rechazan.
2. **Revisar**. AppGuard muestra lo que ha encontrado (reglas, ejecutables, servicios, tareas, inicio automático, carpetas, claves de registro, paquetes) con casillas para desmarcar lo que no quieras. Aquí eliges la acción:
   - **Solo finalizar sus procesos**: cada vez que aparezca uno, se finaliza. Opcionalmente corta lo que lo relanza y lo bloquea por nombre.
   - **Desinstalar a fondo y bloquear**: el proceso completo.
3. **Confirmar**:
   - **Aplicar ahora y vigilar** muestra cada paso en directo.
   - **Guardar y vigilar** solo guarda.
   - **Simular** enseña exactamente lo que haría, sin cambiar nada.
4. Si el **servicio** no está instalado, la interfaz ofrece instalarlo. Desde ese momento, el vigilante funciona en segundo plano aunque cierres la ventana, y también tras reiniciar.

En **Apps vigiladas** ves cada app con sus estadísticas, lo que incluye y los avisos (restos, pendientes de reinicio). Desde ahí puedes aplicar, simular, editar, pausar o **desbloquear**.

### Desinstalar limpio (sin vigilar)

**Desinstalar limpio** → elige un programa o paquete de la Store → revisa lo que se va a eliminar → **Desinstalar ahora**.

La lista muestra **lo que ocupa cada programa**: el tamaño que declara él mismo (el mismo que enseña Configuración) o, si no lo declara, el de su carpeta de instalación, medido en segundo plano. Puedes **ordenar por tamaño** y **filtrar** (> 100 MB, > 500 MB, > 1 GB) para encontrar lo que más espacio ocupa. Al terminar, la lista se vuelve a leer y lo desinstalado ya no aparece.

AppGuard:

1. cierra sus procesos;
2. ejecuta su desinstalador oficial en modo silencioso;
3. borra todo lo que quede:
   - carpetas de instalación y datos de **todos los usuarios** (`AppData`, `ProgramData`);
   - claves de registro (con copia `.reg`);
   - servicios, tareas programadas e inicio automático;
   - accesos directos;
   - **reglas del firewall** de sus ejecutables;
   - restos de Windows Installer.

No queda en la lista de apps vigiladas, ni bloqueada por IFEO, ni con la carpeta bloqueada: se podrá volver a instalar con normalidad si algún día quieres.

### Liberar espacio

**Liberar espacio** → elige un disco → *Rápido* o *Completo* → **Analizar**. Analizar no cambia nada.

- **Rápido** (normalmente un par de minutos): Papelera, temporales, miniaturas, informes de errores y volcados, descargas de Windows Update y de Optimización de distribución, componentes de Windows (DISM), cachés de navegadores (Chrome, Edge, Brave, Vivaldi, Opera, Firefox) y de apps (Spotify, Discord, Slack, Teams, VS Code, Steam, sombreadores de la GPU), cachés de desarrollo (npm, Yarn, pip, Go, NuGet), paquetes descargados (`.gradle`, `.m2`, `.nuget`, `go\pkg\mod`, Cargo), Docker (caché de compilación, imágenes, contenedores, volúmenes y compactar su disco virtual), instaladores viejos en Descargas, `Windows.old`, puntos de restauración e hibernación.
- **Completo** (varios minutos): además recorre todo el disco y encuentra **archivos grandes**, **carpetas pesadas sin uso** (con su actividad de los últimos 12 meses), **archivos duplicados** (comprobados byte a byte con SHA-256) y **dependencias de proyectos parados** (`node_modules`, `target`, `obj`, `.venv`… de proyectos sin cambios en 3 meses).

Lo encontrado se agrupa en tres niveles:

| Nivel | Qué es | Marcado |
|---|---|---|
| **Seguro** | Se regenera solo o ya no sirve. | Sí |
| **Revisar** | Se recupera, pero cuesta una descarga o reinstalar (paquetes, imágenes de Docker, `Windows.old`…). | No |
| **Tú decides** | Tus datos: archivos grandes, carpetas sin uso, duplicados, volúmenes de Docker, hibernación. Para cada uno: mantener, borrar, mover a otro disco o comprimir, con una sugerencia. | No |

Arriba se ve la **estimación** con lo marcado: cuánto bajará el disco ahora, cuánto irá a la Papelera y cuánto se borra dentro de Docker (que no se nota hasta compactar su disco). **Simular** hace todo el recorrido sin cambiar nada. Al terminar se enseña lo liberado **de verdad**, medido con el espacio libre antes y después.

Salvaguardas:

- Solo se limpian **ubicaciones conocidas** de una lista cerrada; cada elemento se vuelve a validar contra esas reglas justo antes de tocarlo, y se salta si ha cambiado desde el análisis.
- Tus archivos van a la **Papelera** por defecto. Se cuenta lo que ya tiene y lo que se le va enviando: lo que no cabe se salta, no se borra (salvo que elijas *Definitivo*), porque al llenarse Windows borra para siempre lo más antiguo.
- Nunca se siguen enlaces ni uniones de carpetas; los duplicados se vuelven a comparar enteros antes de borrar la copia, y la que se conserva tiene que seguir en su sitio.
- Mover = copiar, comprobar la copia con SHA-256 y solo entonces borrar del original lo copiado que no haya cambiado mientras tanto (a `Movido desde C` en el disco destino). No se mueve ni se comprime una carpeta con enlaces o uniones dentro.
- Docker: cada imagen sin usar se borra por separado y solo si sigue siendo la misma que en el análisis (nunca `image prune --all`); los contenedores parados, después.
- **Cancelar** se detiene al terminar el elemento en curso: nada se queda a medio borrar (lo que se esté copiando se descarta).
- No se proponen carpetas de programas ni de herramientas (`.vscode`, `.gradle`, `.android`…), ni archivos de proyectos de código como duplicados; las cachés de apps abiertas se excluyen.
- Si a un disco le queda **poco espacio** (menos de 5 GB, o menos del 10 % y de 25 GB), la bandeja avisa como mucho una vez al día por disco; el aviso abre esta sección.

### Avisos

Cuando el servicio actúa, el **icono de la bandeja** muestra una notificación de Windows. Lo hace al finalizar procesos de una app, al impedir que se abra un ejecutable bloqueado, al eliminar una reinstalación y cuando a un disco le queda poco espacio. Si se acumulan varios avisos seguidos, se agrupan en uno.

En **Ajustes → Avisos** hay un interruptor general y uno para cada tipo de aviso. El menú de la bandeja permite **silenciar 1 hora**. Con la ventana abierta, los avisos también aparecen dentro de ella. Desactivar los avisos no desactiva la protección.

Puedes probar la interfaz sin tocar nada con `appguard ui --demo`.

### Catálogo de apps intrusivas

*Bloquear una app → Catálogo* lista apps intrusivas conocidas (falsos optimizadores, adware, navegadores que se instalan de rebote…) y marca las que están en el equipo. Al elegir una se analiza igual que las demás, con sus reglas de procesos ya puestas, y se revisa antes de actuar. Si no está instalada, queda vigilada por si aparece.

### Informes, copias del registro y punto de restauración

- **Actividad → Informes**: cada aplicación o desinstalación hecha desde AppGuard deja un informe con los procesos finalizados, lo borrado, lo pendiente de reinicio y **el espacio liberado**.
- **Actividad → Copias del registro**: las copias `.reg` de todo lo borrado del registro, agrupadas por app y fecha, con un botón **Restaurar**.
- **Punto de restauración**: antes de desinstalar a fondo, AppGuard crea un punto de restauración de Windows (si la Protección del sistema está activada; Windows permite uno cada 24 horas). Se desactiva en *Ajustes → Seguridad y copias*.
- **Exportar / importar**: en *Ajustes → Seguridad y copias* se exportan las apps vigiladas y los ajustes a un `.json` para llevarlos a otro equipo. Al importar, cada app pasa por las mismas salvaguardas y las que no son seguras se descartan.

### Actualizaciones

AppGuard se actualiza solo desde las versiones publicadas en **GitHub Releases** (`github.com/MartxDev/AppGuard`):

1. El servicio consulta la última versión a los 2 minutos de arrancar y después **cada 6 horas** (solo una petición HTTPS a la API pública de GitHub; no envía datos del equipo).
2. Si hay una más nueva, descarga el ejecutable de la arquitectura del equipo (x64 o ARM64) y lo **verifica** antes de tocar nada:
   - su **SHA-256** tiene que coincidir con `checksums.txt` de la misma versión;
   - si la compilación lleva clave pública, `checksums.txt` tiene que estar **firmado** (ed25519) con su par;
   - tiene que ser un ejecutable de Windows y, al ejecutarlo, decir que es esa versión.
3. Lo instala con `appguard setup --quiet --update`: se conservan la configuración, los bloqueos, los accesos directos y la bandeja. Al arrancar la versión nueva, la bandeja avisa de que se ha actualizado.
4. Si algo falla, se mantiene la versión actual y esa versión no se reintenta sola (sí a mano). Si la versión nueva se instala pero **su servicio no arranca** o se cae nada más arrancar, el instalador **vuelve solo a la versión anterior** (guardada en `updates\previous\`).

En **Ajustes → Actualizaciones** se puede buscar e instalar a mano (con el progreso de la descarga y el registro del instalador), ver las novedades en GitHub y elegir si se **instalan solas** o **solo avisan**, y si se incluyen las **versiones preliminares** (las marcadas como *pre-release*). Las compilaciones de desarrollo (`git describe` con cambios o commits posteriores a la etiqueta) avisan, pero no se reemplazan solas.

Desde la consola: `appguard update` (o `appguard update --check` para solo comprobar).

#### Publicar una versión

```bash
git tag v0.3.0
git push origin v0.3.0
```

El flujo `.github/workflows/release.yml` compila en Windows, pasa los tests, genera `checksums.txt` y crea la versión con los ejecutables (la app de prueba `fakeintrusive` no se publica). Una etiqueta con guion (`v0.3.0-rc.1`) se publica como preliminar.

**Firma (recomendada).** Con `go run ./tools/signrelease keygen` se crea un par de claves: la pública va a la **variable** del repositorio `UPDATE_PUBLIC_KEY` (Settings → Secrets and variables → Actions → Variables) y la privada al **secreto** `UPDATE_SIGNING_KEY`. Desde ese momento las versiones se firman y los ejecutables compilados con esa clave solo aceptan versiones firmadas por ella. Guarda la privada también fuera de GitHub: si se pierde, las copias instaladas ya no podrán actualizarse solas.

Para publicar en otro repositorio (por ejemplo, uno público solo con versiones): `UPDATE_REPO=dueño/repo ./build.sh`.

## Línea de comandos

```
appguard                         Abre la interfaz (pide permisos de administrador).
appguard ui [--demo] [--page home|targets|block|uninstall|space|activity|settings]
                                 Igual; --demo usa datos simulados y no cambia nada.
appguard setup [--quiet] [--no-desktop] [--no-tray] [--update]
                                 Instala o actualiza AppGuard (sin --quiet, con asistente;
                                 --update conserva los accesos directos y la bandeja).
appguard uninstall-app [--quiet] [--keep-data]
                                 Desinstala AppGuard por completo.
appguard tray                    Icono de la bandeja y avisos (se inicia con la sesión).
appguard update [--check] [--pre]
                                 Busca la última versión en GitHub y la instala
                                 (--check solo comprueba; --pre incluye preliminares).
appguard install                 Instala o actualiza el servicio y lo inicia.
appguard uninstall [--purge]     Quita el servicio; --purge también quita bloqueos y datos.
appguard start | stop | status   Controla el servicio.
appguard list                    Lista las apps vigiladas.
appguard apply [--dry-run] [id|nombre...]
                                 Aplica ahora a todas o a las indicadas (--dry-run simula).
appguard unblock <id|nombre>     Quita los bloqueos y deja de vigilar esa app.
appguard notify-test             Envía un aviso de prueba y dice si Windows lo ha mostrado.
appguard space volumes           Lista los discos y su espacio libre.
appguard space scan [C:] [--full] [--json]
                                 Analiza un disco (no cambia nada).
appguard space clean C: --safe [--dry-run]
                                 Limpia solo lo del nivel Seguro (--dry-run simula).
appguard run --console [-v]      Ejecuta el vigilante en primer plano (depuración).
```

## Cómo funciona

### Detección (servicio `AppGuard`, cuenta LocalSystem)

| Qué vigila | Cómo | Coste en reposo |
|---|---|---|
| "Programas instalados" (HKLM 64/32 bits y cada usuario), Run/RunOnce, IFEO, servicios, tareas, Appx | `RegNotifyChangeKeyValue` asíncrono + `WaitForMultipleObjects` | 0 % CPU |
| Creación de la carpeta de instalación | `ReadDirectoryChangesW` sobre las carpetas padre | 0 % CPU |
| Procesos | **Avisos del kernel por ETW** (`Microsoft-Windows-Kernel-Process`): cada proceso nuevo se revisa al instante (milisegundos, antes de que llegue a hacer nada). Solo se leen ruta, empresa y línea de comandos de los **PID nuevos** | 0 % CPU |
| Respaldo | Snapshot Toolhelp32 cada 30 s por si se perdiera un aviso. Si ETW no está disponible, cada 1,5 s y en **modo agresivo** (200 ms durante 2 min) tras cada detección | milisegundos |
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
| `C:\Program Files\AppGuard\appguard.exe` | Programa instalado (interfaz, servicio y bandeja). |
| `C:\ProgramData\AppGuard\config.json` | Apps vigiladas (solo administradores pueden modificarla). |
| `C:\ProgramData\AppGuard\state.json` | Estadísticas: procesos finalizados, última detección, pendientes de reinicio. |
| `C:\ProgramData\AppGuard\logs\appguard.log` | Registro de actividad (rota a 5 MB). |
| `C:\ProgramData\AppGuard\logs\blocked.log` | Ejecuciones bloqueadas por IFEO. |
| `C:\ProgramData\AppGuard\logs\events.jsonl` | Eventos del servicio para los avisos y la pantalla de Actividad. |
| `%LOCALAPPDATA%\AppGuard\tray.log` | Registro del icono de la bandeja (avisos mostrados). |
| `%LOCALAPPDATA%\AppGuard\lowspace.json` | Último aviso de poco espacio de cada disco. |
| `C:\ProgramData\AppGuard\update.json` | Estado de las actualizaciones (última comprobación, versión disponible, instalación en curso). |
| `C:\ProgramData\AppGuard\updates\` | Descarga verificada de la última versión y `install.log` de la última actualización automática. |
| `C:\ProgramData\AppGuard\backups\` | Copias `.reg` de las claves borradas. Se restauran desde *Actividad → Copias del registro* (o con doble clic / `reg import archivo.reg`). |
| `C:\ProgramData\AppGuard\reports\` | Informe de cada aplicación hecha desde la interfaz (lo borrado y el espacio liberado). |
| `C:\ProgramData\AppGuard\updates\previous\` | Copia de la versión anterior, para volver a ella si una actualización no arranca. |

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

1. **Caso completo**: abre AppGuard → *Bloquear una app* → *Programas instalados* → **FakeIntrusive Test App** → revisa → *Simular* → *Aplicar ahora y vigilar*. Después, `fakeintrusive.exe status` no debe mostrar nada (salvo lo pendiente de reinicio) y en `backups\` debe haber copias `.reg`.
2. **Reinstalación**: vuelve a ejecutar `fakeintrusive.exe install`. Debe fallar (carpeta bloqueada o IFEO) o quedar eliminada en un par de segundos. El intento aparece en el log.
3. **Caso "ya no sale en programas instalados"**:
   ```powershell
   .\fakeintrusive.exe install --no-uninstall-entry --random-names
   ```
   Crea procesos con nombres que cambian en cada relanzamiento. En AppGuard: *Procesos en ejecución* (marca varios) o *Por patrón* con la ruta `*\FakeIntrusive\*` y la acción *Solo finalizar*. Cada reapertura debe quedar finalizada en ≤ 1,5 s (≤ 200 ms en modo agresivo).
4. **Desinstalador roto**: `install --broken-uninstaller` simula un desinstalador que no hace nada. AppGuard debe eliminarlo igualmente con la limpieza forzada.
5. **Reinicio**: el servicio arranca solo y lo pendiente de reinicio desaparece.
6. **Desbloquear**: *Apps vigiladas* → la app → *Desbloquear*. Después se debe poder volver a instalar.
7. **Desinstalar limpio**: con `fakeintrusive.exe install` recién hecho, ve a *Desinstalar limpio* → **FakeIntrusive Test App** → *Desinstalar ahora*. `fakeintrusive.exe status` no debe mostrar nada, la app no aparece en *Apps vigiladas* y **sí** se puede volver a instalar después.
8. **Avisos**: con la app vigilada, ábrela de nuevo. Debe aparecer una notificación de Windows. Desactívala en *Ajustes → Avisos* y repite: la app se cierra igual, pero sin aviso.

## Desinstalar AppGuard

- Desde **Aplicaciones instaladas** de Windows, o desde la interfaz: *Ajustes → Instalación → Desinstalar…*.
- Se quitan todos los bloqueos (IFEO y carpetas), el servicio, el icono de la bandeja, los accesos directos, la entrada de Aplicaciones instaladas y el programa. Opcionalmente se conservan la configuración y los registros para reinstalar más tarde.
- Sin interfaz: `appguard uninstall-app --quiet [--keep-data]`.

`appguard uninstall` quita solo el servicio y **mantiene los bloqueos** IFEO y de carpeta (`--purge` quita también los bloqueos y los datos).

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
internal/e2e         pruebas de extremo a extremo con fakeintrusive (solo VM/CI)
internal/uninstall   desinstaladores (MSI/Inno/NSIS/...), Appx, accesos     [con tests]
internal/discover    descubrimiento de artefactos y plan de ejecución       [con tests]
internal/inventory   programas instalados, Appx y procesos
internal/persist     servicios, tareas programadas y Run
internal/proc        procesos: snapshot, VersionInfo, cmdline, finalizar árboles
internal/block       IFEO, tombstone y desaprovisionado Appx
internal/enforce     pipeline completo y desbloqueo
internal/engine      vigilante en segundo plano (eventos + escaneo)
internal/etw         avisos de procesos nuevos del kernel (ETW), sin CGO      [con tests]
internal/catalog     catálogo de apps intrusivas conocidas                  [con tests]
internal/history     informes de lo aplicado y copias .reg                  [con tests]
internal/space       liberar espacio: reglas, análisis, estimación y limpieza [con tests]
internal/service     servicio de Windows
internal/core        lo que necesitan las interfaces + backend de demostración
internal/gui         interfaz gráfica Gio estilo Zed                        [con tests]
internal/app         backend real de las interfaces
internal/events      eventos del servicio, lectura incremental y agrupado   [con tests]
internal/tray        icono de la bandeja y avisos de escritorio             [con tests]
internal/setup       instalador, actualización y desinstalación de AppGuard
internal/update      actualizaciones desde GitHub Releases (versión, descarga verificada, firma) [con tests]
internal/brand       logo vectorial (PNG, ICO, SVG)                         [con tests]
tools/genassets      genera assets/ y los recursos .syso del ejecutable
tools/signrelease    claves y firma de checksums.txt para las actualizaciones
internal/winutil     utilidades Win32 (registro, privilegios, Job Objects, ACL...)
internal/logx        log con rotación y Visor de eventos
```

Los tests (`go test ./...`) cubren la lógica pura. Para comprobar que el código de Windows compila: `GOOS=windows go vet ./...`.

`internal/e2e` prueba AppGuard de verdad con `fakeintrusive` (bloquear, reinstalar, desbloquear, desinstalar limpio, desinstalador roto y regla por carpeta). Instala servicios y tareas, así que **solo en una VM**:

```powershell
$env:APPGUARD_E2E=1; go test -tags e2e -v ./internal/e2e
```

La CI (`.github/workflows/ci.yml`) ejecuta en cada push y pull request los tests, `go vet` y estas pruebas en el runner de Windows de GitHub.

`internal/gui` incluye un test que dibuja todas las pantallas fuera de pantalla, con el backend de demostración. Para guardar las capturas:

```powershell
$env:APPGUARD_SNAPSHOTS="C:\capturas"; go test -run TestRenderScreens ./internal/gui
```
