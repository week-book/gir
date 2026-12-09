package git

import "path/filepath"

// sameDir сравнивает каталоги с учётом симлинков (например, /tmp на macOS).
func sameDir(a, b string) bool {
	return resolve(a) == resolve(b)
}

func resolve(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}

	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}

	return filepath.Clean(p)
}
