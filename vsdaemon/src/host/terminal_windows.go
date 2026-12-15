package host

import "os"

// Terminal is standard input: a console has no foreground group to take, and
// no sudo in front of it.
func Terminal() *os.File { return os.Stdin }
