package helper

// osEnd is nothing on Linux: a copy reaches its session from any thread.
type osEnd struct{}

func (e *end) enter(lane)        {}
func (e *end) left(lane)         {}
func (e *end) onScreen() string { return "" }
func (e *end) onKeys() string   { return "" }

func (e *end) setSecure(bool) {}
