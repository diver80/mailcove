//go:build !unix && !windows

package config

import "os"

func lockConfigFile(*os.File) error { return nil }
func unlockConfigFile(*os.File)     {}
