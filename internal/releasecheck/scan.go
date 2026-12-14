package releasecheck

import (
	"bytes"
	"os"
	"sort"
)

func ScanFile(path string, markers map[string][]byte) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return []string{"read-error"}
	}
	var found []string
	for name, marker := range markers {
		if len(marker) > 0 && bytes.Contains(data, marker) {
			found = append(found, name)
		}
	}
	sort.Strings(found)
	return found
}

func Contains(data, marker []byte) bool {
	return len(marker) > 0 && bytes.Contains(data, marker)
}
