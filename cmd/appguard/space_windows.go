//go:build windows

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"time"

	"appguard/internal/inventory"
	"appguard/internal/space"
	"appguard/internal/winutil"
)

// spaceCmd: appguard space [volumes | scan [C:] [--full] [--json] | clean C: --safe [--dry-run]]
func spaceCmd(args []string) int {
	pos := positional(args)
	sub := "volumes"
	if len(pos) > 0 {
		sub, pos = strings.ToLower(pos[0]), pos[1:]
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	switch sub {
	case "volumes":
		vols, err := space.Volumes()
		if err != nil {
			fmt.Fprintln(os.Stderr, "Error:", err)
			return 1
		}
		for _, v := range vols {
			sys := ""
			if v.System {
				sys = " (Windows)"
			}
			fmt.Printf("%s %-16s %-5s %-4s %10s libres de %10s%s\n", v.Letter(), v.Label, v.FS, v.Media,
				inventory.HumanSize(v.Free), inventory.HumanSize(v.Total), sys)
			if space.IsLow(v.Total, v.Free) {
				fmt.Println("   ¡Queda poco espacio!")
			}
		}
		return 0
	case "scan", "clean":
	default:
		fmt.Fprintln(os.Stderr, "Uso: appguard space [volumes | scan [C:] [--full] [--json] | clean C: --safe [--dry-run]]")
		return 2
	}
	root := os.Getenv("SystemDrive") + `\`
	if len(pos) > 0 {
		root = pos[0]
		if len(root) == 2 {
			root += `\`
		}
	}
	opts := space.ScanOptions{Root: root, Mode: space.Quick}
	if hasFlag(args, "--full") {
		opts.Mode = space.Full
		opts.Programs = space.InstalledProgramDirs()
	}
	asJSON := hasFlag(args, "--json")
	last := time.Now()
	var lastFiles int64
	rep, err := space.Scan(ctx, opts, func(p space.Progress) {
		if asJSON || time.Since(last) < 2*time.Second || p.Files == lastFiles {
			return
		}
		last, lastFiles = time.Now(), p.Files
		name := ""
		if p.Current < len(p.Phases) {
			name = p.Phases[p.Current].Name
		}
		fmt.Fprintf(os.Stderr, "  %s… %d archivos, encontrado %s\n", name, p.Files, inventory.HumanSize(p.Found))
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		return 1
	}
	if sub == "scan" {
		if asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(rep)
			return 0
		}
		printReport(rep)
		return 0
	}
	if !hasFlag(args, "--safe") {
		fmt.Fprintln(os.Stderr, "Desde la consola solo se limpia lo seguro: añade --safe (y --dry-run para simular).")
		return 2
	}
	dry := hasFlag(args, "--dry-run")
	if !dry && !winutil.IsElevated() {
		fmt.Fprintln(os.Stderr, "Hacen falta permisos de administrador (o usa --dry-run).")
		return 1
	}
	sel := space.NewSelection(rep)
	for id := range sel.Cats {
		if c := rep.Category(id); c == nil || c.Tier != space.TierSafe {
			delete(sel.Cats, id)
		}
	}
	plan := rep.BuildPlan(sel)
	fmt.Printf("Se liberarán unos %s", inventory.HumanSize(plan.Estimate.Now))
	if plan.Estimate.InDocker > 0 {
		fmt.Printf(" (+%s dentro de Docker)", inventory.HumanSize(plan.Estimate.InDocker))
	}
	fmt.Println()
	res := space.Clean(ctx, plan, space.CleanOptions{Dry: dry, Log: func(ok bool, msg string) { fmt.Println(msg) }})
	if dry {
		fmt.Printf("\nSimulación: se liberarían %s (+%s dentro de Docker, hasta compactar).\n",
			inventory.HumanSize(res.Counted-res.InDocker), inventory.HumanSize(res.InDocker))
	} else {
		fmt.Printf("\nLiberado: %s (según el disco); %s según lo borrado.\n", inventory.HumanSize(res.Freed), inventory.HumanSize(res.Counted))
	}
	if len(res.Pending) > 0 {
		fmt.Printf("%d elementos se borrarán al reiniciar.\n", len(res.Pending))
	}
	if len(res.Errors) > 0 {
		return 1
	}
	return 0
}

func printReport(r *space.Report) {
	v := r.Volume
	fmt.Printf("%s %s · %s libres de %s · %s · análisis %s en %s\n\n", v.Letter(), v.Label, inventory.HumanSize(v.Free),
		inventory.HumanSize(v.Total), v.Media, map[space.Mode]string{space.Quick: "rápido", space.Full: "completo"}[r.Mode],
		r.Ended.Sub(r.Started).Round(100*time.Millisecond))
	for _, t := range []space.Tier{space.TierSafe, space.TierReview, space.TierDecide} {
		fmt.Printf("== %s: %s\n", t.Name(), inventory.HumanSize(r.TierBytes(t)))
		for _, c := range r.Categories {
			if c.Tier != t {
				continue
			}
			mark := " "
			if c.DefaultOn {
				mark = "x"
			}
			size := inventory.HumanSize(c.Bytes())
			if c.Precision == space.Approx {
				size = "~" + size
			} else if c.Precision == space.Unknown {
				size = "?"
			}
			fmt.Printf(" [%s] %-38s %10s  %d elementos\n", mark, c.Title, size, len(c.Items))
			if c.Blocked != "" {
				fmt.Printf("      bloqueado: %s\n", c.Blocked)
			}
			if c.Note != "" && strings.Contains(c.Note, "abierto") {
				fmt.Printf("      %s\n", c.Note)
			}
			for i, it := range c.Items {
				if i == 5 {
					fmt.Printf("      … y %d más\n", len(c.Items)-5)
					break
				}
				extra := ""
				if it.Suggest != "" {
					extra = " → " + it.Suggest.Label() + ": " + it.Reason
				}
				if it.Owner != "" {
					extra += " [" + it.Owner + "]"
				}
				p := it.Path
				if p == "" {
					p = it.Label
				}
				fmt.Printf("      %10s  %s%s\n", inventory.HumanSize(it.Bytes), p, extra)
			}
		}
	}
	e := r.Estimate(space.NewSelection(r))
	fmt.Printf("\nCon lo marcado por defecto: %s ahora", inventory.HumanSize(e.Now))
	if e.InDocker > 0 {
		fmt.Printf(", %s dentro de Docker (hasta compactar)", inventory.HumanSize(e.InDocker))
	}
	fmt.Println()
	for _, w := range r.Warnings {
		fmt.Println("Aviso:", w)
	}
}
