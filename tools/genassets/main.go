// genassets regenera los recursos de marca a partir de internal/brand:
//
//	assets/appguard.ico, assets/logo.svg, assets/logo-256.png
//	cmd/appguard/rsrc_windows_{amd64,arm64}.syso  (icono, versión y manifiesto)
//
// Uso (desde la raíz del repositorio): go run ./tools/genassets [-version 1.2.3]
package main

import (
	"bytes"
	"flag"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/tc-hib/winres"
	"github.com/tc-hib/winres/version"

	"appguard/internal/brand"
)

func main() {
	ver := flag.String("version", "1.0.0", "versión para el recurso VERSIONINFO (x.y.z)")
	flag.Parse()
	if err := run(*ver); err != nil {
		fmt.Fprintln(os.Stderr, "genassets:", err)
		os.Exit(1)
	}
}

func write(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	fmt.Println("escrito", path)
	return os.WriteFile(path, data, 0o644)
}

func quad(v string) [4]uint16 {
	var q [4]uint16
	for i, p := range strings.SplitN(strings.TrimPrefix(v, "v"), ".", 4) {
		n, _ := strconv.Atoi(strings.SplitN(p, "-", 2)[0])
		q[i] = uint16(n)
	}
	return q
}

func run(ver string) error {
	ico, err := brand.ICO()
	if err != nil {
		return err
	}
	if err := write("assets/appguard.ico", ico); err != nil {
		return err
	}
	if err := write("assets/logo.svg", []byte(brand.SVG(256))); err != nil {
		return err
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, brand.Render(256)); err != nil {
		return err
	}
	if err := write("assets/logo-256.png", pngBuf.Bytes()); err != nil {
		return err
	}

	rs := winres.ResourceSet{}
	icon, err := winres.LoadICO(bytes.NewReader(ico))
	if err != nil {
		return err
	}
	// ID 1: lo usan Gio (icono de la ventana), el agente de la bandeja y el
	// Explorador (primer icono del exe).
	if err := rs.SetIcon(winres.ID(1), icon); err != nil {
		return err
	}
	q := quad(ver)
	vs := fmt.Sprintf("%d.%d.%d.%d", q[0], q[1], q[2], q[3])
	vi := version.Info{FileVersion: q, ProductVersion: q}
	for k, v := range map[string]string{
		version.ProductName:      brand.Name,
		version.FileDescription:  brand.Name,
		version.CompanyName:      brand.Name,
		version.InternalName:     "appguard",
		version.OriginalFilename: "appguard.exe",
		version.LegalCopyright:   "AppGuard",
		version.Comments:         brand.Tagline,
		version.ProductVersion:   vs,
		version.FileVersion:      vs,
	} {
		if err := vi.Set(0x0409, k, v); err != nil {
			return err
		}
	}
	rs.SetVersionInfo(vi)
	rs.SetManifest(winres.AppManifest{
		Description:         brand.Tagline,
		Compatibility:       winres.Win10AndAbove,
		ExecutionLevel:      winres.AsInvoker, // la GUI pide UAC solo cuando hace falta
		DPIAwareness:        winres.DPIPerMonitorV2,
		UseCommonControlsV6: true,
		LongPathAware:       true,
	})
	for _, arch := range []winres.Arch{winres.ArchAMD64, winres.ArchARM64} {
		var b bytes.Buffer
		if err := rs.WriteObject(&b, arch); err != nil {
			return err
		}
		if err := write(fmt.Sprintf("cmd/appguard/rsrc_windows_%s.syso", arch), b.Bytes()); err != nil {
			return err
		}
	}
	return nil
}
