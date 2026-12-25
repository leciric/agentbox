package state

import "os"

func removeQuiet(path string) { _ = os.Remove(path) }
