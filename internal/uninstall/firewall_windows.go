//go:build windows

package uninstall

import (
	"sort"
	"strings"
	"time"

	"appguard/internal/winutil"
	"appguard/internal/wpath"
)

const firewallRulesKey = `HKLM\SYSTEM\CurrentControlSet\Services\SharedAccess\Parameters\FirewallPolicy\FirewallRules`

// FirewallPrograms devuelve los programas, dentro de dirs, que tienen reglas
// en el Firewall de Windows (las crean muchos instaladores y quedan como
// resto tras desinstalar).
func FirewallPrograms(dirs []string) []string {
	if len(dirs) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, v := range winutil.Values(firewallRulesKey) {
		app := FirewallRuleApp(v)
		if app == "" {
			continue
		}
		full := wpath.Norm(winutil.ExpandEnv(app))
		in := false
		for _, d := range dirs {
			if wpath.HasPrefix(full, d) {
				in = true
				break
			}
		}
		if !in || seen[strings.ToLower(full)] {
			continue
		}
		seen[strings.ToLower(full)] = true
		out = append(out, full)
	}
	sort.Strings(out)
	return out
}

// DeleteFirewallRules borra todas las reglas del firewall de un programa.
func DeleteFirewallRules(program string) error {
	_, err := winutil.Run(30*time.Second, winutil.System32("netsh.exe"),
		"advfirewall", "firewall", "delete", "rule", "name=all", "program="+program)
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "no rules match") {
		return nil
	}
	return err
}
