package space

import "sort"

// catInfo describe una categoría: nivel, textos y si viene marcada.
type catInfo struct {
	Tier      Tier
	Group     string
	Title     string
	Desc      string
	Note      string
	Icon      string
	DefaultOn bool
	Precision Precision
	PerItem   bool
	Personal  bool
	InDocker  bool
	Slow      bool
}

var catalog = map[string]catInfo{
	CatRecycle: {Tier: TierSafe, Group: "Windows", Icon: "trash", DefaultOn: true,
		Title: "Papelera de reciclaje", Desc: "Lo que ya enviaste a la Papelera, de todas las cuentas de este disco.",
		Note: "Al vaciarla ya no se puede recuperar nada de lo que hay en ella."},
	CatTemp: {Tier: TierSafe, Group: "Windows", Icon: "temp", DefaultOn: true,
		Title: "Archivos temporales", Desc: "Temporales de Windows y de cada usuario con más de un día. Lo que esté en uso se salta."},
	CatThumbs: {Tier: TierSafe, Group: "Windows", Icon: "image", DefaultOn: true,
		Title: "Miniaturas", Desc: "Las vistas previas del Explorador. Windows las vuelve a crear al abrir cada carpeta."},
	CatDumps: {Tier: TierSafe, Group: "Windows", Icon: "bug", DefaultOn: true,
		Title: "Informes de errores y volcados", Desc: "Informes de fallos y volcados de memoria de hace más de 3 días: solo sirven para diagnosticar."},
	CatWinUpdate: {Tier: TierSafe, Group: "Windows", Icon: "update", DefaultOn: true,
		Title: "Descargas de Windows Update", Desc: "Actualizaciones ya descargadas hace más de 10 días. Si alguna hace falta, Windows la vuelve a bajar."},
	CatDeliveryOpt: {Tier: TierSafe, Group: "Windows", Icon: "update", DefaultOn: true, Precision: Approx,
		Title: "Optimización de distribución", Desc: "Copias de actualizaciones que Windows comparte con otros equipos. Se borran con la orden oficial de Windows."},
	CatComponents: {Tier: TierSafe, Group: "Windows", Icon: "windows", Precision: Unknown, Slow: true,
		Title: "Componentes de Windows sustituidos", Desc: "Versiones antiguas de componentes que ya han sido actualizados (DISM).",
		Note: "Tarda varios minutos y lo que libera solo se sabe al terminar. Después no se pueden desinstalar las actualizaciones ya instaladas."},
	CatBrowsers: {Tier: TierSafe, Group: "Apps", Icon: "globe", DefaultOn: true,
		Title: "Caché de navegadores", Desc: "Solo la caché de páginas e imágenes. Nunca cookies, historial, contraseñas ni sesiones abiertas.",
		Note: "Las páginas cargarán un poco más despacio la primera vez."},
	CatApps: {Tier: TierSafe, Group: "Apps", Icon: "apps", DefaultOn: true,
		Title: "Caché de aplicaciones", Desc: "Cachés de Spotify, Discord, Teams, VS Code, Steam y de la tarjeta gráfica. Se vuelven a crear solas."},
	CatDevCache: {Tier: TierSafe, Group: "Desarrollo", Icon: "code", DefaultOn: true,
		Title: "Cachés de desarrollo", Desc: "Cachés de npm, Yarn, pip, Go y NuGet: se descargan de nuevo si hacen falta."},
	CatDockerBuild: {Tier: TierSafe, Group: "Docker", Icon: "docker", DefaultOn: true, InDocker: true, Precision: Approx,
		Title: "Caché de compilación de Docker", Desc: "Capas intermedias de docker build. La próxima compilación tardará algo más."},
	CatDockerDang: {Tier: TierSafe, Group: "Docker", Icon: "docker", DefaultOn: true, InDocker: true, Precision: Approx,
		Title: "Imágenes de Docker sin etiqueta", Desc: "Restos de compilaciones anteriores (<none>) que no usa ningún contenedor."},
	CatDockerCmp: {Tier: TierReview, Group: "Docker", Icon: "docker", Precision: Approx,
		Title: "Compactar el disco de Docker", Desc: "Lo que se borra dentro de Docker no vuelve a Windows hasta compactar su disco virtual.",
		Note: "Cierra Docker Desktop (no puede haber contenedores en marcha) y no lo vuelve a abrir. Tarda unos minutos."},
	CatDevStore: {Tier: TierReview, Group: "Desarrollo", Icon: "package",
		Title: "Paquetes descargados", Desc: "Paquetes de NuGet, Gradle, Maven, Cargo y módulos de Go.",
		Note: "Se recuperan, pero la próxima compilación de cada proyecto los volverá a descargar."},
	CatDockerImages: {Tier: TierReview, Group: "Docker", Icon: "docker", InDocker: true, Precision: Approx,
		Title: "Imágenes de Docker sin usar", Desc: "Imágenes que no usa ningún contenedor. Se pueden volver a descargar.",
		Note: "Si no están en un registro (las compilaste tú) habría que volver a compilarlas."},
	CatDockerCont: {Tier: TierReview, Group: "Docker", Icon: "docker", InDocker: true, Precision: Approx,
		Title: "Contenedores de Docker parados", Desc: "Contenedores detenidos y lo que escribieron dentro (no sus volúmenes)."},
	CatRegen: {Tier: TierReview, Group: "Desarrollo", Icon: "code",
		Title: "Dependencias de proyectos inactivos", Desc: "node_modules, target, obj, .venv… de proyectos sin cambios en 3 meses. Se vuelven a crear con su herramienta."},
	CatWindowsOld: {Tier: TierReview, Group: "Windows", Icon: "windows",
		Title: "Instalación anterior de Windows", Desc: "La carpeta Windows.old que queda tras actualizar Windows.",
		Note: "Después ya no se puede volver a la versión anterior de Windows."},
	CatInstallers: {Tier: TierReview, Group: "Personal", Icon: "download", Personal: true,
		Title: "Instaladores descargados", Desc: "Instaladores e imágenes de disco de Descargas con más de un mes. Se pueden volver a descargar."},
	CatRestore: {Tier: TierReview, Group: "Windows", Icon: "restore", Precision: Approx,
		Title: "Puntos de restauración antiguos", Desc: "Borra todos los puntos de restauración menos el más reciente.",
		Note: "Ya no podrás devolver el sistema a esas fechas."},
	CatLarge: {Tier: TierDecide, Group: "Personal", Icon: "file", PerItem: true, Personal: true,
		Title: "Archivos grandes", Desc: "Archivos de más de 512 MB. Para cada uno: borrar, mover a otro disco, comprimir o mantener."},
	CatIdle: {Tier: TierDecide, Group: "Personal", Icon: "folder", PerItem: true, Personal: true,
		Title: "Carpetas pesadas sin uso", Desc: "Carpetas de más de 1 GB sin cambios en 6 meses."},
	CatDuplicates: {Tier: TierDecide, Group: "Personal", Icon: "copy", PerItem: true, Personal: true,
		Title: "Archivos duplicados", Desc: "Archivos idénticos (comprobado byte a byte con SHA-256). Siempre se conserva una copia."},
	CatDockerVols: {Tier: TierDecide, Group: "Docker", Icon: "docker", PerItem: true, InDocker: true, Precision: Approx,
		Title: "Volúmenes de Docker sin usar", Desc: "Volúmenes que no usa ningún contenedor.",
		Note: "Pueden tener datos (bases de datos…) que no están en ningún otro sitio."},
	CatHibernate: {Tier: TierDecide, Group: "Windows", Icon: "power",
		Title: "Archivo de hibernación", Desc: "hiberfil.sys guarda la memoria al hibernar.",
		Note: "Se desactivan la hibernación y el inicio rápido. Se puede volver a activar con «powercfg /hibernate on»."},
}

