//go:build windows

package app

import (
	"context"
	"strings"
	"time"

	"appguard/internal/config"
	"appguard/internal/history"
	"appguard/internal/logx"
	"appguard/internal/space"
)

func (Backend) Volumes() ([]space.Volume, error) { return space.Volumes() }

func (Backend) ScanSpace(ctx context.Context, opts space.ScanOptions, on func(space.Progress)) (*space.Report, error) {
	if opts.Mode == space.Full && opts.Programs == nil {
		opts.Programs = space.InstalledProgramDirs()
	}
	return space.Scan(ctx, opts, on)
}

// SpaceAction es la acción de los informes de «Liberar espacio».
const SpaceAction = "space"

func (Backend) CleanSpace(ctx context.Context, plan space.Plan, dry bool, on func(logx.Entry), item func(int)) space.Result {
	log := newLog(on)
	defer log.Close()
	start := time.Now()
	mode := "limpieza"
	if dry {
		mode = "simulación"
	}
	log.Infof("[Liberar espacio %s] inicio de la %s: %d elementos", plan.Volume.Letter(), mode, len(plan.Items))
	res := space.Clean(ctx, plan, space.CleanOptions{Dry: dry, Item: item, Log: func(ok bool, msg string) {
		if ok {
			log.Infof("[Liberar espacio %s] %s", plan.Volume.Letter(), msg)
		} else {
			log.Warnf("[Liberar espacio %s] %s", plan.Volume.Letter(), msg)
		}
	}})
	if dry {
		log.Infof("[Liberar espacio %s] simulación terminada: no se ha cambiado nada", plan.Volume.Letter())
		return res
	}
	log.Infof("[Liberar espacio %s] terminado: el disco tiene %s más libres", plan.Volume.Letter(), humanFreed(res.Freed))
	var removed []string
	for _, s := range res.Steps {
		if s.Bytes > 0 || s.Files > 0 {
			removed = append(removed, s.Name)
		}
	}
	freed := res.Freed
	if freed < 0 {
		freed = 0
	}
	r := history.Report{Time: start, TargetID: "space-" + strings.ToLower(strings.TrimSuffix(plan.Volume.Letter(), ":")),
		Name: "Liberar espacio en " + plan.Volume.Letter(), Action: SpaceAction, Removed: removed, Pending: res.Pending,
		Errors: res.Errors, Freed: freed}
	if _, err := history.SaveReport(config.ReportsDir(), r, 300); err != nil {
		log.Warnf("no se pudo guardar el informe: %v", err)
	}
	return res
}

func humanFreed(n int64) string {
	if n <= 0 {
		return "0 B"
	}
	return space.FormatBytes(n)
}
