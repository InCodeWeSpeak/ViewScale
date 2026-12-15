//go:build race

package screen_test

// raced is the race detector being on, which slows every goroutine enough
// that a check counting pictures a second no longer measures the pump.
const raced = true
