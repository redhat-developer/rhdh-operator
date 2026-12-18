package installer

import (
	"bufio"
	"os"
	"strings"
)

// ReadPackages reads a packages.txt file: one package URL and optional
// integrity hash per line ("url [integrity]"). Empty lines and lines starting
// with '#' are skipped.
func ReadPackages(path string) ([]Package, error) {
	file, err := os.Open(path) // #nosec G304, path comes from configuration
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()

	var packages []Package
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		// Skip empty lines and comments
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// Handle "url [integrity]" format
		parts := strings.Fields(line)
		pkg := Package{URL: parts[0]}
		if len(parts) > 1 {
			pkg.Integrity = parts[1]
		}
		packages = append(packages, pkg)
	}
	return packages, scanner.Err()
}
