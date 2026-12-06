package main

const tempRoot = "" // os.TempDir()

// processGroup is not reported on Windows; TestDaemonStartsDetached skips that check there.
func processGroup() int { return 0 }
