package api

import "strings"

// SafeName accepts a plain file or item name: no folders, no "..", nothing hidden, no drive letters.
func SafeName(n string) bool {
	return n != "" && len(n) <= 200 && n != "." && n != ".." && !strings.ContainsAny(n, "/\\\x00:*?\"<>|") && !strings.HasPrefix(n, ".")
}

// SafeRel accepts a relative output path made of safe names joined by "/".
func SafeRel(p string) bool {
	if p == "" || len(p) > 1000 {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if !SafeName(part) {
			return false
		}
	}
	return true
}
