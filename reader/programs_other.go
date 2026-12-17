//go:build !windows

package reader

// installedPrograms reads nothing off Windows: macOS keeps its apps as
// bundles in the applications folders, which readDesktop reads.
func installedPrograms() []Program { return nil }
