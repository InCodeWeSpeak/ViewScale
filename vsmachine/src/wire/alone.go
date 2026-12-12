package wire

import "time"

// AloneEnds is how long a Web Jump Device's browser left with nobody on its
// page waits before it ends itself. Somebody arriving stops the wait, and the
// last one leaving starts it again.
const AloneEnds = 10 * time.Minute
