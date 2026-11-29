package wire

import "time"

// AloneEnds is how long something left with nobody connected waits before it
// ends itself: a temporary session with no channel open, and a Web Jump
// Device's browser with nobody on its page. Somebody arriving stops the wait,
// and the last one leaving starts it again.
const AloneEnds = 10 * time.Minute
