// Package e2e contiene las pruebas de extremo a extremo de AppGuard con la app
// intrusiva falsa (cmd/fakeintrusive). Instalan servicios, tareas y claves de
// registro de verdad, así que solo se compilan con la etiqueta e2e y además
// exigen APPGUARD_E2E=1 y permisos de administrador. Úsalas solo en una VM
// desechable (la CI las ejecuta en el runner de Windows de GitHub):
//
//	$env:APPGUARD_E2E=1; go test -tags e2e -v ./internal/e2e
package e2e
