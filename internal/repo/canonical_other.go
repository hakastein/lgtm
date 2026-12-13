//go:build !windows

package repo

func canonical(path string) string { return path }
