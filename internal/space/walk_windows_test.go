package space

import "testing"

func TestDupCandidate(t *testing.T) {
	root := &dnode{name: `c:\`}
	users := &dnode{name: "users", parent: root, depth: 1}
	prof := &dnode{name: "ana", parent: users, depth: 2}
	docs := &dnode{name: "documents", parent: prof, depth: 3}
	dl := &dnode{name: "downloads", parent: prof, depth: 3}
	app := &dnode{name: "erp", parent: docs, depth: 4, exes: []string{"erp.exe"}, flags: fLibs}
	res := &dnode{name: "res", parent: app, depth: 5}
	cases := []struct {
		path string
		node *dnode
		want bool
	}{
		{`C:\Users\ana\Documents\foto.jpg`, docs, true},
		{`C:\Users\ana\Documents\copia.exe`, docs, false},
		{`C:\Users\ana\Downloads\setup.exe`, dl, true},
		{`C:\Users\ana\Documents\erp\manual.pdf`, app, false},
		{`C:\Users\ana\Documents\erp\res\logo.png`, res, false},
	}
	for _, c := range cases {
		if got := dupCandidate(fileRec{path: c.path, node: c.node}); got != c.want {
			t.Errorf("%s: %v, quería %v", c.path, got, c.want)
		}
	}
}

func TestIsProject(t *testing.T) {
	if !isProject(map[string]bool{"package.json": true}) || !isProject(map[string]bool{"app.csproj": true}) {
		t.Fatal("debía reconocer el proyecto")
	}
	if isProject(map[string]bool{"fotos": true, "nota.txt": true}) {
		t.Fatal("una carpeta normal no es un proyecto")
	}
}
