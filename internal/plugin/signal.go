package plugin

import (
	"os"
	"os/signal"
	"syscall"
)

func ignoreInterrupt() { signal.Ignore(os.Interrupt, syscall.SIGTERM) }
