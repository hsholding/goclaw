//go:build windows

package cmd

// diskUsage is not checked on Windows (the desktop edition has no digest cron).
func diskUsage(string) (int, string, bool) { return 0, "", false }
