package main

import "path/filepath"

func dataHome(home string, getenv func(string) string) string {
	if v := getenv("XDG_DATA_HOME"); filepath.IsAbs(v) {
		return v
	}
	return filepath.Join(home, ".local", "share")
}