// catOrder es el orden en que se enseñan.
var catOrder = []string{
	CatRecycle, CatTemp, CatBrowsers, CatApps, CatDevCache, CatThumbs, CatDumps, CatWinUpdate, CatDeliveryOpt,
	CatDockerBuild, CatDockerDang, CatComponents,
	CatDockerImages, CatDockerCont, CatDockerCmp, CatRegen, CatDevStore, CatInstallers, CatWindowsOld, CatRestore,
	CatLarge, CatIdle, CatDuplicates, CatDockerVols, CatHibernate,
}

// NewCategory crea una categoría con su descripción del catálogo.
func NewCategory(id string, items []Item) Category {
	ci := catalog[id]
	// Lo que más ocupa, primero (estable: a igual tamaño, el orden dado).
	sort.SliceStable(items, func(i, j int) bool { return items[i].Bytes > items[j].Bytes })
	return Category{ID: id, Tier: ci.Tier, Group: ci.Group, Title: ci.Title, Desc: ci.Desc, Note: ci.Note, Icon: ci.Icon,
		Precision: ci.Precision, Items: items, DefaultOn: ci.DefaultOn, PerItem: ci.PerItem, Personal: ci.Personal,
		InDocker: ci.InDocker, Slow: ci.Slow}
}

// SortCategories ordena las categorías como en el catálogo.
func SortCategories(cs []Category) {
	pos := map[string]int{}
	for i, id := range catOrder {
		pos[id] = i
	}
	for i := 1; i < len(cs); i++ {
		for j := i; j > 0 && pos[cs[j].ID] < pos[cs[j-1].ID]; j-- {
			cs[j], cs[j-1] = cs[j-1], cs[j]
		}
	}
}
