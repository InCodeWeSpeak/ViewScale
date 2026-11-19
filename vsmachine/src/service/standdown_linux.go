package service

// Nothing here holds a file open because a process was loaded from it: the
// rename that replaces a running binary is allowed, so there is nothing to
// stand down first.
func standDownChildren() {}
