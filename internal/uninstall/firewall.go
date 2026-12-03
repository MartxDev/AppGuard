package uninstall

import "strings"

// FirewallRuleApp extrae el programa (App=) de una regla del firewall tal
// como se guarda en el registro:
//
//	v2.30|Action=Allow|Active=TRUE|Dir=In|App=C:\Foo\foo.exe|Name=Foo|
//
// Devuelve "" si la regla no está ligada a un programa.
func FirewallRuleApp(rule string) string {
	for _, f := range strings.Split(rule, "|") {
		k, v, ok := strings.Cut(f, "=")
		if ok && strings.EqualFold(k, "App") {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
