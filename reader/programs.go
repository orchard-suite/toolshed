package reader

import "strings"

// packageProgram reads an MSIX package's full name,
// <name>_<version>_<architecture>_<resource>_<publisher>, as a program.
// A resource package, which only carries a main package's languages or
// scales, is no program.
func packageProgram(fullName, display string) (Program, bool) {
	parts := strings.Split(fullName, "_")
	if len(parts) != 5 || parts[0] == "" || parts[3] != "" {
		return Program{}, false
	}
	if strings.HasPrefix(display, "@") || strings.HasPrefix(display, "ms-resource:") {
		display = ""
	}
	return Program{Name: display, Package: parts[0], Version: parts[1], Via: "msix"}, true
}
