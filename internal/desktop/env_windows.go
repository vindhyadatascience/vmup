package desktop

import "context"

// importShellEnv does nothing: Windows gives every program the same environment.
func importShellEnv(context.Context) {}
