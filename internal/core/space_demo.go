package core

import (
	"context"
	"path/filepath"
	"time"

	"appguard/internal/history"
	"appguard/internal/logx"
	"appguard/internal/space"
)

func (d *demoBackend) Volumes() ([]space.Volume, error) { return space.DemoVolumes(), nil }

func (d *demoBackend) ScanSpace(ctx context.Context, opts space.ScanOptions, on func(space.Progress)) (*space.Report, error) {
	rep := space.DemoReport(opts.Root, opts.Mode, time.Now())
	// Se recorren las fases poco a poco, como en un análisis de verdad.
	names := []string{"Papelera y temporales", "Navegadores y aplicaciones", "Windows", "Docker"}
	if opts.Mode == space.Full {
		names = append(names, "Recorrer el disco", "Duplicados")
	}
	var p space.Progress
	for _, n := range names {
		p.Phases = append(p.Phases, space.Phase{Name: n})
	}
	total := rep.Estimate(space.NewSelection(rep)).Now
	steps := 10 * len(names)
	for i := 0; i <= steps; i++ {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(60 * time.Millisecond):
		}
		p.Current = i / 10
		for j := range p.Phases {
			p.Phases[j].Done = j < p.Current
			if j < p.Current {
				p.Phases[j].Found = total / int64(len(names))
			}
		}
		p.Files = int64(i) * rep.Files / int64(steps)
		p.Found = total * int64(i) / int64(steps)
		p.Path = `C:\Users\ana\AppData\Local\Temp`
		if on != nil {
			on(p)
		}
	}
	return rep, nil
}

func (d *demoBackend) CleanSpace(ctx context.Context, plan space.Plan, dry bool, on func(logx.Entry), item func(int)) space.Result {
	res := space.DemoClean(ctx, plan, space.CleanOptions{Dry: dry, Item: item, Log: func(ok bool, msg string) {
		lv := logx.Info
		if !ok {
			lv = logx.Warn
		}
		on(logx.Entry{Time: time.Now(), Level: lv, Msg: msg})
		d.logf("%s", msg)
	}}, func(t time.Duration) {
		select {
		case <-ctx.Done():
		case <-time.After(t):
		}
	})
	if !dry {
		var steps []string
		for _, s := range res.Steps {
			steps = append(steps, s.Name)
		}
		_, _ = history.SaveReport(filepath.Join(d.dir, "reports"), history.Report{Time: time.Now(), TargetID: "space-c",
			Name: "Liberar espacio en " + plan.Volume.Letter(), Action: "space", Removed: steps, Pending: res.Pending, Errors: res.Errors, Freed: res.Freed}, 50)
	}
	return res
}
