package main

// testBin stands for the installed binary: a profile path with a space and a non-ASCII letter.
const testBin = `C:\Users\Ali Ağ\bin\agm.exe`

const tempRoot = "" // os.TempDir()

// processGroup is not reported on Windows; TestDaemonStartsDetached skips that check there.
func processGroup() int { return 0 }
